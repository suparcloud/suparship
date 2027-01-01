package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/product"
	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPreviewStorageSettings(t *testing.T) {
	mux, auth, store := newTestAppPreviewMux(testProject)
	a := previewTestAppForProject(testProject)
	a.Spec.Components = append(a.Spec.Components, domain.ComponentSpec{Name: "public-uploads", Stateful: true, Template: &domain.AppTemplateRef{Name: "persistent-volume-claim"}})
	a.Spec.Components[0].Values = map[string]any{
		"volumes":      []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "public-uploads"}}},
		"volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/data"}},
	}
	store.addApp(a)
	path := "/api/v2/projects/" + product.LegacyProjectID(testProject, a.Name) + "/preview-storage"
	post := func(user, role, body string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.AddCookie(sessionCookieFor(auth, user, role))
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s got %d: %s", body, res.Code, res.Body.String())
		}
	}
	body := `{"service":"public-uploads","mounts":[{"mode":"empty","storageClass":"gp3","size":"1Gi"}]}`
	post("bob", "developer", body, 403)
	for _, bad := range []string{strings.Replace(body, "public-uploads", "web", 1), strings.Replace(body, "1Gi", "-2Gi", 1), strings.Replace(body, "public-uploads", "absent", 1), strings.Replace(body, "empty", "snapshot", 1)} {
		post("alice", "org_admin", bad, 422)
	}
	post("alice", "org_admin", body, 200)
	app, err := store.GetApp(t.Context(), testProject, a.Name)
	if err != nil || len(app.Spec.PreviewStorage["public-uploads"]) != 1 {
		t.Fatal("preview mount not saved")
	}
	ah := appHandler{appStore: store}
	_, lease, err := ah.planPreview(t.Context(), app, "pr-1", CreateAppPreviewRequest{Services: []string{"worker"}})
	if err != nil || len(lease.Storage) != 0 {
		t.Fatal("unselected service leaked mounts")
	}
	_, lease, err = ah.planPreview(t.Context(), app, "pr-1", CreateAppPreviewRequest{})
	if err != nil || lease.StorageID == "" {
		t.Fatalf("expected storage identity: %v", err)
	}
	if lease.Storage["web"][0].Resource != "public-uploads" {
		t.Fatal("missing PVC owner")
	}
	store.addEnv(&domain.AppEnvironment{AppName: a.Name, ProjectName: testProject, EnvName: "pr-1", EnvType: domain.AppEnvPreview, PreviewLease: lease})
	post("alice", "org_admin", `{"service":"public-uploads","mounts":[]}`, 200)
	app, _ = store.GetApp(t.Context(), testProject, a.Name)
	if _, _, err := ah.planPreview(t.Context(), app, "pr-2", CreateAppPreviewRequest{}); err == nil {
		t.Fatal("disabled dependency accepted")
	}
	target, again, err := ah.planPreview(t.Context(), app, "pr-1", CreateAppPreviewRequest{})
	if err != nil || len(target.RenderingPreview.Storage["web"]) != 1 || again.StorageID != lease.StorageID {
		t.Fatalf("redeploy changed mounts %v", err)
	}
}

func TestPreviewStoragePreflight(t *testing.T) {
	ctx := t.Context()
	a := previewTestAppForProject(testProject)
	ns := "demo-previews"
	m := domain.PreviewMount{Name: "assets", MountPath: "/assets", Mode: domain.PreviewSharedRO, Namespace: ns, Claim: "files"}
	claim := &core.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: m.Claim, Namespace: ns, Annotations: map[string]string{"suparship.io/preview-access": "ro", "suparship.io/preview-owner": testProject + "/" + a.Name}}, Status: core.PersistentVolumeClaimStatus{Phase: core.ClaimBound, AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteMany}}}
	policy := core.PersistentVolumeReclaimDelete
	sc := &storage.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "private"}, Provisioner: "efs.csi.aws.com", Parameters: map[string]string{"provisioningMode": "efs-ap"}, ReclaimPolicy: &policy}
	check := func(want bool) {
		t.Helper()
		ah := appHandler{kubeClient: fake.NewSimpleClientset(claim, sc)}
		a.RenderingPreview = &domain.PreviewLease{Storage: map[string][]domain.PreviewMount{"web": {m}}}
		if err := ah.checkPreviewStorage(ctx, a, "staging", ns); (err == nil) != want {
			t.Fatalf("%+v expected allowed=%v got %v", m, want, err)
		}
	}
	check(true)
	m.Mode = domain.PreviewSharedRW
	check(false)
	claim.Annotations["suparship.io/preview-access"] = "rw"
	check(true)
	claim.Status.AccessModes = []core.PersistentVolumeAccessMode{core.ReadWriteOnce}
	check(false)
	claim.Status.AccessModes = []core.PersistentVolumeAccessMode{core.ReadWriteMany}
	claim.Annotations["suparship.io/preview-owner"] = "other/app"
	check(false)
	m = domain.PreviewMount{Name: "files", MountPath: "/files", Mode: domain.PreviewDirectory, Size: "1Gi", StorageClass: sc.Name}
	check(true)
	sc.Parameters["ensureUniqueDirectory"] = "false"
	check(false)
	sc.Provisioner = "nfs.csi.k8s.io"
	sc.Parameters = map[string]string{"subDir": "shared"}
	check(false)
	delete(sc.Parameters, "subDir")
	check(true)
	sc.Provisioner = "ebs.csi.aws.com"
	check(false)
	m.Mode = domain.PreviewEmpty
	check(true)
	policy = core.PersistentVolumeReclaimRetain
	check(false)
}

func TestPreviewSharedPVCEnvironmentOverrides(t *testing.T) {
	_, _, store := newTestAppPreviewMux(testProject)
	app := previewTestAppForProject(testProject)
	app.Spec.Components = append(app.Spec.Components, domain.ComponentSpec{Name: "public-uploads", Template: &domain.AppTemplateRef{Name: "persistent-volume-claim"}, Values: map[string]any{"claimName": "crm-files"}})
	app.Spec.PreviewStorage = map[string][]domain.PreviewMount{"public-uploads": {{Mode: domain.PreviewDirectory, StorageClass: "efs", Size: "2Gi"}}}
	values := func(slot string) map[string]any {
		return map[string]any{
			"volumes":      []any{map[string]any{"name": slot, "persistentVolumeClaim": map[string]any{"claimName": "crm-files"}}},
			"volumeMounts": []any{map[string]any{"name": slot, "mountPath": "/" + slot}},
		}
	}
	app.Spec.Components[0].Values = values("assets")
	app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{"staging": {ComponentValues: map[string]map[string]any{"worker": values("files")}}}
	store.addApp(app)
	ah := appHandler{appStore: store}
	_, l, err := ah.planPreview(t.Context(), app, "pr-3", CreateAppPreviewRequest{BaseEnv: "staging"})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Services) != 2 || len(l.Storage) != 2 || l.Storage["web"][0].Resource != "public-uploads" || l.Storage["worker"][0].Resource != "public-uploads" || l.Storage["worker"][0].MountPath != "/files" {
		t.Fatalf("unexpected lease %+v", l)
	}
	if deps := app.Spec.PreviewDependencies("production"); len(deps) != 1 || deps[0].Service != "web" {
		t.Fatalf("staging override leaked %v", deps)
	}
}
