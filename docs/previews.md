# Previews

A **preview** is a temporary deployment for a pull request or branch.
It gets a namespace such as `voiceai-api-preview-pr-42` and runs outside
the staging → prod promotion chain. Delete the preview when the PR closes.

The preview API returns an ordered `urls` array for exposed routes. A
single-chart app uses `{previewName}.{app}.preview.{baseDomain}`. In a
composed app, each exposed service enabled for previews gets its own host
when the chart uses `((platform.routingHost))`. For example, the Shipnotes
frontend for PR 42 uses `pr-42.shipnotes-frontend.preview.localhost`.
Services appear in name order. A preview without an exposed service returns
an empty array. Check the Ingress rules if your chart sets a custom domain.

**Namespace pattern.** The preview namespace is configurable per project in
**Project → Settings → Namespace patterns → Preview namespace**, or via
`PUT /api/v1/projects/{project}/naming` (`previewNamespacePattern`). Tokens:
`{project}`, `{app}`, `{name}` (the preview name). Blank uses the default
`{project}-{app}-preview-{name}`.

**Shared preview namespace.** Omit `{name}` from the pattern (e.g.
`{project}-previews`) to put **every preview of the project in one namespace**.
suparship then suffixes its own platform resources per preview — the env
ConfigMap becomes `{app}-{name}-config` and the ExternalSecret/Secret
`{app}-{name}-secrets`, and the `((platform.configMapName))` / `((platform.secretName))`
tokens resolve to those suffixed names automatically. **Workload** resources are
the chart's responsibility: include `((platform.previewName))` (the PR id, e.g.
`pr-42`) in the chart's name, typically in `fullnameOverride`:

```yaml
# preview overrides for a shared-namespace project
fullnameOverride: "((platform.project))-((platform.app))-((platform.previewName))"
```

Without this, two previews of the same app would collide in the shared namespace.

Each preview inherits its base environment’s cluster, configuration and secrets.
Set reusable preview defaults per service and base environment, then override
individual values or variables for a particular PR when needed.

## Preview storage

Configure [empty volumes, isolated directories or shared network storage](preview-storage.md) once in the PVC service’s settings. Storage selection is fixed for each new preview lease.

## Opting in

Project administrators can change **Configure Service → Settings → Enable previews for this service**.
Web services and workers default to enabled. Jobs, cron jobs and stateful services default to disabled.
A standalone chart has one service. The project offers creation when at least one service is eligible.
The selection controls new deployments. Existing environments keep their leases and can still be removed.

A project previously disabled with the legacy `previewsEnabled` flag stays disabled until an administrator
enables a service. The first opt-in keeps every sibling disabled. The service catalog reports the effective
`previewEnabled` value. To change one service, POST `{"enabled":true}` or `{"enabled":false}` to
`/api/v2/projects/{projectID}/services/{serviceID}/preview-settings`. No stable release is published.

## Base environment

Every preview clones exactly one stable env:

- **Default:** the project's first stable env by promotion order (conventionally
  `staging`).
- **Opt-in:** pass `baseEnv: "prod"` (or any stable env name) to base a preview
  on a different env — for the rare prod-shaped preview. In the UI this is the
  **Base env** dropdown on the create form.

The preview inherits the base env's **active cluster**, its merged **env vars**,
and its **secrets** — exactly what the base env itself resolves.

## Overlays (values, env vars, secrets)

For Helm values and plain-text variables, later layers win. Helm maps merge
recursively, lists replace inherited lists, and variables override by name.
Explicit PR image tags and managed storage bindings still apply after Helm overrides.

| Layer | Where it's stored |
|-------|-------------------|
| Template preview values | the template's `previewDefaultValues` (template.yaml ⊕ the org template override's) — the template's generic preview shape (one replica, smaller resources). Sits **below** the app's own values so a preview still looks like the env it clones |
| Base env | the stable env's own values (app values ⊕ per-env / per-component overrides) / `<app>-config` ConfigMap / `<app>-env-<baseEnv>` vault item |
| Preview band (all previews) | `EnvironmentDefaults["preview"]` (values + env vars) and the `<app>-env-preview` item **inside the base env vault** |
| Service preview defaults | The service’s `previewOverrides[baseEnv]` for previews cloned from that stable environment |
| Per-PR (one preview) | The lease’s `overrides[service]` and the `<app>-env-preview-pr-<name>` item inside the base env vault (read if present) |

