import { WorkspaceCopy } from "../components/WorkspaceCopy";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api } from "../lib/api";
import type { AppDetail } from "../types";

interface OrganizationSettings {
  version: string; configured: boolean; inherited: boolean; repository: string; branch: string;
  connectionError?: string;
  savedAPI?: boolean;
  argoServer?: string;
  argoTokenConfigured?: boolean;
  argoAPI?: { server: string; existingSecret: string; tokenKey: string };
}
interface Scope {
  project: string; app: string; environment: string; component?: string;
  valuesPath: string; argoApplication: string; sourcePosition?: number;
}
interface ScopeSettings {
  version: string; organizationConfigured: boolean; enabled: boolean; scope: Scope; canEdit?: boolean;
}
const inputClass = "mt-1 block w-full rounded-md border border-gray-300 px-3 py-2 text-sm";
const buttonClass = "rounded-md bg-gray-900 px-4 py-2 text-sm text-white disabled:opacity-50";
const panelClass = "space-y-4 rounded-lg border border-gray-200 bg-white p-6";

export function OrgChangeReviewSettings() {
  const [settings, setSettings] = useState<OrganizationSettings | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [reload, setReload] = useState(0);
  useEffect(() => {
    let cancelled = false;
    setSettings(null); setError(""); setMessage("");
    api.get<OrganizationSettings>("/org/change-reviews").then(value => { if (!cancelled) setSettings({ ...value, savedAPI: !!value.argoAPI }); })
      .catch(err => { if (!cancelled) setError(err.message); });
    return () => { cancelled = true; };
  }, [reload]);
  function editArgo(argoAPI: OrganizationSettings["argoAPI"]) {
    if (!settings) return;
    setSettings({ ...settings, argoAPI });
    setMessage("");
    setError("");
  }
  async function verify() {
    if (!settings) return;
    setBusy(true); setError(""); setMessage("");
    try {
      const result = await api.put<OrganizationSettings>("/org/change-reviews", {
        version: settings.version,
        ...(settings.argoAPI || settings.savedAPI ? { argoAPI: settings.argoAPI ?? {} } : {}),
        ...(window.location.protocol === "https:" ? { publicURL: window.location.origin } : {}),
      });
      setSettings({ ...result, savedAPI: !!result.argoAPI });
      if (result.configured && !result.connectionError) setMessage("Existing connections verified. Enable reviews in the delivery settings for each deployment.");
    } catch (err) { setError(err instanceof Error ? err.message : "Could not verify review connections"); }
    finally { setBusy(false); }
  }
  return <section className={"settings-review "+panelClass}>
    <h2 className="font-semibold text-gray-900">Organization change reviews</h2>
    <p className="text-sm text-gray-600">Reviews reuse your <Link to="/settings/gitops" className="underline">GitOps connection</Link>. Choose how Suparship reads ArgoCD for deployment diffs. Direct save stays available.</p>
    {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
    {message && <p role="status" className="text-sm text-green-700">{message}</p>}
    {!settings && !error && <p role="status">Loading review connections…</p>}
    {settings && <>
      <dl className="settings-facts space-y-2 text-sm">
        <div><dt className="font-medium">GitOps repository</dt><dd>{settings.repository || "Not configured"}</dd></div>
        <div><dt className="font-medium">Branch</dt><dd>{settings.branch || "Not configured"}</dd></div>
        <div><dt className="font-medium">Reviewer access</dt><dd>App edit access in Suparship for optional peer reviews</dd></div>
      </dl>
      <fieldset disabled={busy} className="max-w-xl space-y-3 text-sm">
        <legend className="font-medium">ArgoCD connection</legend>
        <label className="block">Authentication
          <select className={inputClass} value={settings.argoAPI ? "secret" : "default"}
            onChange={e => editArgo(e.target.value === "secret" ? { server: "", existingSecret: "", tokenKey: "token" } : undefined)}>
            <option value="default">{settings.argoTokenConfigured ? "Deployment API connection (" + settings.argoServer + ")" : "Existing Kubernetes identity (argocd)"}</option>
            <option value="secret">ArgoCD API using a Kubernetes Secret</option>
          </select>
        </label>
        {settings.argoAPI && <>
          <p>Use a dedicated Secret in suparship-system. Set its suparship.io/argocd-server annotation to the hostname below. API access avoids port forwarding. Never enter the token here.</p>
          {(["server", "existingSecret", "tokenKey"] as const).map((key, i) =>
            <label key={key} className="block">{["ArgoCD hostname", "Secret name", "Token key"][i]}
              <input className={inputClass} autoComplete="off" value={settings.argoAPI![key]}
                onChange={e => editArgo({ ...settings.argoAPI!, [key]: e.target.value.trim() })} />
            </label>)}
          <p>Checking saves the reference on success and includes it in exported Helm values.</p>
        </>}
      </fieldset>
      {settings.connectionError && <p role="alert" className="text-sm text-amber-800">{settings.connectionError} <Link to="/settings/gitops" className="underline">Open GitOps settings</Link></p>}
      <p className="text-sm text-gray-600">Check access before enabling reviews. This creates one connection-test commit status on the current GitOps commit and reports missing access. It does not change branch protection or deploy anything.</p>
      <p className="text-sm text-gray-600">PAT reviews use commit statuses and a PR comment for ArgoCD diffs. Other repository writers who can publish statuses remain trusted; PAT statuses cannot be restricted to a GitHub App. Peer approval is optional. Review the proposed values and ArgoCD diff before applying. Existing repository merge rules still apply; direct save remains available.</p>
      <p className="text-sm text-gray-600">Review status is refreshed automatically; no additional webhook setup is required.</p>
      <button className={buttonClass} type="button" disabled={busy || !!settings.connectionError || !!(settings.argoAPI && Object.values(settings.argoAPI).some(v => !v))} onClick={verify}>{busy ? "Checking existing connections…" : settings.argoAPI || settings.savedAPI ? "Check and save connection" : "Check existing connections"}</button>
    </>}
    <button type="button" disabled={busy} className="ml-3 text-sm underline" onClick={() => setReload(n => n + 1)}>Reload connections</button>
  </section>;
}

export function AppChangeReviewSettings({ data, project, currentEnvironment }: { data: AppDetail; project: string; currentEnvironment?: string }) {
  const environments = data.environments.filter(env => env.envType !== "preview");
  const [environment, setEnvironment] = useState(currentEnvironment && environments.some(env => env.envName === currentEnvironment) ? currentEnvironment : environments[0]?.envName ?? "");
  return <section className={panelClass} id="change-review-settings">
    <h3 className="font-semibold text-gray-900">Change reviews</h3>
    <p className="text-sm text-gray-600"><WorkspaceCopy workspace="Choose a service and values path for each environment. Combined requests can include other services in the same ArgoCD application." classic="Choose the component and values path for each environment. Combined requests can include sibling components used by the same ArgoCD application." /> Direct save stays available.</p>
    <label className="block text-sm">Review environment<select className={inputClass} value={environment} onChange={e => setEnvironment(e.target.value)}>{environments.map(env => <option key={env.envName}>{env.envName}</option>)}</select></label>
    {environment ? <ScopeForm key={`${project}/${data.name}/${environment}`} data={data} project={project} environment={environment} /> : <p className="text-sm text-gray-600">Add a stable app environment before enabling reviews.</p>}
  </section>;
}
function ScopeForm({ data, project, environment }: { data: AppDetail; project: string; environment: string }) {
  const path = `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(data.name)}/environments/${encodeURIComponent(environment)}/change-review-settings`;
  const [settings, setSettings] = useState<ScopeSettings | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [reload, setReload] = useState(0);
  useEffect(() => {
    let cancelled = false; setError(""); setSettings(null);
    api.get<ScopeSettings>(path).then(value => { if (!cancelled) setSettings(value); }).catch(err => { if (!cancelled) setError(err.message); });
    return () => { cancelled = true; };
  }, [path, reload]);
  async function save(event: React.FormEvent) {
    event.preventDefault(); if (!settings) return;
    setBusy(true); setError(""); setMessage("");
    try { setSettings(await api.put<ScopeSettings>(path, settings)); setMessage(settings.enabled ? "Reviews enabled. Choose Request peer review when saving values." : "Reviews disabled. Direct save remains available."); }
    catch (err) { setError(err instanceof Error ? err.message : "Could not save review enablement"); }
    finally { setBusy(false); }
  }
  return <form onSubmit={save} className="space-y-4">
    {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
    {message && <p role="status" className="text-sm text-green-700">{message}</p>}
    {!settings && !error && <p role="status">Loading review enablement…</p>}
    {settings && <>
      {!settings.organizationConfigured && <p className="text-sm text-amber-800">An organization administrator must <Link className="underline" to="/settings/org?tab=change-reviews">verify the existing connections</Link> first.</p>}
      {settings.canEdit === false && <p className="text-sm text-gray-600">A project administrator can change review enablement.</p>}
      <fieldset disabled={busy || !settings.organizationConfigured || settings.canEdit === false} className="space-y-4">
        <label className="flex gap-2 text-sm"><input type="checkbox" checked={settings.enabled} onChange={e => setSettings({ ...settings, enabled: e.target.checked })} />Enable peer reviews for {environment}</label>
        {settings.enabled && <>
          {data.components.length > 0 && <label className="block text-sm"><WorkspaceCopy workspace="Review service" classic="Review component" /><select required className={inputClass} value={settings.scope.component ?? ""} onChange={e => setSettings({ ...settings, scope: { ...settings.scope, component: e.target.value } })}><option value="">Select a component</option>{data.components.map(component => <option key={component.name}>{component.name}</option>)}</select></label>}
          <label className="block text-sm">GitOps values path<input required className={inputClass} value={settings.scope.valuesPath} placeholder={`gitops-output/envs/${environment}/${project}/${data.name}/${settings.scope.component ? `components/${settings.scope.component}/` : ""}values.yaml`} onChange={e => setSettings({ ...settings, scope: { ...settings.scope, valuesPath: e.target.value } })} /></label>
          <label className="block text-sm">ArgoCD application name<input required className={inputClass} value={settings.scope.argoApplication} onChange={e => setSettings({ ...settings, scope: { ...settings.scope, argoApplication: e.target.value } })} /></label>
          <label className="block text-sm">ArgoCD source position<input type="number" min="0" step="1" className={inputClass} value={settings.scope.sourcePosition ?? 0} onChange={e => setSettings({ ...settings, scope: { ...settings.scope, sourcePosition: Number(e.target.value) } })} /></label>
          <p className="text-xs text-gray-500">Use 0 for a single-source application, or the 1-based GitOps source position for a multi-source application. The values path and ArgoCD mapping are checked before enabling reviews.</p>
        </>}
        <button type="submit" className={buttonClass}>{busy ? "Saving review enablement…" : "Save review enablement"}</button>
      </fieldset>
    </>}
    <button type="button" disabled={busy} className="text-sm underline" onClick={() => setReload(n => n + 1)}>Reload review enablement</button>
  </form>;
}
