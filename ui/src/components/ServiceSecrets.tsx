import { BulkConfigurationEditor } from "./BulkConfigurationEditor";
import {
  serviceSecretsPath,
  type ServiceSecretDrafts,
} from "../lib/serviceSecretDrafts";
import { useEffect, useState } from "react";
import { api } from "../lib/api";
import type { SecretKeysResponse } from "../lib/secrets";

type Entry = { name: string; value: string; secret: boolean };
const field =
  "min-w-0 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm";
const action =
  "rounded-lg bg-blue-600 px-3 py-2 text-sm font-semibold text-white disabled:opacity-50";
const link = "text-xs font-semibold text-blue-700";

export function ServiceSecrets({
  project,
  appName,
  service,
  env,
  onVariables,
  onReference,
  plainNames,
  draft,
}: {
  project: string;
  appName: string;
  service: string;
  env: string;
  onVariables: (rows: Entry[]) => void;
  onReference: () => void;
  plainNames: string[];
  draft?: ServiceSecretDrafts;
}) {
  const base = serviceSecretsPath(project, appName, service);
  const local = "env/" + encodeURIComponent(env);
  const [scope, setScope] = useState(local);
  const [loadedKeys, setKeys] = useState<{ name: string; scope: string }[]>([]);
  const keys = draft
    ? draft.items
        .filter(
          (i) =>
            i.service === service &&
            (i.scope === "global" || i.scope === local),
        )
        .flatMap((i) =>
          Object.keys(i.entries).map((name) => ({ name, scope: i.scope })),
        )
    : loadedKeys;
  const [revision, refresh] = useState(0);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState<string[]>([]);
  const [pending, setPending] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [mode, setMode] = useState<"idle" | "add" | "remove">("idle");
  const [key, setKey] = useState("");
  useEffect(() => {
    if (draft) {
      setLoading(false);
      return;
    }
    let active = true;
    setLoading(true);
    const scopes = [local, "global"];
    Promise.allSettled(
      scopes.map(async (s) =>
        ((await api.get<SecretKeysResponse>(base + s)).keys ?? []).map((k) => ({
          scope: s,
          name: k.key,
        })),
      ),
    )
      .then((results) => {
        if (active) {
          setKeys(
            results.flatMap((result) =>
              result.status === "fulfilled" ? result.value : [],
            ),
          );
          setFailed(scopes.filter((_, i) => results[i]?.status === "rejected"));
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [base, local, revision, !!draft]);
  function reset() {
    setMode("idle");
    setMessage("");
    setKey("");
    setScope(local);
  }
  async function save(rows: Entry[], sync = false) {
    const plain = rows.filter((r) => !r.secret);
    const entries = Object.fromEntries(
      rows.filter((r) => r.secret).map((r) => [r.name, r.value]),
    );
    setBusy(true);
    try {
      let result = { publishPending: false };
      if (draft) {
        draft.stage(
          service,
          scope,
          entries,
          mode === "remove" ? key : undefined,
        );
      } else if (sync) result = await api.post(base + "sync");
      else if (mode === "remove")
        result = await api.del(base + scope + "/" + encodeURIComponent(key));
      else if (Object.keys(entries).length)
        result = await api.post(base + scope, { entries });
      if (plain.length) onVariables(plain);
      reset();
      setPending(result.publishPending);
      if (!draft) refresh((n) => n + 1);
      if (!result.publishPending)
        setMessage(
          sync
            ? "References published."
            : plain.length
              ? draft
                ? "Variables staged for this service."
                : "Review changes to publish plain variables."
              : draft
                ? "Secret draft updated."
                : mode === "remove"
                  ? "Secret removed."
                  : "Secrets saved.",
        );
    } finally {
      setBusy(false);
    }
  }
  function confirmVault(sync = false) {
    void save([], sync).catch(() =>
      setMessage(
        "Could not confirm the operation. Check your access and retry.",
      ),
    );
  }
  const label = (s: string) =>
    s === "global" ? "All stable environments" : env;
  return (
    <fieldset
      disabled={busy}
      data-service-secrets
      className="min-w-0 space-y-3 text-sm"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">
          Variables · {plainNames.length}{" "}
          <span className="mx-2 text-slate-300">|</span>{" "}
          {draft ? "Pending secrets" : "Secrets"} · {keys.length}
        </h3>
        {!draft && mode === "idle" && (
          <button type="button" className={link} onClick={onReference}>
            Reference project secret
          </button>
        )}
      </div>
      {mode === "idle" && (
        <button
          type="button"
          className={action}
          disabled={loading || pending || !service}
          onClick={() => {
            reset();
            setMode("add");
          }}
        >
          + Add variables or secrets
        </button>
      )}
      {failed.length > 0 && (
        <p role="alert">
          Could not load secret names for {failed.map(label).join(", ")}.{" "}
          <button
            type="button"
            className={link}
            onClick={() => refresh((n) => n + 1)}
          >
            Retry
          </button>
        </p>
      )}
      {pending && (
        <p role="alert">
          Vault updated. References still need to be published.{" "}
          <button
            type="button"
            className={link}
            onClick={() => confirmVault(true)}
          >
            Retry publication
          </button>
        </p>
      )}
      {mode === "add" && (
        <div className="configuration-workspace service-bulk p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <strong>Add variables or secrets</strong>
            <select
              aria-label="Apply to"
              className={field}
              disabled={!!key}
              value={scope}
              onChange={(e) => setScope(e.target.value)}
            >
              <option value={local}>{env} only</option>
              <option value="global" disabled={failed.includes("global")}>
                All stable environments · secrets only
              </option>
            </select>
          </div>
          <BulkConfigurationEditor
            scope={label(scope)}
            config={{
              vars: Object.fromEntries(plainNames.map((n) => [n, ""])),
            }}
            secrets={{
              keys: keys.map((k) => ({ key: k.name })),
              secretName: "",
            }}
            service={{
              initialKey: key,
              global: scope === "global",
              allowSecrets: !failed.includes(scope),
              stage: !!draft,
              cancel: reset,
              apply: (rows) =>
                save(
                  rows.map((r) => ({
                    name: r.key,
                    value: r.value,
                    secret: r.secret,
                  })),
                ),
            }}
          />
          <p className="mt-3 text-xs text-slate-500">
            {draft
              ? "Secrets go to the vault after the service is saved."
              : "Secrets go directly to the vault. Plain variables enter the configuration draft."}
          </p>
        </div>
      )}
      {mode === "remove" && (
        <div className="space-y-3 rounded-lg bg-slate-50 p-3">
          <p>
            Remove <code>{key}</code> from {service} · {label(scope)}? An
            inherited value may take effect.
          </p>
          <button type="button" className="mr-3" onClick={reset}>
            Cancel
          </button>
          <button
            type="button"
            className={action}
            onClick={() => confirmVault()}
          >
            Confirm removal
          </button>
        </div>
      )}
      {message && (
        <p role="status" className="text-xs">
          {message}
        </p>
      )}
      {!!keys.length && (
        <div className="max-h-52 divide-y divide-slate-200 overflow-auto rounded-xl border border-slate-200">
          {keys.map((k) => (
            <div
              key={k.scope + ":" + k.name}
              className="flex flex-wrap items-center gap-3 px-3 py-2 text-xs"
            >
              <code className="flex-1 break-all">{k.name}</code>
              <span className="text-slate-500">••••••••</span>
              <span className="rounded bg-slate-100 px-2 py-1">
                {label(k.scope)}
              </span>
              {mode === "idle" && !pending && (
                <>
                  {["Replace", "Remove"].map((a) => (
                    <button
                      type="button"
                      key={a}
                      className={link}
                      onClick={() => {
                        reset();
                        setScope(k.scope);
                        setKey(k.name);
                        setMode(a === "Remove" ? "remove" : "add");
                      }}
                    >
                      {a}
                    </button>
                  ))}
                </>
              )}
            </div>
          ))}
        </div>
      )}
    </fieldset>
  );
}
