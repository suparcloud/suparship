# Upgrading suparship

How to move a running install to a newer release safely, and the per-version
migration notes. Read the notes for **every version between your current one
and the target** before upgrading.

## Versioning model

suparship carries three version numbers; `suparship version` prints all of them:

| Version | What it tracks | Bumps when |
|---|---|---|
| **release** (chart `appVersion` / image tag, e.g. `v0.1.0`) | the build | every release |
| **config-schema** (`version.Schema`, e.g. `1`) | the persisted org-config format | the org ConfigMap format changes incompatibly |
| **generator** (`version.Generator`, e.g. `v0.1.0`) | the emitted GitOps manifest/label contract | generated manifests or the `…/generator-version` label change |

The config-schema version is stamped into the org ConfigMap on every save and
**checked on startup**: the server logs an advisory when the stored schema is
older (upgrade — review notes), unversioned (pre-`v1` install), or newer than
the binary (you're running an older suparship than wrote the config — a
downgrade risk). It does not auto-migrate; it points you here.

Generated manifests carry `…/generator-version` so you (or a migration tool)
can tell which generator produced a file in the GitOps repo.

## Upgrade procedure

1. **Back up first.** `suparship backup -o suparship-backup.yaml` (store it
   encrypted — it contains Secrets). See [install.md](install.md) recovery.
2. **Read the migration notes** below for your jump.
3. **Bump the chart and apply:** `helm upgrade suparship ./charts/suparship -n suparship-system --reuse-values` (or your values file).
4. **Watch startup logs** for the `org config schema check` line and any
   migration warnings.
5. **Re-publish if the generator version changed** — trigger a Sync to Git on
   apps so manifests are regenerated to the new contract, then let ArgoCD sync.
6. **Verify** the onboarding Platform-setup checklist is still all-green and a
   test app stays Healthy.

If recovery is needed, pause writes, roll the chart back to the previous
revision, restore the backup (`suparship restore -i suparship-backup.yaml`)
and restart the server. Check application health before resuming writes.

---

## Migration notes

### v0.2.0 candidate (unreleased)

- Back up before upgrading. Use a connected Helm client with permission to read
  the release namespace and list ConfigMaps there. The chart carries forward
  the namespace if the old release owned it, plus release-owned configuration
  seeded by Helm and edited in the UI. Check the upgrade with
  `helm upgrade suparship ./charts/suparship -n suparship-system --reuse-values --dry-run=server`.
  Keep the output private. Confirm the existing organization configuration and any
  Helm-owned namespace are present before applying. Review any pinned image tag.
- Review [optional integrations and maturity](release-0.2.md). No general queue
  database migration is required. Keep provider secrets out of Helm values.
- If the chart is rolled back, restore the backup after rollback and restart the
  server. Verify the configuration before resuming delivery.

#### Background UI reads (beta)


Ordinary UI reads now use disposable background projections. No database or
configuration schema migration is required. After a server restart or the first
access to a view, API clients must handle `503` with `Retry-After` while the view
synchronizes. Existing successful JSON response shapes are unchanged; clients
should inspect the `X-Read-State` and `X-Read-Observed-At` headers before treating
health as current. The bundled UI handles these states automatically.

Reverse proxies should allow `text/event-stream` and disable buffering for
projected `GET ...?watch=1` requests. Streams reconnect at least every 15 seconds
and recheck authorization. There is no persistence to migrate or restore for
these views; restart rebuilds them. See [read-model operations and performance
results](read-model.md) for limits, retry behavior and the benchmark fixture.

#### Delivery and templates

**Service Application names change in generator v0.5.0.** When the rendered
base name ends in the cluster, the service now comes immediately before it.
For example, `shop-us-east-web` becomes `shop-web-us-east`. Helm release names
stay the same. The generator upgrade republishes manifests and Kargo targets.
Argo CD can delete and recreate renamed Applications. Before upgrading, review
pruning and deletion finalizers for affected Applications and update any
automation that refers to the old names. Verify sync and health after rollout.

- **Verified-release promotion (generator v0.4.0).** Previously verified releases
  can advance while staging is pinned. Downstream automatic promotion now waits
  for live Kargo scheduler handoff. Upgrade chart permissions with the server and
  follow the [dedicated runbook](verified-release-upgrade.md), including its
  history compatibility and validation limits.

