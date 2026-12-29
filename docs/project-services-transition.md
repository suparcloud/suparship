# BiglySales transition to Projects and Services

Proposed rollout based on deployed source `23f90da` and develop `f8d1161`. This is a plan, not a live inventory. No tenant records or credentials were inspected. [ADR 0010](adr/0010-independent-services.md) is proposed. Confirm the mapping with project owners before enabling writes.

## Decide the boundary first

Use the mapping already implemented by the [import planner](../internal/product/import.go). A legacy Project is a source scope for permissions, aliases and inherited settings. Each App becomes a native Project. A composed App yields one Service per component. A standalone App yields a single Service. Keep stable IDs and a reversible lookup by organization, legacy project, app and component. Preserve existing service IDs when available.

For example, legacy project `voiceai`, app `voiceai-lk-sh`, component `web` becomes Project `voiceai-lk-sh`, Service `web`. If another app shares the legacy project, it gets a separate Project. Do not pool their secrets. Keeping one Project per old project would require an alternative design for app-private configuration, role grants, names, shared endpoints and release groups. Treat consolidation as a later explicit operation.

## Deliver in order

1. **Baseline and organization UI.** Test upgrading a sanitized copy of the deployed version to develop with existing workflows. Ship grouped settings navigation, search and drawers on current APIs. Verify old deep links, permissions and identical request payloads. Keep ordering, secret backend, routing and GitOps defaults unchanged. Separate new Project grants, service configuration scopes, template edit enforcement, release policy and integration ownership into API changes. A mockup control is not evidence of server support.
2. **Workspace navigation.** Deploy the v2 project catalog with the UI. Use Projects and Services for all navigation. Preserve existing authorization and deployment ownership. Test bookmarks and scopes with multiple projects under one login.
3. **Inventory and shadow import.** Follow the [preview guide](native-project-preview.md) using the intended context. Start with `suparship project import <legacy-scope>` without staging. Review all descendants and shared dependencies. Stage only into an isolated restricted namespace after review. Reconcile source versions until cutover. Staging is not a writer switch. Produce a redacted report per app, service, environment and cluster with source revisions, aliases, access differences, unresolved references, resource differences and blockers. Re-running unchanged input must produce the same IDs and zero writes to live targets.
4. **Native writes for new projects first.** Implement durable writer leases, generation checks, operation receipts, idempotent recovery, authorization and approval enforcement before enabling native mutations. Exercise the unified UI and APIs with disposable projects, then a new low-risk internal project. Verify independent service releases and selected project releases against the installed Argo CD and Kargo versions. The [controller proof](evidence/independent-kargo-delivery.md) alone is insufficient.
5. **Adopt existing apps in waves.** Rehearse one stateless standalone app, then a composed app with multiple clusters, then stateful, shared-stack and direct workloads after dedicated proofs. Group coupled apps if they share a writer or resource that cannot be isolated. Rehearse staging in a sandbox before production. Transfer a whole app and its targets together unless independent target fencing has been proved. Unmigrated apps remain fully operational.
6. **Retire compatibility deliberately.** Audit legacy usage by route, CLI, bot and principal. Remove legacy writers only after every receipt is verified, callers have migrated and rollback windows have closed. Retain alias redirects, release provenance and audit history. Require separate approval for old Git paths, secret items and controller cleanup.

## Inventory and acceptance checks

