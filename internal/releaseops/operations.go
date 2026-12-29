// Package releaseops binds operator-approved immutable requests to Kargo.
// Approvals are mounted read-only and re-read on every submission and callback.
package releaseops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/servicemigration"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/dynamic"
)

type Approval struct {
	AutoSubmit     bool                       `json:"autoSubmit,omitempty"`
	Rollback       bool                       `json:"rollback,omitempty"`
	Generation     string                     `json:"generation"`
	Environment    string                     `json:"environment"`
	Request        projectrelease.Request     `json:"request"`
	Destination    projectrelease.Destination `json:"destination"`
	Stage          string                     `json:"stage"`
	Warehouse      string                     `json:"warehouse"`
	SourceStage    string                     `json:"sourceStage"`
	ValidationOnly bool                       `json:"validationOnly,omitempty"`
	Expires        time.Time                  `json:"expires"`
	Hold           bool                       `json:"hold,omitempty"`
}

func List(dir, project string) ([]Approval, error) {
	if project == "" {
		return nil, errors.New("project required")
	}
	return activeApprovals(dir, project)
}

func activeApprovals(dir, project string) ([]Approval, error) {
	out := []Approval{}
	if dir == "" {
		return nil, errors.New("approval directory and project required")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	stages, ids := map[string]bool{}, map[string]bool{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") || entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		var a Approval
		if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF {
			return nil, errors.New("invalid approval document")
		}
		if (project != "" && a.Request.Project != project) || a.Hold || !time.Now().Before(a.Expires) {
			continue
		}
		stageKey, operationKey := a.Request.Project+"\x00"+a.Stage, a.Request.Project+"\x00"+a.Request.Operation
		if a.Request.Project == "" || a.Generation == "" || a.Environment == "" || a.Stage == "" || a.Request.Operation == "" || a.Warehouse == "" || a.Destination.Repo == "" || a.ValidationOnly != (a.SourceStage == "") || a.SourceStage == a.Stage || stages[stageKey] || ids[operationKey] {
			return nil, errors.New("invalid or competing release approvals")
		}
		stages[stageKey] = true
		ids[operationKey] = true
		out = append(out, a)
	}
	return out, nil
}

func lookup(dir, project, op string) (Approval, error) {
	all, err := List(dir, project)
	if err != nil {
		return Approval{}, err
	}
	for _, a := range all {
		if a.Request.Operation == op {
			return a, nil
		}
	}
	return Approval{}, errors.New("release operation not approved")
}

// Selector identifies an existing authorized request. When both forms are
// supplied, all fields must match the same approval.
type Selector struct {
	ServiceID   string `json:"serviceID,omitempty"`
	Operation   string `json:"operation,omitempty"`
	ReleaseID   string `json:"releaseID,omitempty"`
	Environment string `json:"environment,omitempty"`
}

func (s Selector) Validate() error {
	if (s.ReleaseID == "") != (s.Environment == "") || (s.Operation == "" && s.ReleaseID == "") {
		return errors.New("select an operation or both releaseID and environment")
	}
	return nil
}

func selectApproval(dir, project string, selector Selector, rollback bool) (Approval, error) {
	if err := selector.Validate(); err != nil {
		return Approval{}, err
	}
	approvals, err := List(dir, project)
	if err != nil {
		return Approval{}, err
	}
	var match *Approval
	for _, a := range approvals {
		if (selector.Operation != "" && a.Request.Operation != selector.Operation) ||
			(selector.ReleaseID != "" && (a.Request.ID != selector.ReleaseID || a.Environment != selector.Environment)) ||
			a.Rollback != rollback ||
			(selector.ServiceID != "" && (len(a.Request.Selected) != 1 || a.Request.Selected[0] != selector.ServiceID)) {
			continue
		}
		if match != nil {
			return Approval{}, errors.New("ambiguous approved release operation")
		}
		selected := a
		match = &selected
	}
	if match == nil {
		return Approval{}, errors.New("matching release operation not approved")
	}
	return *match, nil
}

// SubmitSelected submits precisely the operator-approved selection and intent.
func SubmitSelected(ctx context.Context, client dynamic.Interface, dir, project string, selector Selector, rollback bool) (string, string, error) {
	approval, err := selectApproval(dir, project, selector, rollback)
	if err != nil {
		return "", "", err
	}
	name, err := submitExpected(ctx, client, dir, project, approval.Request.Operation, &approval)
	return approval.Request.Operation, name, err
}

func (a Approval) ownership() projectrelease.Ownership {
	return projectrelease.Ownership{Project: a.Request.Project, Stage: a.Stage, Generation: a.Generation, Environment: a.Environment, Destination: a.Destination}
}

// ValidateDelivery checks the current adoption and delivery configuration
// without submitting a Promotion or writing Git.
func (a Approval) ValidateDelivery(ctx context.Context, client dynamic.Interface) error {
	return a.check(ctx, client)
}

func (a Approval) check(ctx context.Context, client dynamic.Interface) error {
	_, err := a.deliveryPlan(ctx, client)
	return err
}

func (a Approval) deliveryPlan(ctx context.Context, client dynamic.Interface) (servicemigration.Plan, error) {
	for _, bindings := range a.Destination.Bindings {
		for _, binding := range bindings {
			if binding.ActivationChart != "" && (a.SourceStage == "" || a.ValidationOnly || a.SourceStage == a.Stage || (binding.StagingStage != "" && a.SourceStage != binding.StagingStage)) {
				return servicemigration.Plan{}, errors.New("production activation requires verified upstream Freight")
			}
		}
	}
	if client == nil {
		return servicemigration.Plan{}, errors.New("Kargo client unavailable")
	}
	plan, err := servicemigration.LoadShadow(ctx, client, a.Request.Project, a.Generation)
	if err != nil {
		return plan, err
	}
	if len(plan.Blockers) > 0 {
		return plan, errors.New("migration blocked")
	}
	if err = servicemigration.ValidateDeliveryBindings(plan, a.Environment, a.Destination); err != nil {
		return plan, err
	}
	found := map[string]bool{}
	for _, d := range plan.Destinations {
		if d.Environment != a.Environment {
			continue
		}
		if d.PinnedImage || d.AutoPromote {
			return plan, errors.New("pinned destination or legacy automation enabled")
		}
		found[d.ServiceID] = true
	}
	if len(a.Destination.Bindings) == 0 {
		return plan, errors.New("missing service bindings")
	}
	for id := range a.Destination.Bindings {
		if !found[id] {
			return plan, errors.New("binding outside migration plan")
		}
	}
	selected := map[string]bool{}
	for _, id := range a.Request.Selected {
		if selected[id] || len(a.Destination.Bindings[id]) == 0 {
			return plan, errors.New("invalid service release selection")
		}
		selected[id] = true
	}
	if err = a.checkWriters(ctx, client, plan); err != nil {
		return plan, err
	}
	if plan.MappingGeneration != "" {
		if err = a.checkMappedArgoTargets(ctx, client, plan); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func (a Approval) binding(freight string) kube.ProjectReleaseBinding {
	data, _ := json.Marshal(a)
	hash := sha256.Sum256(data)
	key := sha256.Sum256([]byte(a.Request.Operation))
	return kube.ProjectReleaseBinding{
		ReleaseID: a.Request.ID, Environment: a.Environment, Generation: a.Generation, Rollback: a.Rollback, Selected: a.Request.Selected,
		Project: a.Request.Project, Promotion: fmt.Sprintf("release-%x", key[:20]), Stage: a.Stage, Warehouse: a.Warehouse, Freight: freight,
		RepoURL: a.Destination.Repo, ReleaseCommit: a.Request.Revision, BaseCommit: a.Request.Base, OperationID: a.Request.Operation,
		SourceStage: a.SourceStage, Payload: json.RawMessage(fmt.Sprintf(`{"approval":"%x"}`, hash)),
	}
}
func (a Approval) bindingForPlan(freight string, plan servicemigration.Plan) kube.ProjectReleaseBinding {
	b := a.binding(freight)
	if plan.MappingGeneration != "" {
		b.SourceProject = plan.SourceProject
		b.SourceApp = plan.SourceApp
	}
	return b
}

func approved(ctx context.Context, client dynamic.Interface, dir, project, op string, create bool, expected *Approval) (*kube.KargoStore, kube.ProjectReleaseBinding, error) {
	var b kube.ProjectReleaseBinding
	if client == nil {
		return nil, b, errors.New("Kargo client unavailable")
	}
	a, err := lookup(dir, project, op)
	if err != nil {
		return nil, b, err
	}
	if expected != nil && !reflect.DeepEqual(*expected, a) {
		return nil, b, errors.New("approval changed")
	}
	plan, err := a.deliveryPlan(ctx, client)
	if err != nil {
		return nil, b, err
	}
	store := kube.NewKargoStore(client)
	resolve := store.ResolveProjectReleaseFreight
	if create {
		resolve = store.EnsureProjectReleaseFreight
	}
	freight, err := resolve(ctx, project, a.Warehouse, a.Destination.Repo, a.Request.Revision)
	if err != nil {
		return nil, b, err
	}
	return store, a.bindingForPlan(freight, plan), nil
}
func Submit(ctx context.Context, client dynamic.Interface, dir, project, op string) (string, error) {
	return submit(ctx, client, dir, project, op, nil)
}

func submit(ctx context.Context, client dynamic.Interface, dir, project, op string, expected *Approval) (string, error) {
	if expected != nil && !expected.AutoSubmit {
		return "", errors.New("automatic approval changed")
	}
	return submitExpected(ctx, client, dir, project, op, expected)
}

func submitExpected(ctx context.Context, client dynamic.Interface, dir, project, op string, expected *Approval) (string, error) {
	s, b, err := approved(ctx, client, dir, project, op, true, expected)
	if err != nil {
		return "", err
	}
	existing, err := existingOperationBinding(ctx, s, b.Project, b.OperationID)
	if err != nil {
		return "", err
	}
	if existing != nil {
		b, err = adoptExistingBinding(b, existing)
		if err != nil {
			return "", err
		}
		// A submitted operation is idempotent even after a later operation
		// has acquired the destination. Do not change that newer Lease.
		if _, err = s.BoundPromotionStatus(ctx, b); err == nil {
			return b.Promotion, nil
		}
		if !apierrors.IsNotFound(err) {
			return "", err
		}
		if err = requireNewerPromotion(ctx, client, b); err != nil {
			return "", err
		}
		if err = reserve(ctx, client, b); err != nil {
			return "", err
		}
	} else {
		b, err = allocatePromotion(ctx, client, b)
		if err != nil {
			return "", err
		}
	}
	if err = requireNewerPromotion(ctx, client, b); err != nil {
		return "", err
	}
	return s.SubmitBoundPromotion(ctx, b)
}
func Status(ctx context.Context, client dynamic.Interface, dir, project, op string) (string, error) {
	s, b, err := approved(ctx, client, dir, project, op, false, nil)
	if err != nil {
		return "", err
	}
	existing, err := existingOperationBinding(ctx, s, b.Project, b.OperationID)
	if err != nil {
		return "", err
	}
	b, err = adoptExistingBinding(b, existing)
	if err != nil {
		return "", err
	}
	return s.BoundPromotionStatus(ctx, b)
}

// Handler serves only the Kargo HTTP step. The callback cannot select a repo,
// revision or service mapping outside its persisted, active authorization.
func Handler(client dynamic.Interface, dir, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /publish", func(w http.ResponseWriter, r *http.Request) {
		if len(token) < 32 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		q := r.URL.Query()
		resolve := func() (kube.ProjectReleaseBinding, error) {
			return kube.NewKargoStore(client).ResolveProjectReleaseBinding(ctx, q.Get("project"), q.Get("stage"), q.Get("promotion"), q.Get("freight"), q.Get("releaseCommit"))
		}
		b, err := resolve()
		if err != nil {
			http.Error(w, "invalid promotion binding", http.StatusForbidden)
			return
		}
		a, err := lookup(dir, b.Project, b.OperationID)
		if err != nil {
			http.Error(w, "approval unavailable or changed", http.StatusForbidden)
			return
		}
		plan, err := a.deliveryPlan(ctx, client)
		expected := a.bindingForPlan(b.Freight, plan)
		expected.Promotion = b.Promotion
		if err != nil || !a.ownsPromotionName(b.Promotion) || !reflect.DeepEqual(expected, b) {
			http.Error(w, "approval unavailable or changed", http.StatusForbidden)
			return
		}
		result, err := projectrelease.PublishChecked(ctx, a.ownership(), a.Request, func() error {
			live, err := resolve()
			current, e := lookup(dir, b.Project, b.OperationID)
			if err != nil || e != nil || !reflect.DeepEqual(live, b) || !reflect.DeepEqual(current, a) {
				return errors.New("authorization changed")
			}
			if err := a.check(ctx, client); err != nil {
				return err
			}
			return checkHolder(ctx, client, b)
		})
		if err != nil {
			http.Error(w, "release publication failed, reconcile before retry", http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	return mux
}
