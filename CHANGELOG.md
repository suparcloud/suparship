# Changelog

## Unreleased

### Optional ephemeral release validation

- Keep persistent validation as the default; opt into disposable validation workloads.
- Prepare and verify one release at a time, remove successful workloads through GitOps,
  and retain failed runs for one hour. Preserve verification history for promotion.
- Persist lifecycle progress and serialize workers; show idle/preparing/cleanup states.
- Keep persistent data outside ephemeral validation and reject declared stateful components.

### Optional separate release validation

- Select a persistent validation environment per app so new builds can be verified
  and promoted while staging remains pinned. Existing apps retain their ordered flow.
- Show resolved promotion sources and validate bindings, acceptance checks, and
  Application-name uniqueness before enabling. Resources remain running between releases.

See the [release validation guide](docs/release-validation.md).

### Verified-release promotion

- Promote a previously verified release while staging remains pinned to a preview.
  New unverified builds require staging verification unless separate release validation is configured.
- Select releases in the UI or API, configure existing acceptance templates, and
  prepare first-deployment targets without automatically deploying a seed image.
- Use Kargo-compatible release/rollback names and shared duplicate protection.
- Wait for the live, acknowledged Kargo scheduler handoff before downstream
  auto-promotion; add ProjectConfig read permission to the chart.
- Distinguish applied promotions from ready deployments and refresh status while
  preserving configuration edits.

See the [workflow guide](docs/verified-release-promotion.md),
[upgrade runbook](docs/verified-release-upgrade.md), and
[validation limits](docs/verified-release-e2e.md). These changes are unreleased.

## [0.2.0](https://github.com/suparcloud/suparship/compare/v0.1.0...v0.2.0) (2026-12-11)


### Features

