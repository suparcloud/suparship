# ADR 0010 — First-class Projects and independently deployed Services

Proposed for 0.2. Implementation awaits review. Supersedes the workload hierarchy of ADRs 0001 and 0002.
The verified production policy in ADR 0005 remains in force.

## Context

A shared Argo CD Application made Service membership part of every rollout.
Changing one source invalidated Kargo health for siblings. The archived
implementation also required empty charts to prevent early production traffic.

## Decision

The resource hierarchy is **Organization → Project → Service**. A Project
can exist with zero Services and zero Teams. It owns its environments,
configuration, secrets, delivery policy, release history and access grants.
A Team is an optional organization-level group of people. A Project can
grant different roles to multiple Teams, and a Team can work on multiple
Projects. For example, VoiceAI can administer Telephony and have read-only
access to Analytics. Removing its Telephony grant leaves Analytics untouched.

Each Service owns its chart, configuration and
deployment lifecycle. A standalone legacy App becomes a one-Service Project.
A composed App becomes a Project with one Service per former component.
Preserve the original coordinates for stable identity and compatibility.

Use one Argo CD Application per Service, environment and cluster. Chart and
values sources may coexist within that Service. Keep the environment-first
layout under the configured Git root, with values in
`envs/{environment}/{project}/{service}/values.yaml`. Use an organization-specific Git root when tenants share a repository.
Retain cluster
overrides, shared chart storage and existing release names and namespaces.
Platform resources and retained volumes have separate owners.

Use one Kargo Project per Project. Service and Project operations share a
serialized Git writer. Independent promotions select a Service. A Project
promotion updates the selected values and release snapshot in one commit.
Git atomicity does not guarantee simultaneous cluster rollout. Track the
revision of each changed Service independently of unrelated writes.
Creating a Service deploys to staging. Production requires approved, verified
Freight even for the first deployment. Create its production Application
only on promotion. Do not manufacture an approval or rewrite Kargo status.

## Rollout and reversal

1. Inventory v1 data and archived installations. Back up configuration, Git
   and persistent data. Reject ambiguous ownership before writing.
2. Persist versioned native Projects and Services with a repeatable import.
   Preserve effective Project permissions. Keep v1 endpoints at the boundary.
3. Render independent Applications. Compare resource identities and pins,
   freeze old writers, and transfer ownership without cascading deletion.
4. Enable Service and Project delivery, UI and CLI. Test both a fresh
   install and an upgrade, including initial production rejection.
5. Verify exact Git diffs, health and retained data before retiring old
   resources. On failure freeze writes and follow the reversal rules below. Never run both writers on the same path.

The cost is more Application objects and explicit release coordination.
The benefits are independent health, rollout and removal. Compatibility
must not require shared Applications in new Projects.

## Ownership, identity and authorization

The organization remains the tenant. Create, list, administer and archive
Projects directly within it. Organization administrators retain recovery
access. Allow direct user and IdP grants independently of Team grants.
Store each Project role binding by Project ID and principal type and ID.
Adding, changing or removing a binding requires access administration
rights and an audit record. Re-evaluate effective permissions on membership
changes and revoke cached access. Removing a Team removes only its grants.
A newly created Team with the same name inherits none of them.

A legacy Project is a source scope. Import its permissions into each
descendant Project without inventing a Team or choosing a primary owner.
Assign an immutable Project ID per source scope and App. Preserve existing
stable Service IDs where available, otherwise derive them from the original
scope, App and component (empty for standalone). New objects receive opaque
IDs. Retain a unique source alias table and tombstones. Names are unique
within their parent. Reject ambiguous legacy aliases, provisioned Kargo
names, case-folded paths and shortened Kubernetes names before writing.
Namespace Kargo and Argo identities by immutable IDs. Rename changes the
display name only. Project slugs are unique in the organization and Service
slugs within the Project. Resolve collisions explicitly before migration.
Team changes never move Git paths, rotate Project credentials, rename
namespaces, transfer workloads or change approval policy. Changing a Git
slug requires a separate migration with fenced writers and collision checks.

