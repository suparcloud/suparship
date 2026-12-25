import { useWorkspaceView } from "./WorkspaceCopy";
import { nativeProjectPath, useNativeProjects } from "../lib/nativeProjects";
import { ValuesDiff, ArgoDiff } from "./ReviewDiff";
import { Link } from "react-router-dom";
import { useCallback, useEffect, useRef, useState } from "react";
import { parseYamlOverlay, stringifyOverlay } from "../lib/yamlDoc";
import { api, ApiError } from "../lib/api";

type Review = { user: string; githubID: number; verdict: string; origin: string; head: string; at: string };
type Change = { componentChanges?:Record<string,unknown>; appliedBy?:string; appliedAt?:string; closedBy?:string; mergedSHA?:string; valuesMode?: boolean; id: string; title: string; state: string; error?: string; head: string; url: string; ready: boolean; patch: Record<string, unknown>; before: Record<string, unknown>; diff?: string; desiredDiff?: string; checkedAt: string; deployment?: string; reviews: Review[]; author: { user: string }; createdAt: string };
type Response = { requireApproval?:boolean; scope: { component?: string }; identity: { login?: string; user?: string }; requests: Change[]; canEdit: boolean };
const inputClass = "rounded border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900";
const buttonClass = "rounded border border-slate-300 px-3 py-2 text-sm text-slate-800 disabled:opacity-40 hover:bg-slate-100";

function reviewStatus(request: Change) {
  if (request.state !== "open") return request.state;
  if (request.error?.includes("active settings changed")) return "Outdated";
  if (request.error) return "Needs attention";
  return request.ready ? "Ready to apply" : "Open";
}

