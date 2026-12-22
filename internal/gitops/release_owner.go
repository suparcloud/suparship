package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"gopkg.in/yaml.v3"
)

// The adoption commit records image ownership by values file. Classic apps
// without a marker retain their original branch and Kargo pipeline.
type releaseBinding struct {
	Path                    string
	Repository, Tag, Digest []string
}
type releaseOwner struct {
	Project, Stage, Environment string
	Destination                 struct {
		Branch   string
		Bindings map[string][]releaseBinding
	}
}

func releaseOwners(dir string) ([]releaseOwner, error) {
	files, err := filepath.Glob(filepath.Join(dir, "suparship-releases", "*", "*.json"))
	if err != nil {
		return nil, err
	}
	var result []releaseOwner
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var o releaseOwner
		if json.Unmarshal(data, &o) != nil || o.Project != filepath.Base(filepath.Dir(file)) || o.Stage+".json" != filepath.Base(file) || o.Environment == "" || o.Destination.Branch == "" || len(o.Destination.Bindings) == 0 {
			return nil, fmt.Errorf("invalid release ownership %s", file)
		}
		result = append(result, o)
	}
	return result, nil
}

func (p *Publisher) appReleaseOwners(dir string, app *domain.App) (map[string]releaseOwner, error) {
	native, err := p.nativeLayout(dir, app.ProjectName, app.Name)
	if err != nil {
		return nil, err
	}
	owners, err := releaseOwners(dir)
	if err != nil {
		return nil, err
	}
	result := map[string]releaseOwner{}
	for _, o := range owners {
		prefix := p.relativeOutputPath("envs", o.Environment) + "/"
		for _, bindings := range o.Destination.Bindings {
			for _, b := range bindings {
				rel, ok := strings.CutPrefix(b.Path, prefix)
				if !ok {
					continue
				}
				if rest, cluster := strings.CutPrefix(rel, "_clusters/"); cluster {
					_, rel, _ = strings.Cut(rest, "/")
				}
				if rel == strings.Join(standaloneParts(app, native, ""), "/") || strings.HasPrefix(rel, strings.Join(valuesRoot(app, native), "/")+"/") {
					if prev, ok := result[o.Environment]; ok && (prev.Project != o.Project || prev.Stage != o.Stage) {
						return nil, fmt.Errorf("conflicting release ownership for %s", b.Path)
					}
					result[o.Environment] = o
				}
			}
		}
	}
	return result, nil
}

// Apply only config changes, preserving destination-only settings and all
// release-managed image fields even when main has a different image.
func mergeReleaseConfig(old, next, dst map[string]any, protected [][]string) {
	keys := map[string]bool{}
	for k := range old {
		keys[k] = true
	}
	for k := range next {
		keys[k] = true
	}
	for k := range keys {
		v, present := next[k]
		prev, existed := old[k]
		if present == existed && reflect.DeepEqual(prev, v) {
			continue
		}
		var children [][]string
		locked := false
		for _, path := range protected {
			if len(path) > 0 && path[0] == k {
				if len(path) == 1 {
					locked = true
				}
				children = append(children, path[1:])
			}
		}
		if locked {
			continue
		}
		sub, ok := v.(map[string]any)
		if ok {
			prior, _ := old[k].(map[string]any)
			target, _ := dst[k].(map[string]any)
			if target == nil {
				target = map[string]any{}
			}
			mergeReleaseConfig(prior, sub, target, children)
			dst[k] = target
		} else if len(children) == 0 {
			if !present {
				delete(dst, k)
			} else {
				dst[k] = v
			}
		}
	}
}

// Build detached commits via a private index. Push the primary and release
// refs atomically. A concurrent promotion makes the push non-fast-forward,
// preventing either side from advancing independently.
type ReleaseConfigRevision struct {
	Project, Stage, Branch, Parent, Commit string
}

func (p *Publisher) releaseConfigRefs(ctx context.Context, dir string) ([]ReleaseConfigRevision, error) {
	owners, err := releaseOwners(dir)
	if err != nil || len(owners) == 0 {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "release-index-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	git := func(input []byte, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(tmp, "index"))
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("release config git %s: %w", args[0], err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	diff, err := git(nil, "diff", "--name-only", "--no-renames", "-z", "HEAD^", "HEAD")
	if err != nil {
		return nil, err
	}
	changes := map[string]bool{}
	for _, f := range strings.Split(diff, "\x00") {
		changes[f] = true
	}
	var refs []ReleaseConfigRevision
	for _, o := range owners {
		paths := map[string][][]string{}
		for _, bindings := range o.Destination.Bindings {
			for _, b := range bindings {
				if changes[b.Path] {
					paths[b.Path] = append(paths[b.Path], b.Repository, b.Digest, b.Tag)
				}
			}
		}
		if len(paths) == 0 {
			continue
		}
		ref := "refs/heads/" + o.Destination.Branch
		if o.Destination.Branch == p.cfg.Branch {
			return nil, fmt.Errorf("cannot update release-owned values directly on %s", ref)
		}
		if err := p.git(ctx, dir, "check-ref-format", ref); err != nil {
			return nil, err
		}
		if err := p.git(ctx, dir, "fetch", "--no-tags", "origin", ref); err != nil {
			return nil, err
		}
		base, err := git(nil, "rev-parse", "FETCH_HEAD")
		if err != nil {
			return nil, err
		}
		if _, err = git(nil, "read-tree", base); err != nil {
			return nil, err
		}
		for path, fields := range paths {
			var docs [3]map[string]any
			for i, rev := range []string{"HEAD^", "HEAD", base} {
				raw, err := git(nil, "show", rev+":"+path)
				if err != nil || yaml.Unmarshal([]byte(raw), &docs[i]) != nil || docs[i] == nil {
					return nil, fmt.Errorf("missing or invalid release values %s on %s", path, rev)
				}
			}
			before, err := yaml.Marshal(docs[2])
			if err != nil {
				return nil, err
			}
			mergeReleaseConfig(docs[0], docs[1], docs[2], fields)
			raw, err := yaml.Marshal(docs[2])
			if err != nil {
				return nil, err
			}
			if bytes.Equal(before, raw) {
				continue
			}
			blob, err := git(raw, "hash-object", "-w", "--stdin")
			if err != nil {
				return nil, err
			}
			if _, err = git(nil, "update-index", "--cacheinfo", "100644", blob, path); err != nil {
				return nil, err
			}
		}
		tree, err := git(nil, "write-tree")
		if err != nil {
			return nil, err
		}
		prev, err := git(nil, "rev-parse", base+"^{tree}")
		if err != nil {
			return nil, err
		}
		if prev == tree {
			continue
		}
		commit, err := git(nil, "commit-tree", tree, "-p", base, "-m", "Update "+o.Environment+" configuration preserving release images")
		if err != nil {
			return nil, err
		}
		refs = append(refs, ReleaseConfigRevision{o.Project, o.Stage, o.Destination.Branch, base, commit})
	}
	return refs, nil
}
