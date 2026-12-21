package kube

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

var ErrProjectReleaseFreightAbsent = errors.New("exact project release Freight has not been discovered")

var projectReleaseCommitPattern = regexp.MustCompile("^[a-f0-9]{40}$")
var projectReleaseBindingGVR = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}

// ProjectReleaseBinding is created by the authorized request coordinator before
// the Promotion is submitted. Payload references server-derived execution data
// and must contain no secret payloads.
type ProjectReleaseBinding struct {
	Selected                                                                                                    []string `json:"selected,omitempty"`
	SourceProject                                                                                               string   `json:"sourceProject,omitempty"`
	SourceApp                                                                                                   string   `json:"sourceApp,omitempty"`
	Rollback                                                                                                    bool     `json:"rollback,omitempty"`
	ReleaseID                                                                                                   string   `json:"releaseID,omitempty"`
	Environment                                                                                                 string   `json:"environment,omitempty"`
	Generation                                                                                                  string   `json:"generation,omitempty"`
	Project, Promotion, Stage, Freight, Warehouse, RepoURL, ReleaseCommit, SourceStage, BaseCommit, OperationID string
	Payload                                                                                                     json.RawMessage
}

func (b ProjectReleaseBinding) validate() error {
	for _, name := range []string{b.Project, b.Promotion, b.Stage, b.Freight, b.Warehouse} {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return fmt.Errorf("invalid release binding identity %q", name)
		}
	}
	if (b.SourceProject != "" && len(validation.IsDNS1123Subdomain(b.SourceProject)) != 0) ||
		(b.SourceApp != "" && (b.SourceProject == "" || len(validation.IsDNS1123Subdomain(b.SourceApp)) != 0)) {
		return fmt.Errorf("invalid physical release identity")
	}
	selected := map[string]bool{}
	for _, id := range b.Selected {
		if id == "" || selected[id] {
			return fmt.Errorf("invalid service selection")
		}
		selected[id] = true
	}
	if !projectReleaseCommitPattern.MatchString(b.ReleaseCommit) || !projectReleaseCommitPattern.MatchString(b.BaseCommit) || b.OperationID == "" || b.RepoURL == "" || !json.Valid(b.Payload) {
		return fmt.Errorf("incomplete project release binding")
	}
	return nil
}

func projectReleaseBindingName(promotion string) string {
	return fmt.Sprintf("release-binding-%x", sha256.Sum256([]byte(promotion)))
}

// BindProjectRelease persists an immutable, idempotent binding. It must be
// called only after the server authorizes and reserves the destination.
func (s *KargoStore) BindProjectRelease(ctx context.Context, b ProjectReleaseBinding) error {
	if err := b.validate(); err != nil {
		return err
	}
	if err := s.validateProjectReleaseFreight(ctx, b); err != nil {
		return err
	}
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	ns := kargoNamespaceForProject(b.Project)
	name := projectReleaseBindingName(b.Promotion)
	cms := s.dynamic.Resource(projectReleaseBindingGVR).Namespace(ns)
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata":  map[string]any{"name": name, "namespace": ns},
		"immutable": true, "data": map[string]any{"binding": string(body)},
	}}
	_, err = cms.Create(ctx, obj, metav1.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing, err := cms.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	raw, _, _ := unstructured.NestedString(existing.Object, "data", "binding")
	immutable, _, _ := unstructured.NestedBool(existing.Object, "immutable")
	if !immutable || raw != string(body) {
		return fmt.Errorf("conflicting release binding for promotion %s", b.Promotion)
	}
	return nil
}