export function ChangeReviews({ project, app, environment }: { project: string; app: string; environment: string }) {
  const catalog = useNativeProjects();
  const workspace = useWorkspaceView() && catalog.mode === "native";
  const owner = workspace ? catalog.projects.find(p => p.sourceProject === project && p.sourceApp === app) : undefined;
  const base = `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}/environments/${encodeURIComponent(environment)}/change-requests`;
  const [data, setData] = useState<Response | null>(null);
  const [disabled, setDisabled] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [title, setTitle] = useState("");
  const [valuesText, setValuesText] = useState("");
  const [replicas, setReplicas] = useState("");
  const [cpuRequest, setCPURequest] = useState("");
  const [cpuLimit, setCPULimit] = useState("");
  const [memoryRequest, setMemoryRequest] = useState("");
  const [memoryLimit, setMemoryLimit] = useState("");
  const [token, setToken] = useState("");
  const [view,setView] = useState("Values");
  const [selected, setSelected] = useState("");
  const [editing, setEditing] = useState<Change | null>(null);
  const titleInput = useRef<HTMLInputElement>(null);
  useEffect(() => { if (editing) titleInput.current?.focus(); }, [editing]);
  const load = useCallback(async () => {
    if (!environment) return;
    try { const next = await api.get<Response>(base); setData(next); setDisabled(false); setError(""); }
    catch (e) { if (e instanceof ApiError && e.status === 404) { setDisabled(true); setData(null); } else { setError(e instanceof Error ? e.message : "Could not load requests"); } }
  }, [base, environment]);
  useEffect(() => { setData(null); setView("Values"); setSelected(""); setEditing(null); setError(""); setMessage(""); setDisabled(false); void load(); const timer = setInterval(() => void load(), 10000); return () => clearInterval(timer); }, [load]);
  async function act(fn: () => Promise<unknown>, success: string) {
    setBusy(true); setError(""); setMessage("");
    try { await fn(); setMessage(success); await load(); } catch (e) { setError(e instanceof Error ? e.message : "Request failed"); } finally { setBusy(false); }
  }
  function editedValues() {
    const parsed = parseYamlOverlay(valuesText);
    if (parsed.error) throw new Error(parsed.error);
    return parsed.value ?? {};
  }
  function patch() {
    const p: Record<string, unknown> = {};
    if (replicas !== "") { const n = Number(replicas); if (!Number.isInteger(n) || n < 0 || n > 10000) throw new Error("Replicas must be an integer between 0 and 10000."); p.replicaCount = n; }
    const requests: Record<string, string> = {}, limits: Record<string, string> = {};
    if (cpuRequest.trim()) requests.cpu = cpuRequest.trim();
    if (memoryRequest.trim()) requests.memory = memoryRequest.trim();
    if (cpuLimit.trim()) limits.cpu = cpuLimit.trim();
    if (memoryLimit.trim()) limits.memory = memoryLimit.trim();
    const resources: Record<string, unknown> = {};
    if (Object.keys(requests).length) resources.requests = requests;
    if (Object.keys(limits).length) resources.limits = limits;
    if (Object.keys(resources).length) p.resources = resources;
    if (!Object.keys(p).length) throw new Error("Enter at least one proposed value.");
    return p;
  }
  const items = [...(data?.requests ?? [])].sort((a, b) => b.createdAt.localeCompare(a.createdAt));
  const current = items.find(r => r.id === selected) ?? items.find(r => ["open","preparing"].includes(r.state)) ?? items[0];
  const status = current && reviewStatus(current);
  const stale = status === "Outdated";
  const peer = data?.identity.user !== current?.author.user;
  const open = items.some(r => r.state === "open" || r.state === "preparing");
  if (!environment) return <p className="p-4 text-slate-600">Select a stable environment to review changes.</p>;
  if (disabled && workspace) return <p className="p-4 text-slate-600">
    Reviews are disabled for this environment. {owner ? <Link className="underline" to={nativeProjectPath(owner) + "?tab=settings&environment=" + encodeURIComponent(environment) + "#change-review-settings"}>Configure reviews in project settings</Link> : "Enable reviews in project settings"} after an administrator completes <Link className="underline" to="/settings/org?tab=change-reviews">GitHub and ArgoCD setup</Link>. Direct save remains available.
  </p>;
  if (disabled) return <p className="p-4 text-slate-600">Optional reviews are not enabled for this app and environment. <Link className="underline" to={`/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}?tab=settings#change-review-settings`}>Configure reviews in app settings</Link> after an organization administrator completes the <Link className="underline" to="/settings/org?tab=change-reviews">GitHub and ArgoCD setup</Link>. Direct save remains available.</p>;
  return <section className="space-y-5 p-4">
    <header className="flex flex-wrap items-center justify-between gap-3">
      <h2 className="text-lg font-semibold">Change reviews · {environment}{current?.componentChanges ? <span className="font-normal text-slate-500"> / {Object.keys(current.componentChanges).join(", ")}</span> : data?.scope.component && <span className="font-normal text-slate-500"> / {data.scope.component}</span>}</h2>
      {items.length > 1 && <label className="flex min-w-0 items-center gap-2 text-sm">Request
        <select className={inputClass+" min-w-0 max-w-sm"} value={current?.id} disabled={busy || !!editing} onChange={e=>{setSelected(e.target.value);setView("Values");setMessage("");}}>
          {items.map(r=><option key={r.id} value={r.id}>{r.title} · {reviewStatus(r)}</option>)}
        </select>
      </label>}
    </header>
    {error && <p role="alert" className="rounded bg-red-950 p-3 text-red-200">{error}</p>}
    {error && <button className={buttonClass} onClick={() => void load()}>Retry loading reviews</button>}
    {message && <p role="status" className="rounded bg-green-950 p-3 text-green-200">{message}</p>}
    {!data && !error && <p className="text-slate-600">Loading review configuration…</p>}
    {data && !current && <div className="rounded-xl border border-slate-200 bg-white p-6">
      <h3 className="font-semibold">No review requests yet</h3>
      <p className="mt-1 text-sm text-slate-600">To start a review, edit values in Overview, select Review changes before saving, then choose Request peer review. You can preview the ArgoCD diff before saving.</p>
    </div>}
    {data?.canEdit && data.requireApproval && !data.identity.login && <details className="space-y-2 text-sm">
      <summary className="cursor-pointer font-medium text-cyan-800">Link GitHub for peer reviews</summary><p className="text-sm text-slate-600">Use a GitHub user access token to verify your identity. The token is used once and is not stored. Repository actions use the configured GitOps connection.</p>
      <label className="block text-sm">GitHub user token <input aria-label="GitHub user token" type="password" autoComplete="off" value={token} onChange={e => setToken(e.target.value)} className={`${inputClass} ml-2`} /></label>
      <button className={buttonClass} disabled={busy || !token} onClick={() => { const value = token; setToken(""); void act(() => api.post("/change-reviews/identity", { token: value }), "GitHub account linked."); }}>Link account</button>
    </details>}
    {data?.identity.login && <p className="text-sm text-slate-600">Linked GitHub account: {data.identity.login}</p>}
    {current && <article key={current.id} className="min-w-0 space-y-4 rounded-xl border border-slate-200 bg-white p-5">
      <div className="flex flex-wrap items-center gap-3">
        <span className={"rounded-full px-2.5 py-1 text-xs font-semibold capitalize "+(stale || current.error ? "bg-amber-100 text-amber-900" : "bg-cyan-50 text-cyan-900")}>{status}</span>
        <h3 className="min-w-0 break-words font-semibold">{current.title}</h3>
        {current.url && <a className="ml-auto text-sm text-cyan-800 underline" href={current.url} target="_blank" rel="noreferrer">Open GitHub PR</a>}
      </div>
      <p className="text-sm text-slate-600">Requested by {current.author.user} · {new Date(current.createdAt).toLocaleString()}{current.deployment ? " · Deployment "+current.deployment : ""}</p>
      {current.error && <p role="alert" className="rounded-lg bg-amber-50 p-3 text-sm text-amber-900">{stale ? "Active values changed after this request was created. The comparisons below are historical. Close this request and start a new one from the latest values in Overview." : current.error}</p>}
      {current.state==="open" && !stale && !current.error && <p className="text-sm text-slate-600">Applying publishes these changes to GitOps for {environment}. Deployment follows the environment policy.</p>}
      {current.reviews?.some(v=>v.head===current.head && v.verdict==="changes_requested") && <p className="rounded-lg bg-amber-50 p-3 text-sm text-amber-900">A peer requested changes on this revision. Check the feedback before applying.</p>}
      {data?.canEdit && ["open", "preparing"].includes(current.state) && <div className="flex flex-wrap gap-2">
        {!stale && !peer && !current.componentChanges && current.state === "open" && <button className={buttonClass} disabled={busy} onClick={() => {
          setEditing(current); setTitle(current.title); setValuesText(stringifyOverlay(current.patch));
          setReplicas(current.patch.replicaCount === undefined ? "" : String(current.patch.replicaCount));
          const resources = current.patch.resources as { requests?: { cpu?: string; memory?: string }; limits?: { cpu?: string; memory?: string } } | undefined;
          setCPURequest(resources?.requests?.cpu ?? ""); setMemoryRequest(resources?.requests?.memory ?? "");
          setCPULimit(resources?.limits?.cpu ?? ""); setMemoryLimit(resources?.limits?.memory ?? "");
        }}>Edit proposal</button>}
        {!stale && peer && (!data.requireApproval || data.identity.login) && <>
        <button className={buttonClass} disabled={busy || !current.diff} onClick={() => void act(() => api.post(`${base}/${current.id}/reviews`, { head: current.head, verdict: "approved" }), "Approval recorded. GitHub checks will refresh shortly.")}>Approve</button>
        <button className={buttonClass} disabled={busy || !current.head} onClick={() => void act(() => api.post(`${base}/${current.id}/reviews`, { head: current.head, verdict: "changes_requested" }), "Changes requested.")}>Request changes</button>
        </>}
        <button className={buttonClass} disabled={busy} onClick={() => void act(() => api.post(`${base}/${current.id}/refresh`, {}), "Checks refreshed.")}>Refresh checks</button>
        {!stale && <button className="rounded bg-cyan-800 px-3 py-2 text-sm font-medium text-white disabled:bg-slate-200 disabled:text-slate-600" disabled={busy || !current.ready || !!current.error} onClick={() => void act(() => api.post(`${base}/${current.id}/apply-reviewed`, { head: current.head, compared: current.checkedAt }), "Changes applied. Deployment status is tracked separately.")}>Apply reviewed changes</button>}
        <button className={buttonClass} disabled={busy} onClick={() => void act(() => api.post(`${base}/${current.id}/close`, {}), "Request closed without applying its proposal.")}>Close request</button>
      </div>}
      <div role="group" aria-label="Review sections" className="flex flex-wrap gap-4 border-b border-slate-200">
        {["Values","ArgoCD diff","Activity"].map(label=><button key={label} type="button" aria-pressed={view===label} onClick={()=>setView(label)} className="border-b-2 border-transparent pb-2 text-sm font-medium text-slate-600 aria-pressed:border-cyan-700 aria-pressed:text-cyan-800">{label}</button>)}
      </div>
      {view==="Values" && <ValuesDiff before={current.before} after={current.patch}/>}
      {view==="ArgoCD diff" && <ArgoDiff desired={current.desiredDiff} live={current.diff}/>}
      {view==="Activity" && <div className="space-y-2 text-sm">
      <p className="text-sm">Created by {current.author.user} · {new Date(current.createdAt).toLocaleString()}</p>
      {current.closedBy && <p>Closed by {current.closedBy}</p>}
      {current.mergedSHA && <p>Applied {current.appliedBy ? "by "+current.appliedBy : "via GitHub"} · {current.mergedSHA.slice(0,10)} {current.appliedAt && new Date(current.appliedAt).toLocaleString()}</p>}
      {current.checkedAt && !current.checkedAt.startsWith("0001") && <p className="text-xs text-slate-600">Compared {new Date(current.checkedAt).toLocaleString()} · revision {current.head.slice(0, 12)}</p>}

      <ul className="space-y-1 text-sm">{(current.reviews ?? []).map((review, i) => <li key={i}>{review.user || `GitHub user ${review.githubID}`} · {review.verdict.split("_").join(" ")} · {review.origin} · {new Date(review.at).toLocaleString()} · {review.head.slice(0, 12)}</li>)}</ul>
      </div>}
    </article>}
    {data?.canEdit && <div className="space-y-3 rounded-lg border border-slate-200 bg-white p-4">
    <details open={!!editing} className="text-sm text-slate-800"><summary className="cursor-pointer font-medium">{editing ? "Edit proposal" : "Quick edit replicas and resources"}</summary><form className="space-y-3 rounded border border-slate-200 p-4" onSubmit={e => { e.preventDefault(); void act(async () => { const created = editing ? await api.patch<Change>(`${base}/${editing.id}`, editing.valuesMode ? {title, values: editedValues(), head: editing.head} : { title, patch: patch(), head: editing.head }) : await api.post<Change>(base, { title, patch: patch() }); setView("Values"); setSelected(created.id); setEditing(null); }, "Change request queued. Its GitOps PR and comparisons will appear here."); }}>
      <label className="block text-sm">Review title <input ref={titleInput} value={title} onChange={e => setTitle(e.target.value)} maxLength={200} className={`${inputClass} ml-2 w-2/3`} placeholder="Increase capacity for production" /></label>
      {editing?.valuesMode ? <label className="block text-sm">{workspace ? "Proposed project values" : "Proposed app values"}<textarea aria-label={workspace ? "Proposed project values" : "Proposed app values"} className={`${inputClass} mt-2 block w-full font-mono`} rows={12} value={valuesText} onChange={e => setValuesText(e.target.value)} /></label> : <div className="grid gap-3 md:grid-cols-3">
        <label className="flex flex-col gap-1 text-sm">Replicas<input type="number" min="0" max="10000" step="1" className={inputClass} value={replicas} onChange={e => setReplicas(e.target.value)} placeholder="Unchanged" /></label>
        <label className="flex flex-col gap-1 text-sm">CPU request<input className={inputClass} value={cpuRequest} onChange={e => setCPURequest(e.target.value)} placeholder="e.g. 100m" /></label>
        <label className="flex flex-col gap-1 text-sm">CPU limit<input className={inputClass} value={cpuLimit} onChange={e => setCPULimit(e.target.value)} placeholder="e.g. 1" /></label>
        <label className="flex flex-col gap-1 text-sm">Memory request<input className={inputClass} value={memoryRequest} onChange={e => setMemoryRequest(e.target.value)} placeholder="e.g. 128Mi" /></label>
        <label className="flex flex-col gap-1 text-sm">Memory limit<input className={inputClass} value={memoryLimit} onChange={e => setMemoryLimit(e.target.value)} placeholder="e.g. 512Mi" /></label>
      </div>}
      <p className="text-xs text-slate-600">{editing?.valuesMode ? "This is the full override document. Removing a key deletes its override." : "Quick replica/resource edits are available here. For any other values, use Overview → Values → Review changes before saving → Request peer review."} A direct edit can make an open proposal stale.</p>
      <div className="flex gap-2"><button type="submit" className={buttonClass} disabled={busy || (open && !editing) || !title.trim() || (!!data.requireApproval && !data.identity.login)}>{editing ? "Update proposal" : "Request review"}</button><button type="button" className={buttonClass} disabled={busy || !!editing} onClick={() => void act(() => api.post(`${base}/apply`, { patch: patch() }), "Direct update submitted through the existing deployment workflow.")}>Apply now</button></div>
      {editing && <button type="button" className={buttonClass} onClick={() => setEditing(null)}>Cancel editing</button>}
      {data.requireApproval && !data.identity.login && <p className="text-sm text-slate-600">Link GitHub above to request a peer review. Direct changes do not require linking.</p>}
      {open && !editing && <p className="text-sm text-slate-600">One request is already open. Close it before proposing a replacement.</p>}
    </form></details>
    </div>}
  </section>;
}
