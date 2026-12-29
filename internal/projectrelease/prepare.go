package projectrelease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Prepare reads the ownership marker and current snapshot at a reviewed
// deployment commit. Only the release branch is written, and only on record.
// Reuse an existing release revision for later promotions of the same content.
func Prepare(ctx context.Context, o Ownership, base, operation string, candidate Snapshot, selected []string, record bool) (Request, Change, error) {
	var q Request
	var change Change
	d := o.Destination
	if !sha.MatchString(base) || !identifier.MatchString(operation) || d.Repo == "" || strings.HasPrefix(d.Repo, "-") || d.ReleaseBranch == d.Branch || !validPath(d.Manifest) {
		return q, change, errors.New("invalid release request")
	}
	dir, err := os.MkdirTemp("", "suparship-record-*")
	if err != nil {
		return q, change, err
	}
	defer os.RemoveAll(dir)
	r := repo{ctx, dir}
	if _, err = r.git(nil, "init", "--bare", "--quiet"); err != nil {
		return q, change, err
	}
	for _, name := range []string{d.Branch, d.ReleaseBranch} {
		if _, err = r.git(nil, "check-ref-format", "refs/heads/"+name); err != nil {
			return q, change, err
		}
	}
	ref := "refs/heads/" + d.ReleaseBranch
	if _, err = r.git(nil, "fetch", "--no-tags", d.Repo, "refs/heads/"+d.Branch+":refs/heads/destination", ref+":refs/heads/releases"); err != nil {
		return q, change, err
	}
	head, err := r.git(nil, "rev-parse", "refs/heads/destination")
	if err != nil || head != base {
		return q, change, ErrStale
	}
	marker, err := r.read(base, o.Path())
	if err != nil {
		return q, change, err
	}
	if err = o.Verify(marker); err != nil {
		return q, change, err
	}
	if err = r.exclusiveOwnership(base, o); err != nil {
		return q, change, err
	}
	raw, err := r.read(base, d.Pointer)
	if err != nil {
		return q, change, err
	}
	current, err := decodeSnapshot(raw)
	if err != nil {
		return q, change, err
	}
	if current.Project != o.Project || len(current.Services) != len(d.Bindings) {
		return q, change, errors.New("baseline does not match adopted project")
	}
	for id := range current.Services {
		if len(d.Bindings[id]) == 0 {
			return q, change, fmt.Errorf("unmapped service %s", id)
		}
	}
	change, err = d.Plan(current, candidate, selected)
	if err != nil {
		return q, change, err
	}
	if _, err = r.activations(base, d, selected, &change); err != nil {
		return q, change, err
	}
	selection := slices.Clone(selected)
	slices.Sort(selection)
	q = Request{Operation: operation, Base: base, Project: o.Project, ID: change.ID, Selected: selection}
	// A newly enrolled staging pin already matches its destination. Record
	// it as Freight even without a tag change so production can verify it.
	initial := false
	for id, bindings := range d.Bindings {
		if len(selected) != 0 && !slices.Contains(selected, id) {
			continue
		}
		for _, b := range bindings {
			if b.StagingStage != "" && b.StagingStage == o.Stage && b.ActivationChart == "" {
				initial = true
			}
		}
	}
	if !record || (len(change.Changed) == 0 && !initial) {
		return q, change, nil
	}
	parent, err := r.git(nil, "rev-parse", "refs/heads/releases")
	if err != nil {
		return q, change, err
	}
	entry, err := r.git(nil, "ls-tree", parent, "--", d.Manifest)
	if err != nil {
		return q, change, err
	}
	if entry != "" {
		b, e := r.read(parent, d.Manifest)
		if e != nil {
			return q, change, e
		}
		old, e := decodeSnapshot(b)
		if e != nil || old.Project != o.Project {
			return q, change, errors.New("invalid existing project release stream")
		}
		if old.ID() == change.ID {
			// An unrelated project's commit on a shared release branch is not
			// necessarily discoverable by this project's path-filtered Warehouse.
			q.Revision, err = r.git(nil, "log", "-1", "--format=%H", parent, "--", d.Manifest)
			return q, change, err
		}
	}
	if _, err = r.git(nil, "read-tree", parent); err != nil {
		return q, change, err
	}
	payload, _ := json.MarshalIndent(change.Release, "", "  ")
	oid, err := r.git(append(payload, '\n'), "hash-object", "-w", "--stdin")
	if err != nil {
		return q, change, err
	}
	if _, err = r.git(nil, "update-index", "--add", "--cacheinfo", "100644", oid, d.Manifest); err != nil {
		return q, change, err
	}
	tree, err := r.git(nil, "write-tree")
	if err != nil {
		return q, change, err
	}
	q.Revision, err = r.git(nil, "-c", "user.name=Suparship", "-c", "user.email=suparship@localhost", "commit-tree", tree, "-p", parent, "-m", "Record "+o.Project+" "+q.ID)
	if err != nil {
		return q, change, err
	}
	if _, err = r.git(nil, "push", d.Repo, q.Revision+":"+ref); err != nil {
		return q, change, fmt.Errorf("reconcile release branch before retry: %w", err)
	}
	return q, change, nil
}
