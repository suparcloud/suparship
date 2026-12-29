import { useSettingsFilter } from "../components/SettingsFilter";
import { useEffect, useState } from "react";
import { ComponentDrawer } from "../components/ComponentDrawer";
import { toast } from "sonner";
import {
  fetchRegistries,
  updateRegistries,
  type RegistryConfig,
} from "../lib/registry";

const inputClass =
  "block w-full rounded-md border border-gray-300 px-3 py-2 text-sm shadow-sm focus:border-blue-500 focus:ring-1 focus:ring-blue-500";
function Field({
  label,
  children,
  help,
}: {
  label: string;
  children: React.ReactNode;
  help?: string;
}) {
  return (
    <label className="block">
      <span className="text-sm font-medium text-gray-700">{label}</span>
      <div className="mt-1">{children}</div>
      {help && <p className="mt-1 text-xs text-gray-500">{help}</p>}
    </label>
  );
}
const modes: Record<string, [string, string][]> = {
  generic: [["basic", "Username and password"]],
  ecr: [
    ["accessKey", "AWS access keys"],
    ["iamRole", "Assume IAM role"],
    ["suparshipWorkloadIdentity", "Suparship workload identity"],
    ["workloadIdentity", "Kargo workload identity"],
    ["basic", "Username and password"],
  ],
  acr: [
    ["servicePrincipal", "Service principal"],
    ["managedIdentity", "Suparship managed identity"],
    ["suparshipWorkloadIdentity", "Suparship workload identity"],
    ["workloadIdentity", "Kargo workload identity"],
    ["basic", "Username and password / ACR token"],
  ],
};

