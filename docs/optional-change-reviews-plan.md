# Optional app/environment change reviews

Status: First opt-in implementation available; see [setup, supported scope and operational boundaries](change-reviews.md) and [ADR-0009](adr/0009-optional-app-change-reviews.md).

The implementation uses scoped patches to existing published values, Argo rendering to verify their effect, bounded ConfigMap diff storage, and one-time token identity verification. These choices and the initial role mapping refine the original plan below. Required-review policies and expanded deployment scopes remain deferred.

## Outcome and scope

An editor can choose **Apply now** or **Request review** for supported configuration changes to one existing app in one existing stable environment. Request review creates a GitOps PR, shows the proposed Kubernetes changes, and allows an eligible peer to approve or request changes from Suparship or GitHub. Approval makes the request eligible for an explicit merge; it does not deploy by itself. After merge, the existing ArgoCD sync policy controls deployment.

Initial scope:

- GitHub-hosted GitOps repositories; one app/environment per request.
- Environment-specific, non-secret configuration overrides: begin with replica counts and resource requests/limits supported by the app's template/schema. Expand the field allowlist only with isolation tests.
- One eligible peer approval, with UI and GitHub reviews evaluated by the same policy.
- Requests originate in Suparship. GitHub supports review and merge of those PRs; arbitrary externally authored PRs are not imported in this version.
- One open request per app/environment. Direct edits remain allowed while a request is pending and make it stale when its inputs change.
- Feature disabled by default, enabled per app/environment once repository integration and diff capability checks pass.

Deferred: required-review policies, release/image promotions, secret edits, app creation/deletion, chart/source upgrades, shared app-level settings, multi-app requests, other Git providers, and arbitrary Git edits round-tripped into the app model. Optional reviews are not a deployment-wide approval guarantee; Kargo promotions continue normally.

## Existing integration points

| Area | Existing code | Planned change |
| --- | --- | --- |
| Configuration mutation | `internal/server/app_handler.go` | Extract shared validation/proposal building without calling SaveApp or publishing. Add dedicated request endpoints. |
| Git generation/publication | `internal/gitops/publisher.go` | Separate deterministic scoped rendering from branch publication; reuse rendering in direct and reviewed paths. |
| Active state | `internal/domain/app.go`, `internal/kube/app_store.go` | Add version-aware updates and merged-request reconciliation; keep pending proposals outside active App records. |
| Authorization | `internal/rbac/authorizer.go`, `internal/rbac/permissions.go` | Add action policy using the injected Authorizer, plus verified GitHub identity/repository eligibility. |
| Argo status | `internal/kube/argocd_status.go` | Reuse status mapping; add a separate diff adapter and worker. |
| UI | `ui/src/pages/AppDetail.tsx`, `ui/src/lib/apps.ts`, `ui/src/pages/GitOpsSettings.tsx` | Add review choice, request detail/history, integration setup and status. |
| Installation | `charts/suparship` | Wire credentials, narrowly scoped permissions, worker configuration and feature flag. |

Names of new packages and endpoints below are proposed, not existing APIs.

## Invariants

1. Creating, editing, reviewing or closing a request never changes active app configuration or a production ArgoCD Application.
2. Git is the deployment boundary: only merged changes can be reconciled by production ArgoCD.
3. Approval is bound to an immutable proposal version, head SHA and rendered-result digest. A new head invalidates approval.
4. The reviewed result is the merge candidate, including current base changes, not merely an old branch tip.
5. Every changed file and rendered resource must belong to the selected app/environment. Unsupported scope fails closed.
6. UI and GitHub use identical eligibility and merge checks. Requesters cannot approve their own request; a person who edits the proposal cannot supply its qualifying peer approval.
7. Missing/failed/stale diff or authorization checks block merging the review PR, while existing direct workflows remain available.
8. Retries, duplicate webhooks and process restarts do not create duplicate PRs, reviews or merges.
9. Background publication cannot revert merged settings because its Kubernetes app record is stale.

## Data and state

Add `ChangeRequest` and store interfaces under `internal/domain`, with orchestration in a proposed `internal/changerequest` package and Kubernetes storage under `internal/kube`.

