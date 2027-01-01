import { useContext, useEffect, useRef, useState } from "react";
import { EditorVisibility } from "./EditorVisibility";
import { ComponentDrawer } from "./ComponentDrawer";
import { BulkConfigurationEditor } from "./BulkConfigurationEditor";
import { SecretValue } from "./SecretValue";
import type { EnvConfig } from "../lib/envconfig";
import type { SecretKeysResponse } from "../lib/secrets";
import { deepEqual } from "../lib/yamlDoc";

import "./ConfigurationTable.css";
export interface ConfigurationLayer {
  scope: string;
  fetchConfig: () => Promise<EnvConfig>;
  fetchSecrets: () => Promise<SecretKeysResponse>;
}
type Row = {
  key: string;
  value: string;
  type: "variable" | "secret";
  source: string;
  inherited: boolean;
  parent?: string;
};
interface Props {
  parents?: ConfigurationLayer[];
  fallback?: (variables: boolean, secrets: boolean) => React.ReactNode;
  onEditorChange?: (open: boolean) => void;
  variablesOnly?: boolean;
  scope: string;
  fetchConfig: () => Promise<EnvConfig>;
  saveConfig: (config: EnvConfig) => Promise<unknown>;
  fetchSecrets: () => Promise<SecretKeysResponse>;
  saveSecrets: (entries: Record<string, string>) => Promise<unknown>;
  deleteSecret: (key: string) => Promise<unknown>;
  reveal?: (key: string) => Promise<{ value: string }>;
  confirmSave?: () => boolean;
}
export function AppConfigurationTable(props: Props) {
  const visible = useContext(EditorVisibility);
  const api = useRef(props);
  api.current = props;
  const [config, setConfig] = useState<EnvConfig>({});
  const [secrets, setSecrets] = useState<SecretKeysResponse>({
    keys: [],
    secretName: "",
  });
  const [inherited, setInherited] = useState<Row[]>([]);
  const [warning, setWarning] = useState("");
  const [available, setAvailable] = useState<[boolean, boolean]>([
    false,
    false,
  ]);
  const [loaded, setLoaded] = useState(false);
  const [localOnly, setLocalOnly] = useState(false);
  const generation = useRef(0);
  const [query, setQuery] = useState("");
  const [type, setType] = useState("all");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<{
    key: string;
    type: string;
    inherited: boolean;
    parent?: string;
  } | null>(null);
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState(false);
  const [bulk, setBulk] = useState(false);
  const editorOpen = bulk || !!editing || busy;
  const { onEditorChange } = props;
  useEffect(() => {
    onEditorChange?.(editorOpen);
    return () => onEditorChange?.(false);
  }, [editorOpen, onEditorChange]);
  async function load() {
    const token = ++generation.current;
    setLoading(true);
    setLoaded(false);
    setError("");
    setWarning("");
    const layers = [...(api.current.parents ?? []), api.current];
    const results = await Promise.all(
      layers.map((layer) =>
        Promise.allSettled([
          layer.fetchConfig(),
          props.variablesOnly
            ? Promise.resolve({ keys: [], secretName: "" })
            : layer.fetchSecrets(),
        ]),
      ),
    );
    if (token !== generation.current) return;
    const local = results.pop()!;
    setAvailable([
      local[0].status === "fulfilled",
      local[1].status === "fulfilled",
    ]);
    if (local[0].status === "rejected" || local[1].status === "rejected") {
      setError(
        (local[0].status === "rejected" ? "Unable to load variables. " : "") +
          (local[1].status === "rejected" ? "Unable to load secrets. " : "") +
          "Refresh to retry.",
      );
      setLoading(false);
      return;
    }
    const rows: Row[] = [];
    const missing: string[] = [];
    results.forEach(([cfg, keys], index) => {
      const source = layers[index]!.scope;
      if (cfg.status === "rejected" || keys.status === "rejected")
        missing.push(source);
      if (cfg.status === "fulfilled")
        for (const [key, value] of Object.entries(cfg.value.vars ?? {}))
          rows.push({ key, value, type: "variable", source, inherited: true });
      if (keys.status === "fulfilled" && !props.variablesOnly)
        for (const { key } of keys.value.keys ?? [])
          rows.push({
            key,
            value: "",
            type: "secret",
            source,
            inherited: true,
          });
    });
    if (missing.length)
      setWarning(
        "Inheritance unavailable for " +
          missing.join(", ") +
          ". Showing local entries only.",
      );
    setInherited(missing.length ? [] : rows);
    setConfig(local[0].value);
    setSecrets({ ...local[1].value, keys: local[1].value.keys ?? [] });
    setLoaded(true);
    setLoading(false);
  }
  useEffect(() => {
    void load();
    return () => {
      generation.current++;
    };
  }, []);
  // Do not leave secret replacement text mounted in an inactive page.
  useEffect(() => {
    if (!visible && editing?.type === "secret") {
      setValue("");
      setEditing(null);
      setReview(false);
    }
  }, [visible, editing?.type]);
  useEffect(() => {
    if (!visible) setBulk(false);
  }, [visible]);
  const effective = new Map<string, Row>();
  for (const row of inherited) effective.set(row.type + row.key, row);
  function local(key: string, value: string, type: Row["type"]) {
    const parent = effective.get(type + key)?.source;
    effective.set(type + key, {
      key,
      value,
      type,
      source: props.scope,
      inherited: false,
      parent,
    });
  }
  for (const [key, value] of Object.entries(config.vars ?? {}))
    local(key, value, "variable");
  for (const { key } of secrets.keys) local(key, "", "secret");
  const rows = loaded
    ? [...effective.values()]
        .filter(
          (row) =>
            (!localOnly || !row.inherited) &&
            row.key.toLowerCase().includes(query.toLowerCase()) &&
            (type === "all" || type === row.type),
        )
        .sort((a, b) => a.key.localeCompare(b.key))
    : [];
  function edit(row: Row) {
    if (
      row.inherited &&
      (effective.get(
        (row.type === "variable" ? "secret" : "variable") + row.key,
      ) ||
        config.secretRefs?.some((ref) => ref.envKey === row.key))
    ) {
      setError("Resolve the conflicting key type before overriding.");
      return;
    }
    setEditing({ ...row });
    setValue(row.value);
    setReview(false);
    setError("");
  }
  async function save(remove = false) {
    if (!editing || busy || (remove && editing.inherited)) return;
    if (props.confirmSave && !props.confirmSave()) return;
    setBusy(true);
    setError("");
    try {
      if (editing.type === "secret") {
        if (props.parents) {
          const latest = await props.fetchSecrets();
          if (
            (latest.keys ?? []).some((k) => k.key === editing.key) ===
            editing.inherited
          )
            throw new Error(
              "Secret keys changed. Close and refresh before saving.",
            );
        }
        if (remove) await props.deleteSecret(editing.key);
        else await props.saveSecrets({ [editing.key]: value });
      } else {
        const latest = await props.fetchConfig();
        if (
          !deepEqual(latest.vars, config.vars) ||
          !deepEqual(latest.secretRefs, config.secretRefs)
        )
          throw new Error(
            "Variables changed since you opened this view. Close the editor and refresh before saving.",
          );
        const vars = { ...latest.vars };
        if (remove) delete vars[editing.key];
        else vars[editing.key] = value;
        await props.saveConfig({ ...latest, vars });
      }
      setValue("");
      setEditing(null);
      setReview(false);
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Unable to save changes.");
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="configuration-workspace">
      <div className="configuration-toolbar">
        <input
          aria-label="Search variables and secrets"
          placeholder="Search variables and secrets…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <select
          aria-label="Configuration type"
          value={type}
          onChange={(e) => setType(e.target.value)}
        >
          <option value="all">All types</option>
          <option value="variable">Variables</option>
          <option value="secret">Secrets</option>
        </select>
        {props.parents?.length ? (
          <button
            aria-pressed={localOnly}
            onClick={() => setLocalOnly(!localOnly)}
          >
            {localOnly ? "Show inherited" : "Local only"}
          </button>
        ) : null}
        <button
          onClick={() => void load()}
          disabled={loading || busy || !!editing || bulk}
        >
          Refresh
        </button>
        <button
          className="configuration-primary"
          disabled={!loaded || busy || !!editing || bulk}
          onClick={() => setBulk(true)}
        >
          {props.variablesOnly
            ? "+ Add variables"
            : "+ Add variables or secrets"}
        </button>
      </div>
      {warning && (
        <p role="alert" className="p-4 text-sm text-amber-800">
          {warning}
        </p>
      )}
      {error && !editing && (
        <p role="alert" className="p-4 text-sm text-red-700">
          {error}
        </p>
      )}
      {!loaded && !loading && props.fallback?.(...available)}
      <div className="overflow-x-auto">
        <table className="configuration-table">
          <thead>
            <tr>
              <th>Key</th>
              <th>Type</th>
              <th>Value</th>
              <th>Scope</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.type + row.key}>
                <td className="font-mono">{row.key}</td>
                <td>
                  <span
                    className={
                      row.type === "secret"
                        ? "configuration-type secret"
                        : "configuration-type"
                    }
                  >
                    {row.type}
                  </span>
                </td>
                <td>
                  {row.type === "secret" ? (
                    visible && secrets.canReveal && props.reveal ? (
                      <SecretValue
                        name={row.key}
                        reveal={() => props.reveal!(row.key)}
                      />
                    ) : (
                      "••••••••"
                    )
                  ) : (
                    <span className="font-mono break-all">{row.value}</span>
                  )}
                </td>
                <td>
                  {row.source}
                  <span className="block text-xs text-gray-500">
                    {!props.parents
                      ? "App override"
                      : row.inherited
                        ? "Inherited"
                        : row.parent
                          ? "Overrides " + row.parent
                          : "Local"}
                  </span>
                </td>
                <td>
                  <button
                    aria-label={`${row.inherited ? "Override" : "Edit"} ${row.key}`}
                    disabled={busy || bulk || !!editing}
                    onClick={() => edit(row)}
                  >
                    {row.inherited ? "Override" : "Edit"}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {!rows.length && !error && (
          <p className="p-10 text-center text-sm text-gray-500">
            {loading
              ? "Loading configuration…"
              : query || type !== "all" || localOnly
                ? "No matching keys."
                : "No configuration in this scope. Add a variable or secret to get started."}
          </p>
        )}
      </div>
      <div className="configuration-caption">
        {rows.length} keys · {props.scope}
        {props.parents
          ? props.variablesOnly
            ? ""
            : " · Shared secrets are write-only."
          : " · Secret values are revealed only to project maintainers and above."}
      </div>
      <ComponentDrawer
        context="Configuration"
        title={
          props.variablesOnly ? "Add variables" : "Add variables or secrets"
        }
        description="Enter keys and values or paste multiple entries, then save your changes. Closing discards the draft."
        open={bulk}
        onClose={() => {
          if (!busy) setBulk(false);
        }}
      >
        {bulk && (
          <BulkConfigurationEditor
            {...props}
            config={config}
            secrets={secrets}
            inherited={inherited}
            onBusy={setBusy}
            onSaved={() => {
              void load();
            }}
          />
        )}
      </ComponentDrawer>
      <ComponentDrawer
        context="Configuration"
        description="Review the key and scope before publishing. Closing discards this edit."
        open={!!editing}
        title={
          review
            ? "Review configuration change"
            : editing
              ? `${editing.inherited ? "Override" : "Edit"} ${editing.key}`
              : "Edit configuration"
        }
        onClose={() => {
          if (busy) return;
          setEditing(null);
          setValue("");
          setReview(false);
        }}
      >
        {editing && (
          <div className="configuration-form">
            <p className="mb-5 text-sm text-gray-500">
              Applies to {props.scope}. Saving publishes this configuration.
            </p>
            <label>
              Type
              <select disabled value={editing.type}>
                <option value="variable">Variable</option>
                <option value="secret">Secret</option>
              </select>
            </label>
            <label>
              Key
              <input disabled value={editing.key} />
            </label>
            <label>
              {editing.type === "secret" ? "Replacement secret value" : "Value"}
              <input
                type={editing.type === "secret" ? "password" : "text"}
                disabled={review || busy}
                value={value}
                onChange={(e) => setValue(e.target.value)}
                autoComplete="off"
              />
            </label>
            {error && (
              <p role="alert" className="text-sm text-red-700">
                {error}
              </p>
            )}
            <div className="mt-6 flex flex-wrap gap-3">
              {review && (
                <button onClick={() => setReview(false)} disabled={busy}>
                  Keep editing
                </button>
              )}
              <button
                className="configuration-primary"
                disabled={
                  busy ||
                  (!!props.parents && editing.type === "secret" && !value) ||
                  !/^[A-Za-z_][A-Za-z0-9_]*$/.test(editing.key)
                }
                onClick={() => (review ? void save() : setReview(true))}
              >
                {busy ? "Saving…" : review ? "Save change" : "Review change"}
              </button>
              {!editing.inherited && (
                <button
                  disabled={busy}
                  onClick={() => {
                    if (
                      window.confirm(
                        `Delete ${editing.key} from ${props.scope}?${editing.parent ? " This restores the value from " + editing.parent + "." : ""}`,
                      )
                    )
                      void save(true);
                  }}
                >
                  {editing.parent ? "Revert override" : "Delete key"}
                </button>
              )}
            </div>
          </div>
        )}
      </ComponentDrawer>
    </section>
  );
}
