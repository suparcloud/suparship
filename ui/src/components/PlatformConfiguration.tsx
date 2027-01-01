import { useEffect, useState } from "react";
import { EnvConfigEditor } from "./EnvConfigEditor";
import { SecretEditor } from "./SecretEditor";
import { useSearchParams } from "react-router-dom";
import {
  AppConfigurationTable,
  type ConfigurationLayer,
} from "./AppConfigurationTable";
import { listClusters } from "../lib/clusters";
import { listOrgEnvironments, type OrgEnvironment } from "../lib/settings";
import {
  getOrgEnvConfig,
  updateOrgEnvConfig,
  getEnvTypeEnvConfig,
  updateEnvTypeEnvConfig,
  getClusterEnvConfig,
  updateClusterEnvConfig,
  type EnvConfig,
} from "../lib/envconfig";
import * as secrets from "../lib/secrets";

const organization = {
  scope: "Organization",
  fetchConfig: getOrgEnvConfig,
  saveConfig: updateOrgEnvConfig,
  fetchSecrets: secrets.listSharedGlobalSecretKeys,
  saveSecrets: secrets.upsertSharedGlobalSecrets,
  deleteSecret: secrets.deleteSharedGlobalSecretKey,
};

function environment(name: string) {
  return {
    scope: "Environment · " + name,
    fetchConfig: () => getEnvTypeEnvConfig(name),
    saveConfig: (cfg: EnvConfig) => updateEnvTypeEnvConfig(name, cfg),
    fetchSecrets: () => secrets.listSharedEnvSecretKeys(name),
    saveSecrets: (entries: Record<string, string>) =>
      secrets.upsertSharedEnvSecrets(name, entries),
    deleteSecret: (key: string) => secrets.deleteSharedEnvSecretKey(name, key),
  };
}

function clusterLayer(cluster: string, env?: string) {
  return {
    scope: cluster + " · " + (env || "All environments"),
    fetchConfig: () => getClusterEnvConfig(cluster, env),
    saveConfig: (cfg: EnvConfig) => updateClusterEnvConfig(cluster, cfg, env),
    fetchSecrets: () =>
      env
        ? secrets.listSharedClusterSecretKeys(env, cluster)
        : Promise.resolve({ keys: [], secretName: "" }),
    saveSecrets: (entries: Record<string, string>) =>
      env
        ? secrets.upsertSharedClusterSecrets(env, cluster, entries)
        : Promise.reject(Error("Select an environment to store secrets.")),
    deleteSecret: (key: string) =>
      env
        ? secrets.deleteSharedClusterSecretKey(env, cluster, key)
        : Promise.reject(Error("Select an environment to delete secrets.")),
  };
}