**No per-preview vault is ever created.** Preview secrets are extra *items*
inside the base env's existing vault and are read through its existing
ClusterSecretStore — the same pattern cluster overrides use. This scales to N
open PRs with zero new vaults or stores. The non-secret ConfigMap mirrors the
same layering.

Charts can also branch on the platform token **`((platform.envType))`** (which is
`"preview"` in a preview) for anything that must differ structurally.

### Configuring the overlays in the UI

Select the base environment, then open **Configure Service → Settings →
Preview overrides**. Saving republishes matching active previews and sets
defaults for future previews. For the web chart, this example disables ALB
and uses the preview hostname for the internal HTTPRoute. Check that the
gateway accepts routes from the preview namespace and that DNS points to it.

```yaml
albIngress:
  enabled: false
routes:
  - name: internal
    host: "((platform.routingHost))"
    gateway:
      create: false
      name: envoy-internal
      namespace: envoy-gateway-system
      sectionName: https
    tls:
      enabled: false
```

The shared Gateway owns TLS. Configure its name, namespace and HTTPS listener
in the cluster routing profile to omit the gateway block. For public routes,
use `external` and `envoy-external` and restrict paths as appropriate. With
a cluster base domain for the selected tier, an attached route using the
routing host token gets one DNS label such as `pr-42-demo-web` under that
domain, suitable for the listener’s wildcard certificate.

In the separate variables field, use a YAML mapping such as `LOG_LEVEL: "debug"`.
Keep secrets in the vault. For a single PR, open **Previews → Create preview**
or **Redeploy → Overrides for this preview only**. Clear fields to inherit again.
Project administrators can edit overrides. Developers can redeploy using saved settings.

### Configuring the overlays via the API

PATCH the app with `{"previewOverride":{"service":"web","baseEnv":"staging","override":{"values":{"albIngress":{"enabled":false}},"vars":{"LOG_LEVEL":"debug"}}}}`.
An empty override clears that service’s defaults for the base environment.
When creating or redeploying a project preview, include `"overrides":{"web":{"vars":{"LOG_LEVEL":"trace"}}}`
to replace the lease override map. Omit the field to preserve it or send
`"overrides":{}` to clear it.

- Preview secrets band:
  `POST /api/v1/projects/{project}/apps/{app}/secrets/env/{baseEnv}/preview`
- Preview env-var band (writes `EnvironmentDefaults["preview"]`):
  `PUT  /api/v1/projects/{project}/apps/{app}/envs/preview/envconfig`
- Per-PR secret items (`<app>-env-preview-pr-<name>`) are written out-of-band
  (e.g. by CI) into the base env vault and are picked up automatically.

## Launching a preview

### From the UI

Open **Projects → your project → Previews → Create preview** → enter a preview name (e.g.
`pr-42`), optionally pick a **Base env** and an **Image tag** (leave the tag
blank to inherit the base env's image) → **Create**. The preview appears under
the project's **Previews** tab and on the global **Previews** (`/previews`) page.

### From the API

Use the stable project ID from the project page URL or the `id` returned by
`GET /api/v2/projects`. A viewer can list previews with
`GET /api/v2/projects/{projectId}/previews`. Creating, updating and deleting
require developer access. The server resolves the project and selects the
workspace automatically.

```http
POST /api/v2/projects/{projectId}/previews
Content-Type: application/json

{ "name": "pr-42" }                              # clone staging, inherit its image
{ "name": "pr-42", "baseEnv": "prod" }           # opt-in: base on prod
{ "name": "pr-42", "imageTag": "sha-abc1234" }   # deploy a specific image tag
```

**`imageTag`** overrides the tag for every **CD-bound** image — each binding's
`tagKey` in the app's (or, composed, each component's) values (omit it to
inherit the base env's image). Create is an **upsert**: re-POSTing an existing
preview re-publishes it with the new tag — `201` on first create, `200` on
update — so CI can push a fresh image and re-point the preview on every commit.

**Everything else pins via `((platform.imageTag))`.** `imageTag` only reaches
the bound tag keys. Any other image in the values — a sidecar, an init
container, or a chart with no binding at all — would otherwise fall back to
its chart default (often `:latest`) and fail to pull in a preview. Pin it with
the **`((platform.imageTag))`** token in the app's values, its preview
overrides, or the template's `previewDefaultValues` (the dev seeder sets the
`web` template's org override to `image: {tag: ((platform.imageTag))}` for
exactly this). The token is always resolved: the per-PR tag in previews, `""`
in stable envs (where CD owns the tag and the chart default applies):

