package projectrelease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// Ownership lives alongside the baseline pointer in the adoption commit.
// It remains in Git between approvals, including while deployment is held.
type Ownership struct {
	Project     string      `json:"project"`
	Stage       string      `json:"stage"`
	Generation  string      `json:"generation"`
	Environment string      `json:"environment"`
	Destination Destination `json:"destination"`
	// RetiredBindings preserve the legacy writer fence after services have been
	// removed from the active delivery catalog. A retired destination can never
	// be used to publish another release.
	RetiredBindings map[string][]Binding `json:"retiredBindings,omitempty"`
	Retired         bool                 `json:"retired,omitempty"`
}

const OwnerDir = "suparship-releases/"

func (o Ownership) Path() string { return OwnerDir + o.Project + "/" + o.Stage + ".json" }

// AllBindings returns both active and historical values paths for ownership
// and legacy writer guards. Release planning uses active bindings only.
func (o Ownership) AllBindings() []Binding {
	var result []Binding
	for _, bindings := range o.Destination.Bindings {
		result = append(result, bindings...)
	}
	for _, bindings := range o.RetiredBindings {
		result = append(result, bindings...)
	}
	return result
}

// ValidMarker distinguishes an explicitly retired destination from a malformed
// empty ownership record. Tombstoned values remain exclusively protected.
func (o Ownership) ValidMarker() bool {
	if o.Retired != (len(o.Destination.Bindings) == 0) || (o.Retired && len(o.RetiredBindings) == 0) {
		return false
	}
	if !validPath(o.Destination.Pointer) || !validPath(o.Path()) || o.Destination.Pointer == o.Path() {
		return false
	}
	seen := map[string]bool{o.Path(): true, o.Destination.Pointer: true}
	for _, byID := range []map[string][]Binding{o.Destination.Bindings, o.RetiredBindings} {
		for id, entries := range byID {
			if id == "" || len(entries) == 0 {
				return false
			}
		}
	}
	for _, b := range o.AllBindings() {
		if !validPath(b.Path) || seen[b.Path] {
			return false
		}
		seen[b.Path] = true
	}
	return len(seen) > 2
}

func (o Ownership) Verify(data []byte) error {
	var existing Ownership
	if err := json.Unmarshal(data, &existing); err != nil || !existing.ValidMarker() || existing.Retired || o.Retired {
		return errors.New("destination ownership differs from approved migration")
	}
	// Historical paths are a server-maintained writer fence, not part of the
	// approved active release payload. When supplied, compare them exactly.
	if o.RetiredBindings == nil {
		existing.RetiredBindings = nil
	}
	if !reflect.DeepEqual(o, existing) {
		return errors.New("destination ownership differs from approved migration")
	}
	return nil
}

// GuardLegacy rejects staged updates to adopted paths, including deletion,
// renames and attempts to remove the ownership marker itself.
func GuardLegacy(ctx context.Context, dir string) error {
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		b, err := cmd.Output()
		return string(b), err
	}
	markers, err := run("ls-tree", "-r", "-z", "--name-only", "HEAD", "--", OwnerDir)
	if err != nil {
		// A new, unborn deployment branch cannot yet have an owner.
		if _, e := run("rev-parse", "--verify", "HEAD"); e != nil {
			return nil
		}
		return err
	}
	if markers == "" {
		return nil
	}
	protected := map[string]bool{}
	retiredStages := map[string]bool{}
	retiredPolicies := map[string]map[string]bool{}
	protectedDirs := []string{}
	protectedWorkloads := map[publisherSource]map[string]bool{}
	for _, file := range strings.Split(strings.TrimSuffix(markers, "\x00"), "\x00") {
		raw, err := run("show", "HEAD:"+file)
		var o Ownership
		if err != nil || json.Unmarshal([]byte(raw), &o) != nil || o.Path() != file || !o.ValidMarker() {
			return fmt.Errorf("invalid project ownership %s", file)
		}
		protected[file] = true
		protected[o.Destination.Pointer] = true
		for _, b := range o.AllBindings() {
			protected[b.Path] = true
			if source, ok := legacyPublisherSource(b.Path, o.Environment); ok {
				infra := path.Join(source.root, "_infra", "kargo")
				namespace := "kargo-" + source.project
				stage := source.app + "-" + o.Environment
				retiredStages[path.Join(infra, namespace+"-"+stage+"-stage.yaml")] = true
				config := path.Join(infra, namespace+"-projectconfig.yaml")
				if retiredPolicies[config] == nil {
					retiredPolicies[config] = map[string]bool{}
				}
				retiredPolicies[config][stage] = true
				// Protect the stable workload's generated Argo definitions, not
				// merely the current image values. This prevents a metadata-only
				// legacy publish from restoring the legacy Stage authorization.
				protectedDirs = append(protectedDirs, path.Join(source.root, "_composed-apps", o.Environment, source.project, source.app)+"/")
				if protectedWorkloads[source] == nil {
					protectedWorkloads[source] = map[string]bool{}
				}
				protectedWorkloads[source][o.Environment] = true
			}
		}
	}
	changes, err := run("diff", "--cached", "--no-renames", "--name-status", "-z")
	if err != nil {
		return err
	}
	fields := strings.Split(strings.TrimSuffix(changes, "\x00"), "\x00")
	if changes == "" {
		return nil
	}
	if len(fields)%2 != 0 {
		return errors.New("invalid staged Git path list")
	}
	for i := 0; i < len(fields); i += 2 {
		status, p := fields[i], fields[i+1]
		if protected[p] {
			return fmt.Errorf("project release owns %s, legacy publish blocked", p)
		}
		for _, prefix := range protectedDirs {
			if strings.HasPrefix(p, prefix) {
				return fmt.Errorf("project release owns %s, legacy publish blocked", p)
			}
		}
		for source, envs := range protectedWorkloads {
			for env := range envs {
				if source.ownsEnvPath(p, env) {
					return fmt.Errorf("project release owns %s, legacy publish blocked", p)
				}
			}
		}
		// Deleting an accidentally recreated Stage is safe. Creating or
		// updating one can restore a competing writer even if image values
		// are already byte-identical and therefore absent from the Git diff.
		if retiredStages[p] && status != "D" {
			return fmt.Errorf("project release retired legacy Stage %s", p)
		}
		if stages := retiredPolicies[p]; len(stages) > 0 && status != "D" {
			raw, err := run("show", ":"+p)
			if err != nil {
				return err
			}
			if err := guardRetiredPolicies(raw, stages); err != nil {
				return fmt.Errorf("legacy ProjectConfig %s: %w", p, err)
			}
		}
	}
	return nil
}

