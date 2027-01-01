import { useEffect, useState } from "react";
import { readV2, writeV2 } from "../lib/api";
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
  environments: string[];
  projectID: string;
  service: string;
  owner: string;
  saved: Policy[];
  reload: () => Promise<void>;
};

export function PreviewStorage({
  environments,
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
  const [approved, setApproved] = useState(false);
  const [pending, setPending] = useState<{approvalID:string,canApprove:boolean}>();
  const [details, setDetails] = useState("");
  const endpoint = "/projects/" + encodeURIComponent(projectID) + "/preview-storage";
  const sourceEnv = mounts[0]?.sourceEnv;
  const mode = mounts[0]?.mode;
  useEffect(() => {
    if (!sourceEnv) return;
    let active = true;
    let timer: number | undefined;
    setDetails("Checking shared storage…");
    async function inspect() {
      const query = new URLSearchParams({service, sourceEnv: sourceEnv!, mode: mode ?? ""});
      try {
        const data = await readV2<{source:string,driver:string,capacity:string,namespace:string,claim:string,status:string,approvalID?:string,canApprove?:boolean,volume?:string,cluster?:string}>(endpoint+"?"+query);
        if (!active) return;
        setPending(data.approvalID ? {approvalID:data.approvalID,canApprove:!!data.canApprove} : undefined);
        setDetails([data.cluster,data.source,data.volume,data.driver,data.capacity,"ReadWriteMany",data.namespace+"/"+data.claim,data.status].filter(Boolean).join(" · "));
        if (!data.approvalID && data.status !== "Bound" && saved[0]?.claim === data.claim)
          timer = window.setTimeout(inspect, 5000);
      } catch (err) {
        if (active) setDetails(err instanceof Error ? err.message : "Storage discovery unavailable");
      }
    }
    void inspect();
    return () => { active = false; window.clearTimeout(timer); };
  }, [endpoint, service, sourceEnv, mode, saved, message]);
  function update(next: Policy[]) {
    setApproved(false);
    setPending(undefined);
    setMounts(next);
    setMessage("");
    setError("");
  }
  async function save() {
    setBusy(true);
    setError("");
    try {
      if (pending) {
        if (!pending.canApprove) return;
        await writeV2(endpoint+"/approve", "POST", {
          service, sourceEnv, mode, approvalID:pending.approvalID, approveWrites:approved,
        });
        setPending(undefined);
        setMessage("Source volume approved. Saving binding…");
      }
      await writeV2(
        endpoint,
        "POST",
        { service, mounts, ...(approved ? {approveWrites:true} : {}) },
      );
      setApproved(false);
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
        Existing leases keep their storage. Automatic bindings apply only to the selected source environment.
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
                  <label className="block">Binding
                    <select className={input} value={m.sourceEnv ?? ""}
                      onChange={e=>replace({mode:m.mode, sourceEnv:e.target.value || undefined})}>
                      <option value="">Existing preview claim</option>
                      {environments.map(env=><option key={env} value={env}>Provision via GitOps from {env}</option>)}
                    </select>
                  </label>
                  {m.sourceEnv ? <div className="space-y-2 break-all text-xs">
                    <p>{details}</p>
                    {pending && <p className="text-amber-800">
                      {pending.canApprove
                        ? "Approval grants "+owner+" persistent "+storageModes[m.mode].toLowerCase()+" access to this source volume. It remains approved if saving the binding fails."
                        : "Ask an organization administrator to approve this source volume in Settings."}
                    </p>}
                    <p>Saving creates a persistent binding to the same files. Wait for Bound before creating a preview.</p>
                    {m.mode==="shared-read-write" && <label className="flex items-center gap-2">
                      <input type="checkbox" required checked={approved} onChange={e=>setApproved(e.target.checked)} />
                      I approve preview writes to the source files in {m.sourceEnv}.
                    </label>}
                  </div> : <>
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
                  </p></>}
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
          {(sourceEnv || JSON.stringify(mounts) !== JSON.stringify(saved)) && (
            <button disabled={!!pending && !pending.canApprove} className="rounded-md bg-blue-700 px-3 py-2 font-medium text-white disabled:opacity-50">
              {busy ? "Saving…" : pending?.canApprove ? "Approve and save preview storage" : "Save preview storage"}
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
