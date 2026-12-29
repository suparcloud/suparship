export type ServiceScopeOptions = {
  component: string;
  title: string;
  clusters: (environment: string) => string[];
  editCluster: (target: { environment: string; cluster: string }) => void;
};

export function ServiceScope({
  environment,
  environments,
  change,
  options,
}: {
  environment: string;
  environments: string[];
  change: (name: string) => void;
  options: ServiceScopeOptions;
}) {
  const clusters = options.clusters(environment);
  const field =
    "mt-1 block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-normal text-slate-900";
  return (
    <div className="grid gap-4 text-sm font-semibold text-slate-700 sm:grid-cols-2">
      <label>
        Environment
        <select
          className={field}
          value={environment}
          onChange={(e) => change(e.target.value)}
        >
          {environments.map((name) => (
            <option key={name}>{name}</option>
          ))}
        </select>
      </label>
      <label>
        Cluster
        <select
          className={field}
          value=""
          disabled={!clusters.length}
          onChange={(e) =>
            options.editCluster({ environment, cluster: e.target.value })
          }
        >
          <option value="">All target clusters</option>
          {clusters.map((name) => (
            <option key={name}>{name}</option>
          ))}
        </select>
      </label>
    </div>
  );
}
