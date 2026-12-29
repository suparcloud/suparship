import {useServiceSecretDrafts} from "../lib/serviceSecretDrafts";
import {
  ServiceReview,
  resolveTargets,
  usePlacement,
} from "../components/DeploymentPlan";
import { WorkspaceAddService } from "../components/WorkspaceAddService";
import { Steps, WorkloadIcon, Plan } from "../components/ServiceWizard";
import { ArrowRight, CheckCircle2, Circle } from "lucide-react";
import { getApp } from "../lib/apps";
import type { AppDetail } from "../types";
import { nativeProjectPath, useNativeProjects } from "../lib/nativeProjects";
import { useLocation } from "react-router-dom";
import { type FormEvent, useEffect, useState } from "react";
import {
  Link,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";

import { ApiError } from "../lib/api";
import { createApp } from "../lib/apps";
import { listConfigVariables } from "../lib/configVars";
import type { ConfigVariables } from "../lib/configVars";
import { listOrgEnvironments } from "../lib/settings";
import type { OrgEnvironment } from "../lib/settings";
import {
  fetchTemplate,
  fetchTemplates,
  previewTemplateEffectiveValues,
} from "../lib/templates";
import { ImagePullRules } from "../components/ImagePullRules";
import {
  imageRulesToAppImages,
  imageRulesToComponentImages,
  seedImageRules,
  type ImageRules,
} from "../lib/imageRules";
import {
  getSecretsBackend,
  upsertAppGlobalSecrets,
  upsertAppEnvSecrets,
} from "../lib/secrets";
import {
  KeyValueRows,
  toEntries,
  type KVRow,
} from "../components/KeyValueRows";
import {
  ComposeComponents,
  type ComponentDraft,
  draftsToEnvComponentValues,
  draftsToEnvComponentEnvVars,
  newComponentDraft,
  toComponentCreate,
} from "../components/ComposeComponents";
import type {
  TemplateSummary,
  TemplateDetail,
  TemplateSecretInput,
  SecretRefInput,
  ComponentCreate,
  TemplateImage,
} from "../types";

type Step = "template" | "configure";

// ---------------------------------------------------------------------------
// Main page component
// ---------------------------------------------------------------------------

export function NewService() {
  const { project } = useParams<{ project: string }>();
  const navigate = useNavigate();
  const draft = useLocation().state?.assistantDraft as
    | import("../lib/assistant").AppDraft
    | undefined;
  const [searchParams] = useSearchParams();
  const catalog = useNativeProjects();
  // A stable project ID addresses an existing backing app. Never send
  // that ID to the legacy create-app endpoint, even on a stale deep link.
  const target =
    catalog.mode === "native"
      ? catalog.projects.find(
          (p) => p.id === project && p.sourceProject && p.sourceApp,
        )
      : undefined;

  const [app, setApp] = useState<AppDetail>();
  const [baseConfig, setBaseConfig] = useState<OrgEnvironment>();
  const [picked, pick] = useState("");
  const [quick, setQuick] = useState(false);
  useEffect(() => {
    let live = true;
    async function loadProject() {
      const result =
        target?.sourceProject && target.sourceApp
          ? (await getApp(target.sourceProject, target.sourceApp)).app
          : undefined;
      if (live) setApp(result);
      const org = await listOrgEnvironments().catch(() => undefined);
      const stable = (org?.environments ?? [])
        .filter((o) => o.name !== "preview")
        .sort((a, b) => a.order - b.order);
      const base = result?.environments.find((e) => e.isBase)?.envName;
      if (live) setBaseConfig(stable.find((o) => o.name === base) ?? stable[0]);
    }
    loadProject().catch(() => {
      if (live) setError("Could not load project. Reload to retry.");
    });
    return () => {
      live = false;
    };
  }, [target?.sourceProject, target?.sourceApp]);
  const [serviceName, setServiceName] = useState(
    searchParams.get("name") ?? "",
  );
  const [step, setStep] = useState<Step>("template");
  const [templates, setTemplates] = useState<TemplateSummary[]>([]);
  const [selectedTemplate, setSelectedTemplate] =
    useState<TemplateDetail | null>(null);
  const [loadingTemplates, setLoadingTemplates] = useState(true);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    async function load() {
      try {
        const data = await fetchTemplates();
        // Disabled (retired) templates are listed for admins but must not be
        // offered for new apps — the server enforces this too (422 on create).
        if (cancelled) return;
        const enabled = data.templates.filter((t) => !t.disabled);
        setTemplates(enabled);
        const requested = searchParams.get("template");
        const version = searchParams.get("version");
        if (!draft && requested) {
          if (
            enabled.some(
              (t) =>
                t.name === requested && (!version || t.version === version),
            )
          ) {
            await handleSelectTemplate(requested, version);
          } else
            setError(
              "The template is unavailable or has changed. Choose a current template.",
            );
          return;
        }
        if (draft && draft.project === project && !draft.app) {
          if (
            enabled.some(
              (t) => t.name === draft.template && t.version === draft.version,
            )
          ) {
            await handleSelectTemplate(draft.template, draft.version);
          } else
            setError(
              "The suggested template changed. Choose a current template.",
            );
        }
      } catch (err) {
        if (!cancelled)
          setError(
            err instanceof Error ? err.message : "Failed to load templates",
          );
      } finally {
        if (!cancelled) setLoadingTemplates(false);
      }
    }
    load();
    return () => {
      cancelled = true;
    };
  }, []);

  async function handleSelectTemplate(name: string, expected?: string | null) {
    setLoadingDetail(true);
    setError(null);
    try {
      const detail = await fetchTemplate(name);
      if (expected && detail.version !== expected)
        throw new Error("The template changed. Choose a current template.");
      if (detail.disabled || detail.name !== name)
        throw new Error("Template unavailable.");
      pick(name);
      setSelectedTemplate(detail);
      setStep("configure");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load template");
    } finally {
      setLoadingDetail(false);
    }
  }

  // Start from a blank app: no base template, zero components. The user adds
  // and configures components on the Configure step (each picks its own template).
  function handleStartBlank() {
    setSelectedTemplate(null);
    setError(null);
    setStep("configure");
  }

  if (catalog.mode === "loading") return <p>Loading project…</p>;
  if (catalog.mode === "error") return <p role="alert">{catalog.message}</p>;
  const owner = target ?? catalog.projects.find(p => p.sourceProject === project);
  if (owner && !owner.canManage) return <p role="alert">Project administrator access is required to add services.</p>;
  if (/^project-[a-f0-9]{32}$/.test(project ?? "") && !target) {
    return (
      <p role="alert">
        {"Project unavailable. Return to Projects and select a project."}
      </p>
    );
  }
  if (!project) {
    return (
      <div className="rounded-lg border border-red-200 bg-red-50 p-4">
        <p className="text-sm text-red-700">Project name is required.</p>
      </div>
    );
  }

  const label = target?.displayName || target?.name || project;
  const choice = templates.find((t) => t.name === picked);
  const back = (name: string) => {
    setServiceName(name);
    setStep("template");
    setError(null);
  };
  const busy = loadingTemplates || loadingDetail || !!(target && !app);
  const ready = !!selectedTemplate || step === "configure";
  return (
    <div className="sw-page space-y-5">
      <Link
        className="text-sm text-slate-600"
        to={
          target
            ? nativeProjectPath(target)
            : searchParams.get("workspace") === "1"
              ? "/"
              : "/projects/" + project
        }
      >
        ← Back to{" "}
        {target
          ? label
          : searchParams.get("workspace") === "1"
            ? "Projects"
            : project}
      </Link>
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">
            {target ? "Add service" : "Create a Service"}
          </h1>
          <p className="mt-1 text-slate-500">
            Project <b>{label}</b> · {target?.services.length ?? 0} existing
            services
          </p>
        </div>
        {step === "template" && (
          <div className="flex rounded-xl border border-slate-200 bg-white p-1">
            {["Guided", "Quick add"].map((v, i) => (
              <button
                key={v}
                aria-pressed={quick === !!i}
                className="rounded-lg px-4 py-2 font-medium aria-pressed:bg-blue-700 aria-pressed:text-white"
                onClick={() => setQuick(!!i)}
              >
                {v}
              </button>
            ))}
          </div>
        )}
      </header>
      {error && (
        <p role="alert" className="text-red-700">
          {error}
        </p>
      )}
      {step === "template" && (
        <div className="sw-grid">
          <TemplateStep
            templates={templates}
            quick={quick}
            name={serviceName}
            setName={setServiceName}
            busy={busy}
            picked={picked}
            pick={pick}
            next={() =>
              choice && handleSelectTemplate(choice.name, choice.version)
            }
            blank={target ? undefined : handleStartBlank}
          />
          <Plan
            project={label}
            title={choice?.title}
            version={choice?.version}
            base={baseConfig?.name}
            targets={
              baseConfig &&
              resolveTargets(baseConfig, app?.targetClusters?.[baseConfig.name])
            }
            existing={target?.services.map((s) => s.name)}
          />
        </div>
      )}
      {ready && (
        <div
          hidden={step !== "configure"}
          key={selectedTemplate?.name + ":" + selectedTemplate?.version}
        >
          {target ? (
            app &&
            selectedTemplate && (
              <WorkspaceAddService
                projectName={target.name}
                app={app}
                creation={{
                  template: selectedTemplate.name,
                  version: selectedTemplate.version,
                  component: serviceName,
                  back,
                }}
                onSaved={async () => {
                  catalog.refresh();
                  navigate(nativeProjectPath(target), { replace: true });
                }}
              />
            )
          ) : (
            <ConfigureStep
              project={project}
              initialName={serviceName}
              template={selectedTemplate}
              templates={templates}
              onBack={back}
              navigate={navigate}
            />
          )}
        </div>
      )}
    </div>
  );
}

