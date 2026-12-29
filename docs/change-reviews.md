# Optional change reviews

In **Overview → Values**, **Save changes** publishes directly by default. Select **Review changes before saving** and click **Review changes** to inspect YAML additions and removals. For one or more components in the same environment, **Preview ArgoCD diff** creates a temporary Git branch without opening a PR or changing active values. The GitOps comparison isolates the proposed edit. The Live comparison can also show existing cluster drift. Expand a resource to inspect its redacted YAML. For a combined preview, Suparship renders all edits together and removes the temporary branch immediately after comparison. Use direct save to publish the batch. For a single configured component, closing the dialog releases the preview branch. The worker expires abandoned previews after an hour.

After a single configured preview, **Apply changes** rechecks saved settings, the deployment branch and both comparisons. By default Suparship advances the configured branch to the reviewed commit with a non-forced Git ref update and reconciles the saved overrides using the review marker. GitHub can reject this update under repository rules. Direct save remains available as a separate action.

Select **Request peer review**, enter a title and click **Create review request** to create a GitOps PR for feedback. The Change reviews tab shows the comparison, review activity and resulting commit. Suparship also reconciles PRs merged independently on GitHub. Strict approval mode uses GitHub PR merge after validation.

## Supported first release

- GitHub repositories and ArgoCD 3.2-compatible CLI/server comparison APIs.
- One configured Argo Application per app/environment. Preview can include sibling components whose values files are referenced by that Application. Combined reviews use a single PR for all edited components referenced by that Application. Cluster fan-out is not supported.
- Any JSON-compatible Helm values object: nested maps, arrays, booleans, numbers, strings, explicit nulls, empty objects and deletions. Arrays and map/scalar transitions are replaced atomically. Omitting a key removes its override; it is distinct from setting the key to null.
- ArgoCD comparisons include arbitrary rendered resource changes, additions and removals. These are values edits for the selected Application; changing its source/chart configuration or promoting releases still uses the existing workflows. A values change with no rendered effect is allowed and shown explicitly.
- One open request per scope. Authors can edit single-component requests in Suparship. Close and recreate combined requests to change their contents. GitHub supports review and merge, but arbitrary manual edits to generated files are rejected.
- The existing direct configuration and Kargo promotion paths remain available. This feature does not impose required reviews on all deployments.

## Configure in the UI

1. Open **Organization settings → Change reviews** (`/settings/org?tab=change-reviews`). The repository and branch come from **GitOps settings**, and in strict approval mode reviewer contributor access is checked against that same repository.
2. Select **Check existing connections** to reuse the GitOps PAT and deployment defaults, or configure the ArgoCD API reference below. Verification writes a non-required `suparship/connection-test` commit status; it does not change branch protection or deploy anything.
3. Resolve only the access failures reported. PAT operations use Contents read/write, Pull requests read/write (including PR diff comments), Commit statuses read/write, and (only for strict approval) Administration read to inspect branch protection. Classic PATs need the appropriate repository scope and repository permissions; fine-grained PATs need these permissions on the existing GitOps repository. The authorizing token stays in GitOps settings and rotation takes effect without restarting.
4. In **App settings → Change reviews**, select the stable environment, component, GitOps values path, and ArgoCD application/source position. Enable reviews after the mapping validates. Values edits can then use either **Request peer review** or **Save changes**.

Without an API connection, ArgoCD comparisons use `argocd --core` with the same Kubernetes identity/cluster as the platform. A private temporary kubeconfig selects the `argocd` namespace without changing the original kubeconfig. Access checks report only denied read/list/watch permissions on Applications, AppProjects, pods, services, ConfigMaps and Secrets, and `create pods/portforward` for repo-server/Redis. No broader RBAC is granted automatically. The temporary file is removed after each command. Normal app access alone may not include the port-forward permission needed for these comparisons.

Review settings store scope mappings and the verified PAT publisher identity, not copied GitOps or ArgoCD credentials. Existing review settings can be migrated by checking the existing connections. Close or reconcile pending requests first if the publisher or repository changes. Scope disablement remains available when a connection is unavailable. Legacy operator-managed configuration below continues working until migrated.

## PAT reviews and GitHub branch protection

PATs publish commit statuses instead of GitHub App Checks. ArgoCD desired/live diffs appear in a maintained PR comment identifying the exact reviewed commit. Peer approval works through Suparship or GitHub; self-approval and stale-head approval are rejected. Unchanged polling does not repeatedly append statuses or comments. Failed validation marks statuses failed and marks the diff comment unvalidated.

