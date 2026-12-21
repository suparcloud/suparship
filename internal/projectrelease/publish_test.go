package projectrelease

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) (Destination, Request, repo) {
	t.Helper()
	root := t.TempDir()
	r := repo{context.Background(), root}
	git := func(args ...string) string {
		t.Helper()
		s, e := r.git(nil, args...)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	write := func(name string, b []byte) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(root, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	git("init", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@localhost")
	old, next := example("1"), example("2")
	d := Destination{Repo: root, Branch: "main", ReleaseBranch: "releases", Manifest: "manifest.json", Pointer: "current.json", Bindings: map[string][]Binding{}}
	for _, id := range []string{"api", "worker"} {
		for _, cluster := range []string{"first", "second"} {
			p := cluster + "-" + id + ".yaml"
			write(p, []byte("image:\n  repository: example/api\n  tag: v1\n  digest: "+old.Services[id].Digest+"\nreplicas: 4\n"))
			d.Bindings[id] = append(d.Bindings[id], Binding{Path: p, Repository: []string{"image", "repository"}, Digest: []string{"image", "digest"}, Tag: []string{"image", "tag"}})
		}
	}
	data, _ := json.Marshal(old)
	write(d.Pointer, data)
	git("add", ".")
	git("commit", "-m", "baseline")
	base := git("rev-parse", "HEAD")
	git("checkout", "-b", "releases")
	data, _ = json.Marshal(next)
	write(d.Manifest, data)
	git("add", ".")
	git("commit", "-m", "release")
	return d, Request{Operation: "op1", Base: base, Revision: git("rev-parse", "HEAD"), ID: next.ID(), Project: "voiceai"}, r
}
func TestPublish(t *testing.T) {
	d, q, r := fixture(t)
	result, err := Publish(r.Context, d, q)
	if err != nil {
		t.Fatal(err)
	}
	if parent, _ := r.git(nil, "rev-parse", "main^"); parent != q.Base {
		t.Fatal(parent)
	}
	files, _ := r.git(nil, "diff", "--name-only", q.Base, "main")
	if strings.Count(files, "\n") != 4 {
		t.Fatal(files)
	}
	for _, bs := range d.Bindings {
		for _, b := range bs {
			raw, _ := r.git(nil, "show", "main:"+b.Path)
			if !strings.Contains(raw, "replicas: 4") || !strings.Contains(raw, "tag: v2") {
				t.Fatal(raw)
			}
		}
	}
	retry, err := Publish(r.Context, d, q)
	if err != nil || retry.Commit != result.Commit || !retry.Recovered {
		t.Fatal(retry, err)
	}
	q.Operation = "op2"
	if _, err := Publish(r.Context, d, q); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	q.Base = result.Commit
	noop, err := Publish(r.Context, d, q)
	if err != nil || noop.Commit != q.Base || len(noop.Changed) != 0 {
		t.Fatal(noop, err)
	}
}
func TestRejectMappingDrift(t *testing.T) {
	d, q, r := fixture(t)
	d.Bindings["api"][0].Digest = []string{"image", "tag"}
	if _, err := Publish(r.Context, d, q); err == nil {
		t.Fatal("accepted drift")
	}
	if head, _ := r.git(nil, "rev-parse", "main"); head != q.Base {
		t.Fatal("changed branch")
	}
}

func TestTagDigest(t *testing.T) {
	a, b := example("1").Services["api"], example("2").Services["api"]
	binding := Binding{TagDigest: true, Repository: []string{"repository"}, Tag: []string{"tag"}}
	raw := []byte("repository: example/api\ntag: v1@" + a.Digest + "\n")
	data, err := patch(raw, binding, a, b)
	if err != nil || !strings.Contains(string(data), "v2@"+b.Digest) {
		t.Fatal(string(data), err)
	}
	if _, err = patch([]byte("repository: example/api\ntag: v1\n"), binding, a, b); err == nil {
		t.Fatal("unverified tag-only input")
	}
}

func TestCompetingBranchPush(t *testing.T) {
	d, q, r := fixture(t)
	var competing string
	_, err := publish(r.Context, d, q, nil, func() error {
		// Simulate an unrelated publisher landing after our checkout and render.
		var e error
		competing, e = r.git(nil, "commit-tree", q.Base+"^{tree}", "-p", q.Base, "-m", "concurrent update")
		if e != nil {
			return e
		}
		_, e = r.git(nil, "update-ref", "refs/heads/main", competing, q.Base)
		return e
	})
	if err == nil || competing == "" {
		t.Fatal("concurrent push did not fail", err)
	}
	if got, _ := r.git(nil, "rev-parse", "main"); got != competing {
		t.Fatal("concurrent commit lost")
	}
	if _, err = Publish(r.Context, d, q); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
}

func TestPublishRejectsChangesOutsideApprovedSelection(t *testing.T) {
	d, q, r := fixture(t)
	q.Selected = []string{"api"}
	if _, err := Publish(r.Context, d, q); err == nil {
		t.Fatal("approved API selection published the full target")
	}
	if head, _ := r.git(nil, "rev-parse", "main"); head != q.Base {
		t.Fatal("changed target despite rejected service selection", head)
	}
	q.Selected = []string{"does-not-exist"}
	if _, err := Publish(r.Context, d, q); err == nil {
		t.Fatal("unknown service accepted")
	}
}
