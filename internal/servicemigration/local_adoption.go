package servicemigration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/suparcloud/suparship/internal/projectrelease"
)

type localGit struct {
	ctx   context.Context
	dir   string
	index string
}

func (g localGit) run(input []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(g.ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = g.dir
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	if g.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+g.index)
	}
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

func validAdoptionPath(p string) bool {
	return safeGitPath.MatchString(p) && path.Clean(p) == p && !strings.Contains(p, "..")
}

func checkLocalBranch(g localGit, branch, base string) error {
	if !commitSHA.MatchString(base) || branch == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch or commit")
	}
	ref := "refs/heads/" + branch
	if _, err := g.run(nil, "check-ref-format", ref); err != nil {
		return err
	}
	out, err := g.run(nil, "rev-parse", "--verify", ref)
	if err != nil || strings.TrimSpace(string(out)) != base {
		return fmt.Errorf("local deployment branch changed")
	}
	worktrees, err := g.run(nil, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(worktrees), "\n") {
		if line == "branch "+ref {
			return fmt.Errorf("deployment branch is checked out; detach it or use a local bare clone")
		}
	}
	return nil
}

// CommitAdoption records the reviewed baseline and ownership as one local
// commit. It never checks out, pushes, or changes the working tree. The
// CLI reruns preflight and requires byte-equivalent reviewed content first.
func CommitAdoption(ctx context.Context, checkout string, preflight GitPreflight) (string, error) {
	d, o := preflight.Destination, preflight.Ownership
	if len(preflight.Blockers) > 0 || len(preflight.RequiredPins) > 0 || preflight.Verified || preflight.Generation == "" || o.Generation != preflight.Generation || o.Project != preflight.Baseline.Project || o.Path() != preflight.OwnershipPath || !reflect.DeepEqual(o.Destination, d) ||
		!validAdoptionPath(o.Path()) || !validAdoptionPath(d.Pointer) || o.Path() == d.Pointer || preflight.ReleaseID != preflight.Baseline.ID() {
		return "", fmt.Errorf("preflight is blocked or has inconsistent adoption metadata")
	}
	if err := preflight.Baseline.Validate(); err != nil {
		return "", err
	}
	if len(preflight.Baseline.Services) != len(d.Bindings) {
		return "", fmt.Errorf("baseline and binding service sets differ")
	}
	protected := map[string]bool{o.Path(): true, d.Pointer: true, d.Manifest: true}
	for id := range preflight.Baseline.Services {
		if len(d.Bindings[id]) == 0 {
			return "", fmt.Errorf("missing service bindings")
		}
		for _, b := range d.Bindings[id] {
			if !validAdoptionPath(b.Path) || protected[b.Path] {
				return "", fmt.Errorf("invalid or duplicate protected path")
			}
			protected[b.Path] = true
		}
	}
	g := localGit{ctx: ctx, dir: checkout}
	if err := checkLocalBranch(g, d.Branch, preflight.Base); err != nil {
		return "", err
	}
	existing, err := g.run(nil, "ls-tree", "-r", "-z", "--name-only", preflight.Base, "--", projectrelease.OwnerDir)
	if err != nil {
		return "", err
	}
	for _, file := range strings.Split(strings.TrimSuffix(string(existing), "\x00"), "\x00") {
		if file == "" {
			continue
		}
		raw, err := g.run(nil, "show", preflight.Base+":"+file)
		var owner projectrelease.Ownership
		if err != nil || json.Unmarshal(raw, &owner) != nil || owner.Path() != file || !owner.ValidMarker() {
			return "", fmt.Errorf("invalid existing ownership marker %s", file)
		}
		if protected[owner.Path()] || protected[owner.Destination.Pointer] {
			return "", fmt.Errorf("overlapping existing ownership marker %s", file)
		}
		for _, b := range owner.AllBindings() {
			if protected[b.Path] {
				return "", fmt.Errorf("values path already owned: %s", b.Path)
			}
		}
	}
	for _, p := range []string{o.Path(), d.Pointer} {
		entry, err := g.run(nil, "ls-tree", preflight.Base, "--", p)
		if err != nil || len(entry) > 0 {
			return "", fmt.Errorf("adoption path already exists or cannot be checked: %s", p)
		}
	}
	owner, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return "", err
	}
	pointer, err := preflight.BaselinePointer()
	if err != nil {
		return "", err
	}
	return commitLocal(g, d.Branch, preflight.Base, "Adopt project service ownership "+o.Project+"/"+o.Stage, map[string][]byte{o.Path(): owner, d.Pointer: pointer}, false)
}