| Area | Preserve and verify |
| --- | --- |
| Configuration | Inventory project.yaml, App, AppEnvironment, Stack and any archived service records. Reconcile contradictory sources before import. Preserve variable precedence, explicit false/zero/empty values, deletions, references and inherited defaults. Test reveal and edit permissions separately. |
| Templates | Pin source identity, chart digest, revision, form schema, mirrors and managed image paths. Move component override deltas to Service layers. Keep environment, cluster, preview and validation deltas distinct. Compare rendered manifests for every target. Never flatten effective YAML into overrides. Preserve YAML-only templates. |
| Runtime identity | Compare cluster IDs, active/all/subset targeting, namespace, Helm release, resource names, selectors, DNS/TLS, routes, ServiceAccounts, ConfigMaps, Secret names, PVC UIDs and retention. Block unexpected replacement, pruning or widened access. Assign each shared object exactly one owner. |
| GitOps and delivery | Map repository, branch, paths, tracking IDs, AppProjects, Applications, Kargo Projects, Warehouses, Stages, image rules, checks, pins, suspensions and promotion policy. Record current image digests and rollback revisions per target. Preserve historical evidence as legacy history. Require fresh verification where provenance cannot be established. |
| Access and automation | Compare effective allow and deny results for admins, users, teams, IdP groups, tokens and bots. Preserve token limits and expiry. Reissue credentials that cannot be scoped. Test CI image events, webhooks, Slack, GitHub comments, assistant drafts, review links and audit attribution. |
| Shared workflows | Keep stack membership, namespace sharing, preview cloning, TTL, pins and validation lifecycle. Drain or explicitly cancel open reviews and in-flight operations. Preserve logs, metrics, events and deployment history links through aliases. |

## 1Password and External Secrets

Prefer adopting existing references. The [deployed naming logic](../internal/secrets/naming.go) qualifies app items with the legacy project. Inventory actual global, environment, cluster and validation items, including older unqualified names. Check the [ESO publisher](../internal/gitops/eso_publisher.go), vault and item identities, fields, provider access, target Secret names and consumers. Preserve shared/platform items at their original scopes. Keep component-private references private. Never copy an app secret to a broader legacy project.

Implement a stable binding from the new Project ID to the original items for reads, writes, rotation and ESO rendering. Reuse the existing synchronized Secret where required. If identity or isolation requires a physical move, freeze edits and rotation briefly, copy only approved fields through a restricted backend worker, verify field coverage and equality in memory, switch references and verify ESO readiness plus a workload smoke test on every cluster. Retain the prior binding for reversal. Reconcile later rotations before reverting. Keep plaintext and value hashes out of Git, plans, receipts and logs.

## Cutover and reversal gates

- Record source versions, Git tips, controller state, secret reference versions, backups and writer generation. Drain jobs, promotions, previews and pending reviews. Fence UI, API, CLI, assistant, webhook, background reconciliation and direct Git writers. Recheck the source snapshot under the lease. Abort on drift.
- Suspend old reconciliation and pruning before handing off resources. Rehearse non-cascading Application adoption in isolation. Verify tracking and ownership for each Service, environment and cluster before enabling sync. Block any unplanned deletion, recreated volume or simultaneous controller ownership.
- Switch authority using a durable generation change. Legacy reads now project native state. Route representable legacy writes through the same native command, review and authorization path. Reject ambiguous or lossy writes with a conflict and a destination link. Prevent stale workers from committing. Never dual-write.
- Verify login, effective configuration, routes, data, health and revision on every target. Promote one Service without moving siblings, then a selected group in one Git commit. Preserve target overrides. Exercise partial failure, retry, approval invalidation, rollback and operator recovery after an interrupted push.
- Before native writes, reverse adoption under the lease and restore the verified old owner. After writes, fence native commands, reconcile Git, configuration, secrets and runtime changes and prove a lossless reverse projection before restoring legacy ownership. If impossible, stay fenced and repair forward.

## Phase 0 and 1 implementation checkpoint

Projects and Services are the only browser interface. The workspace requires `GET /api/v2/projects`. A catalog failure shows a retry option. Old app and service bookmarks resolve through the authorized catalog. Ambiguous links and retired stack URLs open Projects. This change does not transfer deployment ownership.

### Create a service

Open **Projects → New project** or select an existing project. Choose **Add first service** in an empty project or **Add service** in an existing one. Search templates by name or category. You can also start in **Templates** and choose a target project.

For a first service, enter the service name, check environments and clusters, then select **Create Service**. A single successful creation opens the service. For an additional service, enter a unique name and press Enter or choose **Configure Service**. Review the draft and deployment targets before saving. Changing the template at the naming step keeps the name.

### Service values and Kargo promotions