Copy the effective role matrix including wildcard roles, local Teams, IdP
groups, administrator permissions and denials. Do not infer a grant from
ownership. Old tokens retain expiry, verb and source scope, limited to the
original descendants. Reissue or revoke tokens that cannot be restricted.
Check every v1 and v2 operation against the resolved target, including
preview, secret reveal and assistant operations. Compare access before and
after import. Each Project has its own Argo CD AppProject permitting only registered repos and exact
cluster and namespace pairs. Use a separate platform owner for privileged
resources. Block cutover if the new AppProject would broaden access.

## Native storage and compatibility contract

Persist separately versioned Project, Service, target, Team and access binding
records with resource-version compare-and-swap. Store a migration receipt
with input versions, stable aliases, per-target progress and the active
writer generation. Switch authority only after validation. While importing,
the original generation is authoritative. After cutover v1 becomes a
projection over native records. Never fall back to stale data on read errors.

Inventory legacy project.yaml, App, AppEnvironment and Stack records plus
archived services.v1.json, mirrors, overlays, mappings, shadow generations,
ownership markers, tombstones, approvals and operations. Prefer validated
canonical records over matching mirrors and legacy-only records when no
canonical record exists. Contradictions block import. Preserve the resolved
variable and secret-reference precedence at every organization, environment,
legacy scope, stack, App, Service and cluster layer. Compare effective
renders, including pins and preview overrides, without printing secrets.
Keep a Stack as a compatibility batch and configuration scope across its
member Projects, including shared namespace, clone, preview and pin semantics.
Do not introduce a Stack or Component as a required Service parent.

Expose Project and nested Service resources under
`/api/v2/projects/{project}/services/{service}`, with stable
ID lookup and scoped slug resolution. Support Project previews, pins,
deployments and releases plus individual Service configuration, runtime,
logs, deployment, promotion, history and rollback. Preserve v1 App,
component and legacy Service DTOs and deep links through scoped adapters.
Use `/api/v2/projects` for the Project collection and
`/api/v2/projects/{project}/access` for role bindings. Preserve archived
v2 response shapes and `/projects/{project}/...` deep links on the same
routes. Reserve legacy aliases before allocating slugs. Resolve only unique
aliases, reauthorize the target and reject ambiguity with migration guidance.
Route unambiguous writes through the same authorization, review and writer
checks. Reject operations that would silently widen scope or lose fields
with a conflict and actionable migration guidance. Preserve old CLI commands.
Require native Project and Service commands and matching UI flows, including
change reviews, assistant drafts, secret controls and preview navigation.

Open Projects directly at `/projects/{project}`. Team filters are optional.
Offer `suparship project` and `suparship service` with Project selectors,
stable IDs and JSON output. No request requires an active Team.
Authorize before reading
ADR 0008 projections and re-read authoritative state for mutation. Drain
or explicitly cancel pending ADR 0009 reviews and preserve branch protections.

## Delivery and health

A Service Release is a content-addressed record of the Project and Service
IDs, image digest, chart digest and portable configuration digest. A Project
Release is the immutable composition of Service IDs and Service Release IDs.
Environment bindings and live observations are separate. Record desired,
synced, healthy and verified revisions for each Service and cluster.

Choose one Kargo Project per native Project and a Stage per Service and
destination. Each Application authorizes one Stage. Use a Git Warehouse
for immutable release Freight. A coordinated operation publishes once,
then each affected Stage observes its part of that same commit. Stage
steps must never each publish another Git commit. Retry failed observation
against the persisted operation. Show partial rollout until every target
has succeeded. Preserve existing aggregate Stages until explicit cutover.

The [kind comparison](../evidence/independent-kargo-delivery.md) showed
that aggregate Stage health tracked only the latest selection. Independent
Stages preserved sibling health with dedicated refs. A shared branch moved
the sibling revision and broke its exact Kargo check. Accept one additional
ref per Service and destination. Reclaim a ref only after retiring all
consumers and recording its last revision for rollback.

