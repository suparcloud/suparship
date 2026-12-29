# Independent Kargo delivery and atomic Git publication

The proof runs against the local `kind-suparship-dev` cluster using Kargo
v1.9.5 and Argo CD v2.13.0. It creates a uniquely named workload namespace,
Kargo Project and Argo CD AppProject. The Git HTTP server and repository are
also disposable; it uses the local cached Argo CD image and a small locally
compiled CGI adapter for Git's HTTP backend. No existing Project, Application,
Warehouse, Stage, registry image, or remote Git repository is modified.

Run from the repository root with `kubectl`, `git`, `jq`, Go, and the local
cluster available.

```sh
hack/dev/prove-independent-kargo.sh
```

The script cleans up its resources on exit. It emits the fixture identity,
commit IDs, changed paths, remote ref tips, exact observed Argo CD revisions,
Kargo Promotion results and Stage health. It does not require credentials to
an existing Git server.

## Experiment

Two Services have separate chart/values Applications. Both Git sources of
an Application track its dedicated Service ref. The fixture compares three
arrangements:

- Two independently authorized Kargo Stages, each controlling one Application.
- One aggregate Kargo Stage authorized to control two separate Applications.
- A control Application for Service B tracking the canonical branch, with its
  own Stage performing exact revision verification.

Each arrangement runs against the same Git commit history. A Git Warehouse
produces real Freight from each canonical commit. Promotions use the installed
Kargo `argocd-update` runner with `desiredRevision` for the Git repository.
Both chart and values revisions are checked against the published SHA, and
actual ConfigMap contents are checked in the isolated workload namespace.

The coordinator writes A2/B2 in one commit and atomically advances main and
both Service refs, checking prior tips. It then writes only A3 in one commit,
advancing main and Service A's ref while Service B's ref remains at A2/B2. A
stale expected-tip atomic push must fail without creating an additional ref.
Both the per-Service and aggregate Stage paths observe Git after publication;
neither makes a second Git commit.

## Live result

Fixture `delivery-proof-1797786179-12812` passed.

| Operation | Canonical SHA | Service A ref | Service B ref |
| --- | --- | --- | --- |
| Seed | `db8983019188e2cb79d8603d06f271e70ebfaf8d` | Seed | Seed |
| Project A2/B2 | `9be7a2251a7f107c56262d1e78b39ec891e76ecc` | Project | Project |
| Independent A3 | `09b0ba0c48f25f50127e40487177ad562ce85ebf` | Independent | Project |

The initial and project-wide Promotions in all four Stages succeeded and
Kargo recorded verification in each. The Project commit changed exactly
`envs/test/project/a/values.yaml` and `envs/test/project/b/values.yaml`.
The independent commit changed only the A values file. The attempted stale atomic
push was rejected with all refs unchanged and no rejected ref created.

After A3:

| Arrangement | Actual values | Both Argo source revisions | Kargo health |
| --- | --- | --- | --- |
| Service A Stage | a3 | Independent | Healthy, verified |
| Service B Stage | b2 | Project | Healthy, original verification |
| Aggregate Stage, selected A | a3 / b2 | Independent / Project | Healthy, latest Promotion verifies A |
| Shared-main B control | b2 | Independent | Unhealthy, expected Project SHA |

The aggregate Stage's latest registered health check referenced only A, with
both desired source revisions equal to the independent commit. Its healthy
status does not represent B's latest-operation evidence. The separate B
Stage retained its prior successful Promotion and exact-revision health.
The shared-main control was Argo Healthy/Synced but both sources had advanced
to the new commit; Kargo reported the exact expected-revision mismatch.

This confirms the independent Service-ref strategy and demonstrates that one
atomic Project commit can be followed by multiple separately authorized
Kargo Promotions. Both Stage topologies can reconcile selected Applications;
the per-Service Stages provide independently retained native status and
verification. Aggregate Stage history needs additional per-Service evidence.
Kargo's authorization remains one Stage per Application in the tested version.

## Limits

This is a delivery topology and Git transaction proof, not the production
release coordinator. The script performs the atomic Git transaction directly,
then submits Kargo Promotions; it does not exercise the coordinating API,
lease, approval validation, interrupted-push recovery, production upstream
verification, or first-production Application materialization. Each fixture
Stage is a direct validation destination. The chart renders ConfigMaps only;
PVC ownership, actual image rollout, multi-cluster fan-out, and a live legacy
migration require their own gates. The controller occasionally needed a
refresh after its ten-second post-sync health settling interval; the script
requests refresh on its own Stage and Application objects while polling.
