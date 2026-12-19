# Suparship 0.2 candidate

This inventory describes the proposed release. A passing check covers only the
scenario it exercised. See the [release plan](release-plan-1.0.md) for exit criteria.

| Capability | Target maturity | Operator guidance |
| --- | --- | --- |
| Verified promotion, pinned staging and rollback | Stable pending upgrade rehearsal | [Upgrade Kargo permissions and review history compatibility](verified-release-upgrade.md) |
| Persistent validation | Stable pending rehearsal | [Check the validation target before enabling](release-validation.md) |
| Managed and ephemeral validation | Beta | Confirm cleanup and storage policy before enabling disposable workloads |
| Projected reads and live refresh | Beta | [Check freshness and observation limits](read-model.md) |
| Private registries and deployment notifications | Stable pending integration checks | Test credentials and notification routing on a non-production app |
| Change reviews and Argo CD diff | Beta | [Configure optional reviews](change-reviews.md) and test approval enforcement |
| Contextual assistant | Beta | Configure an approved provider and credential reference before use |

Existing release controllers retain their recovery responsibilities. No general
task database is required for this release. The shared queue and Git workspace
changes move to the 0.3 foundation milestone.

## Changes for operators

- Configure [multiple registries](private-registries.md) and check image pulls for each component.
- Review configuration edits and inspect Argo CD diffs before applying them.
- Route [deployment updates](cd-notifications.md) to Slack and group updates in threads.
- Use the [contextual assistant](assistant.md) with organization credentials or existing Secret references.
- A fatal 1Password SDK memory trap now fails liveness so Kubernetes can restart the controller.
  Ordinary provider errors leave liveness unchanged.
- GitOps drift warnings refresh after a minute to account for pending publication.

### Publication and validation fixes

- Scope preview-band values and variable saves to preview publication, avoiding
  unrelated ephemeral-validation locks and stable environment publication.

- Discover Manage components CD images across editable environments so saving
  release-validation settings does not drop base-only image bindings. Block saves
  during failed or pending discovery instead of treating failures as empty results.

- Reject composed CD publishes that replace an existing image tag with an empty
  tag for the same repository, even when an image binding is missing.

- Detect incomplete component bindings behind a checked shared image rule and
  enable Save to apply that rule to every listed component.

- Preserve template-resolved component image tags during Sync to Git and apply
  stable-environment pins to those bindings, preventing empty overlay tags from
  replacing promoted or pinned releases.

- Reduce generated Kargo Warehouse discovery polling to one minute and refresh
  validation manifest owners during preparation, activation and cleanup, avoiding
  multi-minute Argo CD polling waits without bypassing release checks.

- Add per-component release-validation inclusion, enabled by default and independent
  of previews. Excluded components are omitted from validation workloads, Kargo
  updates, health checks and runtime totals without changing stable environments.

- Retain empty Argo CD Applications after ephemeral validation cleanup so Kargo
  health checks remain valid. Wait for workload pruning before reusing capacity,
  and migrate previously idle validators without replaying verified releases.

- Limit batched pin, unpin, and rollback workload publication to the target
  environment, keeping unrelated validation storage checks from blocking stable
  releases while preserving the complete Kargo pipeline configuration.

- Scope preview runtime discovery to its Argo CD Applications so previews sharing
  Helm labels cannot mix images, replicas, health, or endpoints. Skip components
  excluded from previews when aggregating their runtime status.

- Repair stuck ephemeral validation cleanup by keeping its composed manifest
  directory tracked and enabling empty-state pruning on its parent Application.
  Cleanup retries repair older dormant configurations before waiting for deletion.

- Apply the configured Kubernetes read budget to remote workload clients, avoiding
  default client throttling that prevents composed app status from refreshing.
- Show unknown runtime status after an incomplete initial app read, instead of
  reporting missing workloads or a dependency image as the app release.

- Refresh delivery diagnostics independently of workload reads so resolved Argo CD
  failures disappear even while runtime status is stale. Read composed component
  runtime status with bounded concurrency and reuse app lookups.

- Show saved app configuration, including preview pins and unpins, when runtime
  refreshes fail. Retain the previous runtime observation and mark it stale.

