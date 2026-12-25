import { ArgoLink, ArgoLinks } from "../components/ArgoLinks";
import { ServiceResources } from "../components/ServiceResources";
import { imageLabel } from "../lib/imageLabel";
import { EditorVisibility } from "../components/EditorVisibility";
import { RunnerRelease, useRunner } from "../components/RunnerRelease";
import { releaseScope } from "../components/ReleaseTargets";
import { ClusterValues } from "../components/ClusterValues";
import { ComponentDraftWorkspace } from "../components/ComponentDraftWorkspace";
import { ComponentDrawer } from "../components/ComponentDrawer";
import { CompareEnvironments } from "../components/CompareEnvironments";
import { ChangeReviews } from "../components/ChangeReviews";
import { WorkspaceRelease } from "../components/WorkspaceRelease";
import {
  AppValuesEditor,
  PinControls,
  ComponentsTable,
  DeploymentsTab,
  EnvVarsTab,
} from "./AppDetail";
import { useEffect, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
  Boxes,
  Database,
  Globe,
  RefreshCw,
  SlidersHorizontal,
  Terminal,
} from "lucide-react";
import { StatusBadge } from "../components/StatusBadge";
import { fetchAppLogs, getApp, getAppDeploymentHistory, updateApp } from "../lib/apps";
import { listOrgEnvironments, type OrgEnvironment } from "../lib/settings";
import {
  useNativeProjects,
  legacyAppPath,
  nativeProjectPath,
  type NativeProject,
  type NativeService,
} from "../lib/nativeProjects";
import { effectiveComponentEnvVars } from "../lib/componentEnv";
import type {
  AppDetail,
  AppEnvironmentSummary,
  AppDeploymentHistoryResponse,
} from "../types";

const panel =
  "min-w-0 space-y-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs";
const button =
  "inline-flex cursor-pointer items-center justify-center gap-2 rounded-lg border border-slate-200 bg-white px-3 py-2 font-semibold text-slate-700 shadow-xs hover:bg-slate-50 disabled:opacity-50";
const primary =
  "inline-flex items-center justify-center gap-2 rounded-lg bg-blue-600 px-4 py-2 font-semibold text-white shadow-xs hover:bg-blue-700";
const row = "flex flex-wrap items-center justify-between gap-3";
const heading = "text-lg font-bold tracking-tight text-slate-900";

function runtime(env: AppEnvironmentSummary, source?: string) {
  const unit = source
    ? env.status.components?.find((c) => c.component === source)
    : undefined;
  return {
    status: source ? unit : env.status,
    image: source ? unit?.image : env.release?.image,
    tag: source ? unit?.tag : env.release?.tag,
  };
}

function targets(app: AppDetail, env: string, org: OrgEnvironment[]) {
  const chosen = app.targetClusters?.[env];
  const config = org.find((o) => o.name === env);
  if (chosen?.length && !chosen.includes("*")) return chosen;
  if (chosen?.includes("*") || config?.deployMode === "all")
    return config?.clusterRefs ?? [];
  const active = config?.activeClusterRef || config?.clusterRefs?.[0];
  return active ? [active] : [];
}

