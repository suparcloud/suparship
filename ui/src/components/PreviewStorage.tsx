import { useState } from "react";
import { writeV2 } from "../lib/api";
import type { PreviewMount } from "../types";

export const storageModes = {
  empty: "Empty volume",
  "isolated-directory": "Isolated directory",
  "shared-read-only": "Shared read-only",
  "shared-read-write": "Shared read-write",
};

const input =
  "mt-1 block w-full rounded-md border border-slate-300 bg-white px-3 py-2";
type Policy = Omit<PreviewMount,"name"|"mountPath"|"resource">;

type Props = {
  projectID: string;
  service: string;
  owner: string;
  saved: Policy[];
  reload: () => Promise<void>;
};

export function PreviewStorage({
  projectID,
  service,
  owner,
  saved,
  reload,
}: Props) {
  const [mounts, setMounts] = useState(saved);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  function update(next: Policy[]) {
    setMounts(next);
    setMessage("");
    setError("");
  }
  async function save() {
    setBusy(true);
    setError("");
    try {
      await writeV2(
        "/projects/" + encodeURIComponent(projectID) + "/preview-storage",
        "POST",
        { service, mounts },
      );
      setMessage("Saved for new previews.");
      await reload();
    } catch (err) {
      setError(
        err instanceof Error ? err.message : "Could not save preview storage.",
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      className="space-y-3 border-t border-slate-200 pt-4 text-sm"
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <h3 className="font-semibold">Preview storage</h3>
      <p className="text-slate-600">
        All selected workloads that use {service} share one claim per preview.
        Existing leases keep their storage. This policy applies across base environments.
      </p>
      <fieldset disabled={busy} className="space-y-3">
        <label className="block">
          Storage strategy
          <select className={input} value={mounts[0]?.mode ?? ""}
            onChange={e=>{
              const mode=e.target.value as Policy["mode"] | "";
              const current=mounts[0];
              update(!mode ? [] : [mode.startsWith("shared")
                ? {mode,namespace:current?.namespace,claim:current?.claim}
                : {mode,storageClass:current?.storageClass,size:current?.size ?? "1Gi"}]);
            }}>
            <option value="">Disabled</option>
            {Object.entries(storageModes).map(([key,title])=><option key={key} value={key}>{title}</option>)}
          </select>
        </label>
        {!mounts.length && <p>Previews that require this claim will be blocked.</p>}
        {mounts.map((m) => {
          const replace = (next: Policy) => update([next]);
          const field = (
            label: string,
            key: Exclude<keyof Policy, "mode">,
            placeholder: string,
          ) => (
            <label>
              {label}
              <input
                className={input}
                required
                placeholder={placeholder}
                value={m[key] ?? ""}
                onChange={(e) => replace({ ...m, [key]: e.target.value })}
              />
            </label>
          );
          return (
            <fieldset
              className="space-y-3 rounded-lg border border-slate-200 p-4"
              key={m.mode}
            >
              {m.mode.startsWith("shared") ? (
                <>
                  <div className="grid gap-3 sm:grid-cols-2">
                    {field(
                      "Preview namespace",
                      "namespace",
                      "payments-previews",
                    )}
                    {field("Existing RWX claim", "claim", "uploads")}
                  </div>
                  <p className="break-words text-xs text-slate-600">
                    The bound claim must be approved for {owner}. Preview
                    cleanup leaves it intact.
                  </p>
                  {m.mode === "shared-read-write" && (
                    <p className="text-amber-800">
                      Every preview can change shared data. Only use a dedicated
                      test dataset approved for writes.
                    </p>
                  )}
                </>
              ) : (
                <>
                  <div className="grid gap-3 sm:grid-cols-2">
                    {field(
                      "Storage class",
                      "storageClass",
                      m.mode === "empty" ? "gp3" : "preview-efs",
                    )}
                    {field("Capacity", "size", "1Gi")}
                  </div>
                  <p className="text-xs text-slate-600">
                    {m.mode === "empty"
                      ? "A fresh ReadWriteOnce claim per preview. Consumers must run on one node. No data is copied."
                      : "A private directory per preview using EFS access points or NFS CSI."}{" "}
                    Requires a Delete reclaim policy.
                  </p>
                </>
              )}
            </fieldset>
          );
        })}
        <div className="flex flex-wrap items-center gap-3">
          {JSON.stringify(mounts) !== JSON.stringify(saved) && (
            <button className="rounded-md bg-blue-700 px-3 py-2 font-medium text-white">
              {busy ? "Saving…" : "Save preview storage"}
            </button>
          )}
          <span role="status">{message}</span>
        </div>
      </fieldset>
      {error && (
        <p className="text-red-700" role="alert">
          {error}
        </p>
      )}
    </form>
  );
}
