package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
)

func TestLegacyImportAccessAndIdentity(t *testing.T) {
	org := &rbac.Org{Name: "demo", Teams: []rbac.Team{{Name: "devs", Members: []string{"alice"}}, {Name: "ops", Members: []string{"bob"}}}, RoleBindings: []rbac.RoleBinding{
		{Project: "*", Team: "devs", Role: rbac.RoleViewer},
		{Project: "legacy", Team: "devs", Role: rbac.RoleDeveloper},
		{Project: "legacy", Group: "sso-ops", Role: rbac.RoleProjectAdmin},
		{Project: "other", Team: "ops", Role: rbac.RoleDeveloper},
	}}
	single := &domain.App{ProjectName: "legacy", Name: "api", Spec: domain.AppSpec{Components: []domain.ComponentSpec{{Name: "web", Enabled: true}}}}
	composed := &domain.App{ProjectName: "other", Name: "suite", Spec: domain.AppSpec{Components: []domain.ComponentSpec{{Name: "web", Enabled: true}, {Name: "db", Stateful: true}}}}
	input := LegacyImportInput{Organization: org, Apps: []*domain.App{single, composed}}
	plan, err := PlanLegacyImport(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plan.Projects {
		scope := "legacy"
		if p.Slug == "suite" {
			scope = "other"
		}
		if proof := plan.CompareAccess(input, scope, p.ID); proof.Differences != 0 || proof.Identities < 4 {
			t.Fatalf("unexpected access proof %+v", proof)
		}
		altered := plan
		altered.AccessBindings = nil
		if altered.CompareAccess(input, scope, p.ID).Differences == 0 {
			t.Fatal("missing grants were not detected")
		}
		for _, identity := range []struct {
			user   string
			groups []string
		}{{"alice", nil}, {"bob", nil}, {"anonymous", nil}, {"charlie", []string{"sso-ops"}}} {
			want, allowed := org.EffectiveRoleForIdentity(identity.user, identity.groups, scope)
			got, ok := EffectiveRole(p, plan.Teams, plan.AccessBindings, identity.user, identity.groups)
			if got != want || ok != allowed {
				t.Fatalf("identity %s scope %s: %s/%v want %s/%v", identity.user, scope, got, ok, want, allowed)
			}
		}
	}
	raw, _ := json.Marshal([]string{"legacy", "api", ""})
	hash := sha256.Sum256(raw)
	expected := "svc-" + hex.EncodeToString(hash[:20])
	for _, s := range plan.Services {
		if s.ProjectID == LegacyProjectID("legacy", "api") && (s.ID != expected || s.Slug != "api") {
			t.Fatalf("standalone identity changed: %+v", s)
		}
	}
	input.Apps = []*domain.App{composed, single}
	again, err := PlanLegacyImport(input)
	if err != nil || !reflect.DeepEqual(plan, again) {
		t.Fatalf("reordered import differs: %v", err)
	}
	// A former Team's ID does not match a newly created Team with the same slug.
	p := plan.Projects[0]
	teams := []Team{{ID: NewID(), OrganizationID: p.OrganizationID, Slug: "devs", Members: []string{"alice"}}}
	if _, ok := EffectiveRole(p, teams, plan.AccessBindings, "alice", nil); ok {
		t.Fatal("recreated team inherited a grant")
	}
	// A teamless project is valid and can use a direct user binding.
	project := Project{ID: NewID(), OrganizationID: plan.Organization.ID}
	if got, ok := EffectiveRole(project, nil, []AccessBinding{{ProjectID: project.ID, PrincipalType: PrincipalUser, PrincipalID: "alice", Role: rbac.RoleProjectAdmin}}, "alice", nil); !ok || got != rbac.RoleProjectAdmin {
		t.Fatal("missing direct user grant")
	}
}

func TestImportCollisionsAndRetry(t *testing.T) {
	input := LegacyImportInput{Organization: &rbac.Org{Name: "demo"}, Apps: []*domain.App{{ProjectName: "old", Name: "api"}, {ProjectName: "other", Name: "api"}}}
	if _, err := PlanLegacyImport(input); err == nil {
		t.Fatal("duplicate slug accepted")
	}
	input.ProjectSlugs = map[string]string{LegacyProjectID("other", "api"): "other-api"}
	plan, err := PlanLegacyImport(input)
	if err != nil {
		t.Fatal(err)
	}
	store := &testRecordStore{records: map[string]Record{}, failCreateAt: 3}
	if err := ApplyImport(context.Background(), store, plan); err == nil {
		t.Fatal("expected interrupted import")
	}
	if err := ApplyImport(context.Background(), store, plan); err != nil {
		t.Fatal(err)
	}
	count := len(store.records)
	if err := ApplyImport(context.Background(), store, plan); err != nil || len(store.records) != count {
		t.Fatalf("retry changed records: %v", err)
	}
	plan.Projects[0].DisplayName = "changed"
	if err := ApplyImport(context.Background(), store, plan); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed reviewed plan must conflict, got %v", err)
	}
}

type testRecordStore struct {
	records      map[string]Record
	failCreateAt int
	creates      int
}

func (s *testRecordStore) Get(_ context.Context, kind, id string) (Record, error) {
	r, ok := s.records[kind+"/"+id]
	if !ok {
		return Record{}, ErrNotFound
	}
	return r, nil
}
func (s *testRecordStore) List(_ context.Context, kind string) ([]Record, error) {
	var out []Record
	for _, r := range s.records {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out, nil
}
func (s *testRecordStore) Create(_ context.Context, r Record) (Record, error) {
	s.creates++
	if s.creates == s.failCreateAt {
		return Record{}, errors.New("interrupted")
	}
	k := r.Kind + "/" + r.ID
	if _, ok := s.records[k]; ok {
		return Record{}, ErrConflict
	}
	s.records[k] = r
	return r, nil
}
func (s *testRecordStore) Replace(context.Context, Record) (Record, error) {
	panic("unexpected replace")
}
func (s *testRecordStore) Delete(context.Context, string, string, string) error {
	panic("unexpected delete")
}

func TestStandaloneServiceRenameKeepsProject(t *testing.T) {
	app := &domain.App{ProjectName: "crm", Name: "crm", Spec: domain.AppSpec{
		Template:   domain.AppTemplateRef{Name: "web"},
		Components: []domain.ComponentSpec{{Name: "api", Template: &domain.AppTemplateRef{Name: "web"}}},
	}}
	for _, name := range []string{"api", "crm-v2"} {
		app.Spec.Components[0].Name = name
		plan, err := PlanLegacyImport(LegacyImportInput{Organization: &rbac.Org{Name: "demo"}, Apps: []*domain.App{app}})
		if err != nil {
			t.Fatal(err)
		}
		p := Catalog(plan)[0]
		if p.Name != "crm" || p.Services[0].Name != name || p.Services[0].ID != LegacyServiceID("crm", "crm", "") {
			t.Fatalf("unexpected catalog after rename: %+v", p)
		}
	}
}
