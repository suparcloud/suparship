package runtime

import (
	"context"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"testing"
	"time"
)

func TestLatestJobRuntime(t *testing.T) {
	job := func(name string, stamp int64, typ batch.JobConditionType) *batch.Job {
		return &batch.Job{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "ns", CreationTimestamp: meta.NewTime(time.Unix(stamp, 0)), Labels: map[string]string{instanceLabel: "app-job"}}, Spec: batch.JobSpec{Template: core.PodTemplateSpec{Spec: core.PodSpec{Containers: []core.Container{{Image: "repo:" + name}}}}}, Status: batch.JobStatus{Conditions: []batch.JobCondition{{Type: typ, Status: core.ConditionTrue}}}}
	}
	for typ, want := range map[batch.JobConditionType]string{batch.JobComplete: StatusHealthy, batch.JobFailed: StatusDegraded, "Running": StatusProgressing} {
		p := NewK8sProvider(fake.NewSimpleClientset(job("old", 1, batch.JobComplete), job("new", 2, typ)), nil)
		got, err := p.LatestJobRuntime(context.Background(), "ns", "app-job")
		if err != nil || got == nil || got.Status != want || got.Image != "repo:new" {
			t.Fatalf("got %+v, %v", got, err)
		}
	}
}
