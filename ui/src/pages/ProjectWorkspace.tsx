import { ServiceWorkspace } from "./ServiceWorkspace";
import { ArgoLink, ArgoLinks } from "../components/ArgoLinks";
import { MigrateProject } from "../components/MigrateProject";
import { ProjectAccess } from "../components/ProjectAccess";
import { imageLabel } from "../lib/imageLabel";
import { RunnerRelease, useRunner } from "../components/RunnerRelease";
import { releaseScope } from "../components/ReleaseTargets";
import { NewProjectModal } from "../components/NewProjectModal";
import { WorkspaceRelease } from "../components/WorkspaceRelease";
import { WorkspaceAddService } from "../components/WorkspaceAddService";
import { ChangeReviews } from "../components/ChangeReviews";
import { CompareEnvironments } from "../components/CompareEnvironments";
import { ProjectPreviews, PreviewCI } from "../components/ProjectPreviews";
import { listProjectPreviews } from "../lib/previews";
import { SettingsTab } from "./AppDetail";
import { lazy, Suspense, useState, useEffect } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
  SlidersHorizontal, ArrowUpRight,
  ArrowRight,
  Plus,
  Search,
  Layers,
  Database,
  Globe,
  Clock,
  RefreshCw,
  Boxes,
  GitCompare,
  Cloud,
  AudioLines,
  BarChart3,
  SquareTerminal,
} from "lucide-react";
import { Pagination, usePagedSearch } from "../components/Pagination";
import { StatusBadge } from "../components/StatusBadge";
import { useAuth } from "../lib/AuthContext";
import { getApp, listApps, deleteApp, renameApp } from "../lib/apps";
import {
  legacyAppPath,
  nativeProjectPath,
  nativeServicePath,
  useNativeProjects,
  type NativeProject,
  type NativeService,
} from "../lib/nativeProjects";
import type { AppSummary, AppDetail, AppEnvironmentSummary } from "../types";
import "./ProjectWorkspace.css";

const Variables = lazy(() =>
  import("./AppDetail").then((m) => ({ default: m.EnvVarsTab })),
);
const History = lazy(() =>
  import("./AppDetail").then((m) => ({ default: m.DeploymentsTab })),
);
const title = (p: NativeProject) => p.displayName || p.name;
function Mark({
  project,
  service,
}: {
  project?: NativeProject;
  service?: NativeService;
}) {
  const seed = project
    ? [...project.name].reduce((n, c) => n + c.charCodeAt(0), 0) % 4
    : service?.stateful
      ? 3
      : service?.kind === "web"
        ? 0
        : 1;
  const Icon = project
    ? [Layers, AudioLines, BarChart3, Cloud][seed]!
    : service?.stateful
      ? Database
      : service?.kind === "web"
        ? Globe
        : service?.kind === "cron"
          ? Clock
          : service?.kind === "worker"
            ? Boxes
            : SquareTerminal;
  return (
    <span className={"pw-icon pw-tone" + seed}>
      <Icon size={20} />
    </span>
  );
}
function Find({
  name,
  value,
  set,
}: {
  name: string;
  value: string;
  set: (v: string) => void;
}) {
  return (
    <label className="pw-find">
      <Search size={16} />
      <input
        aria-label={"Search " + name + "s"}
        type="search"
        placeholder={"Find a " + name}
        value={value}
        onChange={(e) => set(e.target.value)}
      />
    </label>
  );
}
const relative = (date: number) => {
  const min = Math.max(0, Math.floor((Date.now() - date) / 60000));
  return min < 1
    ? "Just now"
    : min < 60
      ? min + "m ago"
      : min < 1440
        ? Math.floor(min / 60) + "h ago"
        : Math.floor(min / 1440) + "d ago";
};
function recent(p: NativeProject, envs?: AppEnvironmentSummary[]) {
  return (envs ?? [])
    .flatMap((e) => {
      const date = Date.parse(e.status?.lastDeployed ?? "");
      return date > 0 ? [{ p, e, date }] : [];
    })
    .sort((a, b) => b.date - a.date);
}
function Activity({ rows }: { rows: ReturnType<typeof recent> }) {
  const [all, show] = useState(false);
  return (
    <section>
      <div className="pw-head pw-section">
        <h2>Recent deployments</h2>
        {rows.length > 4 && (
          <button className="pw-link" onClick={() => show(!all)}>
            {all ? "Show less" : "View all"} <ArrowRight size={16} />
          </button>
        )}
      </div>
      <div className="pw-panel">
        {rows.length ? (
          (all ? rows : rows.slice(0, 4)).map(({ p, e, date }) => (
            <Link
              key={p.id + ":" + e.envName}
              to={
                nativeProjectPath(p) +
                "?tab=deployments&environment=" +
                encodeURIComponent(e.envName)
              }
              className="pw-activity"
            >
              <strong>{title(p)}</strong>
              <span>{e.envName}</span>
              <code>
                {imageLabel(e.release?.image, e.release?.tag) ||
                  e.release?.commit?.slice(0, 8) ||
                  e.namespace}
              </code>
              <StatusBadge status={e.status.phase} />
              <time title={new Date(date).toLocaleString()}>
                {relative(date)}
              </time>
            </Link>
          ))
        ) : (
          <p className="pw-pad">No deployment timestamps available.</p>
        )}
      </div>
    </section>
  );
}

