package releaseops

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/projectrelease"
	"k8s.io/apimachinery/pkg/runtime"
	dynfake "k8s.io/client-go/dynamic/fake"
)

func TestSelectApproval(t *testing.T) {
	dir := t.TempDir()
	a := Approval{Generation: "1", Environment: "prod", Request: projectrelease.Request{Project: "demo", Operation: "operation1", ID: "release1"},
		Destination: projectrelease.Destination{Repo: "repo"}, Stage: "prod", SourceStage: "validation", Warehouse: "releases", Expires: time.Now().Add(time.Hour)}
	write := func(file string, approval Approval) {
		t.Helper()
		data, err := json.Marshal(approval)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one.json", a)
	if _, err := selectApproval(dir, "demo", Selector{Operation: "operation1", ServiceID: "svc-api"}, false); err == nil {
		t.Fatal("project-wide approval accepted as singleton service")
	}
	a.Request.Selected = []string{"svc-api"}
	write("one.json", a)
	if _, err := selectApproval(dir, "demo", Selector{Operation: "operation1", ServiceID: "svc-api"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := selectApproval(dir, "demo", Selector{Operation: "operation1", ServiceID: "svc-worker"}, false); err == nil {
		t.Fatal("other service approved")
	}
	if _, err := selectApproval(dir, "demo", Selector{ServiceID: "svc-api"}, false); err == nil {
		t.Fatal("service ID alone accepted")
	}
	a.Request.Selected = []string{"svc-api", "svc-worker"}
	write("one.json", a)
	if _, err := selectApproval(dir, "demo", Selector{Operation: "operation1", ServiceID: "svc-api"}, false); err == nil {
		t.Fatal("multiple services accepted for singleton scope")
	}
	a.Request.Selected = nil
	write("one.json", a)

	for _, selector := range []Selector{{Operation: "operation1"}, {ReleaseID: "release1", Environment: "prod"}, {Operation: "operation1", ReleaseID: "release1", Environment: "prod"}} {
		got, err := selectApproval(dir, "demo", selector, false)
		if err != nil || got.Request.Operation != a.Request.Operation {
			t.Fatal(selector, got, err)
		}
	}
	for _, selector := range []Selector{{}, {ReleaseID: "release1"}, {Operation: "operation1", Environment: "prod"}, {Operation: "operation1", ReleaseID: "wrong", Environment: "prod"}} {
		if _, err := selectApproval(dir, "demo", selector, false); err == nil {
			t.Fatal("accepted invalid selector", selector)
		}
	}
	if _, err := selectApproval(dir, "other", Selector{Operation: "operation1"}, false); err == nil {
		t.Fatal("accepted cross-project selection")
	}
	if _, err := selectApproval(dir, "demo", Selector{Operation: "operation1"}, true); err == nil {
		t.Fatal("promotion accepted as rollback")
	}
	another := a
	another.Request.Operation = "operation2"
	another.Stage = "other-prod"
	write("two.json", another)
	if _, err := selectApproval(dir, "demo", Selector{ReleaseID: "release1", Environment: "prod"}, false); err == nil {
		t.Fatal("accepted ambiguous selection")
	}
	if got, err := selectApproval(dir, "demo", Selector{Operation: "operation2", ReleaseID: "release1", Environment: "prod"}, false); err != nil || got.Request.Operation != another.Request.Operation {
		t.Fatal("exact selector failed", got, err)
	}

	a.Rollback = true
	write("one.json", a)
	old, err := selectApproval(dir, "demo", Selector{Operation: "operation1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	a.Rollback = false
	write("one.json", a)
	if string(old.binding("fr").Payload) == string(a.binding("fr").Payload) {
		t.Fatal("rollback intent missing from immutable approval binding")
	}
	client := dynfake.NewSimpleDynamicClient(runtime.NewScheme())
	if _, err := submitExpected(context.Background(), client, dir, "demo", a.Request.Operation, &old); err == nil {
		t.Fatal("changed intent accepted during submission")
	}
	if len(client.Actions()) != 0 {
		t.Fatal("changed approval accessed Kubernetes", client.Actions())
	}
}
