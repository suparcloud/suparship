package product

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestAtomicPublication(t *testing.T) {
	dir, remote := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(args, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "--bare", remote)
	git("init")
	git("remote", "add", "origin", remote)
	commit := func() string {
		git("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "release")
		return git("rev-parse", "HEAD")
	}
	base := commit()
	root := "refs/heads/suparship/project/prod/"
	git("push", "origin", base+":"+root+"release")
	p := Publication{"project", "prod", base, commit(), map[string]string{"api": "", "web": ""}}
	ok := func(context.Context, Publication) error { return nil }
	run := func() {
		t.Helper()
		if err := p.advance(context.Background(), dir, ok); err != nil {
			t.Fatal(err)
		}
	}
	denied := errors.New("unapproved")
	if err := p.advance(context.Background(), dir, func(context.Context, Publication) error { return denied }); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	run()
	run()
	first := p.Commit
	p.Base = first
	p.Commit = commit()
	p.Previous = map[string]string{"api": first}
	run()
	for ref, want := range map[string]string{"release": p.Commit, "services/api": p.Commit, "services/web": first} {
		if got := git("--git-dir", remote, "rev-parse", root+ref); got != want {
			t.Fatal(ref, got)
		}
	}
	p.Base = p.Commit
	p.Commit = commit()
	if p.advance(context.Background(), dir, ok) == nil {
		t.Fatal("stale Service tip accepted")
	}
}
