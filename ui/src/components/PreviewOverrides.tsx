import { useContext, useState } from "react";
import { parse, stringify } from "yaml";
import { ComponentDraftContext, previewSnapshot, savePreviewDefaults } from "./ComponentDraftWorkspace";
import { deepEqual } from "../lib/yamlDoc";
import type { AppDetail, PreviewOverride } from "../types";

const example = `albIngress:
  enabled: false
routes:
  - name: internal
    host: "((platform.routingHost))"
    gateway:
      create: false
      name: envoy-internal
      namespace: envoy-gateway-system
      sectionName: https
    tls:
      enabled: false`;

function mapping(raw: string, label: string) {
  const value = raw.trim() ? parse(raw, { maxAliasCount: 0 }) : {};
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error(label + " must be a YAML mapping.");
  return value;
}

export function readOverrides(form: HTMLFormElement, services: string[]) {
  const fields = new FormData(form);
  const overrides: Record<string, PreviewOverride> = {};
  for (const service of services) {
    const values = mapping(String(fields.get("values:"+service) ?? ""), service+" values");
    const vars = mapping(String(fields.get("vars:"+service) ?? ""), service+" variables");
    if (Object.values(vars).some(v => typeof v !== "string"))
      throw new Error(service+" variables must be strings. Quote numbers and booleans.");
    if (Object.keys(values).length || Object.keys(vars).length) overrides[service] = {values, vars};
  }
  return overrides;
}

function yaml(value?: object) {
  return value && Object.keys(value).length ? stringify(value) : "";
}

export function PreviewFields({service, saved, draft}: {service: string; saved?: PreviewOverride; draft?: {values:string; vars:string}}) {
  const field = "mt-1 block w-full rounded border border-slate-300 bg-white p-2 font-mono text-xs";
  return <fieldset className="min-w-0 space-y-2 text-sm">
    <legend className="font-medium">{service}</legend>
    <label className="block">Helm values (YAML)
      <textarea className={field} rows={6} name={"values:"+service} defaultValue={draft?.values ?? yaml(saved?.values)} spellCheck={false} placeholder="replicaCount: 1" />
    </label>
    <details>
      <summary className="cursor-pointer text-blue-700">HTTPRoute example for the web chart</summary>
      <pre className="overflow-auto p-2">{example}</pre>
      The shared Gateway terminates HTTPS. Check the cluster’s Gateway name and namespace. For public access only, use external and envoy-external. Lists replace inherited lists.
    </details>
    <label className="block">Environment variables (optional YAML)
      <textarea className={field} rows={3} name={"vars:"+service} defaultValue={draft?.vars ?? yaml(saved?.vars)} spellCheck={false} placeholder={'APP_DEBUG: "false"'} />
    </label>
    <p className="text-xs text-slate-600">Plain text only. Never paste secrets. Leave fields blank to inherit.</p>
  </fieldset>;
}

export function PreviewExceptions({services, saved}: {services:string[]; saved?: Record<string,PreviewOverride>}) {
  return <details className="w-full rounded border bg-white p-3 text-sm">
    <summary className="cursor-pointer font-medium">Overrides for this preview only</summary>
    <p className="my-2">These take priority over service preview defaults and persist on redeploy.</p>
    {services.map(service => <details key={service} className="border-t py-2">
      <summary className="cursor-pointer">{service}{saved?.[service] && " · overridden"}</summary>
      <PreviewFields service={service} saved={saved?.[service]} />
    </details>)}
  </details>;
}

export function ServicePreviewDefaults({app,service,baseEnv,reload}: {
  app:AppDetail; service:string; baseEnv:string; reload:()=>void;
}) {
  const workspace = useContext(ComponentDraftContext);
  const key = JSON.stringify(["preview",service,baseEnv]);
  const entry = workspace?.entries[key];
  const scope = baseEnv + " previews";
  const saved = previewSnapshot(app,service,baseEnv);
  const before = entry?.scopes[scope]?.before ?? saved;
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const [done,setDone]=useState(false);
  const [version,setVersion]=useState(0);

  function changed(form:HTMLFormElement) {
    setDone(false);
    setError("");
    const fields = new FormData(form);
    let after = {values:{},vars:{}};
    let problem = null;
    try {
      after = {...after,...readOverrides(form,[service])[service]};
    } catch (err) {
      problem = err instanceof Error ? err.message : "Invalid YAML";
    }
    if (!workspace) {setError(problem ?? "");return;}
    workspace.report(key, !problem && deepEqual(before,after) ? null : {
      component:service, appLevel:false,
      previewDraft:{
        patch:{service,baseEnv,override:after},
        values:String(fields.get("values:"+service) ?? ""),
        vars:String(fields.get("vars:"+service) ?? ""),
      },
      scopes:{[scope]:{before,after,error:problem}},
      discard:()=>{workspace.report(key,null);setVersion(v=>v+1);setError("");},
      committed:()=>{setDone(true);setError("");},
    });
  }

  const problem = entry?.scopes[scope]?.error || error;
  return <details className="space-y-3 border-t pt-4">
    <summary className="cursor-pointer font-medium">Preview overrides · {baseEnv}{(Object.keys(saved.values).length || Object.keys(saved.vars).length) ? " · configured" : ""}</summary>
    <p>Applies to new and active previews based on {baseEnv}. Stable deployments stay unchanged.</p>
    <form className="space-y-3" onChange={e=>changed(e.currentTarget)} onSubmit={async e=>{
      e.preventDefault();
      e.stopPropagation();
      setBusy(true);setError("");setDone(false);
      try {
        const override={values:{},vars:{},...readOverrides(e.currentTarget,[service])[service]};
        await savePreviewDefaults(app,{service,baseEnv,override},before);
        workspace?.report(key,null);
        setDone(true);
        await reload();
      } catch(err) {setError(err instanceof Error?err.message:"Could not save preview overrides.")}
      finally {setBusy(false)}
    }}>
      <fieldset disabled={busy}>
        <PreviewFields key={version} service={service} saved={saved} draft={entry?.previewDraft}/>
      </fieldset>
      <button type="submit" className="cursor-pointer rounded-lg bg-blue-600 px-4 py-2 font-semibold text-white disabled:opacity-50" disabled={busy || !!entry?.scopes[scope]?.error}>{busy?"Saving…":"Save preview overrides"}</button>
      {problem && <p role="alert" className="text-red-700">{problem}</p>}
      {done && <p role="status">Preview overrides saved.</p>}
    </form>
  </details>;
}