New workspace projects store values at `envs/<environment>/<project>/services/<service>/values.yaml`. Multiple cluster targets add `_clusters/<cluster>/` after the environment. The project records this choice at creation so a delayed first publish uses the same paths. Argo CD discovery files retain the source scope and application identity.

Existing deployments keep their current paths until an organization admin reviews the move. For example, open **crm-v2 → Settings → Project migration → Migrate to project**. Keep the target name `crm-v2`. Review all branches and blockers before selecting **Confirm migration**. The move changes `envs/staging/crm-v2/crm-v2/components/web/values.yaml` to `envs/staging/crm-v2/services/web/values.yaml` and updates references, including Kargo Stages for environments awaiting first promotion. Already separate Applications retain their names. Check Argo CD health and the deployed image before adding another service.

If a managed values file differs from its recorded Git blob, the publisher checks the previously inventoried Kargo Stage. It accepts changes confined to that file's declared image tag keys when the new render retains the promoted tags. This verifies the change by content and path. It cannot identify the author of a tag-only change. Other value edits, missing ownership headers and unverifiable history block the publish. A shallow cache can fetch up to 64 additional commits to recover the recorded blob. Review the Git diff and reconcile unexpected edits before retrying.

For a read-only baseline, build the transition CLI and choose an explicit context with permission to read the source scope. The loader reads existing credential metadata and configuration, so restrict access to the process and the resulting report. Begin with a sanitized rehearsal cluster.

```sh
go build -o /tmp/suparship-transition ./cmd/suparship
/tmp/suparship-transition --context kind-suparship-dev project import demo --inventory
```

Run once per legacy scope. The flag is mutually exclusive with staging. Keep source aliases, stable IDs, delivery mode, service state, environment order, override counts and access counts for comparison. Target clusters are the stored selection. Null or empty inherits environment policy, a single asterisk follows all clusters, and named entries select a subset. Secret counts cover explicit configuration references only. No 1Password item contents, resolved secrets, values or membership lists are included. Import validation failures must be resolved before a report is available.

Before rollout, compare against an authorized snapshot of the deployed source. Reconcile aliases and access, check effective renders and live cluster coverage, and test backend rotation and recovery in isolation. These checks remain separate from this inventory. No migration or ownership transfer occurs during preview.

Regression checks use synthetic fixtures.

```sh
go test ./internal/product ./internal/gitops ./cmd/suparship
(cd ui && npm run build && npx playwright test --workers=4)
```

### Phase 1 organization settings

As an organization admin, select **Platform → Organization**. Search by setting or keyword. Existing settings bookmarks still work.

Under **Variables & secrets**, choose Organization, Environment, Cluster or Cluster + environment. The scope path shows precedence from left to right. Cluster defaults apply across environments and support variables only. Choose a cluster and environment together for scoped secrets. Shared secret values remain write-only. Reverting a local override exposes the inherited entry again. If a backend fails, retry or use the available individual editor.

This UI rollout leaves app and component ownership, vault items and GitOps paths in place.

### Phase 1 template builder

As an organization admin, open **Templates → New template** to inspect a Helm archive or open a catalog card to edit an existing template. External sources link to their synced templates.

**Apply to draft** stages a section in memory for this signed-in user. Applied changes survive in-app navigation. Reloading or signing out clears drafts. Review the YAML before publishing. Versions lists chart versions available from the registry. A metadata edit does not create a chart version.

New archives support a form trial and template defaults before import. Full effective chart values and separate cluster overrides require registration. For existing templates, publication checks the current template and any edited overlay against their starting values. These checks cannot prevent concurrent writes after the read. Metadata and platform values are separate requests. If only the second request fails, retry the remaining overrides from Review. Availability and deletion continue to act directly on published templates.

### Shipnotes release verification on Kind

The workspace and the `project-release` CLI share the runner's approval,
operation binding and Kargo callback contract. The separate `project delivery`
commands validate transition evidence. They do not submit runner operations.

#### Enabling an enrolled project

Use the same Suparship image for the server and runner. Existing enrollment
must provide a reviewed migration ConfigMap, Git ownership markers,
environment branches, a release branch, a Warehouse and Stages with
the HTTPS publication callback followed by an Argo CD check for every
target. Preserve the existing Git credentials, CA, TLS and token mounts.

