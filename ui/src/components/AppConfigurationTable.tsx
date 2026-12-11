import { useContext, useEffect, useRef, useState } from "react";
import { EditorVisibility } from "./EditorVisibility";
import { ComponentDrawer } from "./ComponentDrawer";
import { BulkConfigurationEditor } from "./BulkConfigurationEditor";
import { SecretValue } from "./SecretValue";
import type { EnvConfig } from "../lib/envconfig";
import type { SecretKeysResponse } from "../lib/secrets";
import { deepEqual } from "../lib/yamlDoc";

interface Props {
  scope: string;
  fetchConfig: () => Promise<EnvConfig>;
  saveConfig: (config: EnvConfig) => Promise<unknown>;
  fetchSecrets: () => Promise<SecretKeysResponse>;
  saveSecrets: (entries: Record<string, string>) => Promise<unknown>;
  deleteSecret: (key: string) => Promise<unknown>;
  reveal: (key: string) => Promise<{value: string}>;
  confirmSave?: () => boolean;
}
export function AppConfigurationTable(props: Props) {
  const visible = useContext(EditorVisibility);
  const api = useRef(props); api.current = props;
  const [config, setConfig] = useState<EnvConfig>({});
  const [secrets, setSecrets] = useState<SecretKeysResponse>({keys: [], secretName: ""});
  const [query, setQuery] = useState("");
  const [type, setType] = useState("all");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<{key: string; type: string; existing: boolean} | null>(null);
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState(false);
  const [bulk, setBulk] = useState(false);
  async function load() {
    setLoading(true); setError("");
    try {
      const [cfg, keys] = await Promise.all([api.current.fetchConfig(), api.current.fetchSecrets()]);
      setConfig(cfg); setSecrets(keys);
    } catch { setError("Unable to load configuration. Retry to continue."); }
    finally { setLoading(false); }
  }
  useEffect(() => { void load(); }, []);
  // Do not leave secret replacement text mounted in an inactive page.
  useEffect(() => { if (!visible && editing?.type === "secret") {setValue(""); setEditing(null); setReview(false);} }, [visible, editing?.type]);
  useEffect(() => { if (!visible) setBulk(false); }, [visible]);
  const rows = [
    ...Object.entries(config.vars ?? {}).map(([key, value]) => ({key, value, type:"variable"})),
    ...secrets.keys.map(({key}) => ({key, value:"", type:"secret"})),
  ].filter(row => row.key.toLowerCase().includes(query.toLowerCase()) && (type === "all" || type === row.type)).sort((a,b)=>a.key.localeCompare(b.key));
  function edit(key: string, kind: string, existing: boolean, val = "") {
    setEditing({key, type:kind, existing}); setValue(val); setReview(false); setError("");
  }
  async function save(remove = false) {
    if (!editing || busy) return;
    if (props.confirmSave && !props.confirmSave()) return;
    setBusy(true); setError("");
    try {
      if (editing.type === "secret") {
        if (remove) await props.deleteSecret(editing.key);
        else await props.saveSecrets({[editing.key]:value});
      } else {
        const latest = await props.fetchConfig();
        if (!deepEqual(latest.vars, config.vars) || !deepEqual(latest.secretRefs, config.secretRefs)) throw new Error("Variables changed since you opened this view. Close the editor and refresh before saving.");
        const vars = {...latest.vars};
        if (remove) delete vars[editing.key]; else vars[editing.key] = value;
        await props.saveConfig({...latest, vars});
      }
      setValue(""); setEditing(null); setReview(false); await load();
    } catch (e) {setError(e instanceof Error ? e.message : "Unable to save changes.");}
    finally {setBusy(false);}
  }
  return <section className="configuration-workspace">
    <div className="configuration-toolbar">
      <input aria-label="Search variables and secrets" placeholder="Search variables and secrets…" value={query} onChange={e=>setQuery(e.target.value)}/>
      <select aria-label="Configuration type" value={type} onChange={e=>setType(e.target.value)}>
        <option value="all">All types</option><option value="variable">Variables</option><option value="secret">Secrets</option>
      </select>
      <button onClick={()=>void load()} disabled={loading || busy || !!editing || bulk}>Refresh</button>
      <button className="configuration-primary" disabled={loading || busy || bulk} onClick={()=>edit("", "variable", false)}>+ Add variable or secret</button>
      <button disabled={loading || busy || !!editing || bulk} onClick={()=>setBulk(true)}>Bulk add</button>
    </div>
    {error && <p role="alert" className="p-4 text-sm text-red-700">{error}</p>}
    <div className="overflow-x-auto">
      <table className="configuration-table">
        <thead><tr><th>Key</th><th>Type</th><th>Value</th><th>Scope</th><th><span className="sr-only">Actions</span></th></tr></thead>
        <tbody>{rows.map(row=><tr key={row.type+row.key}>
          <td className="font-mono">{row.key}</td>
          <td><span className={row.type === "secret" ? "configuration-type secret" : "configuration-type"}>{row.type}</span></td>
          <td>{row.type === "secret" ? visible && secrets.canReveal ? <SecretValue name={row.key} reveal={()=>props.reveal(row.key)}/> : "••••••••" : <span className="font-mono break-all">{row.value}</span>}</td>
          <td>{props.scope}<span className="block text-xs text-gray-400">App override</span></td>
          <td><button aria-label={`Edit ${row.key}`} disabled={busy || bulk} onClick={()=>edit(row.key,row.type,true,row.value)}>Edit</button></td>
        </tr>)}</tbody>
      </table>
      {!rows.length && <p className="p-10 text-center text-sm text-gray-500">{loading ? "Loading configuration…" : query ? "No matching keys." : "No configuration in this scope. Add a variable or secret to get started."}</p>}
    </div>
    <div className="configuration-caption">{rows.length} keys · {props.scope} · Secret values are revealed only to project maintainers and above.</div>
    <ComponentDrawer context="Configuration" title="Bulk add variables or secrets" description="Paste multiple keys, review additions and replacements, then save the batch. Closing discards the draft." open={bulk} onClose={()=>{if (!busy) setBulk(false);}}>
      {bulk && <BulkConfigurationEditor {...props} config={config} secrets={secrets} onBusy={setBusy} onSaved={()=>{setBulk(false); void load();}} />}
    </ComponentDrawer>
    <ComponentDrawer context="Configuration" description="Review the key and scope before publishing. Closing discards this edit." open={!!editing} title={review ? "Review configuration change" : editing?.existing ? `Edit ${editing.key}` : "Add variable or secret"} onClose={()=>{setEditing(null);setValue("");setReview(false);}}>
      {editing && <div className="configuration-form">
        <p className="mb-5 text-sm text-gray-500">Applies to {props.scope}. Saving publishes this configuration.</p>
        <label>Type<select disabled={editing.existing || review || busy} value={editing.type} onChange={e=>setEditing({...editing,type:e.target.value})}><option value="variable">Variable</option><option value="secret">Secret</option></select></label>
        <label>Key<input disabled={editing.existing || review || busy} value={editing.key} onChange={e=>setEditing({...editing,key:e.target.value})}/></label>
        <label>{editing.type === "secret" ? "Replacement secret value" : "Value"}<input type={editing.type === "secret" ? "password" : "text"} disabled={review || busy} value={value} onChange={e=>setValue(e.target.value)} autoComplete="off"/></label>
        {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
        <div className="mt-6 flex flex-wrap gap-3">
          {review && <button onClick={()=>setReview(false)} disabled={busy}>Keep editing</button>}
          <button className="configuration-primary" disabled={busy || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(editing.key) || (!editing.existing && (editing.type === "secret" ? secrets.keys.some(k=>k.key===editing.key) : Object.prototype.hasOwnProperty.call(config.vars ?? {}, editing.key)))} onClick={()=>review ? void save() : setReview(true)}>{busy ? "Saving…" : review ? "Save change" : "Review change"}</button>
          {editing.existing && <button disabled={busy} onClick={()=>{if(window.confirm(`Delete ${editing.key} from ${props.scope}?`)) void save(true);}}>Delete key</button>}
        </div>
      </div>}
    </ComponentDrawer>
  </section>;
}
