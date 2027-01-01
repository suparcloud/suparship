import { useEffect, useState } from "react";
import type { PreviewLease } from "../types";

type Timeline = NonNullable<PreviewLease["timeline"]>;

function duration(from: string, to: number) {
  const ms = to - Date.parse(from);
  if (!Number.isFinite(ms) || ms < 0) return "—";
  if (ms < 1000) return "<1s";
  const seconds = Math.round(ms / 1000);
  return seconds < 60 ? seconds+"s" : Math.floor(seconds/60)+"m "+seconds%60+"s";
}

export function PreviewTimeline({ timeline: t }: { timeline: Timeline }) {
  const [now, setNow] = useState(Date.now);
  const stopped = t.readyAt || t.failedAt;
  useEffect(() => {
    if (stopped) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [stopped]);

  const end = stopped ? Date.parse(stopped) : now;
  const steps = [
    { name: "GitOps publication", start: t.requestedAt, finish: t.publishedAt },
    { name: "Argo CD sync", start: t.publishedAt, finish: t.syncedAt },
    { name: "Workloads ready", start: t.syncedAt, finish: t.readyAt },
  ];
  return <section aria-label="Deployment timeline" className="rounded-lg border border-slate-200 bg-slate-50 p-3">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h4 className="font-semibold">Deployment timeline</h4>
      <span className="tabular-nums">{stopped ? "Total" : "Elapsed"} · {duration(t.requestedAt, end)}</span>
    </div>
    <p className="mt-1 text-xs text-slate-600">Requested {new Date(t.requestedAt).toLocaleString()}</p>
    <ol className="mt-3 grid gap-3 sm:grid-cols-3">
      {steps.map(({ name, start, finish }) => {
        const active = start && !finish && !t.readyAt;
        const failed = active && t.failedAt;
        const state = finish ? "Complete" : failed ? "Failed" : active ? "In progress" : t.readyAt ? "Not observed" : "Waiting";
        return <li key={name}>
          <div className="font-medium">{name}</div>
          <div className={finish ? "text-emerald-700" : failed ? "text-red-700" : active ? "text-blue-700" : "text-slate-500"}>
            {state}{start && (finish || active) && <span className="tabular-nums"> · {duration(start, finish ? Date.parse(finish) : end)}</span>}
          </div>
        </li>;
      })}
    </ol>
    {t.failure && <p className="mt-2 text-red-700">{t.failure}</p>}
  </section>;
}
