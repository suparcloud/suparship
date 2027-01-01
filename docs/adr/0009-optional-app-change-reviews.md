# ADR-0009: Optional app/environment change reviews

Status: Proposed (implemented behind an opt-in configuration)

## Context

Suparship stores desired app configuration in Kubernetes and publishes it to GitOps. A PR workflow must keep proposals out of active state until merge, evaluate peer access consistently across UI and GitHub, and prevent a later republish from reverting the approved configuration.

## Decision

Start with one existing app/environment and an explicit mapping to one values file and Argo Application. Support replica and CPU/memory overrides only. Keep the existing direct-edit path available. GitHub PRs are the deployment boundary; one required custom approval check combines human UI/native GitHub reviews with Suparship edit and platform repository write permissions.

Patch the already-published values tree at an immutable base rather than invoking the broad publisher, whose current generation path includes infrastructure, secrets and other environments. Validate actual base/proposed manifests through ArgoCD: only workload tuning may change. The existing publisher remains the direct-edit path. This deliberately avoids duplicating the full template renderer, while making unsupported chart mappings fail closed.

Keep pending requests separate in bounded, versioned ConfigMaps. For this bounded first release, persist redacted diffs there too, instead of introducing a new artifact storage service; reject oversized comparisons. Verified GitHub identity linking uses a one-time authenticated user token, not a username/email match or stored user credential. GitHub App installation credentials perform repository operations.

Include a durable marker in each merged PR. The publisher reconciles that marker into app state before generation and checks reviewed fields against current state before pushing. Add optimistic concurrency to app writes. Marker reconciliation continues to protect against lost webhooks and restarts.

## Consequences

- UI approval and GitHub approval satisfy the same custom check. Native required GitHub reviews remain an additional independent gate if configured.
- Author edits replace the proposal and invalidate approval; arbitrary external Git changes are not imported into app state.
- Scope configuration is operator-managed, off by default, and restricted to supported chart/source layouts. Core edit authority remains project_admin; no new app-level role model is introduced.
- Existing GitOps/Kargo direct writers require explicit branch protection bypass; ordinary reviewers do not.
- Repository transactions may block on a conflicted scope. Safe decommissioning requires draining review requests and removing the scope deliberately.
- Permission changes and live cluster drift remain eventually observed across systems. An installation acceptance test and operational outage procedure are required before enabling a production scope.

## Migration

Existing deployments are unchanged while the feature is disabled. Enable one scope using [the setup guide](../change-reviews.md). Keep reconciliation enabled until outstanding merges converge when disabling. The original [implementation plan](../optional-change-reviews-plan.md) records the broader progression toward required policies and additional operation types.

## Follow-up: full app values

The initial replica/resource allowlist is superseded. Values-editor reviews submit complete before/after override objects, including arrays, nulls and deletions. Isolated normal publication rendering computes the Git delta so removed overrides restore inherited values. Structured Argo manifests allow arbitrary resource changes while redacting sensitive fields. Legacy patch requests remain compatible; the one-app/environment scope and optional direct-save path remain.
