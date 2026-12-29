package changerequest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"sigs.k8s.io/yaml"
)

type Service struct {
	CheckCurrent func(context.Context) error
	// RenderValues uses the normal publisher in an isolated directory, without
	// committing, pushing, or mutating active app state.
	RenderValues func(context.Context, *domain.App, Scope, []byte) (map[string]any, error)
	Config       Config
	Store        *Store
	Apps         domain.AppStore
	Authz        rbac.Authorizer
	GitHub       *GitHub
	Argo         *Argo
}

func New(c Config, store *Store, apps domain.AppStore, authz rbac.Authorizer) *Service {
	s := &Service{Config: c, Store: store, Apps: apps, Authz: authz, GitHub: &GitHub{Config: c}, Argo: &Argo{Config: c}}
	s.Argo.DefaultBranch = func(ctx context.Context) (string, error) {
		var repo struct {
			DefaultBranch string `json:"default_branch"`
		}
		err := s.GitHub.Do(ctx, "GET", s.GitHub.repo(), nil, &repo)
		return repo.DefaultBranch, err
	}
	return s
}
func newID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func (s *Service) Identity(ctx context.Context, user string) (Identity, error) {
	if user == "" {
		return Identity{}, fmt.Errorf("sign in to review changes")
	}
	ids, e := s.Store.Identities(ctx)
	if e != nil {
		return Identity{}, e
	}
	for _, id := range ids {
		if id.User == user {
			return id, nil
		}
	}
	if !s.Config.RequireApproval {
		return Identity{User: user}, nil
	}
	return Identity{}, fmt.Errorf("link your GitHub account before requesting or reviewing changes")
}
func (s *Service) eligible(ctx context.Context, r *Request, id Identity) (bool, error) {
	if id.User == r.Author.User || (id.GitHubID != 0 && id.GitHubID == r.Author.GitHubID) {
		return false, nil
	}
	ok, e := s.Authz.Authorize(ctx, rbac.Identity{Username: id.User}, r.Scope.Project, rbac.RoleProjectAdmin)
	if e != nil || !ok {
		return false, e
	}
	return s.GitHub.CanReview(ctx, id)
}
func (s *Service) requestAuthor(ctx context.Context, scope Scope, user string) (Identity, error) {
	id, err := s.Identity(ctx, user)
	if err != nil {
		return Identity{}, err
	}
	list, err := s.Store.List(ctx)
	if err != nil {
		return Identity{}, err
	}
	for _, r := range list {
		if r.Scope.Key() == scope.Key() && (r.State == "preparing" || r.State == "open") {
			return Identity{}, fmt.Errorf("this app/environment already has an open request: %s", r.ID)
		}
	}
	return id, nil
}

func (s *Service) Create(ctx context.Context, scope Scope, user, title string, patch Patch) (*Request, error) {
	return s.create(ctx, scope, user, title, patch, nil, false, false)
}

