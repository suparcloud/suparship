import { Link } from "react-router-dom";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { api } from "../lib/api";
import { updateApp } from "../lib/apps";
import type { AppDetail } from "../types";

interface OrgIntegrations {
  previewPolicy?: {defaultHours:number;maxHours:number};
  slack: { enabled: boolean; defaultChannel?: string; notifyOnSuccess?: boolean; deploymentAlertDelayMinutes?: number; tokenConfigured: boolean };
  github: { enabled: boolean; defaultRepository?: string; tokenConfigured: boolean };
}
const inputClass = "mt-1 block w-full rounded-md border border-gray-300 px-3 py-2 text-sm";
const buttonClass = "rounded-md bg-gray-900 px-4 py-2 text-sm text-white disabled:opacity-50";

export function OrgIntegrationSettings() {
  const [settings, setSettings] = useState<OrgIntegrations | null>(null);
  const [savedSettings, setSavedSettings] = useState("");
  const [slackToken, setSlackToken] = useState("");
  const [githubToken, setGithubToken] = useState("");
  const [clearSlack, setClearSlack] = useState(false);
  const [clearGithub, setClearGithub] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    let cancelled = false;
    api.get<OrgIntegrations>("/org/integrations").then(result => {
      if (!cancelled) { setSettings(result); setSavedSettings(JSON.stringify(result)); }
    }).catch(err => { if (!cancelled) setError(err.message); });
    return () => { cancelled = true; };
  }, []);
  if (!settings) return <p role="status" className="text-sm text-gray-600">{error || "Loading integrations…"}</p>;
  const current = settings;
  const dirty = JSON.stringify(settings) !== savedSettings || !!slackToken || !!githubToken || clearSlack || clearGithub;
  async function save(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const updated = await api.put<OrgIntegrations>("/org/integrations", {
        previewPolicy: current.previewPolicy,
        slack: { enabled: current.slack.enabled, defaultChannel: current.slack.defaultChannel?.trim() ?? "",
          notifyOnSuccess: current.slack.notifyOnSuccess ?? false,
          deploymentAlertDelayMinutes: current.slack.deploymentAlertDelayMinutes ?? 10,
          ...(clearSlack ? { botToken: "" } : slackToken ? { botToken: slackToken } : {}) },
        github: { enabled: current.github.enabled, defaultRepository: current.github.defaultRepository?.trim() ?? "",
          ...(clearGithub ? { token: "" } : githubToken ? { token: githubToken } : {}) },
      });
      setSettings(updated);
      setSavedSettings(JSON.stringify(updated));
      setSlackToken(""); setGithubToken(""); setClearSlack(false); setClearGithub(false);
      toast.success("Integration settings saved");
    } catch (err) { setError(err instanceof Error ? err.message : "Failed to save integrations"); }
    finally { setBusy(false); }
  }
  return <form onSubmit={save} className="settings-integration space-y-6 rounded-lg border border-gray-200 bg-white p-6">
    <div><h2 className="text-sm font-semibold text-gray-900">Deployment notifications</h2>
      <p className="mt-1 text-sm text-gray-500">Configure organization defaults. {'Each project can override'} the alert delay, Slack channel, and GitHub repository.</p></div>
    <p className="text-xs text-gray-500">Slack and GitHub credentials use the <Link to="/settings/org?tab=secrets" className="text-blue-600 underline">organization secrets backend</Link>, separate from application secrets.</p>
    <IntegrationDeliveryStatus />
    <fieldset disabled={busy} className="space-y-3">
      <legend className="text-sm font-semibold">Preview leases</legend>
      <p className="text-xs text-gray-600">New previews share one lease across services. A reminder is queued an hour before cleanup for connected destinations.</p>
      <div className="flex flex-wrap gap-4">
        {(["defaultHours","maxHours"] as const).map(key=>{
          const policy=current.previewPolicy??{defaultHours:8,maxHours:168};
          return <label className="text-sm" key={key}>{key==="defaultHours"?"Default hours":"Maximum remaining hours"}
            <input required type="number" min="1" max="8760" className={inputClass} value={policy[key]||""}
              onChange={e=>setSettings({...current,previewPolicy:{...policy,[key]:Number(e.target.value)}})}/>
          </label>
        })}
      </div>
    </fieldset>
    <fieldset disabled={busy} className="space-y-4">
      <legend className="mb-3 text-sm font-semibold">Slack</legend>
      <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={current.slack.enabled} onChange={e => setSettings({ ...current, slack: { ...current.slack, enabled: e.target.checked } })} />Send deployment alerts to Slack</label>
      <label className="block text-sm">Default channel ID<input className={inputClass} placeholder="C0123456789" value={current.slack.defaultChannel ?? ""} onChange={e => setSettings({ ...current, slack: { ...current.slack, defaultChannel: e.target.value } })} /></label>
      <label className="block text-sm">Bot token<input type="password" autoComplete="new-password" className={inputClass} value={slackToken} disabled={clearSlack} onChange={e => setSlackToken(e.target.value)} placeholder={current.slack.tokenConfigured ? "Token saved; leave blank to keep it" : "xoxb-…"} /></label>
      <p className="text-xs text-gray-500">Invite the bot to the channel and grant chat:write. Tokens use the organization’s selected secrets backend and are never returned by this form.</p>
      {current.slack.tokenConfigured && <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={clearSlack} onChange={e => setClearSlack(e.target.checked)} />Disconnect saved token (disable Slack first)</label>}
      <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={current.slack.notifyOnSuccess ?? false} onChange={e => setSettings({ ...current, slack: { ...current.slack, notifyOnSuccess: e.target.checked } })} />Also notify on successful deployments</label>
      <label className="block text-sm">Default deployment alert delay (minutes)<input type="number" min="1" max="1440" step="1" required className={inputClass} value={current.slack.deploymentAlertDelayMinutes ?? ""} onChange={e => setSettings({ ...current, slack: { ...current.slack, deploymentAlertDelayMinutes: e.target.value === "" ? undefined : Number(e.target.value) } })} /></label>
      <p className="text-xs text-gray-500">Wait this long before alerting about deployments that are still syncing or unhealthy. Apps can override this default. Explicit failed promotions alert immediately.</p>
      <p className="text-xs text-gray-500">Failures and recoveries are enabled by default. Repeated observations of the same state do not create new alerts.</p>
      <IntegrationTest key={savedSettings + String(dirty)} path="/org/integrations/test" provider="slack" disabled={busy || dirty} onBusy={setBusy} />
      {dirty && <p className="text-xs text-gray-500">Save your changes before testing.</p>}
    </fieldset>
    <fieldset disabled={busy} className="space-y-4">
      <legend className="mb-3 text-sm font-semibold">GitHub previews</legend>
      <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={current.github.enabled} onChange={e => setSettings({ ...current, github: { ...current.github, enabled: e.target.checked } })} />Update preview pull requests on GitHub</label>
      <label className="block text-sm">Default repository<input className={inputClass} placeholder="owner/repository" value={current.github.defaultRepository ?? ""} onChange={e => setSettings({ ...current, github: { ...current.github, defaultRepository: e.target.value } })} /></label>
      <label className="block text-sm">Personal access token<input type="password" autoComplete="new-password" className={inputClass} value={githubToken} disabled={clearGithub} onChange={e => setGithubToken(e.target.value)} placeholder={current.github.tokenConfigured ? "Token saved; leave blank to keep it" : "Fine-grained personal access token"} /></label>
      <p className="text-xs text-gray-500">Use a fine-grained personal access token limited to the selected repositories with permission to write pull request comments. Previews must include a pull request number; updates reuse a single comment.</p>
      {current.github.tokenConfigured && <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={clearGithub} onChange={e => setClearGithub(e.target.checked)} />Disconnect saved token (disable GitHub first)</label>}
    </fieldset>
    {error && <p role="alert" className="text-sm text-red-600">{error}</p>}
    <button className={buttonClass} disabled={busy}>{busy ? "Working…" : "Save integrations"}</button>
  </form>;
}

