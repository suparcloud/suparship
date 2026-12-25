package gitops

import (
	"fmt"
	"net/url"
	"path"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// ProjectReleasePipeline describes a project Warehouse and one destination
// Stage. SourceStages is empty only for a direct validation destination.
type ProjectReleasePipeline struct {
	Project, Warehouse, Stage            string
	RepoURL, ReleaseBranch, ManifestPath string
	RunnerURL, RunnerSecret              string
	SourceStages                         []string
	Verification                         *StageVerification
	ArgoApplications                     []ObjectMeta
}

// GitSubscription selects the project manifest ref rather than image tags.
type GitSubscription struct {
	RepoURL                 string   `yaml:"repoURL"`
	Branch                  string   `yaml:"branch"`
	CommitSelectionStrategy string   `yaml:"commitSelectionStrategy"`
	IncludePaths            []string `yaml:"includePaths"`
	DiscoveryLimit          int      `yaml:"discoveryLimit"`
}

// BuildProjectReleasePipeline renders a manually driven pipeline. The trusted
// runner obtains the authorized deployment request from the Promotion identity
// and performs the pinned checkouts, rendering and conditional push itself.
// Using Kargo's git-push step here would permit implicit rebasing.
func BuildProjectReleasePipeline(p ProjectReleasePipeline) (*KargoWarehouse, *KargoStage, error) {
	for _, name := range append(append([]string{p.Project, p.Warehouse, p.Stage, p.RunnerSecret}, p.SourceStages...), KargoNamespaceForProject(p.Project)) {
		if len(validation.IsDNS1123Label(name)) != 0 {
			return nil, nil, fmt.Errorf("invalid project release resource name %q", name)
		}
	}
	endpoint, err := url.Parse(p.RunnerURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || strings.Contains(p.RunnerURL, "${{") {
		return nil, nil, fmt.Errorf("runner must be a trusted HTTPS endpoint")
	}
	if p.RepoURL == "" || strings.Contains(p.RepoURL, "${{") ||
		p.ReleaseBranch == "" || strings.Contains(p.ReleaseBranch, "${{") ||
		p.ManifestPath == "" || p.ManifestPath == "." || p.ManifestPath == ".." ||
		strings.HasPrefix(p.ManifestPath, "../") || path.IsAbs(p.ManifestPath) ||
		path.Clean(p.ManifestPath) != p.ManifestPath || strings.ContainsAny(p.ManifestPath, "*?[]\\") {
		return nil, nil, fmt.Errorf("invalid project release repository, branch or manifest path")
	}
	for _, source := range p.SourceStages {
		if source == p.Stage {
			return nil, nil, fmt.Errorf("stage cannot request freight from itself")
		}
	}
	ns := KargoNamespaceForProject(p.Project)
	labels := map[string]string{labelProject: p.Project, labelKargoProject: ns}
	warehouse := &KargoWarehouse{
		APIVersion: kargoAPIVersion, Kind: kargoKindWarehouse,
		Metadata: ObjectMeta{Name: p.Warehouse, Namespace: ns, Labels: labels},
		Spec: WarehouseSpec{
			Interval: "1m0s", FreightCreationPolicy: "Automatic",
			Subscriptions: []WarehouseSubscription{{Git: &GitSubscription{
				RepoURL: p.RepoURL, Branch: p.ReleaseBranch,
				CommitSelectionStrategy: "NewestFromBranch",
				IncludePaths:            []string{p.ManifestPath}, DiscoveryLimit: 100,
			}}},
		},
	}
	stage := &KargoStage{
		APIVersion: kargoAPIVersion, Kind: kargoKindStage,
		Metadata: ObjectMeta{Name: p.Stage, Namespace: ns, Labels: labels},
		Spec: StageSpec{
			Verification: p.Verification,
			RequestedFreight: []FreightRequest{{
				Origin:  FreightOrigin{Kind: kargoKindWarehouse, Name: p.Warehouse},
				Sources: FreightSources{Direct: len(p.SourceStages) == 0, Stages: p.SourceStages},
			}},
			PromotionTemplate: &PromotionTemplate{Spec: PromotionTemplateSpec{Steps: []PromotionStep{{
				Uses: "http", As: "publish-release",
				Config: map[string]any{
					"method": "POST", "url": p.RunnerURL,
					"headers": []map[string]any{
						{"name": "Authorization", "value": fmt.Sprintf("Bearer ${{ secret(%q).token }}", p.RunnerSecret)},
					},
					"queryParams": []map[string]any{
						{"name": "project", "value": "${{ ctx.project }}"},
						{"name": "stage", "value": "${{ ctx.stage }}"},
						{"name": "promotion", "value": "${{ ctx.promotion }}"},
						{"name": "freight", "value": "${{ ctx.targetFreight.name }}"},
						{"name": "releaseCommit", "value": fmt.Sprintf("${{ commitFrom(%q, warehouse(%q)).ID }}", p.RepoURL, p.Warehouse)},
					},
					"successExpression": "response.status == 200 && response.body.commit != nil && response.body.commit != ''",
					"failureExpression": "response.status >= 400 && response.status < 500",
					"outputs":           []map[string]any{{"name": "commit", "fromExpression": "response.body.commit"}},
				},
			}}}},
		},
	}
	if len(p.ArgoApplications) != 0 {
		apps := make([]map[string]any, 0, len(p.ArgoApplications))
		seen := map[string]bool{}
		for _, app := range p.ArgoApplications {
			if len(validation.IsDNS1123Subdomain(app.Name)) != 0 || len(validation.IsDNS1123Label(app.Namespace)) != 0 {
				return nil, nil, fmt.Errorf("invalid Argo Application identity")
			}
			key := app.Namespace + "/" + app.Name
			if seen[key] {
				return nil, nil, fmt.Errorf("duplicate Argo Application %s", key)
			}
			seen[key] = true
			apps = append(apps, map[string]any{
				"name": app.Name, "namespace": app.Namespace,
				"sources": []map[string]any{{
					"repoURL":              p.RepoURL,
					"desiredRevision":      "${{ outputs['publish-release'].commit }}",
					"updateTargetRevision": false,
				}},
			})
		}
		stage.Spec.PromotionTemplate.Spec.Steps = append(stage.Spec.PromotionTemplate.Spec.Steps, PromotionStep{
			Uses: "argocd-update", Config: map[string]any{"apps": apps},
		})
	}
	return warehouse, stage, nil
}
