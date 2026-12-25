package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestOrgProfilePermissionsAndDefaults(t *testing.T) {
	mux, auth := newTestRBACMux()
	call := func(user, method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/org/"+path, strings.NewReader(body))
		role := "org_admin"
		if user != "alice" {
			role = "viewer"
		}
		req.AddCookie(sessionCookieFor(auth, user, role))
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s status %d: %s", path, res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	call("carol", "PUT", "profile", `{"displayName":"No"}`, 403)
	call("alice", "PUT", "profile", `{"displayName":"Acme","name":"rename"}`, 400)
	call("alice", "PUT", "profile", `{"displayName":"Acme","baseDomain":"https://example.test"}`, 400)
	got := call("alice", "PUT", "profile", `{"displayName":" Acme ","baseDomain":"Example.Test"}`, 200)
	if !strings.Contains(got, `"name":"test"`) || !strings.Contains(got, `"displayName":"Acme"`) {
		t.Fatal(got)
	}
	for _, domain := range []string{"", "custom.test"} {
		env := call("alice", "POST", "environments", fmt.Sprintf(`{"name":"env%d","baseDomain":%q}`, len(domain), domain), 201)
		if domain == "" {
			domain = "example.test"
		}
		if !strings.Contains(env, `"baseDomain":"`+domain+`"`) {
			t.Fatal(env)
		}
	}
}

func TestServiceResourceSamples(t *testing.T) {
	for _, complete := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("labelSelector") != "app.kubernetes.io/instance=notes-api" {
				t.Error("missing service selector")
			}
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/namespaces/demo/pods" {
				fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{"metadata":{"name":"one"},"spec":{"containers":[{"name":"api","resources":{"requests":{"cpu":"50m","memory":"64Mi"}}}]},"status":{"phase":"Running"}}]}`)
				return
			}
			if r.URL.Path != "/apis/metrics.k8s.io/v1beta1/namespaces/demo/pods" {
				t.Error(r.URL.Path)
			}
			if complete {
				fmt.Fprint(w, `{"items":[{"metadata":{"name":"one"},"containers":[{"name":"api","usage":{"cpu":"20m","memory":"12Mi"}}]}]}`)
			} else {
				fmt.Fprint(w, `{"items":[]}`)
			}
		}))
		client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		result := readResources(t.Context(), namedClient{name: "east", client: client}, "demo", "notes-api")
		server.Close()
		if result.Pods != 1 || result.Requests == nil || result.Requests.CPU != 50 || result.Requests.Memory != 64<<20 {
			t.Fatalf("requests %+v", result)
		}
		if complete != (result.Usage != nil) || complete && (result.Usage.CPU != 20 || result.Usage.Memory != 12<<20) {
			t.Fatalf("usage %+v", result.Usage)
		}
	}
}
