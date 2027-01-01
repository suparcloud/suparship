package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

const serviceLabel = "suparship.io/service"
const orderKey = "suparship.io/source-order"
const pausedKey = "suparship.io/ownership-handoff"

type Handoff struct {
	Stages                          map[string]string // environment to original Kargo Stage
	Project, ProjectOwner           string
	Restoring, Preflight, Preparing bool
	Old, New                        map[string]string // Application to parent
	Targets                         map[string][]string
}
type handoffKey struct{}

func WithHandoff(ctx context.Context, h *Handoff) context.Context {
	return context.WithValue(ctx, handoffKey{}, h)
}
func CurrentHandoff(ctx context.Context) *Handoff {
	h, _ := ctx.Value(handoffKey{}).(*Handoff)
	return h
}

func splitApplication(a *Application) ([]Application, error) {
	seen := map[string]bool{}
	var result []Application
	if len(a.Spec.Sources) < 2 || a.Spec.Sources[0].Ref != "appvalues" {
		return nil, errors.New("invalid composed sources")
	}
	for i, src := range a.Spec.Sources[1:] {
		if src.Helm == nil {
			return nil, errors.New("unexpected non-Helm source")
		}
		app := a.Metadata.Labels["suparship.io/app"]
		service, ok := strings.CutPrefix(src.Helm.ReleaseName, app+"-")
		name := ServiceAppName(a.Metadata.Name, a.Metadata.Labels[labelCluster], service)
		if !ok || seen[name] || service == "platform" || len(validation.IsDNS1123Label(service)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
			return nil, fmt.Errorf("invalid or reserved service %q", service)
		}
		seen[name] = true
		child := *a
		child.Metadata.Name = name
		child.Metadata.Labels = map[string]string{}
		for k, v := range a.Metadata.Labels {
			child.Metadata.Labels[k] = v
		}
		child.Metadata.Labels[serviceLabel] = service
		child.Metadata.Annotations = map[string]string{}
		for k, v := range a.Metadata.Annotations {
			child.Metadata.Annotations[k] = v
		}
		child.Metadata.Annotations[orderKey] = strconv.Itoa(i)
		child.Spec.Sources = []ApplicationSource{a.Spec.Sources[0], src}
		result = append(result, child)
	}
	return result, nil
}

func (p *Publisher) isolated(dir, name string) bool {
	var marker layoutIdentity
	b, err := os.ReadFile(p.layoutFile(dir, name))
	return err == nil && json.Unmarshal(b, &marker) == nil && marker.Isolated
}

type manifestGroup struct {
	path    string
	active  bool
	sources map[string]*Application
	paused  bool
}

