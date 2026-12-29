package product

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

var gitObject = regexp.MustCompile("^[0-9a-f]{40}$")
var refSegment = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]*$")

// Publication is a persisted intent for one already prepared, single-parent
// commit in a private checkout. Empty previous Service tips mean creation.
// The caller owns the destination lease and validates the commit contents.
type Publication struct {
	ProjectID, Environment, Base, Commit string
	Previous                             map[string]string
}

func (p Publication) refs() (map[string]string, error) {
	if !refSegment.MatchString(p.ProjectID) || !refSegment.MatchString(p.Environment) || !gitObject.MatchString(p.Base) || !gitObject.MatchString(p.Commit) || len(p.Previous) == 0 {
		return nil, errors.New("invalid publication identity")
	}
	root := "refs/heads/suparship/" + p.ProjectID + "/" + p.Environment
	refs := map[string]string{root + "/release": p.Base}
	for id, old := range p.Previous {
		if !refSegment.MatchString(id) || (old != "" && !gitObject.MatchString(old)) {
			return nil, errors.New("invalid service ref")
		}
		refs[root+"/services/"+id] = old
	}
	return refs, nil
}

// advance atomically advances the destination and precisely the selected
// Service refs. Rechecking a successful push never writes a second commit.
func (p Publication) advance(ctx context.Context, dir string, authorize func(context.Context, Publication) error) error {
	refs, err := p.refs()
	if err != nil {
		return err
	}
	if authorize == nil {
		return errors.New("publication requires authorization")
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, e := cmd.Output()
		if e != nil {
			return "", fmt.Errorf("git %s: %w", args[0], e)
		}
		return strings.TrimSpace(string(out)), nil
	}
	parents, e := git("show", "-s", "--format=%P", p.Commit)
	if e != nil || parents != p.Base {
		return errors.New("commit must extend reviewed destination directly")
	}
	names := make([]string, 0, len(refs))
	for ref, old := range refs {
		if old != "" {
			if _, e := git("merge-base", "--is-ancestor", old, p.Base); e != nil {
				return errors.New("non-fast-forward service publication")
			}
		}
		names = append(names, ref)
	}
	sort.Strings(names)
	raw, e := git(append([]string{"ls-remote", "--refs", "origin"}, names...)...)
	if e != nil {
		return e
	}
	live := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			continue
		}
		sha, ref, ok := strings.Cut(line, "\t")
		if !ok || !gitObject.MatchString(sha) {
			return errors.New("invalid remote tip")
		}
		live[ref] = sha
	}
	recovered := true
	for _, ref := range names {
		if live[ref] != p.Commit {
			recovered = false
		}
	}
	if recovered {
		return nil
	}
	args := []string{"push", "--atomic"}
	for _, ref := range names {
		if live[ref] != refs[ref] {
			return fmt.Errorf("stale destination %s", ref)
		}
		args = append(args, "--force-with-lease="+ref+":"+refs[ref])
	}
	args = append(args, "origin")
	for _, ref := range names {
		args = append(args, p.Commit+":"+ref)
	}
	if err := authorize(ctx, p); err != nil {
		return err
	}
	_, err = git(args...)
	return err
}
