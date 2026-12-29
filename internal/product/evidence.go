package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

// EvidencePolicy is an explicit Project delivery policy. Independent evidence
// applies to every selected Service; strict snapshot evidence requires the
// exact complete resulting composition to have been verified together.
type EvidencePolicy string

const (
	IndependentServiceEvidence EvidencePolicy = "independent-service"
	StrictSnapshotEvidence     EvidencePolicy = "strict-snapshot"
)

// DeliveryTarget is resolved by the trusted coordinator from the current
// environment/cluster configuration, rendered inputs and Argo/Kargo identity.
// Digest includes destination-specific inputs, including secret references, but
// never secret values. SourceCount includes every Git source in the Application.
type DeliveryTarget struct {
	ServiceID            string `json:"serviceID"`
	Environment          string `json:"environment"`
	Cluster              string `json:"cluster"`
	Digest               string `json:"digest"`
	Application          string `json:"application"`
	ApplicationNamespace string `json:"applicationNamespace"`
	SourceCount          int    `json:"sourceCount"`
	Stage                string `json:"stage"`
	Warehouse            string `json:"warehouse"`
}

type DeliveryRequest struct {
	ProjectID           string           `json:"projectID"`
	Generation          string           `json:"generation"`
	Environment         string           `json:"environment"`
	UpstreamEnvironment string           `json:"upstreamEnvironment"`
	OperationID         string           `json:"operationID"`
	ResultTree          string           `json:"resultTree"`
	BaseCommit          string           `json:"baseCommit"`
	KargoNamespace      string           `json:"kargoNamespace"`
	Repository          string           `json:"repository"`
	Policy              EvidencePolicy   `json:"policy"`
	Base                *ProjectRelease  `json:"base,omitempty"`
	Candidate           ProjectRelease   `json:"candidate"`
	Plan                ReleasePlan      `json:"plan"`
	Selected            []string         `json:"selected,omitempty"`
	Targets             []DeliveryTarget `json:"targets"`
	UpstreamTargets     []DeliveryTarget `json:"upstreamTargets"`
}

