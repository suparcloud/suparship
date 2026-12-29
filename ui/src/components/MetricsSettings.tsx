import { useEffect, useState } from "react";
import { api } from "../lib/api";
import { listClusters } from "../lib/clusters";

const providers = {
  rolling: "Metrics Server",
  prometheus: "Prometheus",
  last9: "Last9",
  grafana: "Grafana Cloud",
  victoriametrics: "VictoriaMetrics",
  mimir: "Mimir",
  thanos: "Thanos",
};
type Backend = {
  provider: keyof typeof providers;
  url?: string;
  secret?: string;
  clusterLabel?: string;
  clusterValue?: string;
  namespaceLabel?: string;
  workloadLabel?: string;
};
type Config = {
  default: Backend;
  overrides: Record<string, Backend> | null;
  range: string;
  interval: number;
};
type Health = { success: number; attempt: number; error?: string };
const path = "/org/metrics";
const field =
  "block mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-normal";
const button =
  "rounded-lg border border-slate-300 bg-white px-3 py-2 font-semibold text-slate-700 disabled:opacity-50";
function Editor({
  value,
  update,
  cluster,
}: {
  value: Backend;
  update: (b: Backend) => void;
  cluster: string;
}) {
  const [target, setTarget] = useState({
    cluster,
    namespace: "",
    instance: "",
  });
  const [message, setMessage] = useState("");
  async function test() {
    setMessage("Checking…");
    try {
      const r = await api.post<{ samples: number; restarts: boolean }>(
        path + "/test",
        { backend: value, ...target },
      );
      setMessage(
        `${r.samples} CPU and memory samples · Restarts ${r.restarts ? "available" : "missing"}`,
      );
    } catch (e) {
      setMessage(e instanceof Error ? e.message : String(e));
    }
  }
  return (
    <div className="space-y-4" onChange={() => setMessage("")}>
      <div className="grid gap-3 md:grid-cols-3">
        <label>
          Provider
          <select
            className={field}
            value={value.provider}
            onChange={(e) =>
              update({ provider: e.target.value as Backend["provider"] })
            }
          >
            {Object.entries(providers).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </label>
        {value.provider !== "rolling" && (
          <>
            <label>
              Query base URL
              <input
                className={field}
                placeholder="https://… (before /api/v1)"
                value={value.url ?? ""}
                onChange={(e) => update({ ...value, url: e.target.value })}
              />
            </label>
            <label>
              Read credential Secret
              <input
                className={field}
                placeholder={
                  value.provider === "last9" ? "Required" : "Optional"
                }
                value={value.secret ?? ""}
                onChange={(e) => update({ ...value, secret: e.target.value })}
              />
            </label>
          </>
        )}
      </div>
      {value.provider === "rolling" ? (
        <p>Samples accumulate while charts are open.</p>
      ) : (
        <>
          <p className="text-xs text-slate-500">
            {value.provider === "last9"
              ? "In Last9, open Control Plane → Read Data → Bring Your Own Visualization. Copy the Read URL and use the cluster ID as username and a Query Token as password. Organization API tokens won’t work."
              : "Use a Prometheus read endpoint. Supply username and password or token for authentication."}{" "}
            For authenticated access, set the suparship.io/metrics-endpoint
            annotation on the Secret in suparship-system to the exact HTTPS
            query base URL.
          </p>
          <details>
            <summary className="cursor-pointer font-semibold text-blue-600">
              Label mappings
            </summary>
            <div className="mt-3 grid gap-3 md:grid-cols-2">
              {(
                [
                  ["clusterLabel", "Cluster label", "cluster"],
                  ["clusterValue", "Cluster value", "Cluster name"],
                  ["namespaceLabel", "Namespace label", "namespace"],
                  [
                    "workloadLabel",
                    "Workload label",
                    "label_app_kubernetes_io_instance",
                  ],
                ] as const
              ).map(([key, label, placeholder]) => (
                <label key={key}>
                  {label}
                  <input
                    className={field}
                    placeholder={placeholder}
                    value={value[key] ?? ""}
                    onChange={(e) =>
                      update({ ...value, [key]: e.target.value })
                    }
                  />
                </label>
              ))}
            </div>
          </details>
          <details>
            <summary className="cursor-pointer font-semibold text-blue-600">
              Test connection
            </summary>
            <div className="mt-3 flex flex-wrap items-end gap-3">
              {(["cluster", "namespace", "instance"] as const).map((k) => (
                <label key={k}>
                  {k === "instance"
                    ? "Workload instance"
                    : k === "cluster"
                      ? "Cluster"
                      : "Namespace"}
                  <input
                    className={field}
                    disabled={k === "cluster" && !!cluster}
                    value={target[k]}
                    onChange={(e) =>
                      setTarget({ ...target, [k]: e.target.value })
                    }
                  />
                </label>
              ))}
              <button
                type="button"
                className={button}
                disabled={message === "Checking…"}
                onClick={test}
              >
                Check metrics
              </button>
            </div>
            <p role="status">{message}</p>
          </details>
        </>
      )}
    </div>
  );
}
export function MetricsSettings() {
  const [cfg, set] = useState<Config>();
  const [health, status] = useState<Record<string, Health>>({});
  const [clusters, list] = useState<string[]>([]);
  const [message, notify] = useState("");
  const [saving, busy] = useState(false);
  function load(initial = false) {
    api
      .get<{ settings: Config; health: Record<string, Health> }>(path)
      .then((r) => {
        if (initial) set(r.settings);
        status(r.health ?? {});
      })
      .catch(() => notify("Could not load metrics settings."));
  }
  useEffect(() => {
    load(true);
    listClusters()
      .then((rows) => list(rows.map((c) => c.name)))
      .catch(() => notify("Could not load clusters."));
  }, []);
  async function save() {
    busy(true);
    try {
      await api.put(path, cfg);
      notify("Metrics settings saved.");
      load();
    } catch (e) {
      notify(String(e));
    } finally {
      busy(false);
    }
  }
  return (
    <section
      aria-label="Metrics"
      className="mt-6 space-y-5 rounded-2xl border border-slate-200 bg-white p-6 text-sm text-slate-700 shadow-sm"
      onChange={() => notify("")}
    >
      <h2 className="text-lg font-bold text-slate-900">Metrics</h2>
      {cfg && (
        <fieldset disabled={saving} className="space-y-5">
          <h3 className="font-semibold">Organization default</h3>
          <Editor
            value={cfg.default}
            cluster=""
            update={(b) => set({ ...cfg, default: b })}
          />
          <div className="flex gap-4">
            <label>
              Default range
              <select
                className={field}
                value={cfg.range}
                onChange={(e) => set({ ...cfg, range: e.target.value })}
              >
                {["15m", "1h", "6h", "24h"].map((v) => (
                  <option key={v}>{v}</option>
                ))}
              </select>
            </label>
            <label>
              Query interval
              <select
                className={field}
                value={cfg.interval}
                onChange={(e) =>
                  set({ ...cfg, interval: Number(e.target.value) })
                }
              >
                {[15, 30, 60].map((v) => (
                  <option key={v} value={v}>
                    {v} seconds
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div className="flex items-center justify-between border-t border-slate-200 pt-4">
            <h3 className="font-semibold">Cluster overrides</h3>
            <select
              aria-label="Add cluster override"
              className={button}
              value=""
              onChange={(e) =>
                set({
                  ...cfg,
                  overrides: {
                    ...cfg.overrides,
                    [e.target.value]: cfg.default,
                  },
                })
              }
            >
              <option value="" disabled>
                Add cluster override
              </option>
              {clusters
                .filter((c) => !cfg.overrides?.[c])
                .map((c) => (
                  <option key={c}>{c}</option>
                ))}
            </select>
          </div>
          {Object.entries(cfg.overrides ?? {}).map(([c, b]) => (
            <div key={c} className="space-y-3 rounded-xl bg-slate-50 p-4">
              <div className="flex justify-between">
                <strong>{c}</strong>
                <button
                  type="button"
                  className="text-blue-600"
                  onClick={() => {
                    const overrides = { ...cfg.overrides };
                    delete overrides[c];
                    set({ ...cfg, overrides });
                    notify("");
                  }}
                >
                  Use organization default
                </button>
              </div>
              <Editor
                cluster={c}
                value={b}
                update={(v) =>
                  set({ ...cfg, overrides: { ...cfg.overrides, [c]: v } })
                }
              />
            </div>
          ))}
          <div className="flex justify-between border-t border-slate-200 pt-4">
            <h3 className="font-semibold">Backend health</h3>
            <button
              type="button"
              className="text-blue-600"
              onClick={() => load()}
            >
              Refresh health
            </button>
          </div>
          {!Object.keys(health).length && (
            <p>No historical queries observed on this server yet.</p>
          )}
          {Object.entries(health).map(([c, h]) => (
            <p key={c}>
              <strong>{c}</strong> · {h.error ?? "Healthy"} · Last success{" "}
              {h.success
                ? new Date(h.success * 1000).toLocaleString()
                : "never"}
            </p>
          ))}
          <button
            type="button"
            onClick={save}
            className="rounded-lg bg-blue-600 px-4 py-2 font-semibold text-white"
          >
            Save metrics settings
          </button>
        </fieldset>
      )}
      <p role="status">{message}</p>
    </section>
  );
}