// ResolveProjectReleaseBinding verifies the live Promotion and Freight before
// returning its authorized binding. The runner must still recheck the current
// reservation, policy, pins and authorization before execution.
func (s *KargoStore) ResolveProjectReleaseBinding(ctx context.Context, namespace, stage, promotion, freight, releaseCommit string) (ProjectReleaseBinding, error) {
	var b ProjectReleaseBinding
	obj, err := s.dynamic.Resource(projectReleaseBindingGVR).Namespace(namespace).Get(ctx, projectReleaseBindingName(promotion), metav1.GetOptions{})
	if err != nil {
		return b, err
	}
	raw, _, _ := unstructured.NestedString(obj.Object, "data", "binding")
	immutable, _, _ := unstructured.NestedBool(obj.Object, "immutable")
	if !immutable {
		return b, fmt.Errorf("release binding is mutable")
	}
	if err = json.Unmarshal([]byte(raw), &b); err != nil {
		return b, err
	}
	if err = b.validate(); err != nil {
		return b, err
	}
	if namespace != kargoNamespaceForProject(b.Project) || stage != b.Stage || promotion != b.Promotion || freight != b.Freight || releaseCommit != b.ReleaseCommit {
		return b, fmt.Errorf("release callback does not match authorized binding")
	}
	pr, err := s.dynamic.Resource(kargoPromotionGVR).Namespace(namespace).Get(ctx, promotion, metav1.GetOptions{})
	if err != nil {
		return b, err
	}
	actualStage, _, _ := unstructured.NestedString(pr.Object, "spec", "stage")
	actualFreight, _, _ := unstructured.NestedString(pr.Object, "spec", "freight")
	phase, _, _ := unstructured.NestedString(pr.Object, "status", "phase")
	if actualStage != stage || actualFreight != freight || phase != "Running" {
		return b, fmt.Errorf("live Promotion does not match running authorized request")
	}
	if b.SourceProject != "" {
		actual, _, _ := unstructured.NestedSlice(pr.Object, "spec", "steps")
		expected, err := s.stagePromotionSteps(ctx, namespace, stage)
		if err != nil || !sameReleaseSteps(actual, expected) {
			return b, fmt.Errorf("mapped Promotion no longer matches authorized Stage steps")
		}
	}
	return b, s.validateProjectReleaseFreight(ctx, b)
}

