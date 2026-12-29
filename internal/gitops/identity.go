package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

const NativeProjectLabel = "suparship.io/native-project"
const originalName = "suparship.io/original-application-name"
const identityOwner = "suparship.io/source-application"

type identityKey struct{}

func WithProjectIdentity(ctx context.Context, dedicated bool) context.Context {
	return context.WithValue(ctx, identityKey{}, dedicated)
}

func (p *Publisher) dedicated(dir, name string) bool {
	var m layoutIdentity
	b, err := os.ReadFile(p.layoutFile(dir, name))
	return err == nil && json.Unmarshal(b, &m) == nil && m.Dedicated
}

// Keep source labels for catalog discovery and immutable release mappings.
// Only the Argo identity changes. Helm names and destination namespaces stay put.
func (p *Publisher) applyIdentity(dir, scope, name, target string, reverse bool, h *Handoff) error {
	if len(validation.IsDNS1123Label(target)) != 0 || target == scope || target == "default" {
		return errors.New("reserved AppProject")
	}
	groups, err := p.readGroups(dir, scope, name, true)
	if err != nil {
		return err
	}
	owner := scope + "/" + name
	file := p.outputDir(dir, "_infra", target+"-appproject.yaml")
	b, err := os.ReadFile(file)
	if err == nil {
		var existing AppProject
		if yaml.Unmarshal(b, &existing) != nil || existing.Metadata.Annotations[identityOwner] != owner || existing.Metadata.Name != target {
			return fmt.Errorf("AppProject %s already owned", target)
		}
	} else if !os.IsNotExist(err) || reverse {
		return fmt.Errorf("cannot verify AppProject %s", target)
	}
	var dest []AppProjectDestination
	repos := map[string]bool{}
	mapping := map[string][]string{}
	seen := map[string]bool{}
	for _, g := range groups {
		for path, a := range g.sources {
			d := a.Spec.Destination
			if d.Server == "" || strings.ContainsAny(d.Server, "*!") || len(validation.IsDNS1123Label(d.Namespace)) > 0 {
				return errors.New("invalid destination")
			}
			dest = append(dest, AppProjectDestination{Server: d.Server, Namespace: d.Namespace})
			for _, src := range a.Spec.Sources {
				if src.RepoURL == "" || strings.ContainsAny(src.RepoURL, "*!") {
					return errors.New("invalid service repository")
				}
				repos[src.RepoURL] = true
			}
			if h != nil && h.Preparing {
				continue
			}
			l := a.Metadata.Labels
			cluster := l["suparship.io/cluster"]
			if len(a.Spec.Sources) != 2 || a.Spec.Sources[1].Helm == nil {
				return fmt.Errorf("expected one service in %s", path)
			}
			svc, ok := strings.CutPrefix(a.Spec.Sources[1].Helm.ReleaseName, name+"-")
			if !ok || len(validation.IsDNS1123Label(svc)) > 0 {
				return fmt.Errorf("unexpected release in %s", path)
			}
			oldSuffix := "-" + cluster + "-" + svc
			suffix := "-" + svc + "-" + cluster
			// The organization may omit the source scope and qualify a
			// validation target by environment when it shares a cluster.
			current := a.Metadata.Name
			owned := a.Spec.Project == target && l[NativeProjectLabel] == target
			if !owned && (a.Spec.Project != scope || l[NativeProjectLabel] != "") || h != nil && owned != reverse {
				return fmt.Errorf("unexpected AppProject binding for %s", current)
			}
			legacy := current
			if owned {
				legacy = a.Metadata.Annotations[originalName]
				if legacy == "" {
					legacy = scope + "-" + name + oldSuffix
					if strings.HasSuffix(current, suffix) {
						legacy = scope + "-" + name + suffix
					}
				}
			}
			// Accept both generations of names and restore the exact original on rollback.
			matches := func(tail string) bool { return legacy == scope+"-"+name+tail || legacy == name+tail }
			qualifier := ""
			if !matches(suffix) && !matches(oldSuffix) {
				qualifier = "-" + l["suparship.io/env"]
				if !matches(qualifier+suffix) && !matches(qualifier+oldSuffix) {
					return fmt.Errorf("unexpected Application %s", current)
				}
			}
			native := target + qualifier + suffix
			if owned && current == target+qualifier+oldSuffix {
				native = current
			}
			if (owned && current != native) || len(validation.IsDNS1123Subdomain(native)) != 0 {
				return fmt.Errorf("unexpected Application %s", current)
			}
			from, to, project := legacy, native, target
			if reverse {
				from, to, project = native, legacy, scope
			}
			if l[serviceLabel] != "" && l[serviceLabel] != svc {
				return errors.New("inconsistent service binding")
			}
			if !g.active {
				if seen[to] {
					return fmt.Errorf("duplicate Application %s", to)
				}
				seen[to] = true
				if h != nil {
					h.New[to] = l["suparship.io/env"] + "-composed"
				}
			}
			mapping[from] = []string{to}
			if owned && !reverse {
				continue
			}
			a.Metadata.Name = to
			a.Spec.Project = project
			if reverse {
				delete(l, NativeProjectLabel)
				delete(a.Metadata.Annotations, originalName)
			} else {
				if a.Metadata.Annotations == nil {
					a.Metadata.Annotations = map[string]string{}
				}
				a.Metadata.Annotations[originalName] = legacy
				l[NativeProjectLabel] = target
			}
			if err := p.writeManifest(path, a); err != nil {
				return err
			}
		}
	}
	if len(dest) == 0 {
		return errors.New("missing service destinations")
	}
	if h != nil {
		h.Project = target
		h.Restoring = reverse
		h.ProjectOwner = owner
		// A first migration splits the old shared Application before
		// assigning project names. Collapse both hops for the health replay.
		for old, children := range h.Targets {
			for i, child := range children {
				if names := mapping[child]; len(names) == 1 {
					children[i] = names[0]
				}
			}
			mapping[old] = children
		}
		h.Targets = mapping
	}
	if h == nil || !h.Preparing {
		if err := p.retargetStages(dir, mapping, nil); err != nil {
			return err
		}
	}
	if reverse {
		return os.Remove(file)
	}
	project := BuildArgoAppProject(target, AppProjectOptions{Description: "suparship project: " + target, Destinations: dest})
	project.Metadata.Annotations[identityOwner] = owner
	project.Spec.SourceRepos = nil
	for repo := range repos {
		project.Spec.SourceRepos = append(project.Spec.SourceRepos, repo)
	}
	sort.Strings(project.Spec.SourceRepos)
	data, err := yaml.Marshal(project)
	if err != nil {
		return err
	}
	return p.writeFile(file, data)
}

// Classic infrastructure reconciliation must not widen or remove a native
// project's permissions when the two catalogs contain the same slug.
func checkClassicProject(file string) error {
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var project AppProject
	if err := yaml.Unmarshal(data, &project); err != nil {
		return err
	}
	if project.Metadata.Annotations[identityOwner] != "" {
		return errors.New("AppProject belongs to a migrated project")
	}
	return nil
}
