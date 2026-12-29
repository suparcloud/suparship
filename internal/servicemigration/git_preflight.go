package servicemigration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path"
	"regexp"
	"strings"

	"github.com/suparcloud/suparship/internal/projectrelease"
	"gopkg.in/yaml.v3"
)

// GitInput supplies the operator-reviewed chart and configuration revisions,
// values bindings, and resolved digest for each tag-only service.
type GitInput struct {
	Destination projectrelease.Destination `json:"destination"`
	Base        string                     `json:"base"`
	Stage       string                     `json:"stage"`
	Environment string                     `json:"environment"`
	HelmProof   map[string]HelmProof       `json:"helmProof,omitempty"`
	Services    map[string]GitService      `json:"services"`
}

type GitService struct {
	Retain         bool   `json:"retain,omitempty"`
	Chart          string `json:"chart"`
	Config         string `json:"config"`
	ResolvedDigest string `json:"resolvedDigest,omitempty"`
}

type GitPreflight struct {
	Base          string                     `json:"base"`
	Generation    string                     `json:"generation"`
	Destination   projectrelease.Destination `json:"destination"`
	Baseline      projectrelease.Snapshot    `json:"baseline"`
	ReleaseID     string                     `json:"releaseId"`
	OwnershipPath string                     `json:"ownershipPath"`
	Ownership     projectrelease.Ownership   `json:"ownership"`
	Verified      bool                       `json:"verified"`
	RequiredPins  map[string]string          `json:"requiredPins,omitempty"`
	Blockers      []string                   `json:"blockers"`
}

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
var safeGitPath = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*$`)

// Preflight reads immutable Git blobs, without checkout, scripts or writes.
// Paths and chart/config references must come from the reviewed operator mapping.
func Preflight(ctx context.Context, plan Plan, checkout string, input GitInput) (GitPreflight, error) {
	d := input.Destination
	out := GitPreflight{Base: input.Base, Generation: plan.Fingerprint, Destination: d, Baseline: projectrelease.Snapshot{Project: plan.Project, Services: map[string]projectrelease.Artifact{}}, Blockers: append([]string{}, plan.Blockers...)}
	if !commitSHA.MatchString(input.Base) || input.Environment == "" || d.Branch == "" || d.ReleaseBranch == "" || d.Branch == d.ReleaseBranch || d.Repo == "" || d.Pointer == d.Manifest {
		return out, fmt.Errorf("expected exact base revision, environment, distinct refs and pointer paths")
	}
	validPath := func(p string) bool {
		return safeGitPath.MatchString(p) && path.Clean(p) == p && !strings.Contains(p, "..")
	}
	if !validPath(d.Pointer) || !validPath(d.Manifest) || !validPath(input.Stage) || strings.Contains(input.Stage, "/") || strings.HasPrefix(d.Pointer, projectrelease.OwnerDir) || strings.HasPrefix(d.Manifest, projectrelease.OwnerDir) {
		return out, fmt.Errorf("invalid pointer or manifest path")
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = checkout
		return cmd.Output()
	}
	head, err := git("rev-parse", "--verify", "refs/heads/"+d.Branch)
	if err != nil || strings.TrimSpace(string(head)) != input.Base {
		return out, fmt.Errorf("local deployment branch does not match reviewed base")
	}
	if _, err := git("cat-file", "-e", input.Base+":"+d.Pointer); err == nil {
		return out, fmt.Errorf("baseline pointer already exists")
	}
	out.Ownership = projectrelease.Ownership{Project: plan.Project, Stage: input.Stage, Environment: input.Environment, Generation: plan.Fingerprint, Destination: d}
	out.OwnershipPath = out.Ownership.Path()
	if !validPath(out.OwnershipPath) {
		return out, fmt.Errorf("invalid ownership marker path")
	}
	if _, err := git("cat-file", "-e", input.Base+":"+out.OwnershipPath); err == nil {
		return out, fmt.Errorf("ownership marker already exists")
	}
	seen := map[string]bool{d.Pointer: true, d.Manifest: true, out.OwnershipPath: true}
	groups := map[string][]string{}
	out.Destination.Retained = nil
	active := map[string]bool{}
	for _, m := range DeliveryCatalog(plan) {
		active[m.ID] = true
		if plan.MappingGeneration != "" {
			for _, target := range plan.Destinations {
				if target.ServiceID == m.ID && target.Environment == input.Environment && (target.PinnedImage || target.AutoPromote) {
					out.Blockers = append(out.Blockers, "Destination is pinned or legacy auto-promotion is enabled: "+m.ID)
				}
			}
		}
		if m.CoupledGroup != "" {
			groups[m.CoupledGroup] = append(groups[m.CoupledGroup], m.ID)
		}
		s, ok := input.Services[m.ID]
		if !ok || s.Chart == "" || s.Config == "" || len(d.Bindings[m.ID]) == 0 {
			return out, fmt.Errorf("missing chart, configuration revision or image binding for %s", m.ID)
		}
		var previous projectrelease.Artifact
		for i, b := range d.Bindings[m.ID] {
			if !validPath(b.Path) || seen[b.Path] || (plan.MappingGeneration != "" && !mappedValuesPath(plan.LayoutTarget, b.Path, input.Environment, m)) {
				return out, fmt.Errorf("invalid or conflicting values path for %s", m.ID)
			}
			seen[b.Path] = true
			entry, err := git("ls-tree", input.Base, "--", b.Path)
			if err != nil || !strings.HasPrefix(string(entry), "100644 blob ") {
				return out, fmt.Errorf("missing regular values file for %s", m.ID)
			}
			raw, err := git("show", input.Base+":"+b.Path)
			if err != nil {
				return out, fmt.Errorf("reading values for %s", m.ID)
			}
			a, err := readArtifact(raw, b, s)
			if err != nil {
				return out, fmt.Errorf("%s: %w", m.ID, err)
			}
			if b.TagDigest {
				proof, ok := input.HelmProof[b.Path]
				if !ok {
					return out, fmt.Errorf("Helm render proof required for %s", b.Path)
				}
				pinned, err := proveTagDigest(ctx, raw, b, a, proof)
				if err != nil {
					return out, fmt.Errorf("%s: %w", b.Path, err)
				}
				if !pinned {
					if out.RequiredPins == nil {
						out.RequiredPins = map[string]string{}
					}
					out.RequiredPins[b.Path] = a.Tag + "@" + a.Digest
					out.Blockers = append(out.Blockers, "Commit the proven digest pin before adoption: "+b.Path)
				}
			} else if len(b.Digest) == 0 {
				out.Blockers = append(out.Blockers, "Tag-only values binding requires an immutable digest-consuming chart before publication: "+b.Path)
			}
			if i > 0 && previous != a {
				return out, fmt.Errorf("cluster-specific artifact drift for %s", m.ID)
			}
			previous = a
		}
		out.Baseline.Services[m.ID] = previous
		if s.Retain {
			out.Destination.Retained = append(out.Destination.Retained, m.ID)
		} else if m.Stateful {
			out.Blockers = append(out.Blockers, "Stateful dependency requires retain=true and an unchanged digest: "+m.ID)
		}
	}
	for id := range d.Bindings {
		if !active[id] {
			return out, fmt.Errorf("unknown or disabled service binding %s", id)
		}
	}
	for id := range input.Services {
		if !active[id] {
			return out, fmt.Errorf("unknown or disabled service revision %s", id)
		}
	}
	// The required groups are derived from app lifecycle, never candidate input.
	out.Destination.Groups = nil
	for _, m := range plan.Services {
		if ids := groups[m.CoupledGroup]; len(ids) > 1 {
			out.Destination.Groups = append(out.Destination.Groups, ids)
			delete(groups, m.CoupledGroup)
		}
	}
	if err := ValidateDeliveryBindings(plan, input.Environment, out.Destination); err != nil {
		return out, err
	}
	if err := out.Baseline.Validate(); err != nil {
		return out, err
	}
	out.ReleaseID = out.Baseline.ID()
	out.Ownership.Destination = out.Destination
	return out, nil
}

func readArtifact(data []byte, b projectrelease.Binding, s GitService) (projectrelease.Artifact, error) {
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || decoder.Decode(new(yaml.Node)) != io.EOF {
		return projectrelease.Artifact{}, fmt.Errorf("expected one YAML document")
	}
	value := func(keys []string) (string, error) {
		n := doc.Content[0]
		for _, key := range keys {
			if n.Kind != yaml.MappingNode || n.Anchor != "" {
				return "", fmt.Errorf("unsupported YAML image mapping")
			}
			var child *yaml.Node
			for i := 0; i < len(n.Content); i += 2 {
				if n.Content[i].Value == key {
					if child != nil {
						return "", fmt.Errorf("duplicate YAML image key")
					}
					child = n.Content[i+1]
				}
			}
			if child == nil {
				return "", fmt.Errorf("missing image binding")
			}
			n = child
		}
		if len(keys) == 0 || n.Kind != yaml.ScalarNode || n.Anchor != "" || n.ShortTag() != "!!str" || n.Value == "" {
			return "", fmt.Errorf("invalid image binding")
		}
		return n.Value, nil
	}
	a := projectrelease.Artifact{Chart: s.Chart, Config: s.Config, Digest: s.ResolvedDigest}
	var err error
	if a.Image, err = value(b.Repository); err != nil {
		return a, err
	}
	if len(b.Digest) > 0 {
		if a.Digest, err = value(b.Digest); err != nil {
			return a, err
		}
		if s.ResolvedDigest != "" && s.ResolvedDigest != a.Digest {
			return a, fmt.Errorf("resolved digest differs from Git")
		}
	}
	if len(b.Tag) > 0 {
		if a.Tag, err = value(b.Tag); err != nil {
			return a, err
		}
	}
	if b.TagDigest {
		if len(b.Digest) > 0 || len(b.Tag) == 0 {
			return a, fmt.Errorf("tagDigest requires tag and no separate digest key")
		}
		if tag, digest, ok := strings.Cut(a.Tag, "@"); ok {
			if s.ResolvedDigest != "" && s.ResolvedDigest != digest {
				return a, fmt.Errorf("resolved digest differs from Git tag")
			}
			a.Tag, a.Digest = tag, digest
		}
	}
	return a, nil
}

// BaselinePointer returns canonical content for the separate adoption commit.
func (p GitPreflight) BaselinePointer() ([]byte, error) {
	return json.MarshalIndent(p.Baseline, "", "  ")
}