// Identify generated stable values layouts without guessing arbitrary custom
// binding paths. Existing ownership records already contain these paths,
// including mapped logical projects whose physical project name differs.
type publisherSource struct {
	root, project, app string
}

func legacyPublisherSource(bindingPath, env string) (publisherSource, bool) {
	parts := strings.Split(bindingPath, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if (parts[i] != "envs" && parts[i] != "envs-external") || i+1 >= len(parts) || parts[i+1] != env {
			continue
		}
		rest := parts[i+2:]
		if len(rest) >= 2 && rest[0] == "_clusters" && rest[1] != "" {
			rest = rest[2:]
		}
		if len(rest) == 4 && rest[1] == "services" && rest[3] == "values.yaml" {
			return publisherSource{root: strings.Join(parts[:i], "/"), project: rest[0], app: "services"}, true
		}
		if (len(rest) != 3 && len(rest) != 5) || rest[len(rest)-1] != "values.yaml" ||
			(len(rest) == 5 && rest[2] != "components") || rest[0] == "" || rest[1] == "" {
			continue
		}
		return publisherSource{root: strings.Join(parts[:i], "/"), project: rest[0], app: rest[1]}, true
	}
	return publisherSource{}, false
}

// Recognize both chart layouts and every cluster target. A legacy publisher
// must not be able to introduce a new target alongside an adopted one.
func (source publisherSource) ownsEnvPath(file, env string) bool {
	for _, tree := range []string{"envs", "envs-external"} {
		prefix := path.Join(source.root, tree, env) + "/"
		if !strings.HasPrefix(file, prefix) {
			continue
		}
		rest := strings.Split(strings.TrimPrefix(file, prefix), "/")
		if len(rest) >= 2 && rest[0] == "_clusters" {
			rest = rest[2:]
		}
		if len(rest) >= 3 && rest[0] == source.project && rest[1] == source.app {
			return true
		}
	}
	return false
}

func guardRetiredPolicies(raw string, retired map[string]bool) error {
	var config struct {
		Spec struct {
			PromotionPolicies []struct {
				Stage                string `yaml:"stage"`
				AutoPromotionEnabled bool   `yaml:"autoPromotionEnabled"`
			} `yaml:"promotionPolicies"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(raw), &config); err != nil {
		return err
	}
	for _, policy := range config.Spec.PromotionPolicies {
		if retired[policy.Stage] && policy.AutoPromotionEnabled {
			return fmt.Errorf("cannot enable retired legacy Stage %s", policy.Stage)
		}
	}
	return nil
}

// exclusiveOwnership fails closed if a second adopted destination claims any
// of the files this request can write, even if both logical projects share
// the same underlying repository and branch.
func (r repo) exclusiveOwnership(revision string, owner Ownership) error {
	// Use the persisted owner's historical paths even when the approval only
	// contains its active destination.
	raw, err := r.read(revision, owner.Path())
	if err != nil {
		return err
	}
	var persisted Ownership
	if json.Unmarshal(raw, &persisted) != nil || !persisted.ValidMarker() {
		return errors.New("invalid project ownership")
	}
	protected := map[string]bool{owner.Destination.Pointer: true, owner.Path(): true}
	for _, binding := range persisted.AllBindings() {
		protected[binding.Path] = true
	}
	paths, err := r.git(nil, "ls-tree", "-r", "-z", "--name-only", revision, "--", OwnerDir)
	if err != nil {
		return err
	}
	for _, path := range strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00") {
		if path == "" || path == owner.Path() {
			continue
		}
		raw, err := r.read(revision, path)
		if err != nil {
			return err
		}
		var other Ownership
		if json.Unmarshal(raw, &other) != nil || other.Path() != path || !other.ValidMarker() {
			return fmt.Errorf("invalid project ownership %s", path)
		}
		if protected[path] || protected[other.Destination.Pointer] {
			return fmt.Errorf("overlapping deployment ownership at %s", path)
		}
		for _, binding := range other.AllBindings() {
			if protected[binding.Path] {
				return fmt.Errorf("overlapping deployment ownership at %s", binding.Path)
			}
		}
	}
	return nil
}
