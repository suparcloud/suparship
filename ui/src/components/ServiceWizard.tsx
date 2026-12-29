import { useEffect, useRef } from "react";
import {
  Check,
  Clock,
  Database,
  Globe,
  Layers,
  Box,
  Zap,
  FileCode2,
} from "lucide-react";
import type { ComponentDraft } from "./ComposeComponents";
import { parseYamlOverlay } from "../lib/yamlDoc";
import "./ServiceWizard.css";

export type Creation = {
  template: string;
  version: string;
  component: string;
  back: (name: string) => void;
};
export function Steps({ step }: { step: number }) {
  const ref = useRef<HTMLOListElement>(null);
  useEffect(() => {
    ref.current?.closest(".sw-page")?.scrollIntoView({ block: "start" });
  }, [step]);
  return (
    <ol ref={ref} className="sw-steps">
      {["Template", "Configure", "Review"].map((title, i) => (
        <li
          key={title}
          aria-current={step === i ? "step" : undefined}
          className={step >= i ? "reached" : ""}
        >
          <span>{step > i ? <Check size={15} /> : i + 1}</span>
          {title}
        </li>
      ))}
    </ol>
  );
}
export function WorkloadIcon({ type }: { type: string }) {
  const Icon =
    (
      {
        worker: Layers,
        cron: Clock,
        web: Globe,
        data: Database,
        addon: Database,
        redis: Zap,
      } as Record<string, typeof Layers>
    )[type] ?? Box;
  return (
    <span className={"sw-icon " + type}>
      <Icon size={20} />
    </span>
  );
}
export function Plan({
  project,
  title,
  version,
  base,
  draft,
  targets,
  existing = [],
}: {
  project: string;
  title?: string;
  version?: string;
  base?: string;
  draft?: ComponentDraft;
  targets?: string[];
  existing?: string[];
}) {
  const values =
    base && draft
      ? parseYamlOverlay(draft.envValuesText[base] ?? "").value
      : null;
  const count = values?.replicaCount ?? values?.replicas;
  return (
    <section className="sw-card sw-plan">
      <header>
        <h2>Deployment plan</h2>
        <small>Draft</small>
      </header>
      <h3>Project</h3>
      <strong>{project}</strong>
      <p>
        Template<b>{title || "Choose a template"}</b>
      </p>
      {version && (
        <p>
          Version<b>v{version}</b>
        </p>
      )}
      {base && (
        <>
          <h3>Rollout</h3>
          <strong className="sw-env">{base}</strong>
          <p>
            Clusters<b>{targets?.join(", ") || "Environment default"}</b>
          </p>
          {typeof count === "number" && (
            <>
              <p>
                Replicas per cluster<b>{count}</b>
              </p>
              {!!targets?.length && (
                <p>
                  Total replicas<b>{count * targets.length}</b>
                </p>
              )}
            </>
          )}
        </>
      )}
      {draft && (
        <>
          <h3>GitOps change</h3>
          <strong className="flex items-center gap-2">
            <FileCode2 size={16} />
            Add {draft.name || "one service"}
          </strong>
        </>
      )}
      {existing.length > 0 && (
        <>
          <h3>Existing services</h3>
          {existing.map((n) => (
            <p key={n}>{n}</p>
          ))}
          <div className="text-xs text-slate-500">
            Cluster changes apply to all project services.
          </div>
        </>
      )}
    </section>
  );
}