Set these server environment variables for the local Shipnotes fixture.

```sh
SUPARSHIP_RELEASE_PROJECTS=shipnotes
SUPARSHIP_RELEASE_REPOSITORY=http://gitea-http.gitea.svc.cluster.local:3000/gitops/gitops.git
SUPARSHIP_RELEASE_NAMESPACE=suparship-system
```

The first setting is a comma-separated list of enrolled project IDs.
The server matches the migration record to the source project and app.
The server and runner need access to the same Git remote. The server
updates `suparship-release-approvals` using its resource version, so the
runner must mount that ConfigMap as a directory with live updates.
Start the runner with the existing credentials and enable reconciliation.

```sh
suparship project-release runner --auto-submit \
  --tls-cert=/etc/suparship/runner/tls.crt \
  --tls-key=/etc/suparship/runner/tls.key \
  --token-file=/etc/suparship/runner/token \
  --approvals=/etc/suparship/approvals
```

#### Review and delivery

Open Deployments in the project or service workspace. Project admins can
review the exact image tag and digest for a single service. The server keeps
the most recent review per project for ten minutes in the shared
`suparship-release-approvals` ConfigMap. Choose **Resume review** after
reloading or switching replicas. Closing the review leaves it pending.
A new review supersedes the previous one. Expired entries are ignored
and overwritten on the next review.

Browser login sessions still live in each server process. Use session
affinity for browser traffic across replicas and sign in again after a
restart. A fresh authenticated session can resume the same review.

An organization admin approves the reviewed ID. The server revalidates
the release and claims the review using the ConfigMap resource version.
If the server stops during approval, wait up to one minute for the claim
to expire before refreshing. The runner ignores `.pending` keys. A single
update replaces the pending review with an executable approval, so the
same review cannot be approved again. The approval expires after
15 minutes. ConfigMap projection and discovery can take more than a minute.

The runner discovers the exact Git commit and creates a single Promotion
per operation. It requests a Warehouse refresh for undiscovered commits
and a Stage health check after the sync cooldown. A successful Promotion
alone does not establish readiness. The downstream release must match the
verified upstream composition and all cluster checks. For rollback, select
a previously deployed tag and digest from the destination's recent history
(up to 100 commits) in staging, then approve that verified release downstream.

Use the operation ID shown in the workspace to inspect the live binding.

```sh
suparship --context kind-suparship-dev project-release status shipnotes "$operation"
```

For operator-managed approvals, `project-release prepare` previews a
selection and `--record` writes its manifest. Use `project-release submit`
with the same trusted approval directory mounted by the runner. Automatic
submission is opt-in per approval. Unenrolled workspaces retain
their existing deployment controls.

The staging Stage must track both demo-shipnotes-staging-cluster and
demo-shipnotes-shipnotes-east. Its AnalysisRun checks the original
cluster. Before approving production, run the read-only check below with
the exact candidate Freight, staging branch commit and API digest.
After promotion, repeat with the production branch commit. The check
also calls the notes endpoint on each cluster and expects the demo's
2/3 staging replica counts and 2 production replicas.

```sh
hack/dev/verify-shipnotes-release.sh staging "$freight" "$staging_commit" "$api_digest"
hack/dev/verify-shipnotes-release.sh prod "$freight" "$prod_commit" "$api_digest"
```

The local exercise promoted API-only Freight
`3da84bd6643a7ce6652ebf4e696cc3a59491ca07` and restored the baseline with
`7d9daa6ba6911a98cb5c77d1b0ba4b5d4a7b9355`. A temporary six-pod quota
prevented east from adding a surge pod during staging rollback.
Kargo rejected a server-side dry run of the production Promotion until
the staging Freight was verified. The quota was removed before the
successful rollback. Both environments retained their own configuration.

Runner Promotion names sort after prior configuration checks. Configuration
edits request an Argo-only check using the existing Freight and the exact
new deployment commit. A failed check leaves the Git push intact. Review
the deployed revision and Kargo status before approving the next release.