func (p *Publisher) groups(dir, scope, name string) ([]manifestGroup, error) {
	return p.readGroups(dir, scope, name, false)
}
func (p *Publisher) readGroups(dir, scope, name string, all bool) ([]manifestGroup, error) {
	var groups []manifestGroup
	for _, active := range []bool{false, true} {
		pattern := p.outputDir(dir, composedAppsDir, "*", scope, name, "_targets", "*", "*.yaml")
		if active {
			pattern = p.outputDir(dir, ".suparship", "releases", scope, name, "*", "*.yaml")
		}
		files, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		indexes := map[string]int{}
		for _, file := range files {
			b, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			var a Application
			if err = yaml.Unmarshal(b, &a); err != nil {
				return nil, err
			}
			l := a.Metadata.Labels
			cluster := l["suparship.io/cluster"]
			base := "application.yaml"
			if active {
				base = cluster + "-application.yaml"
			}
			if !all && filepath.Base(file) != base && l[serviceLabel] == "" {
				continue
			}
			if a.Kind != "Application" || a.Metadata.Namespace != "argocd" || l["suparship.io/project"] != scope || l["suparship.io/app"] != name || len(validation.IsDNS1123Label(cluster)) != 0 || len(validation.IsDNS1123Label(l["suparship.io/env"])) != 0 {
				return nil, fmt.Errorf("unexpected manifest %s", file)
			}
			// Only round-trip manifests whose entire schema we understand.
			decoder := yaml.NewDecoder(bytes.NewReader(b))
			decoder.KnownFields(true)
			var checked Application
			if err := decoder.Decode(&checked); err != nil {
				return nil, fmt.Errorf("unsupported Application %s: %w", file, err)
			}
			raw := a.Metadata.Annotations[pausedKey]
			if raw != "" {
				if err = json.Unmarshal([]byte(raw), &a.Spec.SyncPolicy); err != nil {
					return nil, err
				}
				a.Metadata.Finalizers = []string{ArgoCDResourcesFinalizer}
				delete(a.Metadata.Annotations, pausedKey)
			}
			path := filepath.Join(filepath.Dir(file), base)
			i, ok := indexes[path]
			if !ok {
				i = len(groups)
				indexes[path] = i
				groups = append(groups, manifestGroup{path: path, active: active, sources: map[string]*Application{}})
			}
			groups[i].paused = groups[i].paused || raw != ""
			groups[i].sources[file] = &a
		}
	}
	// Idle validation Applications point at an empty directory. Use the
	// matching activation copy for service discovery only, never for sync.
	saved := map[string]*Application{}
	for _, g := range groups {
		if g.active {
			for path, a := range g.sources {
				saved[path] = a
			}
		}
	}
	for _, g := range groups {
		if g.active {
			continue
		}
		for file, a := range g.sources {
			if a.Metadata.Annotations[validationIdleAnnotation] != "true" {
				continue
			}
			l := a.Metadata.Labels
			path := filepath.Join(dir, activeApplicationPath(p.cfg.SubPath, scope, name, l["suparship.io/env"], l["suparship.io/cluster"]+"-"+filepath.Base(file)))
			src := saved[path]
			if src == nil || src.Metadata.Name != a.Metadata.Name || src.Spec.Project != a.Spec.Project ||
				src.Spec.Destination != a.Spec.Destination || src.Metadata.Annotations[validationIdleAnnotation] != "false" ||
				src.Metadata.Labels[serviceLabel] != l[serviceLabel] || len(a.Spec.Sources) != 0 ||
				a.Spec.Source.Path != joinSubPath(p.cfg.SubPath, ".suparship", "validation-empty") ||
				len(src.Spec.Sources) < 2 || src.Spec.Sources[0].RepoURL != a.Spec.Source.RepoURL {
				return nil, fmt.Errorf("invalid validation activation copy for %s", a.Metadata.Name)
			}
			a.Spec.Sources = src.Spec.Sources
		}
	}
	return groups, nil
}
func (p *Publisher) writeManifest(path string, a *Application) error {
	out := *a
	if out.Metadata.Annotations[validationIdleAnnotation] == "true" {
		out.Spec.Sources = nil
	}
	b, err := yaml.Marshal(&out)
	if err != nil {
		return err
	}
	return p.writeFile(path, b)
}
func (p *Publisher) pauseGroups(dir, scope, name string, h *Handoff) error {
	groups, err := p.readGroups(dir, scope, name, h.Project != "")
	if err != nil {
		return err
	}
	for _, g := range groups {
		if g.active {
			continue
		}
		for file, a := range g.sources {
			if len(a.Metadata.Finalizers) != 1 || a.Metadata.Finalizers[0] != ArgoCDResourcesFinalizer {
				return errors.New("unexpected Application finalizer")
			}
			if _, exists := h.Old[a.Metadata.Name]; exists {
				return errors.New("duplicate retiring Application")
			}
			env := a.Metadata.Labels["suparship.io/env"]
			h.Old[a.Metadata.Name] = env + "-composed"
			stage := KargoStageName(name, env)
			if a.Metadata.Annotations["kargo.akuity.io/authorized-stage"] == KargoNamespaceForProject(scope)+":"+stage {
				if h.Stages == nil {
					h.Stages = map[string]string{}
				}
				h.Stages[env] = stage
			}
			b, err := json.Marshal(a.Spec.SyncPolicy)
			if err != nil {
				return err
			}
			if a.Metadata.Annotations == nil {
				a.Metadata.Annotations = map[string]string{}
			}
			a.Metadata.Annotations[pausedKey] = string(b)
			a.Metadata.Finalizers = nil
			disablePreparedSync(a)
			if err = p.writeManifest(file, a); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Publisher) transformGroups(dir, scope, name string, reverse bool, h *Handoff) error {
	groups, err := p.groups(dir, scope, name)
	if err != nil {
		return err
	}
	moves := map[string][]string{}
	record := func(from, to string) {
		key := "./src/" + filepath.ToSlash(strings.TrimPrefix(from, dir+string(filepath.Separator)))
		moves[key] = append(moves[key], "./src/"+filepath.ToSlash(strings.TrimPrefix(to, dir+string(filepath.Separator))))
	}
	for _, g := range groups {
		if !reverse {
			a := g.sources[g.path]
			if a == nil || len(g.sources) != 1 {
				return errors.New("unexpected split Application")
			}
			children, err := splitApplication(a)
			if err != nil {
				return err
			}
			var names []string
			for i := range children {
				c := &children[i]
				service := c.Metadata.Labels[serviceLabel]
				file := service + "-application.yaml"
				if g.active {
					file = c.Metadata.Labels["suparship.io/cluster"] + "-" + file
				}
				dst := filepath.Join(filepath.Dir(g.path), file)
				if _, e := os.Lstat(dst); !os.IsNotExist(e) {
					return errors.New("service manifest collision")
				}
				if err = p.writeManifest(dst, c); err != nil {
					return err
				}
				record(g.path, dst)
				names = append(names, c.Metadata.Name)
				if !g.active {
					if _, exists := h.New[c.Metadata.Name]; exists {
						return errors.New("duplicate target Application")
					}
					h.New[c.Metadata.Name] = c.Metadata.Labels["suparship.io/env"] + "-composed"
				}
			}
			h.Targets[a.Metadata.Name] = names
			if err = os.Remove(g.path); err != nil {
				return err
			}
		} else {
			var children []*Application
			for _, c := range g.sources {
				children = append(children, c)
			}
			index := func(c *Application) int { n, _ := strconv.Atoi(c.Metadata.Annotations[orderKey]); return n }
			sort.Slice(children, func(i, j int) bool { return index(children[i]) < index(children[j]) })
			if len(children[0].Spec.Sources) != 2 || g.sources[g.path] != nil {
				return errors.New("invalid service sources")
			}
			parent := *children[0]
			cluster, service := parent.Metadata.Labels[labelCluster], parent.Metadata.Labels[serviceLabel]
			prefix, ordered := strings.CutSuffix(parent.Metadata.Name, "-"+service+"-"+cluster)
			if ordered {
				parent.Metadata.Name = prefix + "-" + cluster
			} else {
				parent.Metadata.Name = strings.TrimSuffix(parent.Metadata.Name, "-"+service)
			}
			parent.Spec.Sources = parent.Spec.Sources[:1:1]
			for i, c := range children {
				if len(c.Spec.Sources) != 2 || c.Metadata.Annotations[orderKey] != strconv.Itoa(i) {
					return errors.New("inconsistent service Applications")
				}
				parent.Spec.Sources = append(parent.Spec.Sources, c.Spec.Sources[1])
				h.Targets[c.Metadata.Name] = []string{parent.Metadata.Name}
			}
			expected, err := splitApplication(&parent)
			if err != nil {
				return err
			}
			for i, c := range children {
				if !ordered {
					expected[i].Metadata.Name = parent.Metadata.Name + "-" + c.Metadata.Labels[serviceLabel]
				}
				if !reflect.DeepEqual(*c, expected[i]) {
					return errors.New("divergent service Applications cannot be combined")
				}
			}
			delete(parent.Metadata.Labels, serviceLabel)
			delete(parent.Metadata.Annotations, orderKey)
			if !g.active {
				if _, exists := h.New[parent.Metadata.Name]; exists {
					return errors.New("duplicate target Application")
				}
				h.New[parent.Metadata.Name] = parent.Metadata.Labels["suparship.io/env"] + "-composed"
			}
			if err = p.writeManifest(g.path, &parent); err != nil {
				return err
			}
			for f := range g.sources {
				record(f, g.path)
				if err = os.Remove(f); err != nil {
					return err
				}
			}
		}
	}
	return p.retargetStages(dir, h.Targets, moves)
}

func field(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
func (p *Publisher) retargetStages(dir string, targets, moves map[string][]string) error {
	if len(targets) == 0 {
		return nil
	}
	return filepath.WalkDir(p.outputDir(dir, "_infra", "kargo"), func(file string, d os.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(file, ".yaml") {
			return nil
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var doc yaml.Node
		if err = yaml.Unmarshal(b, &doc); err != nil {
			return err
		}
		if len(doc.Content) == 0 {
			return nil
		}
		steps := field(field(field(field(doc.Content[0], "spec"), "promotionTemplate"), "spec"), "steps")
		if steps == nil {
			return nil
		}
		changed := false
		var rewritten []*yaml.Node
		copied := map[string]bool{}
		for _, step := range steps.Content {
			uses := field(step, "uses")
			cfg := field(step, "config")
			in, out := field(cfg, "inPath"), field(cfg, "outPath")
			if uses == nil || uses.Value != "copy" || in == nil || out == nil || (moves[in.Value] == nil && moves[out.Value] == nil) {
				rewritten = append(rewritten, step)
				continue
			}
			inputs, outputs := moves[in.Value], moves[out.Value]
			if len(inputs) == 0 || len(inputs) != len(outputs) {
				return errors.New("unmatched activation copy")
			}
			changed = true
			for i, dst := range outputs {
				if copied[dst] {
					continue
				}
				copied[dst] = true
				clone := cloneYAML(step)
				config := field(clone, "config")
				field(config, "inPath").Value = inputs[i]
				field(config, "outPath").Value = dst
				rewritten = append(rewritten, clone)
			}
		}
		steps.Content = rewritten
		for _, step := range steps.Content {
			uses := field(step, "uses")
			if uses == nil || uses.Value != "argocd-update" {
				continue
			}
			apps := field(field(step, "config"), "apps")
			if apps == nil {
				continue
			}
			var next []*yaml.Node
			seen := map[string]bool{}
			for _, app := range apps.Content {
				key := field(app, "name")
				if key == nil || targets[key.Value] == nil {
					next = append(next, app)
					continue
				}
				changed = true
				for _, name := range targets[key.Value] {
					if seen[name] {
						continue
					}
					seen[name] = true
					clone := *app
					clone.Content = append([]*yaml.Node{}, app.Content...)
					for i, node := range clone.Content {
						if node == key {
							v := *node
							v.Value = name
							clone.Content[i] = &v
						}
					}
					next = append(next, &clone)
				}
			}
			apps.Content = next
		}
		if !changed {
			return nil
		}
		data, err := yaml.Marshal(&doc)
		if err != nil {
			return err
		}
		return os.WriteFile(file, data, 0644)
	})
}

type upgradeKey struct{}

func UpgradeLayout(ctx context.Context) context.Context {
	return context.WithValue(ctx, upgradeKey{}, "split")
}

func CombineLayout(ctx context.Context) context.Context {
	return context.WithValue(ctx, upgradeKey{}, "combine")
}

func cloneYAML(n *yaml.Node) *yaml.Node {
	c := *n
	c.Content = nil
	for _, child := range n.Content {
		c.Content = append(c.Content, cloneYAML(child))
	}
	return &c
}
