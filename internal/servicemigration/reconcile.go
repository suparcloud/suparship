package servicemigration

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/projectrelease"
	"gopkg.in/yaml.v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type LegacyVersion struct {
	ServiceID     string                  `json:"serviceId"`
	App           string                  `json:"app"`
	Component     string                  `json:"component,omitempty"`
	Before        projectrelease.Artifact `json:"before"`
	Current       projectrelease.Artifact `json:"current"`
	Changed       bool                    `json:"changed"`
	ValuesPaths   []string                `json:"valuesPaths"`
	LegacyManaged bool                    `json:"legacyManaged"`
}

type Reconciliation struct {
	Project           string          `json:"project"`
	Stage             string          `json:"stage"`
	Adoption          string          `json:"adoption"`
	Base              string          `json:"base"`
	Generation        string          `json:"generation"`
	CurrentGeneration string          `json:"currentGeneration"`
	ImportedReleaseID string          `json:"importedReleaseId"`
	CurrentReleaseID  string          `json:"currentReleaseId"`
	State             string          `json:"state"`
	Versions          []LegacyVersion `json:"versions"`
	Blockers          []string        `json:"blockers"`
	RequiredChecks    []string        `json:"requiredChecks"`
}

// Reconcile compares the current desired Git tree with its adopted baseline
// and current legacy inventory. It returns a candidate reverse mapping only;
// actual legacy publication parity and writer revocation require external checks.
func Reconcile(ctx context.Context, client kubernetes.Interface, checkout, projectName, stage, branch, base, adoption string) (Reconciliation, error) {
	out := Reconciliation{Project: projectName, Stage: stage, Adoption: adoption, Base: base, State: "blocked", Versions: []LegacyVersion{}, Blockers: []string{}, RequiredChecks: []string{
		"Freeze and drain both delivery paths and revoke project writer authority.",
		"Resolve uncertain pushes, check actual live image digests, Argo ownership, health and effective permissions.",
		"Replay the legacy publisher in isolation against current Git; require zero rendered differences and preserve the current image versions.",
		"Verify legacy controller eligibility and pin state before publishing the approved ownership transfer.",
	}}
	if !commitSHA.MatchString(base) || !commitSHA.MatchString(adoption) || !validAdoptionPath(projectName) || !validAdoptionPath(stage) || strings.Contains(projectName, "/") || strings.Contains(stage, "/") || branch == "" || strings.HasPrefix(branch, "-") {
		return out, fmt.Errorf("invalid reconciliation inputs")
	}
	g := localGit{ctx: ctx, dir: checkout}
	ref := "refs/heads/" + branch
	local, err := g.run(nil, "rev-parse", "--verify", ref)
	if err != nil || strings.TrimSpace(string(local)) != base {
		return out, fmt.Errorf("local deployment branch differs from reviewed base")
	}
	if _, err := g.run(nil, "merge-base", "--is-ancestor", adoption, base); err != nil {
		return out, fmt.Errorf("adoption is not an ancestor of current deployment")
	}
	ownerPath := (projectrelease.Ownership{Project: projectName, Stage: stage}).Path()
	read := func(commit, p string) ([]byte, error) {
		if !validAdoptionPath(p) {
			return nil, fmt.Errorf("invalid Git path")
		}
		entry, err := g.run(nil, "ls-tree", commit, "--", p)
		if err != nil || !strings.HasPrefix(string(entry), "100644 blob ") {
			return nil, fmt.Errorf("missing regular Git file %s", p)
		}
		return g.run(nil, "show", commit+":"+p)
	}
	oldOwner, err := read(adoption, ownerPath)
	if err != nil {
		return out, err
	}
	var o projectrelease.Ownership
	if json.Unmarshal(oldOwner, &o) != nil || o.Path() != ownerPath || o.Destination.Branch != branch || o.Generation == "" {
		return out, fmt.Errorf("invalid imported ownership marker")
	}
	out.Generation = o.Generation
	parentLine, err := g.run(nil, "rev-list", "--parents", "-n", "1", adoption)
	if err != nil || len(strings.Fields(string(parentLine))) != 2 {
		return out, fmt.Errorf("adoption must have a single parent")
	}
	if err := verifyChangedPaths(g, strings.Fields(string(parentLine))[1], adoption, map[string][]byte{ownerPath: nil, o.Destination.Pointer: nil}, "A"); err != nil {
		return out, err
	}
	currentOwner, err := read(base, ownerPath)
	if err != nil || o.Verify(currentOwner) != nil {
		out.Blockers = append(out.Blockers, "Current ownership marker differs from adoption")
	}
	oldRaw, err := read(adoption, o.Destination.Pointer)
	if err != nil {
		return out, err
	}
	nowRaw, err := read(base, o.Destination.Pointer)
	if err != nil {
		return out, err
	}
	var old, now projectrelease.Snapshot
	if json.Unmarshal(oldRaw, &old) != nil || json.Unmarshal(nowRaw, &now) != nil || old.Validate() != nil || now.Validate() != nil || old.Project != projectName || now.Project != projectName {
		return out, fmt.Errorf("invalid imported or current release pointer")
	}
	out.ImportedReleaseID = old.ID()
	out.CurrentReleaseID = now.ID()
	if _, err := projectrelease.Plan(old, now, nil, o.Destination.Groups); err != nil {
		out.Blockers = append(out.Blockers, "Release service set, chart or portable configuration changed incompatibly")
	}
	cm, err := client.CoreV1().ConfigMaps(project.Namespace).Get(ctx, recordName(projectName), metav1.GetOptions{})
	if err != nil {
		return out, err
	}
	record, err := parseRecord(cm)
	if err != nil || cm.Immutable == nil || !*cm.Immutable || record.Generation != o.Generation || record.State != "shadow" {
		return out, fmt.Errorf("matching immutable imported generation required")
	}
	snapshot, err := Inventory(ctx, client, projectName)
	if err != nil {
		return out, err
	}
	out.CurrentGeneration = snapshot.Plan.Fingerprint
	if !reflect.DeepEqual(record.Plan, snapshot.Plan) {
		out.Blockers = append(out.Blockers, "Legacy inventory changed since adoption")
	}
	out.Blockers = append(out.Blockers, snapshot.Plan.Blockers...)
	apps := map[string]domain.App{}
	for _, cm := range snapshot.ConfigMaps {
		if cm.Labels["suparship.io/type"] == "app" {
			var a domain.App
			if json.Unmarshal([]byte(cm.Data["app.json"]), &a) == nil {
				apps[a.Name] = a
			}
		}
	}
	mappings := map[string]ServiceMapping{}
	for _, m := range record.Plan.Services {
		mappings[m.ID] = m
	}
	seen := map[string]bool{}
	for id, artifact := range old.Services {
		cur, ok := now.Services[id]
		m, known := mappings[id]
		bindings := o.Destination.Bindings[id]
		if !ok || !known || !m.Enabled || len(bindings) == 0 {
			out.Blockers = append(out.Blockers, "Missing current artifact, legacy alias or mapping for "+id)
			continue
		}
		a := apps[m.App]
		v := LegacyVersion{ServiceID: id, App: m.App, Component: m.ComponentAlias, Before: artifact, Current: cur, Changed: artifact != cur, LegacyManaged: a.Spec.CD.Managed && !a.Spec.IsDirect()}
		if v.Changed {
			if m.Stateful || !v.LegacyManaged {
				out.Blockers = append(out.Blockers, "Changed service requires explicit legacy value reconstruction: "+id)
			}
			pin := a.Spec.EnvironmentDefaults[o.Environment]
			if pin.PinnedImageTag != "" || pin.PinnedFrom != "" {
				out.Blockers = append(out.Blockers, "Legacy environment is pinned or held: "+id)
			}
		}
		for _, b := range bindings {
			v.ValuesPaths = append(v.ValuesPaths, b.Path)
			if seen[b.Path] {
				out.Blockers = append(out.Blockers, "Conflicting binding for "+id)
				continue
			}
			seen[b.Path] = true
			before, err := read(adoption, b.Path)
			if err != nil {
				out.Blockers = append(out.Blockers, "Missing imported values for "+id)
				continue
			}
			after, err := read(base, b.Path)
			if err != nil {
				out.Blockers = append(out.Blockers, "Missing current values for "+id)
				continue
			}
			legacyArtifact, errOld := readArtifact(before, b, GitService{Chart: artifact.Chart, Config: artifact.Config})
			currentArtifact, errNow := readArtifact(after, b, GitService{Chart: cur.Chart, Config: cur.Config})
			if errOld != nil || errNow != nil || legacyArtifact != artifact || currentArtifact != cur {
				out.Blockers = append(out.Blockers, "Git values and release pointer disagree for "+id)
				continue
			}
			if err := compareNonImageValues(before, after, b); err != nil {
				out.Blockers = append(out.Blockers, "Non-image values changed for "+id)
			}
		}
		sort.Strings(v.ValuesPaths)
		out.Versions = append(out.Versions, v)
	}
	for id := range o.Destination.Bindings {
		if _, ok := old.Services[id]; !ok {
			out.Blockers = append(out.Blockers, "Unmapped adopted binding "+id)
		}
	}
	for _, group := range o.Destination.Groups {
		tags := map[string]bool{}
		changed := false
		for _, id := range group {
			tags[now.Services[id].Tag] = true
			changed = changed || old.Services[id] != now.Services[id]
		}
		if changed && len(tags) > 1 {
			out.Blockers = append(out.Blockers, "Changed coupled group has divergent tags requiring legacy Freight proof")
		}
	}
	sort.Slice(out.Versions, func(i, j int) bool { return out.Versions[i].ServiceID < out.Versions[j].ServiceID })
	sort.Strings(out.Blockers)
	if len(out.Blockers) == 0 {
		out.State = "legacy-replay-candidate"
	}
	return out, nil
}

func compareNonImageValues(before, after []byte, b projectrelease.Binding) error {
	normalize := func(raw []byte) (map[string]any, error) {
		var fields map[string]any
		if err := yaml.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		for _, keys := range [][]string{b.Repository, b.Digest, b.Tag} {
			if len(keys) == 0 {
				continue
			}
			layer := fields
			for _, key := range keys[:len(keys)-1] {
				child, ok := layer[key].(map[string]any)
				if !ok {
					return nil, fmt.Errorf("invalid image mapping")
				}
				layer = child
			}
			layer[keys[len(keys)-1]] = nil
		}
		return fields, nil
	}
	a, err := normalize(before)
	if err != nil {
		return err
	}
	z, err := normalize(after)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(a, z) {
		return fmt.Errorf("non-image values differ")
	}
	return nil
}
