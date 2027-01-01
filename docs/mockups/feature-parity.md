# Suparship workspace parity review

This is a source-based review for the [interactive walkthrough](projects-services.html). Coverage refers to the mockup. A simulated operation does not verify the API, CLI, cluster or credentials.

| Capability and source | Owner | Walkthrough coverage and remaining work |
|---|---|---|
| Git sources and chart imports · ui/src/pages/TemplateSources.tsx, TemplateImport.tsx, internal/tpl/chartimport | Platform | Web chart excerpt and separate OCI sample. Source sync, private credentials and import errors need real tests. |
| Overrides and effective values · internal/server/template_overrides_handler.go, internal/tpl/model.go | Platform | Edit default, production and preview replicas. General nested overlays and arbitrary YAML remain outside the demo. |
| Form · internal/tpl/model.go ValueField, ui/src/pages/TemplateDetail.tsx | Platform defines paths, developer supplies values | Number field, title, mirrored service port and optional replicas. String, enum, boolean and subtree editors need parity. |
| Context · internal/platform/interpolate.go, ui/src/pages/PlatformSettings.tsx | Platform | Namespace, base domain, environment, REGION and illustrative managed envFrom names. Full token set, legacy delimiters and gateway settings need coverage. |
| Service creation · ui/src/pages/NewService.tsx, ServiceDetail.tsx | Developer | Published Web snapshot to staging, configuration edits and inspection. Other sample charts have simplified forms. |
| Variables and secrets · docs/secrets.md, cmd/suparship/secrets.go | Shared | Shared bulk editor, inherited variables, masked secret overrides and runtime references. No actual secret storage or injection. |
| Registry storage and recovery · internal/tpl/registry_store.go, cmd/suparship/template_config_mirror.go | Platform | In-memory snapshots only. Kubernetes registry persistence and Git mirror recovery need separate tests. |
| Projects and Services · cmd/suparship/product.go, ui/src/pages/NativeProjects.tsx | Developer | Project creation and catalog browsing. CLI and API round trips untested. |
| Kargo and Argo CD · internal/tpl/model.go TemplateImage, docs/verified-release-promotion.md | Platform sets discovery, developer requests promotion | Repository, pattern and tag key displayed. Simulated approval and commit grouping. No registry polling, Freight verification or reconciliation. |
| Versions · internal/server/app_template_upgrades.go, app_retemplate.go | Shared | Catalog snapshots keep prior instances pinned. Upgrade, retemplate and rollback compatibility need tests. |
| Operations · ui/src/pages/Previews.tsx, ClusterSettings.tsx, RegistrySettings.tsx, TeamSettings.tsx | Shared | Sample preview pin and project grants. Cluster enrollment, registries and RBAC enforcement remain outside this prototype. |

## Walkthrough

1. In Platform settings change REGION. Open Web template builder. Inspect the excerpt from examples/charts/web/values.yaml. Save each step before leaving the builder.
2. Set environment defaults and expose containerPort. In Preview compare inherited ports (8080 and 80) with an entered port (both 9020). Switch environments to inspect the resolved hostname.
3. Publish, switch to Developer and use studio.web in Shipnotes. Leave replicas blank. Review staging values, deploy and choose **View infrastructure** on Overview. Bind a fictional reference under Variables.
4. Request promotion and approve as the simulated reviewer. Inspect production replicas and hostname. Compare with a Project release in GitOps.

The example applies chart defaults, template defaults, the selected environment or preview overlay, then explicit developer values. Mirroring requires an explicit value. The prototype snapshots context at creation. The effective-values API should be authoritative for production. Role switching changes navigation only. Refresh resets the session.

## Expanded source and delivery walkthrough

The following updates supersede the earlier coverage notes.

- **Template sources** follows the five source types in `ui/src/pages/TemplateSources.tsx`. Inspect the bundled Web, Worker and PostgreSQL values from `examples/charts`. Preview import opens the Web example for every source. No network fetch or credential check occurs.
- **Values** follows the scopes in `TemplateDetail.tsx` and `internal/server/template_overrides_handler.go`. Try changing the CPU request in the shared YAML and compare it with production in Preview. Additional mappings are merged recursively. Dedicated form fields reserve some keys. The output is an illustrative subset of effective values, without Helm rendering.
- **Delivery** follows the pipeline and direct defaults in TemplateDetail and the image strategies in `internal/tpl/validate.go`. Publish a Direct version, create a Service, switch to production and deploy values. Compare the independent ports with staging. Direct Services are excluded from Project promotions. The staging-first creation flow is a mockup design choice.
- **Variables** uses the reference fields from `ui/src/lib/envconfig.ts`. Bind a sample environment key, provider, secret name and key. The demo never reads secret contents. The Compare screen shows versions, replicas, variables and sample chart values.