// CreateFromValues rejects drafts based on outdated saved overrides.
func (s *Service) CreateFromValues(ctx context.Context, scope Scope, user, title string, patch Patch, before map[string]any) (*Request, error) {
	return s.create(ctx, scope, user, title, patch, &before, false, false)
}
func (s *Service) CreateValues(ctx context.Context, scope Scope, user, title string, values Patch, before map[string]any) (*Request, error) {
	return s.create(ctx, scope, user, title, values, &before, true, false)
}
func (s *Service) create(ctx context.Context, scope Scope, user, title string, patch Patch, before *map[string]any, valuesMode, preview bool) (*Request, error) {
	if e := ValidatePatch(patch); e != nil {
		return nil, e
	}
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 200 {
		return nil, fmt.Errorf("title must contain 1–200 characters")
	}
	id := Identity{User: user}
	if !preview {
		var e error
		id, e = s.requestAuthor(ctx, scope, user)
		if e != nil {
			return nil, e
		}
	}
	app, e := s.Apps.GetApp(ctx, scope.Project, scope.App)
	if e != nil {
		return nil, e
	}
	if before != nil {
		current := Values(app, scope)
		if current == nil {
			current = map[string]any{}
		}
		if Digest(current) != Digest(*before) {
			return nil, fmt.Errorf("saved values changed since editing began; reload and reconcile your draft")
		}
	}
	if scope.Component != "" {
		found := false
		for _, c := range app.Spec.Components {
			if c.Name == scope.Component && c.Enabled {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("configured component is not enabled")
		}
	} else if app.Spec.IsComposed() {
		return nil, fmt.Errorf("composed apps require an explicit component")
	}
	r := &Request{ID: newID(), Scope: scope, Author: id, Title: title, Patch: patch, Before: Selected(Values(app, scope), patch), AppDigest: Digest(app.Spec), State: "preparing", CreatedAt: time.Now().UTC(), Reviews: []Review{}}
	if valuesMode {
		r.ValuesMode = true
		r.Before = Patch(ValuesObject(Values(app, scope)))
		if Digest(r.Before) == Digest(r.Patch) {
			return nil, fmt.Errorf("values are unchanged")
		}
	}
	r.Branch = "suparship/change-" + r.ID
	if preview {
		r.PreviewOnly = true
		r.State = "preview"
		return r, nil
	}
	if e = s.Store.Save(ctx, r); e != nil {
		return nil, e
	}
	return r, nil
}
func (s *Service) prepare(ctx context.Context, r *Request) error {
	app, e := s.Apps.GetApp(ctx, r.Scope.Project, r.Scope.App)
	if e != nil {
		return e
	}
	if Digest(app.Spec) != r.AppDigest {
		return fmt.Errorf("active settings changed; close this request and create a new proposal")
	}
	base, e := s.GitHub.Base(ctx)
	if e != nil {
		return e
	}
	files := map[string][]byte{}
	if len(r.ComponentChanges) > 0 {
		var drafts []ComponentDraft
		for name := range r.ComponentChanges {
			drafts = append(drafts, ComponentDraft{name, obj(r.Before[name]), obj(r.Patch[name])})
		}
		files, e = s.componentFiles(ctx, r, app, base, drafts)
		if e != nil {
			return e
		}
	} else {
		raw, e := s.GitHub.File(ctx, r.Scope.ValuesPath, base)
		if e != nil {
			return e
		}
		var values map[string]any
		if e = yaml.Unmarshal(raw, &values); e != nil {
			return e
		}
		if values == nil {
			return fmt.Errorf("empty GitOps values")
		}
		if r.ValuesMode {
			if s.RenderValues == nil {
				return fmt.Errorf("review values renderer is unavailable")
			}
			before, err := s.RenderValues(ctx, app, r.Scope, raw)
			if err != nil {
				return err
			}
			proposed := Clone(app)
			SetValues(proposed, r.Scope, r.Patch)
			after, err := s.RenderValues(ctx, proposed, r.Scope, raw)
			if err != nil {
				return err
			}
			r.GitChanges = ValueChanges(before, after)
			ApplyValueChanges(values, r.GitChanges)
			r.GitDigest = Digest(values)
		} else {
			Merge(values, r.Patch)
		}
		next, e := yaml.Marshal(values)
		if e != nil {
			return e
		}

		files[r.Scope.ValuesPath] = next
	}
	marker, _ := json.MarshalIndent(r.Marker(), "", "  ")
	r.Base = base
	if e = s.Argo.Validate(ctx, r.Scope); e != nil {
		return e
	}
	// Persist the marker before publishing so a crash can recover its exact
	// replacement/deletion semantics from the merged Git marker. Keep the job
	// preparing until publication succeeds, including when rebasing an open PR.
	if !r.PreviewOnly {
		r.State = "preparing"
		if e = s.Store.Save(ctx, r); e != nil {
			return e
		}
	}
	files[r.Scope.Marker()] = marker
	if e = s.GitHub.Publish(ctx, r, files); e != nil {
		return e
	}
	if r.PreviewOnly {
		return nil
	}
	r.State = "open"
	r.Ready = false
	// Retain review history; approvals are bound to their original head.
	r.CheckedAt = time.Time{}
	return s.Store.Save(ctx, r)
}
func (s *Service) invalidate(ctx context.Context, r *Request, reason string) error {
	r.Ready = false
	for _, name := range []string{"approval", "validation", "deployment-diff"} {
		if e := s.GitHub.Check(ctx, r, name, "failure", reason); e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) approval(ctx context.Context, r *Request) (bool, error) {
	ids, e := s.Store.Identities(ctx)
	if e != nil {
		return false, e
	}
	byID := map[int64]Identity{}
	for _, id := range ids {
		byID[id.GitHubID] = id
	}
	github, e := s.GitHub.Reviews(ctx, r)
	if e != nil {
		return false, e
	}
	reviews := []Review{}
	for _, v := range r.Reviews {
		if v.Origin == "ui" {
			reviews = append(reviews, v)
		}
	}
	reviews = append(reviews, github...)
	sort.SliceStable(reviews, func(i, j int) bool { return reviews[i].At.Before(reviews[j].At) })
	latest := map[int64]Review{}
	for _, v := range reviews {
		if id, ok := byID[v.GitHubID]; ok {
			v.User = id.User
			latest[v.GitHubID] = v
		}
	}
	r.Reviews = reviews
	if !s.Config.RequireApproval {
		return true, nil
	}
	approved := false
	for id, v := range latest {
		ok, e := s.eligible(ctx, r, byID[id])
		if e != nil {
			return false, e
		}
		if !ok {
			continue
		}
		if v.Verdict == "changes_requested" {
			return false, nil
		}
		if v.Head == r.Head && v.Verdict == "approved" {
			approved = true
		}
	}
	return approved, nil
}

// Refresh always derives PR state from GitHub, making duplicate, delayed and
// missing webhooks harmless. The caller holds Store.Lock with a bounded context.
func (s *Service) Refresh(ctx context.Context, r *Request) (refreshErr error) {
	if r.State == "applying" || (r.State == "merged" && r.AppliedBy != "") {
		return s.finishApply(ctx, r)
	}
	if r.PreviewOnly {
		if r.State == "preview" && time.Since(r.CreatedAt) > time.Hour {
			return s.Close(ctx, r)
		}
		return nil
	}
	// PAT statuses are append-only and limited per context/SHA. Preserve an
	// unchanged successful status during polling; fail it on any validation error.
	if s.Config.UseExistingConnections {
		defer func() {
			if refreshErr != nil && (r.State == "open" || r.State == "preparing") {
				failureCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
				_ = s.invalidate(failureCtx, r, "Review validation failed; refresh required.")
			}
		}()
	}

	if r.State == "closed" {
		return nil
	}
	if r.State == "preparing" {
		if e := s.prepare(ctx, r); e != nil {
			return e
		}
	}
	pr, e := s.GitHub.Pull(ctx, r.PR)
	if e != nil {
		return e
	}
	if pr.Base.Ref != s.Config.Branch || pr.Head.Repo.FullName != s.Config.Repository || pr.Head.Ref != r.Branch {
		return fmt.Errorf("PR repository or branch mismatch")
	}
	if pr.Merged {
		if pr.Head.SHA != r.Head {
			return fmt.Errorf("merged PR head differs from reviewed revision")
		}
		mergedTree, err := s.GitHub.Tree(ctx, pr.MergeSHA)
		if err != nil {
			return err
		}
		if mergedTree != r.Tree {
			return fmt.Errorf("merged tree differs from reviewed result; reconcile manually")
		}
		r.State = "merged"
		r.MergedSHA = pr.MergeSHA
		r.Ready = false
		raw, e := s.GitHub.File(ctx, r.Scope.Marker(), pr.MergeSHA)
		if e != nil {
			return e
		}
		var marker Marker
		if json.Unmarshal(raw, &marker) != nil || Digest(marker) != Digest(r.Marker()) {
			return fmt.Errorf("merged marker differs from proposal")
		}
		if len(r.ComponentChanges) > 0 {
			digests := map[string]string{}
			for name := range r.ComponentChanges {
				target, err := componentScope(r.Scope, name)
				if err != nil {
					return err
				}
				content, err := s.GitHub.File(ctx, target.ValuesPath, pr.MergeSHA)
				if err != nil {
					return err
				}
				var values map[string]any
				if yaml.Unmarshal(content, &values) != nil {
					return fmt.Errorf("invalid merged values")
				}
				digests[name] = Digest(values)
			}
			if Digest(digests) != r.GitDigest {
				return fmt.Errorf("merged component values differ from reviewed proposal")
			}
		} else {
			raw, e = s.GitHub.File(ctx, r.Scope.ValuesPath, pr.MergeSHA)
			if e != nil {
				return e
			}
			var values map[string]any
			if yaml.Unmarshal(raw, &values) != nil || (r.ValuesMode && Digest(values) != r.GitDigest) || (!r.ValuesMode && Digest(Selected(values, r.Patch)) != Digest(r.Patch)) {
				return fmt.Errorf("merged values differ from reviewed proposal")
			}
		}
		if e = s.reconcile(ctx, marker); e != nil {
			return e
		}
		r.Deployment = s.Argo.Deployment(ctx, r)
		return s.Store.Save(ctx, r)
	}
	if pr.State == "closed" {
		r.State = "closed"
		r.Ready = false
		return s.Store.Save(ctx, r)
	}
	if pr.Head.SHA != r.Head {
		r.Ready = false // Fail checks on the actual unexpected head, never bless manually edited files.
		actual := *r
		actual.Head = pr.Head.SHA
		_ = s.invalidate(ctx, &actual, "PR head changed outside Suparship. Close this request and create a new proposal.")
		return fmt.Errorf("PR head changed outside Suparship")
	}
	if !s.Config.UseExistingConnections {
		if e = s.invalidate(ctx, r, "Review checks are being refreshed."); e != nil {
			return e
		}
	}
	app, e := s.Apps.GetApp(ctx, r.Scope.Project, r.Scope.App)
	if e != nil {
		return e
	}
	if Digest(app.Spec) != r.AppDigest {
		return fmt.Errorf("active settings changed; close and recreate the request")
	}
	base, e := s.GitHub.Base(ctx)
	if e != nil {
		return e
	}
	if base != r.Base {
		if e = s.prepare(ctx, r); e != nil {
			return e
		}
	}
	tree, e := s.GitHub.Tree(ctx, r.Head)
	if e != nil {
		return e
	}
	if tree != r.Tree {
		return fmt.Errorf("PR contents differ from generated proposal")
	}
	// A missing repository merge gate must not hide a valid deployment diff.
	// Keep validation failed and merging disabled while still rendering the proposal.
	var protectionErr error
	if s.Config.RequireApproval {
		protectionErr = s.GitHub.Protection(ctx)
	}
	desired, live, e := s.Argo.Diff(ctx, r)
	if e != nil {
		return e
	}
	if r.DesiredDiff != desired || r.Diff != live || r.CheckedAt.IsZero() {
		r.CheckedAt = time.Now().UTC()
	}
	r.DesiredDiff, r.Diff = desired, live
	// Check again after slow rendering. Any base movement requires regeneration.
	base, e = s.GitHub.Base(ctx)
	if e != nil {
		return e
	}
	if base != r.Base {
		return fmt.Errorf("base changed during validation; refresh required")
	}
	app, e = s.Apps.GetApp(ctx, r.Scope.Project, r.Scope.App)
	if e != nil {
		return e
	}
	if Digest(app.Spec) != r.AppDigest {
		return fmt.Errorf("active settings changed during validation")
	}
	r.Ready, e = s.approval(ctx, r)
	if e != nil {
		return e
	}
	validationState, validationSummary := "success", "Scoped files and immutable proposal validated."
	if protectionErr != nil {
		r.Ready = false
		validationState, validationSummary = "failure", protectionErr.Error()
	}
	if e = s.GitHub.Check(ctx, r, "validation", validationState, validationSummary); e != nil {
		return e
	}
	summary := "ArgoCD desired and live comparisons completed.\n\n```\n" + desired + "\n```\n\nLive → proposed (non-tuning context redacted):\n```\n" + live + "\n```"
	if len(summary) > 55000 {
		summary = "ArgoCD comparisons completed. Open the Suparship request to inspect the full bounded diff."
	}
	if e = s.GitHub.Check(ctx, r, "deployment-diff", "success", summary); e != nil {
		return e
	}
	conclusion := "failure"
	if r.Ready {
		conclusion = "success"
	}
	approvalSummary := "Peer approval is optional. Review the diff before applying; repository merge rules still apply."
	if s.Config.RequireApproval {
		approvalSummary = "Requires one independent peer with Suparship edit and platform apps repository write access, reviewing this exact head."
	}
	if e = s.GitHub.Check(ctx, r, "approval", conclusion, approvalSummary); e != nil {
		return e
	}
	r.Error = ""
	if protectionErr != nil {
		r.Error = protectionErr.Error()
	}
	return s.Store.Save(ctx, r)
}
func (s *Service) Review(ctx context.Context, r *Request, user, head, verdict string) error {
	return s.ReviewAs(ctx, r, rbac.Identity{Username: user}, head, verdict)
}
func (s *Service) ReviewAs(ctx context.Context, r *Request, actor rbac.Identity, head, verdict string) error {
	user := actor.Username
	if r.State != "open" || head != r.Head || r.Head == "" {
		return fmt.Errorf("request is not open at the reviewed revision")
	}
	if verdict != "approved" && verdict != "changes_requested" {
		return fmt.Errorf("invalid review verdict")
	}
	id, e := s.Identity(ctx, user)
	if e != nil {
		return e
	}
	var ok bool
	if s.Config.RequireApproval {
		ok, e = s.eligible(ctx, r, id)
	} else {
		if user == r.Author.User || (id.GitHubID != 0 && id.GitHubID == r.Author.GitHubID) {
			return fmt.Errorf("an independent peer is required")
		}
		ok, e = s.Authz.Authorize(ctx, actor, r.Scope.Project, rbac.RoleProjectAdmin)
		if e == nil && !ok {
			return fmt.Errorf("review requires app edit access")
		}
	}
	if e != nil {
		return e
	}
	if !ok {
		return fmt.Errorf("an independent peer with edit and repository write access is required")
	}
	pr, e := s.GitHub.Pull(ctx, r.PR)
	if e != nil {
		return e
	}
	if pr.Head.SHA != head || pr.Merged || pr.State != "open" {
		return fmt.Errorf("PR changed; refresh before reviewing")
	}
	r.Reviews = append(r.Reviews, Review{user, id.GitHubID, head, verdict, "ui", time.Now().UTC()})
	r.Ready = false
	if e = s.GitHub.Check(ctx, r, "approval", "failure", "Review changed; checks must be refreshed."); e != nil {
		return e
	}
	return s.Store.Save(ctx, r)
}

// Edit replaces the author's proposal and keeps the original audit history.
func (s *Service) Edit(ctx context.Context, r *Request, user, head, title string, patch Patch) error {
	return s.edit(ctx, r, user, head, title, patch, false)
}
func (s *Service) EditValues(ctx context.Context, r *Request, user, head, title string, values Patch) error {
	return s.edit(ctx, r, user, head, title, values, true)
}
func (s *Service) edit(ctx context.Context, r *Request, user, head, title string, patch Patch, valuesMode bool) error {
	if len(r.ComponentChanges) > 0 {
		return fmt.Errorf("close and recreate combined proposals to edit them")
	}
	if user != r.Author.User || r.State != "open" || head != r.Head {
		return fmt.Errorf("only the requester can edit an open proposal at its current head")
	}
	if err := ValidatePatch(patch); err != nil {
		return err
	}
	if strings.TrimSpace(title) == "" || len(title) > 200 {
		return fmt.Errorf("title must contain 1–200 characters")
	}
	pr, err := s.GitHub.Pull(ctx, r.PR)
	if err != nil {
		return err
	}
	if pr.Merged || pr.State != "open" || pr.Head.SHA != head {
		return fmt.Errorf("PR changed; refresh before editing")
	}
	if err = s.invalidate(ctx, r, "Proposal edited; review and comparisons must be repeated."); err != nil {
		return err
	}
	app, err := s.Apps.GetApp(ctx, r.Scope.Project, r.Scope.App)
	if err != nil {
		return err
	}
	if valuesMode && Digest(app.Spec) != r.AppDigest {
		return fmt.Errorf("active settings changed; close this request and create a new proposal")
	}
	r.Title = title
	r.Patch = patch
	r.ValuesMode = valuesMode
	r.GitChanges = nil
	r.GitDigest = ""
	r.Before = Selected(Values(app, r.Scope), patch)
	if valuesMode {
		r.Before = Patch(ValuesObject(Values(app, r.Scope)))
	}
	r.AppDigest = Digest(app.Spec)
	r.State = "preparing"
	r.Error = ""
	r.Ready = false
	r.Diff = ""
	r.DesiredDiff = ""
	return s.Store.Save(ctx, r)
}

func (s *Service) Merge(ctx context.Context, r *Request, head string) error {
	if head == "" || head != r.Head {
		return fmt.Errorf("reviewed revision is stale")
	}
	if e := s.Refresh(ctx, r); e != nil {
		return e
	}
	if !r.Ready || r.Head != head {
		return fmt.Errorf("current validation and deployment comparisons are required")
	}
	if e := s.GitHub.Merge(ctx, r); e != nil {
		return e
	}
	return s.Refresh(ctx, r)
}
func (s *Service) Close(ctx context.Context, r *Request) error {
	if r.State == "merged" || r.State == "applying" {
		return fmt.Errorf("merged requests cannot be closed")
	}
	if r.PR != 0 {
		p, e := s.GitHub.Pull(ctx, r.PR)
		if e != nil {
			return e
		}
		if p.Merged {
			return s.Refresh(ctx, r)
		}
		if e = s.GitHub.Close(ctx, r); e != nil {
			return e
		}
	}
	if r.PreviewOnly {
		if err := s.removeProposal(ctx, r); err != nil {
			return err
		}
		// Discard private draft contents while retaining cancellation metadata.
		r.Patch = nil
		r.Before = nil
		r.GitChanges = nil
		r.DesiredDiff = ""
		r.Diff = ""
	}
	r.State = "closed"
	r.Ready = false
	return s.Store.Save(ctx, r)
}
func (s *Service) reconcile(ctx context.Context, m Marker) error {
	r, e := s.Store.Get(ctx, m.ID)
	if e != nil {
		return e
	}
	if Digest(r.Marker()) != Digest(m) {
		return fmt.Errorf("unrecognized review marker")
	}
	a, e := s.Apps.GetApp(ctx, m.Scope.Project, m.Scope.App)
	if e != nil {
		return e
	}
	if a.AppliedReviews[m.Scope.Key()] == m.ID || a.ReviewReceipts[m.ID] {
		return nil
	}
	// Read app state before resolving the current branch. Its resourceVersion
	// fences a concurrent newer reconciliation between this check and SaveApp.
	base, err := s.GitHub.Base(ctx)
	if err != nil {
		return err
	}
	raw, err := s.GitHub.File(ctx, m.Scope.Marker(), base)
	if err != nil {
		return fmt.Errorf("read current review marker: %w", err)
	}
	var latest Marker
	if json.Unmarshal(raw, &latest) != nil || Digest(latest.Scope) != Digest(m.Scope) || ValidatePatch(latest.Patch) != nil {
		return fmt.Errorf("invalid current review marker")
	}
	if latest.ID != m.ID {
		return nil
	} // Superseded merge: only poll its rollout.
	if Digest(latest) != Digest(m) {
		return fmt.Errorf("current marker differs from reviewed proposal")
	}
	if len(m.ComponentChanges) > 0 {
		a = Clone(a)
		for name := range m.ComponentChanges {
			target, err := componentScope(m.Scope, name)
			if err != nil {
				return err
			}
			current := ValuesObject(Values(a, target))
			if Digest(current) != Digest(m.Before[name]) && Digest(current) != Digest(m.Patch[name]) {
				return fmt.Errorf("merged proposal conflicts with active settings for %s", name)
			}
			SetValues(a, target, obj(m.Patch[name]))
		}
	} else {
		current := Selected(Values(a, m.Scope), m.Patch)
		if m.ValuesMode {
			current = Patch(ValuesObject(Values(a, m.Scope)))
		}
		if Digest(current) != Digest(m.Before) && Digest(current) != Digest(m.Patch) {
			return fmt.Errorf("merged proposal conflicts with active settings; scoped publication is blocked")
		}
		if m.ValuesMode {
			SetValues(a, m.Scope, m.Patch)
		} else {
			Apply(a, m.Scope, m.Patch)
		}
	}
	if a.AppliedReviews == nil {
		a.AppliedReviews = map[string]string{}
	}
	if a.ReviewReceipts == nil {
		a.ReviewReceipts = map[string]bool{}
	}
	if previous := a.AppliedReviews[m.Scope.Key()]; previous != "" {
		a.ReviewReceipts[previous] = true
	}
	a.ReviewReceipts[m.ID] = true
	a.AppliedReviews[m.Scope.Key()] = m.ID
	return s.Apps.SaveApp(ctx, m.Scope.Project, a)
}

// Guard reads markers from HEAD, not the mutable working tree. Before writing it
// reconciles missed merges. Before pushing it rejects stale renderer inputs. It
// never rewrites unrelated files or deploys a pending proposal.
func (s *Service) Guard(ctx context.Context, repo string, beforePush bool) error {
	for _, scope := range s.Config.Scopes {
		exists := exec.CommandContext(ctx, "git", "ls-tree", "--name-only", "HEAD", "--", scope.Marker())
		exists.Dir = repo
		listed, err := exists.Output()
		if err != nil {
			return fmt.Errorf("cannot inspect review markers")
		}
		if len(listed) == 0 {
			continue
		}
		cmd := exec.CommandContext(ctx, "git", "show", "HEAD:"+scope.Marker())
		cmd.Dir = repo
		b, e := cmd.Output()
		if e != nil {
			return fmt.Errorf("cannot read review marker")
		}

		var m Marker
		if json.Unmarshal(b, &m) != nil || m.Scope.Key() != scope.Key() || ValidatePatch(m.Patch) != nil {
			return fmt.Errorf("invalid merged review marker")
		}
		if m.Scope != scope {
			// A drained scope may be remapped in settings. Its old marker is
			// harmless only when the exact request was already reconciled.
			a, err := s.Apps.GetApp(ctx, scope.Project, scope.App)
			old, recordErr := s.Store.Get(ctx, m.ID)
			if err != nil || recordErr != nil || Digest(old.Marker()) != Digest(m) || !(a.ReviewReceipts[m.ID] || a.AppliedReviews[scope.Key()] == m.ID) {
				return fmt.Errorf("previous review mapping has not been reconciled")
			}
			continue
		}
		if e = s.reconcile(ctx, m); e != nil {
			return e
		}
		if beforePush {
			a, e := s.Apps.GetApp(ctx, scope.Project, scope.App)
			if e != nil {
				return e
			}
			targets := map[Scope][]ValueChange{scope: m.GitChanges}
			if len(m.ComponentChanges) > 0 {
				targets = map[Scope][]ValueChange{}
				for name, changes := range m.ComponentChanges {
					target, err := componentScope(scope, name)
					if err != nil {
						return err
					}
					targets[target] = changes
				}
			}
			for scope, changes := range targets {
				raw, e := os.ReadFile(filepath.Join(repo, scope.ValuesPath))
				if e != nil {
					return fmt.Errorf("review-managed values cannot be removed while scope is enabled")
				}
				var values map[string]any
				if yaml.Unmarshal(raw, &values) != nil {
					return fmt.Errorf("invalid review-managed values")
				}
				if m.ValuesMode {
					if s.RenderValues == nil {
						return fmt.Errorf("review values renderer is unavailable")
					}
					expected, err := s.RenderValues(ctx, a, scope, raw)
					if err != nil {
						return err
					}
					if !sameChangedPaths(values, expected, changes) {
						return fmt.Errorf("renderer used stale reviewed settings; reload the app and retry publication")
					}
				} else if Digest(Selected(values, m.Patch)) != Digest(Selected(Values(a, scope), m.Patch)) {
					return fmt.Errorf("renderer used stale reviewed settings; reload the app and retry publication")
				}

			}
			marker, e := os.ReadFile(filepath.Join(repo, scope.Marker()))
			if e != nil || string(marker) != string(b) {
				return fmt.Errorf("publisher must preserve review reconciliation marker")
			}
		}
	}
	return nil
}
func (s *Service) RunOnce(ctx context.Context) {
	list, e := s.Store.List(ctx)
	if e != nil {
		return
	}
	for _, r := range list {
		scope, enabled := s.Config.Scope(r.Scope.Project, r.Scope.App, r.Scope.Environment)
		if !enabled || scope != r.Scope {
			continue
		}
		if r.State == "preview" && time.Since(r.CreatedAt) < time.Hour {
			continue
		}
		if r.State == "closed" || r.State == "merged" && r.Deployment == "healthy" {
			continue
		}
		func() {
			job, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			unlock, e := s.Store.Lock(job, newID())
			if e != nil {
				return
			}
			defer unlock()
			if s.CheckCurrent != nil && s.CheckCurrent(job) != nil {
				return
			}
			current, e := s.Store.Get(job, r.ID)
			if e != nil {
				return
			}
			if e = s.Refresh(job, current); e != nil {
				current.Error = e.Error()
				current.Ready = false
				_ = s.Store.Save(job, current)
			}
		}()
	}
}

func (s *Service) ValidateRepository(repo, branch string) error {
	repo = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(repo, "https://github.com/"), "git@github.com:"), ".git")
	if repo != s.Config.Repository || branch != s.Config.Branch {
		return fmt.Errorf("review integration repository/branch must match the GitOps publisher")
	}
	return nil
}
