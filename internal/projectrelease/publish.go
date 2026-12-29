package projectrelease

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Binding is configured by the operator, never by a candidate manifest.
// Key paths are literal YAML mapping keys. Each target must pin a digest.
type Binding struct {
	StagingStage    string   `json:"stagingStage,omitempty"`
	ActivationChart string   `json:"activationChart,omitempty"`
	TagDigest       bool     `json:"tagDigest,omitempty"`
	Path            string   `json:"path"`
	Repository      []string `json:"repository"`
	Digest          []string `json:"digest"`
	Tag             []string `json:"tag,omitempty"`
}

type Destination struct {
	Retained      []string             `json:"retained,omitempty"`
	Repo          string               `json:"repo"`
	Branch        string               `json:"branch"`
	ReleaseBranch string               `json:"releaseBranch"`
	Manifest      string               `json:"manifest"`
	Pointer       string               `json:"pointer"`
	Bindings      map[string][]Binding `json:"bindings"`
	Groups        [][]string           `json:"groups,omitempty"`
}

type Request struct {
	Selected  []string `json:"selected,omitempty"`
	Operation string   `json:"operation"`
	Base      string   `json:"base"`
	Revision  string   `json:"revision"`
	ID        string   `json:"id"`
	Project   string   `json:"project"`
}

type Result struct {
	Commit    string   `json:"commit"`
	Changed   []string `json:"changed"`
	Recovered bool     `json:"recovered,omitempty"`
}

var sha = regexp.MustCompile("^[0-9a-f]{40}$")
var ErrStale = errors.New("deployment branch changed, replan required")

type repo struct {
	context.Context
	dir string
}

func (r repo) git(input []byte, args ...string) (string, error) {
	data, err := r.raw(input, args...)
	return strings.TrimSuffix(string(data), "\n"), err
}

func (r repo) raw(input []byte, args ...string) ([]byte, error) {
	c := exec.CommandContext(r.Context, "git", args...)
	c.Dir = r.dir
	// Ignore inherited worktree and index overrides (for example, in a Git hook).
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		switch name {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
			continue
		}
		c.Env = append(c.Env, v)
	}
	c.Env = append(c.Env, "GIT_TERMINAL_PROMPT=0")
	c.Stdin = bytes.NewReader(input)
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

func validPath(p string) bool {
	return identifier.MatchString(p) && path.Clean(p) == p && !strings.Contains(p, "..")
}

func (r repo) read(rev, p string) ([]byte, error) {
	if !validPath(p) {
		return nil, errors.New("unsafe release path")
	}
	entry, e := r.git(nil, "ls-tree", rev, "--", p)
	if e != nil || !strings.HasPrefix(entry, "100644 blob ") {
		return nil, fmt.Errorf("missing or non-regular file %s", p)
	}
	obj := strings.Fields(entry)[2]
	return r.raw(nil, "cat-file", "blob", obj)
}

func (r repo) write(p string, b []byte) error {
	oid, e := r.git(b, "hash-object", "-w", "--stdin")
	if e != nil {
		return e
	}
	_, e = r.git(nil, "update-index", "--cacheinfo", "100644", oid, p)
	return e
}

func decodeSnapshot(data []byte) (Snapshot, error) {
	var s Snapshot
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, err
	}
	if d.Decode(new(any)) != io.EOF {
		return s, errors.New("trailing release content")
	}
	return s, s.Validate()
}

// VerifyBoundArtifact checks that a values document contains the exact
// repository and immutable image pin described by the approved baseline.
func VerifyBoundArtifact(data []byte, b Binding, artifact Artifact) error {
	_, err := patch(data, b, artifact, artifact)
	return err
}

func patch(data []byte, b Binding, old, next Artifact) ([]byte, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&doc) != nil || len(doc.Content) != 1 || dec.Decode(new(yaml.Node)) != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	check := func(keys []string, from, to string) error {
		n := doc.Content[0]
		for _, k := range keys {
			if n.Kind != yaml.MappingNode {
				return errors.New("expected mapping")
			}
			var child *yaml.Node
			for i := 0; i < len(n.Content); i += 2 {
				if n.Content[i].Value == k {
					if child != nil {
						return errors.New("ambiguous YAML path")
					}
					child = n.Content[i+1]
				}
			}
			if child == nil {
				return errors.New("missing image field")
			}
			n = child
		}
		if len(keys) == 0 || n.Kind != yaml.ScalarNode || n.Anchor != "" || n.ShortTag() != "!!str" || n.Value != from {
			return errors.New("image field drift or unsupported binding")
		}
		n.Value = to
		return nil
	}
	if err := check(b.Repository, old.Image, next.Image); err != nil {
		return nil, err
	}
	if b.TagDigest {
		if len(b.Digest) != 0 || old.Tag == "" || next.Tag == "" {
			return nil, errors.New("tagDigest requires tags and no separate digest field")
		}
		if err := check(b.Tag, old.Tag+"@"+old.Digest, next.Tag+"@"+next.Digest); err != nil {
			return nil, err
		}
	} else {
		if err := check(b.Digest, old.Digest, next.Digest); err != nil {
			return nil, err
		}
		if len(b.Tag) > 0 {
			if next.Tag == "" {
				return nil, errors.New("missing image tag")
			}
			if err := check(b.Tag, old.Tag, next.Tag); err != nil {
				return nil, err
			}
		} else if old.Tag != next.Tag {
			return nil, errors.New("tag changed without binding")
		}
	}
	if old == next {
		return data, nil
	}
	return yaml.Marshal(&doc)
}

// Publish builds a tree in a private bare repository. No repository files
// are executed or checked out. Only call after authenticating and approving
// the exact operation. The deployment branch must prohibit rewinds/deletion.
func Publish(ctx context.Context, d Destination, q Request) (Result, error) {
	return publish(ctx, d, q, nil, func() error { return nil })
}