## Shared chart builder

This workflow supersedes the Web-only walkthrough. Open **Template builder** from the platform sidebar. The example charts start with the repository values. Catalog snapshots exist in the current tab until reload.

| Journey | Platform engineer | Developer |
|---|---|---|
| Worker | Keep Pipeline delivery, check the image tag path, set production replicaCount to 3 and expose command, args and autoscaling.enabled. Preview each scope and publish. | Use studio.worker in Shipnotes. Enter a YAML command list and inherit replicas. Review staging, inspect the resolved values, request promotion and approve as demo reviewer. Compare the production command and replica count. |
| PostgreSQL | Keep Direct delivery. Set production persistence.size to 10Gi. Keep auth.password empty and preserve the managed envFrom Secret. Publish. | Use studio.postgres, set auth.database and review staging. Inspect Variables, Connect and Storage. Select production, set its own database and deploy values. Create a simulated backup. Direct deployments are excluded from Project promotion. |
| Other charts | Choose Import chart. Select a local Helm package or values file, or paste a values mapping. Choose paths in Form, edit developerValues and test environment overlays before publishing. | Choose the published template, fill exposed fields, review effective values and deploy. Direct is the default. Pipeline requires an image repository and dotted tag path. |

Use only sanitized examples. Import reads standard gzip tar packages with a top-level chart folder, up to 8 MB compressed and 24 MB unpacked. Import does not run templates, load dependencies, verify signatures, enforce values.schema.json or access remote sources. Developer fields support strings, numbers, booleans, enum options and YAML subtrees. Use a parent subtree for arrays or literal dotted keys. Environment overrides and form validation model a subset of backend behavior. Infrastructure, Secret bindings, volume usage, backups and delivery events are simulated. Release numbers identify demo deployments.

From the repository root run `node docs/mockups/check-journeys.cjs` with UI dependencies and Playwright Chromium installed. It exercises Worker promotion, PostgreSQL configuration and backup, and import of a packaged Gateway chart.

## Platform operations

