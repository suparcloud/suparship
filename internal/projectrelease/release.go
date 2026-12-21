// Package projectrelease composes immutable, image-only project releases.
package projectrelease

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Artifact struct {
	Image  string `json:"image"`
	Digest string `json:"digest"`
	Tag    string `json:"tag,omitempty"`
	Chart  string `json:"chart"`
	Config string `json:"config"`
}

type Snapshot struct {
	Project  string              `json:"project"`
	Services map[string]Artifact `json:"services"`
}

type Change struct {
	Release Snapshot `json:"release"`
	ID      string   `json:"id"`
	Changed []string `json:"changed"`
}

var (
	identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*$`)
	digest     = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	tag        = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
)

func (s Snapshot) Validate() error {
	if !identifier.MatchString(s.Project) || strings.Contains(s.Project, "/") || len(s.Services) == 0 {
		return errors.New("expected a named project with services")
	}
	for id, a := range s.Services {
		if !identifier.MatchString(id) || strings.Contains(id, "..") || strings.Contains(id, "//") || strings.HasSuffix(id, "/") {
			return fmt.Errorf("invalid service ID %q", id)
		}
		if strings.TrimSpace(a.Image) == "" || !digest.MatchString(a.Digest) || strings.TrimSpace(a.Chart) == "" || strings.TrimSpace(a.Config) == "" || (a.Tag != "" && !tag.MatchString(a.Tag)) {
			return fmt.Errorf("%s requires image, sha256 digest, chart and config revisions and a valid optional tag", id)
		}
	}
	return nil
}

// ID hashes the versioned portable content. Deployment metadata and evidence
// live outside this document. encoding/json sorts string map keys.
func (s Snapshot) ID() string {
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(append([]byte("suparship/release/v1\x00"), b...))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Plan applies selected service revisions to the destination. An empty
// selection means the complete candidate. Never silently widen a selection.
func Plan(base, candidate Snapshot, selected []string, groups [][]string) (Change, error) {
	if err := base.Validate(); err != nil {
		return Change{}, err
	}
	if err := candidate.Validate(); err != nil {
		return Change{}, err
	}
	if base.Project != candidate.Project || len(base.Services) != len(candidate.Services) {
		return Change{}, errors.New("project or service set mismatch")
	}
	take := map[string]bool{}
	for _, id := range selected {
		if _, ok := base.Services[id]; !ok || take[id] {
			return Change{}, fmt.Errorf("unknown or duplicate service %q", id)
		}
		take[id] = true
	}
	for _, group := range groups {
		for _, id := range group {
			if _, ok := base.Services[id]; !ok || take[id] != take[group[0]] {
				return Change{}, fmt.Errorf("invalid or split release group %v", group)
			}
		}
	}
	out := Change{Release: Snapshot{Project: base.Project, Services: map[string]Artifact{}}, Changed: []string{}}
	for id, old := range base.Services {
		next, ok := candidate.Services[id]
		if !ok {
			return Change{}, fmt.Errorf("missing service %s", id)
		}
		if len(selected) > 0 && !take[id] {
			next = old
		}
		if old.Image != next.Image || old.Chart != next.Chart || old.Config != next.Config {
			return Change{}, fmt.Errorf("incompatible image repository, chart or configuration for %s", id)
		}
		if old != next {
			out.Changed = append(out.Changed, id)
		}
		out.Release.Services[id] = next
	}
	slices.Sort(out.Changed)
	out.ID = out.Release.ID()
	return out, nil
}

// Plan enforces destination-specific restrictions even for an externally
// authored full release. Retained dependencies remain at their exact pin.
func (d Destination) Plan(base, candidate Snapshot, selected []string) (Change, error) {
	change, err := Plan(base, candidate, selected, d.Groups)
	if err != nil {
		return Change{}, err
	}
	for _, id := range d.Retained {
		if _, ok := base.Services[id]; !ok || slices.Contains(change.Changed, id) {
			return Change{}, fmt.Errorf("retained service %s must keep its deployed artifact", id)
		}
	}
	return change, nil
}
