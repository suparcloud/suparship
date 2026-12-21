import { ResourceTrends } from "./ResourceTrends";
import { useEffect, useState } from "react";
import { api } from "../lib/api";

type Totals = { cpuMilli: number; memoryBytes: number };
export type Sample = { usage?: Totals; restarts?: number };
const ranges = { "15m": 900, "1h": 3600, "6h": 21600, "24h": 86400 };
export type Cluster = Sample & {
  history?: (Sample & { at: number })[];
  interval?: number;
  window?: keyof typeof ranges;
  source?: string;
  cluster: string;
  pods: number;
  requests?: Totals;
};
export function ServiceResources({
  project,
  app,
  environment,
  component,
  compact = false,
}: {
  project: string;
  app: string;
  environment: string;
  component?: string;
  compact?: boolean;
}) {
  const [rows, setRows] = useState<Cluster[]>();
  const [refresh, reload] = useState(0);
  const [busy, setBusy] = useState(false);
  const [selected, change] = useState<keyof typeof ranges>();
  const range = selected ?? rows?.[0]?.window ?? "1h";
  const [failed, fail] = useState(false);
  const params = new URLSearchParams({
    environment,
    range: compact ? "15m" : (selected ?? "default"),
  });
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
    let timer: number;
    let interval = 15;
    setBusy(true);
    api
      .get<Cluster[]>(url)
      .then((result) => {
        if (active) {
          interval = result?.[0]?.interval || 15;
          fail(false);
          setRows(Array.isArray(result) ? result : []);
        }
      })
      .catch(() => {
        if (active) fail(true);
      })
      .finally(() => {
        if (active) {
          setBusy(false);
          timer = window.setTimeout(
            () => reload((n) => n + 1),
            interval * 1000,
          );
        }
      });
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [url, refresh]);
  return (
    <section className="space-y-4" aria-label="Resource charts">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold text-lg text-slate-900">
          Resources · {environment}
        </h2>
        {!compact && (
          <div
            role="group"
            aria-label="Time range"
            className="flex rounded-lg border border-slate-200 bg-white p-1"
          >
            {(Object.keys(ranges) as (keyof typeof ranges)[]).map((r) => (
              <button
                key={r}
                aria-pressed={range === r}
                className="rounded-md px-3 py-1 text-sm font-medium aria-pressed:bg-blue-600 aria-pressed:text-white"
                onClick={() => {
                  if (range !== r) {
                    change(r);
                    setRows(undefined);
                  }
                }}
              >
                {r}
              </button>
            ))}
          </div>
        )}
        <button
          className="text-blue-700 font-medium"
          disabled={busy}
          onClick={() => reload((n) => n + 1)}
        >
          Refresh resources
        </button>
      </div>
      {failed && (
        <p role="status">
          Refresh failed.{" "}
          {rows ? "Showing the last sample." : "Retrying automatically."}
        </p>
      )}
      {!rows ? (
        !failed && <p>Loading resources…</p>
      ) : !rows.length ? (
        <p>Resource data unavailable.</p>
      ) : (
        <>
          <ResourceTrends
            rows={rows}
            compact={compact}
            seconds={compact ? 900 : ranges[range]}
          />
          {!compact && (
            <>
              <h3 className="font-semibold text-slate-900">
                Requested and current usage
              </h3>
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
                                    {kind === "requests"
                                      ? "Requested"
                                      : "Usage"}
                                  </span>
                                  <div className="h-2 rounded bg-slate-100">
                                    {value !== undefined && (
                                      <div
                                        className={`rounded h-full ${kind === "requests" ? "bg-blue-500" : "bg-teal-500"}`}
                                        style={{
                                          width: (value / max) * 100 + "%",
                                        }}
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
        </>
      )}
    </section>
  );
}