Compose the result against the exact destination baseline. Keep unselected
pins and exclude never-deployed siblings. Bind explicit approval to the
selection, candidate, base, result, generation, destination and expiry.
Require verified upstream Freight for each selected immutable Service Release
and its target inputs. A2 verified in A2/B2 can update A1/B1 to A2/B1 under
Service verification. This does not establish verification of A2/B1 as a
whole. For strict Projects require separate evidence for the complete
result including unchanged members. Validate that mix in isolation under
ADRs 0006–0007 or block. Never weaken existing verification on import.
Rollbacks require fresh approval against the current base. Stateful version
changes require explicit review and never imply restoring stored data.

The comparison used direct validation Stages and a test coordinator.
Production cutover still requires an end-to-end approved first deployment,
revocation, durable recovery and ownership-transfer tests.

Take a cross-process destination lease shared by Service, Project, review,
configuration and migration writers. Use a canonical destination branch
and one fast-forward tracking ref per Service and destination. All of the
Service's Git sources track that ref. Produce one commit containing the
snapshot, selected values and changed Application definitions. Atomically
advance the canonical ref and only affected Service refs to that commit,
checking every prior tip. Require atomic push support, protected refs and
one repository. Reject stale bases and partial publication. Record operation
identity and expected tree before pushing. After an interrupted push compare
parent, tree and all refs before resuming observation. Never replay a stale
write. Hold conflicting operations until reconciliation or explicit recovery.

Cluster overrides use `envs/{environment}/_clusters/{cluster}/{project}/{service}/values.yaml`.
Keep Application definitions under `_applications/{environment}/{cluster}/{project}/{service}.yaml`,
platform resources under `_infra/` and isolated previews under
`previews/{project}/{preview}/{service}/`. Store only secret references.
Pin chart content in the repository and verify its digest before rendering.

A platform-owned parent discovers Application definitions from the canonical
branch. Stage checks cover only the affected Applications for that operation,
with the exact published commit for all their Git sources. Build the target
list from the authorized selection under the lease. Verify every target
before accepting success. Do not mutate earlier Promotion status or add
health-only Promotions. Applying a Service ref must never activate a sibling.
Prove this behavior with real Kargo and Argo CD before adopting the design.

Use configured environment roles and ordering. Staging means the first
eligible validation destination. Block new deployment without one. Honor
holds, preview pins and archived production deployments. Existing direct
delivery stays under its previous owner until explicitly migrated. New
direct or stateful dependencies without verification stay out of production.
ADR 0010 replaces inactive production preparation in ADR 0005 only for new
production targets. Ephemeral validation remains separate. On first approved
promotion create the production Application definition, values and ref in
the same transaction. Wait for discovery, authorization, exact sync and
health before marking delivery successful. No placeholder chart is needed.

## Handoff, reversal and release gates

Freeze every old writer, drain pending operations, retain historical
evidence and invalidate outstanding approvals at generation change. Preserve
holds. Inventory rendered resources by cluster, group, kind, namespace and
name. Reject duplicate owners. Preserve release names, selectors, hooks,
service DNS, Secrets, PVC UIDs and namespaces. Separate platform objects,
pause parent generators and old sync, disable prune and cascading deletion, inspect owner references and
finalizers, and prevent namespace reclamation while any consumer remains.
Confirm the old controller has stopped reconciling before transferring
tracking ownership. Remove cascading finalizers only under the freeze. Compare pins and
live resources for each target before removing the old Application.
Migrate paths separately when a combined move cannot prove equivalence.

Before new writes, use a compensating commit limited to the migration diff
and restore old ownership and writer generation after draining new writers.
Never reset shared branches. After new writes, reverse-map the current state
and dry-run it against the old version. If mixed releases or new topology
cannot be represented, keep writers frozen and repair forward. Database
backups are for disaster recovery, not routine downgrade.

Test creating and deploying a Project without Teams, attaching two Teams
with different roles, revoking one grant, deleting and recreating a Team,
and removing the last Team. Verify permissions, unrelated grants and stable
Project URLs, Git refs, Argo and Kargo identities, credentials and workloads.

Release gates include fresh install, both upgrade paths, repeated import,
interrupted handoff and push recovery, token and RBAC equivalence, duplicate
names, retained volumes, independent CRUD and rollback, first production
denial and approval, single-commit Project release, unchanged sibling refs,
unrelated enrollment health, pinned staging, previews, v1 compatibility,
and a tested reversal or explicit refusal when reversal would lose data.
