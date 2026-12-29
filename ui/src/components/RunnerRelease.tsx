import { useEffect, useState } from "react";
import { api, ApiError } from "../lib/api";
import type { AppDetail } from "../types";

type Image = {
  id: string;
  name: string;
  image: string;
  tag: string;
  digest: string;
};
type Stage = {
  environment: string;
  stage: string;
  ready: boolean;
  freight: string;
  revision: string;
  services: Image[];
  clusters: string[];
  message: string;
};
type Operation = { id: string; phase: string; message: string };
type Status = {
  enrolled: boolean;
  stages: Stage[];
  pending?: Plan;
  operation?: Operation;
};
type Plan = {
  id: string;
  environment: string;
  serviceId: string;
  tag: string;
  digest: string;
  rollback: boolean;
  base: string;
  revision: string;
  releaseId: string;
  expires?: string;
};

export function useRunner(app?: AppDetail) {
  const path = app
    ? "/projects/" +
      encodeURIComponent(app.project) +
      "/apps/" +
      encodeURIComponent(app.name) +
      "/runner"
    : "";
  const [result, set] = useState<{
    path: string;
    status?: Status;
    error?: string;
  }>();
  const [version, bump] = useState(0);
  useEffect(() => {
    if (!path) return;
    let live = true;
    api
      .get<Status>(path)
      .then((status) => {
        if (live) set({ path, status });
      })
      .catch((error) => {
        if (live)
          set(
            error instanceof ApiError && error.status === 404
              ? { path, status: { enrolled: false, stages: [] } }
              : { path, error: "Could not check release runner status." },
          );
      });
    return () => {
      live = false;
    };
  }, [path, version]);
  return {
    path,
    ...(result?.path === path ? result : {}),
    refresh: () => bump((v) => v + 1),
  };
}
const input =
  "w-full border border-slate-300 rounded-lg px-3 py-2 text-sm bg-white";
const button =
  "rounded-lg bg-blue-700 px-4 py-2 text-white disabled:opacity-50";
