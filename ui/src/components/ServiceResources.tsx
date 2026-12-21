import { useEffect, useState } from "react";
import { api } from "../lib/api";

type Totals = { cpuMilli: number; memoryBytes: number };
type Cluster = {
  cluster: string;
  pods: number;
  requests?: Totals;
  usage?: Totals;
};
export function ServiceResources({
  project,
  app,
  environment,
  component,
}: {
  project: string;
  app: string;
  environment: string;
  component?: string;
}) {
  const [rows, setRows] = useState<Cluster[]>();
  const [refresh, reload] = useState(0);
  const [busy, setBusy] = useState(false);
  const params = new URLSearchParams({ environment });
  if (component) params.set("component", component);
  const url =
    "/projects/" +
    encodeURIComponent(project) +
    "/apps/" +
    encodeURIComponent(app) +
    "/resources?" +
    params;
  useEffect(() => {
    let active = true;
    setBusy(true);
    api
      .get<Cluster[]>(url)
      .then((result) => {
        if (active) setRows(Array.isArray(result) ? result : []);
      })
      .catch(() => {
        if (active) setRows([]);
      })
      .finally(() => {
        if (active) setBusy(false);
      });
    return () => {
      active = false;
    };
  }, [url, refresh]);
  return (
    <section className="space-y-4" aria-label="Resource charts">
      <div className="flex items-center justify-between gap-2">
        <h2 className="font-semibold text-lg text-slate-900">
          Resources · {environment}
        </h2>
        <button
          className="text-blue-700 font-medium"
          disabled={busy}
          onClick={() => reload((n) => n + 1)}
        >
          Refresh resources
        </button>
      </div>
      {!rows ? (
        <p>Loading resources…</p>
      ) : !rows.length ? (
        <p>Resource data unavailable.</p>
      ) : (
        <>
          <div className="grid gap-4 md:grid-cols-2">
            {(["cpuMilli", "memoryBytes"] as const).map((metric) => {
              const max = Math.max(
                1,
                ...rows.flatMap((r) => [
                  r.requests?.[metric] || 0,
                  r.usage?.[metric] || 0,
                ]),
              );
              const format = (n: number) =>
                metric === "cpuMilli"
                  ? n + " mCPU"
                  : Number((n / 1048576).toFixed(1)) + " MiB";
              return (
                <article
                  key={metric}
                  className="rounded-xl border border-slate-200 bg-white p-5 space-y-4"
                >
                  <h3 className="font-semibold text-base text-slate-900">
                    {metric === "cpuMilli" ? "CPU" : "Memory"}
                  </h3>
                  {rows.map((r) => (
                    <div className="space-y-2" key={r.cluster}>
                      <div className="flex justify-between">
                        <strong>{r.cluster}</strong>
                        {r.requests && <span>{r.pods} running pods</span>}
                      </div>
                      {!r.requests ? (
                        <p>Cluster data unavailable</p>
                      ) : (
                        (["requests", "usage"] as const).map((kind) => {
                          const value = r[kind]?.[metric];
                          return (
                            <div
                              className="grid grid-cols-[5rem_1fr_auto] items-center gap-3 text-xs"
                              key={kind}
                            >
                              <span>
                                {kind === "requests" ? "Requested" : "Usage"}
                              </span>
                              <div className="h-2 rounded bg-slate-100">
                                {value !== undefined && (
                                  <div
                                    className={`rounded h-full ${kind === "requests" ? "bg-blue-500" : "bg-teal-500"}`}
                                    style={{ width: (value / max) * 100 + "%" }}
                                  />
                                )}
                              </div>
                              <span className="tabular-nums">
                                {value === undefined
                                  ? "Unavailable"
                                  : format(value)}
                              </span>
                            </div>
                          );
                        })
                      )}
                    </div>
                  ))}
                </article>
              );
            })}
          </div>
          {rows.some((r) => r.requests && !r.usage) && (
            <p className="text-xs">
              Usage requires Metrics API samples for all running containers.
              Requests come from pod specifications.
            </p>
          )}
        </>
      )}
    </section>
  );
}
