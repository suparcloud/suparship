import { useEffect, useState } from "react";
import { api, ApiError } from "../lib/api";
import { reviewBase, reviewValues, type ReviewAvailability } from "../lib/changeReviews";
import type { ComponentDraftEntry } from "./ComponentDraftWorkspace";

export function ValuesReviewRequest({ project, app, drafts, busy, setBusy, onRequested }: {
  project: string; app: string; drafts: ComponentDraftEntry[]; busy: boolean;
  setBusy: (busy: boolean) => void; onRequested: (environment: string) => void;
}) {
  const [availability, setAvailability] = useState<ReviewAvailability | null>(null);
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  const [title, setTitle] = useState("");
  const [retry, setRetry] = useState(0);
  const draft = drafts.length === 1 ? drafts[0] : undefined;
  const scopes = Object.entries(draft?.scopes ?? {});
  const environment = scopes.length === 1 ? scopes[0]![0] : "";
  const change = scopes.length === 1 ? scopes[0]![1] : undefined;
  const component = draft?.appLevel ? "" : draft?.component ?? "";
  const base = reviewBase(project, app, environment);
  const link = `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}?tab=reviews&environment=${encodeURIComponent(environment)}`;
  let values: Record<string, unknown> = {};
  let unsupported = !draft || !change ? "Peer review supports one component and one environment at a time. Keep editing to narrow this draft, or save all changes directly." : "";
  if (!unsupported && change) {
    try { if (change.error) throw new Error("Fix invalid values before requesting review."); values = reviewValues(change.before, change.after); }
    catch (e) { unsupported = (e as Error).message; }
  }
  useEffect(() => {
    let cancelled = false;
    setAvailability(null); setReason(""); setError("");
    if (unsupported) return;
    api.get<ReviewAvailability>(base).then(next => {
      if (cancelled) return;
      setAvailability(next);
      if ((next.scope.component ?? "") !== component) setReason("Peer review is configured for a different component in this environment.");
      else if (!next.canEdit) setReason("You do not have permission to request a review.");
      else if (!next.identity.login) setReason("Link your GitHub account in Change reviews, then check availability again. Your draft stays here.");
      else if (next.requests.some(r => ["open", "preparing"].includes(r.state))) setReason("This environment already has an open request. Close it before creating another.");
    }).catch(e => {
      if (!cancelled) setReason(e instanceof ApiError && e.status === 404
        ? "Peer reviews are not enabled for this app and environment. Enable reviews in app settings after an administrator configures the organization integration. Direct save is still available."
        : e instanceof Error ? e.message : "Could not check review availability.");
    });
    return () => { cancelled = true; };
  }, [base, component, unsupported, retry]);

  async function submit() {
    if (!change || unsupported || reason || !availability) return;
    setBusy(true); setError("");
    try {
      await api.post(base, { title: title.trim(), values, valuesBefore: change.before, component });
      onRequested(environment);
    } catch (e) { setError(e instanceof Error ? e.message : "Could not create review. Your draft is retained."); }
    finally { setBusy(false); }
  }
  const blocked = unsupported || reason;
  return <section aria-label="Peer review option" className="my-4 rounded-lg border border-teal-200 bg-teal-50 p-4">
    <h3 className="font-semibold">Request peer review instead</h3>
    <p className="mt-1 text-sm text-gray-600">Create a GitOps PR from these edits. Active values stay unchanged until the PR is merged.</p>
    {blocked ? <p className="mt-2 text-sm text-amber-800">{blocked}</p>
      : !availability ? <p role="status" className="mt-2 text-sm">Checking review availability…</p>
      : <label className="mt-3 block text-sm">Review title<input className="mt-1 block w-full rounded border bg-white px-3 py-2" maxLength={200} value={title} onChange={e => setTitle(e.target.value)} placeholder={`Update ${draft?.component} in ${environment}`} disabled={busy} /></label>}
    {error && <p role="alert" className="mt-2 text-sm text-red-700">{error}</p>}
    <div className="mt-3 flex flex-wrap items-center gap-3">
      <button type="button" disabled={busy || !!blocked || !availability || !title.trim()} onClick={() => void submit()} className="rounded border border-teal-700 px-3 py-2 text-sm text-teal-900 disabled:opacity-50">Request peer review</button>
      {!unsupported && reason && <button type="button" disabled={busy} onClick={() => setRetry(n => n + 1)} className="text-sm underline">Check availability again</button>}
      {!unsupported && <a href={link} target="_blank" rel="noreferrer" className="text-sm underline">Open change reviews</a>}
      {!unsupported && <a href={`/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}?tab=settings#change-review-settings`} target="_blank" rel="noreferrer" className="text-sm underline">Configure change reviews</a>}
    </div>
  </section>;
}