Persist metadata in labeled ConfigMaps, following the existing app store conventions. Use resourceVersion compare-and-swap for transitions and a durable lease for worker ownership; an in-process mutex is insufficient across replicas. Keep large diff artifacts outside ConfigMaps in a bounded artifact store, with retention and access controls. Select and document that store in the foundation PR; do not put credentials or plaintext secret values into request records or logs.

Record:

- ID, project/app/environment, requester, timestamps and idempotency key.
- Original active-state version, canonical allowed-field patch, proposal version and rendering-input digest.
- GitOps repository ID, separately configured eligibility repository ID, branch, PR number/URL, base SHA, head SHA and tested merge candidate/tree digest.
- Resolved chart/source versions and ownership/path scope used for rendering.
- Diff artifacts/status, capture time, Argo Application identities, live-state fingerprint and validation results.
- Review events with stable human identity, origin, verdict and reviewed head/version; append-only audit events.
- Merge intent, merged SHA, active-state reconciliation status and deployment status.

Keep lifecycle and asynchronous task status separate. Lifecycle: `preparing -> open -> merged -> closed` is not a linear requirement: open can instead become `closed` without merging; merged is terminal for review. Checks carry `pending/passed/failed/stale`, review carries `pending/approved/changes_requested`, and deployment carries `pending/syncing/healthy/failed/unknown`. A failed rollout does not change a merged request back to open. Expose actionable retry errors without discarding the request.

## GitHub integration and peer identity

Use a GitHub App with repository contents, pull requests and checks permissions appropriate to its operations; configure webhook and installation credentials separately from existing generic Git credentials. Request only necessary permissions. Store signing material and tokens in Secrets. Support installation removal/token rotation explicitly.