export function RegistrySettings() {
  const filter=useSettingsFilter("Search registries, providers or environments");
  const [registries, setRegistries] = useState<RegistryConfig[]>([]);
  const [editing, setEditing] = useState<number | null>(null);
  const [saved, setSaved] = useState<RegistryConfig[]>([]);
  const [saveError, setSaveError] = useState<string | null>(null);
  const closeEditor = () => { if (!saving) { setRegistries(saved); setEditing(null); setSaveError(null); } };
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let cancelled = false;
    fetchRegistries()
      .then((res) => {
        if (!cancelled) { setRegistries(res.registries); setSaved(res.registries); }
      })
      .catch((err) => {
        if (!cancelled)
          setError(err instanceof Error ? err.message : "Failed to load");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);
  const update = (index: number, patch: Partial<RegistryConfig>) =>
    setRegistries((previous) =>
      previous.map((c, i) => (i === index ? { ...c, ...patch } : c)),
    );
  const save = async (next = registries) => {
    setSaveError(null);
    setSaving(true);
    try {
      const res = await updateRegistries(next);
      setRegistries(res.registries);
      setSaved(res.registries);
      setEditing(null);
      toast.success("Registries saved");
      res.warnings?.forEach((warning) => toast.warning(warning));
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Save failed");
    } finally {
      setSaving(false);
    }
  };
  if (loading) return <p className="text-gray-500">Loading registries…</p>;
  if (error)
    return (
      <p role="alert" className="text-red-700">
        Failed to load registries: {error}
      </p>
    );
  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold text-gray-900">
          {filter.preview?"Container registries":"Private Registries"}
        </h1>
        <p className="mt-1 text-sm text-gray-500">
          Manage credentials and environment access for private container registries.
        </p>
      </div>
      {saveError && <p role="alert" className="text-sm text-red-700">{saveError}</p>}
      <div className="flex justify-end"><button type="button" disabled={saving || editing !== null} className="rounded-lg bg-cyan-800 px-4 py-2 text-sm font-medium text-white disabled:opacity-50" onClick={() => {
        setRegistries([...saved, {id: `registry-${crypto.randomUUID().slice(0,8)}`, enabled: true, url: "", provider: "generic", authMode: "basic"}]);
        setEditing(saved.length);
      }}>Add registry</button></div>
      <div className="overflow-x-auto rounded-xl border border-gray-200 bg-white">
        {filter.input}
        <table className="mobile-records w-full text-left text-sm">
          <thead className="border-b border-gray-200 bg-gray-50 text-xs uppercase tracking-wide text-gray-500"><tr><th className="p-4">Registry</th><th className="p-4">Provider</th><th className="p-4">Environments</th><th className="p-4">Status</th><th className="p-4"><span className="sr-only">Actions</span></th></tr></thead>
          <tbody>{saved.map((config, index) => <tr hidden={!filter.matches(config.name,config.url,config.provider,...(config.environments??[]))} key={config.id} className="border-b border-gray-100 last:border-0">
            <td data-label="Registry" className="p-4"><div className="font-medium text-gray-900">{config.name || config.url}</div>{config.name && <div className="mt-1 text-gray-500">{config.url}</div>}</td>
            <td data-label="Provider" className="p-4 text-gray-600">{config.provider === "ecr" ? "Amazon ECR" : config.provider === "acr" ? "Azure ACR" : "Generic registry"}</td>
            <td data-label="Environments" className="p-4 text-gray-600">{config.environments?.join(", ") || "All environments"}</td>
            <td data-label="Status" className="p-4"><span className={`rounded-full px-2 py-1 text-xs ${config.enabled ? "bg-emerald-50 text-emerald-700" : "bg-gray-100 text-gray-500"}`}>{config.enabled ? "Enabled" : "Disabled"}</span></td>
            <td data-label="" className="p-4 text-right"><button type="button" disabled={saving || editing !== null} className="rounded-lg border border-gray-200 px-3 py-1.5 disabled:opacity-50" aria-label={`Edit ${config.name || config.url}`} onClick={() => setEditing(index)}>Edit</button></td>
          </tr>)}</tbody>
        </table>
        {!saved.length && <p className="p-6 text-sm text-gray-500">No private registries configured.</p>}
      </div>
      <ComponentDrawer open={editing !== null} context="Registry settings" title={editing !== null && editing < saved.length ? "Edit registry" : "Add registry"} description="Save to apply your changes. Closing discards unsaved edits." onClose={closeEditor}>
      {saveError && <p role="alert" className="mb-4 text-sm text-red-700">{saveError}</p>}
      <fieldset disabled={saving} className="space-y-6">
        {registries.map((config, index) => {
          if (index !== editing) return null;
          const provider = config.provider || "generic";
          const mode = config.authMode || "basic";
          const text = (
            label: string,
            key: keyof RegistryConfig,
            placeholder = "",
            help?: string,
          ) => (
            <Field label={label} help={help}>
              <input
                className={inputClass}
                value={String(config[key] ?? "")}
                placeholder={placeholder}
                onChange={(e) => update(index, { [key]: e.target.value })}
              />
            </Field>
          );
          const secret = (label: string, key: string) => (
            <Field
              label={label}
              help={
                config.credentialRef || config.authSecretRef
                  ? "Leave blank to keep the saved credentials."
                  : undefined
              }
            >
              <input
                className={inputClass}
                type="password"
                autoComplete="new-password"
                value={config.credentials?.[key] ?? ""}
                onChange={(e) =>
                  update(index, {
                    credentials: {
                      ...config.credentials,
                      [key]: e.target.value,
                    },
                  })
                }
              />
            </Field>
          );
          return (
            <section
              key={config.id}
              className="space-y-4 rounded-lg border border-gray-200 bg-white p-6"
            >
              <div className="flex items-center justify-between">
                <h2 className="font-semibold">
                  {index + 1}. {config.name || config.url || "New registry"}
                </h2>
                <button
                  type="button"
                  className="text-sm text-red-600"
                  onClick={() => {
                    if (index >= saved.length) closeEditor();
                    else if (window.confirm(`Remove ${config.name || config.url}?`)) void save(saved.filter((_, i) => i !== index));
                  }}
                >
                  Remove
                </button>
              </div>
              <Field label="Enabled">
                <input
                  type="checkbox"
                  checked={config.enabled}
                  onChange={(e) => update(index, { enabled: e.target.checked })}
                />
              </Field>
              {text("Name", "name", "Production images")}
              {text(
                "Registry host",
                "url",
                provider === "ecr"
                  ? "123456789012.dkr.ecr.us-east-1.amazonaws.com"
                  : provider === "acr"
                    ? "myregistry.azurecr.io"
                    : "ghcr.io",
              )}
              <Field label="Provider">
                <select
                  className={inputClass}
                  value={provider}
                  onChange={(e) => {
                    const p = e.target.value as RegistryConfig["provider"];
                    update(index, {
                      provider: p,
                      authMode:
                        p === "ecr"
                          ? "accessKey"
                          : p === "acr"
                            ? "servicePrincipal"
                            : "basic",
                      credentials: undefined,
                      authSecretRef: undefined,
                      credentialRef: undefined,
                      insecure: false,
                    });
                  }}
                >
                  <option value="generic">Generic registry</option>
                  <option value="ecr">Amazon ECR</option>
                  <option value="acr">Azure ACR</option>
                </select>
              </Field>
              <Field label="Authentication">
                <select
                  className={inputClass}
                  value={mode}
                  onChange={(e) =>
                    update(index, {
                      authMode: e.target.value,
                      credentials: undefined,
                      authSecretRef: undefined,
                      credentialRef: undefined,
                    })
                  }
                >
                  {(modes[provider] ?? []).map(([value, label]) => (
                    <option key={value} value={value}>
                      {label}
                    </option>
                  ))}
                </select>
              </Field>
              {mode === "basic" && (
                <>
                  {text("Username", "username")}
                  {secret("Password or token", "password")}
                </>
              )}
              {(mode === "accessKey" || mode === "iamRole") && (
                <>
                  {text("AWS region", "awsRegion", "us-east-1")}
                  {mode === "iamRole" && (
                    <>
                      {text(
                        "IAM role ARN",
                        "roleArn",
                        "arn:aws:iam::123456789012:role/registry-reader",
                      )}
                      {text("External ID (optional)", "externalId")}
                      <p className="text-sm text-gray-500">
                        Suparship assumes this role using its AWS identity, or
                        the optional access keys below. Grant the role ECR read
                        access and allow Suparship to assume it.
                      </p>
                    </>
                  )}
                  {secret(
                    mode === "iamRole"
                      ? "Source access key ID (optional)"
                      : "Access key ID",
                    "awsAccessKeyID",
                  )}
                  {secret(
                    mode === "iamRole"
                      ? "Source secret access key (optional)"
                      : "Secret access key",
                    "awsSecretAccessKey",
                  )}
                  {secret("Session token (optional)", "awsSessionToken")}
                </>
              )}
              {mode === "suparshipWorkloadIdentity" && (
                <>
                  {provider === "ecr"
                    ? text("AWS region", "awsRegion", "us-east-1")
                    : text(
                        "Client ID (optional)",
                        "clientId",
                        "",
                        "Defaults to the client ID injected into Suparship’s pod.",
                      )}
                  <p className="text-sm text-gray-500">
                    Configure{" "}
                    {provider === "ecr"
                      ? "EKS Pod Identity or IRSA"
                      : "Azure Workload Identity"}{" "}
                    on Suparship’s service account with registry read
                    permissions. Suparship refreshes tokens for Kargo
                    automatically.
                  </p>
                </>
              )}
              {mode === "servicePrincipal" && (
                <>
                  {text("Application / client ID", "clientId")}
                  {secret("Client secret", "clientSecret")}
                </>
              )}
              {mode === "managedIdentity" && (
                <>
                  {text(
                    "Managed identity client ID (optional)",
                    "clientId",
                    "",
                    "Leave empty for Suparship’s system-assigned identity.",
                  )}
                  <p className="text-sm text-gray-500">
                    Grant Suparship’s managed identity AcrPull access. Suparship
                    refreshes the registry token automatically.
                  </p>
                </>
              )}
              {config.credentialRef && (
                <p className="text-sm text-gray-500">
                  Credentials saved in the configured platform secret backend.
                  Enter new credentials to rotate them.
                </p>
              )}
              {mode === "workloadIdentity" ? (
                <p className="text-sm text-gray-600">
                  {provider === "ecr"
                    ? "Configure EKS Pod Identity or IRSA on Kargo’s controller service account with ECR read permissions."
                    : "Configure Azure Workload Identity on Kargo’s controller service account with AcrPull permissions. Your Kargo version must support ACR workload identity."}{" "}
                  Kargo obtains and refreshes its own credentials.
                </p>
              ) : config.credentialRef ||
                mode === "managedIdentity" ||
                mode === "suparshipWorkloadIdentity" ? null : (
                text(
                  "Legacy Kubernetes Secret (optional)",
                  "authSecretRef",
                  "",
                  "Existing Secrets in suparship-system are migrated to the configured platform secret backend on save.",
                )
              )}
              <Field label="Credential expiry (optional)">
                <input
                  type="date"
                  className={inputClass}
                  value={config.credentialExpiresAt?.split("T")[0] || ""}
                  onChange={(e) =>
                    update(index, {
                      credentialExpiresAt: e.target.value
                        ? `${e.target.value}T23:59:59Z`
                        : undefined,
                    })
                  }
                />
              </Field>
              <Field
                label="Environments"
                help="Comma-separated; leave empty for all environments."
              >
                <input
                  className={inputClass}
                  value={(config.environments || []).join(", ")}
                  onChange={(e) =>
                    update(index, {
                      environments: e.target.value
                        .split(",")
                        .map((v) => v.trim())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
              {provider === "generic" && (
                <Field
                  label="Skip TLS verification"
                  help="For local development registries only."
                >
                  <input
                    type="checkbox"
                    checked={config.insecure ?? false}
                    onChange={(e) =>
                      update(index, { insecure: e.target.checked })
                    }
                  />
                </Field>
              )}
            </section>
          );
        })}
        <div className="sticky bottom-0 flex justify-end gap-3 border-t border-gray-200 bg-white p-4">
          <button type="button" className="rounded-lg border border-gray-200 px-4 py-2 text-sm" onClick={closeEditor}>Cancel</button>
          <button type="button" disabled={registries.some(c => c.enabled && !c.url.trim())} className="rounded-lg bg-cyan-800 px-4 py-2 text-sm text-white disabled:opacity-50" onClick={() => void save()}>{saving ? "Saving…" : "Save registry"}</button>
        </div>
      </fieldset>
      </ComponentDrawer>
    </div>
  );
}
