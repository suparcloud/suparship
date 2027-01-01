import { useEffect, useState } from "react";
import { Server, ArrowRight } from "lucide-react";
import type { AppDetail } from "../types";
import { listOrgEnvironments, type OrgEnvironment } from "../lib/settings";
import { updateApp } from "../lib/apps";
import { stringifyOverlay } from "../lib/yamlDoc";
import type { ComponentDraft } from "./ComposeComponents";

export function resolveTargets(env?: OrgEnvironment, selection?: string[]) {
  const refs = env?.clusterRefs ?? [];
  if (
    selection?.includes("*") ||
    (!selection?.length && env?.deployMode === "all")
  )
    return refs;
  if (selection?.length) return selection;
  const active = env?.activeClusterRef || refs[0];
  return active ? [active] : [];
}

export function useEnvironment(name: string) {
  const [result, set] = useState<{ name: string; env?: OrgEnvironment }>();
  useEffect(() => {
    if (!name) return;
    let live = true;
    listOrgEnvironments()
      .then(({ environments }) => {
        if (live) set({ name, env: environments.find((e) => e.name === name) });
      })
      .catch(() => {
        if (live) set({ name });
      });
    return () => {
      live = false;
    };
  }, [name]);
  return result?.name === name ? result.env : undefined;
}

const primary =
  "rounded-lg bg-blue-700 px-4 py-2 text-sm font-medium text-white disabled:opacity-50";
export function usePlacement(
  env?: OrgEnvironment,
  app?: AppDetail,
  promotion = false,
) {
  const name = env?.name ?? "";
  const current = app?.targetClusters?.[name] ?? [];
  const future = app?.nextTargets?.[name];
  const saved = future ?? current;
  const [selection, set] = useState<string[] | null>();
  const [remember, keep] = useState(false);
  const [confirmed, confirm] = useState(false);
  const [review, show] = useState(false);
  function reset() {
    set(undefined);
    keep(false);
    confirm(false);
    show(false);
  }
  const initial = promotion ? saved : current;
  const chosen = selection === undefined ? initial : (selection ?? []);
  const custom =
    selection === undefined ? !!initial.length : selection !== null;
  const before = app ? resolveTargets(env, current) : [];
  const after = custom ? resolveTargets(env, chosen) : resolveTargets(env);
  const empty = custom && !chosen.length;
  const removed = before.filter((c) => !after.includes(c));
  const changed =
    JSON.stringify(chosen) !== JSON.stringify(initial) ||
    (!promotion && !!future && selection !== undefined);
  const invalid =
    empty || !!chosen.some((c) => c !== "*" && !env?.clusterRefs?.includes(c));
  const needsConfirmation = !!removed.length && !confirmed;
  const refs = env?.clusterRefs ?? [];
  const summary = empty
    ? "Choose at least one cluster"
    : after.join(", ") || "Environment default";
  function change(value: string[] | null) {
    set(value);
    confirm(false);
    show(false);
  }
  const added = after.filter((c) => !before.includes(c));
  const panel = env && (
    <section className="space-y-3 rounded-xl border border-slate-200 bg-white p-4 text-sm text-slate-800">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <b>Deployment plan · {name}</b>
        <span className="rounded-full bg-blue-50 px-3 py-1 text-xs text-blue-800">
          {empty ? 0 : after.length || "Default"}{" "}
          {after.length === 1 ? "cluster" : "clusters"}
        </span>
      </div>
      <p className="break-words">{summary}</p>
      {app && !invalid && (
        <div className="grid grid-cols-3 gap-2 rounded-lg bg-slate-50 p-3 text-xs text-slate-600">
          <span>
            Current{" "}
            <b className="block text-base text-slate-900">{before.length}</b>
          </span>
          <span>
            Adding{" "}
            <b className="block text-base text-blue-700">{added.length}</b>
          </span>
          <span>
            Removing{" "}
            <b className="block text-base text-amber-800">{removed.length}</b>
          </span>
        </div>
      )}
      {app && (
        <p className="text-xs text-slate-600">
          Shared by all services in {app.displayName || app.name}. Changes
          affect the entire project.
        </p>
      )}
      {!review && refs.length > 1 && (
        <details className="border-t border-slate-100 pt-3">
          <summary className="cursor-pointer font-medium text-blue-700">
            Advanced · Target clusters
          </summary>
          <div className="my-3 flex flex-wrap gap-3">
            <label>
              <input
                type="radio"
                checked={!custom}
                onChange={() => change(null)}
              />{" "}
              Environment default
            </label>
            <label>
              <input
                type="radio"
                checked={custom}
                onChange={() => change(resolveTargets(env))}
              />{" "}
              Choose clusters
            </label>
          </div>
          {custom &&
            refs.map((c) => (
              <label
                key={c}
                className="mb-2 flex cursor-pointer items-center gap-3 rounded-lg border border-slate-200 p-3 has-[:checked]:border-blue-400 has-[:checked]:bg-blue-50"
              >
                <input
                  type="checkbox"
                  checked={!empty && after.includes(c)}
                  onChange={(e) =>
                    change(
                      e.target.checked
                        ? [...(empty ? [] : after), c]
                        : after.filter((n) => n !== c),
                    )
                  }
                />
                <Server size={16} />
                <span className="min-w-0 flex-1 break-words">{c}</span>
                <small>
                  {before.includes(c)
                    ? "Current"
                    : !empty && after.includes(c)
                      ? "New target"
                      : ""}
                </small>
              </label>
            ))}
          {custom && (
            <label>
              <input
                type="checkbox"
                checked={chosen.includes("*")}
                onChange={(e) => change(e.target.checked ? ["*"] : [...refs])}
              />{" "}
              Include all current and future clusters
            </label>
          )}
        </details>
      )}
      {invalid && (
        <p role="alert" className="text-red-700">
          Select at least one cluster or choose Environment default.
        </p>
      )}
      {promotion && changed && !review && (
        <label className="block">
          <input
            type="checkbox"
            checked={remember}
            onChange={(e) => keep(e.target.checked)}
          />{" "}
          Remember for future promotions
        </label>
      )}
      {(promotion || future) && (
        <p className="text-xs text-slate-600">
          Future promotions ·{" "}
          {resolveTargets(
            env,
            promotion
              ? remember && changed
                ? chosen
                : saved
              : changed
                ? chosen
                : saved,
          ).join(", ") || "Environment default"}
        </p>
      )}
      {promotion && changed && !remember && (
        <p className="text-xs text-amber-800">
          One-time rollout. The next promotion, including automatic delivery,
          restores saved targets and can remove temporary deployments.
        </p>
      )}
      {!!removed.length && !invalid && (
        <div className="rounded-lg bg-amber-50 p-3 text-amber-900">
          <b>Remove from {removed.join(", ")}</b>
          <p>
            GitOps may delete workloads and persistent data on these clusters.
          </p>
          <label>
            <input
              type="checkbox"
              checked={confirmed}
              onChange={(e) => confirm(e.target.checked)}
            />{" "}
            Confirm removal for all project services
          </label>
        </div>
      )}
    </section>
  );
  return {
    panel,
    resolved: empty ? [] : after,
    reset,
    review,
    show,
    changed,
    invalid,
    needsConfirmation,
    chosen,
    custom,
    summary,
    patch: changed ? { targetClusters: { [name]: chosen } } : {},
    targets:
      promotion && (changed || future)
        ? {
            clusters: chosen,
            previous: current,
            remember: !changed || remember,
            confirmRemoval: confirmed,
          }
        : undefined,
  };
}

