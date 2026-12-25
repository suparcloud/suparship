import { useWorkspaceView } from "./WorkspaceCopy";
import { useState } from "react";
import type { AppDetail } from "../types";
import { getApp, updateApp, type UpdateAppRequest } from "../lib/apps";
import {
  getAppEnvEnvConfig,
  updateAppEnvEnvConfig,
  type EnvConfig,
} from "../lib/envconfig";
import {
  applyConfigChanges,
  compareConfig,
  type ConfigDifference,
} from "../lib/configComparison";
import { deepEqual } from "../lib/yamlDoc";

interface Group {
  name: string;
  component?: string;
  variables?: boolean;
  target: Record<string, unknown>;
  changes: ConfigDifference[];
}
export function CompareEnvironments({
  data,
  onSaved,
}: {
  data: AppDetail;
  onSaved: () => Promise<void>;
}) {
  const workspace = useWorkspaceView();
  const envs = data.environments.filter((e) => e.envType !== "preview");
  const [source, setSource] = useState(envs[0]?.envName ?? "");
  const [target, setTarget] = useState(envs[1]?.envName ?? "");
  const [groups, setGroups] = useState<Group[]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [targetConfig, setTargetConfig] = useState<EnvConfig>({});
  const [loaded, setLoaded] = useState(false);
  const [review, setReview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const id = (g: number, c: number) => `${g}:${c}`;
  function values(
    app: AppDetail,
    env: string,
    component?: string,
  ): Record<string, unknown> {
    return component
      ? (app.components.find((c) => c.name === component)?.envValues?.[env] ??
          {})
      : (app.envRawValues?.[env] ?? {});
  }
  async function compare() {
    setBusy(true);
    setMessage("");
    setLoaded(false);
    setReview(false);
    setSelected(new Set());
    try {
      const [{ app }, from, to] = await Promise.all([
        getApp(data.project, data.name),
        getAppEnvEnvConfig(data.project, data.name, source),
        getAppEnvEnvConfig(data.project, data.name, target),
      ]);
      const scopes =
        app.components.length > 1
          ? app.components.map((c) => ({ name: c.name, component: c.name }))
          : [{ name: workspace ? "Service values" : "Component values", component: undefined }];
      setGroups([
        ...scopes.map((g) => ({
          ...g,
          target: values(app, target, g.component),
          changes: compareConfig(
            values(app, source, g.component),
            values(app, target, g.component),
          ),
        })),
        {
          name: workspace ? "Project variables" : "App variables",
          variables: true,
          target: to.vars ?? {},
          changes: compareConfig(from.vars ?? {}, to.vars ?? {}),
        },
      ]);
      setTargetConfig(to);
      setLoaded(true);
    } catch (error) {
      setMessage(
        error instanceof Error
          ? error.message
          : "Unable to compare environments",
      );
    } finally {
      setBusy(false);
    }
  }
  async function save() {
    setBusy(true);
    setMessage("");
    try {
      const [{ app }, cfg] = await Promise.all([
        getApp(data.project, data.name),
        getAppEnvEnvConfig(data.project, data.name, target),
      ]);
      const chosen = groups
        .map((group, g) => ({
          ...group,
          changes: group.changes.filter((_, c) => selected.has(id(g, c))),
        }))
        .filter((g) => g.changes.length);
      for (const group of chosen) {
        const current = group.variables
          ? (cfg.vars ?? {})
          : values(app, target, group.component);
        if (
          !deepEqual(group.target, current) ||
          (group.variables &&
            !deepEqual(cfg.secretRefs, targetConfig.secretRefs))
        )
          throw new Error(
            "The target changed since comparison. Compare again before saving.",
          );
      }
      const req: UpdateAppRequest = {};
      for (const group of chosen.filter((g) => !g.variables)) {
        const next = applyConfigChanges(group.target, group.changes);
        if (group.component) {
          req.envComponentValues ??= { [target]: {} };
          req.envComponentValues[target]![group.component] = next;
        } else req.envRawValues = { [target]: next };
      }
      // Two APIs: report partial completion explicitly instead of claiming atomicity.
      if (Object.keys(req).length)
        await updateApp(data.project, data.name, req);
      const vars = chosen.find((g) => g.variables);
      if (vars) {
        try {
          await updateAppEnvEnvConfig(data.project, data.name, target, {
            secretRefs: targetConfig.secretRefs,
            vars: applyConfigChanges(vars.target, vars.changes) as Record<
              string,
              string
            >,
          });
        } catch {
          throw new Error(
            Object.keys(req).length
              ? workspace ? "Service values were saved. Compare again to retry project variables." : "Component values were saved; app variables failed. Compare again to retry the remaining changes."
              : workspace ? "Project variables could not be saved." : "App variables could not be saved.",
          );
        }
      }
      setSelected(new Set());
      setLoaded(false);
      setReview(false);
      setMessage(`Selected configuration saved to ${target}.`);
      await onSaved();
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Save failed");
    } finally {
      setBusy(false);
    }
  }
  const selectClass =
    "rounded-md border border-gray-300 bg-white px-3 py-2 text-sm";
  return (
    <section className="configuration-comparison space-y-4 rounded-xl border border-gray-200 bg-white p-5">
      <h2 className="text-base font-semibold text-gray-900">
        Compare environments
      </h2>
      <p className="text-sm text-gray-500">
        {workspace ? "Select saved service values and project variables to carry forward." : "Select saved component values and app variables to carry forward."} Review changes before applying them to the target environment.
      </p>
      <div className="flex flex-wrap items-end gap-3">
        <label className="grid gap-1 text-xs text-gray-600">
          Source
          <select
            className={selectClass}
            value={source}
            disabled={busy}
            onChange={(e) => {
              setSource(e.target.value);
              setLoaded(false);
              setReview(false);
            }}
          >
            {envs.map((e) => (
              <option key={e.envName}>{e.envName}</option>
            ))}
          </select>
        </label>
        <span className="pb-2">→</span>
        <label className="grid gap-1 text-xs text-gray-600">
          Target
          <select
            className={selectClass}
            value={target}
            disabled={busy}
            onChange={(e) => {
              setTarget(e.target.value);
              setLoaded(false);
              setReview(false);
            }}
          >
            {envs.map((e) => (
              <option key={e.envName}>{e.envName}</option>
            ))}
          </select>
        </label>
        <button
          className={selectClass}
          onClick={compare}
          disabled={busy || !source || !target || source === target}
        >
          {busy ? "Working…" : "Compare saved configuration"}
        </button>
      </div>
      {message && (
        <p role="status" className="rounded-md bg-gray-50 p-3 text-sm">
          {message}
        </p>
      )}
      {loaded && (
        <>
          {review && (
            <p className="rounded-md border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900">
              Review {selected.size} changes to <strong>{target}</strong>.
              Saving publishes configuration to GitOps and can roll workloads.
            </p>
          )}
          {groups.map((group, g) => (
            <div key={group.name} className="overflow-x-auto">
              <h3 className="my-3 text-sm font-semibold">{group.name}</h3>
              {!group.changes.length && (
                <p className="text-xs text-gray-500">
                  No override differences.
                </p>
              )}
              {!!group.changes.length && (
                <table className="w-full table-fixed text-left text-xs">
                  <thead className="bg-gray-50 text-gray-600">
                    <tr>
                      <th className="w-10 p-2">Use</th>
                      <th className="p-2">Setting</th>
                      <th className="p-2">{target} · current</th>
                      <th className="p-2">{source} · proposed</th>
                    </tr>
                  </thead>
                  <tbody>
                    {group.changes.map(
                      (change, c) =>
                        (!review || selected.has(id(g, c))) && (
                          <tr
                            key={id(g, c)}
                            className="border-b border-gray-100"
                          >
                            <td className="p-2">
                              <input
                                type="checkbox"
                                aria-label={`Copy ${group.name} ${change.path.join(" / ")}`}
                                checked={selected.has(id(g, c))}
                                disabled={review || busy}
                                onChange={(e) =>
                                  setSelected((old) => {
                                    const next = new Set(old);
                                    if (e.target.checked) next.add(id(g, c));
                                    else next.delete(id(g, c));
                                    return next;
                                  })
                                }
                              />
                            </td>
                            <td className="break-all p-2 font-mono">
                              {change.path.join(" / ")}
                            </td>
                            <td className="break-all p-2 font-mono">
                              {JSON.stringify(change.target) ??
                                "Not overridden"}
                            </td>
                            <td className="break-all p-2 font-mono">
                              {change.remove
                                ? "Remove target override"
                                : JSON.stringify(change.source)}
                            </td>
                          </tr>
                        ),
                    )}
                  </tbody>
                </table>
              )}
            </div>
          ))}
          <div className="sticky bottom-0 flex items-center justify-end gap-3 border-t bg-white py-3">
            {review && (
              <button
                className={selectClass}
                disabled={busy}
                onClick={() => setReview(false)}
              >
                Back
              </button>
            )}
            <button
              className="rounded-md bg-gray-900 px-4 py-2 text-sm font-medium text-white disabled:opacity-50"
              disabled={!selected.size || busy}
              onClick={() => (review ? void save() : setReview(true))}
            >
              {review
                ? `Save ${selected.size} changes to ${target}`
                : `Review ${selected.size} changes`}
            </button>
          </div>
        </>
      )}
    </section>
  );
}
