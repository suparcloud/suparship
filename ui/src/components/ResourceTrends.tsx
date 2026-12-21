import { useState } from "react";
import type { Cluster, Sample } from "./ServiceResources";

const metrics = ["CPU usage", "Memory", "Restarts"] as const;
type Metric = (typeof metrics)[number];
const palette = [
  "#275cea",
  "#049a87",
  "#7946df",
  "#cf650f",
  "#bf4781",
  "#1585ad",
];
type Point = { at: number; value?: number };
type Line = { label: string; color: string; points: Point[] };
function value(s: Sample, metric: Metric) {
  if (metric === "Restarts") return s.restarts;
  if (!s.usage) return undefined;
  return metric === "Memory" ? s.usage.memoryBytes / 1048576 : s.usage.cpuMilli;
}
function format(n: number | undefined, metric: Metric) {
  if (n === undefined) return "—";
  return metric === "Memory"
    ? Number(n.toFixed(1)) + " MiB"
    : metric === "CPU usage"
      ? n + " mCPU"
      : String(n);
}
function total(values: (number | undefined)[]) {
  if (!values.length || values.some((v) => v === undefined)) return undefined;
  return values.reduce<number>((n, v) => n + (v ?? 0), 0);
}
function clock(at: number) {
  return new Date(at * 1000).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

function plot(lines: Line[], gap: number, small: boolean) {
  const times = Array.from(
    new Set(lines.flatMap((l) => l.points.map((p) => p.at))),
  ).sort((a, b) => a - b);
  const first = times[0] ?? 0,
    last = times[times.length - 1] ?? 0;
  const width = small ? 100 : 800,
    height = small ? 40 : 180;
  const max = lines.reduce(
    (m, l) => l.points.reduce((n, p) => Math.max(n, p.value ?? 0), m),
    1,
  );
  const x = (at: number) =>
    first === last ? width / 2 : ((at - first) / (last - first)) * width;
  const y = (n: number) => height - 4 - (n / max) * (height - 8);
  const shapes = lines.map((line) => {
    const segments: { x: number; y: number }[][] = [];
    let previous = -Infinity;
    for (const p of line.points) {
      if (p.value === undefined) {
        previous = -Infinity;
        continue;
      }
      if (p.at - previous > gap) segments.push([]);
      segments[segments.length - 1]!.push({ x: x(p.at), y: y(p.value) });
      previous = p.at;
    }
    return (
      <g key={line.label} stroke={line.color} fill={line.color}>
        {segments.map((segment, i) => {
          const start = segment[0]!,
            end = segment[segment.length - 1]!;
          const coords = segment
            .map((p) => p.x.toFixed(2) + "," + p.y.toFixed(2))
            .join(" ");
          return (
            <g key={i}>
              {small && (
                <polygon
                  points={
                    start.x +
                    "," +
                    height +
                    " " +
                    coords +
                    " " +
                    end.x +
                    "," +
                    height
                  }
                  opacity=".08"
                  stroke="none"
                />
              )}
              <polyline
                points={coords}
                fill="none"
                strokeWidth="2"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
              <circle cx={end.x} cy={end.y} r={small ? 2 : 3} />
            </g>
          );
        })}
      </g>
    );
  });
  return { shapes, times, max, x, first, last, width, height };
}

function TimeChart({
  metric,
  lines,
  gap,
}: {
  metric: Metric;
  lines: Line[];
  gap: number;
}) {
  const [at, select] = useState<number>();
  const { times, shapes, first, last, max, x, width, height } = plot(
    lines,
    gap,
    false,
  );
  const selected =
    at === undefined
      ? last
      : times.reduce(
          (best, t) => (Math.abs(t - at) < Math.abs(best - at) ? t : best),
          last,
        );
  const available = lines.some((l) =>
    l.points.some((p) => p.value !== undefined),
  );
  return (
    <section className="min-w-0 rounded-xl border border-slate-200 bg-white p-5">
      <div className="mb-4 flex flex-wrap justify-between gap-2">
        <h3 className="text-base font-semibold text-slate-900">{metric}</h3>
        {available && (
          <time className="text-xs tabular-nums">{clock(selected)}</time>
        )}
      </div>
      {!available ? (
        <p>No samples in this range.</p>
      ) : (
        <>
          <div className="flex flex-wrap gap-x-6 gap-y-2 text-xs">
            {lines.map((l) => (
              <span key={l.label} className="inline-flex items-center gap-2">
                <span
                  className="size-2 rounded-full"
                  style={{ background: l.color }}
                />
                {l.label}
                <strong className="tabular-nums text-slate-900">
                  {format(
                    l.points.find((p) => p.at === selected)?.value,
                    metric,
                  )}
                </strong>
              </span>
            ))}
          </div>
          <div className="mt-5 flex gap-3">
            <div className="flex h-44 flex-col justify-between text-right text-xs text-slate-500">
              <span>{format(max, metric)}</span>
              <span>0</span>
            </div>
            <div className="min-w-0 flex-1">
              <div className="relative h-44">
                <svg
                  className="h-full w-full overflow-visible"
                  viewBox={`0 0 ${width} ${height}`}
                  preserveAspectRatio="none"
                  aria-hidden="true"
                >
                  {[4, 47, 90, 133, 176].map((y) => (
                    <line
                      key={y}
                      x1="0"
                      x2={width}
                      y1={y}
                      y2={y}
                      stroke="#e5ebf4"
                    />
                  ))}
                  {shapes}
                  <line
                    x1={x(selected)}
                    x2={x(selected)}
                    y1="0"
                    y2={height}
                    stroke="#94a3b8"
                    strokeDasharray="4 4"
                  />
                </svg>
                <input
                  type="range"
                  min={0}
                  max={times.length - 1}
                  value={times.indexOf(selected)}
                  aria-label={metric + " sample"}
                  aria-valuetext={
                    clock(selected) +
                    " " +
                    lines
                      .map(
                        (l) =>
                          l.label +
                          " " +
                          format(
                            l.points.find((p) => p.at === selected)?.value,
                            metric,
                          ),
                      )
                      .join(", ")
                  }
                  className="absolute inset-0 h-full w-full cursor-crosshair opacity-0 focus-visible:opacity-10"
                  onChange={(e) => select(times[Number(e.target.value)])}
                  onPointerMove={(e) => {
                    const box = e.currentTarget.getBoundingClientRect();
                    select(
                      first +
                        ((last - first) * (e.clientX - box.left)) / box.width,
                    );
                  }}
                  onPointerLeave={() => select(undefined)}
                  onBlur={() => select(undefined)}
                />
              </div>
              <div className="mt-2 flex justify-between text-xs tabular-nums">
                <span>{clock(first)}</span>
                {first !== last && <span>{clock(last)}</span>}
              </div>
            </div>
          </div>
        </>
      )}
    </section>
  );
}

export function ResourceTrends({
  rows,
  compact,
  seconds,
}: {
  rows: Cluster[];
  compact: boolean;
  seconds: number;
}) {
  const prom = rows.every((r) => r.source && r.source !== "rolling");
  const interval = rows[0]?.interval || 15;
  const gap = Math.max(interval, seconds / 360) * 1.5;
  const charts = metrics.map((metric, index) => {
    const lines = rows.map((r, i) => ({
      label: r.cluster,
      color: palette[i % palette.length]!,
      points: (r.history ?? []).map((p) => ({
        at: p.at,
        value: value(p, metric),
      })),
    }));
    const totals = new Map<number, (number | undefined)[]>();
    for (const line of lines)
      for (const p of line.points) {
        const list = totals.get(p.at) ?? [];
        list.push(p.value);
        totals.set(p.at, list);
      }
    const points = Array.from(totals, ([at, values]) => ({
      at,
      value: values.length === lines.length ? total(values) : undefined,
    })).sort((a, b) => a.at - b.at);
    const latest =
      total(rows.map((r) => value(r, metric))) ??
      (prom ? points[points.length - 1]?.value : undefined);
    const spark = plot(
      [{ label: metric, color: palette[index]!, points }],
      gap,
      true,
    );
    return { metric, lines, latest, spark };
  });
  return (
    <>
      <div className="grid divide-y divide-slate-200 rounded-xl border border-slate-200 bg-white py-3 sm:grid-cols-3 sm:divide-x sm:divide-y-0">
        {charts.map(({ metric, latest, spark }) => (
          <div
            key={metric}
            className="flex items-center justify-between gap-2 px-5 py-2"
          >
            <div>
              <span className="text-xs text-slate-500">{metric}</span>
              <strong className="mt-1 block text-xl tracking-tight text-slate-900">
                {format(latest, metric)}
              </strong>
            </div>
            <svg
              role="img"
              aria-label={metric + " trend"}
              className="w-24 max-w-[44%] overflow-visible"
              viewBox="0 0 100 40"
            >
              {spark.shapes}
            </svg>
          </div>
        ))}
      </div>
      <p className="text-xs">
        {prom
          ? rows.every((r) => r.source === "prometheus")
            ? "Prometheus history"
            : rows.map((r) => r.cluster + " · " + r.source).join(" / ")
          : rows.some((r) => r.source && r.source !== "rolling")
            ? rows.map((r) => r.cluster + " · " + r.source).join(" / ")
            : "Rolling samples · every " +
              interval +
              " seconds while open"}{" "}
        · {rows.length} {rows.length === 1 ? "cluster" : "clusters"} · Restarts
        count running pods’ containers.
      </p>
      {!compact && (
        <div className="grid gap-4">
          {charts.map(({ metric, lines }) => (
            <TimeChart key={metric} metric={metric} lines={lines} gap={gap} />
          ))}
        </div>
      )}
    </>
  );
}