func (s *KargoStore) validateProjectReleaseFreight(ctx context.Context, b ProjectReleaseBinding) error {
	ns := kargoNamespaceForProject(b.Project)
	fr, err := s.dynamic.Resource(kargoFreightGVR).Namespace(ns).Get(ctx, b.Freight, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !matchesProjectReleaseFreight(fr, b.Warehouse, b.RepoURL, b.ReleaseCommit) {
		return fmt.Errorf("Freight does not match the selected project release")
	}
	stage, err := s.dynamic.Resource(kargoStageGVR).Namespace(ns).Get(ctx, b.Stage, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if b.SourceStage != "" {
		return verifiedReleasePolicy(stage, fr, b.Warehouse, b.SourceStage)
	}
	// Only a direct validation stage may have no upstream evidence.
	requests, _, _ := unstructured.NestedSlice(stage.Object, "spec", "requestedFreight")
	if len(requests) == 1 {
		request, ok := requests[0].(map[string]any)
		if ok {
			origin, _, _ := unstructured.NestedMap(request, "origin")
			direct, _, _ := unstructured.NestedBool(request, "sources", "direct")
			upstreams, _, _ := unstructured.NestedStringSlice(request, "sources", "stages")
			if origin["kind"] == "Warehouse" && origin["name"] == b.Warehouse && direct && len(upstreams) == 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("stage requires upstream release verification")
}

func matchesProjectReleaseFreight(fr *unstructured.Unstructured, warehouse, repo, commit string) bool {
	origin, _, _ := unstructured.NestedMap(fr.Object, "origin")
	if origin["kind"] != "Warehouse" || origin["name"] != warehouse {
		return false
	}
	commits, _, _ := unstructured.NestedSlice(fr.Object, "commits")
	images, _, _ := unstructured.NestedSlice(fr.Object, "images")
	charts, _, _ := unstructured.NestedSlice(fr.Object, "charts")
	if len(commits) != 1 || len(images) != 0 || len(charts) != 0 {
		return false
	}
	artifact, ok := commits[0].(map[string]any)
	return ok && artifact["repoURL"] == repo && artifact["id"] == commit
}

// ResolveProjectReleaseFreight waits for the composer-selected exact revision
// by returning an error when it has not been discovered. No newer Freight is
// substituted.
func (s *KargoStore) ResolveProjectReleaseFreight(ctx context.Context, project, warehouse, repo, commit string) (string, error) {
	if !projectReleaseCommitPattern.MatchString(commit) {
		return "", fmt.Errorf("invalid release commit")
	}
	items, err := s.dynamic.Resource(kargoFreightGVR).Namespace(kargoNamespaceForProject(project)).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", err
	}
	var name string
	for i := range items.Items {
		fr := &items.Items[i]
		if matchesProjectReleaseFreight(fr, warehouse, repo, commit) {
			if name != "" {
				return "", fmt.Errorf("ambiguous release Freight")
			}
			name = fr.GetName()
		}
	}
	if name == "" {
		return "", ErrProjectReleaseFreightAbsent
	}
	return name, nil
}

// SubmitBoundPromotion persists the authorized binding before creating the
// Promotion. A retry with the same immutable binding reuses the same name.
func (s *KargoStore) SubmitBoundPromotion(ctx context.Context, b ProjectReleaseBinding) (string, error) {
	if err := s.BindProjectRelease(ctx, b); err != nil {
		return "", err
	}
	ns := kargoNamespaceForProject(b.Project)
	steps, err := s.stagePromotionSteps(ctx, ns, b.Stage)
	if err != nil {
		return "", err
	}
	if len(steps) < 1 || len(steps) > 2 {
		return "", fmt.Errorf("project release stage must have one trusted writer step")
	}
	step, ok := steps[0].(map[string]any)
	if !ok || step["uses"] != "http" || step["as"] != "publish-release" {
		return "", fmt.Errorf("project release stage lacks the trusted writer")
	}
	if len(steps) == 2 {
		sync, ok := steps[1].(map[string]any)
		if !ok || sync["uses"] != "argocd-update" {
			return "", fmt.Errorf("unexpected step after project release publication")
		}
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Promotion",
		"metadata": map[string]any{"namespace": ns, "name": b.Promotion,
			"labels": map[string]any{"kargo.akuity.io/stage": b.Stage, "suparship.io/project": b.Project}},
		"spec": map[string]any{"stage": b.Stage, "freight": b.Freight, "steps": steps},
	}}
	_, err = s.dynamic.Resource(kargoPromotionGVR).Namespace(ns).Create(ctx, obj, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = s.BoundPromotionStatus(ctx, b)
		if err == nil && b.SourceProject != "" {
			existing, readErr := s.dynamic.Resource(kargoPromotionGVR).Namespace(ns).Get(ctx, b.Promotion, metav1.GetOptions{})
			if readErr != nil {
				return "", readErr
			}
			actual, _, _ := unstructured.NestedSlice(existing.Object, "spec", "steps")
			if !sameReleaseSteps(actual, steps) {
				return "", fmt.Errorf("existing mapped Promotion steps differ from Stage")
			}
		}
	}
	if err != nil {
		return "", err
	}
	return b.Promotion, nil
}

// BoundPromotionStatus observes the exact Promotion, rejecting replacements
// bearing a different Stage or Freight.
func (s *KargoStore) BoundPromotionStatus(ctx context.Context, b ProjectReleaseBinding) (string, error) {
	if err := b.validate(); err != nil {
		return "", err
	}
	ns := kargoNamespaceForProject(b.Project)
	obj, err := s.dynamic.Resource(kargoPromotionGVR).Namespace(ns).Get(ctx, b.Promotion, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	stage, _, _ := unstructured.NestedString(obj.Object, "spec", "stage")
	freight, _, _ := unstructured.NestedString(obj.Object, "spec", "freight")
	if stage != b.Stage || freight != b.Freight {
		return "", fmt.Errorf("live Promotion does not match authorized binding")
	}
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	return phase, nil
}

// ProjectReleaseHistoryEntry retains the authorized request after Freight has
// been garbage collected and observes its Promotion when still available.
type ProjectReleaseHistoryEntry struct {
	Binding   ProjectReleaseBinding
	Phase     string
	CreatedAt time.Time
}

func (s *KargoStore) ListProjectReleaseBindings(ctx context.Context, project string) ([]ProjectReleaseHistoryEntry, error) {
	return s.ReleaseOperation(ctx, project, "")
}

// ReleaseOperation restricts live Promotion reads to one operation when
// reconciling a callback. Reading every past Promotion can starve health checks.
func (s *KargoStore) ReleaseOperation(ctx context.Context, project, operation string) ([]ProjectReleaseHistoryEntry, error) {
	ns := kargoNamespaceForProject(project)
	items, err := s.dynamic.Resource(projectReleaseBindingGVR).Namespace(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	history := make([]ProjectReleaseHistoryEntry, 0)
	for _, item := range items.Items {
		if !strings.HasPrefix(item.GetName(), "release-binding-") {
			continue
		}
		raw, _, _ := unstructured.NestedString(item.Object, "data", "binding")
		immutable, _, _ := unstructured.NestedBool(item.Object, "immutable")
		var b ProjectReleaseBinding
		if !immutable || json.Unmarshal([]byte(raw), &b) != nil || b.validate() != nil || b.Project != project || item.GetNamespace() != ns || item.GetName() != projectReleaseBindingName(b.Promotion) {
			return nil, fmt.Errorf("invalid durable project release binding")
		}
		if operation != "" && operation != b.OperationID {
			continue
		}
		phase, err := s.BoundPromotionStatus(ctx, b)
		if apierrors.IsNotFound(err) {
			phase = "Unavailable"
		} else if err != nil {
			return nil, err
		}
		if phase == "" {
			phase = "Pending"
		}
		history = append(history, ProjectReleaseHistoryEntry{Binding: b, Phase: phase, CreatedAt: item.GetCreationTimestamp().Time})
	}
	sort.Slice(history, func(i, j int) bool {
		if history[i].CreatedAt.Equal(history[j].CreatedAt) {
			return history[i].Binding.Promotion < history[j].Binding.Promotion
		}
		return history[i].CreatedAt.After(history[j].CreatedAt)
	})
	return history, nil
}

// EnsureProjectReleaseFreight creates Freight explicitly for a historical
// discovered commit when automatic creation skipped it between refreshes.
// Call after authorization. The exact revision must be present in the live
// Warehouse's current discovery results.
func (s *KargoStore) EnsureProjectReleaseFreight(ctx context.Context, project, warehouse, repo, commit string) (string, error) {
	name, err := s.ResolveProjectReleaseFreight(ctx, project, warehouse, repo, commit)
	if !errors.Is(err, ErrProjectReleaseFreightAbsent) {
		return name, err
	}
	ns := kargoNamespaceForProject(project)
	wh, err := s.dynamic.Resource(kargoWarehouseGVR).Namespace(ns).Get(ctx, warehouse, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	generation, _, _ := unstructured.NestedInt64(wh.Object, "status", "observedGeneration")
	subs, _, _ := unstructured.NestedSlice(wh.Object, "spec", "subscriptions")
	if generation != wh.GetGeneration() || len(subs) != 1 {
		return "", ErrProjectReleaseFreightAbsent
	}
	sub, ok := subs[0].(map[string]any)
	if !ok {
		return "", ErrProjectReleaseFreightAbsent
	}
	git, _, _ := unstructured.NestedMap(sub, "git")
	branch, _ := git["branch"].(string)
	if git["repoURL"] != repo || branch == "" {
		return "", ErrProjectReleaseFreightAbsent
	}
	discoveries, _, _ := unstructured.NestedSlice(wh.Object, "status", "discoveredArtifacts", "git")
	if len(discoveries) != 1 {
		return "", ErrProjectReleaseFreightAbsent
	}
	discovery, ok := discoveries[0].(map[string]any)
	if !ok || discovery["repoURL"] != repo {
		return "", ErrProjectReleaseFreightAbsent
	}
	commits, _, _ := unstructured.NestedSlice(discovery, "commits")
	for _, raw := range commits {
		c, ok := raw.(map[string]any)
		if !ok || c["id"] != commit || c["branch"] != branch {
			continue
		}
		artifact := map[string]any{"repoURL": repo, "id": commit, "branch": branch}
		for source, dest := range map[string]string{"subject": "message", "author": "author", "committer": "committer"} {
			if value, ok := c[source].(string); ok {
				artifact[dest] = value
			}
		}
		fr := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Freight",
			"metadata": map[string]any{"name": "release-" + commit, "namespace": ns},
			"origin":   map[string]any{"kind": "Warehouse", "name": warehouse},
			"commits":  []any{artifact},
		}}
		created, err := s.dynamic.Resource(kargoFreightGVR).Namespace(ns).Create(ctx, fr, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return s.ResolveProjectReleaseFreight(ctx, project, warehouse, repo, commit)
		}
		if err != nil {
			return "", err
		}
		if !matchesProjectReleaseFreight(created, warehouse, repo, commit) {
			return "", fmt.Errorf("created Freight did not match selected release")
		}
		return created.GetName(), nil
	}
	return "", ErrProjectReleaseFreightAbsent
}

// Kargo 1.9 admission fills the omitted alias of the second step on a
// Promotion, but leaves the Stage template unchanged. Compare every other
// field exactly, including an explicitly supplied alias.
func sameReleaseSteps(actual, expected []any) bool {
	if len(expected) == 0 || len(actual) != len(expected) {
		return false
	}
	if reflect.DeepEqual(actual, expected) {
		return true
	}
	if len(expected) != 2 {
		return false
	}
	step, ok := expected[1].(map[string]any)
	if !ok || step["uses"] != "argocd-update" {
		return false
	}
	if _, explicit := step["as"]; explicit {
		return false
	}
	copyStep := maps.Clone(step)
	copyStep["as"] = "step-2"
	return reflect.DeepEqual(actual, []any{expected[0], copyStep})
}

// CheckVerifiedRelease requires both the original delivery policy and prior
// verification in this destination. A health refresh cannot qualify Freight.
func (s *KargoStore) CheckVerifiedRelease(ctx context.Context, b ProjectReleaseBinding) error {
	if err := s.validateProjectReleaseFreight(ctx, b); err != nil {
		return err
	}
	fr, err := s.dynamic.Resource(kargoFreightGVR).Namespace(kargoNamespaceForProject(b.Project)).Get(ctx, b.Freight, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if at, _, _ := unstructured.NestedString(fr.Object, "status", "verifiedIn", b.Stage, "verifiedAt"); at == "" {
		return fmt.Errorf("destination Freight has not been verified")
	}
	return nil
}