Peer approval is optional by default. After validation and ArgoCD comparison succeed, an editor can select **Apply reviewed changes** without waiting for a peer. Direct save remains available. Existing GitHub repository rules are still enforced by GitHub; Suparship does not bypass them or require new branch-protection rules for this workflow. PAT verification does not require Administration read access in this mode.

Operator-managed `requireApproval: true` retains the stricter peer-approval mode and its required status/up-to-date branch checks. In optional mode, `suparship/approval` succeeds with an explicit “approval is optional” explanation; it does not claim a peer approved the proposal.

**Trust boundary:** PAT statuses cannot be restricted to a dedicated GitHub App. Other repository writers with permission to publish statuses remain trusted and can replace them. Suparship verifies its PAT publisher and restores its own status on refresh, but this is not tamper-proof enforcement against those writers. This feature remains optional peer review, with direct saves available.

GitHub updates are polled every 30 seconds and can be refreshed in the UI. No additional webhook setup is required. On HTTPS deployments, the UI supplies its existing origin for links back from GitHub.

## Optional operator-managed configuration

For an existing deployment using the original GitHub App and ArgoCD API integration, retain a Kubernetes Secret in the Suparship installation namespace containing:

- `config.json`: configuration below, with file paths matching the mount.
- `github.pem`: GitHub App RSA private key.
- `webhook-secret`: webhook signing secret.
- `argocd-token`: ArgoCD API token.

Example `config.json` for an app whose external chart references a GitOps values source at position 2:

```json
{
  "repository": "example/platform-gitops",
  "branch": "main",
  "eligibilityRepository": "example/platform-apps",
  "appID": 12345,
  "installationID": 67890,
  "privateKeyFile": "/etc/suparship/change-reviews/github.pem",
  "webhookSecretFile": "/etc/suparship/change-reviews/webhook-secret",
  "argoServer": "argocd.example.com",
  "argoTokenFile": "/etc/suparship/change-reviews/argocd-token",
  "publicURL": "https://ship.example.com",
  "scopes": [
    {
      "project": "demo",
      "app": "api",
      "environment": "prod",
      "valuesPath": "gitops-output/envs-external/prod/demo/api/values.yaml",
      "argoApplication": "demo-api-prod",
      "sourcePosition": 2
    }
  ]
}
```

Use actual generated paths/names from your installation. For composed apps, include `component`, with its file under `envs/<environment>/<project>/<app>/components/<component>/values.yaml`. Omit `sourcePosition` for a single-source Application. For multiple sources, the selected source must be the configured GitOps repository/branch and a Helm source must actually reference its values path via `$<ref>/...`. All Git sources tracking that same repository and deployment branch are compared at the same base/proposal commit, including bundled chart sources. Independent Git sources must be pinned to commit SHAs. Chart versions should be fixed versions, not floating ranges.

Enable through Helm:

```yaml
changeReviews:
  enabled: true
  existingSecret: suparship-change-reviews
```

For non-chart deployments, set `SUPARSHIP_CHANGE_REVIEWS_CONFIG` to the mounted JSON file and install the matching `argocd` CLI plus `diff`. Invalid configuration fails startup. Repository and branch must match Suparship's active GitOps configuration, including after a settings-driven publisher reload. Credential files are reread; GitHub installation tokens are cached only until expiry. Restart after changing scope/configuration mappings.

## Requesting review from app values

Review is off by default. Selecting **Review changes before saving** opens the values comparison on the next click. Only **Preview ArgoCD diff** creates a temporary comparison branch. For a multi-environment draft you can review the YAML and save directly. ArgoCD comparisons and peer requests need a single environment.

**Create review request** leaves active settings unchanged. Each edited component includes the saved baseline and complete proposed override, including nested objects, arrays and deletions. Suparship rejects stale drafts. Failed submissions keep the draft. Follow **View change request** to see the PR, deployment comparison and activity.

Disabled API routes return JSON 404 responses even when the frontend is served by the same process. If an older server or reverse proxy returns HTML, the UI displays an actionable API/version error instead of a JSON parser error or an endless loading message.

## Identity and permissions

Optional reviews use the signed-in Suparship identity for requests, feedback and audit history. Repository operations use the configured GitOps connection. No personal GitHub token is required.

