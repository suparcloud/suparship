import { ArgoDiff } from "./ReviewDiff";
import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "../lib/api";
import { reviewBase, reviewValues, type ReviewAvailability } from "../lib/changeReviews";
import type { ComponentDraftEntry } from "./ComponentDraftWorkspace";

export function ValuesReviewRequest({ startPreview, project, app, drafts, busy, setBusy, peer, setPeer, impact, setImpact, onSave, onCancel, invalid, onApplied, onRequested }: {
  startPreview: boolean; project: string; app: string; drafts: ComponentDraftEntry[]; busy: boolean;
  peer:boolean; setPeer:(value:boolean)=>void; impact:boolean; setImpact:(value:boolean)=>void;
  onSave:()=>Promise<void>; onCancel:()=>void; invalid:boolean; onApplied: () => Promise<void>; setBusy: (busy: boolean) => void; onRequested: (environment: string) => void;
}) {
  const [availability, setAvailability] = useState<ReviewAvailability | null>(null);
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  const [title, setTitle] = useState("");
  type Preview = { argoApplication?:string; id?:string; head:string; checkedAt:string; desiredDiff:string; diff:string; ready:boolean };
  const [preview,setPreview] = useState<Preview>();
  const [operation,setOperation] = useState("");
  const [retry, setRetry] = useState(0);
  const draft = drafts.length === 1 ? drafts[0] : undefined;
  const scopes = Object.entries(draft?.scopes ?? {});
  const environments = [...new Set(drafts.flatMap(d=>Object.keys(d.scopes)))];
  const environment = environments.length===1 ? environments[0]! : "";
  const combined = drafts.length>1 && !!environment && drafts.every(d=>!d.appLevel && d.scopes[environment] && !d.scopes[environment]?.error);
  const change = scopes.length === 1 ? scopes[0]![1] : undefined;
  // Standalone values can have either a legacy app scope or a named service scope.
  const service = draft?.component ?? "";
  const appLevel = !!draft?.appLevel;
  const component = appLevel && !availability?.scope.component ? "" : service;
  const base = reviewBase(project, app, environment);
  const previewPath = base + "/services/" + encodeURIComponent(service) + "/preview";
  const link = `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}?tab=reviews&environment=${encodeURIComponent(environment)}`;
  let values: Record<string, unknown> = {};
  let unsupported = !combined && (!draft || !change) ? "Review requests and ArgoCD previews require one environment at a time." : "";
  if (!unsupported && change) {
    try { if (change.error) throw new Error("Fix invalid values before requesting review."); values = reviewValues(change.before, change.after); }
    catch (e) { unsupported = (e as Error).message; }
  }
  useEffect(() => {
    let cancelled = false;
    setImpact(false); setPreview(undefined); setAvailability(null); setReason(""); setError("");
    if (unsupported && !combined) return;
    api.get<ReviewAvailability>(base).catch(async error => {
      if (cancelled || combined || !service || !(error instanceof ApiError) || error.status !== 404) throw error;
      const target = await api.get<ReviewAvailability>(previewPath);
      if (!target?.previewOnly || target.scope?.component !== service) throw error;
      return target;
    }).then(next => {
      if (cancelled) return;
      setAvailability(next);
      if (next.previewOnly) setPeer(false);
      else if (combined ? !next.scope.component : next.scope.component ? next.scope.component !== service : !appLevel) setReason("Peer review is configured for a different component in this environment.");
      else if (!next.canEdit) setReason("You need edit access to preview changes or request a review.");
      else if (next.requireApproval && !next.identity.login) setReason("Link your GitHub account in Change reviews, then check availability again. Your draft stays here.");
      else if (next.requests.some(r => ["open", "preparing"].includes(r.state))) setReason("This environment already has an open request. Close it before creating another.");
    }).catch(e => {
      if (!cancelled) setReason(e instanceof ApiError && e.status === 404
        ? "ArgoCD preview is unavailable. Peer reviews are not enabled for this app and environment. Check Project settings → Environments & delivery and the organization review integration. Direct save is still available."
        : e instanceof Error ? e.message : "Could not check review availability.");
    });
    return () => { cancelled = true; };
  }, [base, service, appLevel, unsupported, combined, retry, setImpact, setPeer, previewPath]);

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

  function components() {
    return drafts.map(d=>{
      const entry=d.scopes[environment]!;
      return {component:d.component,valuesBefore:entry.before,values:reviewValues(entry.before,entry.after)};
    });
  }
  async function submit() {
    if ((!change && !combined) || unsupported || reason || !availability || availability.previewOnly) return;
    setBusy(true); setError("");
    try {
      await api.post(base, combined ? {title:title.trim(),components:components()} : { title: title.trim(), values, valuesBefore: change!.before, component });
      onRequested(environment);
    } catch (e) { setError(e instanceof Error ? e.message : "Could not create review. Your draft is retained."); }
    finally { setBusy(false); }
  }
  const blocked = unsupported || reason;
  const siblings = !!availability?.scope.component && (combined || (!!draft && !draft.appLevel && availability.scope.component!==component));
  const canPreview = !unsupported && availability?.canEdit && (siblings || ((availability.scope.component ?? "") === component));
  // Consume the drawer shortcut once, after the scope and permissions are known.
  const previewPending = useRef(startPreview);
  useEffect(() => {
    if (!previewPending.current || !canPreview || busy) return;
    previewPending.current = false;
    void compare();
  }, [canPreview, busy]);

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
        const result = availability.previewOnly
          ? await api.post<Preview>(previewPath, {component, values, valuesBefore:change!.before})
          : await api.post<Preview>(base, siblings ? {
          preview:true, components:components()
        } : {preview:true,title:title.trim() || `Update ${component || app} in ${environment}`,values,valuesBefore:change!.before,component});
        setPreview(result); setImpact(true);
      }
    } catch(e) {applying.current="";setImpact(false);setPreview(undefined);setError((e as Error).message);}
    finally {setBusy(false);setOperation("");}
  }
  return <section aria-label="Peer review option" className="contents">
    {impact && preview?.argoApplication && <p className="mb-3 break-all text-sm text-slate-600">ArgoCD Application · <code>{preview.argoApplication}</code></p>}
    {impact && preview && <ArgoDiff desired={preview.desiredDiff} live={preview.diff}/>}
    {preview && !preview.id && !peer && <p className="text-sm text-slate-600">Apply changes saves these drafts directly after checking for conflicting edits.</p>}

    {error && <p role="alert" className="rounded-lg bg-rose-50 p-3 text-sm text-rose-900">{error}</p>}
    {!availability?.previewOnly && <label className="flex items-center gap-2 text-sm font-medium">
      <input type="checkbox" checked={peer} disabled={busy} onChange={e=>setPeer(e.target.checked)}/>Request peer review
    </label>}
    {peer && <div className="space-y-2 rounded-lg bg-slate-50 p-3 text-sm">
      {blocked ? canPreview && <p className="text-amber-800">{blocked}</p>
        : !availability ? <p role="status">Checking review availability…</p>
        : <label className="block">Review title<input className="mt-1 block w-full rounded border bg-white px-3 py-2" maxLength={200} value={title} onChange={e=>setTitle(e.target.value)} placeholder={`Update ${component || app} in ${environment}`} disabled={busy}/></label>}
      {reason && <button type="button" disabled={busy} onClick={()=>setRetry(n=>n+1)} className="mr-3 underline">Check availability again</button>}
      {reason && <a href={link} target="_blank" rel="noreferrer" className="underline">Open change reviews</a>}
    </div>}
    <div className="sticky bottom-0 z-10 mt-4 flex flex-wrap items-center justify-end gap-3 border-t bg-white py-3">
      <div className="min-w-40 flex-1 text-xs text-slate-600" role="status" id="preview-status">
        {operation || (impact && preview ? `Compared ${preview.head.slice(0,8)}`
          : canPreview ? "Preview uses a temporary branch without deploying."
          : blocked || "Checking ArgoCD preview availability…")}
        {!peer && !canPreview && reason && <button type="button" disabled={busy} onClick={()=>setRetry(n=>n+1)} className="ml-2 underline">Check availability again</button>}
      </div>
      <button type="button" className="rounded border border-cyan-700 px-3 py-2 text-sm text-cyan-900 disabled:opacity-50"
        aria-describedby="preview-status" disabled={busy || !canPreview}
        onClick={()=>preview ? setImpact(!impact) : void compare()}>
        {impact ? "Back to values" : "Preview ArgoCD diff"}
      </button>
      <button autoFocus disabled={busy} onClick={onCancel} className="rounded border px-4 py-2">Keep editing</button>
      <button disabled={busy || invalid || (peer && (!!blocked || !availability || !title.trim()))}
        onClick={()=>void (peer ? submit() : preview?.id && preview.ready ? compare(true) : onSave())}
        className="rounded bg-cyan-800 px-4 py-2 text-white disabled:opacity-50">
        {busy ? "Working…" : peer ? "Create review request" : "Apply changes"}
      </button>
    </div>
  </section>;
}