* add contextual AI assistant with OpenAI and Claude ([130e0ea](https://github.com/suparcloud/suparship/commit/130e0ea9954c18ca5874ae618476e356eef5d9e1))
* add contextual assistant with OpenAI and Claude ([7dd96dd](https://github.com/suparcloud/suparship/commit/7dd96ddd709fe95c09fb8a92d34181391379a5fc))
* **apps:** component variable overrides are scoped to the selected environment ([c9dd986](https://github.com/suparcloud/suparship/commit/c9dd98616db0f1e31bd121d7a1346165cdcf474a))
* **apps:** diagnose a composed app whose components run different image tags ([5507a4d](https://github.com/suparcloud/suparship/commit/5507a4decd42ea0722072430fff0194934dc5447))
* **apps:** gitops drift detection and forced re-publish from the upgrade dialog ([e27ad16](https://github.com/suparcloud/suparship/commit/e27ad16fe81922ea17897cc4aa1c07cfde14ded1))
* **apps:** show a split release as "mixed" with per-component tags ([3d93e05](https://github.com/suparcloud/suparship/commit/3d93e05ce9a21fefd1e6ffb7660a2ba80b2e3437))
* **dev:** curate the web template as a platform engineer would ([fd0bf58](https://github.com/suparcloud/suparship/commit/fd0bf58cdc5b7b77c0e35a44d2c0e48701969a3a))
* **dev:** task suspend / task resume freeze the dev cluster in place ([ce24d8a](https://github.com/suparcloud/suparship/commit/ce24d8a2e486702cf72b5544252b48a2ed24e976))
* **license:** relicense suparship from AGPL-3.0 to Apache-2.0 ([299cac0](https://github.com/suparcloud/suparship/commit/299cac034579a9f2d265bb95dcf1baaac8247e06))
* **previews:** project component variables inside previews ([01cabec](https://github.com/suparcloud/suparship/commit/01cabeccf9c418df4ac14fb7ad3fd61b4354e7d7))
* **templates:** mirror the template registry and overrides into the GitOps repo ([d20900f](https://github.com/suparcloud/suparship/commit/d20900f853dd020487eab254353f816b578772e9))
* **templates:** namespace templates by source and migrate components across templates ([8538c1f](https://github.com/suparcloud/suparship/commit/8538c1f62a6d620f22493e1eb2dfe6072624eb30))


### Bug Fixes

* **apps:** env-scoped template upgrade no longer moves other environments ([10ae6b7](https://github.com/suparcloud/suparship/commit/10ae6b74582176d8e99a39b8368163e007e99370))
* **apps:** upgrade badges follow the selected environment's effective version ([7654525](https://github.com/suparcloud/suparship/commit/76545251cd4868298b5355a1f2d2af8c173217bc))
* **chart:** make `helm install` succeed on a fresh cluster ([e262a8a](https://github.com/suparcloud/suparship/commit/e262a8ad3dfbac666a9c7121089b8d37458e3e53))
* **ci:** publish images for develop pushes ([4b1bbc5](https://github.com/suparcloud/suparship/commit/4b1bbc5e189086bb04a366b4737e900798663e03))
* **previews:** CD-bound images deploy the PR tag over a literal base-env tag ([7790b30](https://github.com/suparcloud/suparship/commit/7790b306f3879e60b0a8ce047f2aa213ad6edb65))
* **previews:** composed preview components inherit the base env's component values ([b7cd17e](https://github.com/suparcloud/suparship/commit/b7cd17e5c23d7710c975dc6b743c5792f8881f6e))
* **previews:** template preview values sit below the app's env values ([e38fd07](https://github.com/suparcloud/suparship/commit/e38fd07fcea62064b4e90499902f40b986b6e1f2))
* **runtime:** a rolling update is progressing, not degraded ([3a61cef](https://github.com/suparcloud/suparship/commit/3a61cef9a7c59865fa035a62e13d5cb0a213dddd))
* **secrets:** give k8s-backend ClusterSecretStores an explicit server block ([01e9bf8](https://github.com/suparcloud/suparship/commit/01e9bf8222ce4f991b801b0c758d34b4e350d763))
* **secrets:** one unified store per physical cluster, and let sealed-secrets adopt the dev token ([77f541c](https://github.com/suparcloud/suparship/commit/77f541ca45e773ccec6320f7ca826569e8d2ad30))
* **templates:** stop deleted sources from owning template names forever ([987d2d6](https://github.com/suparcloud/suparship/commit/987d2d60682b58bfd96601f0f995a01f0b012ee0))
* **ui:** clarify and refresh GitOps drift warnings ([3bf0ecb](https://github.com/suparcloud/suparship/commit/3bf0ecb0ca743cc60358aabb3a83674a4458c28c))
* **ui:** clarify and refresh GitOps drift warnings ([e294165](https://github.com/suparcloud/suparship/commit/e29416545d0de8a9cd0da9c8e0b1f0abded94a0b))


### Documentation

* **install:** ArgoCD install path, hook logs, binding name, export caveats ([51baf45](https://github.com/suparcloud/suparship/commit/51baf45f847801efd11d397f3c4dc6c7929b6c00))

## 0.1.0 (2026-09-06)


### ⚠ BREAKING CHANGES

* BYO-only charts — the registry is the only template source, plus the CD/UX train

### Features

* **app:** app-scoped previews, promotion & logs; retire "service" terminology ([0a6d860](https://github.com/suparcloud/suparship/commit/0a6d860423c574580b6e08dd217d25e2da5c033b))
* **app:** pivot to app-as-primary model — domain types, app endpoints & app detail UI ([d656359](https://github.com/suparcloud/suparship/commit/d656359cf073928ad47e23b56851489b5ecc5a7c))
* **apps:** 'direct' delivery mode (deploy from values, no Kargo) + per-app/per-env switching ([c848947](https://github.com/suparcloud/suparship/commit/c848947853fa35e517dc76ad93a11a62e8f82d22))
* **apps:** composed-app component values and explicit CD image configuration ([2ea8f8c](https://github.com/suparcloud/suparship/commit/2ea8f8c9b2fb79b0241a4d382103ceefdd8a6603))
* **apps:** developer values authoring, rollback, server-side auto-promote ([97a5ef2](https://github.com/suparcloud/suparship/commit/97a5ef2aaa3223004e1c92973009743a0739257d))
* **apps:** edit app config + version-scoped charts; ops unstick, CLI backup/restore & schema versioning ([17c043a](https://github.com/suparcloud/suparship/commit/17c043afa20c972b5fc2e529ff85d53e4e5e98d5))
* **apps:** per-app cluster targeting within an environment — create flow and stack-wide management ([3d2cfa2](https://github.com/suparcloud/suparship/commit/3d2cfa2816cdb79dc08404d178366c2d32bbc2c8))
* **apps:** pipeline-aware decommission of an app from a non-base env ([12d2c4e](https://github.com/suparcloud/suparship/commit/12d2c4e671f6a7eb70edc2546aaf63261663ea26))
* **auth:** local users with one-time invite links ([c96dfcb](https://github.com/suparcloud/suparship/commit/c96dfcbb3095553db1690f6fe40b1216dfe68608))
* **auth:** OIDC SSO + group-aware RBAC; status/gitops fixes, smoke tests & docs ([4e1f517](https://github.com/suparcloud/suparship/commit/4e1f517716a822becabc829d90733233e407a624))
* BYO-only charts — the registry is the only template source, plus the CD/UX train ([e8a38a9](https://github.com/suparcloud/suparship/commit/e8a38a9d27c03ce45486c263bc26f70c93b05a7a))
* **cd:** Kargo-managed image tag — per-service mappings & auto-provisioned registry creds; migrate generated CRs to Kargo v1.x ([e46857d](https://github.com/suparcloud/suparship/commit/e46857d93113edffe9f7978c89d8c1421dfef338))
* **charts:** chart authoring contract + component labels; valkey addon prototype ([659bccd](https://github.com/suparcloud/suparship/commit/659bccd86c6187e20d1295d811b330338fd16498))
* **charts:** every example chart honors the suspend contract ([2b4cfed](https://github.com/suparcloud/suparship/commit/2b4cfed46ac8b23e1ed36a023e504feb10fac61a))
* **composed:** auto-discover component images from values, with tag regex and selection strategy ([7051661](https://github.com/suparcloud/suparship/commit/7051661fa2b9dd833a4c7aec6f1b87d8e2d37ffe))
* **composed:** edit per-component values and add/remove/retemplate components after create ([8af329b](https://github.com/suparcloud/suparship/commit/8af329bf6e7a6aebd416d7d180fcb7bcafa72c0b))
* **composed:** fan out to multiple / non-active clusters in an env ([1050135](https://github.com/suparcloud/suparship/commit/1050135f0dfa74a9e8586f4731f9ed6b1784b9b1))
* **composed:** job/migration component — one-shot Job as an ArgoCD PreSync hook ([7ea32b7](https://github.com/suparcloud/suparship/commit/7ea32b78b645fb8ac259482469c897f202b85a37))
* **composed:** multi-component apps — model, multi-source Application, create API, per-component routing ([e5d469e](https://github.com/suparcloud/suparship/commit/e5d469e7f09450f6f77712c554d9562508718bf7))
* **composed:** per-component Kargo image bindings, Warehouse/Stages, and promotion ([33b3c03](https://github.com/suparcloud/suparship/commit/33b3c03f4d74f71dd5babdeba6f67904af17eb20))
* core platform — HTTP API server, auth/session, single-org RBAC & web UI shell ([bad384e](https://github.com/suparcloud/suparship/commit/bad384ebfa42394e11ee40c8439852a09bf37778))
* **create:** seed non-secret env vars at app creation ([f6e9f95](https://github.com/suparcloud/suparship/commit/f6e9f95a385bb54a76060fc5e7c80491e798e0d2))
* **dev:** CI-driven golden path — example charts, registry, shipnotes demo ([b4ed7ed](https://github.com/suparcloud/suparship/commit/b4ed7ed06cc4cb7a8db22c50743d181ce5af9d72))
* **dev:** demo seeds developer-values projections for web + postgres ([247cf03](https://github.com/suparcloud/suparship/commit/247cf03dc9a499bab30649a17f785dce419f61e6))
* **dev:** fake runtime mode + one-command local & kind-cluster bootstrap (task dev) with ArgoCD and smoke tests ([0fe46f5](https://github.com/suparcloud/suparship/commit/0fe46f581f4743d687a23af7ed81eada8b654c55))
* **dev:** local GitOps automation (Gitea/ingress/DNS) + app publish wiring & status fixes ([d794c87](https://github.com/suparcloud/suparship/commit/d794c8798461a4b6bf7c3e395db90c8cd30bec0d))
* **dev:** Tilt-based local dev loop — single path, opt-in multi-cluster ([fe5833d](https://github.com/suparcloud/suparship/commit/fe5833d0ba3ea28307fd5f790aec3d48b2b2df82))
* **envconfig:** hierarchical env config — package, ConfigMaps, REST API & UI ([031a4f3](https://github.com/suparcloud/suparship/commit/031a4f3d4538e5b4b764c007c650f228f73558a5))
* **envconfig:** per-tier platform routing tokens and env-scoped cluster variables ([2094dc8](https://github.com/suparcloud/suparship/commit/2094dc88273133dcce5e0812dce218b3bc28a371))
* **envconfig:** project & stack per-environment variables + grouped Variables UI; secrets backend-switch fixes ([7cbe540](https://github.com/suparcloud/suparship/commit/7cbe54081a273e44de127d8c3e6a80f2f6bcb1db))
* **env:** platform config/secret contract with per-component scoping and ESO data[] projection ([4a5b7e3](https://github.com/suparcloud/suparship/commit/4a5b7e38bad0d8b4eff9d3eeda6768c6c3bc6437))
* **env:** republish affected apps on env cluster-binding change, gating workload-relocating edits ([a70532a](https://github.com/suparcloud/suparship/commit/a70532a90903ebd161968e11c4392fe7262629fd))
* **export:** sealed platform credentials in the config export (extraObjects) ([507a908](https://github.com/suparcloud/suparship/commit/507a9081a5fbffe967c8d265611b362ba48d2d6c))
* **gitops/secrets:** ArgoCD auto-registration + root AppProject bootstrap; kubeseal sealing & 1Password binding flow ([bd74f1d](https://github.com/suparcloud/suparship/commit/bd74f1d034112f0d768a7d6261b6fc1683fe02db))
* **gitops:** app/project cleanup & two-phase unpublish; URL validation, setup checklist & self-heal ([9977fdf](https://github.com/suparcloud/suparship/commit/9977fdfcef33015af3946d55fdddb2bb4a7fa7e1))
* **gitops:** component-init pipeline + canonical HelmValues; map app environments to ArgoCD applications ([571618c](https://github.com/suparcloud/suparship/commit/571618cf227be64a601d1792d1843426e5a43ae3))
* **gitops:** self-documenting gitops-output layout + configurable branding & subpath ([99c154b](https://github.com/suparcloud/suparship/commit/99c154b44143c03a7b7ec9f6a8c3ee1545aef31a))
* **gitops:** trigger ArgoCD refresh after publish (fast apply) ([49a525b](https://github.com/suparcloud/suparship/commit/49a525beb4d6685fd2f7e90bc09c1ad4f378cedf))
* history (bump-minor-pre-major keeps feat! at a minor bump). ([4b669e2](https://github.com/suparcloud/suparship/commit/4b669e2283fd20876774fc486dc721d713631675))
* **images:** manage Kargo images at the app level, with on-demand values in the components canvas ([5b69496](https://github.com/suparcloud/suparship/commit/5b694964eb6a83f7e46394372a12dbc474cb782b))
* **images:** per-app image repository binding + CD image discovery/selection ([9cfe76b](https://github.com/suparcloud/suparship/commit/9cfe76b5e73555c879ffbb59e418b3573276d3f8))
* **kargo:** Kargo v0.9 promotions + pipeline status UI & deployment history ([1f958ed](https://github.com/suparcloud/suparship/commit/1f958ed456d6772dac246e851ed44643af5c9e9d))
* **multi-cluster:** cluster registry, env management & GitOps Model B ([f60a43d](https://github.com/suparcloud/suparship/commit/f60a43d430b71b2e3a7dcb51e4b91183506fe179))
* **multicluster:** deploy env to all clusters + per-cluster overrides/domain; import clusters from ArgoCD ([edc0d37](https://github.com/suparcloud/suparship/commit/edc0d37effe7961c6d3670942f9d66afc55a5b13))
* **naming:** configurable ArgoCD Application name pattern + cross-cluster delivery diagnostics ([546450a](https://github.com/suparcloud/suparship/commit/546450a7002df19acf39c87e98d71391c48ee047))
* **pin:** opt-in async accept-and-poll for pin/unpin endpoints ([2874d23](https://github.com/suparcloud/suparship/commit/2874d236d2b4b63d9c34b4569f4b1606296be068))
* **preview:** pin/unpin a PR preview to a stable env with freight-restore on unpin; configurable gitops commit author ([d9b452e](https://github.com/suparcloud/suparship/commit/d9b452e47ca8163025b1cde00ff9a159bdeea056))
* **preview:** PR previews — namespace pattern + {platform.imageTag}, app-scoped delete/prune, shared namespace & grouping; project settings tabs ([3100f9a](https://github.com/suparcloud/suparship/commit/3100f9ab1c8269587569ad047d2fff35ff467ae3))
* **preview:** previews for composed apps, honoring the per-component gate ([db04d64](https://github.com/suparcloud/suparship/commit/db04d6452926ec74fe9e19172d49b4638c7d412b))
* **preview:** reuse base-env vault/config + preview values scope + per-preview image tag ([51c6c74](https://github.com/suparcloud/suparship/commit/51c6c7444235c84e68454e31841d970adf81c2ed))
* **previews:** env-first/app-scoped gitops paths + per-PR presentation & stack Previews tab; Gateway-API HTTPRoute; opt-in auto-promote ([baabcb1](https://github.com/suparcloud/suparship/commit/baabcb127483567a6c8a339042e32e6e71d6f726))
* project/service model — creation from templates, dashboard, onboarding, preview/promotion/logs APIs ([d6da782](https://github.com/suparcloud/suparship/commit/d6da7821dcbcaab2cf2003c0e9db7abaca500788))
* publish-time secret chain + project-level secrets & namespace lifecycle; KEDA idle status, instance-based discovery, template fixes & app rename ([484d6af](https://github.com/suparcloud/suparship/commit/484d6af3441e08076c4d5fdbffc7e11aa7268e32))
* **routing:** org routing profiles → ingress/TLS values (ExposeMode); multiple clusters per environment ([6cfa914](https://github.com/suparcloud/suparship/commit/6cfa914e41459ff6e04c12799fafc6a99aadf766))
* **secrets:** 3-scope ESO ClusterSecretStores + per-scope 1Password sealing & merged Secret/ConfigMap ([e26cbd2](https://github.com/suparcloud/suparship/commit/e26cbd2019a9c70601233f12de42765729ff8f17))
* **secrets:** auto-provision the per-env app and env-shared secret items on publish ([de66ba9](https://github.com/suparcloud/suparship/commit/de66ba9501cf2dfb785f261e39b02484d12c7830))
* **secrets:** HashiCorp Vault backend ([a18bbc2](https://github.com/suparcloud/suparship/commit/a18bbc220edc55a8e89188f671e7bcd3a414ec92))
* **secrets:** hierarchical secrets + 1Password backend; Helm secret-ref chart, registry/GitOps config & template registry ([aa085ec](https://github.com/suparcloud/suparship/commit/aa085eca1869b816f19a37347cadd318d1d8b58d))
* **secrets:** project-qualify app-tier vault items + zero-outage migration ([5ab6a46](https://github.com/suparcloud/suparship/commit/5ab6a464d4a9e77ba08e05c97391e53ebee2d91b))
* **secrets:** two-level namespace model + multi-scope platform-vault ESO (phases 1-4); promote-to-publish; migration UI & writer fixes ([af44a87](https://github.com/suparcloud/suparship/commit/af44a87a73c767c4004dbfb04429b8361ec2ce1f))
* **server:** open-core extension seams (license/audit/authz) + promotion-mechanism labeling ([7b65a30](https://github.com/suparcloud/suparship/commit/7b65a3006e72fb12c34dc2486f31a85100f87f46))
* **stack:** default app names to {stack}- prefix; one Kargo Project per project in kargo-{project} namespace ([160b31b](https://github.com/suparcloud/suparship/commit/160b31b18e08e39d01ccf35ba413dffbaa20ff4c))
* **stacks:** stack primitive with override cascade, shared namespace, batch lifecycle & clone (P1-P4) ([be9ecdb](https://github.com/suparcloud/suparship/commit/be9ecdb588d4882fa79fdeea8f9446dffc5a3f68))
* **stacks:** stack-level day-2 ops — CI previews, pin/unpin, suspend/resume ([f37217b](https://github.com/suparcloud/suparship/commit/f37217be7ead8d5a4d5087f3cb9c06482de6fdf8))
* **status:** per-component live health, workloads, and diagnostics for composed apps ([dac2876](https://github.com/suparcloud/suparship/commit/dac287645a1b6870acec284dd2c7a32bd30a26d2))
* **templates:** edit external source params after creation ([843c8f0](https://github.com/suparcloud/suparship/commit/843c8f09ba262499dfd6777b67b999500e788e28))
* **templates:** external chart sources — sealed creds, providers & versioned multi-source fetchers (git/OCI/ChartMuseum) with upgrade UI ([eb71aca](https://github.com/suparcloud/suparship/commit/eb71aca817bb122e216f5a00c3a31c9078ee330c))
* **templates:** import any Helm chart + external registry sync with UI wizard ([170803d](https://github.com/suparcloud/suparship/commit/170803de2135203b4adfe6e006814ca56b150a6e))
* **templates:** per-component template version pinning and upgrades ([a7a9d0b](https://github.com/suparcloud/suparship/commit/a7a9d0b98c07516ed2166c48b744a1c66de948e3))
* **templates:** template schema + built-in web-service template with listing UI ([b3d792a](https://github.com/suparcloud/suparship/commit/b3d792a364db486fc8a1ecd5f0f9e778eb986850))
* **tokens:** project-scoped API tokens with bearer auth ([e4ac013](https://github.com/suparcloud/suparship/commit/e4ac013291c04bda1a6a12121b007542f9cca056))
* **ui:** classic favicon.ico alongside the PNG icon ([e881fd3](https://github.com/suparcloud/suparship/commit/e881fd3f7d342b351a927c34296a66f8f4debf5f))
* **ui:** components-first create form and component-aware app detail ([d715c74](https://github.com/suparcloud/suparship/commit/d715c742605182c56c3befc4505979db91ceceb5))
* **ui:** compose apps from multiple component templates and show topology on app detail ([6508cbe](https://github.com/suparcloud/suparship/commit/6508cbea181adb4a5902b8fb7202026ea8068490))
* **ui:** one component-based app detail page for every app, with view and edit merged ([e255fe2](https://github.com/suparcloud/suparship/commit/e255fe2578611b353e448f199936ad49ece7990a))
* **ui:** optional secret values at app-create time, retried in place on partial failure ([ae21411](https://github.com/suparcloud/suparship/commit/ae21411e7bdef999c1d57b0d50cc9019e2c31443))
* **ui:** per-env component editor in manage-components and the wizard ([804ccbc](https://github.com/suparcloud/suparship/commit/804ccbcccf641a81749bdd7ff4f69fc508314928))
* **ui:** settings-first app IA and per-component variables ([2bdc20e](https://github.com/suparcloud/suparship/commit/2bdc20e5b5138ca11ef48847b88bceb050f891b5))
* **ui:** suparship logo + favicon from the brand delivery ([b6b267d](https://github.com/suparcloud/suparship/commit/b6b267db1e08bfec463b6306828a5eb5880a249b))
* **ui:** tabbed Org Settings — findable sections, instant shell, deep links ([807a510](https://github.com/suparcloud/suparship/commit/807a51095759c4339965301d4302fd9653bb0cc0))
* **values:** canonical platform base + passthrough mode for BYO charts; editable template metadata ([36ede12](https://github.com/suparcloud/suparship/commit/36ede1286060d54292dd30b03f9603d382c487f3))
* **values:** CodeMirror values-editor-first flow + effective-values API; org & per-cluster template overrides ([7fc3841](https://github.com/suparcloud/suparship/commit/7fc38419b284a2029c0878beda51f3133a23c57c))
* **values:** platform-metadata variables + per-component config + PE values layering; unified template resolver ([48c6835](https://github.com/suparcloud/suparship/commit/48c683502a98b176d6af81abc01433510344eb94))


### Bug Fixes

* **cd:** don't judge pipeline errors mid-sync; ArgoCD errors take the banner ([6c62536](https://github.com/suparcloud/suparship/commit/6c62536e5c9cd3ee8651cf2fd0216dab4f1caefe))
* **cd:** promotion and publish hardening; production-ready built-ins ([18c4241](https://github.com/suparcloud/suparship/commit/18c4241d0384d2dbdc04bfbaa67d657dca742d7d))
* **ci:** Docker CGO cross-compile + chart release workflow ([f896def](https://github.com/suparcloud/suparship/commit/f896defd1688cb619d274af02e14e2f5d6a531f0))
* **ci:** make :latest mean the newest release, not the tip of main ([b4720e9](https://github.com/suparcloud/suparship/commit/b4720e9738712d051ed76c9d703bc6584fecb102))
* **ci:** resolve -race failures (serialize 1Password SDK WASM calls) and upgrade golangci-lint to v2 ([fe90a12](https://github.com/suparcloud/suparship/commit/fe90a12cf649b6a331238c684dd0db96955f83b0))
* **ci:** retry apk installs in the cross-compile builder ([c465ba4](https://github.com/suparcloud/suparship/commit/c465ba4a51cea7f11eaae2b6bc045b290f0128ce))
* **composed:** merge template default overlays and platform-engineer overrides per component ([8c61916](https://github.com/suparcloud/suparship/commit/8c61916c917084732ea538a91bc91fec0e22b336))
* **composed:** surface components when the primary is BYO and restore app-level settings ([bb1a88c](https://github.com/suparcloud/suparship/commit/bb1a88cb36675144870484ac92a66b12026c0e70))
* **gitops:** authorize all env clusterRefs in AppProject destinations ([e927ca8](https://github.com/suparcloud/suparship/commit/e927ca87b2e74d8f11ae638c3f471547119a7450))
* **gitops:** canonicalize AppProject destinations to stop reorder churn ([04f4747](https://github.com/suparcloud/suparship/commit/04f474724dc5fc7b4771d6ec4c2fbc75edc7fbe2))
* **gitops:** preview-root resilience, curated component manifests, leaner values ([03aca70](https://github.com/suparcloud/suparship/commit/03aca708bba76e115a41b2aef0097c0380b14baa))
* **gitops:** prune _targets/ when an app becomes composed ([a214ed4](https://github.com/suparcloud/suparship/commit/a214ed49bd3f2c5e5d2e102da90755d9d95edb74))
* **gitops:** prune stale per-component projections on republish ([390a0e2](https://github.com/suparcloud/suparship/commit/390a0e25255b1b2a002380da0317272ccacfa249))
* **kargo:** dedupe Warehouse subscriptions and qualify composed apps' authorized-stage annotation ([658ce0a](https://github.com/suparcloud/suparship/commit/658ce0a9b467454ba2eba0c26693a330be6601c9))
* **kargo:** quote() image tags in yaml-update so numeric tags stay strings ([965111c](https://github.com/suparcloud/suparship/commit/965111ccb671098bb08c08276f164b3f33d12726))
* **localuser:** email usernames — hash-derived Secret keys; test-role fallout ([ccb139c](https://github.com/suparcloud/suparship/commit/ccb139cf3172863832e27fa8c1269b5b2069d232))
* **preview:** honor project preview namespace pattern for stack previews ([617e52a](https://github.com/suparcloud/suparship/commit/617e52a70fec3e121d990b69c9729bab19e53b93))
* **seal:** base64-encode secret values so JSON payloads survive kubeseal ([d8007c3](https://github.com/suparcloud/suparship/commit/d8007c32dc1afa7dc09e05282613295370eed6ae))
* **secrets:** expose env vault to all bound clusters, not just the active one ([2582d62](https://github.com/suparcloud/suparship/commit/2582d6299ba8d1f55fcaff7a86cf47da230a3d7a))
* **status:** one-shot components no longer read as not-deployed ([4a5e6b9](https://github.com/suparcloud/suparship/commit/4a5e6b90317cc613cb601ea4545fcd31f2b7bf9f))
* **status:** read live status from an app's per-app target cluster ([aca10ac](https://github.com/suparcloud/suparship/commit/aca10accc08bc221a94b949a0027eb226d17a697))
* **templates:** never offer Helm library charts as app templates ([2429935](https://github.com/suparcloud/suparship/commit/2429935f55e3f654c10bee16867c4001886a4255))
* **ui:** restore the p descenders in the de-taglined wordmark ([32210e3](https://github.com/suparcloud/suparship/commit/32210e3744b8f206e2ab6366e0b8962c84abb913))
* **values:** show cluster + preview template overrides in effective preview ([8482ef2](https://github.com/suparcloud/suparship/commit/8482ef2c1dc626d45e4a4b00955ce771a3096cd4))


### Performance

* **gitops,stacks:** stop pin/unpin 504s — parallelize reads, reuse clone, cache vault lookups, skip chart re-sync ([656d0cd](https://github.com/suparcloud/suparship/commit/656d0cdced148cc39591caaf79822881d7b48149))
* **preview:** async accept-and-poll endpoints and one clone/commit/push per stack preview ([ad11e5a](https://github.com/suparcloud/suparship/commit/ad11e5a6d7bc0b7a18966de6f87d59e75d7df447))
* **stacks:** batch git ops for pin/unpin and suspend/resume fan-out ([c7f4f1b](https://github.com/suparcloud/suparship/commit/c7f4f1b1723d62ab3c7fb7b3131388de911a426c))
* **status:** parallelize and cache live-status enrichment across apps, stacks, and envs ([c84b92a](https://github.com/suparcloud/suparship/commit/c84b92a9d05cf3b812633c8557dcf674f6cb6f91))
* **ui+api:** project & stack pages paint app names instantly, statuses stream in ([1d4d867](https://github.com/suparcloud/suparship/commit/1d4d867c95f414b1a81a0f9823ce678fe8237303))
* **ui:** progressive render for project + stack detail pages ([3583cf2](https://github.com/suparcloud/suparship/commit/3583cf23709014efad6b315e8ea6474871a4979e))


### Refactoring

* **addons:** addons become regular stateful components; retire AddonSpec/AddonProfile ([3c2dbe4](https://github.com/suparcloud/suparship/commit/3c2dbe410c0c7c2023fad567db12a983b79886ca))
* **app-model:** an app is always a list of templated components, configured by values ([71752e2](https://github.com/suparcloud/suparship/commit/71752e23b39d7610a837b235428d478a916c17cf))
* **charts:** single-path platform-managed envFrom + single ConfigMap per app ([47e0718](https://github.com/suparcloud/suparship/commit/47e07184fb0f21509cb8fc5e4977005b9f577e6f))
* **platform:** switch interpolation delimiter to YAML-safe (( )) ([83bc563](https://github.com/suparcloud/suparship/commit/83bc563f90e24e06eff5cf049f8f2330b0ac20e4))
* **secrets:** collapse 6-level model to 3 scopes (global/env/cluster); configurable admin Secret ([4b97fce](https://github.com/suparcloud/suparship/commit/4b97fce190f39cf36509fd64d3d520eb35a95686))


### Documentation

* 'See it in action' README gallery from the live demo ([b99ffbe](https://github.com/suparcloud/suparship/commit/b99ffbea5ccd650c3847df20236ae6cec5982af4))
* **examples:** stack preview + label-driven pin workflow ([e7f7e2d](https://github.com/suparcloud/suparship/commit/e7f7e2dc6dbb60049e2edd63ca2ee6d1bb40acc9))
* lead the README with the suparship wordmark ([bf144f3](https://github.com/suparcloud/suparship/commit/bf144f3032e66cad66e5248f096d3deaff50683f))
* link suparship.io from the README header ([64bcd5b](https://github.com/suparcloud/suparship/commit/64bcd5b27ce4b5de766eaee8d01146219ccf0753))
* production install flow — helm thin-install, configure in UI, commit sealed export ([56a99e9](https://github.com/suparcloud/suparship/commit/56a99e919846a345de3985fc798927d16bdcbcfa))
* **roadmap:** Current State reflects what v0.1.0 ships ([7826f7d](https://github.com/suparcloud/suparship/commit/7826f7d974fcd9c672008e8b230df38700ca43bb))
* **upgrading:** fold the pre-release notes under v0.1.0 ([74a80ea](https://github.com/suparcloud/suparship/commit/74a80eae72509b4a2cc8d7e4f13e39abf2ddf216))