Connect each reviewer to a verified stable GitHub user ID via OAuth/account linking. Never infer identity from matching usernames or email strings. The eligibility repository (the user's platform apps repo) may differ from the GitOps repository. Setup must verify the integration can query effective permissions in both relevant repositories.

Default action policy:

- Request: existing permission to edit the affected app/environment.
- Review: edit permission through Suparship's injected Authorizer AND effective `write`, `maintain` or `admin` access to the configured eligibility repository; independent of requester/proposal editors.
- Merge from UI: existing deployment/configuration authority for the target scope plus all review checks. Specify the initial mapping to current roles in the foundation PR; do not silently broaden production privileges.
- View: existing project/app read permission. GitHub readers already see repository content, so publish only repository-safe summaries there.

Current core authorization is project-scoped. Reuse that boundary for v1 and label it accurately; an action adapter can honor more granular enterprise authorization without adding an entire app-role model in this feature.

UI reviews are durable human audit events and feed the approval check. They are not fabricated native GitHub approvals by a bot. GitHub review webhooks resolve the human reviewer and apply the same policy. A qualifying latest `changes_requested` verdict blocks readiness until resolved by a later review or an authorized, audited dismissal. Comments alone do not alter readiness. Re-evaluate eligibility when checking merge readiness and immediately before a UI merge.

Protect the deployment branch with required `suparship/validation`, `suparship/deployment-diff` and `suparship/approval` checks, restricted to this GitHub App. Require current-base validation or a supported merge queue. If GitHub native approval is additionally required, explain that UI approval does not satisfy that independent native requirement.

Because review is optional, existing publisher/Kargo actors may need explicitly scoped branch-rule bypass. Ordinary reviewers must not have bypass. Detect unsupported protection configurations during setup. Document administrators' ability to bypass repository rules and the short permission-revocation window for direct GitHub merges; webhooks and periodic rechecks invalidate checks when permissions change. Strong transactional cross-system authorization is outside v1.

## Rendering and publication

Introduce a render operation taking an immutable active snapshot, allowed patch, resolved sources and explicit environment, returning files plus ownership metadata. It must perform no app-store writes, external secret writes, Git pushes or Argo mutations.

Use an isolated checkout for each request job; never switch the publisher's shared cached checkout to a request branch. Generate on the current deployment base and push `suparship/change-<id>`. Associate the PR with its durable request ID so recovery can find it after a partially completed API call.

Reject app-wide effects, unsupported Application/source changes, shared infrastructure modifications and files outside the request scope. Validate generated contents, not only paths. A pushed GitHub edit invalidates checks; it is accepted only if the resulting tree exactly matches the canonical proposal rendering. Otherwise explain that the author must update the proposal through Suparship. GitHub review and merge remain supported without reverse-parsing arbitrary YAML.

On a newer base commit, rebuild the candidate and re-run checks. Preserve approval only if the head/version and reviewed candidate digest are unchanged; otherwise require approval again. Preserve unrelated files and promoted image state, and detect conflicts rather than overwriting them.

## ArgoCD diff worker

Add a version-tested adapter to ArgoCD's supported comparison/rendering capabilities. Pin supported ArgoCD versions in installation documentation and run a setup capability probe. For existing Applications with unchanged source shape, compare the proposed immutable Git revision; handle the exact GitOps source in multi-source apps rather than applying one SHA to every source.

Publish two distinct views:

- Base desired manifests versus proposed desired manifests: requested deployment changes.
- Live resources versus proposed desired manifests: expected sync impact, including existing drift.

Use the same resolved chart inputs, destination context and relevant Argo diff customizations as production. Include resources added/deleted and destructive-change indicators. Record capture time and live-state fingerprint. A normal nonempty diff is a successful comparison, not a failed command; distinguish the CLI/API's difference result from execution errors.

Never repoint the production Application, enable sync on a preview Application, execute sync hooks, or apply resources to produce a diff. Exclude new Applications and unsupported source/spec changes from v1. If accurate comparison is unsupported, surface that limitation and fail the check rather than presenting a partial diff as complete.

Keep Argo credentials on the backend with minimum rendering/comparison permissions. Do not expose a generic authenticated Argo proxy or run PR-controlled scripts with cluster credentials. Redact Secret payloads and sensitive configuration before persistence and before GitHub publication. UI access is authorized on every artifact read.

Refresh the live comparison before UI merge. For GitHub merge, give readiness a bounded freshness window with a reconciler that expires checks; document that live cluster state can change after any preview. This is a reviewed prediction, not an atomic Kubernetes execution plan.

## Merge, active-state reconciliation and other writers

The existing update path saves app records before publication. Do not reuse that mutation sequence for pending requests.

Add a durable per-scope reconciliation gate honored by all Suparship publishers, including startup republishes. Before publishing a scope with an outstanding request/merge intent, reconcile authoritative PR/Git state; fail that scoped publication if the state cannot be established. This prevents a missed merge webhook from permitting stale app state to overwrite merged Git.

After a merge detected by webhook or polling:

1. Verify repository identity, merged commit and that the merged scoped files equal the reviewed rendering.
2. Apply only the approved patch to active state using compare-and-swap, preserving unrelated app/environment changes.
3. Mark active state reconciled with merged SHA and proposal digest; subsequent rendering must reproduce the merged configuration.
4. Track ArgoCD sync and health for the merged revision without treating PR merge as deployment success.

Coordinate direct writes with this gate and active-state versions. While open, a direct edit marks the proposal stale. During merge/reconciliation, serialize conflicting writes and return a retryable conflict. On an unreconcilable conflict, suspend publication for that scope, retain the merged Git state and present an actionable error; never silently republish old settings.

Kargo remains outside the optional configuration-review gate. Test concurrent image promotions and preserve their image changes during rendering/reconciliation. If a promotion changes the candidate base or live impact, regenerate checks. Do not imply that app-config approval approves a release promotion.

## API and UI contract

Proposed routes below are relative to `/api/v1/projects/{project}/apps/{app}/environments/{environment}`:

| Method/path | Purpose |
| --- | --- |
| `POST /change-requests` | Validate allowed patch, persist request, enqueue PR creation; return 202 and request ID. |
| `GET /change-requests` | List scoped requests/history. |
| `GET /change-requests/{id}` | Unified lifecycle, reviews, checks and deployment state. |
| `PATCH /change-requests/{id}` | Update proposal with expected version; invalidate old checks/reviews. |
| `GET /change-requests/{id}/diff` | Authorized, redacted structured diff/artifact access. |
| `POST /change-requests/{id}/reviews` | Approve or request changes for an explicit head SHA/version. |
| `POST /change-requests/{id}/refresh` | Retry or regenerate validation/comparison. |
| `POST /change-requests/{id}/merge` | Revalidate eligibility/checks and request merge with expected head SHA. |
| `POST /change-requests/{id}/close` | Close PR/request without applying configuration. |

Add a signed GitHub webhook endpoint for PR lifecycle/head changes, reviews/dismissals, installation changes and relevant base pushes. Validate signatures and repository/installation associations, deduplicate delivery IDs, acknowledge promptly and reconcile asynchronously. Poll outstanding PRs to recover missed/out-of-order events. Fetch authoritative GitHub state rather than trusting event order.

UI: show Apply now / Request review only for supported fields and enabled scopes. The request page includes human-readable before/after values, Git files, both manifest diffs, freshness, reviews, failed-check details, PR link, approval/request-changes actions and explicit merge. Include author edits and close/retry actions. Show pending proposals alongside, but never as, active settings. GitHub gets check summaries and a stable UI link; detailed comments are optional to avoid duplicate updates.

## Delivery sequence

1. **Foundation and contract.** Add proposed ADR, allowed field/schema mapping, action-to-role mapping, storage/artifact decision, state machine, optimistic concurrency and capability/configuration contract. Acceptance: invalid scope/identity and stale writes are rejected; active state remains untouched by proposal creation.
2. **Scoped rendering and PR publication.** Extract pure renderer, add isolated branch writer and GitHub App integration, persist/recover PR association. Acceptance: one retry-safe PR with only scoped files, and golden/integration comparisons proving existing direct rendering is unchanged.
3. **Merge reconciliation and writer coordination.** Implement durable gates, webhook/poll recovery and active-store compare-and-swap before enabling any user merge. Acceptance: merge followed by process death, missed webhook or startup republish cannot revert approved configuration; unrelated changes survive.
4. **Argo comparisons and checks.** Add bounded worker, version/capability probes, structured/redacted artifacts and GitHub Checks. Acceptance: accurate base/proposed and live/proposed output, no cluster mutations, correct nonempty-diff handling, unsupported sources blocked.
5. **Peer reviews and merge controls.** Implement identity linking, common policy evaluator, UI/native review ingestion, stale invalidation and expected-head merge. Acceptance: equivalent approval outcomes in either interface, self/editor approval rejected and branch checks enforce readiness.
6. **UI and end-to-end pilot.** Add setting choice, request/history page and integration setup. Pilot one app/environment with feature enabled, then broaden opt-in after acceptance tests pass. Publish setup/recovery/operator docs.

Each step can be split into reviewable PRs. Keep the feature flag off until steps 1–6 are complete; PR creation alone is not a releasable review gate.

## Verification and release criteria

Use Go unit/integration tests for lifecycle, policies, publisher/store concurrency and webhook recovery; UI tests for the two save paths and review states; a disposable GitHub repository plus ArgoCD test cluster for complete merge/deployment scenarios.

Required scenarios:

- Request creation produces one PR and no active-state/cluster change; retries after partial failure reuse it.
- Eligible peer approves in UI and merges in GitHub; eligible peer approves in GitHub and merges in UI.
- Self-approval, proposal-editor approval, unlinked identity, missing repository access and insufficient Suparship access do not pass the approval check.
- Requested changes, dismissed reviews, new commits, candidate/base changes and permission loss invalidate readiness appropriately.
- Scope-escaping or manually altered generated files cannot pass validation.
- Render failures, Argo outages, unsupported multi-source behavior, expired diffs and secret-containing output are handled safely and visibly.
- Direct edits during review create a stale/conflict state without being lost; simultaneous merges and direct edits are serialized.
- Kargo image promotion during review is preserved and triggers necessary regeneration.
- Duplicate/out-of-order/missed webhooks and restart at every merge/reconciliation boundary converge to correct Git and active state.
- New changes in other environments remain intact; background republish cannot revert a merged request.
- Closing an unmerged request changes no active configuration; merge success and rollout failure remain distinct states.

Track worker queue age, PR creation/diff latency, stale checks, reconciliation retries and scoped publication blocks. Include request ID/PR/SHA in structured logs without credentials or secret content.

Rollback: disable creation of new requests, mark open request checks blocked and close or deliberately finish them; keep reconciliation running for merged/in-flight requests until active state converges. Disabling the feature must not strand a merged patch or silently allow an unchecked PR to merge.

## References

- [ArgoCD app diff command](https://argo-cd.readthedocs.io/en/latest/user-guide/commands/argocd_app_diff/)
- [GitHub protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)
- Existing `docs/verified-release-promotion.md` for the separate Kargo release path.
