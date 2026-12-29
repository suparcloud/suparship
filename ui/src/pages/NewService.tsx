import { UseTemplate } from "../components/TemplateJourney";
import { nativeProjectPath, useNativeProjects } from "../lib/nativeProjects";
import { useLocation } from "react-router-dom";
import { type FormEvent, useEffect, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";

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
  const draft = useLocation().state?.assistantDraft as import("../lib/assistant").AppDraft | undefined;
  const [searchParams] = useSearchParams();
  const catalog = useNativeProjects();
  // A stable project ID addresses an existing backing app. Never send
  // that ID to the legacy create-app endpoint, even on a stale deep link.
  const target = catalog.mode === "native"
    ? catalog.projects.find(p => p.id === project && p.sourceProject && p.sourceApp)
    : undefined;

  const [serviceName, setServiceName] = useState("");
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
        const enabled = data.templates.filter(t => !t.disabled);
        setTemplates(enabled);
        const requested = searchParams.get("template");
        const version = searchParams.get("version");
        if (!draft && requested) {
          if (enabled.some(t => t.name === requested && (!version || t.version === version))) {
            await handleSelectTemplate(requested, version);
          } else setError("The template is unavailable or has changed. Choose a current template.");
          return;
        }
        if (draft && draft.project === project && !draft.app) {
          if (enabled.some(t => t.name === draft.template && t.version === draft.version)) {
            await handleSelectTemplate(draft.template, draft.version);
          } else setError("The suggested template changed. Choose a current template.");
        }
      } catch (err) {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load templates");
      } finally {
        if (!cancelled) setLoadingTemplates(false);
      }
    }
    load();
    return () => { cancelled = true; };
  }, []);

  async function handleSelectTemplate(name: string, expected?: string | null) {
    setLoadingDetail(true);
    setError(null);
    try {
      const detail = await fetchTemplate(name);
      if (expected && detail.version !== expected) throw new Error("The template changed. Choose a current template.");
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
  if (/^project-[a-f0-9]{32}$/.test(project ?? "") && !target) {
    return <p role="alert">{"Project unavailable. Return to Projects and select a project."}</p>;
  }
  if (!project) {
    return (
      <div className="rounded-lg border border-red-200 bg-red-50 p-4">
        <p className="text-sm text-red-700">Project name is required.</p>
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-5xl space-y-6">
      {/* Breadcrumb */}
      <Link
        to={target ? nativeProjectPath(target) : searchParams.get("workspace") === "1" ? "/" : `/projects/${project}`}
        className="inline-flex items-center gap-1 text-sm text-gray-500 transition-colors hover:text-gray-700"
      >
        &larr; Back to {target ? target.displayName || target.name : searchParams.get("workspace") === "1" ? "Projects" : project}
      </Link>

      {/* Header */}
      <div>
        <h1 className="text-2xl font-semibold text-gray-900">
          {target ? "Add service" : "Create a Service"}
        </h1>
        <p className="mt-1 text-sm text-gray-500">
          Choose a template and configure your service for{" "}
          <span className="font-medium text-gray-700">{target?.displayName || target?.name || project}</span>.
        </p>
      </div>

      {/* Steps indicator */}
      <StepIndicator current={step} />

      {/* Error */}
      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 px-4 py-3">
          <p className="text-sm text-red-700">{error}</p>
        </div>
      )}

      {/* Step content */}
      {step === "template" && (
        <TemplateStep
          templates={templates}
          loading={loadingTemplates || loadingDetail}
          onSelect={handleSelectTemplate}
          onSelectBlank={target ? undefined : handleStartBlank}
        />
      )}

      {step === "configure" && (target ? (
        <>
          <div className="flex items-center justify-between">
            <h2 className="font-semibold">{selectedTemplate?.title} · {selectedTemplate?.version}</h2>
            <button type="button" className="text-sm text-blue-700" onClick={() => setStep("template")}>Change template</button>
          </div>
          {selectedTemplate && <UseTemplate template={selectedTemplate} fixedProject={target.id} name={serviceName} onNameChange={setServiceName} />}
        </>
      ) : (
        <ConfigureStep
          project={project}
          template={selectedTemplate}
          templates={templates}
          onBack={() => setStep("template")}
          navigate={navigate}
        />
      ))}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Step indicator
// ---------------------------------------------------------------------------

function StepIndicator({ current }: { current: Step }) {
  const steps = [
    { key: "template", label: "Choose template" },
    { key: "configure", label: "Configure Service" },
  ] as const;

  return (
    <div className="flex items-center gap-3">
      {steps.map((s, i) => {
        const isActive = s.key === current;
        const isPast =
          current === "configure" && s.key === "template";
        return (
          <div key={s.key} className="flex items-center gap-3">
            {i > 0 && (
              <div
                className={`h-px w-8 ${isPast ? "bg-gray-900" : "bg-gray-200"}`}
              />
            )}
            <div className="flex items-center gap-2">
              <div
                className={`flex h-6 w-6 items-center justify-center rounded-full text-xs font-semibold ${
                  isActive
                    ? "bg-gray-900 text-white"
                    : isPast
                      ? "bg-gray-900 text-white"
                      : "bg-gray-100 text-gray-400"
                }`}
              >
                {isPast ? (
                  <svg className="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={3}>
                    <path strokeLinecap="round" strokeLinejoin="round" d="m4.5 12.75 6 6 9-13.5" />
                  </svg>
                ) : (
                  i + 1
                )}
              </div>
              <span
                className={`text-sm font-medium ${
                  isActive || isPast ? "text-gray-900" : "text-gray-400"
                }`}
              >
                {s.label}
              </span>
            </div>
          </div>
        );
      })}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Step 1: Template selection
// ---------------------------------------------------------------------------

const categoryStyle: Record<string, string> = {
  web: "bg-blue-50 text-blue-600",
  worker: "bg-purple-50 text-purple-600",
  api: "bg-emerald-50 text-emerald-600",
  data: "bg-amber-50 text-amber-600",
};

function TemplateStep({
  templates,
  loading,
  onSelect,
  onSelectBlank,
}: {
  templates: TemplateSummary[];
  loading: boolean;
  onSelect: (name: string, version: string) => void;
  onSelectBlank?: () => void;
}) {
  const [filter, setFilter] = useState("");
  if (loading) {
    return (
      <div className="grid gap-3 sm:grid-cols-2">
        {[1, 2, 3, 4].map((n) => (
          <div key={n} className="h-28 animate-pulse rounded-xl bg-gray-50" />
        ))}
      </div>
    );
  }

  if (templates.length === 0) {
    return (
      <div className="rounded-xl border border-dashed border-gray-300 bg-white px-6 py-12 text-center">
        <p className="text-sm text-gray-500">
          No templates available. Start the server with{" "}
          <code className="rounded bg-gray-100 px-1.5 py-0.5 text-xs font-mono">
            --templates-dir
          </code>{" "}
          to load templates.
        </p>
      </div>
    );
  }

  const matches = templates.filter(t =>
    [t.name, t.title, t.category, t.description].join(" ").toLowerCase().includes(filter.trim().toLowerCase()),
  );
  return (
    <div className="space-y-4">
      <input type="search" aria-label="Search templates" placeholder="Search templates by name or category"
        className="w-full rounded-lg border border-slate-200 bg-white px-4 py-2 text-sm" value={filter}
        onChange={event => setFilter(event.target.value)} />
      {matches.length === 0 && <p role="status">No matching templates. Try another name or category.</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        {matches.map((t) => {
          const catCls = categoryStyle[t.category] ?? "bg-gray-50 text-gray-500";
          return (
            <button
              key={t.name}
              type="button"
              onClick={() => onSelect(t.name, t.version)}
              className="group rounded-xl border border-gray-200 bg-white p-4 text-left transition-all hover:border-gray-300 hover:shadow-md"
            >
              <div className="flex items-center justify-between">
                <span
                  className={`inline-block rounded-full px-2.5 py-0.5 text-xs font-medium capitalize ${catCls}`}
                >
                  {t.category}
                </span>
                <span className="text-xs text-gray-400">v{t.version}</span>
              </div>
              <h3 className="mt-2 text-sm font-semibold text-gray-900 group-hover:text-gray-700">
                {t.title}
                {t.source && (
                  <span
                    className="ml-2 rounded-full bg-gray-100 px-2 py-0.5 align-middle text-[11px] font-medium text-gray-500"
                    title={`Synced from source "${t.source}"`}
                  >
                    {t.source}
                  </span>
                )}
              </h3>
              {t.description && (
                <p className="mt-1 text-xs leading-relaxed text-gray-500 line-clamp-2">
                  {t.description}
                </p>
              )}
            </button>
          );
        })}
      </div>

      {/* Start blank: skip picking a base template and add components yourself. */}
      {onSelectBlank && <button
        type="button"
        onClick={onSelectBlank}
        className="flex w-full items-center justify-center gap-2 rounded-xl border border-dashed border-gray-300 bg-white px-4 py-4 text-sm font-medium text-gray-500 transition-colors hover:border-gray-400 hover:bg-gray-50 hover:text-gray-700"
      >
        <span className="text-base leading-none">+</span>
        Start blank and choose services individually
      </button>}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Step 2: Configure app
// ---------------------------------------------------------------------------

function ConfigureStep({
  project,
  template,
  templates,
  onBack,
  navigate,
}: {
  project: string;
  /** The picked base template, or null for a blank app (add components yourself). */
  template: TemplateDetail | null;
  templates: TemplateSummary[];
  onBack: () => void;
  navigate: ReturnType<typeof useNavigate>;
}) {
  const appName = project;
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
  const [namespaceScope, setNamespaceScope] = useState<"app" | "project">("app");
  const [namespacePattern, setNamespacePattern] = useState("");
  // An app is uniformly a list of components. A picked template seeds the first
  // component; a blank app starts empty. The user can add more (each its own
  // template → multi-source). A single-component app renders single-source.
  const [components, setComponents] = useState<ComponentDraft[]>(() =>
    template
      ? [
          newComponentDraft(
            { name: template.name, category: template.category },
            "",
          ),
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
  // Per-env cluster selection (UI state: the checked cluster names). An env
  // absent here inherits its DeployMode default; see buildTargetClusters for the
  // wire mapping. Only meaningful for envs with more than one bound cluster.
  const [targetSel, setTargetSel] = useState<Record<string, string[]>>({});
  // The base deploy env: a new app deploys only here (the lowest-order stable env),
  // so the component canvas edits values for this env; other envs are tuned later
  // in each component's card. Component values are per-env only (no all-envs base).
  const baseEnv =
    [...orgEnvs].sort((a, b) => a.order - b.order)[0]?.name ?? "";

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
    const service = components.length === 1 ? components[0]?.name.trim() : undefined;
    const search = service ? "?" + new URLSearchParams({ component: service }) : "";
    navigate(`/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(name)}${search}`, { replace: true });
  }

  // flushSecrets writes the seeded values to the vault AFTER the app exists (its
  // publish already ensured the vault items). When `only` is given, just those
  // scope labels are (re)written. Returns the labels whose write failed — the app
  // is created regardless, so failures are non-fatal.
  async function flushSecrets(name: string, only?: Set<string>): Promise<string[]> {
    const jobs: Array<{ label: string; run: () => Promise<void> }> = [];
    const want = (label: string) => !only || only.has(label);
    const g = toEntries(globalSecrets);
    if (Object.keys(g).length > 0 && want("global")) {
      jobs.push({ label: "global", run: () => upsertAppGlobalSecrets(project, name, g) });
    }
    for (const [env, rows] of Object.entries(secretsByEnv)) {
      const e = toEntries(rows);
      if (Object.keys(e).length > 0 && want(env)) {
        jobs.push({ label: env, run: () => upsertAppEnvSecrets(project, name, env, e) });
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
    if (Object.values(targetSel).some(names => !names.length)) {
      setError("Select at least one cluster or choose Environment default.");
      return;
    }
    // An app is always a list of components. Validate every row.
    if (components.length === 0) {
      setError("Add at least one service.");
      return;
    }
    if (
      components.some((c) => Object.values(c.envValuesError).some(Boolean))
    ) {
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
        setError(`Service "${nm}" name must be lowercase letters, numbers, and hyphens (2-63 chars).`);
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

    setSubmitting(true);
    setError(null);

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
      Object.keys(globalVarsMap).length > 0 ? { vars: globalVarsMap } : undefined;
    const envConfigByEnv: Record<string, { vars: Record<string, string> }> = {};
    for (const [env, rows] of Object.entries(varsByEnv)) {
      const vars = toEntries(rows);
      if (Object.keys(vars).length > 0) envConfigByEnv[env] = { vars };
    }

    try {
      const targetClusters = buildTargetClusters(orgEnvs, targetSel);
      await createApp(project, {
        name: appName,
        serviceApplications: true,
        displayName: catalog.mode === "native"
          ? catalog.projects.find(p => p.sourceProject === project && !p.sourceApp)?.displayName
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
        targetClusters:
          Object.keys(targetClusters).length > 0 ? targetClusters : undefined,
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
          const v = baseEnv ? draftsToEnvComponentEnvVars(components, [baseEnv]) : {};
          return Object.keys(v).length > 0 ? v : undefined;
        })(),
      });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not reach the server.");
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
    <form onSubmit={handleSubmit} className="space-y-8">
      {/* Template badge — the base template, or "Blank service" when starting empty. */}
      <div className="flex items-center gap-3 rounded-lg border border-gray-200 bg-gray-50 px-4 py-3">
        <div className="flex-1">
          <p className="text-xs font-medium uppercase tracking-wider text-gray-400">
            {template ? "Base template" : "Blank service"}
          </p>
          <p className="text-sm font-semibold text-gray-900">
            {template ? (
              <>
                {template.title}{" "}
                {template.source?.externalRepo && (
                  <span className="font-normal text-gray-400">
                    ({template.source.externalRepo}){" "}
                  </span>
                )}
                <span className="font-normal text-gray-400">
                  v{template.version}
                </span>
              </>
            ) : (
              <span className="font-normal text-gray-500">
                Choose a template for each service below.
              </span>
            )}
          </p>
        </div>
        <button
          type="button"
          onClick={onBack}
          className="rounded-md px-3 py-1.5 text-xs font-medium text-gray-500 transition-colors hover:bg-gray-200 hover:text-gray-700"
        >
          {template ? "Change" : "Pick a template"}
        </button>
      </div>

      {/* Deployment targets — per-env cluster selection */}
      <DeploymentTargets
        envs={orgEnvs}
        direct={isDirect}
        value={targetSel}
        onChange={(env, names) =>
          setTargetSel(prev => {
            const next = {...prev};
            if (names) next[env] = names;
            else delete next[env];
            return next;
          })
        }
      />

      <FormSection title="Services">
        {baseEnv ? <ComposeComponents
          service
          templates={templates}
          components={components}
          onChange={setComponents}
          configVars={configVars}
          environments={[baseEnv]}
        /> : <p>{loadingEnvs ? "Loading deployment environments…" : "No deployment environment available. Check organization settings and reload."}</p>}
      </FormSection>

      {/* Namespace settings */}
      <FormSection title="Namespace">
        <p className="mb-3 text-xs text-gray-400">
          Control where this project's workloads are deployed. Leave blank to inherit
          org/project defaults.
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
                    {scope === "app" ? "Dedicated namespace" : "Project namespace"}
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
                Deploy each environment straight from its values — no Kargo, no
                promotion. For off-the-shelf software (valkey, redis, postgres)
                with a pinned image tag.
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
              discovered/promoted tag and re-publishing preserves it instead of
              resetting to your overrides. The tag you set in values acts only as
              the initial seed.
            </p>

            {/* Per-unique-image CD pull rules for the base deploy env, so Kargo is
                configured (and healthy) from create — no post-create step. */}
            <div className="mt-4">
              <p className="text-sm font-medium text-gray-700">Images (CD pull)</p>
              <p className="mb-3 mt-1 text-xs text-gray-400">
                Auto-detected from service templates and values
                {baseEnv ? ` for ${baseEnv}` : ""}. One rule per unique image —
                declared images are watched by default; refine below.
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

      {/* Secret inputs (from the base template, if any) */}
      {(template?.secretInputs.length ?? 0) > 0 && (
        <FormSection title="Secrets">
          <p className="mb-4 text-xs text-gray-400">
            Reference existing Kubernetes Secrets. Values are never stored in Git.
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
              Non-secret config values (the project's ConfigMap), committed to Git
              with the service. You can change them later in the project's
              Variables tab. For secrets, use the section below.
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
                      setVarsByEnv((prev) => ({ ...prev, [env.name]: rows }))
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
                Values go straight to the secret vault after the service is created —
                never into the create request or Git. You can also add or change
                them later in Variables & secrets.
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
                        setSecretsByEnv((prev) => ({ ...prev, [env.name]: rows }))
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
      <div className="flex items-center justify-between border-t border-gray-200 pt-6">
        <button
          type="button"
          onClick={onBack}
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
            disabled={submitting}
            className="rounded-md bg-gray-900 px-6 py-2 text-sm font-medium text-white transition-colors hover:bg-gray-800 focus:outline-none focus:ring-2 focus:ring-gray-900 focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {createdName
              ? submitting
                ? "Retrying…"
                : "Retry secrets"
              : submitting
                ? "Creating…"
                : "Create Service"}
          </button>
        </div>
      </div>
    </form>
  );
}

// ---------------------------------------------------------------------------
// Deployment targets (read-only)
// ---------------------------------------------------------------------------

// effectiveClusters resolves which cluster(s) an environment deploys to: every
// clusterRef in "all" (fan-out) mode, else the active one (falling back to the
// first). Mirrors the server's EffectiveClusterRef resolution.
function effectiveClusters(env: OrgEnvironment): string[] {
  if ((env.deployMode ?? "active") === "all") {
    return env.clusterRefs ?? [];
  }
  const active = env.activeClusterRef || env.clusterRefs?.[0] || "";
  return active ? [active] : [];
}

// Only untouched environments inherit. Never widen explicit selections to
// the active cluster or to future clusters added to the environment.
function buildTargetClusters(envs: OrgEnvironment[], sel: Record<string, string[]>) {
  const out: Record<string, string[]> = {};
  for (const env of envs) {
    const chosen = sel[env.name];
    if (chosen) out[env.name] = [...chosen].sort();
  }
  return out;
}

// DeploymentTargets shows where the app will land — every org environment (the
// app is created across all of them), which env gets the first deploy, and the
// cluster(s) each env maps to. For an env with more than one bound cluster the
// operator can pick one, several, or all; single-cluster envs are read-only.
// No selection inherits the env's DeployMode default (the active cluster).
function DeploymentTargets({
  envs,
  direct,
  value,
  onChange,
}: {
  envs: OrgEnvironment[];
  direct?: boolean;
  value: Record<string, string[]>;
  onChange: (env: string, names?: string[]) => void;
}) {
  if (envs.length === 0) return null;
  const sorted = [...envs].sort((a, b) => a.order - b.order);

  return (
    <div className="rounded-lg border border-gray-200 bg-white">
      <div className="border-b border-gray-100 px-4 py-2.5">
        <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
          Deployment targets
        </h2>
      </div>
      <ul className="divide-y divide-gray-50">
        {sorted.map((env, i) => {
          const refs = env.clusterRefs ?? [];
          const multi = refs.length > 1;
          const current = value[env.name] ?? [];
          const badge = (
            <span
              className={`rounded px-1.5 py-0.5 text-[10px] font-medium ${
                direct || i === 0
                  ? "bg-indigo-50 text-indigo-600"
                  : "bg-gray-100 text-gray-500"
              }`}
            >
              {direct ? "from values" : i === 0 ? "first deploy" : "via promotion"}
            </span>
          );

          function toggle(cluster: string) {
            const next = current.includes(cluster)
              ? current.filter((c) => c !== cluster)
              : [...current, cluster];
            onChange(env.name, next);
          }
          const allSelected = current.length === refs.length;

          return (
            <li key={env.name} className="px-4 py-2.5">
              <div className="flex items-center justify-between gap-3">
                <div className="flex items-center gap-2">
                  <span className="text-sm font-medium text-gray-800">
                    {env.displayName || env.name}
                  </span>
                  {badge}
                </div>
                {!multi && (
                  <span className="font-mono text-xs text-gray-500">
                    {refs[0] || env.activeClusterRef ? (
                      refs[0] || env.activeClusterRef
                    ) : (
                      <span className="text-amber-600">no cluster bound</span>
                    )}
                  </span>
                )}
              </div>
              {multi && (
                <div className="mt-2 flex flex-wrap items-center gap-1.5">
                  <button type="button" aria-pressed={!value[env.name]}
                    className="rounded border px-2 py-0.5 text-xs aria-pressed:bg-indigo-100"
                    onClick={() => onChange(env.name)}>
                    Environment default ({effectiveClusters(env).join(", ")})
                  </button>
                  <button
                    type="button"
                    aria-pressed={allSelected}
                    onClick={() => onChange(env.name, refs)}
                    className={`rounded border px-2 py-0.5 text-[11px] font-medium transition-colors ${
                      allSelected
                        ? "border-indigo-500 bg-indigo-50 text-indigo-700"
                        : "border-gray-200 text-gray-500 hover:bg-gray-50"
                    }`}
                  >
                    All clusters
                  </button>
                  {refs.map((c) => {
                    const on = current.includes(c);
                    return (
                      <button
                        key={c}
                        type="button"
                        aria-pressed={on}
                        onClick={() => toggle(c)}
                        className={`rounded border px-2 py-0.5 font-mono text-[11px] transition-colors ${
                          on
                            ? "border-indigo-500 bg-indigo-50 text-indigo-700"
                            : "border-gray-200 text-gray-500 hover:bg-gray-50"
                        }`}
                      >
                        {c}
                        {c === env.activeClusterRef && (
                          <span className="ml-1 text-[9px] uppercase text-gray-400">
                            active
                          </span>
                        )}
                      </button>
                    );
                  })}
                  {value[env.name] && current.length === 0 && (
                    <span className="text-[11px] text-amber-600">
                      pick at least one cluster
                    </span>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
      <p className="border-t border-gray-100 px-4 py-2 text-xs text-gray-400">
        {direct
          ? "Each environment deploys directly from its own values. The active cluster is selected by default."
          : "Deploy to the first environment, then promote to the next. Each environment uses its active cluster by default."}
      </p>
    </div>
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
        <svg className="h-4 w-4 text-amber-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={2}>
          <path strokeLinecap="round" strokeLinejoin="round" d="M16.5 10.5V6.75a4.5 4.5 0 1 0-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 0 0 2.25-2.25v-6.75a2.25 2.25 0 0 0-2.25-2.25H6.75a2.25 2.25 0 0 0-2.25 2.25v6.75a2.25 2.25 0 0 0 2.25 2.25Z" />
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
        Format: <code className="rounded bg-gray-100 px-1 py-0.5">secret-name.key</code>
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

