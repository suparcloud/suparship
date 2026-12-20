# ADR 0010 — Team, Project and independently deployed Services

Accepted for 0.2. Supersedes the workload hierarchy of ADRs 0001 and 0002.
The verified production policy in ADR 0005 remains in force.

## Context

A shared Argo CD Application made Service membership part of every rollout.
Changing one source invalidated Kargo health for siblings. The archived
implementation also required empty charts to prevent early production traffic.

## Decision

A Team owns access and an Argo CD AppProject. A Project belongs to a Team
and coordinates releases. Each Service owns its chart, configuration and
deployment lifecycle. A standalone legacy App becomes a one-Service Project.
A composed App becomes a Project with one Service per former component.
Preserve the original coordinates for stable identity and compatibility.

Use one Argo CD Application per Service, environment and cluster. Chart and
values sources may coexist within that Service. Keep the environment-first
layout under the configured Git root, with values in
`envs/{environment}/{team}/{project}/{service}/values.yaml`. Retain cluster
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
   Authorize against the owning Team. Keep v1 endpoints at the boundary.
3. Render independent Applications. Compare resource identities and pins,
   freeze old writers, and transfer ownership without cascading deletion.
4. Enable Service and Project delivery, UI and CLI. Test both a fresh
   install and an upgrade, including initial production rejection.
5. Verify exact Git diffs, health and retained data before retiring old
   resources. On failure freeze writes, restore Git refs and prior owners,
   then restore the earlier binary. Never run both writers on the same path.

The cost is more Application objects and explicit release coordination.
The benefits are independent health, rollout and removal. Compatibility
must not require shared Applications in new Projects.