function TemplateStep({
  templates,
  quick,
  name,
  setName,
  busy,
  picked,
  pick,
  next,
  blank,
}: {
  templates: TemplateSummary[];
  quick: boolean;
  name: string;
  setName: (s: string) => void;
  busy: boolean;
  picked: string;
  pick: (s: string) => void;
  next: () => void;
  blank?: () => void;
}) {
  const [query, search] = useState("");
  const matches = templates.filter(
    (t) =>
      quick ||
      [t.title, t.name, t.category, t.description]
        .join(" ")
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  return (
    <section className="sw-card">
      <Steps step={0} />
      <h2>{quick ? "Quick add" : "Choose a template"}</h2>
      <p className="mb-5 mt-1 text-slate-500">
        Start with the workload you want to run.
      </p>
      {quick ? (
        <div className="grid gap-4 sm:grid-cols-2">
          <label>
            Service name
            <input
              className="mt-2 w-full"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          <label>
            Service template
            <select
              className="mt-2 w-full"
              value={picked}
              onChange={(e) => pick(e.target.value)}
            >
              <option value="">Choose a template</option>
              {templates.map((t) => (
                <option key={t.name} value={t.name}>
                  {t.title} · {t.version}
                </option>
              ))}
            </select>
          </label>
        </div>
      ) : (
        <>
          <input
            className="mb-5 w-full"
            type="search"
            aria-label="Search templates"
            placeholder="Search templates"
            value={query}
            onChange={(e) => search(e.target.value)}
          />
          <div className="grid gap-3 sm:grid-cols-2">
            {matches.map((t) => (
              <button
                key={t.name}
                className="sw-tile"
                aria-pressed={picked === t.name}
                disabled={busy}
                onClick={() => pick(t.name)}
              >
                <WorkloadIcon type={t.category} />
                <span className="flex-1">
                  <b>{t.title || t.name}</b>
                  <small>{t.description || t.category}</small>
                  <small>
                    {t.source} v{t.version}
                  </small>
                </span>
                {picked === t.name ? (
                  <CheckCircle2 className="shrink-0 text-blue-600" size={17} />
                ) : (
                  <Circle size={17} className="shrink-0 text-slate-300" />
                )}
              </button>
            ))}
          </div>
        </>
      )}
      {!matches.length && (
        <p role="status">
          {busy
            ? "Loading templates…"
            : "No matching templates. Try another name or category."}
        </p>
      )}
      <footer className="sw-actions">
        {blank && (
          <button disabled={busy} onClick={blank}>
            Start blank
          </button>
        )}
        <button
          className="sw-primary"
          disabled={busy || !matches.some((t) => t.name === picked)}
          onClick={next}
        >
          Configure service <ArrowRight size={16} />
        </button>
      </footer>
    </section>
  );
}

function ConfigureStep({
  project,
  initialName,
  template,
  templates,
  onBack,
  navigate,
}: {
  project: string;
  initialName: string;
  /** The picked base template, or null for a blank app (add components yourself). */
  template: TemplateDetail | null;
  templates: TemplateSummary[];
  onBack: (name: string) => void;
  navigate: ReturnType<typeof useNavigate>;
}) {
  const appName = project;
  const secretDraft=useServiceSecretDrafts();
  const [secretRefs, setSecretRefs] = useState<Record<string, string>>(() =>
    buildDefaultSecretRefs(template),
  );
  // Optional secret VALUES seeded at create time. Held only in state and flushed
  // to the vault via the /secrets API AFTER the app is created — never sent in
  // the create request, so no plaintext ever reaches Git. app-global applies to
  // every env; secretsByEnv[env] overrides it for that env. Shown only when a
  // secret backend is configured (see secretBackendOn).
  const [secretBackendOn, setSecretBackendOn] = useState(false);
  const [secretsExpanded, setSecretsExpanded] = useState(false);
  const [globalSecrets, setGlobalSecrets] = useState<KVRow[]>([]);
  const [secretsByEnv, setSecretsByEnv] = useState<Record<string, KVRow[]>>({});
  // Non-secret env vars (config vars). Unlike secrets these are committed to Git
  // (the project's ConfigMap), so they ride along in the create request (one atomic
  // publish) rather than a post-create write — no backend gating, always shown.
  const [varsExpanded, setVarsExpanded] = useState(false);
  const [globalVars, setGlobalVars] = useState<KVRow[]>([]);
  const [varsByEnv, setVarsByEnv] = useState<Record<string, KVRow[]>>({});
  // A non-fatal warning when the app was created but some secret writes failed —
  // the app still exists; the user finishes in its Secrets tab.
  const [secretWarning, setSecretWarning] = useState<string | null>(null);
  const [namespaceScope, setNamespaceScope] = useState<"app" | "project">(
    "app",
  );
  const [namespacePattern, setNamespacePattern] = useState("");
  // An app is uniformly a list of components. A picked template seeds the first
  // component; a blank app starts empty. The user can add more (each its own
  // template → multi-source). A single-component app renders single-source.
  const [components, setComponents] = useState<ComponentDraft[]>(() =>
    template
      ? [
          {
            ...newComponentDraft(template, initialName),
            templateVersion: template.version,
          },
        ]
      : [],
  );
  const [cdManaged, setCdManaged] = useState(false);
  // CD image discovery + per-unique-image pull rules for the base deploy env. Images
  // are auto-detected from each component's template + values (live), stamped with
  // their owning component, then edited per unique repository.
  const [discoveredImages, setDiscoveredImages] = useState<TemplateImage[]>([]);
  const [imageRules, setImageRules] = useState<ImageRules>({});
  const [imagesLoading, setImagesLoading] = useState(false);
  // Delivery mode, defaulted from the template (a valkey/redis/postgres template
  // declares "direct"); the user can override. "direct" skips Kargo/promotion.
  const [deliveryMode, setDeliveryMode] = useState<string>(
    template?.deliveryMode === "direct" ? "direct" : "pipeline",
  );
  const isDirect = deliveryMode === "direct";
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [configVars, setConfigVars] = useState<ConfigVariables | null>(null);

  // Org environments — drives the "Deployment targets" panel.
  const [orgEnvs, setOrgEnvs] = useState<OrgEnvironment[]>([]);
  const [loadingEnvs, setLoadingEnvs] = useState(true);
  const base = [...orgEnvs].sort((a, b) => a.order - b.order)[0];
  const baseEnv = base?.name ?? "";
  const plan = usePlacement(base);

  // Discover CD images across components for the base deploy env (one preview per
  // component, reflecting its live values), stamping the owning component for
  // composed apps. Debounced; pipeline apps only.
  const compsImgKey = components
    .map(
      (c) =>
        `${c.name}:${c.template}:${JSON.stringify(c.envValues[baseEnv] ?? {})}`,
    )
    .join("|");
  useEffect(() => {
    if (isDirect || !baseEnv || components.length === 0) {
      setDiscoveredImages([]);
      return;
    }
    const composed = components.length > 1;
    let cancelled = false;
    setImagesLoading(true);
    const handle = setTimeout(() => {
      Promise.all(
        components.map((c) =>
          c.template
            ? previewTemplateEffectiveValues(
                c.template,
                baseEnv,
                "",
                { defaultValues: c.envValues[baseEnv] ?? {} },
                false, // preview
                true, // asComponentOverlay (merge stored platform override)
                false, // skipChart — need chart defaults to detect the image block
              )
                .then((res) =>
                  (res.discoveredImages ?? []).map((img) => ({
                    ...img,
                    component: composed ? c.name.trim() : undefined,
                  })),
                )
                .catch(() => [] as TemplateImage[])
            : Promise.resolve([] as TemplateImage[]),
        ),
      ).then((lists) => {
        if (cancelled) return;
        setDiscoveredImages(lists.flat());
        setImagesLoading(false);
      });
    }, 400);
    return () => {
      cancelled = true;
      clearTimeout(handle);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [compsImgKey, baseEnv, isDirect]);

  // Seed per-unique-image rules from discovery (inherit-from-template defaults at
  // create) — add newly-discovered repos, drop gone ones, keep the user's edits.
  useEffect(() => {
    setImageRules((cur) => {
      const seeded = seedImageRules(discoveredImages, {});
      const next: ImageRules = {};
      for (const repo of Object.keys(seeded)) {
        next[repo] = repo in cur ? cur[repo]! : seeded[repo]!;
      }
      return next;
    });
  }, [discoveredImages]);

  useEffect(() => {
    listConfigVariables(project)
      .then(setConfigVars)
      .catch(() => setConfigVars({ platform: [], vars: [] }));
    listOrgEnvironments()
      .then((res) =>
        setOrgEnvs(
          (res.environments ?? []).filter((e) => e.name !== "preview"),
        ),
      )
      .catch(() => setOrgEnvs([]))
      .finally(() => setLoadingEnvs(false));
    // Only offer secret-value entry when a backend is provisioned to receive it —
    // otherwise the post-create upsert would just fail. Mirrors AppDetail hiding
    // the editor when there is no backend.
    getSecretsBackend()
      .then((cfg) => setSecretBackendOn(!!cfg.type && cfg.type !== "none"))
      .catch(() => setSecretBackendOn(false));
  }, [project]);

  function updateSecretRef(name: string, ref: string) {
    setSecretRefs((prev) => ({ ...prev, [name]: ref }));
  }

  // Set once createApp succeeds so a resubmit (e.g. after a partial secret-write
  // failure) retries the secrets instead of trying to create the app again.
  const [createdName, setCreatedName] = useState<string | null>(null);
  // The scope labels whose secret write failed, so "Retry secrets" re-runs only
  // those (against the current, possibly-edited row values).
  const [failedScopes, setFailedScopes] = useState<string[]>([]);

  const catalog = useNativeProjects();
  function finishAndGo(name: string) {
    catalog.refresh();
    // Resolve the new IDs from the refreshed catalog, including after a secret retry.
    const service =
      components.length === 1 ? components[0]?.name.trim() : undefined;
    const search = service
      ? "?" + new URLSearchParams({ component: service })
      : "";
    navigate(
      `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(name)}${search}`,
      { replace: true },
    );
  }

  // flushSecrets writes the seeded values to the vault AFTER the app exists (its
  // publish already ensured the vault items). When `only` is given, just those
  // scope labels are (re)written. Returns the labels whose write failed — the app
  // is created regardless, so failures are non-fatal.
  async function flushSecrets(
    name: string,
    only?: Set<string>,
  ): Promise<string[]> {
    const jobs: Array<{ label: string; run: () => Promise<void> }> = [];
    const want = (label: string) => !only || only.has(label);
    const g = toEntries(globalSecrets);
    if (Object.keys(g).length > 0 && want("global")) {
      jobs.push({
        label: "global",
        run: () => upsertAppGlobalSecrets(project, name, g),
      });
    }
    for (const [env, rows] of Object.entries(secretsByEnv)) {
      const e = toEntries(rows);
      if (Object.keys(e).length > 0 && want(env)) {
        jobs.push({
          label: env,
          run: () => upsertAppEnvSecrets(project, name, env, e),
        });
      }
    }
    const results = await Promise.allSettled(jobs.map((j) => j.run()));
    return jobs
      .filter((_, i) => results[i]?.status === "rejected")
      .map((j) => j.label);
  }

  // runSecretFlush writes secrets (optionally only `only` scopes) and then either
  // navigates to the app on full success, or records the still-failing scopes and
  // stays on the page so the user can fix values and retry. Assumes submitting is
  // already set; clears it only when staying on the page.
  async function runSecretFlush(name: string, only?: Set<string>) {
    const failed = await flushSecrets(name, only);
    if(!await secretDraft.flush(project,name))failed.push("service secrets");
    if (failed.length > 0) {
      setFailedScopes(failed);
      setSecretWarning(
        `Services for "${name}" were created, but secrets for ${failed.join(", ")} couldn't be saved. Fix the values and press "Retry secrets".`,
      );
      setSubmitting(false);
      return;
    }
    setFailedScopes([]);
    setSecretWarning(null);
    finishAndGo(name);
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();

    // App already created on a prior submit (partial secret failure) — don't
    // re-create; retry the failing secret scopes against the current values.
    if (createdName) {
      setSubmitting(true);
      setError(null);
      await runSecretFlush(createdName, new Set(failedScopes));
      return;
    }

    if (!baseEnv) {
      setError("A deployment environment is required to save service values.");
      return;
    }
    if (plan.invalid) {
      setError("Select at least one cluster or choose Environment default.");
      return;
    }
    // An app is always a list of components. Validate every row.
    if (components.length === 0) {
      setError("Add at least one service.");
      return;
    }
    if (components.some((c) => Object.values(c.envValuesError).some(Boolean))) {
      setError("Fix the service values YAML before creating the service.");
      return;
    }
    const names = new Set<string>();
    for (const c of components) {
      const nm = c.name.trim();
      if (!nm) {
        setError("Every service needs a name.");
        return;
      }
      if (!/^[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(nm)) {
        setError(
          `Service "${nm}" name must be lowercase letters, numbers, and hyphens (2-63 chars).`,
        );
        return;
      }
      if (names.has(nm)) {
        setError(`Duplicate service name "${nm}".`);
        return;
      }
      names.add(nm);
      if (!c.template) {
        setError(`Service "${nm}" needs a template.`);
        return;
      }
    }

    setError(null);
    if(secretDraft.items.some(item=>!names.has(item.service))){
      setError("A service with pending secrets was renamed or removed. Discard those secrets or restore the name.");
      return;
    }
    if (!plan.review) {
      plan.show(true);
      return;
    }
    setSubmitting(true);
    const secretRefList: SecretRefInput[] = [];
    for (const si of template?.secretInputs ?? []) {
      const ref = secretRefs[si.name]?.trim();
      if (ref) secretRefList.push({ name: si.name, secretRef: ref });
    }

    // Send one ComponentCreate per row; the first component's template is the
    // app-level "primary". A 1-component app renders single-source. For a blank
    // app there is no base template — the first component's template is used.
    // CD image bindings from the per-unique-image rules (pipeline apps only).
    // Composed → per-component images; single-source → app-level images. Fanned out
    // by repository. Untouched declared images are sent explicitly (same result as
    // the backend's inherit-from-template default).
    const composed = components.length > 1;
    const componentImagesMap =
      !isDirect && composed
        ? imageRulesToComponentImages(
            discoveredImages,
            imageRules,
            components.map((c) => c.name.trim()),
          )
        : {};
    const componentsPayload: ComponentCreate[] = components.map((c) => {
      const base = toComponentCreate(c);
      if (!isDirect && composed) {
        const imgs = componentImagesMap[c.name.trim()] ?? [];
        return { ...base, images: imgs.length > 0 ? imgs : undefined };
      }
      return base;
    });
    const appImages =
      !isDirect && !composed
        ? imageRulesToAppImages(discoveredImages, imageRules)
        : [];
    const templateName = components[0]?.template ?? template?.name ?? "";

    // Non-secret env vars ride along in the create request (committed to Git in
    // the same publish). Only include non-empty scopes so the payload stays lean.
    const globalVarsMap = toEntries(globalVars);
    const envConfig =
      Object.keys(globalVarsMap).length > 0
        ? { vars: globalVarsMap }
        : undefined;
    const envConfigByEnv: Record<string, { vars: Record<string, string> }> = {};
    for (const [env, rows] of Object.entries(varsByEnv)) {
      const vars = toEntries(rows);
      if (Object.keys(vars).length > 0) envConfigByEnv[env] = { vars };
    }

    try {
      await createApp(project, {
        name: appName,
        serviceApplications: true,
        displayName:
          catalog.mode === "native"
            ? catalog.projects.find(
                (p) => p.sourceProject === project && !p.sourceApp,
              )?.displayName
            : undefined,
        template: templateName,
        components: componentsPayload,
        values: {},
        images: appImages.length > 0 ? appImages : undefined,
        secretRefs: secretRefList,
        namespaceScope: namespaceScope !== "app" ? namespaceScope : undefined,
        namespacePattern: namespacePattern.trim() || undefined,
        cd: !isDirect && cdManaged ? { managed: true } : undefined,
        deliveryMode,
        envConfig,
        envConfigByEnv:
          Object.keys(envConfigByEnv).length > 0 ? envConfigByEnv : undefined,
        ...plan.patch,
        // Per-env component values for the base deploy env (the only env a new app
        // deploys to). Other envs are set later via each component's card.
        envComponentValues: (() => {
          const v = baseEnv
            ? draftsToEnvComponentValues(components, [baseEnv])
            : {};
          return Object.keys(v).length > 0 ? v : undefined;
        })(),
        // Component variables authored in the wizard land in the base env too.
        envComponentEnvVars: (() => {
          const v = baseEnv
            ? draftsToEnvComponentEnvVars(components, [baseEnv])
            : {};
          return Object.keys(v).length > 0 ? v : undefined;
        })(),
      });
    } catch (err) {
      setError(
        err instanceof ApiError ? err.message : "Could not reach the server.",
      );
      setSubmitting(false);
      return;
    }

    // App exists now — record it so a resubmit retries secrets (or navigates)
    // instead of re-creating.
    setCreatedName(appName);

    // Seed any secret values directly into the vault (never in the create
    // request / Git), then navigate. A failure is non-fatal: the app is created,
    // so runSecretFlush keeps the user here with a "Retry secrets" action rather
    // than losing the app.
    await runSecretFlush(appName);
  }

  return (
    <form
      onSubmit={handleSubmit}
      onKeyDown={(event) => {
        if (
          event.key === "Enter" &&
          event.target instanceof HTMLInputElement &&
          event.target.type !== "submit"
        )
          event.preventDefault();
      }}
      className="space-y-8"
    >
      <div className="sw-grid">
        <aside className="space-y-3 lg:col-start-2 lg:row-start-1">
          <Plan
            title={template?.title}
            version={template?.version}
            draft={components[0]}
            targets={plan.resolved}
            base={baseEnv}
            project={project}
          />
          <p className="text-sm text-slate-600">
            {isDirect
              ? "Direct delivery uses each environment’s own values."
              : "Choose higher environment targets in service settings or during promotion."}
          </p>
        </aside>
        <div className="sw-editor space-y-5 lg:col-start-1 lg:row-start-1">
          <Steps step={plan.review ? 2 : 1} />
          {plan.review && (
            <ServiceReview
              drafts={components}
              base={baseEnv}
              projectVars={[
                ...Object.keys(toEntries(globalVars)),
                ...Object.keys(toEntries(varsByEnv[baseEnv] ?? [])),
              ]}
            />
          )}
          {(plan.review || secretDraft.items.some(item=>!components.some(c=>c.name.trim()===item.service)))&&secretDraft.summary&&<p className="break-all text-sm">Service secrets · {secretDraft.summary} {!createdName&&<button type="button" className="text-blue-700" onClick={secretDraft.clear}>Discard secrets</button>}</p>}
          {plan.review && plan.panel}
          <div hidden={plan.review && !createdName} className="space-y-6">
            <div>
              {template && (
                <div className="sw-banner">
                  <WorkloadIcon type={template.category} />
                  <b className="flex-1">
                    {template.title} · v{template.version}
                  </b>
                  <button
                    type="button"
                    onClick={() => onBack(components[0]?.name ?? "")}
                  >
                    Change template
                  </button>
                </div>
              )}
              <h2>Configure service</h2>
              {baseEnv ? (
                <ComposeComponents
                  secretDraft={secretDraft}
                  projectName={project}
                  service
                  wizard={!!template}
                  startWithValues={!!template}
                  focusedIndex={template ? 0 : null}
                  templates={templates}
                  components={components}
                  onChange={setComponents}
                  configVars={configVars}
                  environments={[baseEnv]}
                />
              ) : (
                <p>
                  {loadingEnvs
                    ? "Loading deployment environments…"
                    : "No deployment environment available. Check organization settings and reload."}
                </p>
              )}
            </div>

            {!plan.review && plan.panel}
            <details className="space-y-5 rounded-xl border border-slate-200 bg-white p-4">
              <summary className="cursor-pointer font-medium text-slate-800">
                Advanced · Namespace and delivery
              </summary>
              {/* Namespace settings */}
              <FormSection title="Namespace">
                <p className="mb-3 text-xs text-gray-400">
                  Control where this project's workloads are deployed. Leave
                  blank to inherit org/project defaults.
                </p>
                <div className="space-y-3">
                  {/* Scope toggle */}
                  <div className="flex gap-3">
                    {(["app", "project"] as const).map((scope) => (
                      <label
                        key={scope}
                        className={`flex flex-1 cursor-pointer items-center gap-2 rounded-lg border p-3 text-sm transition-colors ${
                          namespaceScope === scope
                            ? "border-indigo-200 bg-indigo-50"
                            : "border-gray-200 hover:bg-gray-50"
                        }`}
                      >
                        <input
                          type="radio"
                          name="ns-scope"
                          value={scope}
                          checked={namespaceScope === scope}
                          onChange={() => {
                            setNamespaceScope(scope);
                            setNamespacePattern("");
                          }}
                          className="mt-0.5"
                        />
                        <div>
                          <span className="font-medium text-gray-900">
                            {scope === "app"
                              ? "Dedicated namespace"
                              : "Project namespace"}
                          </span>
                          <p className="text-xs text-gray-400">
                            {scope === "app"
                              ? "Each project and environment gets its own isolated namespace (default)"
                              : "Use the shared namespace for this project"}
                          </p>
                        </div>
                      </label>
                    ))}
                  </div>

                  {/* Pattern override — only when scope=app */}
                  {namespaceScope === "app" && (
                    <div>
                      <label className="mb-1 block text-xs font-medium text-gray-700">
                        Namespace pattern{" "}
                        <span className="font-normal text-gray-400">
                          (optional — overrides org/project default)
                        </span>
                      </label>
                      <input
                        type="text"
                        className="w-full max-w-2xl rounded-lg border border-gray-300 px-3 py-2 text-sm font-mono focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                        placeholder="e.g. {project}-{app}-{env}  or  {project}-{app}"
                        value={namespacePattern}
                        onChange={(e) => setNamespacePattern(e.target.value)}
                      />
                      <p className="mt-1 text-xs text-gray-400">
                        Tokens: <code className="font-mono">{"{org}"}</code>,{" "}
                        <code className="font-mono">{"{project}"}</code>,{" "}
                        <code className="font-mono">{"{app}"}</code>,{" "}
                        <code className="font-mono">{"{env}"}</code>
                      </p>
                      {namespacePattern.trim() && (
                        <p className="mt-1 text-xs text-gray-400">
                          Preview:{" "}
                          <code className="font-mono text-gray-700">
                            {namespacePattern
                              .replace("{org}", "myorg")
                              .replace("{project}", project)
                              .replace("{app}", appName || "myapp")
                              .replace("{env}", "staging")}
                          </code>
                        </p>
                      )}
                    </div>
                  )}
                </div>
              </FormSection>

              {/* Delivery */}
              <FormSection title="Delivery">
                <div className="space-y-2">
                  <label className="flex items-start gap-2 text-sm text-gray-700">
                    <input
                      type="radio"
                      name="deliveryMode"
                      checked={!isDirect}
                      onChange={() => setDeliveryMode("pipeline")}
                      className="mt-1 h-4 w-4 border-gray-300"
                    />
                    <span>
                      <span className="font-medium">Pipeline</span>
                      <span className="block text-xs text-gray-400">
                        CI builds the image; Kargo watches it and you promote
                        staging→prod. For your own services.
                      </span>
                    </span>
                  </label>
                  <label className="flex items-start gap-2 text-sm text-gray-700">
                    <input
                      type="radio"
                      name="deliveryMode"
                      checked={isDirect}
                      onChange={() => setDeliveryMode("direct")}
                      className="mt-1 h-4 w-4 border-gray-300"
                    />
                    <span>
                      <span className="font-medium">Direct (from values)</span>
                      <span className="block text-xs text-gray-400">
                        Deploy each environment straight from its values — no
                        Kargo, no promotion. For off-the-shelf software (valkey,
                        redis, postgres) with a pinned image tag.
                      </span>
                    </span>
                  </label>
                </div>

                {!isDirect && (
                  <div className="mt-4 border-t border-gray-100 pt-4">
                    <label className="flex items-center gap-2 text-sm font-medium text-gray-700">
                      <input
                        type="checkbox"
                        checked={cdManaged}
                        onChange={(e) => setCdManaged(e.target.checked)}
                        className="h-4 w-4 rounded border-gray-300"
                      />
                      Image tag managed by Kargo
                    </label>
                    <p className="mt-1 text-xs text-gray-400">
                      When enabled, Kargo owns the image tag: it commits the
                      discovered/promoted tag and re-publishing preserves it
                      instead of resetting to your overrides. The tag you set in
                      values acts only as the initial seed.
                    </p>

                    {/* Per-unique-image CD pull rules for the base deploy env, so Kargo is
                configured (and healthy) from create — no post-create step. */}
                    <div className="mt-4">
                      <p className="text-sm font-medium text-gray-700">
                        Images (CD pull)
                      </p>
                      <p className="mb-3 mt-1 text-xs text-gray-400">
                        Auto-detected from service templates and values
                        {baseEnv ? ` for ${baseEnv}` : ""}. One rule per unique
                        image — declared images are watched by default; refine
                        below.
                      </p>
                      <ImagePullRules
                        discovered={discoveredImages}
                        rules={imageRules}
                        onChange={setImageRules}
                        loading={imagesLoading}
                      />
                    </div>
                  </div>
                )}
              </FormSection>
            </details>
            {/* Secret inputs (from the base template, if any) */}
            {(template?.secretInputs.length ?? 0) > 0 && (
              <FormSection title="Secrets">
                <p className="mb-4 text-xs text-gray-400">
                  Reference existing Kubernetes Secrets. Values are never stored
                  in Git.
                </p>
                <div className="space-y-5">
                  {template?.secretInputs.map((si) => (
                    <SecretField
                      key={si.name}
                      input={si}
                      value={secretRefs[si.name] ?? ""}
                      onChange={(val) => updateSecretRef(si.name, val)}
                    />
                  ))}
                </div>
              </FormSection>
            )}

            {/* Environment variables (optional) — non-secret config vars. Committed to
          Git with the app (one atomic publish), so they go in the create request.
          Always available; no secret backend needed. */}
            <FormSection title="Environment variables (optional)">
              {!varsExpanded ? (
                <button
                  type="button"
                  onClick={() => setVarsExpanded(true)}
                  className="rounded-md border border-dashed border-gray-300 px-3 py-1.5 text-xs font-medium text-gray-600 hover:border-gray-400 hover:text-gray-900"
                >
                  + Add environment variables
                </button>
              ) : (
                <div className="space-y-6">
                  <p className="text-xs text-gray-400">
                    Non-secret config values (the project's ConfigMap),
                    committed to Git with the service. You can change them later
                    in the project's Variables tab. For secrets, use the section
                    below.
                  </p>
                  <div>
                    <p className="mb-2 text-sm font-medium text-gray-700">
                      All environments
                    </p>
                    <KeyValueRows
                      rows={globalVars}
                      onChange={setGlobalVars}
                      addLabel="Add variable"
                      keyPlaceholder="VAR_NAME"
                    />
                  </div>
                  {[...orgEnvs]
                    .sort((a, b) => a.order - b.order)
                    .map((env) => (
                      <div key={env.name}>
                        <p className="mb-2 text-sm font-medium text-gray-700">
                          {env.displayName || env.name}{" "}
                          <span className="text-xs font-normal text-gray-400">
                            · overrides this env only
                          </span>
                        </p>
                        <KeyValueRows
                          rows={varsByEnv[env.name] ?? []}
                          onChange={(rows) =>
                            setVarsByEnv((prev) => ({
                              ...prev,
                              [env.name]: rows,
                            }))
                          }
                          addLabel="Add variable"
                          keyPlaceholder="VAR_NAME"
                        />
                      </div>
                    ))}
                </div>
              )}
            </FormSection>

            {/* Secret values (optional) — written straight to the vault after create,
          never to the create request or Git. Shown only with a backend. */}
            {secretBackendOn && (
              <FormSection title="Secret values (optional)">
                {!secretsExpanded ? (
                  <button
                    type="button"
                    onClick={() => setSecretsExpanded(true)}
                    className="rounded-md border border-dashed border-gray-300 px-3 py-1.5 text-xs font-medium text-gray-600 hover:border-gray-400 hover:text-gray-900"
                  >
                    + Add secret values now
                  </button>
                ) : (
                  <div className="space-y-6">
                    <p className="text-xs text-gray-400">
                      Values go straight to the secret vault after the service
                      is created — never into the create request or Git. You can
                      also add or change them later in Variables & secrets.
                    </p>
                    <div>
                      <p className="mb-2 text-sm font-medium text-gray-700">
                        All environments
                      </p>
                      <KeyValueRows
                        rows={globalSecrets}
                        onChange={setGlobalSecrets}
                        addLabel="Add secret"
                        keyPlaceholder="SECRET_KEY"
                        masked
                      />
                    </div>
                    {[...orgEnvs]
                      .sort((a, b) => a.order - b.order)
                      .map((env) => (
                        <div key={env.name}>
                          <p className="mb-2 text-sm font-medium text-gray-700">
                            {env.displayName || env.name}{" "}
                            <span className="text-xs font-normal text-gray-400">
                              · overrides this env only
                            </span>
                          </p>
                          <KeyValueRows
                            rows={secretsByEnv[env.name] ?? []}
                            onChange={(rows) =>
                              setSecretsByEnv((prev) => ({
                                ...prev,
                                [env.name]: rows,
                              }))
                            }
                            addLabel="Add secret"
                            keyPlaceholder="SECRET_KEY"
                            masked
                          />
                        </div>
                      ))}
                  </div>
                )}
              </FormSection>
            )}
          </div>
          {/* Non-fatal: app was created but some secret writes failed. */}
          {secretWarning && (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3">
              <p className="text-sm text-amber-800">{secretWarning}</p>
            </div>
          )}

          {/* Error */}
          {error && (
            <div className="rounded-lg border border-red-200 bg-red-50 px-4 py-3">
              <p className="text-sm text-red-700">{error}</p>
            </div>
          )}

          {/* Actions */}
          <div className="sw-actions">
            <button
              type="button"
              disabled={submitting}
              onClick={
                plan.review && !createdName
                  ? () => plan.show(false)
                  : () => onBack(components[0]?.name ?? "")
              }
              className="rounded-md px-4 py-2 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900"
            >
              Back
            </button>
            <div className="flex items-center gap-3">
              {/* Escape hatch once the app exists: skip the failing secrets and go
              finish them in the app's Secrets tab. */}
              {createdName && (
                <button
                  type="button"
                  disabled={submitting}
                  onClick={() => finishAndGo(createdName)}
                  className="rounded-md px-4 py-2 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-50"
                >
                  Go to project
                </button>
              )}
              <button
                type="submit"
                disabled={
                  submitting ||
                  (!createdName && (plan.invalid || imagesLoading))
                }
                className="rounded-lg bg-blue-700 px-6 py-2 text-sm font-medium text-white transition-colors hover:bg-gray-800 focus:outline-none focus:ring-2 focus:ring-gray-900 focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {createdName
                  ? submitting
                    ? "Retrying…"
                    : "Retry secrets"
                  : submitting
                    ? "Creating…"
                    : plan.review
                      ? "Create Service"
                      : "Review service"}
              </button>
            </div>
          </div>
        </div>
      </div>
    </form>
  );
}

// ---------------------------------------------------------------------------
// Secret ref field
// ---------------------------------------------------------------------------

function SecretField({
  input,
  value,
  error,
  onChange,
}: {
  input: TemplateSecretInput;
  value: string;
  error?: string;
  onChange: (val: string) => void;
}) {
  const id = `secret-${input.name}`;
  const borderCls = error
    ? "border-red-300 focus:border-red-500 focus:ring-red-500"
    : "border-gray-300 focus:border-gray-900 focus:ring-gray-900";

  return (
    <div>
      <div className="flex items-center gap-2">
        <svg
          className="h-4 w-4 text-amber-500"
          fill="none"
          viewBox="0 0 24 24"
          stroke="currentColor"
          strokeWidth={2}
        >
          <path
            strokeLinecap="round"
            strokeLinejoin="round"
            d="M16.5 10.5V6.75a4.5 4.5 0 1 0-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 0 0 2.25-2.25v-6.75a2.25 2.25 0 0 0-2.25-2.25H6.75a2.25 2.25 0 0 0-2.25 2.25v6.75a2.25 2.25 0 0 0 2.25 2.25Z"
          />
        </svg>
        <label htmlFor={id} className="block text-sm font-medium text-gray-700">
          {input.title}
        </label>
      </div>
      {input.description && (
        <p className="mt-0.5 text-xs text-gray-400">{input.description}</p>
      )}
      <input
        id={id}
        type="text"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={input.secretRef || "secret-name.key"}
        className={`mt-1.5 block w-full max-w-2xl rounded-md border px-3 py-2 font-mono text-sm shadow-sm transition-colors focus:outline-none focus:ring-1 ${borderCls}`}
      />
      <p className="mt-1 text-xs text-gray-400">
        Format:{" "}
        <code className="rounded bg-gray-100 px-1 py-0.5">secret-name.key</code>
      </p>
      {error && <p className="mt-1 text-xs text-red-600">{error}</p>}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Form section wrapper
// ---------------------------------------------------------------------------

function FormSection({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <div>
      <h2 className="text-lg font-semibold text-gray-900">{title}</h2>
      <div className="mt-4">{children}</div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function buildDefaultSecretRefs(
  tmpl: TemplateDetail | null,
): Record<string, string> {
  const refs: Record<string, string> = {};
  for (const si of tmpl?.secretInputs ?? []) {
    refs[si.name] = si.secretRef;
  }
  return refs;
}