```yaml
sidecar:
  image:
    repository: acr.io/org/app   # already correct in your values
    tag: ((platform.imageTag))   # tracks the same build as the main container
```

> **Token syntax.** Platform tokens use the `(( ))` delimiter —
> `((platform.*))` and `((vars.*))`. Unlike the older `[[ ]]` form, `(( ))` is
> YAML-safe: `tag: ((platform.imageTag))` parses as a plain string, so it no
> longer needs quoting. The legacy `[[ ]]` delimiter still resolves (quote it in
> YAML), but new values should use `(( ))`.

Tear down with:

```http
DELETE /api/v2/projects/{projectId}/previews/pr-42
```

Preview names are sanitised to a DNS label; raw inputs like `feature/my-branch`
or `PR-42` are accepted and normalised.

### Shared preview leases

A project preview has one namespace assignment, owner and expiration time for all selected services. From **Project → Previews**, choose eligible services and set the duration in whole hours. Opening **Previews** from a service filters the same records and preselects that service. Extending or deleting affects the entire preview.

Organization administrators can edit **Preview leases** alongside deployment notification settings. New previews default to 8 hours with at most 168 hours remaining. Policy changes affect new leases and extensions. Redeployments keep the original expiry. An extension adds time to the existing expiry and cannot revive an expired preview.

Send a Developer-authorized POST to `/api/v2/projects/{projectID}/previews` with a body such as

```json
{"name":"pr-42","pullRequest":42,"services":["api","worker"],"imageTag":"abc123","duration":"96h"}
```

Omitting services on creation selects all eligible services. Subsequent requests preserve membership. Change the selection by deleting and recreating the preview. To renew, POST `{"duration":"24h"}` to `/api/v2/projects/{projectID}/previews/pr-42/extend`. An empty object uses the organization default. The app-scoped v1 endpoints support the same fields and extension suffix.

The preview card shows elapsed time from the request through GitOps publication, Argo CD sync and workload readiness. Polling can delay observations. Redeploying starts a new deployment timer and preserves the original preview creation time. GitHub and Slack show timing snapshots. When success alerts are enabled, Slack announces readiness once per deployment attempt. With Slack enabled, removal gets a separate channel post even when success alerts are off.

For a linked PR, SuparShip updates one status comment throughout the preview’s lifetime. Removal leaves the deployment comment intact and posts a separate summary with the preview lifetime and cleanup request duration. Cleanup timing ends when SuparShip finishes GitOps and lease removal, before Argo CD necessarily finishes pruning.

The server checks leases every minute. Within the final hour it queues a GitHub reminder for linked PRs and a Slack warning when enabled. A renewal schedules another warning for the new deadline. At expiry the server requests GitOps removal and retries failed cleanup. Argo CD pruning is asynchronous. The preview disappearing from SuparShip does not confirm that all cluster resources have terminated.

Existing unleased previews keep their behavior until explicitly republished with a duration or service selection. Legacy stack batch previews remain separate from project leases.

### Trigger a project preview from CI

Use the [copy-ready GitHub Actions, GitLab CI and Gitea Actions workflows](../examples/previews/README.md) for on-demand previews. The following example shows automatic GitHub deployment instead.


Open **Projects → your project → Previews → Trigger a project preview from CI**
for the exact URL. Enable previews in Configure Service → Settings first. One request
covers all services enabled for preview in the project.

- Set `SUPARSHIP_URL` to the server origin without a trailing slash or API suffix.
- Set `SUPARSHIP_PROJECT_ID` to the full `project-…` ID from the displayed URL.
- Store a [developer token](api-tokens.md) for the scope shown in the Previews
  tab as the `SUPARSHIP_TOKEN` secret. Only expose it to trusted workflows.
- A 409 can indicate a stable environment name collision or a migration or
  publication in progress. Check the error before retrying.
- Use the same PR number on every push. Set `IMAGE_TAG` to the exact tag
  pushed by the build. Omit `imageTag` to use the base image on creation.
  To change the base environment, delete the preview and recreate it.