export function ProjectsWorkspace({ projects }: { projects: NativeProject[] }) {
  const { refresh } = useNativeProjects();
  const [creating, create] = useState(() => new URLSearchParams(window.location.search).get("newProject") === "1");
  const navigate = useNavigate();
  const [apps, setApps] = useState(new Map<string, AppSummary>());
  const [busy, loading] = useState(true);
  const [failed, warn] = useState(false);
  useEffect(() => {
    let live = true;
    const scopes = Array.from(
      new Set(
        projects.flatMap((p) => (p.sourceProject && p.sourceApp ? [p.sourceProject] : [])),
      ),
    );
    const next = new Map<string, AppSummary>();
    async function worker() {
      while (live && scopes.length) {
        const scope = scopes.pop()!;
        try {
          const data = await listApps(scope);
          for (const app of data.apps ?? [])
            next.set(scope + "/" + app.name, app);
          if (live) setApps(new Map(next));
        } catch {
          if (live) warn(true);
        }
      }
    }
    Promise.all(Array.from({ length: 4 }, worker)).then(() => {
      if (live) loading(false);
    });
    return () => {
      live = false;
    };
  }, [projects]);
  const { query, setQuery, page, setPage, pageItems, pageCount, total } =
    usePagedSearch(
      projects,
      (p, q) =>
        [
          p.name,
          p.displayName,
          p.sourceApp,
          p.sourceProject,
          ...p.services.map((s) => s.name),
        ]
          .join(" ")
          .toLowerCase()
          .includes(q),
      12,
    );
  const summary = (p: NativeProject) =>
    apps.get(p.sourceProject + "/" + p.sourceApp);
  const rows = projects
    .flatMap((p) => recent(p, summary(p)?.environments))
    .sort((a, b) => b.date - a.date);
  return (
    <div className="pw">
      <div className="pw-head">
        <div>
          <h1>Projects</h1>
          <p>Manage services and releases across your workspace.</p>
        </div>
        <div className="pw-row">
          <button
            className="pw-btn"
            title="Refresh"
            aria-label="Refresh"
            onClick={refresh}
          >
            <RefreshCw size={16} />
          </button>
          <button onClick={() => create(true)} className="pw-btn pw-main">
            <Plus size={16} />
            New project
          </button>
          {creating && (
            <NewProjectModal
              provisionDelivery
              onClose={() => create(false)}
              onCreated={(name) => {
                create(false);
                navigate(
                  "/projects/" +
                    encodeURIComponent(name) +
                    "/services/new?workspace=1",
                );
              }}
            />
          )}
        </div>
      </div>
      <div className="pw-panel pw-stats">
        <div>
          Projects<b>{projects.length}</b>
        </div>
        <div>
          Services<b>{projects.reduce((n, p) => n + p.services.length, 0)}</b>
        </div>
        <div>
          Healthy projects
          <b>
            {busy
              ? "…"
              : projects.filter((p) => summary(p)?.status?.phase === "healthy")
                  .length}
          </b>
        </div>
      </div>
      {failed && (
        <p role="status">
          Some project health data is unavailable. Refresh to try again.
        </p>
      )}
      <div className="pw-head pw-section">
        <h2>All projects</h2>
        <Find name="project" value={query} set={setQuery} />
      </div>
      <div className="pw-grid">
        {pageItems.map((p) => {
          const app = summary(p);
          const latest = recent(p, app?.environments)[0];
          return (
            <Link
              key={p.id}
              className="pw-panel pw-card"
              to={nativeProjectPath(p)}
            >
              <div className="pw-row">
                <Mark project={p} />
                <h2>{title(p)}</h2>
                <ArrowUpRight size={17} className="ml-auto text-slate-400" />
              </div>
              <p>
                {app?.description ||
                  [p.sourceProject || p.name, p.sourceApp]
                    .filter(Boolean)
                    .join(" / ")}
              </p>
              <div className="pw-row pw-mini">
                {p.services.slice(0, 5).map((s) => (
                  <Mark key={s.id} service={s} />
                ))}
                {p.services.length}{" "}
                {p.services.length === 1 ? "service" : "services"}
              </div>
              <div className="pw-head pw-footer">
                {p.services.length ? (
                  <StatusBadge status={app?.status?.phase ?? "unknown"} />
                ) : (
                  "No services"
                )}
                <small>{latest ? relative(latest.date) : p.name}</small>
              </div>
            </Link>
          );
        })}
      </div>
      {!total && (
        <p className="pw-panel pw-pad">
          {projects.length ? "No matching projects." : "No projects yet."}
        </p>
      )}
      <Pagination
        page={page}
        pageCount={pageCount}
        onPage={setPage}
        className="mt-4"
      />
      {!busy && <Activity rows={rows} />}
    </div>
  );
}