// RelinquishOwnership reverts only an unused adoption commit. Every protected
// file must be unchanged on the entire ancestry since adoption, even if a
// later commit would otherwise restore identical content.
func RelinquishOwnership(ctx context.Context, checkout, project, stage, branch, base, adoption string) (string, error) {
	g := localGit{ctx: ctx, dir: checkout}
	if err := checkLocalBranch(g, branch, base); err != nil {
		return "", err
	}
	if !commitSHA.MatchString(adoption) || strings.Contains(project, "/") || strings.Contains(stage, "/") {
		return "", fmt.Errorf("invalid project, stage or adoption commit")
	}
	ownerPath := (projectrelease.Ownership{Project: project, Stage: stage}).Path()
	if !validAdoptionPath(ownerPath) {
		return "", fmt.Errorf("invalid ownership path")
	}
	raw, err := g.run(nil, "show", adoption+":"+ownerPath)
	if err != nil {
		return "", fmt.Errorf("adoption ownership marker missing")
	}
	var o projectrelease.Ownership
	if json.Unmarshal(raw, &o) != nil || o.Path() != ownerPath || o.Project != project || o.Stage != stage || o.Destination.Branch != branch || o.Generation == "" || !validAdoptionPath(o.Destination.Pointer) || o.Destination.Pointer == ownerPath {
		return "", fmt.Errorf("invalid adoption ownership marker")
	}
	d := o.Destination
	parentLine, err := g.run(nil, "rev-list", "--parents", "-n", "1", adoption)
	if err != nil || len(strings.Fields(string(parentLine))) != 2 {
		return "", fmt.Errorf("adoption must have a single parent")
	}
	parent := strings.Fields(string(parentLine))[1]
	if err := verifyChangedPaths(g, parent, adoption, map[string][]byte{ownerPath: nil, d.Pointer: nil}, "A"); err != nil {
		return "", err
	}
	pointer, err := g.run(nil, "show", adoption+":"+d.Pointer)
	if err != nil {
		return "", fmt.Errorf("adoption baseline missing")
	}
	var baseline projectrelease.Snapshot
	if json.Unmarshal(pointer, &baseline) != nil || baseline.Project != project || baseline.Validate() != nil {
		return "", fmt.Errorf("invalid adoption baseline")
	}
	if _, err := g.run(nil, "merge-base", "--is-ancestor", adoption, base); err != nil {
		return "", fmt.Errorf("adoption is not in deployment branch history")
	}
	protected := []string{ownerPath, d.Pointer}
	seen := map[string]bool{ownerPath: true, d.Pointer: true}
	for _, bindings := range d.Bindings {
		for _, binding := range bindings {
			if !validAdoptionPath(binding.Path) || seen[binding.Path] {
				return "", fmt.Errorf("invalid protected path")
			}
			seen[binding.Path] = true
			protected = append(protected, binding.Path)
		}
	}
	if len(d.Bindings) == 0 {
		return "", fmt.Errorf("adoption contains no protected workload bindings")
	}
	args := append([]string{"rev-list", "--full-history", adoption + ".." + base, "--"}, protected...)
	changed, err := g.run(nil, args...)
	if err != nil || len(bytes.TrimSpace(changed)) != 0 {
		return "", fmt.Errorf("protected paths changed after adoption; delivery recovery required")
	}
	// Also compare current blobs to adoption; this covers ancestry complexity.
	for _, p := range protected {
		old, err := g.run(nil, "ls-tree", adoption, "--", p)
		if err != nil || len(old) == 0 {
			return "", fmt.Errorf("invalid original protected path")
		}
		current, err := g.run(nil, "ls-tree", base, "--", p)
		if err != nil || !bytes.Equal(old, current) {
			return "", fmt.Errorf("protected path differs from adoption")
		}
	}
	return commitLocal(g, branch, base, "Relinquish unused project service ownership "+project+"/"+stage, map[string][]byte{ownerPath: nil, d.Pointer: nil}, true)
}

func commitLocal(g localGit, branch, base, message string, files map[string][]byte, deleting bool) (string, error) {
	dir, err := os.MkdirTemp("", "suparship-adoption-index-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	g.index = filepath.Join(dir, "index")
	if _, err := g.run(nil, "read-tree", base); err != nil {
		return "", err
	}
	for p, content := range files {
		if deleting {
			if _, err := g.run(nil, "update-index", "--force-remove", "--", p); err != nil {
				return "", err
			}
			continue
		}
		id, err := g.run(content, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		if _, err := g.run(nil, "update-index", "--add", "--cacheinfo", "100644", strings.TrimSpace(string(id)), p); err != nil {
			return "", err
		}
	}
	tree, err := g.run(nil, "write-tree")
	if err != nil {
		return "", err
	}
	raw, err := g.run(nil, "commit-tree", strings.TrimSpace(string(tree)), "-p", base, "-m", message)
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(string(raw))
	status := "A"
	if deleting {
		status = "D"
	}
	if err := verifyChangedPaths(g, base, commit, files, status); err != nil {
		return "", err
	}
	if err := checkLocalBranch(g, branch, base); err != nil {
		return "", err
	}
	if _, err := g.run(nil, "update-ref", "-m", message, "refs/heads/"+branch, commit, base); err != nil {
		return "", fmt.Errorf("deployment branch changed or could not be updated: %w", err)
	}
	return commit, nil
}

func verifyChangedPaths(g localGit, base, commit string, files map[string][]byte, status string) error {
	out, err := g.run(nil, "diff-tree", "--no-commit-id", "--no-renames", "--name-status", "-r", "-z", base, commit)
	if err != nil {
		return err
	}
	actual := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	expected := make([]string, 0, len(files))
	for p := range files {
		expected = append(expected, status+"\x00"+p)
	}
	var pairs []string
	if len(actual)%2 != 0 {
		return fmt.Errorf("unexpected Git diff")
	}
	for i := 0; i < len(actual); i += 2 {
		pairs = append(pairs, actual[i]+"\x00"+actual[i+1])
	}
	sort.Strings(expected)
	sort.Strings(pairs)
	if !reflect.DeepEqual(expected, pairs) {
		return fmt.Errorf("commit changes unexpected paths")
	}
	return nil
}