export function AppIntegrationSettings({ data, project, onSaved }: { data: AppDetail; project: string; onSaved: () => Promise<void> }) {
  const [channel, setChannel] = useState(data.slackChannel ?? "");
  const [alertDelay, setAlertDelay] = useState(data.deploymentAlertDelayMinutes ? String(data.deploymentAlertDelayMinutes) : "");
  const [repository, setRepository] = useState(data.githubRepository ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => { setChannel(data.slackChannel ?? ""); setRepository(data.githubRepository ?? ""); setAlertDelay(data.deploymentAlertDelayMinutes ? String(data.deploymentAlertDelayMinutes) : ""); }, [data.name, data.slackChannel, data.githubRepository, data.deploymentAlertDelayMinutes]);
  const dirty = channel !== (data.slackChannel ?? "") || repository !== (data.githubRepository ?? "") || Number(alertDelay) !== (data.deploymentAlertDelayMinutes ?? 0);
  return <form className="space-y-4 rounded-xl border border-gray-200 bg-white p-5" onSubmit={async event => {
    event.preventDefault(); setBusy(true); setError("");
    try { await updateApp(project, data.name, { slackChannel: channel.trim(), githubRepository: repository.trim(), deploymentAlertDelayMinutes: Number(alertDelay) }); await onSaved(); toast.success("App integrations saved"); }
    catch (err) { setError(err instanceof Error ? err.message : "Failed to save"); }
    finally { setBusy(false); }
  }}>
    <h3 className="text-sm font-semibold">Deployment notifications</h3>
    <p className="text-xs text-gray-500">Blank fields inherit the organization defaults. Enable integrations in Organization settings.</p>
    <label className="block text-sm">Slack channel override<input className={inputClass} value={channel} onChange={e => setChannel(e.target.value)} placeholder="Inherit organization channel" disabled={busy} /></label>
    <label className="block text-sm">Deployment alert delay override (minutes)<input type="number" min="1" max="1440" step="1" className={inputClass} value={alertDelay} onChange={e => setAlertDelay(e.target.value)} placeholder="Inherit organization delay" disabled={busy} /></label>
    <p className="text-xs text-gray-500">Leave blank to inherit the organization delay (10 minutes unless changed). Explicit failed promotions alert immediately.</p>
    <label className="block text-sm">{'Project GitHub repository'}<input className={inputClass} value={repository} onChange={e => setRepository(e.target.value)} placeholder="owner/repository" disabled={busy} /></label>
    {error && <p role="alert" className="text-sm text-red-600">{error}</p>}
    <button className={buttonClass} disabled={busy}>{busy ? "Working…" : "Save notifications"}</button>
    <IntegrationTest key={`slack:${project}:${data.name}:${channel}`} path={`/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(data.name)}/integrations/test`} provider="slack" disabled={busy || dirty} onBusy={setBusy} />
    <IntegrationTest key={`github:${project}:${data.name}:${repository}`} path={`/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(data.name)}/integrations/test`} provider="github" disabled={busy || dirty} onBusy={setBusy} />
    {dirty && <p className="text-xs text-gray-500">Save your changes before testing.</p>}
  </form>;
}

