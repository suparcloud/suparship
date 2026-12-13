import { ArgoDiff } from "./ReviewDiff";
import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "../lib/api";
import { reviewBase, reviewValues, type ReviewAvailability } from "../lib/changeReviews";
import type { ComponentDraftEntry } from "./ComponentDraftWorkspace";

export function ValuesReviewRequest({ project, app, drafts, busy, setBusy, onPreview, onApplied, onRequested }: {
  project: string; app: string; drafts: ComponentDraftEntry[]; busy: boolean;
  onPreview: (visible: boolean) => void; onApplied: () => Promise<void>; setBusy: (busy: boolean) => void; onRequested: (environment: string) => void;
}) {
  const [availability, setAvailability] = useState<ReviewAvailability | null>(null);
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  const [title, setTitle] = useState("");
  type Preview = { id?:string; head:string; checkedAt:string; desiredDiff:string; diff:string; ready:boolean };
  const [preview,setPreview] = useState<Preview>();
  useEffect(()=>{onPreview(!!preview);return ()=>onPreview(false);},[preview,onPreview]);
  const [operation,setOperation] = useState("");
  const [retry, setRetry] = useState(0);
  const draft = drafts.length === 1 ? drafts[0] : undefined;
  const scopes = Object.entries(draft?.scopes ?? {});
  const environments = [...new Set(drafts.flatMap(d=>Object.keys(d.scopes)))];
  const environment = environments.length===1 ? environments[0]! : "";
  const combined = drafts.length>1 && !!environment && drafts.every(d=>!d.appLevel && d.scopes[environment] && !d.scopes[environment]?.error);
  const change = scopes.length === 1 ? scopes[0]![1] : undefined;
  const component = draft?.appLevel ? "" : draft?.component ?? "";
  const base = reviewBase(project, app, environment);
  const link = `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}?tab=reviews&environment=${encodeURIComponent(environment)}`;
  let values: Record<string, unknown> = {};
  let unsupported = !draft || !change ? "Peer review supports one component and one environment at a time. Keep editing to narrow this draft, or save all changes directly." : "";
  if (!unsupported && change) {
    try { if (change.error) throw new Error("Fix invalid values before requesting review."); values = reviewValues(change.before, change.after); }
    catch (e) { unsupported = (e as Error).message; }
  }
  useEffect(() => {
    let cancelled = false;
    setPreview(undefined); setAvailability(null); setReason(""); setError("");
    if (unsupported && !combined) return;
    api.get<ReviewAvailability>(base).then(next => {
      if (cancelled) return;
      setAvailability(next);
      if ((next.scope.component ?? "") !== component) setReason("Peer review is configured for a different component in this environment.");
      else if (!next.canEdit) setReason("You do not have permission to request a review.");
      else if (!next.identity.login) setReason("Link your GitHub account in Change reviews, then check availability again. Your draft stays here.");
      else if (next.requests.some(r => ["open", "preparing"].includes(r.state))) setReason("This environment already has an open request. Close it before creating another.");
    }).catch(e => {
      if (!cancelled) setReason(e instanceof ApiError && e.status === 404
        ? "Peer reviews are not enabled for this app and environment. Enable reviews in app settings after an administrator configures the organization integration. Direct save is still available."
        : e instanceof Error ? e.message : "Could not check review availability.");
    });
    return () => { cancelled = true; };
  }, [base, component, unsupported, combined, retry]);

  // Release temporary refs when the user returns to editing, saves directly
  // or requests a PR. The worker also expires previews after a disconnected tab.
  const applying = useRef("");
  useEffect(() => {
    if (!preview?.id) return;
    return () => {
      if (applying.current !== preview.id) {
        void api.post(base+"/"+preview.id+"/close", {}).catch(()=>{});
      }
    };
  }, [base,preview]);

  async function submit() {
    if (!change || unsupported || reason || !availability) return;
    setBusy(true); setError("");
    try {
      await api.post(base, { title: title.trim(), values, valuesBefore: change.before, component });
      onRequested(environment);
    } catch (e) { setError(e instanceof Error ? e.message : "Could not create review. Your draft is retained."); }
    finally { setBusy(false); }
  }
  const blocked = unsupported || reason;
  const siblings = !!availability?.scope.component && (combined || (!!draft && !draft.appLevel && availability.scope.component!==component));
  const canPreview = availability?.canEdit && (siblings || ((availability.scope.component ?? "") === component && !unsupported));
  async function compare(apply=false) {
    if (!canPreview || (!change && !combined)) return;
    setBusy(true); setError(""); setOperation(apply ? "Rechecking the revision and deployment diff…" : "Rendering Kubernetes resources with ArgoCD. This can take a few minutes…");
    try {
      if (apply && preview?.id) {
        applying.current=preview.id;
        await api.post(base+"/"+preview.id+"/apply-reviewed", {head:preview.head, compared:preview.checkedAt});
        setPreview(undefined);
        await onApplied();
      } else {
        setPreview(undefined);
        const result = await api.post<Preview>(base, siblings ? {
          preview:true, components:drafts.map(d=>{
            const entry=d.scopes[environment]!;
            return {component:d.component,valuesBefore:entry.before,values:reviewValues(entry.before,entry.after)};
          })
        } : {preview:true,title:title.trim() || `Update ${component || app} in ${environment}`,values,valuesBefore:change!.before,component});
        setPreview(result);
      }
    } catch(e) {applying.current="";setPreview(undefined);setError((e as Error).message);}
    finally {setBusy(false);setOperation("");}
  }
  return <section aria-label="Peer review option" className="my-4 space-y-4">
    {canPreview && <div className="space-y-3">
      {!preview && <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-cyan-200 bg-cyan-50 p-4">
        <div><h3 className="font-semibold">Deployment impact</h3><p className="text-sm text-slate-600">{combined && <strong>{drafts.length} components · {environment}. </strong>}Uses a temporary Git branch. No PR or deployment.</p></div>
        <button type="button" className="rounded-lg bg-cyan-800 px-4 py-2 text-sm font-medium text-white disabled:opacity-50" disabled={busy} onClick={()=>void compare()}>Preview ArgoCD diff</button>
      </div>}
      {preview && <><ArgoDiff desired={preview.desiredDiff} live={preview.diff}/>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span>Compared {new Date(preview.checkedAt).toLocaleTimeString()} · {preview.head.slice(0,8)}</span>
          {siblings ? <span>Use direct save below to publish these changes.</span> : preview.ready ? <button type="button" className="rounded-lg bg-cyan-800 px-4 py-2 font-medium text-white disabled:opacity-50" disabled={busy} onClick={()=>void compare(true)}>Apply reviewed changes</button> : <span>Request peer review to apply this change.</span>}
        </div></>}
    </div>}
    {operation && <p role="status" className="text-sm text-cyan-900">{operation}</p>}
    {error && <p role="alert" className="rounded-lg bg-rose-50 p-3 text-sm text-rose-900">{error}</p>}
    {combined && !canPreview && <p role="status" className="text-sm text-slate-600">{reason || (availability ? "Component previews need a configured component source." : "Checking ArgoCD availability…")}</p>}
    <details open={!preview && !combined} className="rounded-lg border border-slate-200 bg-slate-50 p-4">
    <summary className="cursor-pointer font-semibold">Invite a peer</summary>
    <p className="mt-1 text-sm text-slate-600">Suparship opens a GitOps PR for feedback. Active values stay unchanged.</p>
    {blocked ? <p className="mt-2 text-sm text-amber-800">{blocked}</p>
      : !availability ? <p role="status" className="mt-2 text-sm">Checking review availability…</p>
      : <label className="mt-3 block text-sm">Review title<input className="mt-1 block w-full rounded border bg-white px-3 py-2" maxLength={200} value={title} onChange={e => setTitle(e.target.value)} placeholder={`Update ${draft?.component} in ${environment}`} disabled={busy} /></label>}

    <div className="mt-3 flex flex-wrap items-center gap-3">
      <button type="button" disabled={busy || !!blocked || !availability || !title.trim()} onClick={() => void submit()} className="rounded border border-teal-700 px-3 py-2 text-sm text-teal-900 disabled:opacity-50">Request peer review</button>
      {!unsupported && reason && <button type="button" disabled={busy} onClick={() => setRetry(n => n + 1)} className="text-sm underline">Check availability again</button>}
      {!unsupported && <a href={link} target="_blank" rel="noreferrer" className="text-sm underline">Open change reviews</a>}
      {!unsupported && <a href={`/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}?tab=settings#change-review-settings`} target="_blank" rel="noreferrer" className="text-sm underline">Configure change reviews</a>}
    </div>
    </details>
  </section>;
}
