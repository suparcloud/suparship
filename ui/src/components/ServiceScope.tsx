export type ServiceScopeOptions = {
  settings: (environment: string) => import("react").ReactNode;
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
    "block max-w-44 rounded-lg border border-slate-300 bg-white px-3 py-2 font-normal text-slate-900";
  return (
    <div className="flex items-center flex-wrap gap-2 text-sm font-semibold text-slate-700">
      <h3 className="mr-auto text-lg font-semibold text-slate-900">
        Configuration
      </h3>
      <label>
        <span className="sr-only">Environment</span>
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
      {clusters.length > 0 && (
        <label>
          <span className="sr-only">Cluster</span>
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
      )}
    </div>
  );
}