// PublishChecked revalidates authorization immediately before publication.
func PublishChecked(ctx context.Context, o Ownership, q Request, check func() error) (Result, error) {
	return publish(ctx, o.Destination, q, &o, check)
}
func publish(ctx context.Context, d Destination, q Request, owner *Ownership, check func() error) (Result, error) {
	var result Result
	if !sha.MatchString(q.Base) || !sha.MatchString(q.Revision) || !identifier.MatchString(q.Operation) || d.Branch == d.ReleaseBranch || !validPath(d.Pointer) || !validPath(d.Manifest) || d.Repo == "" || strings.HasPrefix(d.Repo, "-") {
		return result, errors.New("invalid publication parameters")
	}
	dir, e := os.MkdirTemp("", "suparship-publish-*")
	if e != nil {
		return result, e
	}
	defer os.RemoveAll(dir)
	r := repo{ctx, dir}
	if _, e = r.git(nil, "init", "--bare", "--quiet"); e != nil {
		return result, e
	}
	for _, branch := range []string{d.Branch, d.ReleaseBranch} {
		if _, e = r.git(nil, "check-ref-format", "refs/heads/"+branch); e != nil {
			return result, e
		}
	}
	ref := "refs/heads/" + d.Branch
	if _, e = r.git(nil, "fetch", "--no-tags", d.Repo, ref+":refs/heads/destination", "refs/heads/"+d.ReleaseBranch+":refs/heads/releases"); e != nil {
		return result, e
	}
	if _, e = r.git(nil, "merge-base", "--is-ancestor", q.Revision, "refs/heads/releases"); e != nil {
		return result, errors.New("unreachable release")
	}
	head, e := r.git(nil, "rev-parse", "refs/heads/destination")
	if e != nil {
		return result, e
	}
	read := func(rev, file string) (Snapshot, error) {
		data, err := r.read(rev, file)
		if err != nil {
			return Snapshot{}, err
		}
		return decodeSnapshot(data)
	}
	if owner != nil {
		data, err := r.read(q.Base, owner.Path())
		if err != nil {
			return result, err
		}
		if err = owner.Verify(data); err != nil {
			return result, err
		}
		if err = r.exclusiveOwnership(q.Base, *owner); err != nil {
			return result, err
		}
	}
	base, e := read(q.Base, d.Pointer)
	if e != nil {
		return result, e
	}
	target, e := read(q.Revision, d.Manifest)
	if e != nil {
		return result, e
	}
	change, e := d.Plan(base, target, q.Selected)
	if e != nil {
		return result, e
	}
	if change.ID != q.ID || target.ID() != q.ID || target.Project != q.Project || len(target.Services) != len(d.Bindings) {
		return result, errors.New("unexpected release or mapping")
	}
	pending, err := r.activations(q.Base, d, q.Selected, &change)
	if err != nil {
		return result, err
	}
	if len(pending) > 0 && owner == nil {
		return result, errors.New("initial deployment requires checked Kargo publication")
	}
	result.Changed = change.Changed
	if _, e = r.git(nil, "read-tree", q.Base); e != nil {
		return result, e
	}
	for _, b := range pending {
		if err := r.activate(q.Base, b); err != nil {
			return result, err
		}
	}
	seen := map[string]bool{d.Pointer: true}
	for id, a := range base.Services {
		if len(d.Bindings[id]) == 0 {
			return result, fmt.Errorf("no target for %s", id)
		}
		for _, b := range d.Bindings[id] {
			if seen[b.Path] {
				return result, errors.New("duplicate destination file")
			}
			seen[b.Path] = true
			data, err := r.read(q.Base, b.Path)
			if err != nil {
				return result, err
			}
			out, err := patch(data, b, a, target.Services[id])
			if err != nil {
				return result, fmt.Errorf("%s: %w", b.Path, err)
			}
			if !bytes.Equal(data, out) {
				if err = r.write(b.Path, out); err != nil {
					return result, err
				}
			}
		}
	}
	if len(change.Changed) == 0 {
		if err := check(); err != nil {
			return result, err
		}
		if head != q.Base {
			return result, ErrStale
		}
		result.Commit = head
		return result, nil
	}
	payload, _ := json.MarshalIndent(target, "", "  ")
	if e = r.write(d.Pointer, append(payload, '\n')); e != nil {
		return result, e
	}
	tree, e := r.git(nil, "write-tree")
	if e != nil {
		return result, e
	}
	msg := "Promote " + target.Project + " " + change.ID + " [" + q.Operation + "]"
	if head != q.Base {
		// Exact retry after a lost push acknowledgement, including later commits.
		history, err := r.git(nil, "log", "--first-parent", "--format=%H %P %T %s", q.Base+".."+head)
		if err != nil {
			return result, err
		}
		for _, line := range strings.Split(history, "\n") {
			id, rest, _ := strings.Cut(line, " ")
			if rest == q.Base+" "+tree+" "+msg {
				if err := check(); err != nil {
					return result, err
				}
				result.Commit = id
				result.Recovered = true
				return result, nil
			}
		}
		return result, ErrStale
	}
	commit, e := r.git(nil, "-c", "user.name=Suparship", "-c", "user.email=suparship@localhost", "commit-tree", tree, "-p", q.Base, "-m", msg)
	if e != nil {
		return result, e
	}
	if err := check(); err != nil {
		return result, err
	}
	if _, e = r.git(nil, "push", d.Repo, commit+":"+ref); e != nil {
		return result, fmt.Errorf("push outcome unknown, reconcile before retry: %w", e)
	}
	result.Commit = commit
	return result, nil
}