Start at [Organization](projects-services.html#-1/-1/Operator/0). Edit environment order, register a cluster and assign it to an environment. Scope non-secret variables and runtime reference names to the organization, an environment or a cluster. A cluster value wins over an environment value, which wins over an organization value.

Open **Template builder → Configure worker → Overrides**. Select production, compare eu-west and us-east, and add a cluster YAML override. The preview merges chart defaults, shared, environment and cluster overrides, preview defaults when applicable, then developer fields. Use **Insert variable** for managed resource names and context. Secret contents are never fetched. In Form, select a Helm path and use **Edit** to label it, select a control and add mirrors. The advanced YAML editor remains available.

Settings and source sync are browser-local examples. The order editor controls the displayed topology and builder targets. The release simulation still uses staging and prod. Slack, AI, registries, auth and backend screens demonstrate configuration only. No credentials are needed. Reload resets all changes.

## Unified creation and editing

Open [Manage templates](projects-services.html#-1/-1/Manage/0). Choose **New template** to import a chart or start from a repository example. **Edit** opens the same builder with the current template configuration. The old simplified examples use synthetic chart values for this demo.

1. Edit studio.worker, choose Form, edit a display label and save the draft. Visit the developer catalog to see the unchanged published revision.
2. Open External sources and sync the studio source. The simulation stages an upstream patch version and description change. Locally overridden sections remain intact. Resume from Manage templates. Overview shows configuration ownership and section-level reversion.
3. Test the developer form in Preview. Review changes shows the differences and the staging and production pins for affected Services. Enter release notes and publish. New Services use the latest revision.
4. Open History, compare a revision to the draft and restore it as a draft. Review and publish again to create a new revision. Existing Services retain their previous configurations. This demo does not execute upgrades.

Helm versions identify chart releases. Template revision numbers increase independently. Drafts, simulated source updates and revision history live only in the current tab until refresh.

## Secrets backend configuration

[Secrets backend](projects-services.html#-1/-1/Backend/0) starts with a legacy Kubernetes Secrets installation. Select Vault or 1Password to leave the deprecated backend. Settings for both external providers survive switching within the same demo session. The ExternalSecret refresh interval is shared and defaults to 1m.

- **HashiCorp Vault** — Choose the example address, save the KV v2 connection, then use the sample write token and select **Save & test**. Inspect each cluster’s scoped token command and the generated policy examples. Use a sample read token to seal or rotate it.
- **1Password** — Follow the setup guide, save the sample Service Account token, list vaults, choose a global vault and save the Connect endpoint. Register a vault per environment. Seal each cluster token, then change a binding to see the rotation warning.

All status, validation and sealing results are simulations. Use **Use sample** instead of entering real credentials. Token inputs are cleared on submission. No external calls, migration or GitOps writes occur. Reload resets the demo.

## Shared variables and secrets

Open [Variables & Secrets](projects-services.html#-1/-1/Variables/0). Choose **Cluster + environment**, production (prod) and us-east. Select the source for LOG_LEVEL to inspect how the organization default (info) becomes warn in prod and debug on this target. Revert the override to restore warn. Override REGION here and compare eu-west to verify isolation. Use **Defined here only** to hide inherited keys.

Cluster-wide variables apply across bound environments. Cluster secrets require an environment and use its vault. Search by key, add multiple entries, rotate a masked secret or review what deletion restores. Use fictional data only. Changes live in memory and the demo retains synthetic references in place of secret contents.

## Environments and clusters

Open [Clusters](projects-services.html#-1/-1/Clusters/0) to import demo Argo CD registrations or register a destination with a dummy file. The mockup ignores file contents. Inspect the ESO namespace, simulate a sealing certificate refresh and set the cluster domain or internal and external routing overrides. Select **Overrides** to manage shared configuration.

In [Environments](projects-services.html#-1/-1/Environments/0), add QA at order 15 between staging and prod. Assign two clusters, choose the active one and save. Use **Move up** or **Move down** to swap order with a neighbor. Switch to **All clusters (fan out)** to target both. Assignment controls available overrides and vault scopes even for standby clusters. The Helm preview uses the active cluster by default and allows inspecting standby destinations.

Changes last until reload. The example Service delivery flow still uses staging and prod. Those environments must retain a target. New environments are available in platform settings and template previews. Routing configuration is simulated and no Kubernetes or Argo CD requests are sent.

### Bulk configuration

Use **Add variables or secrets** in the shared configuration table. Paste literal .env entries or two spreadsheet columns into a key field. Mark sensitive rows individually or use **Mark all as secrets**. Production and existing keys require confirmation. Close discards the entire draft. Cluster-wide entries support variables only. Choose a bound environment to edit cluster secrets. Shared secrets support rotation and remain masked.

### Project and Service configuration

Open [Shipnotes](projects-services.html#0/-1/Variables/0) and select **All environments** to set a Project default. Override REGION for staging, then visit [frontend](projects-services.html#0/0/Variables/0). Override it again and compare with [api](projects-services.html#0/1/Variables/0). Select a scope in the table to inspect the full path. Revert the frontend override to restore the Project value.

The selected cluster supplies the platform values. Project defaults and then Project environment overrides take precedence. Service defaults and then Service environment overrides apply last. **All environments** edits defaults and leaves more specific entries in place. **Compare** shows effective variables for each environment’s active cluster. The workload demo models staging and production. Configuration is in memory and saving does not deploy workloads.

### GitOps repository

Open [GitOps repository](projects-services.html#-1/-1/Repo/0). Change provider to see token or username and password fields. Test a draft with fictional credentials, then save. Blank fields retain the saved credential status for the same provider. Switching providers clears draft credentials. The demo discards submitted credentials and simulates connection results locally.

Set a folder such as `delivery/` to preview `delivery/envs/staging/shipnotes/frontend/values.yaml`. New demo commits retain the author, repository, branch and paths used at deployment time. The Argo CD UI URL controls Service links. Advanced settings cover the in-cluster repository address and a simulated registration delay. Clear the delay and save again to demonstrate recovery.

## Organization workflows

Start at [General](projects-services.html#-1/-1/General/0) for the demo organization identity and domain. The existing environment, backend and unified Variables & Secrets workflows remain available from the same navigation.

- [Integrations](projects-services.html#-1/-1/Slack/0) covers Slack alerts, delay, successful deployments, saved-token replacement and disconnection, the Slack test and GitHub preview comments. [Change reviews](projects-services.html#-1/-1/Reviews/0) uses the selected GitOps repository and either the deployment identity or a named Kubernetes Secret.
- [AI credentials](projects-services.html#-1/-1/AI/0) supports OpenAI and Anthropic Claude. Switch the secrets backend to see key availability change.
- [Routing](projects-services.html#-1/-1/Routing/0) controls HTTPS and the internal and external ingress, TLS and Gateway API profiles. [Naming](projects-services.html#-1/-1/Naming/0) previews namespace and Argo CD patterns. The Service pattern uses the existing {app} token.
- [Role bindings](projects-services.html#-1/-1/Bindings/0) summarizes access. Manage teams, members and identity provider group bindings under [Teams](projects-services.html#-1/-1/Teams/0). [Authentication](projects-services.html#-1/-1/Auth/0) includes OIDC, local users and example one-time invitations.
- [Private registries](projects-services.html#-1/-1/Registries/0) covers generic, Amazon ECR and Azure ACR authentication and environment access. [Platform health](projects-services.html#-1/-1/Health/0) shows sample prerequisites, credential status and downloadable JSON and YAML snapshots. [Delivery policies](projects-services.html#-1/-1/Platform/0) remains separate.

Use fictional inputs only. Notification tests, review checks, invitations, credential storage and provider connections are simulated. Downloads include ordinary configuration and variables. The GitOps snapshot uses placeholder secret records and cannot restore a cluster.

### Projects and services

- [Project overview](projects-services.html#0/-1/Overview/0) shows staging and production together. Select an environment on a service card to open that deployment. Project deployment history has its own environment filter.
- [Service overview](projects-services.html#0/0/Overview/0) and Deployments share selectable environment cards. Logs, metrics, networking and storage keep the selection in a compact selector. Variables and secrets use their own scope controls.

- In [Add service](projects-services.html#0/-1/Templates/0), choose **studio.web** to try the shared configuration drawer. Enter a service name, change a form field and switch to values.yaml. Select production to prepare overrides for all targets or one cluster. Review the resolved values for each cluster before deploying staging. Production waits for promotion or direct deployment. Close keeps a draft for that project and template in this tab. Discard draft starts over.
- Choose **queue-consumer** to try a template without a developer form. The editor starts with inherited values. Close and reopen to recover a draft, insert a variable or inspect effective YAML, then review each cluster. Only changed keys are saved. Lists replace their inherited list. Removing a key restores its default. Templates with fields keep the guided form.
- On an existing service, use **Edit configuration** from [Overview](projects-services.html#0/0/Overview/0) or Settings. Select an environment and choose all target clusters or a single cluster. The developer form and values.yaml share a draft for each scope. Blue highlights show overrides. Expand the drawer to compare the editor and effective values side by side. The preview selector changes which cluster you inspect without changing the save target. Production pipeline edits go through Approvals.
- Expand **Variables, secrets & delivery** during creation to supply sample KEY=value entries for all environments or one environment. The existing Variables & secrets page manages overrides after deployment.
- [Project settings](projects-services.html#0/-1/Settings/0) covers cluster selection, ordering, namespace patterns, project access and simulated API tokens. Open **Access** to review roles, grant access to a team or person, or remove a direct grant. Projects group services. Use Add service to compose a project and [Deployments](projects-services.html#0/-1/Deployments/0) to compare staging and production, review a release and inspect the selected environment’s history.
- [Service settings](projects-services.html#0/0/Settings/0) keeps routine configuration visible. Expand sections for deployment targets, cluster YAML, release validation, image rules, template changes, previews, notifications and optional peer reviews. Production pipeline changes still require approval.
- On Overview, **View infrastructure** opens Helm and GitOps details, sample manifests, resource events and cluster values. Use **More actions** for Argo CD and GitOps history.
- In the configuration drawer, [Compare environments](projects-services.html#0/1/Compare/0) can copy selected saved settings and non-secret variables in either direction. [Deployments](projects-services.html#0/1/Deployments/0) shows promotion details and previous releases and supports redeploy and rollback.

- **Deploy project** builds selected pipeline services. **Review release** lets you select eligible changes and inspect production versions, checks and replica counts by cluster. Existing production settings stay in place on promotion. Use **Compare environments** to move configuration explicitly. Production pipeline redeploys and rollbacks also go through Approvals. Direct deployments remain independent.
- On [Service Overview](projects-services.html#0/0/Overview/1), compare ready replicas across targets. In staging, choose **Simulate failed pull**, inspect Logs and retry the pull to unblock promotion.
- In Template Builder, choose an editing policy under **Developer form**. Automatic offers YAML when a form is absent. The other options demonstrate form-only, YAML-only, combined and platform-managed editing in the configuration drawer. These controls illustrate UI behavior only.

The demo uses staging and production for release actions. Additional environments appear in settings. Validation, image discovery, delivery, notifications and reviews use simulated data. No Helm rendering, external writes or live checks run. Reloading resets the demo.