export function RunnerRelease({
  runner,
  environment,
  serviceId,
}: {
  runner: ReturnType<typeof useRunner>;
  environment?: string;
  serviceId?: string;
}) {
  const [target, choose] = useState(environment);
  const [selected, select] = useState(serviceId);
  const [tag, setTag] = useState("");
  const [digest, setDigest] = useState("");
  const [rollback, toggle] = useState(false);
  const [plan, review] = useState<Plan>();
  const [busy, lock] = useState(false);
  const [error, fail] = useState("");
  const [submitted, record] = useState<Operation>();
  const { path, status } = runner;
  const stages = status?.stages ?? [];
  const pending = status?.pending;
  const pendingService = stages
    .find((s) => s.environment === pending?.environment)
    ?.services.find((s) => s.id === pending?.serviceId);
  const stage = stages.find((s) => s.environment === target) ?? stages[0];
  const source = stages.find((s) => s.environment === "staging") ?? stages[0];
  const production = stage !== source;
  const services = (stage?.services ?? []).filter(
    (s) => !serviceId || serviceId === s.id,
  );
  const service = services.find((s) => s.id === selected) ?? services[0];
  const upstream = source?.services?.find((s) => s.id === service?.id);
  const imageTag = production ? upstream?.tag : tag.trim();
  const hash = production ? upstream?.digest : digest.trim();
  const operation =
    status?.operation?.id === submitted?.id
      ? status?.operation
      : (submitted ?? status?.operation);
  useEffect(() => {
    if (!operation || plan || busy) return;
    if (["Failed", "Errored", "Aborted", "Expired"].includes(operation.phase))
      return;
    if (operation.phase === "Succeeded" && status?.stages.every((s) => s.ready))
      return;
    const timer = window.setTimeout(runner.refresh, 10000);
    return () => window.clearTimeout(timer);
  }, [operation, plan, busy, status, runner.refresh]);
  function reset() {
    setTag("");
    setDigest("");
    review(undefined);
    fail("");
    toggle(false);
  }
  async function send() {
    if (!stage || !service || busy) return;
    lock(true);
    fail("");
    try {
      if (plan) {
        record(await api.post<Operation>(path + "/approve", { id: plan.id }));
        reset();
        runner.refresh();
      } else {
        review(
          await api.post<Plan>(path, {
            environment: stage.environment,
            serviceId: service.id,
            tag: imageTag,
            digest: hash,
            rollback,
          }),
        );
      }
    } catch (e) {
      fail(e instanceof Error ? e.message : "Release request failed.");
    } finally {
      lock(false);
    }
  }
  return (
    <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-5 text-sm">
      <div className="flex items-center justify-between">
        <h3 className="font-semibold">Release runner</h3>
        <button
          className="text-blue-700"
          disabled={busy}
          onClick={() => {
            review(undefined);
            runner.refresh();
          }}
        >
          Refresh release status
        </button>
      </div>
      {runner.error && <p role="alert">{runner.error}</p>}
      {!plan &&
        pending &&
        pendingService &&
        (!serviceId || serviceId === pending.serviceId) &&
        submitted?.id !== pending.id && (
          <div className="rounded-lg bg-blue-50 p-3 break-all">
            Pending {pending.rollback ? "rollback" : "release"} ·{" "}
            {pendingService.name} → {pending.environment} · {pending.tag}
            <button
              className="ml-3 text-blue-700"
              disabled={busy}
              onClick={() => {
                choose(pending.environment);
                select(pending.serviceId);
                setTag(pending.tag);
                setDigest(pending.digest);
                toggle(pending.rollback);
                review(pending);
                fail("");
              }}
            >
              Resume review
            </button>
          </div>
        )}
      {operation && (
        <p role="status" className="break-all">
          {operation.phase} · {operation.id} {operation.message}
        </p>
      )}
      <div className="grid gap-3 md:grid-cols-2">
        {stages.map((s) => (
          <div key={s.stage} className="rounded-lg bg-slate-50 p-3">
            <strong>{s.environment}</strong> ·{" "}
            {s.ready ? "Verified" : "Not ready"} · {s.clusters?.join(", ")}
            <p>{s.message}</p>
            <p className="break-all text-xs text-slate-600">
              Freight {s.freight || "—"} · Revision {s.revision || "—"}
            </p>
          </div>
        ))}
      </div>
      {!status && !runner.error && <p>Checking release status…</p>}
      {stage && (
        <fieldset
          disabled={busy || !!plan}
          className="grid gap-3 md:grid-cols-2"
        >
          <label>
            Release environment
            <select
              className={input}
              value={stage.environment}
              onChange={(e) => {
                choose(e.target.value);
                reset();
              }}
            >
              {stages.map((s) => (
                <option key={s.stage} value={s.environment}>
                  {s.environment}
                </option>
              ))}
            </select>
          </label>
          <label>
            Release service
            <select
              className={input}
              value={service?.id ?? ""}
              onChange={(e) => {
                select(e.target.value);
                reset();
              }}
            >
              {services.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </label>
          {service ? (
            <>
              <p className="md:col-span-2 break-all">
                Current image · {service.image}:{service.tag}@{service.digest}
              </p>
              {production ? (
                <p className="md:col-span-2 break-all">
                  {source?.ready && upstream
                    ? "Verified in " +
                      source.environment +
                      " · " +
                      imageTag +
                      "@" +
                      hash
                    : "Waiting for verified upstream release"}
                </p>
              ) : (
                <>
                  <label>
                    Image tag
                    <input
                      className={input}
                      value={tag}
                      onChange={(e) => setTag(e.target.value)}
                    />
                  </label>
                  <label>
                    Image digest
                    <input
                      className={input}
                      placeholder="sha256:…"
                      value={digest}
                      onChange={(e) => setDigest(e.target.value)}
                    />
                  </label>
                </>
              )}
              <label className="md:col-span-2">
                <input
                  type="checkbox"
                  checked={rollback}
                  onChange={(e) => toggle(e.target.checked)}
                />{" "}
                Roll back release
              </label>
            </>
          ) : (
            <p>This service is outside the release pipeline.</p>
          )}
        </fieldset>
      )}
      {plan && (
        <div className="rounded-lg bg-blue-50 p-4 space-y-2 break-all">
          <strong>
            {plan.rollback ? "Rollback" : "Release"} · {service?.name} →{" "}
            {plan.environment}
          </strong>
          <p>
            {plan.tag}@{plan.digest}
          </p>
          <p>Release {plan.releaseId}</p>
          {plan.expires && (
            <p>
              Review expires at {new Date(plan.expires).toLocaleTimeString()}
            </p>
          )}
          <p>
            Base {plan.base} {plan.revision && <>· Revision {plan.revision}</>}
          </p>
          <p>Targets · {stage?.clusters?.join(", ")}</p>
        </div>
      )}
      {error && (
        <p className="text-red-700" role="alert">
          {error}
        </p>
      )}
      {service && (
        <button
          className={button}
          disabled={
            busy ||
            (!!plan &&
              (plan.serviceId !== service.id ||
                plan.environment !== stage?.environment ||
                (!!plan.expires && Date.parse(plan.expires) <= Date.now()))) ||
            !imageTag ||
            !/^sha256:[0-9a-f]{64}$/.test(hash ?? "") ||
            (production && !source?.ready)
          }
          onClick={send}
        >
          {plan ? "Approve release" : "Review release"}
        </button>
      )}
      {plan && (
        <button
          disabled={busy}
          className="ml-3"
          onClick={() => {
            review(undefined);
            runner.refresh();
          }}
        >
          Close review
        </button>
      )}
    </section>
  );
}
