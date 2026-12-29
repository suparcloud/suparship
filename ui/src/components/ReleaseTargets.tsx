import type { AppEnvironmentSummary } from "../types";

export function releaseScope(env: AppEnvironmentSummary) {
  const names = env.status.clusters?.map((c) => c.clusterRef);
  return names?.length ? names.join(", ") : "Cluster list unavailable";
}

export function ReleaseTargets({ env }: { env?: AppEnvironmentSummary }) {
  if (!env) return null;
  const clusters = env.status.clusters ?? [];
  const incomplete = clusters.filter((cluster) =>
    [cluster, ...(cluster.components ?? [])].some(
      (unit) => unit.phase !== "healthy" || unit.available < unit.replicas,
    ),
  );
  return (
    <div className="mt-2 break-words text-xs text-slate-600">
      <strong>{env.envName}</strong> · {releaseScope(env)}
      {incomplete.length > 0 && (
        <p role="status" className="mt-2 rounded-lg bg-amber-50 p-3 text-amber-900">
          {incomplete.length} of {clusters.length} clusters need review.{" "}
          {incomplete.map((c) => c.clusterRef + " (" + (c.phase || "unknown") + ")").join(", ")}.
          Check project health before promotion.
        </p>
      )}
    </div>
  );
}
