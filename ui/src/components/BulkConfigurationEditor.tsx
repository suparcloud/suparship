import { useState } from "react";
import { parseBulkConfig, type BulkConfigEntry } from "../lib/bulkConfig";
import { deepEqual } from "../lib/yamlDoc";
import type { EnvConfig } from "../lib/envconfig";
import type { SecretKeysResponse } from "../lib/secrets";

interface Props {
  scope: string;
  config: EnvConfig;
  secrets: SecretKeysResponse;
  fetchConfig: () => Promise<EnvConfig>;
  fetchSecrets: () => Promise<SecretKeysResponse>;
  saveConfig: (config: EnvConfig) => Promise<unknown>;
  saveSecrets: (entries: Record<string, string>) => Promise<unknown>;
  confirmSave?: () => boolean;
  onBusy: (busy: boolean) => void;
  onSaved: () => void;
}

export function BulkConfigurationEditor(props: Props) {
  const [kind, setKind] = useState("variable");
  const [source, setSource] = useState("");
  const [entries, setEntries] = useState<BulkConfigEntry[] | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const secretKeys = new Set(props.secrets.keys.map(entry => entry.key));
  const exists = (key: string) => kind === "secret" ? secretKeys.has(key) : Object.prototype.hasOwnProperty.call(props.config.vars ?? {}, key);
  function review() {
    setError("");
    try {
      const parsed = parseBulkConfig(source);
      const conflict = parsed.find(({key}) => kind === "variable" ? secretKeys.has(key) || props.config.secretRefs?.some(ref => ref.envKey === key) : Object.prototype.hasOwnProperty.call(props.config.vars ?? {}, key));
      if (conflict) throw new Error(`${conflict.key} already exists as a ${kind === "variable" ? "secret" : "variable"}. Remove it from this batch or resolve the type conflict first.`);
      setEntries(parsed);
    } catch (err) { setError(err instanceof Error ? err.message : "Unable to parse entries."); }
  }
  async function save() {
    if (!entries || saving || (props.confirmSave && !props.confirmSave())) return;
    setSaving(true); props.onBusy(true); setError("");
    try {
      const [latest, keys] = await Promise.all([props.fetchConfig(), props.fetchSecrets()]);
      if (!deepEqual(latest.vars, props.config.vars) || !deepEqual(latest.secretRefs, props.config.secretRefs) || !deepEqual(keys.keys.map(k => k.key).sort(), props.secrets.keys.map(k => k.key).sort())) {
        throw new Error("Configuration changed since you opened this view. Close the editor and refresh before saving.");
      }
      const values = Object.fromEntries(entries.map(({key, value}) => [key, value]));
      if (kind === "secret") await props.saveSecrets(values);
      else await props.saveConfig({...latest, vars: {...latest.vars, ...values}});
      setSource(""); setEntries(null); props.onSaved();
    } catch (err) { setError(err instanceof Error ? err.message : "Unable to save this batch. Retry to continue."); }
    finally { setSaving(false); props.onBusy(false); }
  }
  return <div className="configuration-form">
    <p className="mb-5 text-sm text-gray-500">Applies to {props.scope}. Save the whole batch together. Keys not included here stay unchanged.</p>
    {!entries ? <>
      <label>Save entries as<select value={kind} disabled={saving} onChange={e => {setKind(e.target.value); setError("");}}><option value="variable">Variables</option><option value="secret">Secrets</option></select></label>
      <label>Paste KEY=value entries<textarea rows={12} className="w-full rounded-md border border-gray-300 p-3 font-mono text-sm" value={source} onChange={e => setSource(e.target.value)} autoComplete="off" autoCorrect="off" autoCapitalize="off" spellCheck={false} placeholder={'API_URL=https://example.com\nLOG_LEVEL=info'} /></label>
      <p className="text-xs text-gray-500">Paste a .env block: one key per line, with optional quotes, comments, or export prefixes. Quoted multiline values are supported. Values are literal; ${"{NAME}"} is not expanded. Up to 500 keys.</p>
      {kind === "secret" && <p className="text-xs text-gray-500">Pasted values are visible while editing and masked in review. Closing the drawer discards this draft.</p>}
      <button className="configuration-primary" disabled={!source.trim()} onClick={review}>Review batch</button>
    </> : <>
      <p className="font-medium">Review {entries.length} {kind === "secret" ? "secrets" : "variables"} for {props.scope}</p>
      <p className="text-sm text-gray-500">{entries.filter(e => !exists(e.key)).length} to add · {entries.filter(e => exists(e.key)).length} to replace. Saving replaces the listed existing values.</p>
      <div className="overflow-x-auto"><table className="configuration-table"><thead><tr><th>Key</th><th>Action</th><th>New value</th></tr></thead><tbody>
        {entries.map(({key, value}) => <tr key={key}><td className="font-mono">{key}</td><td>{exists(key) ? "Replace" : "Add"}</td><td className="whitespace-pre-wrap break-all font-mono">{kind === "secret" ? "••••••••" : value || "(empty)"}</td></tr>)}
      </tbody></table></div>
      <div className="mt-5 flex gap-3"><button disabled={saving} onClick={() => {setEntries(null); setError("");}}>Keep editing</button><button className="configuration-primary" disabled={saving} onClick={() => void save()}>{saving ? "Saving…" : `Save ${entries.length} ${kind}${entries.length === 1 ? "" : "s"}`}</button></div>
    </>}
    {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
  </div>;
}