// DeliveryApproval and VerificationEvidence are content-addressed, server-owned
// records. An ID presented by a caller is not an approval or evidence by itself.
type DeliveryApproval struct {
	ID            string    `json:"id"`
	RequestDigest string    `json:"requestDigest"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type VerificationEvidence struct {
	ID                string         `json:"id"`
	ProjectID         string         `json:"projectID"`
	Generation        string         `json:"generation"`
	ServiceReleaseID  string         `json:"serviceReleaseID"`
	VerificationRunID string         `json:"verificationRunID,omitempty"`
	SnapshotID        string         `json:"snapshotID"`
	Target            DeliveryTarget `json:"target"`
	KargoNamespace    string         `json:"kargoNamespace"`
	Repository        string         `json:"repository"`
	Freight           string         `json:"freight"`
	Promotion         string         `json:"promotion"`
	ManifestCommit    string         `json:"manifestCommit"`
	AppliedCommit     string         `json:"appliedCommit"`
	VerifiedAt        time.Time      `json:"verifiedAt"`
}

const (
	DeliveryApprovalKind     = "delivery-approval"
	VerificationEvidenceKind = "verification-evidence"
)

func named(value string) bool { return len(validation.IsDNS1123Subdomain(value)) == 0 }

func (t DeliveryTarget) valid() bool {
	return t.ServiceID != "" && t.Environment != "" && t.Cluster != "" && releaseDigest.MatchString(t.Digest) && named(t.Application) && named(t.ApplicationNamespace) && t.SourceCount > 0 && named(t.Stage) && named(t.Warehouse)
}

type targetKey struct{ service, environment, cluster string }

func (t DeliveryTarget) key() targetKey { return targetKey{t.ServiceID, t.Environment, t.Cluster} }

func checkTargets(targets []DeliveryTarget, environment string, services map[string]bool) error {
	seen := map[targetKey]bool{}
	covered := map[string]bool{}
	applications := map[[2]string]bool{}
	for _, target := range targets {
		app := [2]string{target.ApplicationNamespace, target.Application}
		if !target.valid() || target.Environment != environment || !services[target.ServiceID] || seen[target.key()] || applications[app] {
			return errors.New("invalid, duplicate or out-of-scope delivery target")
		}
		seen[target.key()] = true
		covered[target.ServiceID] = true
		applications[app] = true
	}
	if len(covered) != len(services) {
		return errors.New("delivery target set is incomplete")
	}
	return nil
}

func (r DeliveryRequest) validate() error {
	if r.ProjectID == "" || r.Generation == "" || r.Environment == "" || r.UpstreamEnvironment == "" || r.Environment == r.UpstreamEnvironment || r.OperationID == "" || !gitObject.MatchString(r.BaseCommit) || !gitObject.MatchString(r.ResultTree) || !named(r.KargoNamespace) || strings.TrimSpace(r.Repository) == "" {
		return errors.New("incomplete production delivery identity")
	}
	if r.Policy != IndependentServiceEvidence && r.Policy != StrictSnapshotEvidence {
		return errors.New("unknown verification policy")
	}
	plan, err := PlanRelease(r.Base, r.Candidate, r.Selected)
	if err != nil || r.Candidate.ProjectID != r.ProjectID || !reflect.DeepEqual(plan, r.Plan) || len(plan.Changed) == 0 {
		return errors.New("release plan does not match the reviewed base and selection")
	}
	changed := map[string]bool{}
	for _, id := range plan.Changed {
		changed[id] = true
	}
	if err = checkTargets(r.Targets, r.Environment, changed); err != nil {
		return err
	}
	required := map[string]bool{}
	if r.Policy == StrictSnapshotEvidence {
		for id := range plan.Result.Members {
			required[id] = true
		}
	} else if len(r.Selected) > 0 {
		for _, id := range r.Selected {
			required[id] = true
		}
	} else {
		for id := range r.Candidate.Members {
			required[id] = true
		}
	}
	return checkTargets(r.UpstreamTargets, r.UpstreamEnvironment, required)
}

// RequestDigest canonically binds the exact reviewed plan, selection, target
// inputs, source policy, generation, operation and destination base commit.
func (r DeliveryRequest) RequestDigest() (string, error) {
	if err := r.validate(); err != nil {
		return "", err
	}
	r.Selected = slices.Clone(r.Selected)
	slices.Sort(r.Selected)
	sortTargets := func(in []DeliveryTarget) []DeliveryTarget {
		out := slices.Clone(in)
		slices.SortFunc(out, func(a, b DeliveryTarget) int {
			if c := strings.Compare(a.ServiceID, b.ServiceID); c != 0 {
				return c
			}
			return strings.Compare(a.Cluster, b.Cluster)
		})
		return out
	}
	r.Targets = sortTargets(r.Targets)
	r.UpstreamTargets = sortTargets(r.UpstreamTargets)
	return releaseHash("delivery-request", r), nil
}

func NewDeliveryApproval(req DeliveryRequest, expires time.Time) (DeliveryApproval, error) {
	digest, err := req.RequestDigest()
	if err != nil {
		return DeliveryApproval{}, err
	}
	if expires.IsZero() || expires.Year() < 1 || expires.Year() > 9999 {
		return DeliveryApproval{}, errors.New("approval requires expiry")
	}
	a := DeliveryApproval{RequestDigest: digest, ExpiresAt: expires.UTC()}
	a.ID = releaseHash("delivery-approval", a)
	return a, nil
}
func (a DeliveryApproval) Validate(req DeliveryRequest, now time.Time) error {
	want, err := NewDeliveryApproval(req, a.ExpiresAt)
	if err != nil || a != want || now.IsZero() || !now.Before(a.ExpiresAt) {
		return errors.New("approval is expired or does not bind this delivery")
	}
	return nil
}

func evidenceID(e VerificationEvidence) string {
	e.ID = ""
	return releaseHash("verification-evidence", e)
}
func (e VerificationEvidence) validate() error {
	if e.VerifiedAt.IsZero() || e.VerifiedAt.Year() < 1 || e.VerifiedAt.Year() > 9999 {
		return errors.New("invalid verification evidence timestamp")
	}
	if e.ID != evidenceID(e) || e.ProjectID == "" || e.Generation == "" || !releaseDigest.MatchString(e.ServiceReleaseID) || !releaseDigest.MatchString(e.SnapshotID) || !e.Target.valid() || !named(e.KargoNamespace) || strings.TrimSpace(e.Repository) == "" || !named(e.Freight) || !named(e.Promotion) || !gitObject.MatchString(e.ManifestCommit) || !gitObject.MatchString(e.AppliedCommit) || e.VerifiedAt.IsZero() {
		return errors.New("invalid verification evidence record")
	}
	return nil
}

func createImmutableRecord(ctx context.Context, store RecordStore, kind, id string, data any) error {
	if store == nil {
		return errors.New("server-owned delivery record store unavailable")
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = store.Create(ctx, Record{Kind: kind, ID: id, Data: raw})
	if errors.Is(err, ErrConflict) {
		existing, e := store.Get(ctx, kind, id)
		if e == nil && existing.Kind == kind && existing.ID == id && string(existing.Data) == string(raw) {
			return nil
		}
	}
	return err
}

// StoreDeliveryApproval is called only after server-side authorization and
// review. The resulting durable record is retrieved again before publication.
func StoreDeliveryApproval(ctx context.Context, store RecordStore, req DeliveryRequest, expires, now time.Time) (DeliveryApproval, error) {
	a, err := NewDeliveryApproval(req, expires)
	if err != nil {
		return DeliveryApproval{}, err
	}
	if err = a.Validate(req, now); err != nil {
		return DeliveryApproval{}, err
	}
	return a, createImmutableRecord(ctx, store, DeliveryApprovalKind, a.ID, a)
}

// StoreVerificationEvidence is for the trusted deployment observer, after it
// has read the immutable snapshot at ManifestCommit and checked applied target
// inputs against AppliedCommit. It verifies the corresponding live Kargo
// Freight and exact Promotion before persisting the observed evidence.
func StoreVerificationEvidence(ctx context.Context, client dynamic.Interface, store RecordStore, e VerificationEvidence, release ServiceRelease, snapshot ProjectRelease, now time.Time) (VerificationEvidence, error) {
	e.VerifiedAt = e.VerifiedAt.UTC()
	if e.VerifiedAt.IsZero() || e.VerifiedAt.Year() < 1 || e.VerifiedAt.Year() > 9999 {
		return VerificationEvidence{}, errors.New("invalid verification evidence timestamp")
	}
	e.ID = evidenceID(e)
	if release.Validate() != nil || snapshot.Validate() != nil || release.ProjectID != e.ProjectID || snapshot.ProjectID != e.ProjectID || release.ServiceID != e.Target.ServiceID || release.ID != e.ServiceReleaseID || snapshot.ID != e.SnapshotID || snapshot.Members[release.ServiceID] != release.ID {
		return VerificationEvidence{}, errors.New("verification does not bind the immutable release pins")
	}
	if err := verifyKargoEvidence(ctx, client, e, now); err != nil {
		return VerificationEvidence{}, err
	}
	return e, createImmutableRecord(ctx, store, VerificationEvidenceKind, e.ID, e)
}

var evidenceFreightGVR = schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "freights"}
var evidencePromotionGVR = schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "promotions"}
var evidenceStageGVR = schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "stages"}

func verifyKargoEvidence(ctx context.Context, client dynamic.Interface, e VerificationEvidence, now time.Time) error {
	if err := e.validate(); err != nil {
		return err
	}
	if client == nil || now.IsZero() || e.VerifiedAt.After(now) {
		return errors.New("Kargo verification unavailable or from the future")
	}
	fr, err := client.Resource(evidenceFreightGVR).Namespace(e.KargoNamespace).Get(ctx, e.Freight, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read verified upstream Freight: %w", err)
	}
	origin, _, _ := unstructured.NestedMap(fr.Object, "origin")
	commits, _, _ := unstructured.NestedSlice(fr.Object, "commits")
	if origin["kind"] != "Warehouse" || origin["name"] != e.Target.Warehouse || len(commits) != 1 {
		return errors.New("Freight origin or immutable snapshot source differs")
	}
	commit, ok := commits[0].(map[string]any)
	if !ok || commit["repoURL"] != e.Repository || commit["id"] != e.ManifestCommit {
		return errors.New("Freight does not identify the observed immutable manifest")
	}
	verified, _, _ := unstructured.NestedString(fr.Object, "status", "verifiedIn", e.Target.Stage, "verifiedAt")
	verifiedAt, err := time.Parse(time.RFC3339Nano, verified)
	if err != nil || verifiedAt.Before(e.VerifiedAt) || verifiedAt.After(now) {
		return errors.New("Freight has no current upstream verification")
	}
	pr, err := client.Resource(evidencePromotionGVR).Namespace(e.KargoNamespace).Get(ctx, e.Promotion, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read verified upstream Promotion: %w", err)
	}
	stage, _, _ := unstructured.NestedString(pr.Object, "spec", "stage")
	freight, _, _ := unstructured.NestedString(pr.Object, "spec", "freight")
	phase, _, _ := unstructured.NestedString(pr.Object, "status", "phase")
	finished, _, _ := unstructured.NestedString(pr.Object, "status", "finishedAt")
	finishedAt, err := time.Parse(time.RFC3339Nano, finished)
	if err != nil || stage != e.Target.Stage || freight != e.Freight || phase != "Succeeded" || finishedAt.After(e.VerifiedAt) {
		return errors.New("upstream Promotion did not verify the recorded target")
	}
	checks, _, _ := unstructured.NestedSlice(pr.Object, "status", "healthChecks")
	matches := 0
	for _, raw := range checks {
		check, ok := raw.(map[string]any)
		if !ok || check["uses"] != "argocd-update" {
			continue
		}
		apps, _, _ := unstructured.NestedSlice(check, "config", "apps")
		for _, raw := range apps {
			app, ok := raw.(map[string]any)
			if !ok || app["name"] != e.Target.Application || app["namespace"] != e.Target.ApplicationNamespace {
				continue
			}
			revisions, _, err := unstructured.NestedStringSlice(app, "desiredRevisions")
			if err != nil || len(revisions) != e.Target.SourceCount {
				return errors.New("upstream Promotion lacks exact source revisions")
			}
			for _, revision := range revisions {
				if revision != e.AppliedCommit {
					return errors.New("upstream Promotion verified a different revision")
				}
			}
			matches++
		}
	}
	if matches != 1 {
		return errors.New("upstream Promotion has missing or ambiguous target health checks")
	}
	return nil
}

func destinationAllowsEvidence(ctx context.Context, client dynamic.Interface, r DeliveryRequest, target DeliveryTarget, e VerificationEvidence, now time.Time) error {
	if target.Warehouse != e.Target.Warehouse || target.Stage == e.Target.Stage {
		return errors.New("destination and upstream delivery scope differ")
	}
	stage, err := client.Resource(evidenceStageGVR).Namespace(r.KargoNamespace).Get(ctx, target.Stage, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read production Stage policy: %w", err)
	}
	requests, _, _ := unstructured.NestedSlice(stage.Object, "spec", "requestedFreight")
	for _, raw := range requests {
		request, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		origin, _, _ := unstructured.NestedMap(request, "origin")
		if origin["kind"] != "Warehouse" || origin["name"] != target.Warehouse {
			continue
		}
		direct, _, _ := unstructured.NestedBool(request, "sources", "direct")
		stages, _, _ := unstructured.NestedStringSlice(request, "sources", "stages")
		strategy, _, _ := unstructured.NestedString(request, "sources", "availabilityStrategy")
		if direct {
			return errors.New("production Stage allows direct unverified Freight")
		}
		if !slices.Contains(stages, e.Target.Stage) || (strategy != "" && strategy != "OneOf" && strategy != "All") {
			continue
		}
		if strategy == "All" {
			fr, err := client.Resource(evidenceFreightGVR).Namespace(r.KargoNamespace).Get(ctx, e.Freight, metav1.GetOptions{})
			if err != nil {
				return err
			}
			for _, upstream := range stages {
				raw, _, _ := unstructured.NestedString(fr.Object, "status", "verifiedIn", upstream, "verifiedAt")
				when, err := time.Parse(time.RFC3339Nano, raw)
				if err != nil || when.After(now) {
					return errors.New("production policy requires additional upstream verifications")
				}
			}
		}
		return nil
	}
	return errors.New("production Stage does not require the recorded verified upstream")
}

// ValidateDeliveryEvidence is the production gate, called under the writer
// reservation immediately before publication. The request is rebuilt from live
// authoritative product state and target render inputs. Approval and evidence
// are loaded by ID from the server-owned store; client-supplied record bodies
// are never accepted. The supplied immutable Service releases must cover the
// resulting composition; their IDs are independently recomputed.
func ValidateDeliveryEvidence(ctx context.Context, client dynamic.Interface, store RecordStore, req DeliveryRequest, releases []ServiceRelease, evidenceIDs []string, approvalID string, now time.Time) error {
	if store == nil || client == nil {
		return errors.New("production evidence store or Kargo client unavailable")
	}
	if err := req.validate(); err != nil {
		return err
	}
	if !releaseDigest.MatchString(approvalID) {
		return errors.New("invalid approval identity")
	}
	ar, err := store.Get(ctx, DeliveryApprovalKind, approvalID)
	if err != nil {
		return fmt.Errorf("load delivery approval: %w", err)
	}
	var approval DeliveryApproval
	if ar.Kind != DeliveryApprovalKind || ar.ID != approvalID || json.Unmarshal(ar.Data, &approval) != nil || approval.ID != approvalID {
		return errors.New("invalid persisted approval")
	}
	if err = approval.Validate(req, now); err != nil {
		return err
	}
	pins := map[string]string{}
	for _, release := range releases {
		if release.Validate() != nil || release.ProjectID != req.ProjectID || req.Plan.Result.Members[release.ServiceID] != release.ID || pins[release.ServiceID] != "" {
			return errors.New("release pins differ from the approved composition")
		}
		pins[release.ServiceID] = release.ID
	}
	if len(pins) != len(req.Plan.Result.Members) {
		return errors.New("approved composition has missing immutable pins")
	}
	required := map[targetKey]DeliveryTarget{}
	for _, target := range req.UpstreamTargets {
		required[target.key()] = target
	}
	if len(evidenceIDs) != len(required) {
		return errors.New("incomplete or extra upstream evidence")
	}
	// One stage must prove all clusters of a service together. Combining
	// partial successes from different promotions can hide a failed rollout.
	type stageService struct{ stage, service string }
	type execution struct{ promotion, freight, applied string }
	runs := map[stageService]execution{}
	var snapshotFreight, snapshotCommit, verificationRun string
	seen := map[targetKey]bool{}
	for _, id := range evidenceIDs {
		if !releaseDigest.MatchString(id) {
			return errors.New("invalid verification evidence identity")
		}
		record, err := store.Get(ctx, VerificationEvidenceKind, id)
		if err != nil {
			return fmt.Errorf("load verification evidence: %w", err)
		}
		var e VerificationEvidence
		if record.Kind != VerificationEvidenceKind || record.ID != id || json.Unmarshal(record.Data, &e) != nil || e.ID != id || e.ProjectID != req.ProjectID || e.Generation != req.Generation || e.KargoNamespace != req.KargoNamespace || e.Repository != req.Repository || e.ServiceReleaseID != pins[e.Target.ServiceID] || seen[e.Target.key()] || required[e.Target.key()] != e.Target {
			return errors.New("upstream verification does not match the approved Service pins and targets")
		}
		seen[e.Target.key()] = true
		key := stageService{e.Target.Stage, e.Target.ServiceID}
		run := execution{e.Promotion, e.Freight, e.AppliedCommit}
		if prior, ok := runs[key]; ok && prior != run {
			return errors.New("cluster verifications must cover the same service promotion and applied commit")
		}
		runs[key] = run
		if req.Policy == StrictSnapshotEvidence {
			if e.SnapshotID != req.Plan.Result.ID || e.VerificationRunID == "" {
				return errors.New("strict verification requires the exact result snapshot")
			}
			if snapshotFreight == "" {
				snapshotFreight, snapshotCommit, verificationRun = e.Freight, e.ManifestCommit, e.VerificationRunID
			} else if e.Freight != snapshotFreight || e.ManifestCommit != snapshotCommit || e.VerificationRunID != verificationRun {
				return errors.New("strict verification cannot combine different Freight or verification runs")
			}
		}
		if err = verifyKargoEvidence(ctx, client, e, now); err != nil {
			return err
		}
		for _, target := range req.Targets {
			if target.ServiceID == e.Target.ServiceID {
				if err = destinationAllowsEvidence(ctx, client, req, target, e, now); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