interface DeliveryStatus { pending: number; failed: number; lastError?: string }
function IntegrationDeliveryStatus() {
  const [status, setStatus] = useState<DeliveryStatus | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const refresh = useCallback(async () => {
    try { setStatus(await api.get<DeliveryStatus>("/org/integrations/delivery")); setError(""); }
    catch (err) { setError(err instanceof Error ? err.message : "Cannot load delivery status"); }
  }, []);
  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => { void refresh(); }, 15000);
    return () => window.clearInterval(timer);
  }, [refresh]);
  return <div className="rounded-md border border-gray-200 bg-gray-50 p-3 text-sm" aria-live="polite">
    <p className="font-medium">Notification delivery</p>
    {status && <p className="mt-1 text-gray-600">{status.pending} pending · {status.failed} failed</p>}
    {status?.lastError && <p className="mt-1 text-red-700">{status.lastError}</p>}
    {error && <p role="alert" className="mt-1 text-red-700">{error}</p>}
    {!!status?.failed && <><p className="mt-2 text-xs text-gray-500">Check saved credentials and destination access, then retry failed deliveries. Deployment continues independently.</p>
      <button type="button" className="mt-2 rounded border border-gray-300 bg-white px-3 py-1 text-sm disabled:opacity-50" disabled={busy} onClick={async () => {
        setBusy(true);
        try { await api.post("/org/integrations/delivery/retry", {}); await refresh(); toast.success("Failed deliveries queued for retry"); }
        catch (err) { setError(err instanceof Error ? err.message : "Failed to retry deliveries"); }
        finally { setBusy(false); }
      }}>{busy ? "Retrying…" : "Retry failed deliveries"}</button></>}
  </div>;
}

function IntegrationTest({ path, provider, disabled, onBusy }: {
  path: string; provider: "slack" | "github"; disabled: boolean; onBusy: (busy: boolean) => void;
}) {
  const [testing, setTesting] = useState(false);
  const [pullRequest, setPullRequest] = useState("");
  const [result, setResult] = useState<{ message: string; failed: boolean } | null>(null);
  const validPR = /^[1-9][0-9]*$/.test(pullRequest) && Number.isSafeInteger(Number(pullRequest));
  return <div className="space-y-2 border-t border-gray-200 pt-4">
    {provider === "github" && <label className="block text-sm">Pull request number for test
      <input type="number" min="1" step="1" className={inputClass} value={pullRequest} disabled={disabled} onChange={e => { setPullRequest(e.target.value); setResult(null); }} placeholder="123" />
    </label>}
    <p className="text-xs text-gray-500">{provider === "slack"
      ? "Sends a test message using the saved channel and organization token, even when automatic notifications are disabled."
      : "Posts a new test comment on this PR using the saved repository and organization token to verify comment write permission. The comment remains on the PR."}</p>
    <button type="button" className={buttonClass} disabled={disabled || testing || (provider === "github" && !validPR)} onClick={async () => {
      setTesting(true); onBusy(true); setResult(null);
      try {
        const response = await api.post<{ message: string }>(path, { provider, ...(provider === "github" ? { pullRequest: Number(pullRequest) } : {}) });
        setResult({ message: response.message, failed: false });
      } catch (err) { setResult({ message: err instanceof Error ? err.message : "Integration test failed", failed: true }); }
      finally { setTesting(false); onBusy(false); }
    }}>{testing ? "Testing…" : provider === "slack" ? "Send Slack test message" : "Post test PR comment"}</button>
    {result && <p role={result.failed ? "alert" : "status"} className={`text-sm ${result.failed ? "text-red-600" : "text-green-700"}`}>{result.message}</p>}
  </div>;
}