### Temporary data in release validation

- Allow explicit per-component temporary data policies only in ephemeral release
  validation, with validation-only chart values and rendered storage checks.
- Keep staging, production and persistent validation storage protection unchanged.
- Wait for stateful child Applications to disappear before reusing validation capacity.

### Background UI reads (beta)

- Serve dashboard, app, environment, history, configuration and cluster views
  from bounded background projections, with explicit cold/stale states.
- Refresh runtime views through authorized SSE notifications without replacing
  editor drafts; invalidate observations after writes and rebuild on restart.
- Reserve Kubernetes authorization capacity independently of background reads,
  grant StatefulSet/DaemonSet discovery permissions, and preserve native empty
  app/source-failure/deletion semantics through legacy compatibility reads.
- Add latency/recovery fixtures, a real Tilt rehearsal script, and
  [read-model operations](read-model.md).
  API consumers must handle cold-read `503`/`Retry-After` responses.

### Managed release validation

- Add preview-style managed release validation: reuse base cluster and configuration
  in a dedicated namespace, with independent secret overrides, validation hostnames,
  ephemeral workloads, and no separate environment or cluster registration.


### Optional ephemeral release validation

- Keep persistent validation as the default; opt into disposable validation workloads.
- Prepare and verify one release at a time, remove successful workloads through GitOps,
  and retain failed runs for one hour. Preserve verification history for promotion.
- Persist lifecycle progress and serialize workers; show idle/preparing/cleanup states.
- Keep persistent data outside ephemeral validation and reject declared stateful components.

### Optional separate release validation

- Select a persistent validation environment per app so new builds can be verified
  and promoted while staging remains pinned. Existing apps retain their ordered flow.
- Show resolved promotion sources and validate bindings, acceptance checks, and
  Application-name uniqueness before enabling. Resources remain running between releases.

See the [release validation guide](release-validation.md).

### Verified-release promotion

- Promote a previously verified release while staging remains pinned to a preview.
  New unverified builds require staging verification unless separate release validation is configured.
- Select releases in the UI or API, configure existing acceptance templates, and
  prepare first-deployment targets without automatically deploying a seed image.
- Use Kargo-compatible release/rollback names and shared duplicate protection.
- Wait for the live, acknowledged Kargo scheduler handoff before downstream
  auto-promotion; add ProjectConfig read permission to the chart.
- Distinguish applied promotions from ready deployments and refresh status while
  preserving configuration edits.

See the [workflow guide](verified-release-promotion.md),
[upgrade runbook](verified-release-upgrade.md), and
[validation limits](verified-release-e2e.md).

## Qualification record, 2026-12-19

Application revision `0e8baee` and chart changes through `8f25a11` were tested
locally. The candidate chart version was applied only to a temporary package.

| Check | Result |
| --- | --- |
| Go race suite, UI production build, Docker build and Helm deployment checks | Passed |
| [Read latency, periodic observation and restart](read-model.md#02-integration-rerun-2026-12-19) | Passed in process |
| Published 0.1.0 image and tagged chart to local candidate with Helm 3.17.1 and reused values | Passed from a healthy baseline after setup repairs |
| Namespace and organization data retention, controller restart | Passed |
| Helm rollback to 0.1.0, restore of two resources, restart and organization data comparison | Passed |

The isolated kind cluster had Argo CD Application and AppProject CRDs only.
The old chart conflicted with namespace creation and its pre-install hook needs
an existing service account. Hooks were skipped. An old-to-old Helm retry
removed the seeded organization ConfigMap. A further 0.1.0 upgrade recreated it
before backup. The candidate upgrade itself required no data repair.

**Open before release:** repeat with hooks, a configured GitOps repository,
Argo CD and Kargo controllers, a representative app and the published baseline.
Verify first production activation, failed verification rejection, pinned staging,
duplicate promotion, restart during validation and application rollback. Check
the [existing rehearsal limits](verified-release-e2e.md) and repeat live read
measurements. Review the generated release notes for duplicate assistant entries
after integration into main. No release decision is implied by the local checks.