Create a preview on PR open/update and delete it on close. See
[`examples/preview-from-pr.yml`](../examples/preview-from-pr.yml) for a GitHub
Actions workflow. Both GitHub templates send `Prefer: respond-async` on writes.
For custom CI, use that header or append `?async=1`. On HTTP 202, poll the
returned `statusUrl` with the same token on the same server. The v2 preview API
returns a v1 task path scoped to the source project. Do not construct it from
the v2 project ID. Poll while `state` is `pending` or `running`. A successful
GET can still report `failed`, in which case fail the job and inspect `error`.
On `succeeded`, `status` and `result` describe the completed API operation.
Argo CD reconciliation can still be in progress. Lease extension responds inline.

The templates poll for up to ten minutes and retry transient reads only.
Tasks live in the API process and completed results are retained for 30 minutes.
If the API restarts or a poll reaches a different replica, check the preview
before resubmitting. Existing workflow copies need to be updated separately.

The following synchronous commands are for manual use.

```bash
# on PR opened/synchronize — build & push the image first, then point the
# preview at that tag. The upsert re-publishes on every push (201 then 200).
curl -fsS -X POST "$SUPARSHIP_URL/api/v2/projects/$SUPARSHIP_PROJECT_ID/previews" \
  -H "Authorization: Bearer $SUPARSHIP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"pullRequest\":${PR_NUMBER},\"name\":\"pr-${PR_NUMBER}\",\"imageTag\":\"${IMAGE_TAG}\"}"

# on PR closed
curl -fsS -X DELETE "$SUPARSHIP_URL/api/v2/projects/$SUPARSHIP_PROJECT_ID/previews/pr-${PR_NUMBER}" \
  -H "Authorization: Bearer $SUPARSHIP_TOKEN"
```

To give a specific PR its own secrets, write the `<app>-env-preview-pr-<name>`
item into the base env vault before (or after) creating the preview; the
ExternalSecret references it automatically when present.

## Stack previews (preview a whole collection in one call)

When your service is a [stack](stacks.md) of apps, you can preview **every member
at once** instead of looping over each app. The whole collection comes up in one
shared namespace — `{project}-{stack}-preview-{name}` — so members reach each
other by in-cluster DNS (e.g. `web` → `agent-server`), exactly as a stack's
shared namespace does for stable envs.

```http
POST   /api/v1/projects/{project}/stacks/{stack}/previews
DELETE /api/v1/projects/{project}/stacks/{stack}/previews/{name}
```

```jsonc
{ "name": "pr-42" }                             // all previewable members, base env's image
{ "name": "pr-42", "imageTag": "sha-abc1234" }  // re-point every member at this tag
{ "name": "pr-42", "baseEnv": "prod" }          // clone prod instead of staging
{ "name": "pr-42", "apps": ["web", "agent"] }   // only these members
```

- **Developer-callable** (same role as the per-app preview route), so CI can hit
  it with a project developer token.
- **Upsert**, per member — re-POSTing re-points every member at a new `imageTag`,
  so CI can call it once per PR **push**. The response is a per-app summary
  (`{app, ok, skipped, message, error}` rows).
- **Skips** members with no eligible services — a skipped
  row, not a failure — so a mixed stack previews cleanly.
- **`imageTag` applies to every member.** This fits the monorepo case where all
  apps are built from one commit SHA. If members use different tags, omit it (each
  inherits its base env image) or drive them via the per-app endpoint.

The big win over the per-app loop: **membership is resolved server-side**, so
adding or removing a member app needs no change to your CI workflow. See
[`examples/stack-preview-from-pr.yml`](../examples/stack-preview-from-pr.yml) for
a once-per-PR GitHub Actions workflow.

## How it's published

Creating a preview persists an `AppEnvironment` (`EnvType=preview`) and publishes
to GitOps: a values file, the `<app>-config` ConfigMap, and an ExternalSecret
that merges `base-env → preview band → per-PR` items, all reading the **base
env's** store. ArgoCD then reconciles the preview namespace. Promotion is
one-directional — a preview can be promoted *to* a stable env, never the reverse.

## See also

- [secrets.md](secrets.md) — the scope/vault model the preview band reuses.
- [app-model.md](app-model.md) — `AppSpec`, `EnvironmentDefaults`, environments.
- [templates-components.md](templates-components.md) — composed-app components and `previewEnabled`.