const tabs = {
  overview: "Overview",
  deployments: "Deployments",
  previews: "Previews",
  variables: "Variables & secrets",
  settings: "Settings",
};
export function ProjectWorkspace({ project: p }: { project: NativeProject }) {
  const { user } = useAuth();
  const [params, change] = useSearchParams();
  const requested = params.get("tab") ?? "";
  const tab = requested === "add" || Object.keys(tabs).includes(requested) ? requested : "overview";
  const [query, search] = useState("");
  const [filter, choose] = useState("");
  const [app, set] = useState<AppDetail>();
  const [error, fail] = useState("");
  const [revision, refresh] = useState(0);
  const path = legacyAppPath(p);
  const catalog = useNativeProjects();
  const navigate = useNavigate();
  const [detach, setDetach] = useState(false);
  const [danger, confirm] = useState<"rename" | "delete">();
  const [input, type] = useState("");
  const [pending, lock] = useState(false);
  const action = params.get("action");
  async function reload() {
    if (app) set((await getApp(app.project, app.name)).app);
  }
  async function manage(operation: () => Promise<unknown>, leave = false) {
    if (pending) return;
    fail("");
    lock(true);
    try {
      await operation();
      if (leave) {
        catalog.refresh();
        navigate("/", { replace: true });
      } else await reload();
    } catch (err) {
      fail(err instanceof Error ? err.message : "Operation failed.");
    } finally {
      lock(false);
    }
  }
  useEffect(() => {
    let live = true;
    fail("");
    if (p.sourceProject && p.sourceApp)
      getApp(p.sourceProject, p.sourceApp)
        .then((r) => {
          if (live) set(r.app);
        })
        .catch(() => {
          if (live) fail("Runtime data unavailable. Refresh to try again.");
        });
    return () => {
      live = false;
    };
  }, [p.id, p.sourceProject, p.sourceApp, revision]);
  const runner = useRunner(tab === "deployments" ? app : undefined);
  const envs = app?.environments ?? [];
  const stable = envs
    .filter((e) => e.envType !== "preview")
    .sort((a, b) => a.order - b.order);
  const [policy,setPolicy]=useState({defaultHours:8,maxHours:168});
  const previewService=params.get("service")||"";
  const eligibleServices = app?.previewsEnabled
    ? (app.components ?? []).filter(c => c.enabledInPreview) : [];
  const canPreview = !!app?.previewsEnabled &&
    (!previewService || eligibleServices.some(c => c.name === previewService));
  const [previews, setPreviews] = useState<AppEnvironmentSummary[]>();
  useEffect(() => {
    if (tab !== "previews" || !app) return;
    let live = true;
    listProjectPreviews(p.id).then(({ previews, policy }) => {
      if (!live) return;
      if(policy)setPolicy(policy);
      setPreviews(previews.map(item => {
        // Use the fresh list for membership and the runtime view for live health.
        const runtime = app.environments.find(e => e.envType === "preview" && e.envName === item.name);
        return { ...(runtime ?? {
          envName: item.name, envType: "preview", order: 0, isBase: false, deploy: true,
          namespace: item.namespace, urls: item.urls, status: item.status,
          }), preview: { previewName: item.name, baseEnv: item.baseEnv, lease:item.lease },
        };
      }));
    }).catch(err => {
      if (live) fail(err instanceof Error ? err.message : "Could not load previews.");
    });
    return () => { live = false; };
  }, [app, p.id, tab]);
  const deploying = previews?.some(item => {
    const timeline = item.preview?.lease?.timeline;
    return timeline && !timeline.readyAt;
  });
  useEffect(() => {
    if (tab !== "previews" || !deploying || pending) return;
    const timer = setInterval(() => refresh(n => n + 1), 15000);
    return () => clearInterval(timer);
  }, [tab, deploying, pending]);
  const selection = params.get("env") ?? params.get("environment");
  const selected: Record<string,string> = selection ? { environment: selection } : {};
  const current = selection ? envs.find(e => e.envName === selection) : stable[0];
  // Preview membership can change ahead of the runtime snapshot. Keep the
  // list accessible while it loads, then retire stale selections in place.
  useEffect(() => {
    if (tab !== "previews" || !selection || !previews) return;
    if (current && current.envType !== "preview") return;
    if (previews.some(item => item.envName === selection)) return;
    const next = new URLSearchParams(params);
    next.delete("env");
    next.delete("environment");
    change(next, { replace: true });
  }, [tab, selection, current, previews, params, change]);
  if (tab !== "previews" && app && selection && !current) return <p role="alert">Environment {selection} is unavailable. <Link className="underline" to={nativeProjectPath(p)}>Back to project</Link></p>;
  if (!p.canManage && (tab === "add" || params.has("configure"))) return <p role="alert">Project administrator access is required to configure services. <Link className="underline" to={nativeProjectPath(p)}>Back to project</Link></p>;
  const configuring = p.services.find(s=>s.id===params.get("configure"));
  const inventory = p.services.map((s) => {
    const c = app?.components?.find((c) => c.name === s.sourceComponent);
    const states = stable.map((e) => {
      const component = s.sourceComponent
        ? e.status?.components?.find((c) => c.component === s.sourceComponent)
        : undefined;
      const status = s.sourceComponent ? component : e.status;
      return {
        e,
        status,
        image: s.sourceComponent
          ? component?.image || component?.tag
          : e.release?.tag || e.release?.image,
      };
    });
    const health = states.some((r) => r.status?.phase === "degraded")
      ? "Degraded"
      : states.length && states.every((r) => r.status?.phase === "healthy")
        ? "Healthy"
        : "Pending";
    return {
      s,
      states,
      health,
      template: s.sourceComponent ? c?.template : app?.template?.name,
    };
  });
  const services = inventory.length <= 1 ? inventory : inventory.filter(
    ({ s, template, health }) =>
      (!filter || health === filter) &&
      [s.name, s.kind, template]
        .join(" ")
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  return (
    <div className="pw">
      <div className="pw-head">
        <div className="pw-row pw-hero">
          <Mark project={p} />
          <div>
            <h1>{title(p)}</h1>
            <p>
              {app?.description || p.name} · {p.services.length}{" "}
              {p.services.length === 1 ? "service" : "services"}
            </p>
          </div>
        </div>
        <div className="pw-row">
          <button
            className="pw-btn"
            title="Refresh"
            aria-label="Refresh"
            onClick={() => refresh((n) => n + 1)}
          >
            <RefreshCw size={16} />
          </button>
          {path && p.canManage && (
            <>
              {app?.components?.length ? (
                <button
                  className="pw-btn"
                  onClick={() => change({ ...selected, tab: "add" })}
                >
                  Manage services
                </button>
              ) : null}
              <Link
                to={nativeProjectPath(p) + "/services/new"}
                className="pw-btn pw-main"
              >
                <Plus size={16} />
                Add service
              </Link>
            </>
          )}
        </div>
      </div>
      <nav className="pw-tabs" aria-label="Project sections">
        {Object.entries(tabs).map(([key, label]) => (
          <button
            key={key}
            aria-pressed={key === tab}
            onClick={() => change({ ...selected, tab: key })}
          >
            {label}
          </button>
        ))}
      </nav>
      {error && <p role="alert">{error}</p>}
      {tab === "overview" && (
        <>
          <div className="pw-head pw-section">
            <h2>Services · {p.services.length}</h2>
            <button
              className="pw-link"
              onClick={() => change({ ...selected, tab: "deployments", action: "compare" })}
            >
              <GitCompare size={16} />
              Compare releases
            </button>
          </div>
          {inventory.length > 1 && <div className="pw-row mb-4">
            <Find name="service" value={query} set={search} />
            <select
              className="pw-btn"
              aria-label="Service health"
              value={filter}
              onChange={(e) => choose(e.target.value)}
            >
              <option value="">All statuses</option>
              <option>Healthy</option>
              <option>Degraded</option>
              <option>Pending</option>
            </select>
          </div>}
          <div className="pw-grid">
            {services.map(({ s, states, template }) => {
              const to = nativeServicePath(p, s);
              return (
                <article className="pw-panel pw-service" key={s.id}>
                  <div className="pw-service-title">
                  <Link to={selection ? to + "?env=" + encodeURIComponent(selection) : to} className="pw-row min-w-0 flex-1">
                    <Mark service={s} />
                    <div>
                      <h2 title={s.name}>{s.name}</h2>
                      <small title={template || s.kind}>
                        <span>{template === "persistent-volume-claim" ? "PVC" : template || s.kind}</span> ·{" "}
                        {s.stateful ? "Stateful" : "Stateless"}
                        {s.enabled === false ? " · Disabled" : ""}
                      </small>
                    </div>
                  </Link>
                  {p.canManage && path && app && current && current.envType!=="preview" && <button className="pw-btn" aria-label={"Configure "+s.name} title="Configure service" onClick={()=>{
                    const component=s.sourceComponent || app.components?.[0]?.name;
                    change({configure:s.id,env:current.envName,...(component?{component}:{editor:"values"})},{replace:true});
                  }}><SlidersHorizontal size={16}/></button>}
                  </div>
                  {states.map(({ e, status, image }) => (
                    <Link
                      className="pw-head"
                      key={e.envName}
                      to={to + "?env=" + encodeURIComponent(e.envName)}
                    >
                      <div>
                        <strong>{e.envName}</strong>
                        <small title={image || e.namespace}>
                          <span>{imageLabel(image)?.replace(/^[a-f0-9]{40}$/i, hash=>hash.slice(0,8)) || e.namespace}</span>
                          {status && (template || s.kind) !== "job" &&
                            " · " +
                              status.available +
                              "/" +
                              status.replicas +
                              " ready"}
                        </small>
                      </div>
                      {(template || s.kind) === "job" && status?.phase === "healthy" ? (
                        <span className="text-sm text-emerald-700">Completed</span>
                      ) : (
                        <StatusBadge status={status?.phase ?? "unknown"} />
                      )}
                    </Link>
                  ))}
                </article>
              );
            })}
          </div>
          {!services.length && (
            <p className="pw-panel pw-pad">
              {p.services.length
                ? "No matching services."
                : "Add your first service to get started."}
            </p>
          )}
          {app && <Activity rows={recent(p, envs)} />}
        </>
      )}
      {tab==="overview" && configuring && app && <ServiceWorkspace key={configuring.id} project={p} service={configuring} overview={{app,reload}}/>}
      {tab !== "overview" && !path && (
        <p>This project has no linked application.</p>
      )}
      {path && tab === "add" && app && (
        <WorkspaceAddService
          projectName={p.name}
          app={app}
          environment={current?.envName}
          onSaved={async () => {
            change({ ...selected, tab: "overview" });
            catalog.refresh();
            refresh((n) => n + 1);
          }}
        />
      )}
      {path && tab === "settings" && app && !p.canManage && <p>Project administrator access is required to edit settings.</p>}
      {p.canManage && path && tab === "settings" && app && (
        <>
          {user?.role === "org_admin" && (
            <section className="pw-panel pw-head mb-4 p-5">
              <div>
                <h2>Project migration</h2>
                <p>Review the GitOps layout, migrate this application or restore the original configuration owner.</p>
              </div>
              <MigrateProject key={p.id} scope={app.project} name={app.name} />
            </section>
          )}
          <details className="pw-panel p-5 mb-4">
            <summary className="cursor-pointer font-semibold">
              Environments &amp; delivery{" "}
              <small>Targets, namespaces and notifications</small>
            </summary>
            <section className="pw-head my-4">
              <h2>Delivery, notifications and targets</h2>
              <select
                aria-label="Settings environment"
                className="pw-btn"
                value={current?.envName ?? ""}
                onChange={(e) => change({ tab, environment: e.target.value })}
              >
                {stable.map((e) => (
                  <option key={e.envName}>{e.envName}</option>
                ))}
              </select>
            </section>
            <div className="mt-4">
              <SettingsTab
                hideDanger
                key={current?.envName}
                data={app}
                currentEnv={current ?? null}
                project={app.project}
                onSaved={reload}
                onRename={() => {
                  type("");
                  confirm("rename");
                }}
                onDelete={() => {
                  type("");
                  setDetach(false);
                  confirm("delete");
                }}
              />
            </div>
            <Link
              className="pw-link mt-4"
              to={"/projects/" + encodeURIComponent(app.project) + "/settings"}
            >
              Shared settings for {app.project}{" "}
              <ArrowUpRight size={16} />
            </Link>
          </details>
          <ProjectAccess
            key={app.project}
            project={app.project}
            admin={user?.role === "org_admin"}
          />
          <details className="pw-panel p-5">
            <summary className="font-semibold text-red-700">
              Danger zone<small>Rename or delete this project</small>
            </summary>
            <div className="mt-4 flex flex-wrap gap-3">
              <button
                className="pw-btn"
                onClick={() => {
                  type("");
                  confirm("rename");
                }}
              >
                Rename project
              </button>
              <button
                className="pw-btn text-red-700"
                onClick={() => {
                  type("");
                  setDetach(false);
                  confirm("delete");
                }}
              >
                Delete project
              </button>
            </div>
          </details>
          {danger && (
            <dialog
              ref={(d) => {
                if (d && !d.open) d.showModal();
              }}
              className="m-auto rounded-xl p-6 max-w-md backdrop:bg-black/40"
              onCancel={(e) => {
                e.preventDefault();
                if (!pending) confirm(undefined);
              }}
            >
              <form
                className="space-y-4"
                onSubmit={(e) => {
                  e.preventDefault();
                  void manage(
                    () =>
                      danger === "rename"
                        ? renameApp(app.project, app.name, input)
                        : deleteApp(app.project, app.name, detach),
                    true,
                  );
                }}
              >
                <h2>
                  {danger === "rename" ? "Rename" : "Delete"} {app.project}/
                  {app.name}
                </h2>
                <p>
                  {danger === "rename"
                    ? "All services will redeploy under the new name. Re-enter project secrets and update hardcoded references."
                    : "This removes all service records in this project. Only unchanged, verified GitOps files are eligible for cleanup. Argo CD may prune their workloads."}
                </p>
                {danger === "delete" && (
                  <label className="flex items-center gap-2">
                    <input type="checkbox" checked={detach} disabled={pending} onChange={e => setDetach(e.target.checked)} />
                    Remove from Suparship only and keep all GitOps files
                  </label>
                )}
                <label>
                  {danger === "rename"
                    ? "New name"
                    : "Type " + app.name + " to confirm"}
                  <input
                    className="w-full border rounded p-2"
                    required
                    disabled={pending}
                    value={input}
                    onChange={(e) => type(e.target.value)}
                  />
                </label>
                {error && <p role="alert">{error}</p>}
                <button
                  type="button"
                  className="pw-btn"
                  disabled={pending}
                  onClick={() => confirm(undefined)}
                >
                  Cancel
                </button>
                <button
                  className="pw-btn text-red-700"
                  disabled={
                    pending ||
                    (danger === "rename"
                      ? input === app.name ||
                        !/^[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(input)
                      : input !== app.name)
                  }
                >
                  Confirm {danger}
                </button>
              </form>
            </dialog>
          )}
        </>
      )}
      {path && app && tab === "previews" && !canPreview && (
        <p className="rounded-lg border border-slate-200 bg-white p-4 text-sm">
          {previewService ? "This service is unavailable for new previews." : "No services are enabled for previews."}
          {" "}A project administrator can enable previews in Configure Service → Settings.
        </p>
      )}
      {p.canDevelop && path && app && tab === "previews" && canPreview && (
        <WorkspaceRelease
          projectId={p.id}
          key={previewService}
          canManage={p.canManage}
          previewPolicy={policy}
          previewService={previewService || undefined}
          previewsOnly
          previews={previews}
          app={app}
          environment={current?.envName}
          onChanged={() =>
            void reload().catch(() => fail("Refresh to see changes."))
          }
        />
      )}
      {path && tab === "previews" && app && (
        <div className="mt-4">
          <fieldset disabled={pending}>
            <PreviewCI id={p.id}/>
            <label className="mb-4 block text-sm">Service scope
              <select className="ml-2 rounded border bg-white p-2" value={previewService} onChange={e=>change({tab,service:e.target.value})}>
                <option value="">All services</option>
                {(app.components ?? []).map(c=><option key={c.name}>{c.name}</option>)}
              </select>
            </label>
            {previews && <ProjectPreviews project={p} hours={policy.defaultHours} manage={manage}
              items={previews.filter(e=>!previewService || e.preview?.lease?.services?.includes(previewService) || (!e.preview?.lease && app.components?.some(c=>c.name===previewService && c.enabledInPreview)))}/>}
          </fieldset>
        </div>
      )}
      {path && tab === "deployments" && (
        <>
          <div className="pw-head pw-section">
            <h2>Deployments</h2>
            <div className="pw-row">
              {app && current && (
                <ArgoLinks project={app.project} app={app.name} env={current.envName}>
                  <ArgoLink allServices />
                </ArgoLinks>
              )}
              {[
                ["deployments", "History"],
                ["compare", "Compare environments"],
                ["reviews", "Change reviews"],
              ].map(([key, label]) => (
                <button
                  className="pw-btn"
                  key={key}
                  aria-pressed={(action || "deployments") === key}
                  onClick={() =>
                    change({
                      tab,
                      action: key ?? "deployments",
                      environment: current?.envName ?? "",
                    })
                  }
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
          <div className="pw-grid mb-5">
            {envs.map((e) => (
              <button
                key={e.envName}
                className="pw-panel pw-card"
                aria-pressed={current === e}
                onClick={() =>
                  change({
                    tab,
                    environment: e.envName,
                    action: action || "deployments",
                  })
                }
              >
                <div className="pw-head">
                  <strong>{e.envName}</strong>
                  <StatusBadge status={e.status.phase} />
                </div>
                <small>
                  {imageLabel(e.release?.image, e.release?.tag) || e.namespace}{" "}
                  · {e.status.available}/{e.status.replicas} ready
                </small>
              </button>
            ))}
          </div>
          {app && current && action !== "reviews" && action !== "compare" && (
            <div className="my-5 space-y-5">
              <section className="pw-panel overflow-x-auto">
                <table className="w-full text-left text-sm">
                  <caption className="px-5 py-4 text-left font-semibold">
                    Service releases
                  </caption>
                  <thead className="bg-slate-50 text-slate-600">
                    <tr>
                      <th className="px-5 py-3">Service</th>
                      {stable.map((e) => (
                        <th key={e.envName} className="px-5 py-3">
                          {e.envName}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {inventory.map(({ s, states }) => (
                      <tr key={s.id} className="border-t border-slate-100">
                        <td className="px-5 py-4">
                          <Link
                            className="pw-link"
                            to={
                              nativeServicePath(p, s) +
                              "?tab=deployments&env=" +
                              encodeURIComponent(current.envName)
                            }
                          >
                            {s.name}
                          </Link>
                        </td>
                        {states.map(({ e, image, status }) => (
                          <td className="px-5 py-4" key={e.envName}>
                            <div className="flex flex-wrap items-center gap-2">
                              <code title={image}>
                                {imageLabel(image) || "—"}
                              </code>
                              <StatusBadge
                                status={status?.phase ?? "unknown"}
                              />
                            </div>
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </section>
              {!p.canManage ? null : runner.status?.enrolled !== false ? (
                <RunnerRelease
                  key={runner.path + current.envName}
                  environment={current.envName}
                  runner={runner}
                />
              ) : (
                <WorkspaceRelease
                  projectId={p.id}
                  app={app}
                  environment={current.envName}
                  onChanged={() =>
                    void reload().catch(() => fail("Refresh to see changes."))
                  }
                />
              )}
            </div>
          )}
          {app && !current && <p>No stable deployments yet.</p>}
          {app && action === "compare" ? (
            <CompareEnvironments readOnly={!p.canManage} data={app} onSaved={reload} />
          ) : app && action === "reviews" ? (
            <ChangeReviews
              key={current?.envName}
              project={app.project}
              app={app.name}
              environment={
                current?.envType === "preview" ? "" : (current?.envName ?? "")
              }
            />
          ) : (
            current && (
              <Suspense fallback="Loading deployment history…">
                <History
                  hideRollback={!p.canManage || runner.status?.enrolled !== false}
                  clusterScope={releaseScope(current)}
                  key={current.envName}
                  project={p.sourceProject!}
                  appName={p.sourceApp!}
                  envName={current.envName}
                  onChanged={async () => refresh((n) => n + 1)}
                />
              </Suspense>
            )
          )}
        </>
      )}
      {path && tab === "variables" && app && (
        <Suspense fallback="Loading variables…">
          <Variables
            readOnly={!p.canDevelop}
            project={p.sourceProject!}
            appName={p.sourceApp!}
            environments={envs}
            selectedEnvName={selection}
          />
        </Suspense>
      )}
    </div>
  );
}
