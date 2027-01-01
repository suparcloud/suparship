import { effectiveComponentEnvVars } from "../lib/componentEnv";
import { DraftGuard } from "./DraftGuard";
import { nativeProjectPath, useNativeProjects } from "../lib/nativeProjects";
import { toast } from "sonner";
import { useRef, useLayoutEffect, createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import type { AppDetail, ComponentEnvOverride } from "../types";
import { getApp, serviceEnvValues, updateApp, type UpdateAppRequest } from "../lib/apps";
import { deepEqual } from "../lib/yamlDoc";
import { ValuesDiff } from "./ReviewDiff";
import { ValuesReviewRequest } from "./ValuesReviewRequest";
import { EditorVisibility } from "./EditorVisibility";

type PreviewPatch = NonNullable<UpdateAppRequest["previewOverride"]>;

export function previewSnapshot(app: AppDetail, service: string, baseEnv: string) {
  const saved = app.components?.find(c => c.name === service)?.previewOverrides?.[baseEnv];
  return {values: saved?.values ?? {}, vars: saved?.vars ?? {}};
}

export async function savePreviewDefaults(app: AppDetail, patch: PreviewPatch, before: Record<string, unknown>) {
  const {service, baseEnv, override} = patch;
  const read = async () => previewSnapshot((await getApp(app.project,app.name)).app, service, baseEnv);
  const current = await read();
  if (deepEqual(current, override)) return;
  if (!deepEqual(current, before)) throw new Error("Preview defaults changed. Reload before replacing them.");
  await updateApp(app.project,app.name,{previewOverride:patch});
  if (!deepEqual(await read(), override))
    throw new Error("The server did not return the saved preview overrides. Your edits are still here.");
}

export interface ComponentDraftEntry {
  previewDraft?: {patch: PreviewPatch; values: string; vars: string};
  definition?: (latest: AppDetail, mixed: boolean) => UpdateAppRequest;
  variables?: ComponentEnvOverride;
  component: string;
  appLevel: boolean;
  scopes: Record<string, {before: Record<string, unknown>; after: Record<string, unknown>; error: string | null}>;
  discard: (env?: string) => void;
  committed: () => void;
}
export const ComponentDraftContext = createContext<{
  report: (key: string, entry: ComponentDraftEntry | null) => void;
  entries: Record<string, ComponentDraftEntry>;
  savedVersion: number;
  locked: boolean;
  review: () => void;
  preview?: () => void;
  canReview: boolean;
  count:number;
  summary:string;
  discard:()=>void;
} | null>(null);

export function ComponentDraftWorkspace({data, onSaved, children}: {data: AppDetail; onSaved: () => Promise<void>; children: ReactNode}) {
  const catalog = useNativeProjects();
  const item = "service";
  const reviewTitle = `Review ${item} changes`;
  const project = catalog.mode === "native" && catalog.projects.find(p => p.sourceProject === data.project && p.sourceApp === data.name);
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
      if (!entry.previewDraft && !entry.definition && old[key] && deepEqual(old[key].scopes,entry.scopes)) return old;
      return {...old,[key]:entry};
    });
  }, []);
  const drafts = Object.values(entries);
  const serviceCount = new Set(drafts.map(d=>d.component)).size;
  const count = drafts.reduce((n,d)=>n+Object.keys(d.scopes).length,0);
  const invalid = drafts.some(d=>Object.values(d.scopes).some(s=>s.error));
  const envs = [...new Set(drafts.flatMap(d=>Object.keys(d.scopes)))];
  const previewDraft = drafts.find(d=>d.previewDraft);
  const requiresPublish = !!previewDraft || drafts.some(d=>d.variables || d.definition);
  const [startPreview, setStartPreview] = useState(false);
  function submit(forceReview = false, preview = false) {
    if (!count || invalid || busy || reviewing) return;
    setError(""); setRequestedEnv("");
    if (!requiresPublish && !optIn && !forceReview) { void save(); return; }
    setStartPreview(preview); setPeer(false); setImpact(false); setReviewing(true);
  }
  const [savedVersion, setSavedVersion] = useState(0);
  function discard(){
    if(!window.confirm("Discard all pending changes?"))return;
    drafts.forEach(d=>d.discard()); setEntries({});setError("");
  }
  const context = {entries,count,summary: invalid?"Fix invalid fields":count ? "Unsaved changes · "+envs.join(", ") : "No unsaved changes",discard,report, savedVersion, review: () => submit(true),
    preview: !requiresPublish && envs.length === 1 && envs[0] !== "preview" ? () => submit(true, true) : undefined,
    canReview: !!count && !invalid && !busy && !reviewing, locked:busy || reviewing};
  const bar = useRef<HTMLDivElement>(null);
  const container = useRef<HTMLDivElement>(null);
  const showBar = visible && count > 0 && !reviewing;
  useLayoutEffect(() => {
    const element = bar.current;
    const host = container.current;
    if (!element || !host) return;
    const observer = new ResizeObserver(() => {
      host.style.setProperty("--draft-height", element.offsetHeight + "px");
    });
    observer.observe(element);
    return () => {
      observer.disconnect();
      host.style.removeProperty("--draft-height");
    };
  }, [showBar]);
  async function finishSave() {
    drafts.forEach(d => d.committed());
    setEntries({});
    setReviewing(false);
    setSavedVersion(v => v + 1);
    toast.success(`${requiresPublish?"Configuration":"Values"} saved for ${envs.join(", ")}.`);
    try { await onSaved(); }
    catch { toast.warning("Configuration saved. Refresh the page to see the latest configuration."); }
  }
  useEffect(()=>{if(!visible || !count) {setReviewing(false);setOptIn(false);}},[visible,count]);
  async function save() {
    setBusy(true); setError("");
    try {
      if (previewDraft?.previewDraft) {
        if (drafts.length > 1) throw new Error("Save each preview override separately using its Save preview overrides button in Settings.");
        await savePreviewDefaults(data, previewDraft.previewDraft.patch, Object.values(previewDraft.scopes)[0]!.before);
        await finishSave();
        return;
      }
      const {app: latest} = await getApp(data.project,data.name);
      const definition = drafts.find(d => d.definition);
      const request = definition?.definition?.(latest, drafts.length > 1) ?? {};
      for (const draft of drafts) for (const [env,change] of Object.entries(draft.scopes)) {
        if (change.error) throw new Error(`Fix invalid values in ${draft.component} · ${env}.`);
        const component=latest.components?.find(c=>c.name===draft.component);
        if (!draft.appLevel && !component) throw new Error(`Component ${draft.component} was removed. Your draft is retained.`);
        if (draft.definition) continue;
        if(draft.variables){
          if(!component) throw new Error("Service unavailable.");
          const current=effectiveComponentEnvVars(component,component.envEnvVars,env);
          if(!deepEqual(current,change.before))throw new Error(`Variables changed for ${draft.component} · ${env}. Reload and reconcile your draft.`);
          request.envComponentEnvVars ??= {};
          request.envComponentEnvVars[env] ??= {};
          request.envComponentEnvVars[env][draft.component]=draft.variables;
          continue;
        }
        const stored = serviceEnvValues(latest, draft.component, draft.appLevel)[env] ?? {};
        if (!deepEqual(stored,change.before)) throw new Error(`${draft.component} · ${env} changed since editing began. No changes were saved. Keep editing to reload and reconcile that draft.`);
        if (draft.appLevel) {request.envRawValues ??= {}; request.envRawValues[env]=change.after;}
        else {request.envComponentValues ??= {}; request.envComponentValues[env] ??= {}; request.envComponentValues[env][draft.component]=change.after;}
      }
      await updateApp(data.project,data.name,request);
      await finishSave();
    } catch (e) {setError(e instanceof Error ? e.message : "Save failed. Your drafts are retained.");}
    finally {setBusy(false);}
  }
  return <ComponentDraftContext.Provider value={context}>
    {count > 0 && <DraftGuard />}
    <div ref={container} className="draft-workspace"><fieldset disabled={busy || reviewing} className="min-w-0">{children}</fieldset></div>
    {visible && requestedEnv && <p role="status" className="p-3 text-sm text-teal-800">Review request queued for {requestedEnv}. Active values are unchanged. <a className="underline" href={project ? nativeProjectPath(project) + "?tab=deployments&action=reviews&environment=" + encodeURIComponent(requestedEnv) : `/projects/${encodeURIComponent(data.project)}/apps/${encodeURIComponent(data.name)}?tab=reviews&environment=${encodeURIComponent(requestedEnv)}`}>View change request</a></p>}
    {visible && !count && error && <p role="status" className="p-3 text-sm text-amber-800">{error}</p>}
    {showBar && <div ref={bar} className="component-draft-bar" role="region" aria-label={`Pending ${item} changes`}>
      <div>
        <details>
          <summary className="cursor-pointer font-semibold">{count} pending {count === 1 ? "change" : "changes"} across {serviceCount} {serviceCount === 1 ? item : `${item}s`}</summary>
          <ul className="max-h-32 overflow-auto">
            {drafts.flatMap(d => Object.keys(d.scopes).map(env => <li key={d.component + "/" + env + !!d.variables} className="flex items-center justify-between gap-2 py-1">
              <span>{d.component} · {env}{d.variables?" · Variables":""}</span>
              <button disabled={busy} aria-label={`Discard changes for ${d.component} · ${env}`} onClick={() => {
                if (window.confirm(`Discard pending changes for ${d.component} · ${env}?`)) {
                  setError("");
                  d.discard(env);
                }
              }}>Discard</button>
            </li>))}
          </ul>
        </details>
        <p>{envs.join(", ")}</p>{invalid && <p role="alert">Fix invalid values before saving.</p>}{error && !reviewing && <p role="alert">{error}</p>}</div>
      <button disabled={busy} onClick={discard}>Discard all</button>
      {!requiresPublish && <label className="flex items-center gap-2"><input type="checkbox" checked={optIn} disabled={busy} onChange={e=>setOptIn(e.target.checked)}/>Review changes before saving</label>}
      <button className="draft-primary" disabled={invalid || busy} onClick={() => submit()}>{busy ? "Saving…" : optIn || requiresPublish ? "Review changes" : "Save changes"} ({count})</button>
    </div>}
    {visible && reviewing && <div className="service-diff fixed inset-0 z-50 flex items-center justify-center bg-slate-900/30 p-4" onKeyDown={e=>{
        if(e.key==="Escape") { e.preventDefault(); if(!busy)setReviewing(false); }
        if(e.key==="Tab") {
          const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), a[href], summary, [tabindex="0"]')).filter(el=>el.getClientRects().length);
          const first = buttons[0], last = buttons[buttons.length-1];
          if(!first || !last) {e.preventDefault(); return;}
          if(e.shiftKey && document.activeElement===first) {e.preventDefault(); last.focus();}
          else if(!e.shiftKey && document.activeElement===last) {e.preventDefault(); first.focus();}
        }
      }}>
      <section role="dialog" aria-modal="true" aria-label={reviewTitle} className="max-h-[85vh] w-full max-w-5xl overflow-auto rounded-xl bg-white p-6 shadow-xl">
        <h2 className="text-xl font-semibold">{reviewTitle}</h2>
        <p className="my-3 text-sm text-gray-500">{previewDraft ? "Preview overrides apply only to matching previews." : "Applying publishes to GitOps and may restart workloads."} {!previewDraft && requiresPublish && "ArgoCD diff supports values only. Review service definitions and variables separately to preview values."}</p>
        {!impact && Object.entries(entries).map(([key,d])=><div key={key}>{Object.entries(d.scopes).map(([env,change])=><section key={env} className="my-4 rounded-lg border border-gray-200 p-4">
          <h3 className="mb-3 font-semibold">{d.component} · {env}{d.variables?" · Variables":""}</h3>
          <ValuesDiff before={change.before} after={change.after}/>
        </section>)}</div>)}
        {requiresPublish ? <div className="service-review"><button autoFocus disabled={busy} onClick={()=>setReviewing(false)}>Keep editing</button>
          <button className="rounded-lg bg-blue-600 px-4 py-2 text-white" disabled={busy || invalid} onClick={()=>void save()}>{busy?"Publishing…":"Publish changes"}</button></div> :
        <ValuesReviewRequest startPreview={startPreview} peer={peer} setPeer={setPeer} impact={impact} setImpact={setImpact} onSave={save} onCancel={()=>setReviewing(false)} invalid={invalid} onApplied={finishSave} project={data.project} app={data.name} drafts={drafts} busy={busy} setBusy={setBusy} onRequested={env => {
          toast.success(`Review requested for ${env}. Active values are unchanged.`);
          drafts.forEach(d => d.discard());
          setEntries({}); setReviewing(false); setError(""); setRequestedEnv(env);
        }} />}
        {error && <p role="alert" className="my-3 text-sm text-red-700">{error}</p>}
      </section>
    </div>}
  </ComponentDraftContext.Provider>;
}


export function ServiceDraftFooter(){
 const workspace=useContext(ComponentDraftContext);
 if(!workspace)return null;
 return <footer className="service-review"><span className="flex-1">{workspace.summary}</span>
 <button type="button" disabled={workspace.locked||!workspace.count} onClick={workspace.discard} className="rounded-lg border border-slate-200 px-4 py-2 disabled:opacity-50">Discard</button>
 {workspace.preview && <button type="button" disabled={!workspace.canReview} onClick={workspace.preview} className="rounded-lg border border-blue-200 px-3 py-2 font-semibold text-blue-700 disabled:opacity-50">Preview ArgoCD diff</button>}
 <button type="button" disabled={!workspace.canReview} onClick={workspace.review} className="rounded-lg bg-blue-600 px-4 py-2 font-semibold text-white disabled:opacity-50">Review changes →</button></footer>
}
