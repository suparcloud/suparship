package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	pr "github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/releaseops"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

type runnerInput struct {
	Environment string `json:"environment"`
	ServiceID   string `json:"serviceId"`
	Tag         string `json:"tag"`
	Digest      string `json:"digest"`
	Rollback    bool   `json:"rollback"`
}
type runnerReview struct {
	runnerInput
	ID        string    `json:"id"`
	Base      string    `json:"base"`
	Revision  string    `json:"revision"`
	ReleaseID string    `json:"releaseId"`
	Expires   time.Time `json:"expires"`
}
type runnerStage struct {
	retryable                        bool
	Environment                      string              `json:"environment"`
	Stage                            string              `json:"stage"`
	Ready                            bool                `json:"ready"`
	Freight                          string              `json:"freight"`
	Revision                         string              `json:"revision"`
	Services                         []map[string]string `json:"services"`
	Clusters                         []string            `json:"clusters"`
	Message                          string              `json:"message"`
	owner                            pr.Ownership
	snapshot                         pr.Snapshot
	warehouse, source, releaseCommit string
}
type releaseBridge struct {
	client          dynamic.Interface
	repo, namespace string
	projects        []string
}
type runnerInventory struct {
	Generation string
	Plan       struct {
		SourceProject, SourceApp string
		Services                 []struct{ ID, Component string }
	}
}

func newReleaseBridge(client dynamic.Interface) http.HandlerFunc {
	b := &releaseBridge{client: client, repo: os.Getenv("SUPARSHIP_RELEASE_REPOSITORY"), namespace: os.Getenv("SUPARSHIP_RELEASE_NAMESPACE"), projects: strings.Split(os.Getenv("SUPARSHIP_RELEASE_PROJECTS"), ",")}
	if b.namespace == "" {
		b.namespace = "suparship-system"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		result, err := b.run(ctx, r)
		if err != nil {
			slog.Warn("release request rejected", "error", err)
			msg := "Release state unavailable. Refresh and review again."
			var rejected runnerRejection
			if errors.As(err, &rejected) {
				msg = string(rejected)
			}
			w.WriteHeader(http.StatusConflict)
			result = map[string]string{"error": msg}
		}
		_ = json.NewEncoder(w).Encode(result)
	}
}

type runnerRejection string

func (e runnerRejection) Error() string { return string(e) }
func (b *releaseBridge) cm() dynamic.ResourceInterface {
	return b.client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(b.namespace)
}
func (b *releaseBridge) run(ctx context.Context, r *http.Request) (any, error) {
	if b.client != nil && b.repo != "" {
		for _, p := range b.projects {
			if p == "" {
				continue
			}
			cm, err := b.cm().Get(ctx, "suparship-service-migration-"+p, metav1.GetOptions{})
			if err != nil {
				return nil, err
			}
			raw, _, _ := u.NestedString(cm.Object, "data", "migration.json")
			var inv runnerInventory
			if err = json.Unmarshal([]byte(raw), &inv); err != nil {
				return nil, err
			}
			if inv.Plan.SourceProject == r.PathValue("project") && inv.Plan.SourceApp == r.PathValue("app") {
				return b.enrolled(ctx, r, p, inv)
			}
		}
	}
	if r.Method != "GET" {
		return nil, runnerRejection("No enrolled release runner.")
	}
	return map[string]bool{"enrolled": false}, nil
}

type runnerGit func(...string) (string, error)

