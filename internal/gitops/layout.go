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
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

type LayoutPlan struct {
	Workspace       bool     `json:"workspace,omitempty"`
	CreatedNative   bool     `json:"createdNative,omitempty"`
	Delivery        string   `json:"delivery,omitempty"`
	DeliveryPending bool     `json:"deliveryPending,omitempty"`
	DeliveryReverse bool     `json:"deliveryReverse,omitempty"`
	Head            string   `json:"-"`
	Dedicated       bool     `json:"dedicated"`
	Paused          bool     `json:"paused,omitempty"`
	Isolated        bool     `json:"isolated"`
	CanUpgrade      bool     `json:"canUpgrade"`
	Target          string   `json:"target"`
	Standalone      bool     `json:"standalone"`
	Native          bool     `json:"native"`
	Revision        string   `json:"revision"`
	Branches        []string `json:"branches"`
	Values          int      `json:"values"`
}
type layoutIdentity struct {
	CreatedNative bool   `json:"createdNative,omitempty"`
	Workspace     bool   `json:"workspace,omitempty"`
	Dedicated     bool   `json:"dedicated,omitempty"`
	Isolated      bool   `json:"isolated,omitempty"`
	Target        string `json:"target,omitempty"`
	Standalone    bool   `json:"standalone,omitempty"`
	Scope         string `json:"sourceScope"`
	Name          string `json:"project"`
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

// Never infer layout from ServiceApplications alone. Existing deployments
// may already have split Applications pointing at the original values tree.
func (p *Publisher) ensureServiceLayout(dir string, app *domain.App) error {
	if !app.Spec.ServiceLayout {
		return nil
	}
	if len(validation.IsDNS1123Label(app.Name)) != 0 || len(validation.IsDNS1123Label(app.ProjectName)) != 0 {
		return errors.New("invalid service project identity")
	}
	marker := p.layoutFile(dir, app.Name)
	if info, err := os.Lstat(marker); !os.IsNotExist(err) {
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("invalid project layout marker")
		}
		native, err := p.nativeLayout(dir, app.ProjectName, app.Name)
		if err != nil || native != app.Name {
			return errors.New("project layout already owned")
		}
		return nil
	}
	for _, tree := range []string{"envs", "envs-external"} {
		for _, base := range []string{"*", "*/_clusters/*"} {
			for _, suffix := range []string{app.Name + "/services", app.Name + "/project.yaml", app.ProjectName + "/" + app.Name} {
				matches, err := filepath.Glob(p.outputDir(dir, tree, base, suffix))
				if err != nil || len(matches) > 0 {
					return errors.New("project values already exist; review migration before publishing")
				}
			}
		}
	}
	data, err := json.Marshal(layoutIdentity{Scope: app.ProjectName, Name: app.Name, Target: app.Name, Workspace: true, CreatedNative: true, Isolated: true})
	if err != nil {
		return err
	}
	return p.writeFile(marker, data)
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

// Prepare in detached worktrees. Publish a pause fence before the atomic
// branch transfer so retiring Applications cannot cascade-delete workloads.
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
		plan.Isolated = plan.Native && p.isolated(dir, name)
		plan.Dedicated = plan.Isolated && p.dedicated(dir, name)
		desired, identity := ctx.Value(identityKey{}).(bool)
		if identity && (!plan.Isolated || desired == plan.Dedicated) {
			return errors.New("project identity changed")
		}
		if plan.Dedicated && !identity && review != "" {
			return errors.New("restore source identity first")
		}
		groups, err := p.groups(dir, scope, name)
		if err != nil {
			return err
		}
		for _, g := range groups {
			plan.Paused = plan.Paused || g.paused
		}
		// Workspace projects created before service paths already have one
		// Application per service. Move references without a second split or
		// an Argo ownership handoff.
		split := len(groups) > 0
		for _, g := range groups {
			if g.sources[g.path] != nil {
				split = false
			}
		}
		workspace := split && !plan.Native
		if plan.Native {
			data, err := os.ReadFile(p.layoutFile(dir, name))
			var marker layoutIdentity
			if err != nil || json.Unmarshal(data, &marker) != nil {
				return errors.New("invalid layout identity")
			}
			workspace = marker.Workspace
			plan.CreatedNative = marker.CreatedNative
		}
		plan.Workspace = workspace
		if workspace && ctx.Value(upgradeKey{}) == "combine" {
			return errors.New("workspace services require separate Applications")
		}
		plan.CanUpgrade = !workspace && plan.Native && !plan.Isolated && len(groups) > 0
		upgrade := plan.CanUpgrade && ctx.Value(upgradeKey{}) == "split"
		combine := plan.Isolated && ctx.Value(upgradeKey{}) == "combine"
		topologyOnly := upgrade || combine || identity || plan.Dedicated
		h := &Handoff{Old: map[string]string{}, New: map[string]string{}, Targets: map[string][]string{}}
		adopt := !workspace && len(groups) > 0 && (!plan.Native || upgrade) && target != scope && target != "default"
		if identity || adopt {
			h.Project = target
		}
		var prepared string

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
			defer func() { _, _ = layoutGit(context.Background(), dir, "worktree", "remove", "--force", tmp) }()
			if err := p.checkCheckout(tmp); err != nil {
				return err
			}
			if branch == p.cfg.Branch {
				plan.Head = sha
				delivery, _, routeErr := p.deliveryProject(tmp, scope, name)
				if routeErr != nil {
					return routeErr
				}
				files, e := p.pipelineFiles(tmp, delivery, scope, name)
				if e != nil {
					return e
				}
				if len(files) > 0 && len(owners) == 0 {
					plan.Delivery = delivery
				}
				if data, e := os.ReadFile(p.deliveryFile(tmp, scope, name)); e == nil {
					var pending DeliveryTransfer
					if json.Unmarshal(data, &pending) != nil {
						return errors.New("invalid delivery transfer")
					}
					plan.DeliveryPending = true
					plan.DeliveryReverse = pending.To == scope
				} else if !os.IsNotExist(e) {
					return e
				}
				if review != "" && (plan.DeliveryPending || delivery != scope) {
					return errors.New("restore delivery before changing identity")
				}
			}
			main := branch == p.cfg.Branch
			change := main && (!workspace || identity) && len(groups) > 0 && (!plan.Native || plan.Isolated || upgrade)
			if change && review != "" {
				if err = p.pauseGroups(tmp, scope, name, h); err != nil {
					return err
				}
				if len(h.Old) > 0 {
					if p.cfg.Handoff == nil {
						return errors.New("Argo handoff unavailable")
					}
					// Publish the AppProject with the pause fence. The composed
					// parents reconcile independently of the infrastructure root.
					if identity && desired || adopt {
						h.Preparing = true
						if err = p.applyIdentity(tmp, scope, name, target, false, h); err != nil {
							return err
						}
						h.Preparing = false
						if _, err = layoutGit(ctx, tmp, "add", "-Af", "."); err != nil {
							return err
						}
					}
					if _, err = layoutGit(ctx, tmp, "-c", "user.name=suparship", "-c", "user.email=suparship@localhost", "commit", "--allow-empty", "-am", "Pause Argo reconciliation for "+scope+"/"+name); err != nil {
						return err
					}
					prepared, err = layoutGit(ctx, tmp, "rev-parse", "HEAD")
					if err != nil {
						return err
					}
					if _, err = layoutGit(ctx, tmp, "restore", "--source="+sha, "--staged", "--worktree", "."); err != nil {
						return err
					}
				}
			}
			if topologyOnly && !main {
				for _, o := range owners {
					if o.Destination.Branch == branch {
						revisions = append(revisions, ReleaseConfigRevision{o.Project, o.Stage, branch, sha, sha})
					}
				}
				continue
			}
			count := 0
			moves := map[string]string{}
			if plan.CreatedNative && !topologyOnly {
				if review != "" {
					return errors.New("new projects have no previous layout")
				}
				continue
			}
			if !topologyOnly {
				count, err = p.moveLayoutFiles(tmp, app, plan.Native, target, moves)
			}
			if err == nil && identity && main {
				err = p.applyIdentity(tmp, scope, name, target, !desired, h)
			} else if err == nil && change && !plan.Dedicated {
				err = p.transformGroups(tmp, scope, name, plan.Isolated, h)
				if err == nil && adopt {
					h.New = map[string]string{}
					err = p.applyIdentity(tmp, scope, name, target, false, h)
				}
			}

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
				if (workspace && !plan.Native) || (change && (identity || !plan.Isolated || combine)) {
					if workspace && !plan.Native {
						marker.Workspace = true
						marker.Isolated = true
					} else if identity {
						marker.Dedicated = desired
					} else {
						marker.Isolated = !plan.Isolated
						marker.Dedicated = adopt
					}
					data, err = json.Marshal(marker)
					if err != nil {
						return err
					}
					if err = os.WriteFile(p.layoutFile(tmp, name), data, 0644); err != nil {
						return err
					}
				}
			}
			if review == "" && !workspace {
				continue
			}
			if _, err = layoutGit(ctx, tmp, "add", "-Af", "."); err != nil {
				return err
			}
			if workspace && !topologyOnly {
				if err = p.updateMovedInventory(ctx, tmp, moves); err != nil {
					return err
				}
			}
			if review == "" {
				continue
			}
			if _, err = layoutGit(ctx, tmp, "-c", "user.name=suparship", "-c", "user.email=suparship@localhost", "commit", "-m", fmt.Sprintf("Move %s/%s to %s layout", scope, name, map[bool]string{true: "Classic", false: "service"}[plan.Native && !topologyOnly])); err != nil {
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
			if main && prepared != "" {
				sha = prepared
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
		if prepared != "" {
			if identity || adopt {
				h.Preflight = true
				if err = p.cfg.Handoff(ctx, h, false); err != nil {
					return err
				}
				h.Preflight = false
			}
			ref := "refs/heads/" + p.cfg.Branch
			if _, err = layoutGit(ctx, dir, "push", "--force-with-lease="+ref+":"+heads[p.cfg.Branch], "origin", prepared+":"+ref); err != nil {
				return err
			}
			if err = p.cfg.Handoff(ctx, h, false); err != nil {
				return err
			}
		}
		_, err = layoutGit(ctx, dir, append(append(push, "origin"), refs...)...)
		if err != nil {
			return err
		}
		if prepared != "" {
			if err = p.cfg.Handoff(ctx, h, true); err != nil {
				return err
			}
			ctx = WithHandoff(ctx, h)
			// Original Kargo pipelines have no release ownership file. Their
			// last Promotion still checks retired names after the Stage changes.
			for env, stage := range h.Stages {
				if _, managed := owners[env]; !managed {
					revisions = append(revisions, ReleaseConfigRevision{Project: scope, Stage: stage})
				}
			}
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
	return p.moveLayoutFiles(dir, app, reverse, projectName, map[string]string{})
}
func (p *Publisher) moveLayoutFiles(dir string, app *domain.App, reverse bool, projectName string, changes map[string]string) (int, error) {
	scope, name := app.ProjectName, app.Name
	native, err := p.nativeLayout(dir, scope, name)
	if err != nil || (native != "") != reverse || (reverse && native != projectName) {
		return 0, errors.New("inconsistent branch layout")
	}
	if err := p.checkCheckout(dir); err != nil {
		return 0, err
	}
	root := p.outputDir(dir, "envs")

	envs := map[string]bool{}
	standalone, composed := false, false
	if reverse {
		var marker layoutIdentity
		b, e := os.ReadFile(p.layoutFile(dir, name))
		if e != nil || json.Unmarshal(b, &marker) != nil {
			return 0, errors.New("invalid layout identity")
		}
		standalone = marker.Standalone && !marker.Workspace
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
			return ErrMigrationTarget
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
			// Higher environments may have a Stage before their first
			// promotion creates values. Rewrite only this project's exact
			// yaml-update paths, including per-cluster destinations.
			if !standalone && filepath.Dir(file) == p.outputDir(dir, "_infra", "kargo") && strings.HasSuffix(file, "-stage.yaml") {
				var stage KargoStage
				if yaml.Unmarshal(data, &stage) == nil && stage.Kind == "Stage" && stage.Metadata.Labels[labelApp] == name && stage.Metadata.Labels[labelProject] == scope {
					env := stage.Metadata.Labels[labelEnv]
					prefix := "./src/" + p.relativeOutputPath("envs", env) + "/"
					pattern := regexp.MustCompile(`(?m)^(\s*path: ` + regexp.QuoteMeta(prefix) + `(?:_clusters/[^/\s]+/)?)` + regexp.QuoteMeta(path.Join(oldRoot...)) + `(/[^/\s]+/values\.yaml)$`)
					next = pattern.ReplaceAllString(next, "${1}"+path.Join(newRoot...)+"${2}")
				}
			}
			for env := range envs {
				if file != p.outputDir(dir, "_infra", "kargo", KargoNamespaceForProject(scope)+"-"+name+"-"+env+"-stage.yaml") {
					continue
				}
				old, newMsg := promotionMessage(scope, name, "", env), promotionMessage(scope, name, projectName, env)
				if reverse {
					old, newMsg = newMsg, old
				}
				next = strings.ReplaceAll(next, "message: "+old+"\n", "message: "+newMsg+"\n")
			}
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
		name := app.Name
		if app.Spec.ServiceLayout && len(app.Spec.Components) == 1 {
			name = app.Spec.Components[0].Name
		}
		return serviceParts(app, native, cluster, name)
	}
	parts := []string{app.ProjectName, app.Name, "values.yaml"}
	if cluster != "" {
		parts = append([]string{"_clusters", cluster}, parts...)
	}
	return parts
}

var ErrMigrationTarget = errors.New("destination service tree already exists")
var ErrMigrationLink = errors.New("symlink in migration checkout")

func (p *Publisher) checkCheckout(dir string) error {
	// Tool metadata may contain links. Never traverse it unless it contains
	// the configured GitOps output. Keep checking the directory itself.
	sub := filepath.ToSlash(filepath.Clean(normalizeSubPath(p.cfg.SubPath)))
	return filepath.WalkDir(dir, func(file string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			rel, _ := filepath.Rel(dir, file)
			return fmt.Errorf("%w: %s", ErrMigrationLink, rel)
		}
		if d.IsDir() && file == filepath.Join(dir, ".claude") && sub != ".claude" && !strings.HasPrefix(sub, ".claude/") {
			return filepath.SkipDir
		}
		return nil
	})
}
