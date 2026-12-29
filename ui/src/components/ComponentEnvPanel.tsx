import type {ServiceSecretDrafts} from "../lib/serviceSecretDrafts";
import {ServiceSecrets} from "./ServiceSecrets";
import {ComponentDraftContext} from "./ComponentDraftWorkspace";
import {deepEqual} from "../lib/yamlDoc";
import { useContext, useEffect, useRef, useState } from "react";

import {
  getResolvedEnvConfig,
  type ResolvedEnvVar,
} from "../lib/envconfig";
import {
  listAppGlobalSecretKeys,
  listAppEnvSecretKeys,
} from "../lib/secrets";
import type { ComponentEnvVar } from "../types";

// ComponentEnvPanel — per-component variables, rendered INLINE in the component
// card (an "env vars" disclosure, sibling of "values").
//
// The panel edits ONE environment's settings — the env selected at the top of
// the app page (or the compose canvas's env). `value` is the EFFECTIVE state
// for that env (app-wide ⊕ the env's override) so the editor shows what is
// live; what it saves is written back as that env's override, layered over the
// app-wide list by name. Nothing here writes app-wide.
//
// Two editing surfaces, both delivered through platform-rendered objects:
//
//   - Add / override rows: literal envVars for the selected environment.
//     While inheriting they put the component on the extend/override posture —
//     the publisher renders <app>-<component>-config as the app/env vars
//     merged with these literals (literal wins) and points the component's
//     ((platform.configMapName)) at it; secrets keep flowing app-wide.
//   - The "Inherited from the app" checklist: excluding or renaming keys
//     derives CURATED mode (`inheritAppVars=false` + one mapping per included
//     key → the <app>-<component>-config/-secrets projection), with the
//     freeze tradeoff surfaced. Everything included and unrenamed = inherit.
//
// Secret VALUES are never entered here (literals land in git as ConfigMap
// data); new secrets are added at app/env scope, and a literal overrides
// inherited *variables*, not secret-delivered keys.

export interface ComponentEnvValue {
  inheritAppVars: boolean;
  envVars: ComponentEnvVar[];
}

interface ChecklistRow {
  key: string;
  isSecret: boolean;
  // Display value for config vars (secrets never show values).
  value?: string;
  source?: string;
}