func (b *releaseBridge) enrolled(ctx context.Context, r *http.Request, p string, inv runnerInventory) (any, error) {
	dir, err := os.MkdirTemp("", "release-review-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	git := runnerGit(func(args ...string) (string, error) {
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = dir
		out, e := c.Output()
		return strings.TrimSpace(string(out)), e
	})
	if _, err = git("init", "--bare", "--quiet"); err != nil {
		return nil, err
	}
	if _, err = git("fetch", "--quiet", "--no-tags", "--depth=1", b.repo, "HEAD:refs/heads/catalog"); err != nil {
		return nil, err
	}
	files, err := git("ls-tree", "-r", "--name-only", "catalog", "suparship-releases/"+p+"/")
	if err != nil || files == "" {
		return nil, errors.New("missing ownership")
	}
	var stages []*runnerStage
	for _, file := range strings.Split(files, "\n") {
		raw, e := git("show", "catalog:"+file)
		if e != nil {
			return nil, e
		}
		var o pr.Ownership
		if json.Unmarshal([]byte(raw), &o) != nil || o.Project != p || o.Generation != inv.Generation || o.Destination.Repo != b.repo || o.Path() != file {
			return nil, runnerRejection("Release ownership changed. Review the migration inventory.")
		}
		if o.Retired {
			continue
		}
		s, e := b.stage(ctx, git, o, inv)
		if e != nil {
			return nil, e
		}
		stages = append(stages, s)
	}
	sort.SliceStable(stages, func(i, j int) bool { return stages[i].source == "" && stages[j].source != "" })
	if r.Method == "GET" {
		result := map[string]any{"enrolled": true, "stages": stages}
		cm, e := b.cm().Get(ctx, approvalConfig, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		pending, err := readReview(cm, p)
		if err != nil {
			return nil, err
		}
		if pending.active(time.Now()) && !pending.busy(time.Now()) {
			result["pending"] = pending.Plan
		}
		raw, _, _ := u.NestedString(cm.Object, "data", "workspace-"+p+".json")
		if raw != "" {
			var a releaseops.Approval
			if err = json.Unmarshal([]byte(raw), &a); err != nil {
				return nil, err
			}
			phase, e := b.phase(ctx, p, a)
			if e != nil {
				return nil, e
			}
			result["operation"] = map[string]string{"id": a.Request.Operation, "phase": phase, "message": a.Environment}
		}
		return result, nil
	}
	approve := strings.HasSuffix(r.URL.Path, "/approve")
	var review runnerReview
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8192))
	dec.DisallowUnknownFields()
	if approve {
		var input struct {
			ID string `json:"id"`
		}
		cm, e := b.cm().Get(ctx, approvalConfig, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		pending, e := readReview(cm, p)
		if e != nil {
			return nil, e
		}
		review = pending.Plan
		if dec.Decode(&input) != nil || input.ID == "" || input.ID != review.ID || !pending.active(time.Now()) {
			return nil, runnerRejection("Review expired or superseded. Review this release again.")
		}
	} else {
		review = runnerReview{ID: fmt.Sprintf("web-%x", randomReleaseBytes()), Expires: time.Now().UTC().Add(10 * time.Minute)}
		if dec.Decode(&review.runnerInput) != nil || review.ServiceID == "" || review.Tag == "" {
			return nil, runnerRejection("Select a service, image tag and digest.")
		}
	}
	for _, s := range stages {
		if s.Environment == review.Environment {
			return b.plan(ctx, git, s, stages, review, approve)
		}
	}
	return nil, runnerRejection("Unknown release environment.")
}
func randomReleaseBytes() []byte { var id [16]byte; rand.Read(id[:]); return id[:] }
func (b *releaseBridge) phase(ctx context.Context, p string, a releaseops.Approval) (string, error) {
	entries, err := kube.NewKargoStore(b.client).ReleaseOperation(ctx, p, a.Request.Operation)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.Binding.OperationID == a.Request.Operation && entry.Phase != "" {
			return entry.Phase, nil
		}
	}
	if time.Now().After(a.Expires) {
		return "Expired", nil
	}
	return "Pending", nil
}

