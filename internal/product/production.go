package product

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"k8s.io/client-go/dynamic"
)

// PublishProduction operates on a server-created, isolated checkout. The
// lease callback must recheck destination ownership, generation and holds.
func (p Publication) PublishProduction(ctx context.Context, dir string, client dynamic.Interface, store RecordStore, request DeliveryRequest, releases []ServiceRelease, evidenceIDs []string, approvalID string, checkLease func(context.Context) error) error {
	if err := request.validate(); err != nil {
		return err
	}
	if checkLease == nil || request.ProjectID != p.ProjectID || request.Environment != p.Environment || request.BaseCommit != p.Base || len(p.Previous) != len(request.Plan.Changed) {
		return errors.New("publication outside delivery scope")
	}
	for _, id := range request.Plan.Changed {
		old, ok := p.Previous[id]
		existing := request.Base != nil && request.Base.Members[id] != ""
		if !ok || existing != (old != "") {
			return errors.New("service ref does not match reviewed selection")
		}
	}
	if _, err := p.refs(); err != nil {
		return err
	}
	matches := func(expected string, args ...string) bool {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		return err == nil && strings.TrimSpace(string(out)) == expected
	}
	if !matches(request.Repository, "remote", "get-url", "--push", "--all", "origin") || !matches(request.Repository, "remote", "get-url", "--all", "origin") || !matches(request.ResultTree, "rev-parse", p.Commit+"^{tree}") {
		return errors.New("repository or Git tree differs from approval")
	}
	if err := checkLease(ctx); err != nil {
		return err
	}
	if err := ValidateDeliveryEvidence(ctx, client, store, request, releases, evidenceIDs, approvalID, time.Now()); err != nil {
		return err
	}
	for _, release := range releases {
		if err := createImmutableRecord(ctx, store, "service-release", release.ID, release); err != nil {
			return err
		}
	}
	result := request.Plan.Result
	if err := createImmutableRecord(ctx, store, "project-release", result.ID, result); err != nil {
		return err
	}
	intent := struct {
		Publication Publication
		Approval    string
	}{p, approvalID}
	if err := createImmutableRecord(ctx, store, "publication", legacyID("operation", p.ProjectID, p.Environment, request.OperationID), intent); err != nil {
		return err
	}
	return p.advance(ctx, dir, func(ctx context.Context, _ Publication) error {
		if err := ValidateDeliveryEvidence(ctx, client, store, request, releases, evidenceIDs, approvalID, time.Now()); err != nil {
			return err
		}
		return checkLease(ctx)
	})
}
