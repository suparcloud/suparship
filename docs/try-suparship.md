# Try suparship

Choose a local tour. For the current development UI and sectioned forms, use
the `develop` branch. Run these commands once and use this checkout in both terminals.

```bash
git clone --branch develop https://github.com/suparcloud/suparship
cd suparship
```

## Explore the UI without Kubernetes

Install Go (see [go.mod](../go.mod)), Node.js with npm and [Task](https://taskfile.dev/installation/).
In a fresh checkout run the following commands.

```bash
cp .env.example .env
task dev
```

Open [suparship](http://localhost:5173) and sign in with `admin@local` and
`admin123`. Open **API Gateway** to compare its three services, then **Notes Web**
to see a single service. Fake mode has no template registry or running workloads.
Changes reset on restart. Press **Ctrl+C** before switching to the cluster tour
to release ports 5173 and 8080.

## Run Shipnotes on a local kind cluster

Allow time for the first image pulls and CI builds. For just the React, FastAPI
and Postgres app, use the [standalone Compose demo](https://github.com/suparcloud/suparship-demo/tree/develop#run-it-locally-no-kubernetes).

### Prerequisites

| Tool | macOS | Ubuntu / Debian | RHEL / CentOS / Fedora |
|---|---|---|---|
| Docker (rootful¹) | [OrbStack](https://orbstack.dev) or Docker Desktop | `docker.io` / [docker-ce](https://docs.docker.com/engine/install/) | [docker-ce](https://docs.docker.com/engine/install/) |
| kind, ctlptl, tilt | `brew install kind tilt-dev/tap/ctlptl tilt-dev/tap/tilt` | release binaries / curl installers (links in the check below) | same |
| kubectl, helm | `brew install kubectl helm` | vendor repos or release binaries | same |
| Python 3 and Git | `brew install python git` | `python3 git` | `python3 git` |
| Node.js (npm) | `brew install node` | `nodesource` / distro package | same |
| htpasswd | preinstalled | `apache2-utils` | `httpd-tools` |
| go-task | `brew install go-task` | [taskfile.dev/install](https://taskfile.dev/installation/) | same |

¹ the dev ingress publishes host port **80**; rootless docker can't bind it.

`task up` runs a preflight first and prints exactly what's missing with
install links — you don't need to pre-check this table.

### Start it

Start Docker. In terminal 1, leave Tilt running.

```bash
task dev:dns
task up
```

Once the [Tilt dashboard](http://localhost:10350) shows the platform, Gitea,
runner and template seed ready, run this in terminal 2 from the same checkout.

```bash
task demo:shipnotes
```

You can also trigger **demo-shipnotes** in Tilt. Use a dedicated local demo
installation. The task seeds template overrides and writes demo configuration
and credentials to the `demo/shipnotes` app, including on reruns.

`task up` prints the local URLs and credentials. Sign in to suparship with
**`admin@local` / `admin123`**. Gitea uses a separate account. The
same table lives on the `endpoints` resource in the Tilt UI
(<http://localhost:10350>) with clickable links.

`task demo:shipnotes` mirrors the
[shipnotes demo app](https://github.com/suparcloud/suparship-demo) (React +
FastAPI + Postgres) from `develop` to the local Gitea `main` branch, wires CI, waits for the first
image build, and creates it as a composed app — four components: `frontend`
(routed), `api` (internal), `worker` (background word counts), `db` (stateful Postgres). It checks the staging frontend, API build and database read before printing the tour.

The seed keeps existing projects intact. Older three-service projects need the worker added separately. On a fresh install, if the first staging promotion fails because Argo CD has not discovered the applications yet, wait for discovery and retry the staging promotion in Kargo.

## The tour

1. **Browse it** — <http://shipnotes-frontend.staging.localhost>. The footer
   shows the exact CI-built tag that's running; notes you add round-trip
   through the api into Postgres, with `DATABASE_URL` delivered from Vault
   through the platform's secret contract — the app itself has zero
   platform-specific code.
2. **Explore the project** — open [Projects](http://localhost:5173) → **Shipnotes**.
   Inspect the four services. Add a note and watch its word count appear. Open **worker → Logs** to see the batch size. Under **Variables & secrets**, look for
   `POSTGRES_DB` and the Vault-backed `DATABASE_URL`, `POSTGRES_USER` and
   `POSTGRES_PASSWORD`. The database receives its own mapped credentials.
3. **Try the developer form** — open **Templates → web → Preview**.
   The image repository and health check stay visible. **Networking** starts
   expanded. Open **Runtime**, override replicas, collapse it and reopen it.
   Check the override YAML, then reset the field. Preview changes are temporary.
   In **Edit in builder → Form → Edit**, try changing **Expanded by default**
   or a field default and open **Preview form**. Cancel to leave the template
   unchanged. [Field defaults](templates.md#developervalues--the-values-projection)
   apply only where chart and platform values are absent.
4. **Preview environments** — open a PR in the Gitea mirror
   (<http://localhost:3000/gitops/suparship-demo>, `gitops` /
   `gitops-dev-only`): edit any file on a branch → open the PR → CI builds
   both images at `pr-<n>-<7sha>` and a preview appears at
   `http://pr-<n>.shipnotes-frontend.preview.localhost`. Every push re-points
   it. Closing the PR tears it down. See [preview routing](previews.md).
5. **Staging follows main** — merge the PR: CI builds `main-<7sha>`, the
   app's Warehouse discovers the tag, and staging rolls to it (CD managed).
6. **Promote to prod** — open **Shipnotes**, review the staging release and use **Promote** for prod once the release is eligible.
   <http://shipnotes-frontend.prod.localhost> then serves the *same immutable
   tag* — promotion moves the artifact, it never rebuilds.
7. **Verify the rollout** — run the read-only checks below. Compare the two
   build tags after promotion. You can also inspect [Kargo](http://localhost:8083)
   and [Argo CD](http://localhost:8081).

```bash
hack/dev/check-shipnotes.sh
hack/dev/check-shipnotes.sh http://shipnotes-frontend.prod.localhost
```

## When something doesn't look right

- **A `.localhost` URL doesn't resolve** → run `task dev:dns` once (the
  endpoints table warns about this).
- **Missing build** — retry the matching main commit in [Gitea Actions](http://localhost:3000/gitops/suparship-demo/actions). Pushing an unchanged branch does not start CI.
- **Staging check fails** — inspect `kubectl --context kind-suparship-dev -n shipnotes-staging get pods,ingress`, then repeat `hack/dev/check-shipnotes.sh`.
- **CI runs sit queued** → re-trigger the `act-runner` resource in the Tilt
  UI.
- **First runs are slow on purpose**: `task up` pulls images and installs
  charts; the first CI build pulls the job image and builds cold. Both are
  cached afterwards.
- Everything else: the [contributor guide](contributor-guide/hacking-on-suparship.md)
  documents the plumbing and a full troubleshooting list.

## Tear it down

```bash
task down  # remove Tilt workloads and keep the cluster
```

Run `task cluster:delete` only to discard dev clusters, local registry and their data.

When you're ready for a real install on your own cluster:
[docs/install.md](install.md).