func (b *releaseBridge) stage(ctx context.Context, git runnerGit, o pr.Ownership, inv runnerInventory) (*runnerStage, error) {
	d := o.Destination
	if _, err := git("fetch", "--quiet", "--no-tags", "--depth=1", b.repo, "refs/heads/"+d.Branch); err != nil {
		return nil, err
	}
	base, err := git("rev-parse", "FETCH_HEAD")
	if err != nil {
		return nil, err
	}
	raw, err := git("show", base+":"+d.Pointer)
	if err != nil {
		return nil, err
	}
	s := &runnerStage{owner: o, Environment: o.Environment, Stage: o.Stage, Revision: base}
	if err = json.Unmarshal([]byte(raw), &s.snapshot); err != nil {
		return nil, err
	}
	for _, svc := range inv.Plan.Services {
		if a, ok := s.snapshot.Services[svc.ID]; ok {
			s.Services = append(s.Services, map[string]string{"id": svc.ID, "name": svc.Component, "image": a.Image, "tag": a.Tag, "digest": a.Digest})
		}
	}
	ns := gitops.KargoNamespaceForProject(o.Project)
	gv := schema.GroupVersion{Group: "kargo.akuity.io", Version: "v1alpha1"}
	obj, err := b.client.Resource(gv.WithResource("stages")).Namespace(ns).Get(ctx, o.Stage, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	requests, _, _ := u.NestedSlice(obj.Object, "spec", "requestedFreight")
	if len(requests) != 1 {
		return nil, errors.New("expected one warehouse")
	}
	req, _ := requests[0].(map[string]any)
	s.warehouse, _, _ = u.NestedString(req, "origin", "name")
	upstream, _, _ := u.NestedStringSlice(req, "sources", "stages")
	direct, _, _ := u.NestedBool(req, "sources", "direct")
	if len(upstream) == 1 && !direct {
		s.source = upstream[0]
	} else if !direct || len(upstream) != 0 {
		return nil, errors.New("unsupported release chain")
	}
	s.Freight, _, _ = u.NestedString(obj.Object, "status", "lastPromotion", "freight", "name")
	conditions, _, _ := u.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conditions {
		condition, _ := c.(map[string]any)
		if condition["type"] == "Ready" {
			s.Ready = condition["status"] == "True" && condition["observedGeneration"] == obj.GetGeneration()
			s.Message, _ = condition["message"].(string)
		}
	}
	outputs, _, _ := u.NestedSlice(obj.Object, "status", "health", "output")
	nativeBindings := false
	for _, bindings := range d.Bindings {
		for _, binding := range bindings {
			if strings.Contains(binding.Path, "/services/") {
				nativeBindings = true
			}
		}
	}
	legacyPrefix := inv.Plan.SourceProject + "-" + inv.Plan.SourceApp + "-"
	nativePrefix := o.Project + "-"
	validName := func(name string) bool {
		return strings.HasPrefix(name, legacyPrefix) || (nativeBindings && strings.HasPrefix(name, nativePrefix))
	}
	seenApps := map[string]bool{}
	for _, output := range outputs {
		row, _ := output.(map[string]any)
		apps, _, _ := u.NestedSlice(row, "applicationStatuses")
		for _, v := range apps {
			a, _ := v.(map[string]any)
			name, _, _ := u.NestedString(a, "Name")
			health, _, _ := u.NestedString(a, "health", "status")
			syncStatus, _, _ := u.NestedString(a, "sync", "status")
			revisions, _, _ := u.NestedStringSlice(a, "sync", "revisions")
			if !validName(name) || health != "Healthy" || syncStatus != "Synced" || len(revisions) == 0 {
				s.Ready = false
			}
			for _, rev := range revisions {
				if rev != base {
					s.Ready = false
				}
			}
			seenApps[name] = true
			s.Clusters = append(s.Clusters, strings.TrimPrefix(name, legacyPrefix))
		}
	}
	// A failed callback has no Kargo health output. Permit an explicitly
	// reviewed retry only when every live Application still matches the base.
	phase, _, _ := u.NestedString(obj.Object, "status", "lastPromotion", "status", "phase")
	if len(s.Clusters) == 0 && (phase == "Errored" || phase == "Failed" || phase == "Aborted") {
		steps, _, _ := u.NestedSlice(obj.Object, "spec", "promotionTemplate", "spec", "steps")
		s.retryable = true
		for _, step := range steps {
			m, _ := step.(map[string]any)
			if m["uses"] != "argocd-update" {
				continue
			}
			apps, _, _ := u.NestedSlice(m, "config", "apps")
			for _, app := range apps {
				target, _ := app.(map[string]any)
				name, _ := target["name"].(string)
				if !validName(name) || target["namespace"] != "argocd" {
					return nil, errors.New("unexpected release target")
				}
				live, e := b.client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd").Get(ctx, name, metav1.GetOptions{})
				if e != nil {
					return nil, e
				}
				health, _, _ := u.NestedString(live.Object, "status", "health", "status")
				synced, _, _ := u.NestedString(live.Object, "status", "sync", "status")
				revisions, _, _ := u.NestedStringSlice(live.Object, "status", "sync", "revisions")
				if health != "Healthy" || synced != "Synced" || len(revisions) == 0 {
					s.retryable = false
				}
				for _, rev := range revisions {
					if rev != base {
						s.retryable = false
					}
				}
				seenApps[name] = true
				s.Clusters = append(s.Clusters, strings.TrimPrefix(name, legacyPrefix))
			}
		}
	}
	if nativeBindings && len(seenApps) > 0 {
		expected := map[string]bool{}
		for _, svc := range inv.Plan.Services {
			if len(d.Bindings[svc.ID]) > 0 {
				expected[svc.Component] = true
			}
		}
		clusters := map[string]int{}
		shared := false
		for name := range seenApps {
			live, e := b.client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd").Get(ctx, name, metav1.GetOptions{})
			if e != nil {
				return nil, e
			}
			labels := live.GetLabels()
			prefix := legacyPrefix
			if labels[gitops.NativeProjectLabel] != "" {
				project, _, _ := u.NestedString(live.Object, "spec", "project")
				if project != o.Project || labels[gitops.NativeProjectLabel] != project || labels["suparship.io/service"] == "" {
					return nil, errors.New("unexpected AppProject")
				}
				prefix = nativePrefix
			}
			cluster, service := labels["suparship.io/cluster"], labels["suparship.io/service"]
			if service != "" {
				if !expected[service] || cluster == "" || name != prefix+cluster+"-"+service {
					return nil, errors.New("unexpected service target")
				}
				clusters[cluster]++
			} else {
				if !strings.HasPrefix(name, legacyPrefix) {
					return nil, errors.New("unexpected shared Application")
				}
				shared = true
			}
		}
		if len(clusters) > 0 {
			s.Clusters = nil
			for cluster, n := range clusters {
				if shared || n != len(d.Bindings) {
					s.Ready = false
					s.retryable = false
				}
				s.Clusters = append(s.Clusters, cluster)
			}
			sort.Strings(s.Clusters)
		}
	}
	if len(s.Clusters) == 0 {
		s.retryable = false
		s.Ready = false
	}
	for _, bindings := range d.Bindings {
		if len(bindings) != len(s.Clusters) {
			s.retryable = false
			s.Ready = false
		}
		for _, binding := range bindings {
			if _, tail, ok := strings.Cut(binding.Path, "/_clusters/"); ok {
				cluster, _, _ := strings.Cut(tail, "/")
				found := false
				for _, c := range s.Clusters {
					if c == cluster {
						found = true
					}
				}
				if !found {
					s.retryable = false
					s.Ready = false
				}
			}
		}
	}
	if s.Freight != "" {
		f, e := b.client.Resource(gv.WithResource("freights")).Namespace(ns).Get(ctx, s.Freight, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		commits, _, _ := u.NestedSlice(f.Object, "commits")
		for _, c := range commits {
			commit, _ := c.(map[string]any)
			if commit["repoURL"] == b.repo && commit["branch"] == d.ReleaseBranch {
				s.releaseCommit, _ = commit["id"].(string)
			}
		}
		_, verified, _ := u.NestedMap(f.Object, "status", "verifiedIn", o.Stage)
		s.Ready = s.Ready && verified && s.releaseCommit != ""
	} else {
		s.Ready = false
	}
	if !s.Ready {
		s.Message = "Waiting for all release targets and verification."
	}
	return s, nil
}

func (b *releaseBridge) plan(ctx context.Context, git runnerGit, s *runnerStage, stages []*runnerStage, v runnerReview, approve bool) (any, error) {
	o := s.owner
	artifact, ok := s.snapshot.Services[v.ServiceID]
	if !ok {
		return nil, runnerRejection("Service is not release-managed.")
	}
	if approve && v.Base != s.Revision {
		return nil, runnerRejection("Destination changed. Review again.")
	}
	if !s.Ready && !s.retryable && !v.Rollback {
		return nil, runnerRejection("Destination is still reconciling.")
	}
	artifact.Tag = v.Tag
	artifact.Digest = v.Digest
	candidate := s.snapshot
	candidate.Services[v.ServiceID] = artifact
	if err := candidate.Validate(); err != nil {
		return nil, runnerRejection("Invalid image tag or digest.")
	}
	var upstream *runnerStage
	if s.source != "" {
		for _, other := range stages {
			if other.Stage == s.source {
				upstream = other
			}
		}
		if upstream == nil || !upstream.Ready || upstream.snapshot.ID() != candidate.ID() {
			return nil, runnerRejection("The exact release must be verified on every upstream cluster.")
		}
	}
	if v.Rollback {
		if _, err := git("fetch", "--quiet", "--no-tags", "--depth=100", b.repo, "refs/heads/"+o.Destination.Branch); err != nil {
			return nil, err
		}
		history, err := git("log", "--format=%H", s.Revision, "--", o.Destination.Pointer)
		if err != nil {
			return nil, err
		}
		found := false
		for _, rev := range strings.Fields(history) {
			raw, e := git("show", rev+":"+o.Destination.Pointer)
			var previous pr.Snapshot
			if e == nil && json.Unmarshal([]byte(raw), &previous) == nil && previous.Services[v.ServiceID] == artifact {
				found = true
				break
			}
		}
		if !found {
			return nil, runnerRejection("Rollback requires a previously deployed artifact.")
		}
	}
	q, change, err := pr.Prepare(ctx, o, s.Revision, v.ID, candidate, []string{v.ServiceID}, false)
	if err != nil {
		return nil, err
	}
	if len(change.Changed) != 1 {
		return nil, runnerRejection("The selected image is already deployed.")
	}
	if !approve {
		v.Base = s.Revision
		v.ReleaseID = q.ID
		if upstream != nil {
			v.Revision = upstream.releaseCommit
		}
		if err = b.saveReview(ctx, s, v); err != nil {
			return nil, err
		}
		return v, nil
	}
	if q.ID != v.ReleaseID || upstream != nil && v.Revision != upstream.releaseCommit {
		return nil, runnerRejection("Release changed. Review again.")
	}
	cm, err := b.cm().Get(ctx, approvalConfig, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	key := "workspace-" + o.Project + ".json"
	raw, _, _ := u.NestedString(cm.Object, "data", key)
	if raw != "" {
		var prev releaseops.Approval
		if err = json.Unmarshal([]byte(raw), &prev); err != nil {
			return nil, err
		}
		phase, e := b.phase(ctx, o.Project, prev)
		if e != nil {
			return nil, e
		}
		switch phase {
		case "Succeeded", "Failed", "Errored", "Aborted", "Expired":
		default:
			return nil, runnerRejection("Another release is still in progress.")
		}
	}
	claim, err := b.claimReview(ctx, cm, s, v)
	if err != nil {
		return nil, err
	}
	a := releaseops.Approval{AutoSubmit: true, Rollback: v.Rollback, Request: q, Stage: o.Stage, Generation: o.Generation, Environment: o.Environment, Destination: o.Destination, Warehouse: s.warehouse, SourceStage: s.source, ValidationOnly: s.source == "", Expires: time.Now().UTC().Add(15 * time.Minute)}
	if upstream != nil {
		a.Request.Revision = upstream.releaseCommit
	} else {
		a.Request, _, err = pr.Prepare(ctx, o, s.Revision, v.ID, candidate, []string{v.ServiceID}, true)
		if err != nil {
			return nil, err
		}
	}
	if err = a.ValidateDelivery(ctx, b.client); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if err = b.publishApproval(ctx, o.Project, claim, string(encoded)); err != nil {
		return nil, err
	}
	return map[string]string{"id": v.ID, "phase": "Pending", "message": "Waiting for release runner"}, nil
}
