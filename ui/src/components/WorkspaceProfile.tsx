import { useState } from "react";
import { api } from "../lib/api";
import type { OrgInfo } from "../types";

export function WorkspaceProfile({
  org,
  onSaved,
}: {
  org: OrgInfo;
  onSaved: (o: OrgInfo) => void;
}) {
  const [name, setName] = useState(org.displayName);
  const [domain, setDomain] = useState(org.baseDomain ?? "");
  const [busy, setBusy] = useState(false);
  const [message, report] = useState("");
  const changed =
    name.trim() !== org.displayName || domain.trim() !== (org.baseDomain ?? "");
  return (
    <form
      className="rounded-xl border border-slate-200 bg-white p-6 space-y-5"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!name.trim() || !changed || busy) return;
        setBusy(true);
        report("");
        try {
          const next = await api.put<OrgInfo>("/org/profile", {
            displayName: name.trim(),
            baseDomain: domain.trim(),
          });
          setName(next.displayName);
          setDomain(next.baseDomain ?? "");
          onSaved(next);
          window.dispatchEvent(
            new CustomEvent("org-profile-saved", { detail: next.displayName }),
          );
          report("Organization profile saved.");
        } catch (err) {
          report(
            err instanceof Error ? err.message : "Unable to save profile.",
          );
        } finally {
          setBusy(false);
        }
      }}
    >
      <h2 className="font-semibold text-lg">Organization Details</h2>
      <p className="text-sm text-slate-500">
        {org.displayName} · Organization name · {org.name}
      </p>
      <div className="grid gap-5 sm:grid-cols-2">
        <label>
          Display name
          <input
            className="mt-2 block w-full"
            required
            maxLength={100}
            disabled={busy}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              report("");
            }}
          />
        </label>
        <label>
          Base domain
          <input
            placeholder="example.com"
            className="mt-2 block w-full"
            maxLength={253}
            disabled={busy}
            value={domain}
            onChange={(e) => {
              setDomain(e.target.value);
              report("");
            }}
          />
          <span className="text-xs text-slate-500">
            Default for new environments. Existing domains stay unchanged.
          </span>
        </label>
      </div>
      {org.createdAt && (
        <p className="text-sm text-slate-500">
          Created {new Date(org.createdAt).toLocaleDateString()}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <button
          className="rounded-lg bg-blue-600 text-white px-4 py-2 disabled:opacity-50"
          disabled={busy || !changed || !name.trim()}
        >
          {busy ? "Saving…" : "Save details"}
        </button>
        <button
          type="button"
          disabled={
            busy ||
            (name === org.displayName && domain === (org.baseDomain ?? ""))
          }
          onClick={() => {
            setName(org.displayName);
            setDomain(org.baseDomain ?? "");
            report("");
          }}
        >
          Discard changes
        </button>
        <span role="status">{message}</span>
      </div>
    </form>
  );
}
