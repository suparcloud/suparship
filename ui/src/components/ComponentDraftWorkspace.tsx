import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import type { AppDetail } from "../types";
import { getApp, updateApp, type UpdateAppRequest } from "../lib/apps";
import { deepEqual } from "../lib/yamlDoc";
import { ValuesDiff } from "./ReviewDiff";
import { ValuesReviewRequest } from "./ValuesReviewRequest";
import { EditorVisibility } from "./EditorVisibility";

export interface ComponentDraftEntry {
  component: string;
  appLevel: boolean;
  scopes: Record<string, {before: Record<string, unknown>; after: Record<string, unknown>; error: string | null}>;
  discard: () => void;
  committed: () => void;
}
export const ComponentDraftContext = createContext<{
  report: (key: string, entry: ComponentDraftEntry | null) => void;
  submit: () => void;
  optIn: boolean;
  setOptIn: (value:boolean)=>void;
  locked: boolean;
} | null>(null);

export function ComponentDraftWorkspace({data, onSaved, children}: {data: AppDetail; onSaved: () => Promise<void>; children: ReactNode}) {
  const visible = useContext(EditorVisibility);
  const [entries, setEntries] = useState<Record<string, ComponentDraftEntry>>({});
  const [optIn,setOptIn] = useState(false);
  const [peer,setPeer] = useState(false);
  const [impact,setImpact] = useState(false);
  const [reviewing, setReviewing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [requestedEnv, setRequestedEnv] = useState("");
  const report = useCallback((key: string, entry: ComponentDraftEntry | null) => {
    setEntries(old => {
      if (!entry) {if (!old[key]) return old; const next={...old}; delete next[key]; return next;}
      if (old[key] && deepEqual(old[key].scopes,entry.scopes)) return old;
      return {...old,[key]:entry};
    });
  }, []);
  const drafts = Object.values(entries);
  const count = drafts.reduce((n,d)=>n+Object.keys(d.scopes).length,0);
  const invalid = drafts.some(d=>Object.values(d.scopes).some(s=>s.error));
  const envs = [...new Set(drafts.flatMap(d=>Object.keys(d.scopes)))];
  function submit() {
    if (!count || invalid || busy || reviewing) return;
    setError(""); setRequestedEnv("");
    if (!optIn) { void save(); return; }
    setPeer(false); setImpact(false); setReviewing(true);
  }
  const context = {report, submit, optIn, setOptIn, locked:busy || reviewing};
  useEffect(()=>{if(!visible || !count) {setReviewing(false);setOptIn(false);}},[visible,count]);
  async function save() {
    setBusy(true); setError("");
    try {
      const {app: latest} = await getApp(data.project,data.name);
      const request: UpdateAppRequest = {};
      for (const draft of drafts) for (const [env,change] of Object.entries(draft.scopes)) {
        if (change.error) throw new Error(`Fix invalid values in ${draft.component} · ${env}.`);
        if (!draft.appLevel && !latest.components.some(c=>c.name===draft.component)) throw new Error(`Component ${draft.component} was removed. Your draft is retained.`);
        const stored = (draft.appLevel ? latest.envRawValues?.[env] : latest.components.find(c=>c.name===draft.component)?.envValues?.[env]) ?? {};
        if (!deepEqual(stored,change.before)) throw new Error(`${draft.component} · ${env} changed since editing began. No changes were saved. Keep editing to reload and reconcile that draft.`);
        if (draft.appLevel) {request.envRawValues ??= {}; request.envRawValues[env]=change.after;}
        else {request.envComponentValues ??= {}; request.envComponentValues[env] ??= {}; request.envComponentValues[env][draft.component]=change.after;}
      }
      await updateApp(data.project,data.name,request);
      drafts.forEach(d=>d.committed());
      setEntries({}); setReviewing(false);
      try {await onSaved();} catch {setError("Changes were saved, but refreshing the page data failed. Refresh to see the saved configuration.");}
    } catch (e) {setError(e instanceof Error ? e.message : "Save failed. Your drafts are retained.");}
    finally {setBusy(false);}
  }
  return <ComponentDraftContext.Provider value={context}>
    <div className={count ? "pb-24" : ""}><fieldset disabled={busy || reviewing} className="min-w-0">{children}</fieldset></div>
    {visible && requestedEnv && <p role="status" className="p-3 text-sm text-teal-800">Review request queued for {requestedEnv}. Active values are unchanged. <a className="underline" href={`/projects/${encodeURIComponent(data.project)}/apps/${encodeURIComponent(data.name)}?tab=reviews&environment=${encodeURIComponent(requestedEnv)}`}>View change request</a></p>}
    {visible && !count && error && <p role="status" className="p-3 text-sm text-amber-800">{error}</p>}
    {visible && count > 0 && <div className="component-draft-bar" role="region" aria-label="Pending component changes">
      <div><strong>{count} pending {count === 1 ? "change" : "changes"} across {drafts.length} {drafts.length === 1 ? "component" : "components"}</strong><p>{envs.join(", ")} · Closing editors keeps drafts</p>{invalid && <p role="alert">Fix invalid values before saving.</p>}{error && !reviewing && <p role="alert">{error}</p>}</div>
      <button disabled={busy} onClick={()=>{if(window.confirm("Discard all pending component value changes?")) {drafts.forEach(d=>d.discard());setEntries({});setReviewing(false);}}}>Discard all</button>
      <label className="flex items-center gap-2"><input type="checkbox" checked={optIn} disabled={busy} onChange={e=>setOptIn(e.target.checked)}/>Review changes before saving</label>
      <button className="draft-primary" disabled={invalid || busy} onClick={submit}>{busy ? "Working…" : optIn ? "Review changes" : "Save changes"} ({count})</button>
    </div>}
    {visible && reviewing && <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/30 p-4" onKeyDown={e=>{
        if(e.key==="Escape"&&!busy)setReviewing(false);
        if(e.key==="Tab") {
          const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), a[href], summary, [tabindex="0"]')).filter(el=>el.getClientRects().length);
          const first = buttons[0], last = buttons[buttons.length-1];
          if(!first || !last) {e.preventDefault(); return;}
          if(e.shiftKey && document.activeElement===first) {e.preventDefault(); last.focus();}
          else if(!e.shiftKey && document.activeElement===last) {e.preventDefault(); first.focus();}
        }
      }}>
      <section role="dialog" aria-modal="true" aria-label="Review component changes" className="max-h-[85vh] w-full max-w-5xl overflow-auto rounded-xl bg-white p-6 shadow-xl">
        <h2 className="text-xl font-semibold">Review component changes</h2>
        <p className="my-3 text-sm text-gray-500">Applying publishes to GitOps and may restart workloads. A peer review leaves active values unchanged.</p>
        {!impact && drafts.map(d=><div key={d.component}>{Object.entries(d.scopes).map(([env,change])=><section key={env} className="my-4 rounded-lg border border-gray-200 p-4">
          <h3 className="mb-3 font-semibold">{d.component} · {env}</h3>
          <ValuesDiff before={change.before} after={change.after}/>
        </section>)}</div>)}
        <ValuesReviewRequest peer={peer} setPeer={setPeer} impact={impact} setImpact={setImpact} onSave={save} onCancel={()=>setReviewing(false)} invalid={invalid} onApplied={async ()=>{
          drafts.forEach(d=>d.committed());
          setEntries({}); setReviewing(false);
          try {await onSaved();} catch {setError("Published. Refresh to see the latest status.");}
        }} project={data.project} app={data.name} drafts={drafts} busy={busy} setBusy={setBusy} onRequested={env => {
          drafts.forEach(d => d.discard());
          setEntries({}); setReviewing(false); setError(""); setRequestedEnv(env);
        }} />
        {error && <p role="alert" className="my-3 text-sm text-red-700">{error}</p>}
      </section>
    </div>}
  </ComponentDraftContext.Provider>;
}