export function TargetSettings({
  app,
  env,
  reload,
}: {
  app: AppDetail;
  env: OrgEnvironment;
  reload: () => void;
}) {
  const plan = usePlacement(env, app);
  const [busy, save] = useState(false);
  const [message, report] = useState("");
  return (
    <fieldset disabled={busy} className="space-y-3">
      {plan.panel}
      <p className="text-xs text-slate-600">
        Saving updates existing deployments and sets targets for manual and
        automatic promotions.
      </p>
      <button
        className={primary}
        disabled={!plan.changed || plan.invalid || plan.needsConfirmation}
        onClick={async () => {
          save(true);
          report("");
          try {
            await updateApp(app.project, app.name, plan.patch);
            plan.reset();
            await reload();
            report("Deployment targets saved.");
          } catch (err) {
            report(
              err instanceof Error ? err.message : "Could not save targets.",
            );
          } finally {
            save(false);
          }
        }}
      >
        {busy ? "Saving…" : "Save deployment targets"}
      </button>
      <p role="status">{message}</p>
    </fieldset>
  );
}

export function ServiceReview({
  drafts,
  base,
  projectVars = [],
}: {
  projectVars?: string[];
  drafts: ComponentDraft[];
  base: string;
}) {
  return (
    <section className="space-y-3 rounded-xl border border-slate-200 bg-white p-5 text-sm">
      <h2 className="flex items-center gap-2 font-semibold">
        Review changes <ArrowRight size={16} /> {base}
      </h2>
      {projectVars.length > 0 && (
        <p>Project variables · {[...new Set(projectVars)].join(", ")}</p>
      )}
      {drafts.map((d, i) => (
        <div className="border-t border-slate-100 pt-3" key={i}>
          <b>{d.name}</b> · {d.template} {d.templateVersion} · {d.type}
          <p className="mt-2 text-slate-600">
            Exposure {d.exposeMode} · {d.stateful ? "Stateful" : "Stateless"} ·{" "}
            {d.previewEnabled ? "Previews enabled" : "Previews off"}
          </p>
          <p className="mt-2 text-slate-600">
            Service variables ·{" "}
            {d.envEnvVars[base]?.envVars?.map((v) => v.name).join(", ") ||
              "No overrides"}
          </p>
          <h3 className="mt-5 font-semibold text-emerald-700">
            Proposed values
          </h3>
          <p className="text-xs text-slate-500">
            Only overrides are published. Other settings inherit template
            defaults.
          </p>
          <pre className="mt-2 max-h-60 overflow-auto rounded-lg bg-slate-950 p-3 text-xs text-slate-100">
            {stringifyOverlay(d.envValues[base]) || "# Using template defaults"}
          </pre>
        </div>
      ))}
    </section>
  );
}