In strict approval mode, use **Link GitHub for peer reviews** in the review tab to verify a GitHub user token through GitHub's authenticated `/user` endpoint. It is used once and never stored. The stable GitHub account ID is linked to the logged-in Suparship account, and cannot be claimed by another user or silently relinked. A profile-readable user token suffices; it does not need repository write permissions. Users may revoke this verification token afterward.

Request, edit, review and merge use Suparship's existing app-edit authority: `project_admin` or `org_admin` in the core role hierarchy. Core `developer` currently cannot edit app configuration, so it cannot approve these changes. Viewers can inspect requests. API tokens cannot create proposals, approve, merge or link accounts.

In strict approval mode, a qualifying peer must differ from the requester and have effective write/maintain/admin permission on the configured platform apps repository. Eligibility is resolved using the linked immutable GitHub ID, including after account renames. UI approvals are recorded as human review events and evaluated by the required check; they are not bot-authored native GitHub approvals.

Background GitHub review evaluation uses the injected Authorizer with the stable Suparship username, without replaying potentially stale SSO group claims. Core users must therefore have a username/team-based binding; installations requiring group-only authorization need an authorizer capable of resolving current membership server-side. Authorization is checked again during refresh/merge. Comment-only reviews do not count. In strict mode, the latest eligible peer's requested-changes verdict blocks readiness until that peer submits a newer verdict or its GitHub review is dismissed.

Account relinking requires an administrator to remove the relevant entry from `suparship-review-identities` after verifying identity. Close/revalidate outstanding reviews during that operation.

## Review and deployment state

Requests begin as `preparing`, then become `open` when the PR exists. Errors remain attached to the request for retry. Approvals target an exact Git head; new proposal/base revisions require fresh review. A newer base rebuilds the scoped values changes without discarding unrelated Git changes or Kargo image updates. Before/proposed values are rendered through the normal publisher in isolated temporary directories, so inheritance, interpolation, image policies and validation match direct save. Deleting an override restores lower-priority defaults where present. No publication, push or active-state mutation occurs during this preview. A direct app-settings change makes the proposal stale; the author can edit/rebase the proposal or close it.

The UI and GitHub check display:

- **Desired → proposed:** added, modified and removed resources with their before/after manifests, rendered by ArgoCD from immutable base and proposal commits.
- **Live → proposed:** ArgoCD diff determines whether drift exists; for full-values requests, structured live manifests (`argocd app manifests --source live`) are compared to the proposed manifests. Raw CLI diff text is discarded. Secret/ConfigMap payloads, literal environment values and common credential fields are redacted before storage or publication; resource identity and non-sensitive configuration remain visible. This view may include existing drift and server defaults. Keep credentials in secret references: arbitrary plaintext values are still stored in the GitOps values file just as with direct save.

Checks are refreshed by a bounded worker, with signed webhooks coalescing wake-ups and a 30-second polling fallback. The authoritative PR/review state is fetched from GitHub; webhook payloads never directly approve or merge. UI merge refreshes comparisons first and supplies the expected head SHA to GitHub. GitHub merge is enforced by branch protection. Base/active-state movement during comparison blocks readiness.

`merged` is distinct from deployment `pending`, `syncing`, `healthy`, `failed` or `unknown`. Health is associated with the observed merged SHA. A later commit already deployed before the exact merged SHA was observed can leave this request's deployment state pending; use the app's deployment view for the current state.

## Recovery and storage

Bounded request records, review history, identity links and redacted diffs use labeled ConfigMaps in `suparship-system`, alongside the existing app store. Each diff is capped at 200 KB and the whole record at 700 KB; large comparisons fail visibly instead of silently truncating the review. Metadata has Kubernetes resourceVersion concurrency checks. A five-minute worker lock bounds jobs to three minutes across replicas. Closed/merged records are retained for audit; administrators can export and remove old closed records. Do not delete a merged request referenced by the current Git marker.

Each merged PR carries a reconciliation marker under `.suparship/change-reviews/`. The publisher reads these markers from its fetched deployment branch before writing, applies each approved patch once to Kubernetes app state using optimistic concurrency, and checks current values before pushing. This recovers from missed webhooks and prevents a stale renderer from reverting an approved change. Append-only completion records are saved atomically with app state, so retrying an older merged request cannot reapply its patch after a newer change. Recovery also checks the current deployment-branch marker and skips superseded merges; GitHub read access is required for unapplied markers. Unrelated environment fields are preserved. Conflicts block publication with an actionable error.