export function ServiceWorkspace({
  project,
  service,
}: {
  project: NativeProject;
  service: NativeService;
}) {
  const [editingCluster, editCluster] = useState<{
    environment: string;
    cluster: string;
  }>();
  const [compare, setCompare] = useState(false);
  const [params, change] = useSearchParams();
  const [app, setApp] = useState<AppDetail>();
  const [org, setOrg] = useState<OrgEnvironment[]>([]);
  const [error, fail] = useState("");
  const [revision, refresh] = useState(0);
  const legacy = legacyAppPath(project);
  const source = service.sourceComponent;
  const navigate = useNavigate();
  const catalog = useNativeProjects();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  async function removeService() {
    if (!app || !source || deleting) return;
    if (window.prompt(`Type ${service.name} to remove this service from ${project.name} in all environments. Argo CD may prune its workloads.`) !== service.name) return;
    setDeleting(true);
    setDeleteError("");
    try {
      await updateApp(app.project, app.name, { removeComponent: source });
      navigate(nativeProjectPath(project), { replace: true });
      catalog.refresh();
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : "Could not delete service");
      setDeleting(false);
    }
  }
  useEffect(() => {
    let live = true;
    if (!project.sourceProject || !project.sourceApp) return;
    fail("");

    getApp(project.sourceProject, project.sourceApp)
      .then((r) => {
        if (live) setApp(r.app);
      })
      .catch((e) => {
        if (live) {
          setApp(undefined);
          fail(e.message);
        }
      });
    listOrgEnvironments()
      .then((r) => {
        if (live) setOrg(r.environments ?? []);
      })
      .catch(() => {
        if (live) setOrg([]);
      });
    return () => {
      live = false;
    };
  }, [project.sourceProject, project.sourceApp, revision]);
  const component = source
    ? app?.components?.find((c) => c.name === source)
    : undefined;
  const mapped =
    app && (source ? !!component : (app.components ?? []).length <= 1);
  const envs = mapped ? (app.environments ?? []) : [];
  const env = envs.find((e) => e.envName === params.get("env")) ?? envs[0];
  const name = env?.envName ?? "";
  const template = source ? component?.template : app?.template?.name;
  const version =
    app?.envTemplateVersions?.[name]?.[source ?? ""] ??
    (source ? component?.templateVersion : app?.template?.version);
  const icon = service.stateful
    ? Database
    : service.kind === "web"
      ? Globe
      : Boxes;
  const Icon = icon;
  const tabs = [
    "Overview",
    "Deployments",
    "Variables & secrets",
    "Change reviews",
    "Logs",
    "Metrics",
    service.stateful ? "Storage" : "Networking",
    "Settings",
  ];
  const tab =
    tabs.find((t) => t.toLowerCase() === params.get("tab")) ?? "Overview";
  const runner = useRunner(tab === "Deployments" ? app : undefined);
  function choose(t: string, n = name) {
    const next = new URLSearchParams(params);
    next.delete("editor");
    next.delete("component");
    next.delete("section");
    next.set("env", n);
    next.set("tab", t.toLowerCase());
    change(next, { replace: true });
  }
  const editorTarget =
    source ||
    (app?.components?.length === 1 ? app.components[0]?.name : undefined);
  const canInspect = editorTarget && env && env.envType !== "preview";
  function configure(section: string) {
    const next = new URLSearchParams(params);
    if (canInspect) next.set("component", editorTarget!);
    else next.set("editor", "values");
    next.set("section", section);
    return "?" + next;
  }
  async function reload() {
    refresh((v) => v + 1);
  }
  const projectTab = (section: string) =>
    nativeProjectPath(project) +
    "?" +
    new URLSearchParams({ tab: section, environment: name });
  const state = env ? runtime(env, source) : undefined;
  const status = state?.status;
  const observations = env?.status.clusters;
  const clusters = observations?.length
    ? observations.map((c) => c.clusterRef)
    : app
      ? targets(app, name, org)
      : [];
  const variables = component
    ? effectiveComponentEnvVars(component, component.envEnvVars, name)
    : null;
  const overview = tab === "Overview";
  const deployments = tab === "Deployments";
  return (
    <div className="min-w-0 space-y-6 text-sm text-slate-600 [overflow-wrap:anywhere]">
      <header className={row}>
        <div className="flex items-center gap-4">
          <span className="rounded-2xl bg-blue-50 p-3 text-blue-600">
            <Icon size={28} />
          </span>
          <div>
            <h1 className="text-3xl font-bold tracking-tight text-slate-900">
              {service.name}
            </h1>
            <p className="mt-1">
              {template && (
                <Link
                  className="text-blue-700"
                  to={"/templates/" + encodeURIComponent(template)}
                >
                  {template} {version}
                </Link>
              )}{" "}
              · {service.kind} · {service.stateful ? "Stateful" : "Stateless"}
              {service.enabled === false && " · Disabled"}
            </p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {legacy && (
            <button
              className={button}
              aria-label="Refresh"
              onClick={() => refresh((v) => v + 1)}
            >
              <RefreshCw size={17} />
            </button>
          )}
          {mapped && legacy && (
            source && app.components.length > 1 ? (
              <button className={button + " text-red-700"} disabled={deleting} onClick={removeService}>
                {deleting ? "Deleting…" : "Delete service"}
              </button>
            ) : (
              <Link className={button + " text-red-700"} to={projectTab("settings")} title="The last service is removed with its project">
                Delete project and last service
              </Link>
            )
          )}
          {mapped && legacy && env && (
            <>
              <button className={button} onClick={() => choose("Deployments")}>
                Manage deployment
              </button>
              {env.envType !== "preview" && (
                <Link className={primary} to={configure("values")} replace>
                  <SlidersHorizontal size={16} />
                  Configure Service
                </Link>
              )}
            </>
          )}
        </div>
      </header>
      {deleteError && <p role="alert" className="text-red-700">{deleteError}</p>}
      <nav
        aria-label="Service sections"
        className="flex flex-wrap gap-x-6 border-b border-slate-200"
      >
        {tabs.map((t) => (
          <button
            key={t}
            className="cursor-pointer border-b-2 border-transparent py-3 font-semibold aria-pressed:border-blue-600 aria-pressed:text-blue-700"
            aria-pressed={t === tab}
            onClick={() => choose(t)}
          >
            {t}
          </button>
        ))}
      </nav>
      {error ? (
        <p role="alert">{error}</p>
      ) : !legacy ? (
        <p>Runtime information is unavailable for this service.</p>
      ) : !app ? (
        <p>Loading runtime status…</p>
      ) : !mapped ? (
        <p>
          The original workload mapping is unavailable. Aggregate status and
          logs are hidden.
        </p>
      ) : !env ? (
        <p>No environments reported.</p>
      ) : (
        <>
          {overview || deployments ? (
            <div
              role="group"
              aria-label="Service environment"
              className={`grid gap-4 sm:grid-cols-2 ${envs.length > 2 ? "xl:grid-cols-3" : ""}`}
            >
              {envs.map((e) => {
                const { status, tag, image } = runtime(e, source);
                const names = e.status.clusters?.length
                  ? e.status.clusters.map((c) => c.clusterRef)
                  : targets(app, e.envName, org);
                return (
                  <button
                    key={e.envName}
                    aria-pressed={env === e}
                    onClick={() => choose(tab, e.envName)}
                    className="min-w-0 cursor-pointer space-y-2 rounded-xl border border-slate-200 bg-white p-4 text-left shadow-xs hover:border-blue-300 aria-pressed:border-blue-600 aria-pressed:bg-blue-50 aria-pressed:ring-1 aria-pressed:ring-blue-600"
                  >
                    <span className={row}>
                      <strong className="text-base text-slate-900">
                        {e.envName}
                      </strong>
                      <StatusBadge status={status?.phase ?? "unknown"} />
                    </span>
                    <span className="block truncate" title={image || tag}>
                      {imageLabel(image, tag) || "No image reported"} ·{" "}
                      {status
                        ? status.available + "/" + status.replicas + " ready"
                        : "No replica data"}
                    </span>
                    <span className="block text-xs text-slate-500">
                      {names.join(" · ") || e.namespace}
                      {e.pinnedTag && " · Pinned"}
                      {e.suspended && " · Suspended"}
                    </span>
                  </button>
                );
              })}
            </div>
          ) : (
            <label className="flex items-center justify-end gap-2">
              Environment{" "}
              <select
                className={button}
                value={name}
                onChange={(e) => choose(tab, e.target.value)}
              >
                {envs.map((e) => (
                  <option key={e.envName}>{e.envName}</option>
                ))}
              </select>
            </label>
          )}
          {(overview || deployments) && (
            <>
              <section className={panel}>
                <div className={row}>
                  <div className="flex flex-wrap items-center gap-3">
                    <h2 className={heading}>Current deployment</h2>
                    <ArgoLinks project={app.project} app={app.name} env={env.envName}>
                      <ArgoLink component={source} />
                    </ArgoLinks>
                    <StatusBadge status={status?.phase ?? "unknown"} />
                  </div>
                  <button
                    className={button}
                    disabled={!status || status.phase === "not_deployed"}
                    onClick={() => choose("Logs")}
                  >
                    <Terminal size={16} />
                    View logs
                  </button>
                </div>
                <dl className="grid gap-5 border-t border-slate-100 pt-4 sm:grid-cols-3">
                  {[
                    ["Image", imageLabel(state?.image, state?.tag)],
                    [
                      "Ready replicas",
                      status && status.available + "/" + status.replicas,
                    ],
                    ["Namespace", env.namespace],
                  ].map(([k, v]) => (
                    <div key={k}>
                      <dt className="mb-1 text-xs">{k}</dt>
                      <dd className="font-semibold text-slate-900">
                        {v || "—"}
                      </dd>
                    </div>
                  ))}
                </dl>
                <details>
                  <summary className="cursor-pointer font-semibold text-blue-700">
                    View infrastructure
                  </summary>
                  {state?.image &&
                    state.image !== imageLabel(state.image, state.tag) && (
                      <p className="mt-3">
                        Image · <code>{state.image}</code>
                      </p>
                    )}
                  <p className="mt-3">Service ID · {service.id}</p>
                  <p>
                    Delivery ·{" "}
                    {app.deliveryMode === "direct" ? "Direct" : "Pipeline"}
                  </p>
                </details>
              </section>
              <section className={panel}>
                <h2 className={heading}>Runtime · {name}</h2>
                <p>Target clusters · {clusters.join(", ") || "Not reported"}</p>
                {env.envType !== "preview" &&
                  (clusters.length > 1 ||
                    org.some(
                      (o) => o.name === name && o.deployMode === "all",
                    )) && (
                    <div className="flex flex-wrap items-center gap-2">
                      <span>Cluster overrides</span>
                      {clusters.map((cluster) => (
                        <button
                          key={cluster}
                          className={button}
                          onClick={() =>
                            editCluster({ environment: name, cluster })
                          }
                        >
                          Edit {cluster}
                        </button>
                      ))}
                    </div>
                  )}
                {!!observations?.length && (
                  <div className="hidden grid-cols-4 gap-3 bg-slate-50 py-2 text-xs font-semibold sm:grid">
                    <span>Cluster</span>
                    <span>Health</span>
                    <span>Replicas</span>
                    <span>Image</span>
                  </div>
                )}
                {observations?.map((cluster) => {
                  const unit = source
                    ? cluster.components?.find((c) => c.component === source)
                    : cluster;
                  const known = unit && unit.phase !== "unknown";
                  return (
                    <article
                      key={cluster.clusterRef}
                      className="grid gap-3 border-t border-slate-100 pt-4 sm:grid-cols-4"
                    >
                      <strong>{cluster.clusterRef}</strong>
                      <div>
                        <StatusBadge status={unit?.phase ?? "unknown"} />
                      </div>
                      <span>
                        {known
                          ? unit.available + "/" + unit.replicas + " ready"
                          : "No replica data"}
                      </span>
                      <code title={unit?.image || unit?.tag}>
                        {imageLabel(unit?.image, unit?.tag) ||
                          "No image reported"}
                      </code>
                    </article>
                  );
                })}
                {!observations?.length && clusters.length > 1 && (
                  <p>
                    Health and replica counts are reported for the environment
                    as a whole. Individual cluster counts are unavailable.
                  </p>
                )}
                {env.status.diagnostics?.map((d, i) => (
                  <p
                    key={i}
                    className="rounded-lg bg-slate-50 p-3 text-slate-700"
                  >
                    Project · {d.cluster || name} · {d.title}
                    {(d.detail || d.hint) && (
                      <details className="mt-1 break-words">
                        <summary className="cursor-pointer text-blue-700">
                          Diagnostic details
                        </summary>
                        {d.detail} {d.hint}
                      </details>
                    )}
                  </p>
                ))}
                {env.urls
                  ?.filter((u) => /^https?:\/\//i.test(u))
                  .map((u) => (
                    <a
                      key={u}
                      className="block text-blue-700"
                      href={u}
                      target="_blank"
                      rel="noreferrer"
                    >
                      Project endpoint · {u} ↗
                    </a>
                  ))}
              </section>
              {overview && (
                <ServiceResources compact
                  key={JSON.stringify([
                    app.project,
                    app.name,
                    name,
                    editorTarget,
                  ])}
                  project={app.project}
                  app={app.name}
                  environment={name}
                  component={editorTarget}
                />
              )}
              {deployments && env.envType === "preview" && (
                <PinControls
                  project={app.project}
                  app={app.name}
                  currentEnv={env}
                  environments={envs}
                  isDirect={app.deliveryMode === "direct"}
                  onChanged={reload}
                />
              )}
              {deployments && env.envType !== "preview" ? (
                <>
                  <p className="rounded-xl bg-blue-50 p-4 text-blue-900">
                    These deployment actions affect the entire project,
                    including sibling services.
                  </p>
                  {runner.status?.enrolled !== false ? (
                    <RunnerRelease
                      key={runner.path + name + service.id}
                      environment={name}
                      serviceId={service.id}
                      runner={runner}
                    />
                  ) : (
                    <WorkspaceRelease
                      projectId={project.id}
                      environment={name}
                      app={app}
                      onChanged={reload}
                    />
                  )}
                  <DeploymentsTab
                    hideRollback={runner.status?.enrolled !== false}
                    clusterScope={releaseScope(env)}
                    key={name + revision}
                    project={project.sourceProject!}
                    appName={project.sourceApp!}
                    envName={name}
                    onChanged={reload}
                  />
                </>
              ) : (
                <History
                  key={name}
                  project={project.sourceProject!}
                  app={project.sourceApp!}
                  env={name}
                  compact={overview}
                />
              )}
            </>
          )}
          {tab === "Change reviews" && (
            <ChangeReviews
              key={name}
              project={app.project}
              app={app.name}
              environment={env.envType === "preview" ? "" : name}
            />
          )}
          {tab === "Metrics" && (
            <ServiceResources
              key={JSON.stringify([app.project, app.name, name, editorTarget])}
              project={app.project}
              app={app.name}
              environment={name}
              component={editorTarget}
            />
          )}
          {tab === "Logs" &&
            (status && status.phase !== "not_deployed" ? (
              <ServiceLogs
                key={name}
                project={project.sourceProject!}
                app={project.sourceApp!}
                sourceComponent={source}
                environment={name}
                onClose={() => choose("Overview")}
              />
            ) : (
              <p>Logs unavailable for this environment.</p>
            ))}
          {tab === "Variables & secrets" &&
            !source &&
            env.envType !== "preview" && (
              <EnvVarsTab
                key={name}
                project={project.sourceProject!}
                appName={project.sourceApp!}
                environments={envs}
                selectedEnvName={name}
              />
            )}
          {tab === "Variables & secrets" &&
            (source || env.envType === "preview") && (
              <section className={panel}>
                <div className={row}>
                  <h2 className={heading}>Variables &amp; secrets · {name}</h2>
                  {source && env.envType !== "preview" && (
                    <Link to={configure("env")} replace className={primary}>
                      Service variables
                    </Link>
                  )}
                </div>
                {variables && (
                  <>
                    <p>
                      {variables.inheritAppVars
                        ? "Inherits project variables"
                        : "Uses curated variables"}
                    </p>
                    <div className="overflow-hidden rounded-xl border border-slate-200">
                      <div className="flex justify-between bg-slate-50 px-4 py-3 text-xs font-semibold">
                        <span>Key</span>
                        <span>Type</span>
                      </div>
                      {!variables.envVars.length && (
                        <p className="p-4">No service overrides in {name}.</p>
                      )}
                      {variables.envVars.map((v) => (
                        <div
                          key={v.name}
                          className="flex justify-between gap-4 border-t border-slate-100 px-4 py-3"
                        >
                          <code>{v.name}</code>
                          <span>
                            {v.fromSecret
                              ? "Secret reference"
                              : v.fromConfig
                                ? "Configuration reference"
                                : "Local variable"}
                          </span>
                        </div>
                      ))}
                    </div>
                  </>
                )}
                <Link
                  className="inline-block text-blue-700"
                  to={projectTab("variables")}
                >
                  Manage project variables &amp; secrets →
                </Link>
              </section>
            )}
          {(tab === "Networking" || tab === "Storage") && (
            <section className={panel}>
              <h2 className={heading}>
                {tab} · {name}
              </h2>
              <p>
                {service.stateful
                  ? "Stateful workload · Review storage and persistence in the chart values."
                  : "Exposure · " +
                    (component?.exposeMode || "See project routes")}
              </p>
              {env.urls
                ?.filter((url) => /^https?:\/\//i.test(url))
                .map((url) => (
                  <a
                    className="block text-blue-700"
                    href={url}
                    key={url}
                    rel="noreferrer"
                    target="_blank"
                  >
                    {url} ↗
                  </a>
                ))}
              {env.envType !== "preview" && (
                <Link
                  to={configure(
                    service.stateful || !canInspect ? "values" : "settings",
                  )}
                  className={primary}
                >
                  Configure {tab.toLowerCase()}
                </Link>
              )}
            </section>
          )}
          {canInspect && (
            <ComponentDraftWorkspace data={app} onSaved={reload}>
              <EditorVisibility.Provider value={!editingCluster && !compare}>
                <ComponentsTable
                  serviceScope={{
                    component: editorTarget!,
                    title: [service.name, template].filter(Boolean).join(" · "),
                    clusters: (environment) => {
                      const observed = envs.find(
                        (e) => e.envName === environment,
                      )?.status.clusters;
                      return observed?.length
                        ? observed.map((c) => c.clusterRef)
                        : targets(app, environment, org);
                    },
                    editCluster,
                  }}
                  data={app}
                  components={app.components}
                  project={project.sourceProject!}
                  currentEnv={env}
                  onSaved={reload}
                  onCompare={() => setCompare(true)}
                  onUpgrade={() => choose("Deployments")}
                />
              </EditorVisibility.Provider>
            </ComponentDraftWorkspace>
          )}
          {!canInspect &&
            env.envType !== "preview" &&
            params.get("editor") === "values" && (
              <ComponentDrawer
                service
                open={!compare}
                title={service.name}
                context="Service configuration"
                description="Edit service defaults and environment overrides."
                onClose={() => choose(tab)}
              >
                <button className={button} onClick={() => setCompare(true)}>
                  Compare environments
                </button>
                <AppValuesEditor
                  data={app}
                  project={app.project}
                  currentEnvName={name}
                  onSaved={reload}
                />
              </ComponentDrawer>
            )}
          {editingCluster && (
            <ClusterValues
              component={app.components?.length > 1 ? source : undefined}
              app={app}
              {...editingCluster}
              onSaved={reload}
              close={() => editCluster(undefined)}
            />
          )}
          {compare && (
            <ComponentDrawer
              service
              open
              title="Compare environments"
              context={service.name}
              description="Review saved project changes before applying them."
              onClose={() => setCompare(false)}
            >
              <CompareEnvironments data={app} onSaved={reload} />
            </ComponentDrawer>
          )}
          {tab === "Settings" && (
            <section className={panel}>
              <div className={row}>
                <h2 className={heading}>Service details</h2>
                <span>
                  {template} {version}
                </span>
              </div>
              <p>Service ID · {service.id}</p>
              <div className="flex flex-wrap gap-3">
                {env.envType !== "preview" && (
                  <Link to={configure("settings")} className={primary}>
                    Edit service settings
                  </Link>
                )}
                <button className={button} onClick={() => setCompare(true)}>
                  Compare environments
                </button>
              </div>
              <details className="border-t border-slate-200 pt-4">
                <summary className="cursor-pointer font-semibold">
                  Delivery &amp; clusters
                </summary>
                <p className="mt-2">
                  {app.deliveryMode === "direct" ? "Direct" : "Pipeline"} ·{" "}
                  {name} · {clusters.join(", ") || "No targets reported"}
                </p>
                <Link className="text-blue-700" to={projectTab("deployments")}>
                  Project deployments →
                </Link>
              </details>
              <details className="border-t border-slate-200 pt-4">
                <summary className="cursor-pointer font-semibold">
                  Workload &amp; previews
                </summary>
                <p className="my-2">
                  {service.kind} · {service.stateful ? "Stateful" : "Stateless"}{" "}
                  · {env.namespace}
                </p>
                <Link className="text-blue-700" to={projectTab("previews")}>
                  Preview environments →
                </Link>
              </details>
              <details className="border-t border-slate-200 pt-4">
                <summary className="cursor-pointer font-semibold">
                  Image tracking
                </summary>
                <p className="my-2 font-mono text-xs">
                  {state?.image || state?.tag || "No image reported"}
                </p>
                <button
                  className="text-blue-700"
                  onClick={() => choose("Deployments")}
                >
                  View deployments →
                </button>
              </details>
              <details className="border-t border-slate-200 pt-4">
                <summary className="cursor-pointer font-semibold">
                  Notifications &amp; change reviews
                </summary>
                <p className="my-2">
                  Delivery notifications are managed in project settings.
                </p>
                <button
                  className="text-blue-700"
                  onClick={() => choose("Change reviews")}
                >
                  View change reviews →
                </button>
              </details>
              <Link className="block text-blue-700" to={projectTab("settings")}>
                Project settings →
              </Link>
            </section>
          )}
        </>
      )}
      {legacy && (
        <footer className="flex flex-wrap gap-4 text-sm text-blue-700">
          <span className="text-slate-500">Project tools</span>
          <Link to={projectTab("previews")}>Previews</Link>
        </footer>
      )}
    </div>
  );
}

function History({
  project,
  app,
  env,
  compact,
}: {
  project: string;
  app: string;
  env: string;
  compact: boolean;
}) {
  const [data, set] = useState<AppDeploymentHistoryResponse>();
  const [error, fail] = useState("");
  useEffect(() => {
    let live = true;
    getAppDeploymentHistory(project, app, env)
      .then((r) => {
        if (live) set(r);
      })
      .catch((e) => {
        if (live) fail(e.message);
      });
    return () => {
      live = false;
    };
  }, [project, app, env]);
  return (
    <section className={panel}>
      <h2 className={heading}>
        {compact ? "Recent deployments" : "Deployment history"} · {env}
      </h2>
      <p className="text-xs">Project sync history includes sibling services.</p>
      {error ? (
        <p role="alert">{error}</p>
      ) : !data ? (
        <p>Loading history…</p>
      ) : data.available === false ? (
        <p>History unavailable.</p>
      ) : !data.history?.length ? (
        <p>No sync events reported.</p>
      ) : (
        data.history.slice(0, compact ? 3 : undefined).map((h) => (
          <div className={row + " border-t border-slate-100 pt-3"} key={h.id}>
            <code>
              #{h.id} · {h.revision?.slice(0, 8) || h.targetRevision}
            </code>
            <span>{h.path}</span>
            <time>
              {h.deployedAt && new Date(h.deployedAt).toLocaleString()}
            </time>
          </div>
        ))
      )}
    </section>
  );
}
function ServiceLogs({
  project,
  app,
  sourceComponent,
  environment,
  onClose,
}: {
  project: string;
  app: string;
  sourceComponent?: string;
  environment: string;
  onClose: () => void;
}) {
  const [logs, setLogs] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    let current = true;
    setLoading(true);
    setError("");
    fetchAppLogs(project, app, {
      environment,
      component: sourceComponent,
      tailLines: 200,
    })
      .then((result) => {
        if (current) setLogs(result.logs);
      })
      .catch((err) => {
        if (current) setError(err.message);
      })
      .finally(() => {
        if (current) setLoading(false);
      });
    return () => {
      current = false;
    };
  }, [project, app, sourceComponent, environment, revision]);
  return (
    <section
      aria-label="Service logs"
      className="space-y-3 rounded-xl border border-gray-200 bg-white p-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">Logs · {environment}</h2>
        <div className="flex gap-2">
          <button
            disabled={loading}
            onClick={() => setRevision((value) => value + 1)}
            className="rounded border border-gray-300 px-3 py-1 text-sm"
          >
            Refresh logs
          </button>
          <button
            onClick={onClose}
            className="rounded border border-gray-300 px-3 py-1 text-sm"
          >
            Close logs
          </button>
        </div>
      </div>
      {loading ? (
        <p className="text-sm text-gray-500">Loading logs…</p>
      ) : error ? (
        <p role="alert" className="text-sm text-red-700">
          {error}
        </p>
      ) : (
        <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-gray-900 p-4 text-xs text-gray-100">
          {logs || "No log lines returned."}
        </pre>
      )}
    </section>
  );
}
