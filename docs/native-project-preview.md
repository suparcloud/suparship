# Native Project preview

The restarted branch exposes an authorized, read-only catalog over existing
Apps. The current deployment owner continues to handle changes. Staging
a migration does not enable native writers or change Argo CD ownership.

## Inspect a local installation

Build from the repository root and use an explicit Kubernetes context.

```sh
go build -o /tmp/suparship-preview ./cmd/suparship
/tmp/suparship-preview --context kind-suparship-dev project list demo
/tmp/suparship-preview --context kind-suparship-dev service get demo shipnotes api
/tmp/suparship-preview --context kind-suparship-dev project import demo
```

The import command above only plans the migration. To stage it, supply
`--stage-namespace` with a dedicated restricted namespace. Staged records
can contain configuration and access information. Limit ConfigMap reads
to migration administrators. Compare the inventory, aliases and access
bindings against the source. Repeating an identical plan preserves existing
records. A conflict requires reviewing changed inputs before proceeding.

The API exposes `GET /api/v2/projects`, individual Projects, nested
`services` collections and individual Services. Use stable IDs for links.
Source scope permissions still apply. A legacy client can continue to use
the original App routes.

## Delivery validation

Run `go test ./internal/product ./internal/gitops` for composition,
approval, evidence, ref publication and manifest tests. See the
[isolated kind comparison](evidence/independent-kargo-delivery.md) for
the exact boundaries of the controller proof.

The delivery library checks a reviewed tree and exact Service selection.
Before production use, connect it to the authenticated operation coordinator,
durable leases, trusted renderer and Kargo observation and recovery loops.
The preview does not offer live native deployment commands. Do not replace
an archived release runner or hand off a live Application on the strength
of the catalog or disposable proof alone. Follow the
[handoff and reversal gates](adr/0010-independent-services.md#handoff-reversal-and-release-gates).

See the [BiglySales transition plan](project-services-transition.md) for coexistence, adoption and rollback gates.
