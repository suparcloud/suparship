import { useRef, useState } from "react";
import { useAuth } from "../lib/AuthContext";
import { api } from "../lib/api";

type Plan = {
  review: string;
  state: { owner: string };
  inventory: { services: { name: string }[]; environments: { name: string }[] };
  layout: {
    target?: string;
    standalone: boolean;
    native: boolean;
    workspace?: boolean;
    createdNative?: boolean;
    canUpgrade?: boolean;
    isolated?: boolean;
    dedicated?: boolean;
    delivery?: string;
    deliveryPending?: boolean;
    deliveryReverse?: boolean;
    paused?: boolean;
    branches: string[];
    values: number;
  };
  blockers: string[];
};

export function MigrateProject({
  scope,
  name,
}: {
  scope: string;
  name: string;
}) {
  const { user } = useAuth();
  const dialog = useRef<HTMLDialogElement>(null);
  const [target, setTarget] = useState(name);
  const [plan, setPlan] = useState<Plan>();
  const reserved = plan?.layout.target === scope || plan?.layout.target === "default";
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState("");
  if (user?.role !== "org_admin") return null;
  const url = `/org/migrations/${encodeURIComponent(scope)}/${encodeURIComponent(name)}`;
  async function run(
    action:
      | "plan"
      | "migrate"
      | "rollback"
      | "combine"
      | "delivery"
      | "dedicate"
      | "restoreIdentity",
    requested?: string,
  ) {
    setBusy(true);
    setError("");
    setResult("");
    try {
      if (action === "plan") {
        setPlan(undefined);
        if (!dialog.current?.open) {
          dialog.current?.showModal();
          setTarget(name);
        }
        const next = await api.post<Plan>(url, { action, target: requested });
        setPlan(next);
        setTarget(next.layout.target ?? name);
      } else {
        await api.post(url, {
          action,
          review: plan?.review,
          target: plan?.layout.target,
        });
        setPlan(undefined);
        setResult(
          action === "delivery" ? "Dedicated Kargo delivery verified." : action === "dedicate"
            ? "Dedicated AppProject activated."
            : action === "restoreIdentity"
              ? "Original Argo CD identity restored."
              : action === "combine"
                ? "Shared Applications restored. Service editing remains active."
                : action === "migrate"
                  ? "Project migrated. Service configuration is active."
                  : "Original configuration owner restored.",
        );
      }
    } catch (e) {
      setPlan(undefined);
      setError(e instanceof Error ? e.message : "Review the migration again.");
    } finally {
      setBusy(false);
    }
  }
  const migrated =
    plan?.state.owner === "services" &&
    plan.layout.native &&
    !plan.layout.canUpgrade;
  const secondary =
    "rounded-lg border border-gray-300 px-3 py-2 text-sm font-medium hover:bg-gray-50 disabled:opacity-50";
  return (
    <>
      <button
        type="button"
        className={secondary}
        disabled={busy}
        onClick={() => run("plan")}
      >
        Migrate to project
      </button>
      <dialog
        ref={dialog}
        aria-label="Project migration"
        onCancel={(e) => {
          if (busy) e.preventDefault();
        }}
        className="fixed inset-0 m-auto w-[min(32rem,95vw)] rounded-2xl p-6 text-sm text-gray-700 shadow-xl backdrop:bg-slate-900/40"
      >
        <h2 className="mb-4 text-xl font-semibold text-gray-900">
          Project migration · {name}
        </h2>
        {!result && (
          <div className="mb-4">
            <label className="block font-medium">
              Target project name
              <input
                className="mt-1 block w-full rounded-lg border border-gray-300 px-3 py-2 disabled:bg-gray-50"
                disabled={
                  busy ||
                  (!!plan &&
                    (plan.layout.native || plan.state.owner !== "classic"))
                }
                value={target}
                maxLength={63}
                onChange={(e) => {
                  setTarget(e.target.value);
                  setPlan(undefined);
                  setError("");
                }}
              />
            </label>
            <p className="mt-1 text-xs text-gray-500">
              Use lowercase letters, numbers and internal hyphens. The original
              application keeps its name.
            </p>
          </div>
        )}
        {busy && <p role="status">Checking application and GitOps branches…</p>}
        {error && (
          <div role="alert" className="rounded-xl border border-amber-200 bg-amber-50 p-4 text-amber-950">
            <strong>Migration needs attention</strong>
            <p className="mt-1 break-words">{error}</p>
            <button type="button" className="mt-3 font-medium underline"
              onClick={() => dialog.current?.querySelector("input")?.select()}>
              Edit target name
            </button>
          </div>
        )}
        {result && <p role="status">{result}</p>}
        {plan && (
          <div className="space-y-3">
            <p>
              Current owner ·{" "}
              {plan.state.owner === "staged"
                ? "Writes paused"
                : plan.state.owner}
            </p>
            <p>
              Services · {plan.inventory.services.map((s) => s.name).join(", ")}
            </p>
            <p>
              Environments ·{" "}
              {plan.inventory.environments.map((e) => e.name).join(", ")}
            </p>
            <p>
              {plan.layout.dedicated
                ? "Restoring the original identity keeps service values in place."
                : `${plan.layout.values} values files on the primary branch.`} Affected
              branches · {plan.layout.branches.join(", ")}
            </p>
            {plan.layout.workspace && !plan.layout.native ? (
              <div className="space-y-2 rounded-xl border border-blue-100 bg-blue-50 p-4">
                <strong>Move to the services layout</strong>
                <div className="text-xs">Current folder</div>
                <code className="block break-all">{scope}/{name}/components/</code>
                <div className="text-xs">New folder</div>
                <code className="block break-all font-semibold text-blue-800">{plan.layout.target ?? name}/services/</code>
              </div>
            ) : <p className="break-all rounded-lg bg-gray-50 p-3 font-mono text-xs">
              {!plan.layout.createdNative && <>{scope}/{name}/
              {plan.layout.standalone ? "values.yaml" : "components/"} ⇄{" "}</>}
              {plan.layout.target ?? name}
              /services/{plan.layout.standalone && name + "/values.yaml"}
            </p>}
            {!plan.layout.native && plan.layout.workspace && <p>Move service values and update Kargo and Argo CD references. Existing Applications keep their identities.</p>}
            {!plan.layout.native && !plan.layout.workspace && !plan.layout.standalone && (
              <p>
                Stateless services will get separate Argo CD Applications per
                cluster.
              </p>
            )}
            {plan.layout.delivery && (
              <p>
                Kargo project · kargo-{plan.layout.delivery}
                {plan.layout.deliveryPending ? " · Transfer paused. Resume to verify the current release." :
                 !reserved && plan.layout.delivery === scope ? " · Migration moves delivery to kargo-" + plan.layout.target + " and verifies the current release." :
                 plan.layout.dedicated ? " · Restoring the original identity also returns delivery to kargo-" + scope + "." : ""}
              </p>
            )}
            {plan.layout.paused && (
              <p role="alert">
                Argo CD sync is paused. Retry the interrupted transfer before
                making other changes.
              </p>
            )}
            {plan.layout.isolated && reserved && (
              <p>The target name is reserved. Services keep the original AppProject.</p>
            )}
            {plan.layout.isolated && !reserved && (
              <p>
                {plan.layout.dedicated ? "Active" : "Proposed"} AppProject ·{" "}
                {plan.layout.target}. Service
                Applications use {plan.layout.target}
                -&lt;cluster&gt;-&lt;service&gt;. Shared platform resources stay
                under {scope}.
              </p>
            )}
            {plan.layout.dedicated && (
              <p>
                Restore the original Argo CD identity before rolling back to
                the original configuration owner or restoring shared Applications.
              </p>
            )}
            {plan.layout.isolated && !plan.layout.workspace && !plan.layout.dedicated && (
              <p>
                Each service has its own Application per cluster. Restoring
                shared Applications groups stateless services again and keeps
                service configuration active.
              </p>
            )}
            {plan.layout.canUpgrade && (
              <p>
                Upgrade the existing project to one Argo CD Application per
                service and cluster. This keeps the current values paths.
              </p>
            )}
            <p>
              Migration transfers configuration ownership to services. Rollback returns the latest values to the original owner.
            </p>
            {plan.blockers.map((b, i) => (
              <p role="alert" className="text-amber-800" key={i}>
                {b}
              </p>
            ))}
          </div>
        )}
        <div className="mt-6 flex flex-wrap justify-end gap-2">
          <button
            type="button"
            className={secondary}
            disabled={busy}
            onClick={() => dialog.current?.close()}
          >
            Close
          </button>
          {plan?.layout.dedicated && !plan.layout.deliveryReverse && (plan.layout.delivery === scope || plan.layout.deliveryPending) && (
            <button type="button" className={secondary} disabled={busy || !!plan.blockers.length} onClick={() => run("delivery")}>
              {plan.layout.deliveryPending ? "Resume Kargo transfer" : "Move to dedicated Kargo project"}
            </button>
          )}
          {plan?.layout.isolated && !reserved && (!plan.layout.deliveryPending || plan.layout.deliveryReverse) && (
            <button
              type="button"
              className={secondary}
              disabled={busy || !!plan.blockers.length}
              onClick={() =>
                run(plan.layout.dedicated ? "restoreIdentity" : "dedicate")
              }
            >
              {plan.layout.dedicated
                ? "Restore original Argo CD identity"
                : "Use dedicated AppProject"}
            </button>
          )}
          {plan && !plan.layout.dedicated && plan.state.owner !== "classic" && (
            <button
              type="button"
              className={secondary}
              disabled={busy}
              onClick={() => run("rollback")}
            >
              Restore original configuration owner
            </button>
          )}
          {!plan && !result && !busy && (
            <button
              type="button"
              className={secondary}
              disabled={!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(target)}
              onClick={() => run("plan", target)}
            >
              {error ? "Retry review" : "Review migration"}
            </button>
          )}
          {plan?.layout.isolated &&
            !plan.layout.workspace &&
            !plan.layout.dedicated &&
            plan.state.owner !== "classic" && (
              <button
                type="button"
                className={secondary}
                disabled={busy || !!plan.blockers.length}
                onClick={() => run("combine")}
              >
                Restore shared Applications
              </button>
            )}
          {plan && !migrated && !plan.layout.deliveryPending && (
            <button
              type="button"
              className="rounded-lg bg-blue-600 px-4 py-2 font-semibold text-white disabled:opacity-50"
              disabled={busy || !!plan.blockers.length}
              onClick={() => run("migrate")}
            >
              {plan.layout.canUpgrade
                ? "Separate service Applications"
                : "Confirm migration"}
            </button>
          )}
        </div>
      </dialog>
    </>
  );
}
