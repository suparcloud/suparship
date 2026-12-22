package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"k8s.io/apimachinery/pkg/util/validation"
)

type LayoutPlan struct {
	Target     string   `json:"target"`
	Standalone bool     `json:"standalone"`
	Native     bool     `json:"native"`
	Revision   string   `json:"revision"`
	Branches   []string `json:"branches"`
	Values     int      `json:"values"`
}
type layoutIdentity struct {
	Target     string `json:"target,omitempty"`
	Standalone bool   `json:"standalone,omitempty"`
	Scope      string `json:"sourceScope"`
	Name       string `json:"project"`
}

func (p *Publisher) layoutFile(dir, name string) string {
	return p.outputDir(dir, ".suparship", "layouts", name+".json")
}
func (p *Publisher) nativeLayout(dir, scope, name string) (string, error) {
	data, err := os.ReadFile(p.layoutFile(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	var owner layoutIdentity
	if err != nil || json.Unmarshal(data, &owner) != nil || owner.Name != name {
		return "", errors.New("invalid project layout marker")
	}
	if owner.Scope != scope {
		return "", nil
	}
	if owner.Target == "" {
		return name, nil
	}
	if len(validation.IsDNS1123Label(owner.Target)) != 0 {
		return "", errors.New("invalid layout target")
	}
	return owner.Target, nil
}
func valuesRoot(app *domain.App, native string) []string {
	if native != "" {
		return []string{native, "services"}
	}
	return []string{app.ProjectName, app.Name, "components"}
}
func serviceParts(app *domain.App, native string, cluster, component string) []string {
	parts := valuesRoot(app, native)
	if cluster != "" {
		parts = append([]string{"_clusters", cluster}, parts...)
	}
	return append(parts, component, "values.yaml")
}
func (p *Publisher) projectMetadata(dir string, app *domain.App, env AppPublishEnv, target string) error {
	file := p.appEnvDir(dir, env, target, "project.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(fmt.Sprintf("name: %q\nsourceScope: %q\n", target, app.ProjectName)), 0644)
}

func layoutGit(ctx context.Context, dir string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir = dir
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("layout git %s failed: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Prepare all branches in detached worktrees. No remote changes occur before
// the single atomic compare-and-swap push. Reversal moves current content.
func (p *Publisher) ProjectLayout(ctx context.Context, scope, name, target, review string) (LayoutPlan, error) {
	var plan LayoutPlan
	if target == "" {
		target = name
	}
	plan.Target = target
	if len(validation.IsDNS1123Label(target))+len(validation.IsDNS1123Label(scope))+len(validation.IsDNS1123Label(name)) != 0 {
		return plan, errors.New("invalid project identity")
	}
	err := p.withClonedRepo(ctx, func(dir string) error {
		native, err := p.nativeLayout(dir, scope, name)
		if err != nil {
			return err
		}
		if native != "" && native != target {
			return errors.New("target does not match existing migration")
		}
		if native == "" {
			if _, err := os.Lstat(p.layoutFile(dir, name)); !os.IsNotExist(err) {
				return errors.New("project slug already owned")
			}
		}
		plan.Native = native != ""
		app := &domain.App{ProjectName: scope, Name: name}
		owners, err := p.appReleaseOwners(dir, app)
		if err != nil {
			return err
		}
		branches := map[string]bool{p.cfg.Branch: true}
		for _, o := range owners {
			branches[o.Destination.Branch] = true
		}
		heads := map[string]string{}
		for branch := range branches {
			if _, err := layoutGit(ctx, dir, "check-ref-format", "refs/heads/"+branch); err != nil {
				return err
			}
			plan.Branches = append(plan.Branches, branch)
		}
		sort.Strings(plan.Branches)
		push := []string{"push", "--atomic"}
		refs := []string{}
		var revisions []ReleaseConfigRevision
		for _, branch := range plan.Branches {
			ref := "refs/heads/" + branch
			base := "HEAD"
			if branch != p.cfg.Branch {
				if _, err := layoutGit(ctx, dir, "fetch", "--depth=1", "origin", ref); err != nil {
					return err
				}
				base = "FETCH_HEAD"
			}
			sha, err := layoutGit(ctx, dir, "rev-parse", base)
			if err != nil {
				return err
			}
			heads[branch] = sha
			tmp, err := os.MkdirTemp("", "suparship-layout-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp)
			if _, err = layoutGit(ctx, dir, "worktree", "add", "--detach", tmp, sha); err != nil {
				return err
			}
			defer layoutGit(context.Background(), dir, "worktree", "remove", "--force", tmp)
			count, err := p.moveLayout(tmp, app, plan.Native, target)
			if err != nil {
				return err
			}
			if branch == p.cfg.Branch {
				plan.Values = count
				markerDir := tmp
				if native != "" {
					markerDir = dir
				}
				var marker layoutIdentity
				data, e := os.ReadFile(p.layoutFile(markerDir, name))
				if e != nil || json.Unmarshal(data, &marker) != nil {
					return errors.New("cannot read project layout")
				}
				plan.Standalone = marker.Standalone
			}
			if review == "" {
				continue
			}
			if _, err = layoutGit(ctx, tmp, "add", "-Af", "."); err != nil {
				return err
			}
			if _, err = layoutGit(ctx, tmp, "-c", "user.name=suparship", "-c", "user.email=suparship@localhost", "commit", "-m", fmt.Sprintf("Move %s/%s to %s layout", scope, name, map[bool]string{true: "Classic", false: "service"}[plan.Native])); err != nil {
				return err
			}
			next, err := layoutGit(ctx, tmp, "rev-parse", "HEAD")
			if err != nil {
				return err
			}
			for _, o := range owners {
				if o.Destination.Branch == branch {
					revisions = append(revisions, ReleaseConfigRevision{o.Project, o.Stage, branch, sha, next})
				}
			}
			push = append(push, "--force-with-lease="+ref+":"+sha)
			refs = append(refs, next+":"+ref)
		}
		raw, _ := json.Marshal([]any{scope, name, target, heads, native, p.cfg.SubPath, p.cfg.RepoURL, p.cfg.Branch})
		plan.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
		if review == "" {
			return nil
		}
		if review != plan.Revision {
			return errors.New("Git revisions changed; refresh the migration review")
		}
		if p.cfg.ReviewGuard != nil {
			if err := p.cfg.ReviewGuard(ctx, dir, true); err != nil {
				return err
			}
		}
		_, err = layoutGit(ctx, dir, append(append(push, "origin"), refs...)...)
		if err != nil {
			return err
		}
		var checks []error
		if p.cfg.RecheckRelease != nil {
			for _, revision := range revisions {
				if e := p.cfg.RecheckRelease(ctx, revision); e != nil {
					checks = append(checks, e)
				}
			}
		}
		return errors.Join(checks...)
	})
	return plan, err
}

func (p *Publisher) moveLayout(dir string, app *domain.App, reverse bool, projectName string) (int, error) {
	scope, name := app.ProjectName, app.Name
	native, err := p.nativeLayout(dir, scope, name)
	if err != nil || (native != "") != reverse || (reverse && native != projectName) {
		return 0, errors.New("inconsistent branch layout")
	}
	// A checked-in symlink could redirect writes outside a detached worktree.
	if err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink in migration checkout")
		}
		return nil
	}); err != nil {
		return 0, err
	}
	root := p.outputDir(dir, "envs")
	changes := map[string]string{}
	envs := map[string]bool{}
	standalone, composed := false, false
	if reverse {
		var marker layoutIdentity
		b, e := os.ReadFile(p.layoutFile(dir, name))
		if e != nil || json.Unmarshal(b, &marker) != nil {
			return 0, errors.New("invalid layout identity")
		}
		standalone = marker.Standalone
	}
	oldRoot, newRoot := valuesRoot(app, ""), valuesRoot(app, projectName)
	if reverse {
		oldRoot, newRoot = newRoot, oldRoot
	}
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink in environment tree")
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, file)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		i := 1
		if len(parts) > 3 && parts[1] == "_clusters" {
			i = 3
		}
		if len(parts) >= i+len(newRoot) && path.Join(parts[i:i+len(newRoot)]...) == path.Join(newRoot...) {
			return errors.New("destination service tree already exists")
		}
		if !reverse && len(parts) == i+3 && parts[i] == scope && parts[i+1] == name && d.Name() == "values.yaml" {
			standalone = true
			if len(changes) > 0 && composed {
				return errors.New("mixed standalone and composed values")
			}
		} else if len(parts) < i+len(oldRoot) || path.Join(parts[i:i+len(oldRoot)]...) != path.Join(oldRoot...) {
			return nil
		}
		if !reverse && len(parts) == i+len(oldRoot)+2 {
			composed = true
		}
		if standalone && composed {
			return errors.New("mixed service layout")
		}
		if !standalone && (len(parts) != i+len(oldRoot)+2 || d.Name() != "values.yaml") {
			return fmt.Errorf("unexpected service file %s", rel)
		}
		target := filepath.Join(root, path.Join(parts[:i]...), path.Join(newRoot...), parts[len(parts)-2], d.Name())
		if standalone {
			if reverse {
				if len(parts) != i+4 || parts[i+2] != name || d.Name() != "values.yaml" {
					return errors.New("unexpected standalone service")
				}
				target = filepath.Join(root, path.Join(parts[:i]...), scope, name, "values.yaml")
			} else {
				if len(parts) != i+3 {
					return errors.New("unexpected standalone source")
				}
				target = filepath.Join(root, path.Join(parts[:i]...), projectName, "services", name, "values.yaml")
			}
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			return errors.New("destination values already exist")
		}
		from, _ := filepath.Rel(dir, file)
		to, _ := filepath.Rel(dir, target)
		changes[filepath.ToSlash(from)] = filepath.ToSlash(to)
		envs[parts[0]] = true
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(changes) == 0 {
		return 0, errors.New("no deployed service values found")
	}
	for from, to := range changes {
		dst := filepath.Join(dir, to)
		if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return 0, err
		}
		if err = os.Rename(filepath.Join(dir, from), dst); err != nil {
			return 0, err
		}
	}
	for env := range envs {
		file := filepath.Join(root, env, projectName, "project.yaml")
		meta := []byte(fmt.Sprintf("name: %q\nsourceScope: %q\n", projectName, scope))
		if reverse {
			if data, e := os.ReadFile(file); e != nil || string(data) != string(meta) {
				return 0, errors.New("project metadata changed")
			}
			err = os.Remove(file)
		} else {
			if _, e := os.Lstat(file); !os.IsNotExist(e) {
				return 0, errors.New("project metadata collision")
			}
			err = p.projectMetadata(dir, app, AppPublishEnv{EnvName: env}, projectName)
		}
		if err != nil {
			return 0, err
		}
	}
	// Rewrite exact generated file references only. Never rewrite user values.
	roots := []string{p.outputDir(dir, "_composed-apps"), p.outputDir(dir, ".suparship", "releases"), p.outputDir(dir, "_infra", "kargo"), filepath.Join(dir, "suparship-releases")}
	if standalone {
		for env := range envs {
			roots = append(roots, filepath.Join(root, env, scope, name, "_targets"))
		}
	}
	for _, tree := range roots {
		if _, err := os.Stat(tree); os.IsNotExist(err) {
			continue
		}
		err = filepath.WalkDir(tree, func(file string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return errors.New("unexpected generated file type")
			}
			data, e := os.ReadFile(file)
			if e != nil {
				return e
			}
			next := string(data)
			for from, to := range changes {
				pattern := regexp.MustCompile(`(?m)(^|[[:space:]"']|\$appvalues/|\./src/)` + regexp.QuoteMeta(from) + `($|[[:space:]"',])`)
				next = pattern.ReplaceAllString(next, "${1}"+to+"${2}")
			}
			if next == string(data) {
				return nil
			}
			return os.WriteFile(file, []byte(next), 0644)
		})
		if err != nil {
			return 0, err
		}
	}
	marker := p.layoutFile(dir, name)
	if reverse {
		err = os.Remove(marker)
	} else {
		if err = os.MkdirAll(filepath.Dir(marker), 0755); err != nil {
			return 0, err
		}
		data, _ := json.Marshal(layoutIdentity{Target: projectName, Scope: scope, Name: name, Standalone: standalone})
		err = os.WriteFile(marker, data, 0644)
	}
	return len(changes), err
}

type focusKey struct{}

func FocusEnvironments(ctx context.Context, names map[string]bool) context.Context {
	if len(names) == 0 {
		return ctx
	}
	return context.WithValue(ctx, focusKey{}, names)
}
func EnvironmentFocus(ctx context.Context) map[string]bool {
	names, _ := ctx.Value(focusKey{}).(map[string]bool)
	return names
}

func standaloneParts(app *domain.App, native string, cluster string) []string {
	if native != "" {
		return serviceParts(app, native, cluster, app.Name)
	}
	parts := []string{app.ProjectName, app.Name, "values.yaml"}
	if cluster != "" {
		parts = append([]string{"_clusters", cluster}, parts...)
	}
	return parts
}
