import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api } from "../lib/api";
import type { AppDetail } from "../types";

interface OrganizationSettings {
  version: string; configured: boolean; repository: string; branch: string;
  eligibilityRepository: string; appID: number; installationID: number;
  argoServer: string; publicURL: string;
  privateKeyConfigured: boolean; webhookSecretConfigured: boolean; argoTokenConfigured: boolean;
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
  const [credentials, setCredentials] = useState({ privateKey: "", webhookSecret: "", argoToken: "" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [reload, setReload] = useState(0);
  useEffect(() => {
    let cancelled = false;
    setSettings(null); setError("");
    api.get<OrganizationSettings>("/org/change-reviews").then(value => { if (!cancelled) setSettings(value); })
      .catch(err => { if (!cancelled) setError(err.message); });
    return () => { cancelled = true; };
  }, [reload]);
  async function save(event: React.FormEvent) {
    event.preventDefault(); if (!settings) return;
    setBusy(true); setError(""); setMessage("");
    try {
      const result = await api.put<OrganizationSettings>("/org/change-reviews", { ...settings, ...credentials });
      setSettings(result); setCredentials({ privateKey: "", webhookSecret: "", argoToken: "" });
      setMessage("Connections verified and saved. Enable reviews in each app’s settings.");
    } catch (err) { setError(err instanceof Error ? err.message : "Could not save review settings"); }
    finally { setBusy(false); }
  }
  return <form onSubmit={save} className={panelClass}>
    <h2 className="font-semibold text-gray-900">Organization change reviews</h2>
    <p className="text-sm text-gray-600">Connect GitHub and ArgoCD once, then enable optional peer reviews for individual apps and environments. Direct save stays available.</p>
    <p className="text-sm text-gray-600">Configure the GitHub App installation with access to the GitOps and platform apps repositories, Contents and Pull requests write permissions, and Checks write permission, plus Administration read access to inspect branch protection. Reviewers need contributor access to the platform apps repository and edit access in Suparship.</p>
    <p className="text-sm text-gray-600">On the GitOps branch, require an up-to-date branch and the checks suparship/validation, suparship/deployment-diff, and suparship/approval from this GitHub App. Keep bypass access for existing GitOps/Kargo writers so direct saves continue to work. Check names become available after the first review request.</p>
    {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
    {message && <p role="status" className="text-sm text-green-700">{message}</p>}
    {!settings && !error && <p role="status">Loading review settings…</p>}
    {settings && <fieldset disabled={busy} className="space-y-4">
      <legend className="font-semibold">GitHub and ArgoCD</legend>
      {([
        ["repository", "GitOps repository", "owner/repository"],
        ["branch", "GitOps branch", "main"],
        ["eligibilityRepository", "Platform apps repository", "owner/platform-apps"],
        ["argoServer", "ArgoCD server", "argocd.example.com"],
        ["publicURL", "Suparship public URL", "https://suparship.example.com"],
      ] as const).map(([field, label, placeholder]) => <label className="block text-sm" key={field}>{label}<input required className={inputClass} value={settings[field]} placeholder={placeholder} onChange={e => setSettings({ ...settings, [field]: e.target.value })} /></label>)}
      {([ ["appID", "GitHub App ID"], ["installationID", "GitHub installation ID"] ] as const).map(([field, label]) => <label className="block text-sm" key={field}>{label}<input required type="number" min="1" step="1" className={inputClass} value={settings[field] || ""} onChange={e => setSettings({ ...settings, [field]: Number(e.target.value) })} /></label>)}
      <p className="text-sm text-gray-600">Credentials are stored in a Kubernetes Secret and never returned to the browser. Leave saved credentials blank to keep them; enter replacements to rotate them.</p>
      <label className="block text-sm">GitHub App private key (PEM)<textarea required={!settings.privateKeyConfigured} rows={4} autoComplete="off" className={inputClass} value={credentials.privateKey} placeholder={settings.privateKeyConfigured ? "Private key saved" : "-----BEGIN RSA PRIVATE KEY-----"} onChange={e => setCredentials({ ...credentials, privateKey: e.target.value })} /></label>
      <label className="block text-sm">GitHub webhook secret<input required={!settings.webhookSecretConfigured} type="password" autoComplete="new-password" className={inputClass} value={credentials.webhookSecret} placeholder={settings.webhookSecretConfigured ? "Webhook secret saved" : "Webhook signing secret"} onChange={e => setCredentials({ ...credentials, webhookSecret: e.target.value })} /></label>
      <label className="block text-sm">ArgoCD token<input required={!settings.argoTokenConfigured} type="password" autoComplete="new-password" className={inputClass} value={credentials.argoToken} placeholder={settings.argoTokenConfigured ? "ArgoCD token saved" : "Token with application read access"} onChange={e => setCredentials({ ...credentials, argoToken: e.target.value })} /></label>
      <p className="break-all text-sm text-gray-600">GitHub webhook URL: {settings.publicURL ? `${settings.publicURL.replace(/\/$/, "")}/api/v1/change-reviews/github-webhook` : "Enter the Suparship public URL above"}. Subscribe to pull requests, pull request reviews, and push events.</p>
      <button className={buttonClass} type="submit">{busy ? "Verifying connections…" : "Verify and save review setup"}</button>
    </fieldset>}
    <button type="button" disabled={busy} className="text-sm underline" onClick={() => { setCredentials({ privateKey: "", webhookSecret: "", argoToken: "" }); setReload(n => n + 1); }}>Reload saved settings</button>
  </form>;
}

export function AppChangeReviewSettings({ data, project, currentEnvironment }: { data: AppDetail; project: string; currentEnvironment?: string }) {
  const environments = data.environments.filter(env => env.envType !== "preview");
  const [environment, setEnvironment] = useState(currentEnvironment && environments.some(env => env.envName === currentEnvironment) ? currentEnvironment : environments[0]?.envName ?? "");
  return <section className={panelClass} id="change-review-settings">
    <h3 className="font-semibold text-gray-900">Change reviews</h3>
    <p className="text-sm text-gray-600">Enable optional GitOps pull requests for one component in each environment. Other edits can still use direct save.</p>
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
      {!settings.organizationConfigured && <p className="text-sm text-amber-800">An organization administrator must <Link className="underline" to="/settings/org?tab=change-reviews">configure GitHub and ArgoCD</Link> first.</p>}
      {settings.canEdit === false && <p className="text-sm text-gray-600">A project administrator can change review enablement.</p>}
      <fieldset disabled={busy || !settings.organizationConfigured || settings.canEdit === false} className="space-y-4">
        <label className="flex gap-2 text-sm"><input type="checkbox" checked={settings.enabled} onChange={e => setSettings({ ...settings, enabled: e.target.checked })} />Enable peer reviews for {environment}</label>
        {settings.enabled && <>
          {data.components.length > 0 && <label className="block text-sm">Review component<select required className={inputClass} value={settings.scope.component ?? ""} onChange={e => setSettings({ ...settings, scope: { ...settings.scope, component: e.target.value } })}><option value="">Select a component</option>{data.components.map(component => <option key={component.name}>{component.name}</option>)}</select></label>}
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
