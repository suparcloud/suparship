import { DeploymentViews } from "../components/DeploymentViews";
import { lazy, Suspense, useEffect, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { RefreshCw, Rocket, ListChecks } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { getApp, getAppDeploymentHistory } from "../lib/apps";
import { reviewBase, type ReviewAvailability } from "../lib/changeReviews";
import {
  nativeProjectPath,
  useNativeProjects,
  type NativeProject,
} from "../lib/nativeProjects";

const Reviews = lazy(() =>
  import("../components/ChangeReviews").then((m) => ({
    default: m.ChangeReviews,
  })),
);
const History = lazy(() =>
  import("./AppDetail").then((m) => ({ default: m.DeploymentsTab })),
);
type Row = {
  project: NativeProject;
  env: string;
  description: string;
  date?: string;
};
type State = { succeeded?: number; rows: Row[]; failed: string[]; loading: boolean };

// Keep the number of simultaneous reads bounded even on large catalogs.
async function collect(
  projects: NativeProject[],
  reviews: boolean,
  cancelled: () => boolean,
) {
  const rows: Row[] = [],
    failed: string[] = [];
  let succeeded = 0;
  const queue = projects.map((project) => async () => {
    const { sourceProject: p, sourceApp: a } = project;
    if (!p || !a) {
      failed.push(project.name);
      return;
    }
    const { app } = await getApp(p, a);
    for (const { envName: env, envType } of app.environments ?? []) {
      if (cancelled()) return;
      if (envType === "preview") continue;
      try {
        if (reviews) {
          const { requests } = await api.get<ReviewAvailability>(
            reviewBase(p, a, env),
          );
          const count = (requests ?? []).filter((r) =>
            ["open", "preparing"].includes(r.state),
          ).length;
          if (count)
            rows.push({
              project,
              env,
              description:
                count + " pending " + (count === 1 ? "change" : "changes"),
            });
        } else {
          const history = await getAppDeploymentHistory(p, a, env);
          if (history.available === false) {
            failed.push(project.name + " / " + env);
            continue;
          }
          for (const item of history.history ?? [])
            rows.push({
              project,
              env,
              description:
                "#" +
                item.id +
                " · " +
                (item.revision?.slice(0, 8) || item.targetRevision || "Sync"),
              date: item.deployedAt ?? item.deployStartedAt,
            });
        }
        succeeded++;
      } catch (e) {
        if (!(reviews && e instanceof ApiError && e.status === 404))
          failed.push(project.name + " / " + env);
        else succeeded++;
      }
    }
  });
  let index = 0;
  await Promise.all(
    Array.from({ length: 4 }, async () => {
      while (index < queue.length && !cancelled()) {
        const i = index++;
        try {
          await queue[i]!();
        } catch {
          failed.push(projects[i]!.name);
        }
      }
    }),
  );
  rows.sort((a, b) =>
    reviews
      ? a.project.name.localeCompare(b.project.name)
      : (Date.parse(b.date || "") || 0) - (Date.parse(a.date || "") || 0),
  );
  return { rows, failed, succeeded, loading: false };
}

export default function WorkspaceActivity() {
  const catalog = useNativeProjects();
  const reviews = useLocation().pathname === "/approvals";
  const [scope, setScope] = useState("");
  const [limit, setLimit] = useState(100);
  const [selected, open] = useState<Row>();
  const [revision, refresh] = useState(0);
  const [{ rows, failed, succeeded, loading }, set] = useState<State>({
    rows: [],
    failed: [],
    loading: true,
  });
  const projects = catalog.mode === "native" ? catalog.projects : undefined;
  useEffect(() => {
    let cancelled = false;
    open(undefined);
    setLimit(100);
    if (!projects) return;
    set({ rows: [], failed: [], loading: true });
    collect(
      projects.filter((p) => !scope || p.id === scope),
      reviews,
      () => cancelled,
    ).then((result) => {
      if (!cancelled) set(result);
    });
    return () => {
      cancelled = true;
    };
  }, [projects, reviews, scope, revision]);
  const Icon = reviews ? ListChecks : Rocket;
  const reload = () => refresh((n) => n + 1);
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-bold tracking-tight">
            {reviews ? "Approvals" : "Deployments"}
          </h1>
          <p className="mt-2 text-sm text-slate-500">
            {reviews
              ? "Review open configuration changes by project and environment."
              : "Track deployment history across project environments."}
          </p>
        </div>
        <div className="flex flex-wrap gap-2 text-sm">
          <select
            aria-label="Filter by project"
            className="max-w-full rounded-lg border border-slate-200 bg-white p-2"
            value={scope}
            onChange={(e) => setScope(e.target.value)}
          >
            <option value="">All projects</option>
            {projects?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.displayName || p.name} · {p.name}
              </option>
            ))}
          </select>
          <button
            className="flex items-center gap-2 rounded-lg border border-slate-200 bg-white px-3 py-2"
            onClick={projects ? reload : catalog.refresh}
          >
            <RefreshCw size={15} /> Refresh
          </button>
        </div>
      </div>
      {!reviews && <DeploymentViews />}
      {catalog.mode === "error" ? (
        <p role="alert">{catalog.message}</p>
      ) : loading ? (
        <p role="status">Loading activity…</p>
      ) : (
        <>
          {!!failed.length && !succeeded && (
            <div role="alert" className="rounded-xl bg-red-50 p-4 text-red-800">
              Could not load {reviews ? "approvals" : "deployments"} for {failed.join(", ")}.
              <button className="ml-3 underline" onClick={reload}>Retry</button>
            </div>
          )}
          {!!failed.length && !!succeeded && (
            <details className="rounded-xl bg-amber-50 p-4 text-sm text-amber-900">
              <summary>Partial results · Some activity is unavailable ({failed.length})</summary>
              {failed.join(", ")}
            </details>
          )}
          {selected && (
            <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-5">
              <div className="flex items-center justify-between gap-3">
                <h2 className="font-semibold">
                  {selected.project.name} · {selected.env}
                </h2>
                <button className="text-sm text-blue-700" onClick={reload}>
                  Close
                </button>
              </div>
              <Suspense fallback="Loading…">
                {reviews ? (
                  <Reviews
                    key={selected.project.id + selected.env}
                    project={selected.project.sourceProject!}
                    app={selected.project.sourceApp!}
                    environment={selected.env}
                  />
                ) : (
                  <History
                    hideRollback={!selected.project.canManage}
                    key={selected.project.id + selected.env}
                    project={selected.project.sourceProject!}
                    appName={selected.project.sourceApp!}
                    envName={selected.env}
                    onChanged={async () => reload()}
                  />
                )}
              </Suspense>
            </section>
          )}
          {!rows.length && failed.length ? null : !rows.length ? (
            <div className="rounded-xl border border-slate-200 bg-white p-12 text-center text-sm text-slate-600">
              <Icon size={28} className="mx-auto mb-3 text-blue-600" />
              {reviews
                ? "No pending changes to display"
                : "No deployments to display"}
            </div>
          ) : (
            <div className="divide-y divide-slate-100 rounded-xl border border-slate-200 bg-white">
              {rows.slice(0, limit).map((row, i) => (
                <div
                  key={i}
                  className="grid items-center gap-3 p-5 text-sm md:grid-cols-[2fr_1fr_1fr_1.5fr_auto]"
                >
                  <Link
                    className="font-semibold text-slate-900 hover:text-blue-700"
                    to={nativeProjectPath(row.project) + "?environment=" + encodeURIComponent(row.env)}
                  >
                    {row.project.displayName || row.project.name}
                    <span className="block text-xs font-normal text-slate-500">
                      {row.project.name}
                    </span>
                  </Link>
                  <span className="w-fit rounded-full bg-blue-50 px-3 py-1 text-xs font-medium text-blue-700">
                    {row.env}
                  </span>
                  <span>{row.description}</span>
                  <span className="text-slate-500">
                    {row.date && new Date(row.date).toLocaleString()}
                  </span>
                  <button
                    className="text-left font-semibold text-blue-700"
                    onClick={(e) => {
                      open(row);
                      e.currentTarget.closest("main")?.scrollTo(0, 0);
                    }}
                  >
                    {reviews ? "Review" : "View history"} →
                  </button>
                </div>
              ))}
              {rows.length > limit && (
                <p className="p-4 text-sm text-slate-500">
                  Showing {limit} of {rows.length}.{" "}
                  <button
                    className="text-blue-700"
                    onClick={() => setLimit((value) => value + 100)}
                  >
                    Show more
                  </button>
                </p>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}
