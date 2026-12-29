package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
)

type redeployPromoter struct {
	selectedReleasePromoter
	redeployed []string
}

func (p *redeployPromoter) RedeployCurrentRelease(_ context.Context, _, _, target string) (KargoPromotionResult, error) {
	p.redeployed = append(p.redeployed, target)
	return KargoPromotionResult{Name: "redeploy", Stage: "my-app-" + target, Freight: "current", Phase: "Pending"}, nil
}

func TestRedeployCurrentReleaseRoute(t *testing.T) {
	for _, tc := range []struct {
		name    string
		req     AppPromoteRequest
		pinned  bool
		want    int
		calls   int
		freight string
	}{
		{name: "redeploys the target's current release", req: AppPromoteRequest{TargetEnvironment: "prod", Redeploy: true}, want: http.StatusOK, calls: 1, freight: "current"},
		{name: "rejects freight with redeploy", req: AppPromoteRequest{TargetEnvironment: "prod", Redeploy: true, Freight: "other"}, want: http.StatusBadRequest},
		{name: "rejects a pinned target", req: AppPromoteRequest{TargetEnvironment: "prod", Redeploy: true}, pinned: true, want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pub := &recordingPublisher{}
			promoter := &redeployPromoter{}
			mux, auth, store := newTestAppPromoteMuxWithGate(testProject, pub, promoter, &fakeArgoAppGate{exists: true})
			app := promoteTestApp(testProject)
			if tc.pinned {
				app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{"prod": {PinnedFrom: "rollback"}}
			}
			store.addApp(app)
			seedFullPromotionChain(store, testProject)
			resp := postAppPromoteJSON(mux, sessionCookieFor(auth, "alice", "org_admin"), testProject, "my-app", tc.req)
			if resp.Code != tc.want {
				t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
			}
			if len(promoter.redeployed) != tc.calls {
				t.Fatalf("redeploy calls = %v, want %d", promoter.redeployed, tc.calls)
			}
			// Redeploy never takes the ordinary promote paths or writes manifests.
			if promoter.selected != "" || promoter.calls != 0 || len(pub.publishedEnvs) != 0 {
				t.Fatal("redeploy had promote or publish side effects")
			}
			if tc.want == http.StatusOK {
				var body AppPromoteResponse
				if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.KargoPromotion == nil || body.KargoPromotion.Freight != tc.freight || body.Destination != "prod" {
					t.Fatalf("response = %+v", body)
				}
			}
		})
	}
}