- **Source-namespaced templates.** New template sources default to
  *Namespace templates by source*: their charts import as `<source>.<chart>`.
  Existing sources are untouched (bare names, global uniqueness) until you
  press **Namespace…** on the source row, which rewrites and republishes the
  apps pinned to that source's templates. Nothing to do on upgrade; the
  `namespaced` field is exported with the rest of the source.
- **Deleting a template source now removes what it imported** (registry rows
  and the template ConfigMaps). Registries that still carry rows of already
  deleted sources are cleaned up on the next sync.
- **Retemplating a component drops its stale env-scoped version pin** and
  image bindings the new chart does not declare. Previously such a pin made
  the next publish fail with a missing chart directory.
- `POST .../upgrade-template` gains `retemplate` / `template` for migrating
  components (or a component-less app) to a different template, with
  `?dryRun=1` and unknown-values-key warnings. No action needed.
- **Component variables are edited per environment.** The component card's
  Variables panel now writes an override for the environment selected at the
  top of the app page (`envComponentEnvVars`), layered by name over the
  component's app-wide list, instead of rewriting that list for every
  environment. Existing app-wide settings keep rendering unchanged; nothing
  to migrate.
- Removing a component from an app now also removes its per-env values,
  variable overrides and version pins.
- **Runtime health follows ArgoCD's rules.** A rolling update (new pod not
  yet ready, old pod still serving) used to show the environment as
  *Degraded* because fewer pods were available than desired; it now shows
  *Progressing*, like ArgoCD. *Degraded* means the controller gave up — a
  Deployment's `ProgressDeadlineExceeded` or `ReplicaFailure` condition — not
  partial availability. StatefulSet and DaemonSet rollouts are recognised the
  same way.
- **Preview values: template preview defaults now sit below the app's values.**
  A preview renders platform overlays → template `previewDefaultValues` (spec
  ⊕ org override) → app / component values → base-env overrides → the app's
  preview band. Previously the template's preview defaults were applied above
  the app's env values and could clobber them (e.g. a form-generated empty
  string). Previews republish on their next publish; if you relied on a
  template preview default overriding an app value, move it to the app's
  preview overrides.
- **GitOps drift is surfaced on the app page.** suparship renders the app from
  its stored state and compares with the repo (`GET .../apps/{app}/gitops-drift`);
  files that differ — a direct edit or revert of the repo — show in an amber
  banner with the paths. **Re-publish** (Sync to Git) restores suparship's
  state. The Upgrade dialog also gains **Re-publish current** (the
  `force` flag on `upgrade-template`) for rows checked at their current
  version, since re-selecting an already-pinned version used to be a silent
  no-op that left a reverted repo unchanged.
- **Template registry and overrides are mirrored into the GitOps repo** under
  `_platform/` (config as code). The cluster ConfigMaps stay authoritative;
  nothing applies the mirror. On the first start after upgrading (or when a
  GitOps repo is configured) suparship writes the current registry and
  overrides there, and from then on restores missing ConfigMaps from it at
  startup. No action needed.
- **Previews now project component variables.** A component that extends or
  curates its variables (app-wide or in the base env, plus the all-previews
  band) gets its own ConfigMap / secret subset inside previews, as it does in
  the base env. Previously every preview component used the app-wide preview
  objects. The next preview publish picks it up; nothing to migrate.

### v0.1.0 — first tagged release

The first release cut through the release pipeline: tag `v0.1.0`, a GitHub
Release with the generated changelog, `ghcr.io/suparcloud/suparship:0.1.0`, and
chart `0.1.0`. **Fresh installs start here** — `suparship admin bootstrap`
creates the admin credential (see [install.md](install.md)) and nothing below
applies.

If you are running a **pre-release build from `main`** — the `0.1.0-1` /
`0.1.0-2` charts, or an image pinned by `main-<sha>` — the notes below cover
your jump. They **require one-time operator action** on the 1Password secret
backend; the k8s secret backend is unaffected. (config-schema unchanged at `v1`
— the changes are operational, and the config decoder tolerates the removed
fields.)

**HashiCorp Vault secret backend; `k8s` backend deprecated.** A new `vault`
backend (HashiCorp Vault KV v2 via ESO) is the recommended open-source choice.
No action needed on existing installs — `k8s` keeps working and remains
selectable where already active — but it is deprecated because it cannot serve
remote workload clusters (its ClusterSecretStores only ever sync to the
tooling cluster), and it will be removed in a future release. To move:

```bash
suparship secrets migrate --from k8s --to vault --dry-run
suparship secrets migrate --from k8s --to vault
suparship secrets backend set --type=vault   # or Settings → Secrets Backend
```

then verify app ExternalSecrets are Ready before cleaning up the old
`suparship-secrets-*` namespaces by hand. Backend configuration is retained
across switches, so trying Vault and switching back loses nothing.
(config-schema unchanged: the new `secretBackend.vault` block is additive and
older binaries ignore it.)

**Per-cluster ArgoCD Application names (`{project}-{app}-{cluster}` by default).**
ArgoCD Application names are now per-cluster and configurable via the org
ResourceNaming `argoAppName` pattern (Settings → Namespace Naming → ArgoCD
Application name pattern; tokens `{project}/{app}/{env}/{cluster}`, must contain
`{app}` and `{cluster}`). Previously single-cluster envs used `{project}-{app}-{env}`
and only multi-cluster fan-out appended the cluster; now every env names its
Application(s) per cluster, so adding a second cluster to an env never renames
the first cluster's Application.
- *Action:* none required — on startup the server **re-publishes every app**,
  writing the new per-cluster ApplicationSet names. ArgoCD will **delete the old
  `{project}-{app}-{env}` Application and create the new per-cluster one** (a
  one-time recreate; the workload is re-synced from git, not deleted). Status,
  deployment history, and diagnostics now resolve Applications by suparship
  identity labels, so they keep working across the rename. There is no
  cluster-less option (multi-cluster requires `{cluster}`); the closest to the
  old layout that keeps the env segment is `{project}-{app}-{env}-{cluster}`.

**0. Version-scoped chart layout (generator `v0.1.0` → `v0.2.0`).** Bundled
charts moved from `charts/{template}/` to `charts/{template}/{version}/`, and
each app's `app.yaml` gained a `chartPath` key the inline ApplicationSet now
sources (`charts/{{chartPath}}`). This lets two apps pin different versions of
the same template without colliding (and makes the existing template-upgrade
flow safe).
- *Action:* none — on startup the server **re-publishes every app**, writing
  the new versioned chart dirs + `chartPath`. Until that runs, an app whose
  `app.yaml` predates this change has an unresolved `{{chartPath}}`; the
  auto-republish closes the window. The old version-less `charts/{template}/`
  directories become **harmless orphans** — safe to delete from the gitops repo
  once every app shows the new `charts/{template}/{version}/` layout.
- Apps can now also have their template input **Values** + display
  name/description edited in place (App → Config → Edit), re-published like
  create. No migration needed.

**1. Per-cluster vaults removed — cluster secrets now live in the env vault.**
Cluster-scope overrides moved from a dedicated `suparship-secrets-cluster-<c>`
vault into items inside the env vault (`<app>-cluster-<c>` in
`suparship-secrets-env-<e>`), keyed per `(env, cluster)`.
- *Action:* none required if you weren't using cluster-scope secrets. If you
  were, re-enter those overrides under the env in Cluster Settings → Overrides;
  the old per-cluster vault is no longer read.

**2. One ClusterSecretStore + one Connect token per cluster (was one per
vault).** Each cluster now runs a single `suparship-store` listing every vault
it reads, authenticated by **one** Connect token (covering the global + its env
vaults) instead of a sealed token per vault.
- *Action (required):* in the 1Password console, issue **one** Connect token
  per cluster with access to the global vault plus that cluster's env vaults,
  and paste it under Settings → Secrets Backend → **Cluster Connect Tokens**.
  The old per-vault tokens are ignored; the per-cluster store shows
  "pending token" until you do. After deploying the build, the next seal
  collapses `_secret-stores/<cluster>/` from the old per-scope files down to
  `sealed-token.yaml` + `store.yaml` (legacy files are auto-pruned).
- *Recovery:* if you wiped the GitOps `_secret-stores/` tree, restarting the
  server now re-seals each cluster from its stashed token automatically (no
  re-paste needed) — see startup self-heal.

**Also in this range (no action needed):** app status now surfaces ArgoCD/ESO
failure reasons; cluster API server / Connect URL / registry URL are validated
at save time; project deletion is two-phase (no more stuck-Terminating apps
from the delete path), and stuck apps can be unstuck from the dashboard.