export function PlatformConfiguration() {
  const [params, setParams] = useSearchParams();
  const env = params.get("environment") || "";
  const cluster = params.get("cluster") || "";
  const [editing, setEditing] = useState(false);
  const [loading, setLoading] = useState(true);
  const [envs, setEnvs] = useState<OrgEnvironment[]>([]);
  const [clusters, setClusters] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let active = true;
    Promise.allSettled([listOrgEnvironments(), listClusters()]).then(
      ([es, cs]) => {
        if (!active) return;
        if (es.status === "fulfilled")
          setEnvs(
            [...(es.value.environments ?? [])].sort(
              (a, b) => a.order - b.order,
            ),
          );
        if (cs.status === "fulfilled")
          setClusters(cs.value.map((c) => c.name).sort());
        setLoading(false);
        setError(
          es.status === "rejected" || cs.status === "rejected"
            ? "Some scopes could not be loaded."
            : "",
        );
      },
    );
    return () => {
      active = false;
    };
  }, [retry]);
  const selected = envs.find((e) => e.name === env);
  const level = cluster ? (env ? 3 : 2) : env ? 1 : 0;
  const bound = envs.filter((e) => e.clusterRefs?.length);
  const targets = env ? (selected?.clusterRefs ?? []) : clusters;
  const [inspect, setInspect] = useState("");
  const choices = envs.filter((e) => e.clusterRefs?.includes(cluster));
  const inspecting =
    choices.find((e) => e.name === inspect)?.name || choices[0]?.name;
  const parents: ConfigurationLayer[] = [];
  if (env || cluster) parents.push(organization);
  if (level === 2 && inspecting) parents.push(environment(inspecting));
  if (cluster && env) parents.push(environment(env), clusterLayer(cluster));
  const resource = cluster
    ? clusterLayer(cluster, env)
    : env
      ? environment(env)
      : organization;
  const variablesOnly = !!cluster && !env;
  function select(environment: string, target: string) {
    const next = new URLSearchParams(params);
    if (environment) next.set("environment", environment);
    else next.delete("environment");
    if (target) next.set("cluster", target);
    else next.delete("cluster");
    setParams(next);
  }
  return (
    <section className="space-y-4">
      <fieldset
        disabled={editing}
        className="min-w-0 space-y-4 rounded-xl border border-slate-200 bg-white p-5"
      >
        <div
          className="flex flex-wrap items-center gap-2 text-sm"
          role="group"
          aria-label="Configuration scope"
        >
          <strong className="mr-2">Scope</strong>
          {[
            "Organization",
            "Environment",
            "Cluster",
            "Cluster + environment",
          ].map((name, index) => {
            const destination =
              bound.find((e) => e.name === env) ??
              bound.find((e) => e.clusterRefs?.includes(cluster)) ??
              bound[0];
            return (
              <button
                key={name}
                type="button"
                aria-pressed={index === level}
                disabled={
                  [false, !envs.length, !clusters.length, !bound.length][index]
                }
                onClick={() => {
                  if (index === 0) select("", "");
                  if (index === 1) select(env || envs[0]!.name, "");
                  if (index === 2) select("", cluster || clusters[0]!);
                  if (index === 3 && destination)
                    select(
                      destination.name,
                      destination.clusterRefs!.includes(cluster)
                        ? cluster
                        : destination.clusterRefs![0]!,
                    );
                }}
                className="rounded-full border border-slate-200 bg-white px-4 py-2 font-medium text-slate-600 aria-pressed:border-blue-700 aria-pressed:bg-blue-700 aria-pressed:text-white"
              >
                {name}
              </button>
            );
          })}
        </div>
        {level > 0 && (
          <div className="flex flex-wrap gap-4 text-sm">
            {env && (
              <label>
                Environment{" "}
                <select
                  value={env}
                  onChange={(e) => {
                    const scope = envs.find(
                      (item) => item.name === e.target.value,
                    )!;
                    select(
                      scope.name,
                      level === 3
                        ? scope.clusterRefs!.includes(cluster)
                          ? cluster
                          : scope.clusterRefs![0]!
                        : "",
                    );
                  }}
                >
                  {(level === 3 ? bound : envs).map((e) => (
                    <option value={e.name} key={e.name}>
                      {e.displayName || e.name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {cluster && (
              <label>
                Cluster{" "}
                <select
                  value={cluster}
                  onChange={(e) => select(env, e.target.value)}
                >
                  {targets.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {level === 2 && inspecting && (
              <label>
                Inspect inheritance for{" "}
                <select
                  value={inspecting}
                  onChange={(e) => setInspect(e.target.value)}
                >
                  {choices.map((e) => (
                    <option key={e.name}>{e.name}</option>
                  ))}
                </select>
              </label>
            )}
          </div>
        )}
        {level > 0 && (
          <div className="flex flex-wrap items-center gap-2 text-xs text-slate-500">
            {parents.map((layer) => (
              <span key={layer.scope}>{layer.scope} →</span>
            ))}
            <strong className="rounded-full bg-emerald-50 px-3 py-1 text-emerald-800">
              {resource.scope}
            </strong>
          </div>
        )}
      </fieldset>
      {error && (
        <p role="alert">
          {error}{" "}
          <button
            onClick={() => {
              setLoading(true);
              setRetry((n) => n + 1);
            }}
          >
            Retry
          </button>
        </p>
      )}
      {(env && !selected) || (cluster && !targets.includes(cluster)) ? (
        <p role="status">
          {loading ? "Loading scopes…" : "This scope is unavailable."}{" "}
          <button onClick={() => select("", "")}>Return to organization</button>
        </p>
      ) : (
        <>
          <p className="text-sm text-slate-600">
            Changes apply to <strong>{resource.scope}</strong>.{" "}
            {variablesOnly
              ? "Cluster variables override environment defaults. Select an environment for cluster secrets."
              : cluster
                ? "These overrides take priority over cluster defaults. Shared secrets use this environment’s vault."
                : env
                  ? "Cluster overrides take priority over these settings."
                  : "These defaults apply across environments."}
          </p>
          <AppConfigurationTable
            key={JSON.stringify([env, cluster, level === 2 ? inspecting : ""])}
            {...resource}
            parents={parents}
            onEditorChange={setEditing}
            variablesOnly={variablesOnly}
            fallback={(variables, secrets) => (
              <>
                {variables && (
                  <EnvConfigEditor
                    title={resource.scope}
                    fetchFn={resource.fetchConfig}
                    saveFn={resource.saveConfig}
                  />
                )}
                {secrets && !variablesOnly && (
                  <SecretEditor
                    title={resource.scope}
                    fetchFn={resource.fetchSecrets}
                    upsertFn={resource.saveSecrets}
                    deleteFn={resource.deleteSecret}
                  />
                )}
              </>
            )}
          />
        </>
      )}
    </section>
  );
}
