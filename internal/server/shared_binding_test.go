package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/product"
	"github.com/suparcloud/suparship/internal/rbac"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestSharedBinding(t *testing.T) {
	ctx := t.Context()
	c, v := sourceVolumeFixture()
	plan := func(mode string) (*bindingInfo, *core.PersistentVolume, *core.PersistentVolumeClaim, error) {
		return inspectBinding(ctx, fake.NewSimpleClientset(c, v), "demo/crm-v2", c.Name, c.Namespace, c.Name, "crm-v2-previews", mode)
	}
	v.Spec.NFS = &core.NFSVolumeSource{Server: "files", Path: "/data"}
	if pending, _, _, err := plan(domain.PreviewSharedRW); err != nil || pending.ApprovalID == "" {
		t.Fatal("unapproved write")
	}
	info, pv, pvc, err := plan(domain.PreviewSharedRO)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != "Awaiting sync" || !pv.Spec.NFS.ReadOnly || pv.Spec.PersistentVolumeReclaimPolicy != core.PersistentVolumeReclaimRetain || pv.Spec.ClaimRef.Namespace != info.Namespace || pv.Spec.ClaimRef.Name != pvc.Name || pvc.Spec.VolumeName != pv.Name || *pvc.Spec.StorageClassName != "" {
		t.Fatal("invalid prebinding")
	}
	v.Spec.NFS = nil
	v.Spec.CSI = &core.CSIPersistentVolumeSource{Driver: "file.csi.azure.com", VolumeHandle: "rg#acct#share", NodeStageSecretRef: &core.SecretReference{Name: "key", Namespace: "crm"}, VolumeAttributes: map[string]string{"unrelated": "private"}}
	_, azure, _, err := plan(domain.PreviewSharedRO)
	if err != nil || azure.Spec.CSI.VolumeHandle == v.Spec.CSI.VolumeHandle || azure.Spec.CSI.VolumeAttributes["unrelated"] != "" {
		t.Fatalf("azure mapping: %v", err)
	}
	v.Spec.CSI = &core.CSIPersistentVolumeSource{Driver: "efs.csi.aws.com", VolumeHandle: "efs:fs-a::fsap-b"}
	if _, _, _, err := plan(domain.PreviewSharedRO); err != nil {
		t.Fatal(err)
	}
	v.Spec.CSI.VolumeHandle = "fs-a"
	if _, _, _, err := plan(domain.PreviewSharedRO); err == nil {
		t.Fatal("filesystem root accepted")
	}
}

func TestSharedPreviewNamespace(t *testing.T) {
	a := previewTestAppForProject("demo")
	a.Name = "crm-v2"
	m := domain.PreviewMount{Name: "uploads", Resource: "public-uploads", MountPath: "/uploads", SourceEnv: "staging", Mode: domain.PreviewSharedRO, Namespace: "crm-v2-previews", Claim: "preview-storage-demo"}
	a.RenderingPreview = &domain.PreviewLease{Storage: map[string][]domain.PreviewMount{"web": {m}}}
	c := &core.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: m.Claim, Namespace: m.Namespace, Annotations: map[string]string{"suparship.io/preview-owner": "demo/crm-v2", "suparship.io/preview-access": "ro"}}, Spec: core.PersistentVolumeClaimSpec{VolumeName: m.Claim}, Status: core.PersistentVolumeClaimStatus{Phase: core.ClaimBound, AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteMany}}}
	store := newMemAppStore()
	store.addApp(a)
	ah := appHandler{appStore: store, kubeClient: fake.NewSimpleClientset(c)}
	inst, _, _, _, err := ah.prepAppPreview(t.Context(), a, "pr-6269", "staging", "", "example.com", "", "", true)
	if err != nil || inst.Namespace != m.Namespace {
		t.Fatalf("shared namespace: %v %v", inst, err)
	}
	if _, _, _, _, err := ah.prepAppPreview(t.Context(), a, "pr-6270", "staging", "", "example.com", "{app}-{name}", "", true); err == nil {
		t.Fatal("ignored explicit namespace pattern")
	}
	if err := ah.checkPreviewStorage(t.Context(), a, "production", m.Namespace); err == nil {
		t.Fatal("cross-environment use")
	}
}

func TestSourceClaimLookupFailure(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{apierrors.NewForbidden(core.Resource("persistentvolumeclaims"), "public-uploads", nil), "lacks permission"},
		{apierrors.NewUnauthorized("private details"), "rejected SuparShip credentials"},
		{apierrors.NewNotFound(core.Resource("persistentvolumeclaims"), "public-uploads"), "not found"},
	} {
		client := fake.NewSimpleClientset()
		client.PrependReactor("get", "persistentvolumeclaims", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, tc.err })
		_, _, _, err := inspectBinding(t.Context(), client, "demo/crm-v2", "public-uploads", "crm", "public-uploads", "crm-v2-previews", domain.PreviewSharedRW)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "crm/public-uploads") || strings.Contains(err.Error(), "private details") {
			t.Fatalf("unexpected diagnostic: %v", err)
		}
	}
}

func sourceVolumeFixture() (*core.PersistentVolumeClaim, *core.PersistentVolume) {
	c := &core.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "public-uploads", Namespace: "crm", UID: "uid"}, Spec: core.PersistentVolumeClaimSpec{VolumeName: "data"}, Status: core.PersistentVolumeClaimStatus{Phase: core.ClaimBound, AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteMany}, Capacity: core.ResourceList{core.ResourceStorage: resource.MustParse("5Gi")}}}
	v := &core.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "data", Annotations: map[string]string{"suparship.io/preview-owner": "demo/crm-v2", "suparship.io/preview-access": "ro"}}, Spec: core.PersistentVolumeSpec{ClaimRef: &core.ObjectReference{Name: c.Name, Namespace: c.Namespace, UID: c.UID}}, Status: core.PersistentVolumeStatus{Phase: core.VolumeBound}}
	return c, v
}

