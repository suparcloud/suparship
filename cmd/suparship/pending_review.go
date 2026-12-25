package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/util/retry"
)

const approvalConfig = "suparship-release-approvals"

// Store the review alongside the approval for a single atomic handoff.
// The runner reads only .json files. A pending review is never executable.
func reviewKey(project string) string { return "workspace-" + project + ".pending" }

type pendingReview struct {
	Plan          runnerReview
	Scope         string
	PriorApproval [32]byte
	Claim         string
	ClaimUntil    time.Time
}

func (p pendingReview) active(now time.Time) bool {
	return p.Plan.ID != "" && now.Before(p.Plan.Expires)
}

func (p pendingReview) busy(now time.Time) bool { return p.Claim != "" && now.Before(p.ClaimUntil) }

func reviewScope(s *runnerStage) (string, error) {
	data, err := json.Marshal([]any{s.owner, s.source, s.warehouse})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func readReview(cm *u.Unstructured, project string) (pendingReview, error) {
	var p pendingReview
	raw, ok, err := u.NestedString(cm.Object, "data", reviewKey(project))
	if err == nil && ok {
		err = json.Unmarshal([]byte(raw), &p)
	}
	return p, err
}

func (b *releaseBridge) writeReview(ctx context.Context, cm *u.Unstructured, project string, p pendingReview) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err = u.SetNestedField(cm.Object, string(raw), "data", reviewKey(project)); err != nil {
		return err
	}
	_, err = b.cm().Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

func (b *releaseBridge) saveReview(ctx context.Context, s *runnerStage, v runnerReview) error {
	cm, err := b.cm().Get(ctx, approvalConfig, metav1.GetOptions{})
	if err != nil {
		return err
	}
	prev, err := readReview(cm, s.owner.Project)
	if err != nil {
		return err
	}
	if prev.busy(time.Now()) {
		return runnerRejection("Approval is in progress. Refresh shortly.")
	}
	scope, err := reviewScope(s)
	if err != nil {
		return err
	}
	return b.writeReview(ctx, cm, s.owner.Project, pendingReview{Plan: v, Scope: scope})
}

// Claim before recording a manifest. The ConfigMap resource version fences
// competing replicas. A crash releases the claim after the 45s request deadline.
func (b *releaseBridge) claimReview(ctx context.Context, cm *u.Unstructured, s *runnerStage, v runnerReview) (pendingReview, error) {
	p, err := readReview(cm, s.owner.Project)
	if err != nil {
		return p, err
	}
	scope, err := reviewScope(s)
	if err != nil {
		return p, err
	}
	now := time.Now().UTC()
	if !p.active(now) || p.Plan != v || p.Scope != scope {
		return p, runnerRejection("Release review changed or expired. Review again.")
	}
	if p.busy(now) {
		return p, runnerRejection("Approval is already in progress.")
	}
	prior, _, err := u.NestedString(cm.Object, "data", "workspace-"+s.owner.Project+".json")
	if err != nil {
		return p, err
	}
	p.PriorApproval = sha256.Sum256([]byte(prior))
	p.Claim = fmt.Sprintf("%x", randomReleaseBytes())
	p.ClaimUntil = now.Add(time.Minute)
	return p, b.writeReview(ctx, cm, s.owner.Project, p)
}

func (b *releaseBridge) publishApproval(ctx context.Context, project string, claim pendingReview, encoded string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := b.cm().Get(ctx, approvalConfig, metav1.GetOptions{})
		if err != nil {
			return err
		}
		p, err := readReview(cm, project)
		if err != nil {
			return err
		}
		now := time.Now()
		prior, _, err := u.NestedString(cm.Object, "data", "workspace-"+project+".json")
		if err != nil {
			return err
		}
		if !p.active(now) || !p.busy(now) || p != claim || p.PriorApproval != sha256.Sum256([]byte(prior)) {
			return runnerRejection("Approval lost its claim. Refresh and review again.")
		}
		u.RemoveNestedField(cm.Object, "data", reviewKey(project))
		if err = u.SetNestedField(cm.Object, encoded, "data", "workspace-"+project+".json"); err != nil {
			return err
		}
		_, err = b.cm().Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}