The current publisher uses a shared repository transaction, so a conflicting configured scope can block that whole publish transaction. Resolve it before retrying. While a marker is enabled, removing its values file or marker is blocked. Drain/disable that review scope deliberately before decommissioning an app/environment or changing chart topology.

If concurrent direct edits conflict with a merged patch, keep the merged Git version, inspect the request's approved fields and current app record, resolve those fields explicitly, and retry. Never clear the marker just to silence an error. A later successful direct edit is preserved; old markers are not reapplied once recorded in `appliedReviews`.

While a scope is enabled and has a merged review marker, the publisher rejects removal of its managed values file. Before undeploying, deleting or renaming that app/environment, drain its pending reviews and remove the scope configuration using the disable procedure below. This restriction does not apply when reviews are disabled.

To disable the feature, close open PRs or set their approval checks to failure first. Keep the worker and publisher guard running until all merged patches reconcile. Then remove the feature configuration. Do not delete credentials or turn off reconciliation with pending merges.

## Boundaries and operational checks

GitHub checks cannot atomically track a change in external Suparship permissions or live cluster state. Polling narrows that window; if the worker or GitHub integration is down, suspend merges rather than trusting old green checks. Administrators and explicitly configured bypass actors can bypass GitHub protection. This optional workflow is not a security boundary against repository administrators.

Use a disposable GitOps repository and cluster for a deployment acceptance test before enabling production scopes: create a proposal, verify no pre-merge rollout, approve through each interface, merge, verify active configuration reconciliation and Argo health, then test a restart/missed webhook and a concurrent Kargo promotion. The automated tests use a GitHub HTTP fixture, an Argo CLI adapter fixture, Kubernetes fake clients and real temporary Git repositories; they do not substitute for the installation-specific acceptance test.

Full-values requests carry a versioned replacement mode in their reconciliation marker. Existing patch-based requests remain readable and retain their merge semantics. Full-values merge reconciliation replaces only the selected override document, preserving other components/environments. Publisher checks compare the reviewed paths against the normal current rendering, including deleted paths.

### Existing ArgoCD API credentials

When Kubernetes core mode is unavailable, configure `ARGOCD_SERVER` and either
`ARGOCD_AUTH_TOKEN` or `SUPARSHIP_ARGOCD_TOKEN_FILE` on the server using the existing
secret-management integration. The GitOps PAT and repository still come from
GitOps settings. The ArgoCD token is not copied into review settings. TLS
verification remains enabled; this mode does not require Kubernetes port forwarding.

GitHub verification accepts classic branch protection or active rulesets when
classic protection is absent. In strict approval mode, required Suparship statuses and an up-to-date branch
remain necessary for merging. Missing merge protection is reported separately
from a successfully rendered ArgoCD diff, so peers can inspect the proposal while
merging remains blocked. ArgoCD sources using `HEAD` are accepted only after
GitHub confirms that the configured GitOps branch is the default branch; every
source sharing that repository/branch is pinned to the compared commit.

### Configure ArgoCD API access from the UI

In **Organization → Change reviews**, select **ArgoCD API using a Kubernetes Secret**. Enter the hostname, Secret name and key. Use a dedicated Secret in `suparship-system` with the annotation `suparship.io/argocd-server: argocd.example.com` matching the hostname. The annotation lets the cluster operator authorize the token destination. Use a TLS certificate trusted by Suparship.

**Check and save connection** verifies access before saving. A failed check leaves the saved configuration unchanged. Suparship reads the Secret again on subsequent review requests, including after rotation. To clear the override, select the deployment default and check again. The default uses the deployed API credential when present, otherwise Kubernetes access.

Exported Helm values include the saved reference below. Provision the Secret separately on the target cluster.

### ArgoCD API access with Helm

When core mode cannot reach the ArgoCD repo server, reference an existing Secret in the Suparship namespace. Set the server hostname without a URL scheme. This option works independently of the legacy GitHub App settings.

```yaml
changeReviews:
  argoAPI:
    server: argocd.example.com
    existingSecret: suparship-argocd
    tokenKey: token
```

Use a credential with read access to the selected applications and manifests. Restart Suparship after rotating a token supplied through environment variables.