func TestApproveSharedStorage(t *testing.T) {
	_, auth, store := newTestAppPreviewMux(testProject)

	a := previewTestAppForProject(testProject)
	a.Spec.Components = append(a.Spec.Components, domain.ComponentSpec{Name: "public-uploads", Stateful: true, Template: &domain.AppTemplateRef{Name: "persistent-volume-claim"}})
	a.Spec.Components[0].Values = map[string]any{
		"volumes":      []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "public-uploads"}}},
		"volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/data"}},
	}
	store.addApp(a)
	path := "/api/v2/projects/" + product.LegacyProjectID(testProject, a.Name) + "/preview-storage"

	store.addEnv(&domain.AppEnvironment{ProjectName: testProject, AppName: a.Name, EnvType: domain.AppEnvStaging, EnvName: "staging", Namespace: "crm"})
	c, v := sourceVolumeFixture()
	v.ResourceVersion = "7"
	v.Annotations = map[string]string{"other": "preserved"}
	v.Spec.NFS = &core.NFSVolumeSource{Server: "files", Path: "/files"}
	client := fake.NewSimpleClientset(c, v)
	ah := newAppHandler(store, nil, nil, nil)
	ah.kubeClient = client
	org := testRBACOrg()
	org.RoleBindings[1].Role = rbac.RoleProjectAdmin
	org.RoleBindings[1].Project = testProject
	rh := &rbacHandler{auth: auth, orgStore: &staticOrgProvider{org: org}, appHandler: ah}
	mux := http.NewServeMux()
	rh.registerRoutes(mux)
	request := func(user, method, url, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(sessionCookieFor(auth, user, "user"))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s", user, url, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	query := path + "?sourceEnv=staging&service=public-uploads&mode=shared-read-write"
	var info bindingInfo
	if err := json.Unmarshal([]byte(request("alice", "GET", query, "", 200)), &info); err != nil || !info.CanApprove || info.ApprovalID == "" {
		t.Fatalf("discovery %v %v", info, err)
	}
	body := `{"service":"public-uploads","sourceEnv":"staging","mode":"shared-read-write","approveWrites":true,"approvalID":"` + info.ApprovalID + `"}`
	request("bob", "POST", path+"/approve", body, 403)
	request("alice", "POST", path+"/approve", strings.Replace(body, "true", "false", 1), 400)
	request("alice", "POST", path+"/approve", strings.Replace(body, info.ApprovalID, "stale", 1), 409)
	request("alice", "POST", path+"/approve", body, 200)
	got, err := client.CoreV1().PersistentVolumes().Get(t.Context(), v.Name, metav1.GetOptions{})
	if err != nil || got.Annotations["suparship.io/preview-owner"] != testProject+"/"+a.Name || got.Annotations["suparship.io/preview-access"] != "rw" || got.Annotations["other"] != "preserved" {
		t.Fatalf("approval %v %v", got, err)
	}
}

func TestParseEFSAccessPoint(t *testing.T) {
	for _, prefix := range []string{"", "efs:"} {
		fs, ap, err := parseEFSAccessPoint(prefix + "fs-0123456789abcdef0::fsap-0123456789abcdef0")
		if err != nil || fs != "fs-0123456789abcdef0" || ap != "fsap-0123456789abcdef0" {
			t.Fatalf("prefix %q: %q %q %v", prefix, fs, ap, err)
		}
	}
	for _, handle := range []string{"efs:fs-a", "efs:fs-a:/uploads:fsap-b", "efs:efs:fs-a::fsap-b", "s3files:fs-a::fsap-b", "fs-a::fsap-b:extra"} {
		if _, _, err := parseEFSAccessPoint(handle); err == nil {
			t.Errorf("accepted %q", handle)
		}
	}
}

func TestReuseApprovedEFSHandle(t *testing.T) {
	c, v := sourceVolumeFixture()
	v.Annotations["suparship.io/preview-access"] = "rw"
	v.Spec.MountOptions = []string{"tls", "iam"}
	for _, prefix := range []string{"", "efs:"} {
		for _, mode := range []string{domain.PreviewSharedRO, domain.PreviewSharedRW} {
			handle := prefix + "fs-0123456789abcdef0::fsap-0123456789abcdef0"
			v.Spec.CSI = &core.CSIPersistentVolumeSource{Driver: "efs.csi.aws.com", VolumeHandle: handle}
			info, pv, pvc, err := inspectBinding(t.Context(), fake.NewSimpleClientset(c, v), "demo/crm-v2", c.Name, c.Namespace, c.Name, "crm-v2-previews", mode)
			if err != nil {
				t.Fatal(err)
			}
			if info.ApprovalID != "" || pv.Spec.CSI.VolumeHandle != handle || pv.Spec.CSI.ReadOnly != (mode == domain.PreviewSharedRO) || strings.Join(pv.Spec.MountOptions, ",") != "tls,iam" {
				t.Fatalf("unexpected EFS mount: %+v", pv.Spec)
			}
			if pv.Name == v.Name || pv.Spec.PersistentVolumeReclaimPolicy != core.PersistentVolumeReclaimRetain || pvc.Spec.VolumeName != pv.Name || pv.Spec.ClaimRef.Namespace != "crm-v2-previews" || pv.Spec.ClaimRef.Name != pvc.Name || *pvc.Spec.StorageClassName != "" {
				t.Fatal("unsafe preview binding")
			}
		}
	}
}