export function ComponentEnvPanel({
  componentName,service=false, table=false, secretDraft,
  env,
  value,
  appCtx,
  onSave,
  saveLabel = "Save",
  saving = false,
}: {
  componentName: string; secretDraft?:ServiceSecretDrafts; service?:boolean; table?:boolean;
  // The environment being edited (display only — the caller scopes the write).
  env?: string | null;
  // Current EFFECTIVE state for `env` (app-wide ⊕ env override).
  value: ComponentEnvValue;
  // When the app exists: enables the inherited-keys checklist.
  appCtx?: { project: string; appName: string; env: string | null };
  onSave: (next: {
    inheritAppVars: boolean;
    envVars: ComponentEnvVar[];
  }) => void | Promise<void>;
  saveLabel?: string;
  saving?: boolean;
}) {
  const useTable = table || service;
  const dirty = useRef(false);
  const workspace=useContext(ComponentDraftContext);
  const baseline=useRef(value);
  const [reset, setReset]=useState(0);
  const storedKey=JSON.stringify(value);
  const [rows, setRows] = useState<ChecklistRow[]>([]);
  const [loadingKeys, setLoadingKeys] = useState(false);
  const [secretsOnly,setSecretsOnly]=useState(false);
  const projectSearch=useRef<HTMLInputElement>(null);
  const [search,setSearch]=useState("");
  const [advanced,setAdvanced]=useState(false);
  const firstKey=useRef<HTMLInputElement>(null);
  const matching=rows.filter(r=>(!secretsOnly||r.isSecret)&&r.key.toLowerCase().includes(search.trim().toLowerCase()));
  function addVariable(name="",value=""){
    dirty.current=true;
    setLiterals(prev=>[{name,value},...prev]);
    requestAnimationFrame(()=>firstKey.current?.focus());
  }
  const [inheritedOpen, setInheritedOpen] = useState(false);

  // Editing state, seeded from `value` on mount (the panel mounts when its
  // disclosure opens) and again when the checklist keys arrive.
  const [included, setIncluded] = useState<Record<string, boolean>>({});
  const [renames, setRenames] = useState<Record<string, string>>({});
  // Stored entries preserved verbatim across saves: source-mappings whose key
  // no longer exists in the app config, and app-level literal entries
  // (authored via API / legacy UI — this panel adds per-env literals instead).
  const [staleMappings, setStaleMappings] = useState<ComponentEnvVar[]>([]);
  // Literal add/override rows (component-scoped, all envs), from EnvVars.
  const [literals, setLiterals] = useState<{ name: string; value: string }[]>([]);

  // Fetch the app's inheritable keys: resolved env vars (config + secret-ref
  // keys) plus vault secret key names (global + env scope).
  useEffect(() => {
    if (!appCtx) return;
    let cancelled = false;
    setLoadingKeys(true);
    const env = appCtx.env;
    Promise.allSettled([
      env
        ? getResolvedEnvConfig(appCtx.project, appCtx.appName, env)
        : Promise.resolve({ vars: [] as ResolvedEnvVar[] }),
      listAppGlobalSecretKeys(appCtx.project, appCtx.appName),
      env
        ? listAppEnvSecretKeys(appCtx.project, appCtx.appName, env)
        : Promise.resolve({ keys: [] as { key: string }[] }),
    ]).then(([resolved, globalSecrets, envSecrets]) => {
      if (cancelled) return;
      const out: ChecklistRow[] = [];
      const seen = new Set<string>();
      if (resolved.status === "fulfilled") {
        for (const v of resolved.value.vars ?? []) {
          if (seen.has(v.key)) continue;
          seen.add(v.key);
          out.push({
            key: v.key,
            isSecret: !!v.isSecret,
            value: v.isSecret ? undefined : v.value,
            source: v.source,
          });
        }
      }
      const addSecretKeys = (res: PromiseSettledResult<{ keys?: { key: string }[] }>) => {
        if (res.status !== "fulfilled") return;
        for (const k of res.value.keys ?? []) {
          if (seen.has(k.key)) continue;
          seen.add(k.key);
          out.push({ key: k.key, isSecret: true });
        }
      };
      addSecretKeys(globalSecrets as PromiseSettledResult<{ keys?: { key: string }[] }>);
      addSecretKeys(envSecrets as PromiseSettledResult<{ keys?: { key: string }[] }>);
      out.sort((a, b) => a.key.localeCompare(b.key));
      setRows(out);
      setLoadingKeys(false);
    });
    return () => {
      cancelled = true;
    };
  }, [appCtx?.project, appCtx?.appName, appCtx?.env]); // eslint-disable-line react-hooks/exhaustive-deps

  // Seed the edit state from the stored value on mount and when the key list
  // arrives (curated seeding needs the keys to mark exclusions).
  useEffect(() => {
    if (dirty.current) return;
    baseline.current=value;
    const inc: Record<string, boolean> = {};
    const ren: Record<string, string> = {};
    const stale: ComponentEnvVar[] = [];
    const lits: { name: string; value: string }[] = [];
    const keySet = new Set(rows.map((r) => r.key));
    if (value.inheritAppVars) {
      for (const r of rows) inc[r.key] = true;
      for (const e of value.envVars) {
        if (!e.fromConfig && !e.fromSecret) lits.push({ name: e.name, value: e.value ?? "" });
      }
    } else {
      for (const r of rows) inc[r.key] = false;
      for (const e of value.envVars) {
        const src = e.fromConfig || e.fromSecret;
        if (src) {
          if (keySet.has(src)) {
            inc[src] = true;
            if (e.name !== src) ren[src] = e.name;
          } else {
            stale.push(e);
          }
        } else {
          lits.push({ name: e.name, value: e.value ?? "" });
        }
      }
      // A stored curated list is worth surfacing immediately.
      if(!useTable)setInheritedOpen(true);
    }
    setIncluded(inc);
    setRenames(ren);
    setStaleMappings(stale);
    setLiterals(lits);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rows, componentName, storedKey, reset]);

  const anyExcluded = rows.some((r) => included[r.key] === false);
  const anyRenamed = Object.values(renames).some((v) => v.trim() !== "");
  // Derived mode: curated the moment any key is excluded/renamed (or the
  // stored spec was curated and still carries stale mappings).
  const curated = anyExcluded || anyRenamed || staleMappings.length > 0;
  const showMappings=!useTable || advanced || curated;
  const nVars = rows.filter((r) => !r.isSecret).length;
  const nSecrets = rows.filter((r) => r.isSecret).length;
  const nExcluded = rows.filter((r) => included[r.key] === false).length;

  function buildEnvVars(local = literals): ComponentEnvVar[] {
    const out: ComponentEnvVar[] = [];
    if (curated) {
      for (const r of rows) {
        if (!included[r.key]) continue;
        const name = (renames[r.key] ?? "").trim() || r.key;
        out.push(
          r.isSecret ? { name, fromSecret: r.key } : { name, fromConfig: r.key },
        );
      }
      out.push(...staleMappings);
    }
    // Literal rows apply in BOTH postures: while inheriting they become the
    // extend/override merge; when curated they are part of the explicit list.
    for (const l of local) {
      if (l.name.trim()) out.push({ name: l.name.trim(), value: l.value });
    }
    return out;
  }

  const next={inheritAppVars:!curated,envVars:buildEnvVars()};
  const names=literals.map(l=>l.name.trim());
  const targets=next.envVars.map(v=>v.name);
  const invalid=names.some(n=>!n)||new Set(targets).size!==targets.length;
  // Keep one draft per service/environment. Never include resolved project
  // values or secret contents in the patch or the review diff.
  const draftKey=JSON.stringify([next,invalid]);
  useEffect(()=>{
    if(!service || !env || !dirty.current || !workspace)return;
    const restore=()=>{dirty.current=false;setReset(n=>n+1)};
    const before={...baseline.current};
    workspace.report("variables/"+componentName+"/"+env, !invalid&&deepEqual(before,next)?null:{
      component:componentName,variables:next,appLevel:false,
      scopes:{[env]:{before,after:next,error:invalid?"Enter unique variable names":null}},
      discard:restore,committed:restore
    });
  },[service,env,componentName,draftKey,workspace?.report]);
  const report = workspace?.report;
  useEffect(() => {
    if(!service || !env)return;
    return ()=>report?.("variables/"+componentName+"/"+env,null);
  },[service,env,componentName,report]);
  async function handleSave() {
    await onSave({
      inheritAppVars: !curated,
      envVars: buildEnvVars(),
    });
  }

  const inputCls =
    "rounded border border-gray-300 px-2 py-1 font-mono text-xs focus:border-indigo-400 focus:outline-none";

  return (
    <div onChangeCapture={event => {if(!(event.target as HTMLElement).closest("[data-service-secrets]")&&(event.target as HTMLInputElement).type!=="search")dirty.current=true;}} className="mt-2 space-y-4 rounded-lg border border-gray-200 bg-white p-3">
      <section>
        {useTable ? <>
      {(service && appCtx || secretDraft) && env ? <ServiceSecrets key={JSON.stringify([appCtx?.project,appCtx?.appName,componentName,env])}
        project={appCtx?.project??""} appName={appCtx?.appName??""} draft={secretDraft} service={componentName} env={env} plainNames={literals.map(l=>l.name)}
        onReference={()=>{
          setSearch("");setSecretsOnly(true);setInheritedOpen(true);setAdvanced(true);
          requestAnimationFrame(()=>projectSearch.current?.focus())
        }}
        onVariables={entries=>{
          dirty.current=true;
          const merged = [...entries.map(({name,value})=>({name,value})), ...literals.filter(l=>!entries.some(e=>e.name===l.name))];
          setLiterals(merged);
          if (secretDraft) void onSave({inheritAppVars:!curated,envVars:buildEnvVars(merged)});
        }}/> :
          <div className="sticky top-0 z-10 flex flex-wrap items-center justify-between gap-2 bg-white py-2">
            <h3 className="text-sm font-semibold">Service variables · {literals.length}</h3>
            <button type="button" onClick={()=>addVariable()} className="rounded-lg bg-blue-600 px-3 py-2 text-sm font-semibold text-white">+ Add variable</button>
          </div>}
          {!literals.length ? <p className="py-3 text-sm text-slate-500">No service variables set for {env}.</p> :
          <div className="mt-2 max-h-72 overflow-auto rounded-xl border border-slate-200">
          <div className="variable-row bg-slate-50 text-xs font-semibold"><span>Key</span><span>Value</span><span>Source</span><span/></div>
          {literals.map((l,i)=><div className="variable-row" key={i}>
           {(["name","value"] as const).map(key=><input key={key} ref={i===0&&key==="name"?firstKey:undefined} aria-label={key==="name"?"Variable name":"Value for "+l.name} className={inputCls} placeholder={key} value={l[key]} onChange={e=>setLiterals(prev=>prev.map((row,j)=>i===j?{...row,[key]:e.target.value}:row))}/>)}
           <span className="text-blue-700">Service</span><button className="text-blue-700" onClick={()=>{dirty.current=true;setLiterals(prev=>prev.filter((_,j)=>j!==i))}}>{!curated&&rows.some(r=>r.key===l.name)?"Inherit":"Remove"}</button>
          </div>)}
          {invalid&&<p role="alert" className="p-2 text-xs text-red-700">Enter a unique name for each variable.</p>}
        </div>}</> : <>
        <h3 className="text-xs font-medium uppercase tracking-wider text-gray-400">Component variables · {env}</h3>
        <p className="mt-0.5 text-xs text-gray-500">
          Variables for <span className="font-mono">{componentName}</span>
          {env ? (
            <>
              {" "}in <strong>{env}</strong> only — pick another environment at
              the top of the page to edit it.
            </>
          ) : (
            <> — select an environment at the top of the page first.</>
          )}{" "}
          A name matching an inherited key <strong>overrides</strong> it
          (variables, not secrets — secret values are added at {'project or environment scope'};
          map inherited secrets below).
        </p>
        </>}
        <div className="mt-2 space-y-1.5">
          {!useTable && literals.map((o, i) => (
            <div key={i} className="flex items-center gap-2">
              <input
                className={`${inputCls} w-44`}
                placeholder="NAME"
                value={o.name}
                onChange={(e) =>
                  setLiterals((cur) =>
                    cur.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)),
                  )
                }
              />
              <input
                className={`${inputCls} flex-1`}
                placeholder="value"
                value={o.value}
                onChange={(e) =>
                  setLiterals((cur) =>
                    cur.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)),
                  )
                }
              />
              <button
                onClick={() => {dirty.current = true; setLiterals((cur) => cur.filter((_, j) => j !== i));}}
                className="rounded px-1.5 py-0.5 text-xs text-red-600 hover:bg-red-50"
              >
                ✕
              </button>
            </div>
          ))}
          {!useTable && <button
            onClick={() => {dirty.current = true; setLiterals((cur) => [...cur, { name: "", value: "" }]);}}
            className="rounded-md border border-dashed border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-500 hover:bg-gray-50"
          >
            + Add variable
          </button>}
        </div>
      </section>

      {appCtx && (
        <div className="rounded-md border border-gray-100">
          <button
            type="button"
            aria-expanded={inheritedOpen}
            onClick={() => setInheritedOpen((v) => !v)}
            className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-xs font-medium text-gray-600 hover:bg-gray-50"
          >
            <span className={`transition-transform ${inheritedOpen ? "rotate-90" : ""}`}>▸</span>
{'Inherited from the project'}
            <span className="font-normal text-gray-400">
              ({nVars} variable{nVars === 1 ? "" : "s"}, {nSecrets} secret
              {nSecrets === 1 ? "" : "s"}
              {nExcluded > 0 ? `, ${nExcluded} excluded` : ""}
              {curated ? ", custom selection" : ""})
            </span>
          </button>
          {inheritedOpen && (
            <div className="border-t border-gray-100 px-3 py-2">
              {useTable && <div className="mb-2 flex flex-wrap items-center gap-3">
                {service && <button type="button" aria-pressed={secretsOnly}
                  className="rounded-lg border border-slate-200 px-2 py-2 text-xs aria-pressed:bg-blue-50 aria-pressed:text-blue-700"
                  onClick={()=>setSecretsOnly(!secretsOnly)}>Secrets only</button>}
                <input ref={projectSearch} type="search" aria-label="Search project keys" placeholder="Search project keys" value={search} onChange={e=>setSearch(e.target.value)} className="min-w-0 flex-1 rounded-lg border border-slate-200 p-2 text-sm"/>
                {!curated && <button type="button" className="text-xs font-semibold text-blue-700" onClick={()=>setAdvanced(!advanced)}>{advanced?"Done":"Manage inheritance"}</button>}
              </div>}
              {curated && (
                <div className="mb-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
                  {'Excluding or renaming keys switches this service to an'}{" "}
                  <strong>explicit list</strong> — {'new project variables stop'}
                  flowing in automatically until everything is included again.
                </div>
              )}
              {showMappings && <p className="mb-2 text-xs text-gray-500">
                {'Uncheck a key to hide it from this service'}; rename to expose
                it under a different variable name.
              </p>}
              {loadingKeys ? (
                <p className="text-xs text-gray-400">Loading keys…</p>
              ) : rows.length === 0 ? (
                <p className="text-xs italic text-gray-400">
                  {'The project defines no variables or secrets yet.'}
                </p>
              ) : (
                <ul className="max-h-64 overflow-y-auto divide-y divide-gray-50 rounded-lg border border-gray-100">
                  {/* Master checkbox: indeterminate when only some keys are
                      included, so the mixed state is visible at a glance.
                      Deselect-all = the component inherits nothing. */}
                  {showMappings && !secretsOnly && !search.trim() && <li className="flex items-center gap-2 bg-gray-50/60 px-3 py-1.5">
                    <input
                      type="checkbox"
                      checked={rows.every((r) => included[r.key] !== false)}
                      ref={(el) => {
                        if (el) {
                          const some = rows.some((r) => included[r.key] !== false);
                          const all = rows.every((r) => included[r.key] !== false);
                          el.indeterminate = some && !all;
                        }
                      }}
                      onChange={(e) =>
                        setIncluded(
                          Object.fromEntries(rows.map((r) => [r.key, e.target.checked])),
                        )
                      }
                    />
                    <span className="text-xs font-medium text-gray-600">
                      {rows.every((r) => included[r.key] !== false)
                        ? "Deselect all"
                        : "Select all"}
                    </span>
                  </li>}
                  {!matching.length && <li className="p-3 text-sm">No matching project keys</li>}
                  {matching.map((r) => (
                    <li key={r.key} className="flex items-center gap-2 px-3 py-2">
                      {!showMappings && !r.isSecret && (literals.some(l=>l.name===r.key)
                        ? <span className="order-last text-xs text-blue-700">Overridden</span>
                        : <button type="button" className="order-last text-xs font-semibold text-blue-700" onClick={()=>addVariable(r.key,r.value)}>Override</button>)}
                      {showMappings && <input aria-label={`Include ${r.key}`}
                        type="checkbox"
                        checked={included[r.key] !== false}
                        onChange={(e) =>
                          setIncluded((cur) => ({ ...cur, [r.key]: e.target.checked }))
                        }
                      />}
                      <span className="min-w-0 flex-1 break-all font-mono text-xs text-gray-800">
                        {r.key}
                        {r.isSecret && (
                          <span className="ml-1.5 rounded bg-amber-50 px-1 py-0.5 text-[10px] font-medium text-amber-600">
                            secret
                          </span>
                        )}
                        {!r.isSecret && r.value !== undefined && (
                          <span className="ml-2 text-gray-400">= {r.value}</span>
                        )}
                      </span>
                      {showMappings && included[r.key] !== false && (
                        <input
                          className={`${inputCls} w-36`}
                          placeholder="expose as (optional)"
                          value={renames[r.key] ?? ""}
                          onChange={(e) =>
                            setRenames((cur) => ({ ...cur, [r.key]: e.target.value }))
                          }
                        />
                      )}
                    </li>
                  ))}
                </ul>
              )}
              {staleMappings.length > 0 && (
                <p className="mt-2 text-xs text-amber-700">
                  {staleMappings.length} stored mapping(s) reference keys the {'project'}
                  no longer defines (
                  {staleMappings.map((m) => m.fromConfig || m.fromSecret).join(", ")}
                  ) — kept as-is; remove them by re-including everything.
                </p>
              )}
            </div>
          )}
        </div>
      )}

      {!service && <div className="flex justify-end">
        <button
          onClick={handleSave}
          disabled={saving || !env || (useTable && invalid)}
          title={env ? undefined : "Select an environment first"}
          className="rounded-md bg-gray-900 px-3 py-1.5 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
        >
          {saving ? "Saving…" : saveLabel}
        </button>
      </div>}
    </div>
  );
}

export default ComponentEnvPanel;
