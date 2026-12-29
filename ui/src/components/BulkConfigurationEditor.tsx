import { useState, useEffect } from "react";
import { parseBulkConfig } from "../lib/bulkConfig";
import { deepEqual } from "../lib/yamlDoc";
import type { EnvConfig } from "../lib/envconfig";
import type { SecretKeysResponse } from "../lib/secrets";
import "./ConfigurationTable.css";
interface Common {
  inherited?: { key: string; type: string }[];
  variablesOnly?: boolean;
  scope: string;
  config: EnvConfig;
  secrets: SecretKeysResponse;
}
type Props = Common &
  (
    | {
        service: {
          initialKey: string;
          global: boolean;
          allowSecrets: boolean;
          stage: boolean;
          apply: (entries: Row[]) => Promise<void>;
          cancel: () => void;
        };
      }
    | {
        service?: never;
        fetchConfig: () => Promise<EnvConfig>;
        fetchSecrets: () => Promise<SecretKeysResponse>;
        saveConfig: (config: EnvConfig) => Promise<unknown>;
        saveSecrets: (entries: Record<string, string>) => Promise<unknown>;
        confirmSave?: () => boolean;
        onBusy: (busy: boolean) => void;
        onSaved: () => void;
      }
  );
interface Row {
  key: string;
  value: string;
  secret: boolean;
}
export function BulkConfigurationEditor(props: Props) {
  const [rows, setRows] = useState<Row[]>([
    {
      key: props.service?.initialKey ?? "",
      value: "",
      secret: !!(props.service?.initialKey || props.service?.global),
    },
  ]);
  const [paste, setPaste] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState(false);
  const global = props.service?.global;
  useEffect(() => {
    setReview(false);
    if (global) setRows((old) => old.map((r) => ({ ...r, secret: true })));
  }, [global]);
  const [notice, setNotice] = useState("");
  const [baseline, setBaseline] = useState(props.config);
  const [knownSecrets, setKnownSecrets] = useState(
    props.secrets.keys.map((k) => k.key),
  );
  const active = rows.filter((r) => r.key || r.value);
  const existing = (r: Row) =>
    r.secret
      ? knownSecrets.includes(r.key)
      : Object.prototype.hasOwnProperty.call(baseline.vars ?? {}, r.key);
  function issue(r: Row) {
    if (props.service) {
      if (r.secret && !props.service.allowSecrets)
        return "Secret store unavailable";
      if (props.service.global && !r.secret)
        return "Only secrets can apply to all environments";
      if (r.secret && !r.value) return "Enter a secret value";
      if (r.key.length > 253) return "Key too long";
    }
    if (r.secret && props.variablesOnly)
      return "Select an environment to store secrets";
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(r.key)) return "Enter a valid key";
    if (
      props.inherited?.some(
        (parent) =>
          parent.key === r.key &&
          parent.type !== (r.secret ? "secret" : "variable"),
      )
    )
      return "Conflicts with an inherited key of another type";
    if (active.filter((x) => x.key === r.key).length > 1)
      return "Duplicate key";
    if (
      r.secret
        ? Object.prototype.hasOwnProperty.call(baseline.vars ?? {}, r.key)
        : knownSecrets.includes(r.key) ||
          baseline.secretRefs?.some((x) => x.envKey === r.key)
    )
      return "Already stored as the other type";
    return "";
  }
  function importText(text: string) {
    try {
      const source = text.includes("\t")
        ? text
            .split(/\r?\n/)
            .filter(Boolean)
            .map((line) => {
              const i = line.indexOf("\t");
              if (i < 1) throw Error("Paste two columns: key and value.");
              return `${line.slice(0, i)}=${JSON.stringify(line.slice(i + 1))}`;
            })
            .join("\n")
        : text;
      const parsed = parseBulkConfig(source);
      setRows((old) => [
        ...old.filter((r) => r.key || r.value),
        ...parsed.map((r) => ({ ...r, secret: !!props.service })),
      ]);
      setPaste("");
      setError("");
      setReview(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Unable to parse entries");
    }
  }
  function change(i: number, patch: Partial<Row>) {
    setRows((old) => old.map((r, j) => (j === i ? { ...r, ...patch } : r)));
    setReview(false);
  }
  async function save() {
    if (busy || !active.length || active.some(issue)) return;
    if (
      !review &&
      (!!props.service ||
        active.some(existing) ||
        active.some((r) => props.inherited?.some((p) => p.key === r.key)) ||
        /prod/i.test(props.scope))
    ) {
      setReview(true);
      return;
    }
    if (props.service) {
      setBusy(true);
      try {
        await props.service.apply(active);
      } catch {
        setError(
          "Could not confirm the vault update. Check your access and retry.",
        );
      } finally {
        setBusy(false);
      }
      return;
    }
    if (props.confirmSave && !props.confirmSave()) return;
    setBusy(true);
    props.onBusy(true);
    setError("");
    let remaining = [...active];
    let saved = 0;
    try {
      const [latest, keys] = await Promise.all([
        props.fetchConfig(),
        props.fetchSecrets(),
      ]);
      if (
        !deepEqual(latest.vars, baseline.vars) ||
        !deepEqual(latest.secretRefs, baseline.secretRefs) ||
        !deepEqual(
          (keys.keys ?? []).map((k) => k.key).sort(),
          [...knownSecrets].sort(),
        )
      )
        throw Error(
          "Configuration changed. Close this editor and refresh before saving.",
        );
      const variables = active.filter((r) => !r.secret),
        secrets = active.filter((r) => r.secret);
      if (variables.length) {
        const next = {
          ...latest,
          vars: {
            ...latest.vars,
            ...Object.fromEntries(variables.map((r) => [r.key, r.value])),
          },
        };
        await props.saveConfig(next);
        setBaseline(next);
        remaining = remaining.filter((r) => r.secret);
        saved += variables.length;
        setRows(remaining);
      }
      if (secrets.length) {
        await props.saveSecrets(
          Object.fromEntries(secrets.map((r) => [r.key, r.value])),
        );
        setKnownSecrets([
          ...new Set([...knownSecrets, ...secrets.map((r) => r.key)]),
        ]);
        saved += secrets.length;
      }
      setRows([{ key: "", value: "", secret: false }]);
      setReview(false);
      setNotice(
        `${saved} keys saved to ${props.scope}. Deployment may still be syncing.`,
      );
      props.onSaved();
    } catch (e) {
      if (saved) props.onSaved();
      setRows(remaining);
      setError(
        `${saved ? `${saved} keys saved. Only unsaved entries remain. ` : ""}${e instanceof Error ? e.message : "Save failed. Retry the remaining entries."}`,
      );
    } finally {
      setBusy(false);
      props.onBusy(false);
    }
  }
  return (
    <div className="configuration-form">
      {!props.service && (
        <p className="sticky top-0 bg-white p-3 font-semibold">
          Saving to {props.scope}
        </p>
      )}
      <p className="my-3 text-sm text-gray-500">
        Paste .env text or spreadsheet columns into a key field.
        {props.service
          ? " Pasted entries start as secrets."
          : props.variablesOnly
            ? " Only plain variables can be stored here."
            : " Mark sensitive values as secrets before saving."}
      </p>
      {notice && (
        <p role="status" className="text-emerald-700">
          {notice}
        </p>
      )}
      <fieldset disabled={busy}>
        <div className="overflow-x-auto">
          <table className="configuration-table">
            <thead>
              <tr>
                <th>Key</th>
                <th>Value</th>
                {!props.variablesOnly && <th>Secret</th>}
                <th />
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i}>
                  <td>
                    <input
                      readOnly={i === 0 && !!props.service?.initialKey}
                      autoFocus={!!props.service && i === 0}
                      placeholder="Key"
                      aria-label={`Key ${i + 1}`}
                      value={r.key}
                      onChange={(e) => change(i, { key: e.target.value })}
                      onPaste={(e) => {
                        const text = e.clipboardData.getData("text");
                        if (text.includes("=") || text.includes("\t")) {
                          e.preventDefault();
                          importText(text);
                        }
                      }}
                    />
                    {(r.key || r.value) && (
                      <small
                        className={issue(r) ? "text-red-700" : "text-gray-500"}
                      >
                        {issue(r) ||
                          (existing(r)
                            ? "Replace"
                            : props.inherited?.some((p) => p.key === r.key)
                              ? "Override"
                              : "New")}
                      </small>
                    )}
                  </td>
                  <td>
                    <input
                      placeholder="Value"
                      aria-label={`Value ${i + 1}`}
                      type={r.secret ? "password" : "text"}
                      autoComplete="off"
                      value={r.value}
                      onChange={(e) => change(i, { value: e.target.value })}
                    />
                  </td>
                  {!props.variablesOnly && (
                    <td>
                      <input
                        aria-label={`Secret ${i + 1}`}
                        type="checkbox"
                        disabled={
                          props.service?.global ||
                          (i === 0 && !!props.service?.initialKey)
                        }
                        checked={r.secret}
                        onChange={(e) =>
                          change(i, { secret: e.target.checked })
                        }
                      />
                    </td>
                  )}
                  <td>
                    <button
                      type="button"
                      aria-label={`Remove row ${i + 1}`}
                      onClick={() => {
                        setRows(rows.filter((_, j) => j !== i));
                        setReview(false);
                      }}
                    >
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="my-4 flex flex-wrap gap-3">
          <button
            type="button"
            onClick={() =>
              setRows([
                ...rows,
                { key: "", value: "", secret: !!props.service?.global },
              ])
            }
          >
            + Add
          </button>
          {!props.variablesOnly && (
            <button
              type="button"
              onClick={() => {
                setRows(rows.map((r) => ({ ...r, secret: true })));
                setReview(false);
              }}
            >
              Mark all as secrets
            </button>
          )}
        </div>
        <details>
          <summary>Paste .env text</summary>
          <textarea
            aria-label="Paste KEY=value entries"
            rows={6}
            className="w-full border p-3 font-mono"
            value={paste}
            onChange={(e) => setPaste(e.target.value)}
            spellCheck={false}
          />
          <button
            type="button"
            disabled={!paste.trim()}
            onClick={() => importText(paste)}
          >
            Add pasted entries
          </button>
        </details>
        {review && (
          <p className="my-4">
            Confirm {active.length} changes to {props.scope}, including{" "}
            {active.filter(existing).length} replacements. Unlisted keys stay
            unchanged.
          </p>
        )}
        {error && (
          <p role="alert" className="my-4 text-red-700">
            {error}
          </p>
        )}
        {props.service && (
          <button
            type="button"
            className="mr-2 mt-5"
            onClick={props.service.cancel}
          >
            Cancel
          </button>
        )}
        <button
          type="button"
          className="configuration-primary mt-5"
          disabled={busy || !active.length || active.some(issue)}
          onClick={() => void save()}
        >
          {busy
            ? "Saving…"
            : props.service
              ? !review
                ? "Review entries"
                : props.service.stage
                  ? "Stage entries"
                  : "Apply entries"
              : `${review ? "Confirm and save" : "Save"} ${active.length} changes to ${props.scope}`}
        </button>
      </fieldset>
    </div>
  );
}
