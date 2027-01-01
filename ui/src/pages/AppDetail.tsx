import { PreviewDependencies, previewDependencies, previewLookupName } from "../components/PreviewDependencies";
import {useServiceSecretDrafts} from "../lib/serviceSecretDrafts";
import { Braces, CodeXml, SlidersHorizontal } from "lucide-react";
import {Steps, Plan, WorkloadIcon, type Creation} from "../components/ServiceWizard";
import { TargetSettings, ServiceReview, usePlacement, useEnvironment } from "../components/DeploymentPlan";
import { MigrateProject } from "../components/MigrateProject";
import { ServiceScope, type ServiceScopeOptions } from "../components/ServiceScope";
import { ReleaseTargets } from "../components/ReleaseTargets";
import { useAssistantEnvironment } from "../components/Assistant";
import { ArgoLink, ArgoLinks } from "../components/ArgoLinks";
import { AppChangeReviewSettings } from "../components/ChangeReviewSettings";
import { ChangeReviews } from "../components/ChangeReviews";
import { AppIntegrationSettings } from "../components/IntegrationSettings";
import { ComponentDraftContext, ComponentDraftWorkspace, ServiceDraftFooter } from "../components/ComponentDraftWorkspace";
import { AppConfigurationTable } from "../components/AppConfigurationTable";
import "./AppDetail.css";
import { EditorVisibility } from "../components/EditorVisibility";
import { CompareEnvironments } from "../components/CompareEnvironments";
import { ComponentDrawer } from "../components/ComponentDrawer";
import { revealAppSecret } from "../lib/secrets";
import { ApiError } from "../lib/api";
import { useReadView } from "../lib/readViews";
import { Suspense, lazy, useContext, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { toast } from "sonner";

import { getPromotionCandidates, fetchAppLogs, getApp, serviceEnvValues, getAppDeploymentHistory, getAppEnvironment, getKargoAppPipeline, getKargoPromotionStatus, getRollbackCandidates, previewAppValues, pinAppEnv, promoteApp, resumeAppEnv, rollbackAppEnv, suspendAppEnv, syncApp, deleteApp, renameApp, undeployAppEnv, unpinAppEnv, updateApp, upgradeAppComponents, retemplateAppComponents, getAppGitopsDrift } from "../lib/apps";
import type { RetemplateWarning, AppGitopsDrift } from "../lib/apps";
import type { ClusterValueOverride, RollbackCandidate, RollbackCandidatesResponse, UpdateAppRequest } from "../lib/apps";
import { listConfigVariables, serviceVariableContext } from "../lib/configVars";
import type { ConfigVariables } from "../lib/configVars";
import { deepEqual, diffOverlay, mergeOverlay, parseYamlOverlay, stringifyOverlay } from "../lib/yamlDoc";
import { useAuth } from "../lib/AuthContext";

// CodeMirror is heavy; only the values editor needs it.
const ValuesEditor = lazy(() => import("../components/ValuesEditor"));
import { EffectiveValuesView } from "../components/EffectiveValuesView";
import { leafPaths, setAtPath, deleteAtPath } from "../lib/valuesTree";
import { fetchTemplateEffectiveValues, previewTemplateEffectiveValues, fetchTemplates, listTemplateVersions } from "../lib/templates";
import type {
  TemplateVersionInfo,
  TemplateImage,
  TemplateSummary,
  ValueField,
  ValueSection,
} from "../types";
import { declaredPaths, hasProjection, splitPath, stringifyProjection } from "../lib/valuesProjection";
import { ProjectionForm } from "../components/ProjectionForm";
import { ImagePullRules } from "../components/ImagePullRules";
import { ComponentEnvPanel } from "../components/ComponentEnvPanel";
import { effectiveComponentEnvVars } from "../lib/componentEnv";
import {
  groupByRepo,
  missingComponentImageBindings,
  imageRulesToAppImages,
  imageRulesToComponentImages,
  savedByTagKeyFromApp,
  savedByTagKeyFromComponents,
  seedImageRules,
  type ImageRules,
} from "../lib/imageRules";
import {
  ComposeComponents, scalarFields,
  newComponentDraft,
  type ComponentDraft,
  draftFromSummary,
  draftsToEnvComponentValues,
  draftsToEnvComponentEnvVars,
  toComponentCreate,
} from "../components/ComposeComponents";
import { PreviewProgress } from "../components/PreviewProgress";
import { PreviewExceptions, readOverrides } from "../components/PreviewOverrides";
import { createAppPreview, createProjectPreview, deleteAppPreview } from "../lib/previews";
import {
  getAppEnvConfig,
  getAppEnvEnvConfig,
  getAppPreviewEnvConfig,
  updateAppPreviewEnvConfig,
  getResolvedEnvConfig,
  updateAppEnvConfig,
  updateAppEnvEnvConfig,
} from "../lib/envconfig";
import type { EnvConfig, ResolvedEnvVar } from "../lib/envconfig";
import { EnvConfigEditor } from "../components/EnvConfigEditor";
import { SecretEditor } from "../components/SecretEditor";
import {
  StatusBadge,
  statusStyles,
  fallbackStatus,
  overallPhase,
} from "../components/StatusBadge";
import {
  listAppGlobalSecretKeys,
  upsertAppGlobalSecrets,
  deleteAppGlobalSecretKey,
  listAppEnvSecretKeys,
  upsertAppEnvSecrets,
  deleteAppEnvSecretKey,
  listAppClusterSecretKeys,
  upsertAppClusterSecrets,
  deleteAppClusterSecretKey,
  listAppPreviewSecretKeys,
  upsertAppPreviewSecrets,
  deleteAppPreviewSecretKey,
  getResolvedSecrets,
} from "../lib/secrets";
import { listOrgEnvironments } from "../lib/settings";
import type { OrgEnvironment } from "../lib/settings";
import type { ResolvedSecretEntry } from "../lib/secrets";
import type {
  AppDeploymentHistoryResponse,
  AppDetail as AppDetailType,
  AppEnvironmentSummary,
  AppLogsResponse,
  ComponentSummary,
  DeploymentHistoryEntry,
  Diagnostic,
  KargoAppPipeline,
  KargoPromotion,
  KargoStageStatus,
  PromoteResponse,
} from "../types";

// ---------------------------------------------------------------------------
// Tab types
// ---------------------------------------------------------------------------

// Runtime views use the pipeline selector. Variables and comparison own their
// explicit scope selectors; component editing stays on Overview.
type TabId = "reviews" | "compare" | "variables" | "overview" | "deployments" | "previews" | "settings" | "logs" | "traffic";

// The runtime (env-scoped) views. Settings is NOT here — it renders as a
// right-aligned gear tab, set apart as the app-level configuration destination.
const TABS: { id: TabId; label: string }[] = [
  { id: "overview", label: "Overview" },
  { id: "variables", label: "Variables & secrets" },
  { id: "compare", label: "Compare environments" },
  { id: "deployments", label: "Deployments" },
  { id: "reviews", label: "Change reviews" },
  { id: "previews", label: "Previews" },
  { id: "logs", label: "Logs" },
  { id: "traffic", label: "Traffic" },
];

// ---------------------------------------------------------------------------
// Status helpers
// ---------------------------------------------------------------------------

// StatusBadge, statusStyles, fallbackStatus, and overallPhase live in the shared
// ../components/StatusBadge module (imported above) so all pages stay consistent.

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function formatTime(iso?: string): string {
  if (!iso) return "—";
  return new Date(iso).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

/**
 * Returns the logical promotion source and target names for the currently
 * selected environment, or null if no promotion is applicable (e.g. prod).
 *
 * Promotion path: preview → staging → prod
 */
function getPromoteTarget(
  currentEnv: AppEnvironmentSummary | null,
  environments: AppEnvironmentSummary[],
  sources?: Record<string, string>,
): { source: string; target: string } | null {
  if (!currentEnv) return null;
  if (sources) {
    const target = environments.find(env => sources[env.envName] === currentEnv.envName);
    return target ? { source: currentEnv.envName, target: target.envName } : null;
  }
  // Promotion advances freight between Kargo Stages (stable→stable only).
  // Previews have no Stage: their build reaches staging by merging the PR
  // (auto-promotes) or via Pin (deploy without merging) — not by promotion.
  if (currentEnv.envType === "staging") {
    const prod = environments.find((e) => e.envType === "prod");
    return prod ? { source: currentEnv.envName, target: prod.envName } : null;
  }
  return null;
}

// ---------------------------------------------------------------------------
// Icons
// ---------------------------------------------------------------------------

const icons = {
  externalLink: (
    <svg
      className="h-4 w-4"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={1.5}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M13.5 6H5.25A2.25 2.25 0 0 0 3 8.25v10.5A2.25 2.25 0 0 0 5.25 21h10.5A2.25 2.25 0 0 0 18 18.75V10.5m-10.5 6L21 3m0 0h-5.25M21 3v5.25"
      />
    </svg>
  ),
  rocket: (
    <svg
      className="h-4 w-4"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={1.5}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M15.59 14.37a6 6 0 0 1-5.84 7.38v-4.8m5.84-2.58a14.98 14.98 0 0 0 6.16-12.12A14.98 14.98 0 0 0 9.631 8.41m5.96 5.96a14.926 14.926 0 0 1-5.841 2.58m-.119-8.54a6 6 0 0 0-7.381 5.84h4.8m2.581-5.84a14.927 14.927 0 0 0-2.58 5.84m2.699 2.7c-.103.021-.207.041-.311.06a15.09 15.09 0 0 1-2.448-2.448 14.9 14.9 0 0 1 .06-.312m-2.24 2.39a4.493 4.493 0 0 0-1.757 4.306 4.493 4.493 0 0 0 4.306-1.758M16.5 9a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0Z"
      />
    </svg>
  ),
  branch: (
    <svg
      className="h-4 w-4"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={1.5}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M7.217 10.907a2.25 2.25 0 1 0 0 2.186m0-2.186c.18.324.283.696.283 1.093s-.103.77-.283 1.093m0-2.186 9.566-5.314m-9.566 7.5 9.566 5.314m0 0a2.25 2.25 0 1 0 3.935 2.186 2.25 2.25 0 0 0-3.935-2.186Zm0-12.814a2.25 2.25 0 1 0 3.933-2.185 2.25 2.25 0 0 0-3.933 2.185Z"
      />
    </svg>
  ),
  terminal: (
    <svg
      className="h-4 w-4"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={1.5}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="m6.75 7.5 3 2.25-3 2.25m4.5 0h3m-9 8.25h13.5A2.25 2.25 0 0 0 21 18V6a2.25 2.25 0 0 0-2.25-2.25H5.25A2.25 2.25 0 0 0 3 6v12a2.25 2.25 0 0 0 2.25 2.25Z"
      />
    </svg>
  ),
  lock: (
    <svg
      className="h-3.5 w-3.5"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={2}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M16.5 10.5V6.75a4.5 4.5 0 1 0-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 0 0 2.25-2.25v-6.75a2.25 2.25 0 0 0-2.25-2.25H6.75a2.25 2.25 0 0 0-2.25 2.25v6.75a2.25 2.25 0 0 0 2.25 2.25Z"
      />
    </svg>
  ),
  clock: (
    <svg
      className="h-4 w-4"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={1.5}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M12 6v6h4.5m4.5 0a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z"
      />
    </svg>
  ),
  cloudArrowUp: (
    <svg
      className="h-4 w-4"
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth={1.5}
    >
      <path
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M12 16.5V9.75m0 0 3 3m-3-3-3 3M6.75 19.5a4.5 4.5 0 0 1-1.41-8.775 5.25 5.25 0 0 1 10.338-2.32 5.75 5.75 0 0 1 1.046 11.095"
      />
    </svg>
  ),
  spinner: (
    <svg
      className="h-4 w-4 animate-spin"
      fill="none"
      viewBox="0 0 24 24"
    >
      <circle
        className="opacity-25"
        cx="12"
        cy="12"
        r="10"
        stroke="currentColor"
        strokeWidth="4"
      />
      <path
        className="opacity-75"
        fill="currentColor"
        d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"
      />
    </svg>
  ),
};

// ---------------------------------------------------------------------------
// Promotion success view (Kargo-aware)
// ---------------------------------------------------------------------------

const kargoPhaseBadge: Record<string, { bg: string; label: string }> = {
  Pending: { bg: "bg-amber-50 text-amber-700", label: "Pending" },
  Running: { bg: "bg-blue-50 text-blue-700", label: "Running" },
  Succeeded: { bg: "bg-emerald-50 text-emerald-700", label: "Applied" },
  Failed: { bg: "bg-red-50 text-red-700", label: "Failed" },
};

function KargoPromotionDetail({
  kargo,
  project,
  app,
}: {
  kargo: KargoPromotion;
  project?: string;
  app?: string;
}) {
  const [phase, setPhase] = useState(kargo.phase || "Pending");
  const pollRef = useRef<ReturnType<typeof setInterval> | null>(null);

  // Poll the promotion status every 3 s until it reaches a terminal state.
  useEffect(() => {
    const terminal = new Set(["Succeeded", "Failed", "Errored", "Aborted"]);

    function stopPolling() {
      if (pollRef.current !== null) {
        clearInterval(pollRef.current);
        pollRef.current = null;
      }
    }

    if (!project || !app || terminal.has(phase)) return stopPolling;

    async function fetchPhase() {
      try {
        const status = await getKargoPromotionStatus(project!, app!, kargo.name);
        // available=false → no Kargo status reader; keep the last known phase.
        if (status.available === false) return;
        setPhase(status.phase || "Pending");
        if (terminal.has(status.phase)) {
          stopPolling();
          if (status.phase === "Succeeded") {
            toast.success("Release changes applied", {
              description: "Check deployment health and verification below before treating the release as ready.",
            });
          } else {
            toast.error("Kargo promotion failed", {
              description: `Phase: ${status.phase}. Check Kargo for details.`,
            });
          }
        }
      } catch {
        // Silently swallow; we keep the last known phase.
      }
    }

    fetchPhase();
    pollRef.current = setInterval(fetchPhase, 2000);
    return stopPolling;
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [project, app, kargo.name]);

  const badge = kargoPhaseBadge[phase] ?? {
    bg: "bg-gray-100 text-gray-500",
    label: phase,
  };
  const isActive = phase === "Pending" || phase === "Running";

  return (
    <div className="mt-3 rounded-xl border border-violet-100 bg-violet-50 p-3">
      <div className="mb-2 flex items-center gap-2">
        <span className="rounded-md bg-violet-100 px-2 py-0.5 text-xs font-semibold uppercase tracking-wide text-violet-700">
          Kargo
        </span>
        <span
          className={`inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium ${badge.bg}`}
        >
          {isActive && (
            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-current" />
          )}
          {badge.label}
        </span>
        {isActive && (
          <svg
            className="h-3.5 w-3.5 animate-spin text-violet-500"
            fill="none"
            viewBox="0 0 24 24"
          >
            <circle
              className="opacity-25"
              cx="12"
              cy="12"
              r="10"
              stroke="currentColor"
              strokeWidth="4"
            />
            <path
              className="opacity-75"
              fill="currentColor"
              d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"
            />
          </svg>
        )}
      </div>
      <dl className="space-y-1.5 text-sm">
        <div className="flex justify-between gap-4">
          <dt className="shrink-0 text-violet-500">Promotion</dt>
          <dd className="truncate font-mono text-violet-900">{kargo.name}</dd>
        </div>
        <div className="flex justify-between gap-4">
          <dt className="shrink-0 text-violet-500">Stage</dt>
          <dd className="font-medium capitalize text-violet-900">
            {kargo.stage}
          </dd>
        </div>
        <div className="flex justify-between gap-4">
          <dt className="shrink-0 text-violet-500">Freight</dt>
          <dd className="truncate font-mono text-violet-900">
            {kargo.freight}
          </dd>
        </div>
      </dl>
      <p className="mt-2 text-xs text-violet-500">
        Track with:{" "}
        <code className="rounded bg-violet-100 px-1 py-0.5 text-violet-700">
          kubectl get promotions -n kargo-{project}
        </code>
      </p>
    </div>
  );
}

function PromoteSuccessView({
  result,
  promoteTarget,
  project,
  app,
  onDone,
}: {
  result: PromoteResponse;
  promoteTarget: string;
  project?: string;
  app?: string;
  onDone: () => void;
}) {
  return (
    <>
      <div className="mb-4 flex h-10 w-10 items-center justify-center rounded-full bg-emerald-100">
        <svg
          className="h-5 w-5 text-emerald-600"
          fill="none"
          viewBox="0 0 24 24"
          stroke="currentColor"
          strokeWidth={2}
        >
          <path
            strokeLinecap="round"
            strokeLinejoin="round"
            d="m4.5 12.75 6 6 9-13.5"
          />
        </svg>
      </div>
      <h3 className="text-lg font-semibold text-gray-900">
        Promotion initiated
      </h3>
      <p className="mt-1 text-sm text-gray-500">{result.message}</p>
      {result.warning && (
        <p className="mt-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
          {result.warning}
        </p>
      )}

      <dl className="mt-4 space-y-2 text-sm">
        <div className="flex justify-between">
          <dt className="text-gray-400">From</dt>
          <dd className="font-medium capitalize text-gray-900">
            {result.source}
          </dd>
        </div>
        <div className="flex justify-between">
          <dt className="text-gray-400">To</dt>
          <dd className="font-medium capitalize text-gray-900">
            {result.destination}
          </dd>
        </div>
        <div className="flex justify-between">
          <dt className="text-gray-400">Namespace</dt>
          <dd className="font-mono text-gray-600">{result.namespace}</dd>
        </div>
        {result.release?.image && (
          <div className="flex justify-between gap-4">
            <dt className="shrink-0 text-gray-400">Image</dt>
            <dd className="truncate font-mono text-gray-600">
              {result.release.image}
              {result.release.tag ? `:${result.release.tag}` : ""}
            </dd>
          </div>
        )}
      </dl>

      {result.kargoPromotion && (
        <KargoPromotionDetail kargo={result.kargoPromotion} project={project} app={app} />
      )}

      <button
        onClick={onDone}
        className="mt-6 w-full rounded-lg bg-gray-900 py-2 text-sm font-medium text-white transition-colors hover:bg-gray-700"
      >
        {promoteTarget ? `View ${promoteTarget}` : "Done"}
      </button>
    </>
  );
}

// ---------------------------------------------------------------------------
// Env pipeline bar — replaces the flat env switcher with a live pipeline view.
// Each stable environment is a clickable node showing Kargo phase + freight.
// Promotion arrows connect nodes to show the progression direction.
// Preview envs remain as simple pills below the pipeline.
// When Kargo is unavailable, nodes degrade to plain env selector buttons.
// ---------------------------------------------------------------------------

const stagePhaseCfg: Record<
  string,
  { dot: string; bg: string; border: string; label: string; spin?: boolean }
> = {
  Steady: {
    dot: "bg-emerald-500",
    bg: "bg-emerald-50",
    border: "border-emerald-200",
    label: "Steady",
  },
  Promoting: {
    dot: "bg-blue-500",
    bg: "bg-blue-50",
    border: "border-blue-200",
    label: "Promoting",
    spin: true,
  },
  NotReady: {
    dot: "bg-amber-500",
    bg: "bg-amber-50",
    border: "border-amber-200",
    label: "Not Ready",
  },
};
const fallbackStageCfg = {
  dot: "bg-gray-300",
  bg: "bg-white",
  border: "border-gray-200",
  label: "",
  spin: false,
};

function EnvPipelineBar({
  project,
  appName,
  nonPreviewEnvs,
  promotionSources,
  previewEnvs,
  selectedEnvName,
  onSelect,
  drift,
  driftChecking,
  onCheckDrift,
}: {
  project: string;
  appName: string;
  nonPreviewEnvs: AppEnvironmentSummary[];
  promotionSources?: Record<string, string>;
  previewEnvs: AppEnvironmentSummary[];
  selectedEnvName: string | null;
  onSelect: (envName: string) => void;
  // GitOps drift (see AppDetail): files a publish would change in the repo.
  drift?: AppGitopsDrift | null;
  driftChecking?: boolean;
  onCheckDrift?: (refresh: boolean) => void;
}) {
  const [pipeline, setPipeline] = useState<KargoAppPipeline | null>(null);
  const pollRef = useRef<ReturnType<typeof setInterval> | null>(null);

  useEffect(() => {
    let cancelled = false;

    async function fetchPipeline() {
      try {
        const data = await getKargoAppPipeline(project, appName);
        // available=false → no Kargo pipeline reader; degrade to plain switcher.
        if (!cancelled) setPipeline(data.available === false ? null : data);
      } catch {
        // Kargo not configured / request failed — degrade to plain env switcher.
      }
    }

    fetchPipeline();
    pollRef.current = setInterval(fetchPipeline, 3000);
    return () => {
      cancelled = true;
      if (pollRef.current !== null) clearInterval(pollRef.current);
    };
  }, [project, appName]);

  const stageMap: Record<string, KargoStageStatus> = pipeline
    ? Object.fromEntries(pipeline.stages.map((s) => [s.envName, s]))
    : {};

  // Group previews under the stable env each was cloned from. Previews with an
  // unknown/empty baseEnv (older previews) fall back to the first stable env —
  // the default preview base.
  const defaultBaseEnv = nonPreviewEnvs[0]?.envName;
  const knownEnvs = new Set(nonPreviewEnvs.map((e) => e.envName));
  const previewsByBase: Record<string, AppEnvironmentSummary[]> = {};
  for (const p of previewEnvs) {
    const declared = p.preview?.baseEnv;
    const base = declared && knownEnvs.has(declared) ? declared : defaultBaseEnv;
    if (!base) continue;
    (previewsByBase[base] ??= []).push(p);
  }

  // Delivery banner precedence — ArgoCD is the authority on whether the
  // deployment actually landed:
  //   1. ArgoCD reports an error (error diagnostic / degraded env) → red.
  //   2. A sync or promotion is in flight → blue progress line, SUPPRESSING
  //      any Kargo-side "attention" (mid-flight pipeline errors are usually
  //      transient and self-resolve; judging them waits until things settle).
  //   3. Otherwise the Kargo rollup as-is (a pipeline error that persists
  //      while nothing is syncing is real — e.g. broken image discovery).
  const cdSummary = pipeline?.summary;
  const argoError = (() => {
    for (const env of nonPreviewEnvs) {
      const diag = env.status.diagnostics?.find((d) => d.level === "error");
      if (diag) {
        return { env: env.envName, message: `${diag.title}${diag.detail ? ` — ${diag.detail}` : ""}` };
      }
      if (env.status.phase === "degraded") {
        return { env: env.envName, message: "Deployment is degraded — check the environment's status for details." };
      }
    }
    return null;
  })();
  const syncing =
    nonPreviewEnvs.some((e) => e.status.phase === "progressing") ||
    (pipeline?.stages ?? []).some((s) => s.phase === "Promoting");
  const banner = argoError
    ? { tone: "error" as const, label: "Delivery needs attention", message: `${argoError.env}: ${argoError.message}` }
    : syncing
      ? { tone: "progress" as const, label: "", message: "Deploying — waiting for the rollout to report healthy. This can take a few minutes." }
      : cdSummary && cdSummary.state !== "active"
        ? cdSummary.state === "attention"
          ? { tone: "error" as const, label: "Delivery needs attention", message: cdSummary.message ?? "" }
          : { tone: "progress" as const, label: "", message: cdSummary.message ?? "" }
        : null;

  return (
    <div className="space-y-2">
      {banner && (
        <div
          className={`flex items-center gap-2 rounded-lg border px-3 py-1.5 text-xs ${
            banner.tone === "error"
              ? "border-red-200 bg-red-50 text-red-700"
              : "border-blue-100 bg-blue-50/60 text-blue-700"
          }`}
        >
          {banner.tone === "error" ? (
            <span className="font-medium whitespace-nowrap">{banner.label}</span>
          ) : (
            <svg className="h-3 w-3 flex-shrink-0 animate-spin" fill="none" viewBox="0 0 24 24">
              <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
              <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
          )}
          {banner.message && <span className="break-words">{banner.message}</span>}
        </div>
      )}
      {drift?.drifted && (
        <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium">GitOps repo differs from suparship's state</span>
            <span className="text-amber-800">
              — {drift.files.length} file{drift.files.length === 1 ? "" : "s"} would change on the next
              publish. Recent changes may still be syncing, or the repo may have
              changed separately. If this persists, use Sync to Git to publish
              suparship's saved configuration.
            </span>
            <button
              type="button"
              onClick={() => onCheckDrift?.(true)}
              disabled={driftChecking}
              className="ml-auto rounded-md border border-amber-300 bg-white px-2 py-0.5 font-medium text-amber-800 hover:bg-amber-100 disabled:opacity-50"
            >
              {driftChecking ? "Checking…" : "Re-check"}
            </button>
          </div>
          <ul className="mt-1 max-h-24 overflow-y-auto font-mono text-[11px] text-amber-800">
            {drift.files.slice(0, 20).map((f: string) => (
              <li key={f}>{f}</li>
            ))}
            {drift.files.length > 20 && <li>… and {drift.files.length - 20} more</li>}
          </ul>
        </div>
      )}
      {/* Pipeline row: stable envs connected by promotion arrows; each env
          carries its previews stacked beneath it. */}
      <div className="app-details-environments flex flex-wrap items-start gap-2">
        {nonPreviewEnvs.map((env, i) => {
          const stage = stageMap[env.envName];
          const isSelected = selectedEnvName === env.envName;
          const phaseCfg = stage
            ? (stagePhaseCfg[stage.phase] ?? fallbackStageCfg)
            : fallbackStageCfg;
          const runtimeCfg = statusStyles[env.status.phase] ?? fallbackStatus;

          const envPreviews = previewsByBase[env.envName] ?? [];
          return (
            <div key={env.envName} className="flex flex-col gap-1.5">
              <div className="flex items-center">
              <button
                onClick={() => onSelect(env.envName)}
                aria-pressed={isSelected}
                className={`flex min-w-[108px] flex-col gap-1.5 rounded-xl border px-3 py-2 text-left transition-all ${
                  isSelected
                    ? "border-gray-900 bg-gray-900 shadow-sm"
                    : env.status.phase === "progressing"
                      ? "border-blue-200 bg-blue-50"
                      : `${phaseCfg.bg} ${phaseCfg.border} hover:brightness-95`
                }`}
              >
                {/* Row 1: env name + runtime status dot */}
                <div className="flex items-center gap-1.5">
                  <span
                    className={`h-1.5 w-1.5 flex-shrink-0 rounded-full ${
                      isSelected ? "bg-white/60" : runtimeCfg.dot
                    } ${
                      (stage?.phase === "Promoting" || env.status.phase === "progressing") && !isSelected
                        ? "animate-pulse"
                        : ""
                    }`}
                  />
                  <span
                    className={`text-xs font-semibold capitalize ${
                      isSelected ? "text-white" : "text-gray-900"
                    }`}
                  >
                    {env.envName}
                  </span>
                </div>

                {promotionSources && Object.prototype.hasOwnProperty.call(promotionSources, env.envName) && (
                  <span className={`text-[10px] ${isSelected ? "text-white/70" : "text-gray-500"}`}>
                    {promotionSources[env.envName] ? `Verified in ${promotionSources[env.envName]}` : "Receives main builds"}
                  </span>
                )}
                {/* Row 2: Kargo phase badge + ArgoCD runtime label — always shown */}
                <div className="flex flex-wrap items-center gap-1">
                  {/* ArgoCD runtime status */}
                  <span
                    className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-[10px] font-medium ${
                      isSelected
                        ? "bg-white/10 text-white/80"
                        : `${runtimeCfg.bg}`
                    }`}
                  >
                    {env.status.phase === "progressing" && !isSelected && (
                      <svg className="h-2 w-2 animate-spin" fill="none" viewBox="0 0 24 24">
                        <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                        <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
                      </svg>
                    )}
                    {stage?.phase === "Idle" ? "Idle" : stage?.phase === "Cleaning" ? "Cleaning up" : stage?.phase === "Preparing" ? "Preparing" : runtimeCfg.label}
                  </span>

                  {/* Kargo phase badge (when data available) */}
                  {stage && phaseCfg.label && (
                    <span
                      className={`inline-flex items-center gap-1 rounded-full border px-1.5 py-0.5 text-[10px] font-medium ${
                        isSelected
                          ? "border-white/20 bg-white/10 text-white/70"
                          : `${phaseCfg.bg} ${phaseCfg.border}`
                      }`}
                    >
                      {phaseCfg.spin && (
                        <svg className="h-2 w-2 animate-spin" fill="none" viewBox="0 0 24 24">
                          <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                          <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
                        </svg>
                      )}
                      <span className={`h-1 w-1 rounded-full ${isSelected ? "bg-white/50" : phaseCfg.dot}`} />
                      {phaseCfg.label}
                    </span>
                  )}

                  {/* New freight badge */}
                  {stage && stage.availableFreightCount > 0 && (
                    <span className={`inline-flex items-center rounded-full border px-1.5 py-0.5 text-[10px] font-medium ${
                      isSelected
                        ? "border-amber-400/40 bg-amber-400/20 text-amber-200"
                        : "border-amber-300 bg-amber-50 text-amber-700"
                    }`}>
                      {stage.availableFreightCount} new
                    </span>
                  )}

                  {/* Held badge: env pinned to a preview image or rolled back —
                      CD paused either way (a rollback hold may carry no single tag). */}
                  {(env.pinnedTag || env.pinnedFrom) && (
                    <span
                      title={
                        env.pinnedFrom === "rollback"
                          ? "Rolled back — CD paused until resumed"
                          : `Pinned to ${env.pinnedFrom || env.pinnedTag} — auto-promote paused`
                      }
                      className={`inline-flex items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium ${
                        isSelected ? "bg-white/10 text-white/80" : "bg-purple-100 text-purple-700"
                      }`}
                    >
                      {env.pinnedFrom === "rollback"
                        ? "⏪ rolled back"
                        : `📌 ${env.pinnedFrom || "pinned"}`}
                    </span>
                  )}

                  {/* Suspended badge: env's workload scaled down (still published). */}
                  {env.suspended && (
                    <span
                      title="Suspended — workload scaled down; resume to bring it back"
                      className={`inline-flex items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium ${
                        isSelected ? "bg-white/10 text-white/80" : "bg-amber-100 text-amber-700"
                      }`}
                    >
                      ⏸ suspended
                    </span>
                  )}
                </div>
              </button>

              {/* Promotion arrow between nodes */}
              {i < nonPreviewEnvs.length - 1 && (!promotionSources || promotionSources[nonPreviewEnvs[i + 1]?.envName ?? ""] === env.envName) && (
                <svg
                  className="mx-1 h-3.5 w-3.5 flex-shrink-0 text-gray-300"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                  strokeWidth={2}
                >
                  <path
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    d="M13.5 4.5 21 12m0 0-7.5 7.5M21 12H3"
                  />
                </svg>
              )}
              </div>

              {/* Previews cloned from this env, stacked beneath its card. */}
              {envPreviews.length > 0 && (
                <div className="flex flex-col items-start gap-1">
                  {envPreviews.map((p) => (
                    <button
                      key={p.envName}
                      onClick={() => onSelect(p.envName)}
                      title={`Preview cloned from ${env.envName}`}
                      className={`inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
                        selectedEnvName === p.envName
                          ? "bg-purple-700 text-white"
                          : "bg-purple-50 text-purple-700 hover:bg-purple-100"
                      }`}
                    >
                      <span
                        className={
                          selectedEnvName === p.envName
                            ? "text-purple-200"
                            : "text-purple-300"
                        }
                      >
                        ↳
                      </span>
                      {p.preview?.previewName ?? p.envName}
                    </button>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// AppDetail page
// ---------------------------------------------------------------------------

export function AppDetail({ release }: { release?: import("../components/WorkspaceRelease").ReleaseContext } = {}) {
  const params = useParams<{
    project: string;
    app: string;
  }>();
  const project = release?.app.project ?? params.project;
  const appName = release?.app.name ?? params.app;
  const navigate = useNavigate();

  const [loaded, setData] = useState<AppDetailType | null>(null);
  const data = release?.app ?? loaded;
  const [loading, setLoading] = useState(!release);
  const [error, setError] = useState<string | null>(null);

  const [activeTab, setActiveTab] = useState<TabId>(() => {
    const tab = new URLSearchParams(window.location.search).get("tab");
    return TABS.find(item => item.id === tab)?.id ?? "overview";
  });
  const [selectedEnvName, setSelectedEnvName] = useState<string | null>(release?.environment ?? release?.app.environments.find(e => e.envType !== "preview")?.envName ?? null);
  useAssistantEnvironment(`/projects/${encodeURIComponent(project ?? "")}/apps/${encodeURIComponent(appName ?? "")}`, selectedEnvName);
  // Freshly-fetched detail for the selected environment; falls back to the
  // summary embedded in the app detail response when unavailable.
  const [selectedEnvDetail, setSelectedEnvDetail] =
    useState<AppEnvironmentSummary | null>(null);

  // Preview form
  const [showPreviewForm, setShowPreviewForm] = useState(false);
  const [previewName, setPreviewName] = useState("");
  const [previewHours,setPreviewHours]=useState("");
  const [previewServices,setPreviewServices]=useState<string[]|undefined>(release?.previewService?[release.previewService]:undefined);
  const [previewBaseEnv, setPreviewBaseEnv] = useState("");
  const [previewImageTag, setPreviewImageTag] = useState("");
  const [previewPullRequest, setPreviewPullRequest] = useState("");
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [previewSubmitting, setPreviewSubmitting] = useState(false);

  // Promote modal
  const [showPromoteModal, setShowPromoteModal] = useState(false);
  const [promoteSource, setPromoteSource] = useState("");
  const [promoteTarget, setPromoteTarget] = useState("");
  const promotionEnv = useEnvironment(showPromoteModal ? promoteTarget : "");
  const rollout = usePlacement(promotionEnv, data ?? undefined, true);
  const [promoteFreight, setPromoteFreight] = useState("");
  const [promotionCandidates, setPromotionCandidates] = useState<string[]>([]);
  const [candidateLabels, setCandidateLabels] = useState<Record<string, string>>({});
  const [candidatesLoading, setCandidatesLoading] = useState(false);
  const [verifiedPromotionAvailable, setVerifiedPromotionAvailable] = useState(false);
  useEffect(() => {
    if (!showPromoteModal || !project || !appName || !promoteTarget) return;
    let cancelled = false;
    setCandidatesLoading(true);
    setPromotionCandidates([]);
    setPromoteFreight("");
    setPromoteError(null);
    setCandidateLabels({});
    getPromotionCandidates(project, appName, promoteTarget).then(result => {
      if (cancelled) return;
      setVerifiedPromotionAvailable(result.available);
      setPromotionCandidates(result.releases);
      setCandidateLabels(Object.fromEntries((result.details ?? []).map(release => [release.name, `${[...new Set(release.images.map(image => image.Tag))].join(", ") || release.name} · ${new Date(release.createdAt).toLocaleString()} · ${release.name.slice(0, 12)}`])));
      setPromoteFreight(release && result.available ? "" : result.releases[0] ?? "");
    }).catch(() => {
      if (!cancelled) { setVerifiedPromotionAvailable(true); setPromoteError("Could not load verified releases. Close and retry."); }
    }).finally(() => { if (!cancelled) setCandidatesLoading(false); });
    return () => { cancelled = true; };
  }, [showPromoteModal, project, appName, promoteTarget]);
  const [promoteSubmitting, setPromoteSubmitting] = useState(false);
  const [promoteError, setPromoteError] = useState<string | null>(null);
  const [promoteResult, setPromoteResult] = useState<PromoteResponse | null>(
    null,
  );

  // Sync to git
  type SyncState = "idle" | "syncing" | "success" | "error";
  const [syncState, setSyncState] = useState<SyncState>("idle");
  // GitOps drift: what a publish from the store would change in the repo.
  // This can also catch saved config while its asynchronous publish is pending.
  const [drift, setDrift] = useState<AppGitopsDrift | null>(null);
  const [driftChecking, setDriftChecking] = useState(false);
  const checkDrift = useCallback(
    async (refresh = false) => {
      if (!project || !appName) return;
      setDriftChecking(true);
      try {
        setDrift(await getAppGitopsDrift(project, appName, { refresh }));
      } catch {
        // No publisher / unsupported — nothing to show.
        setDrift(null);
      } finally {
        setDriftChecking(false);
      }
    },
    [project, appName],
  );
  useEffect(() => {
    void checkDrift(false);
  }, [checkDrift]);
  useEffect(() => {
    if (!drift?.drifted || driftChecking) return;
    // Re-check a visible mismatch after the server cache window. Async variable
    // publishes can finish after the initial check without another page load.
    const timer = window.setTimeout(() => void checkDrift(true), 60_000);
    return () => window.clearTimeout(timer);
  }, [drift, driftChecking, checkDrift]);
  const [syncError, setSyncError] = useState<string | null>(null);

  // Delete app
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [deleteConfirmInput, setDeleteConfirmInput] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  function openDeleteConfirmation() {
    setDeleteConfirmInput("");
    setDeleteError(null);
    setShowDeleteConfirm(true);
  }

  // Rename app
  const [showRename, setShowRename] = useState(false);
  const [renameInput, setRenameInput] = useState("");
  const [renaming, setRenaming] = useState(false);
  const [renameError, setRenameError] = useState<string | null>(null);

  // Template upgrade. The pin lives per component (that is what the publisher
  // renders from), so the dialog is a per-component table even though the
  // affordance that opens it is app-level.
  const [showUpgradeDialog, setShowUpgradeDialog] = useState(false);
  // Which environment the upgrade applies to ("" = all environments at once).
  const [upgradeEnv, setUpgradeEnv] = useState("");
  // component name → chosen target version; component name → include in submit.
  const [upgradeTargets, setUpgradeTargets] = useState<Record<string, string>>({});
  const [upgradeSelection, setUpgradeSelection] = useState<Record<string, boolean>>({});
  const [upgrading, setUpgrading] = useState(false);
  // Migration to a DIFFERENT template: component name → chosen template name
  // (absent = keep the row's own template, i.e. a plain version upgrade).
  const [upgradeTemplateChoice, setUpgradeTemplateChoice] = useState<Record<string, string>>({});
  // Gallery for the template picker (loaded when the dialog opens) and the
  // archived versions of templates the app does not use yet, fetched on pick.
  const [retemplateCatalog, setRetemplateCatalog] = useState<TemplateSummary[]>([]);
  const [retemplateVersions, setRetemplateVersions] = useState<Record<string, TemplateVersionInfo[]>>({});
  // Dry-run result awaiting the user's confirmation (null = not asked yet).
  const [retemplateWarnings, setRetemplateWarnings] = useState<RetemplateWarning[] | null>(null);

  useEffect(() => {
    if (release || !project || !appName) return;
    let cancelled = false;

    getApp(project, appName)
      .then((res) => {
        if (cancelled) return;
        setData(res.app);
        const staging = res.app.environments.find(
          (e) => e.envType === "staging",
        );
        const first = res.app.environments[0];
        const requestedEnvironment = new URLSearchParams(window.location.search).get("environment");
        const requested = res.app.environments.find(e => e.envName === requestedEnvironment);
        setSelectedEnvName(requested?.envName ?? staging?.envName ?? first?.envName ?? null);
      })
      .catch((err) => {
        if (!cancelled)
          setError(err instanceof Error ? err.message : "Failed to load");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [project, appName]);

  useReadView(!release && project && appName ? `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(appName)}` : undefined, async (isCurrent) => {
    if (!project || !appName) return;
    const res = await getApp(project, appName).catch(error => {
      if (isCurrent() && error instanceof ApiError && (error.status === 404 || error.status === 403)) {
        setData(null);
        setError(error.status === 404 ? "This app no longer exists." : "You no longer have access to this app.");
      }
      throw error;
    });
    if (!isCurrent()) return;
    // Refresh runtime observations without replacing editable configuration.
    setData(previous => previous ? { ...previous, environments: res.app.environments } : res.app);
  });
  useReadView(!release && project && appName && selectedEnvName ? `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(appName)}/environments/${encodeURIComponent(selectedEnvName)}` : undefined, async (isCurrent) => {
    if (!project || !appName || !selectedEnvName) return;
    const result = await getAppEnvironment(project, appName, selectedEnvName).catch(error => {
      if (isCurrent() && error instanceof ApiError && error.status === 404) setSelectedEnvDetail(null);
      throw error;
    });
    if (!isCurrent()) return;
    setSelectedEnvDetail(result.environment);
  });

  // Upgrade rows: one per component whose template is version-managed. The
  // versions come from the app detail response (server-side, one pass over the
  // app's distinct templates) rather than a fetch per template from here.
  const upgradeRows = useMemo(() => {
    const byTemplate = data?.templateVersions ?? {};
    return (data?.components ?? [])
      .filter((c) => c.template && (byTemplate[c.template]?.length ?? 0) > 0)
      .map((c) => ({
        name: c.name,
        template: c.template as string,
        current: c.templateVersion ?? "",
        latest: c.latestVersion ?? "",
        upgradeAvailable: !!c.upgradeAvailable,
        versions: byTemplate[c.template as string] as TemplateVersionInfo[],
      }));
  }, [data?.components, data?.templateVersions]);

  // Seed the dialog each time it opens: default-check only the rows that are
  // actually behind, and default each target to that row's newest version.
  // The upgrade scope defaults to the CURRENTLY CHOSEN environment (falling
  // back to the first stable env) — upgrades roll out env by env, not app-wide.
  useEffect(() => {
    if (!showUpgradeDialog) return;
    setUpgradeTargets(
      Object.fromEntries(
        upgradeRows.map((r) => [r.name, r.upgradeAvailable ? r.latest : r.current]),
      ),
    );
    setUpgradeSelection(
      Object.fromEntries(upgradeRows.map((r) => [r.name, r.upgradeAvailable])),
    );
    const stables = (data?.environments ?? []).filter((e) => e.envType !== "preview");
    const selectedStable = stables.find((e) => e.envName === selectedEnvName);
    setUpgradeEnv(selectedStable?.envName ?? stables[0]?.envName ?? "");
    setUpgradeTemplateChoice({});
    setRetemplateWarnings(null);
    fetchTemplates()
      .then((r) => setRetemplateCatalog(r.templates.filter((t) => !t.disabled)))
      .catch(() => setRetemplateCatalog([]));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [showUpgradeDialog, upgradeRows]);

  // The template a row targets: its own unless the user picked another one.
  const templateChoiceOf = useCallback(
    (row: { name: string; template: string }) => upgradeTemplateChoice[row.name] ?? row.template,
    [upgradeTemplateChoice],
  );
  const rowVersionsOf = useCallback(
    (row: { name: string; template: string; versions: TemplateVersionInfo[] }) => {
      const chosen = templateChoiceOf(row);
      if (chosen === row.template) return row.versions;
      if (retemplateVersions[chosen]) return retemplateVersions[chosen];
      // Archives not fetched yet (or none stored): offer the gallery's current version.
      const cat = retemplateCatalog.find((t) => t.name === chosen);
      return cat ? [{ version: cat.version }] : [];
    },
    [templateChoiceOf, retemplateVersions, retemplateCatalog],
  );
  // Picking a different template turns the row into a migration: fetch that
  // template's archives (once) and default the target to its newest version.
  const onTemplateChoice = useCallback(
    (row: { name: string; template: string; current: string; latest: string; upgradeAvailable: boolean }, name: string) => {
      setRetemplateWarnings(null);
      if (name === row.template) {
        setUpgradeTemplateChoice((c) => {
          const next = { ...c };
          delete next[row.name];
          return next;
        });
        setUpgradeTargets((t) => ({ ...t, [row.name]: row.upgradeAvailable ? row.latest : row.current }));
        return;
      }
      setUpgradeTemplateChoice((c) => ({ ...c, [row.name]: name }));
      setUpgradeSelection((s) => ({ ...s, [row.name]: true }));
      const cached = retemplateVersions[name];
      if (cached) {
        setUpgradeTargets((t) => ({ ...t, [row.name]: cached[0]?.version ?? "" }));
        return;
      }
      const cat = retemplateCatalog.find((t) => t.name === name);
      setUpgradeTargets((t) => ({ ...t, [row.name]: cat?.version ?? "" }));
      listTemplateVersions(name)
        .then((r) => {
          const versions = r.versions.length > 0 ? r.versions : cat ? [{ version: cat.version }] : [];
          setRetemplateVersions((v) => ({ ...v, [name]: versions }));
          setUpgradeTargets((t) => ({ ...t, [row.name]: versions[0]?.version ?? "" }));
        })
        .catch(() => {});
    },
    [retemplateVersions, retemplateCatalog],
  );

  // The version a row currently runs in the CHOSEN upgrade scope: the env's
  // own pin when it has one, else the app-wide pin. "" scope = the app-wide pin.
  const envCurrentOf = useCallback(
    (name: string, appWide: string) =>
      (upgradeEnv ? data?.envTemplateVersions?.[upgradeEnv]?.[name] : undefined) ??
      appWide,
    [upgradeEnv, data?.envTemplateVersions],
  );

  // Checked rows that picked a DIFFERENT template are migrations; they go
  // through the retemplate call (every environment at once).
  const pendingRetemplates = useMemo(
    () =>
      upgradeRows
        .filter((r) => upgradeSelection[r.name] && templateChoiceOf(r) !== r.template)
        .map((r) => ({ name: r.name, template: templateChoiceOf(r), target: upgradeTargets[r.name] ?? "" })),
    [upgradeRows, upgradeSelection, upgradeTargets, templateChoiceOf],
  );
  // A migration applies to every environment, so an env scope cannot be
  // combined with it.
  useEffect(() => {
    if (pendingRetemplates.length > 0 && upgradeEnv) setUpgradeEnv("");
  }, [pendingRetemplates.length, upgradeEnv]);

  // Checked rows whose target EQUALS what the chosen scope runs. Normally a
  // no-op, but with the force flag they re-publish the stored state — the way
  // back when the gitops repo was edited or reverted behind suparship.
  const checkedUnchanged = useMemo(
    () =>
      upgradeRows.filter((r) => {
        if (!upgradeSelection[r.name] || templateChoiceOf(r) !== r.template) return false;
        const target = upgradeTargets[r.name] ?? r.current;
        return !!target && target === envCurrentOf(r.name, r.current);
      }),
    [upgradeRows, upgradeSelection, upgradeTargets, envCurrentOf, templateChoiceOf],
  );

  // Only checked rows (on their own template) whose target differs from what
  // the chosen scope runs are submitted — re-sending an unchanged pin would be
  // a no-op the backend has to reject.
  const pendingUpgrades = useMemo(
    () =>
      upgradeRows
        .filter((r) => upgradeSelection[r.name] && templateChoiceOf(r) === r.template)
        .map((r) => ({ name: r.name, target: upgradeTargets[r.name] ?? r.current }))
        .filter((r) => {
          const row = upgradeRows.find((x) => x.name === r.name);
          return r.target && r.target !== envCurrentOf(r.name, row?.current ?? "");
        }),
    [upgradeRows, upgradeSelection, upgradeTargets, envCurrentOf, templateChoiceOf],
  );

  // When the user switches environments, fetch the specific env detail for
  // fresh runtime data. Errors are silently swallowed; the embedded summary
  // from the app detail response is used as fallback.
  useEffect(() => {
    if (release || !project || !appName || !selectedEnvName) {
      setSelectedEnvDetail(null);
      return;
    }
    let cancelled = false;

    setSelectedEnvDetail(null);
    getAppEnvironment(project, appName, selectedEnvName)
      .then((res) => {
        if (!cancelled) setSelectedEnvDetail(res.environment);
      })
      .catch(() => {
        if (!cancelled) setSelectedEnvDetail(null);
      });

    return () => {
      cancelled = true;
    };
  }, [project, appName, selectedEnvName]);

  async function handleDeletePreview(previewName: string) {
    if (!project || !appName) return;
    return deleteAppPreview(project, appName, previewName)
      .then(() => {
        setData((prev) => {
          if (!prev) return prev;
          return {
            ...prev,
            environments: prev.environments.filter(
              (e) => e.preview?.previewName !== previewName,
            ),
          };
        });
        toast.success("Preview deleted", {
          description: `Preview "${previewName}" has been removed.`,
        });
      })
      .catch((err) => {
        toast.error("Failed to delete preview", {
          description: err instanceof Error ? err.message : "Unknown error",
        });
      });
  }

  if (loading) return <DetailSkeleton />;

  if (error) {
    return (
      <div className="rounded-lg border border-red-200 bg-red-50 p-4">
        <p className="text-sm text-red-700">Failed to load app: {error}</p>
      </div>
    );
  }

  if (!data) return null;

  const nonPreviewEnvs = data.environments
    .filter((e) => e.envType !== "preview")
    .sort((a, b) => a.order - b.order || a.envName.localeCompare(b.envName));
  const previewEnvs = data.environments.filter((e) => e.envType === "preview");

  // Each preview belongs to the stable env it clones (its base env); previews
  // with an unknown/empty base env (older ones) fall back to the first stable
  // env. The env-scoped tabs (incl. Previews) show only the previews of the env
  // in context — never previews belonging to another env.
  const defaultBaseEnv = nonPreviewEnvs[0]?.envName;
  const knownEnvNames = new Set(nonPreviewEnvs.map((e) => e.envName));
  const baseEnvOf = (p: AppEnvironmentSummary): string | undefined => {
    const declared = p.preview?.baseEnv;
    return declared && knownEnvNames.has(declared) ? declared : defaultBaseEnv;
  };
  // The base env in context: the selected stable env, or the base env of the
  // selected preview.
  const selectedEnvObj = data.environments.find(
    (e) => e.envName === selectedEnvName,
  );
  const currentBaseEnv =
    selectedEnvObj?.envType === "preview"
      ? baseEnvOf(selectedEnvObj)
      : (selectedEnvName ?? defaultBaseEnv);
  const visiblePreviewEnvs = previewEnvs.filter(
    (p) => baseEnvOf(p) === currentBaseEnv,
  );

  // The embedded summary from the app response; used as a fallback.
  const currentEnvSummary =
    data.environments.find((e) => e.envName === selectedEnvName) ?? null;
  // Prefer the freshly-fetched env detail when available; fall back to summary.
  const currentEnv: AppEnvironmentSummary | null =
    selectedEnvDetail?.envName === selectedEnvName
      ? selectedEnvDetail
      : currentEnvSummary;
  const overallStatus = overallPhase(data.environments);
  const primaryUrl = currentEnv?.urls?.[0];
  const stableEnvNames = nonPreviewEnvs.map(e => e.envName);
  const eligible = (data.components ?? []).filter(c => c.enabledInPreview).map(c => c.name);
  const baseEnv = previewBaseEnv || defaultBaseEnv || "";
  const lookupName = previewLookupName(previewName);
  const existingLease = (release?.previews ?? data.environments)
    .find(e => e.envType === "preview" && e.envName === lookupName)?.preview?.lease;
  const storageRows = release && showPreviewForm
    ? previewDependencies(data, baseEnv, existingLease?.services ?? previewServices ?? eligible, existingLease) : [];
  const storageBlocked = storageRows.some(row => !row.mode);

  return (
    <ArgoLinks project={data.project} app={data.name} env={release ? undefined : currentEnv?.envName}>
    <div className="app-details space-y-5">
      {!release && <>
      {/* Breadcrumb */}
      <nav className="flex items-center gap-1.5 text-sm text-gray-400">
        <Link to="/" className="hover:text-gray-600">
          Dashboard
        </Link>
        <span>/</span>
        <Link to={`/projects/${project}`} className="hover:text-gray-600">
          {project}
        </Link>
        <span>/</span>
        <span className="text-gray-600">{appName}</span>
      </nav>

      </>}
      {/* App header */}
      <div className="app-details-heading flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        {release?.previewsOnly && <h2>Preview environments</h2>}
        {!release && <div className="min-w-0">
          <div className="flex items-center gap-3">
            <h1 className="truncate text-2xl font-semibold text-gray-900">
              {data.displayName ?? data.name}
            </h1>
            <StatusBadge status={overallStatus} size="lg" />
            <MigrateProject key={project + "/" + data.name} scope={project!} name={data.name} />
          </div>
          <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-gray-500">
            {(data.components?.length ?? 0) > 1 ? (
              // Composed app: a single template link would be misleading (it's
              // just the primary). Show the composed makeup; per-component
              // templates are listed in the Components section below.
              <span className="inline-flex items-center gap-2">
                <span className="rounded-full bg-indigo-50 px-2 py-0.5 text-xs font-medium text-indigo-600">
                  composed
                </span>
                <span className="text-gray-500">
                  {data.components?.length} components
                </span>
              </span>
            ) : (
              <Link
                to={`/templates/${encodeURIComponent(data.template.name)}`}
                className="inline-flex items-center gap-1 font-mono text-gray-600 hover:text-gray-900"
              >
                {data.template.name}
                {data.template.version && (
                  <span className="text-gray-400">v{data.template.version}</span>
                )}
              </Link>
            )}
            {/* Outside the composed/single branch on purpose: a composed app's
                components can each be behind, and used to get no affordance. */}
            {(() => {
              // Count for the environment selected in the pipeline bar (its
              // effective versions), falling back to the app-wide count.
              const chipEnv =
                currentEnv && currentEnv.envType !== "preview"
                  ? currentEnv.envName
                  : (nonPreviewEnvs[0]?.envName ?? null);
              const count =
                (chipEnv ? data.envUpgradesAvailable?.[chipEnv] : undefined) ?? data.upgradesAvailable ?? 0;
              if (count <= 0) return null;
              const behindComp = data.components?.find((c) =>
                chipEnv && c.envUpgradeAvailable?.[chipEnv] !== undefined
                  ? c.envUpgradeAvailable[chipEnv]
                  : c.upgradeAvailable,
              );
              const where = chipEnv ? ` in ${chipEnv}` : "";
              return (
                <button
                  type="button"
                  onClick={() => setShowUpgradeDialog(true)}
                  className="inline-flex items-center gap-1 rounded-full border border-amber-300 bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-800 hover:bg-amber-100"
                  title={
                    count === 1
                      ? `A newer template version is available${where}`
                      : `${count} components have newer template versions${where}`
                  }
                >
                  {(data.components?.length ?? 0) > 1 && count > 1
                    ? `${count} template upgrades${where}`
                    : `upgrade → v${behindComp?.latestVersion ?? data.templateLatestVersion}${where}`}
                </button>
              );
            })()}
            {data.description && (
              <span className="text-gray-400">{data.description}</span>
            )}
          </div>
        </div>}

        {/* Quick actions */}
        <div className="flex flex-shrink-0 flex-wrap gap-2">
          {!release?.previewsOnly && <>
          {release && upgradeRows.length > 0 && (
            <button className="rounded-lg border border-slate-200 bg-white px-3 py-2 text-sm font-medium" onClick={() => setShowUpgradeDialog(true)}>Manage template versions</button>
          )}
          {primaryUrl && (
            <a
              href={primaryUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1.5 rounded-lg border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 shadow-sm transition-colors hover:bg-gray-50"
            >
              {icons.externalLink}
              {release ? "Open endpoint" : "Open app"}
            </a>
          )}
          {!release && <ArgoLink />}
          </>}
          {/* No Logs button here — the Logs tab is the one way to logs. */}
          <button
            onClick={() => {
              setShowPreviewForm(true);
              setPreviewName("");
              setPreviewHours("");
              setPreviewPullRequest("");
              setPreviewImageTag("");
              setPreviewBaseEnv("");
              setPreviewServices(release?.previewService ? [release.previewService] : undefined);
              setPreviewError(null);
            }}
            disabled={previewSubmitting || data?.previewsEnabled === false}
            className={release?.previewsOnly ? "pw-btn pw-main disabled:opacity-50" : "inline-flex items-center gap-1.5 rounded-lg border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 shadow-sm transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"}
            title={
              data?.previewsEnabled === false
                ? "Enable previews in Configure Service → Settings"
                : "Create preview environment"
            }
          >
            {icons.branch}
            {release?.previewsOnly ? "Create preview" : "Preview"}
          </button>
          {!release?.previewsOnly && <>
          <button
            onClick={async () => {
              if (!project || !appName || syncState === "syncing") return;
              setSyncState("syncing");
              setSyncError(null);
              try {
                await syncApp(project, appName);
                setSyncState("success");
                toast.success("Synced to Git", {
                  description: "ArgoCD will pick up the latest changes shortly.",
                });
                void checkDrift(true);
                setTimeout(() => setSyncState("idle"), 3000);
              } catch (err) {
                const msg = err instanceof Error ? err.message : "Sync failed";
                setSyncError(msg);
                setSyncState("error");
                toast.error("Sync to Git failed", { description: msg });
              }
            }}
            disabled={syncState === "syncing"}
            className={`inline-flex items-center gap-1.5 rounded-lg border px-3.5 py-2 text-sm font-medium shadow-sm transition-colors disabled:opacity-60 ${
              syncState === "success"
                ? "border-emerald-200 bg-emerald-50 text-emerald-700"
                : syncState === "error"
                  ? "border-red-200 bg-red-50 text-red-700 hover:bg-red-100"
                  : "border-gray-200 bg-white text-gray-700 hover:bg-gray-50"
            }`}
            title="Re-publish this app to the gitops repo so ArgoCD picks it up"
          >
            {syncState === "syncing"
              ? icons.spinner
              : icons.cloudArrowUp}
            {syncState === "syncing"
              ? "Syncing…"
              : syncState === "success"
                ? "Synced ✓"
                : "Sync to Git"}
          </button>
          {(() => {
            // Direct-delivery apps have no promotion — each env deploys from values.
            if (data.deliveryMode === "direct") return null;
            const promotion = getPromoteTarget(currentEnv, data.environments, data.cd?.promotionSources ?? (data.cd?.releaseValidationEnvironment ? {} : undefined));
            if (!promotion) return null;
            // Nothing deployed in the source env yet — there's nothing to
            // promote and the endpoint would refuse; don't invite the click.
            const sourceEnv = data.environments.find(
              (e) => e.envName === promotion.source,
            );
            if (!sourceEnv?.release?.tag) {
              return (
                <button
                  disabled
                  className="inline-flex cursor-not-allowed items-center gap-1.5 rounded-lg bg-gray-200 px-3.5 py-2 text-sm font-medium text-gray-400 shadow-sm"
                  title={`Deploy to ${promotion.source} first — nothing to promote yet`}
                >
                  {icons.rocket}
                  Promote to {promotion.target}
                </button>
              );
            }
            // A pinned target is frozen — promotion is paused until it's unpinned.
            const targetEnv = data.environments.find((e) => e.envName === promotion.target);
            if (targetEnv?.pinnedTag) {
              return (
                <button
                  disabled
                  className="inline-flex cursor-not-allowed items-center gap-1.5 rounded-lg bg-gray-200 px-3.5 py-2 text-sm font-medium text-gray-400 shadow-sm"
                  title={`${promotion.target} is pinned to ${targetEnv.pinnedFrom || targetEnv.pinnedTag}; unpin it first`}
                >
                  {icons.rocket}
                  Promote to {promotion.target}
                </button>
              );
            }
            return (
              <button
                onClick={() => {
                  setPromoteSource(promotion.source);
                  setPromoteTarget(promotion.target);
                  setPromoteFreight("");
                  setPromoteError(null);
                  setPromoteResult(null);
                  setCandidatesLoading(true);
                  rollout.reset();
                  setShowPromoteModal(true);
                }}
                className="inline-flex items-center gap-1.5 rounded-lg bg-gray-900 px-3.5 py-2 text-sm font-medium text-white shadow-sm transition-colors hover:bg-gray-700"
                title={`Promote from ${promotion.source} to ${promotion.target}`}
              >
                {icons.rocket}
                Promote to {promotion.target}
              </button>
            );
          })()}
          <button
            className="rounded-lg border border-red-300 px-3.5 py-2 text-sm font-medium text-red-700 hover:bg-red-50"
            onClick={openDeleteConfirmation}
          >
            {data.legacyService ? "Delete service" : "Delete app"}
          </button>
          </>}
        </div>
      </div>
      {syncState === "error" && syncError && (
        <div className="flex items-start gap-3 rounded-lg border border-red-200 bg-red-50 px-4 py-3">
          <svg
            className="mt-0.5 h-4 w-4 flex-shrink-0 text-red-500"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            strokeWidth={2}
          >
            <path
              strokeLinecap="round"
              strokeLinejoin="round"
              d="M12 9v3.75m9-.75a9 9 0 1 1-18 0 9 9 0 0 1 18 0Zm-9 3.75h.008v.008H12v-.008Z"
            />
          </svg>
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium text-red-700">Sync to Git failed</p>
            <p className="mt-0.5 text-xs text-red-600">{syncError}</p>
          </div>
          <button
            onClick={() => { setSyncState("idle"); setSyncError(null); }}
            className="flex-shrink-0 text-red-400 hover:text-red-600"
            aria-label="Dismiss"
          >
            <svg className="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={2}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M6 18 18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
      )}

      {release && !release.previewsOnly && <PinControls project={data.project} app={data.name} currentEnv={currentEnv} environments={data.environments} isDirect={data.deliveryMode === "direct"} onChanged={async () => release.onChanged()} />}
      {/* Preview form */}
      {showPreviewForm && (
        <div className="rounded-xl border border-indigo-200 bg-indigo-50/50 p-5">
          <div className="flex items-start gap-3">
            <div className="flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-lg bg-indigo-100 text-indigo-600">
              {icons.branch}
            </div>
            <div className="min-w-0 flex-1">
              <h3 className="text-sm font-medium text-gray-900">
                Create preview environment
              </h3>
              <p className="mt-0.5 text-xs text-gray-500">
                {release ? "Create an isolated namespace using the base environment’s cluster, configuration and secrets, then apply preview overrides." : <>Deploy <span className="font-medium">{appName}</span> to an
                isolated preview namespace. It clones the base env's cluster,
                config and secrets, then applies this app's preview overrides
                (Values dropdown + Variables → "Preview band").</>}
              </p>
              <fieldset disabled={previewSubmitting}>
              <form
                className="mt-3 flex flex-wrap items-end gap-2"
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (previewSubmitting || !previewName.trim() || !project || !appName || storageBlocked) return;
                  if (!existingLease && previewServices?.length===0) {setPreviewError("Select at least one service.");return;}
                  setPreviewSubmitting(true);
                  setPreviewError(null);
                  try {
                    const overrides = release?.canManage && !existingLease
                      ? readOverrides(e.currentTarget, previewServices ?? eligible)
                      : undefined;
                    const request = {
                      name: previewName.trim(),
                      duration: previewHours ? previewHours+"h" : undefined,
                      services: existingLease?.services ?? previewServices,
                      overrides: overrides && Object.keys(overrides).length ? overrides : undefined,
                      pullRequest: previewPullRequest ? Number(previewPullRequest) : undefined,
                      // Omit baseEnv to default to the first stable env (staging).
                      baseEnv: previewBaseEnv || undefined,
                      // Omit imageTag to inherit the base env's image.
                      imageTag: previewImageTag.trim() || undefined,
                    };
                    if (release) await createProjectPreview(release.projectId, request);
                    else await createAppPreview(project, appName, request);
                    setShowPreviewForm(false);
                    toast.success("Preview created", {
                      description: `Preview environment "${previewName.trim()}" is being provisioned.`,
                    });
                    if (release) release.onChanged();
                    else navigate("/previews");
                  } catch (err) {
                    const msg = err instanceof Error ? err.message : "Failed to create";
                    setPreviewError(msg);
                    toast.error("Failed to create preview", { description: msg });
                  } finally {
                    setPreviewSubmitting(false);
                  }
                }}
              >
                {release && <fieldset className="flex w-full flex-wrap items-center gap-3 text-sm">
                  <legend className="mb-2 font-medium">Services sharing this preview lease</legend>
                  {eligible.map(name=><label className="flex items-center gap-1" key={name}>
                    <input type="checkbox" disabled={!!existingLease} checked={(existingLease?.services ?? previewServices)?.includes(name)??true} onChange={e=>{
                      const active=previewServices??eligible;
                      setPreviewServices(e.target.checked?[...active,name]:active.filter(n=>n!==name));
                    }}/>{name}</label>)}
                  <label>Lease hours <input type="number" min="1" max={release.previewPolicy?.maxHours} placeholder={String(release.previewPolicy?.defaultHours??8)} value={previewHours} onChange={e=>setPreviewHours(e.target.value)} className="w-24 rounded border p-1"/></label>
                  <small>Redeploying preserves the current expiry.</small>
                </fieldset>}
                {release?.canManage && (existingLease
                  ? <p className="w-full text-sm">This preview already exists. Use Redeploy on its card to edit overrides.</p>
                  : <PreviewExceptions services={previewServices ?? eligible}/>)}
                {release && <PreviewDependencies rows={storageRows} existing={!!existingLease} />}
                <div className="flex-1">
                  <label
                    htmlFor="preview-name"
                    className="mb-1 block text-xs font-medium text-gray-700"
                  >
                    Preview name
                  </label>
                  <input
                    id="preview-name"
                    type="text"
                    value={previewName}
                    onChange={(e) => setPreviewName(e.target.value)}
                    placeholder="pr-42"
                    pattern="[a-z][a-z0-9-]*[a-z0-9]"
                    required
                    className="w-full rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-900 placeholder-gray-400 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                  />
                </div>
                {(() => {
                  if (stableEnvNames.length === 0) return null;
                  return (
                    <div>
                      <label
                        htmlFor="preview-base-env"
                        className="mb-1 block text-xs font-medium text-gray-700"
                      >
                        Base env
                      </label>
                      <select
                        id="preview-base-env"
                        value={baseEnv}
                        onChange={(e) => setPreviewBaseEnv(e.target.value)}
                        className="rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-900 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                      >
                        {stableEnvNames.map((name) => (
                          <option key={name} value={name}>
                            {name}
                          </option>
                        ))}
                      </select>
                    </div>
                  );
                })()}
                <div>
                  <label
                    htmlFor="preview-image-tag"
                    className="mb-1 block text-xs font-medium text-gray-700"
                  >
                    Image tag <span className="text-gray-400">(optional)</span>
                  </label>
                  <input
                    id="preview-image-tag"
                    type="text"
                    value={previewImageTag}
                    onChange={(e) => setPreviewImageTag(e.target.value)}
                    placeholder="inherit base env"
                    className="w-40 rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-900 placeholder-gray-400 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                  />
                </div>
                <div>
                  <label htmlFor="preview-pull-request" className="mb-1 block text-xs font-medium text-gray-700">GitHub PR <span className="text-gray-400">(optional)</span></label>
                  <input id="preview-pull-request" type="number" min="1" step="1" value={previewPullRequest} onChange={e => setPreviewPullRequest(e.target.value)} placeholder="42" className="w-24 rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm" />
                </div>
                <button
                  type="submit"
                  disabled={previewSubmitting || !previewName.trim() || storageBlocked}
                  className="rounded-md bg-indigo-600 px-4 py-1.5 text-sm font-medium text-white transition-colors hover:bg-indigo-700 disabled:opacity-50"
                >
                  {previewSubmitting ? "Creating…" : "Create"}
                </button>
                <button
                  type="button"
                  onClick={() => setShowPreviewForm(false)}
                  className="rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-50"
                >
                  Cancel
                </button>
              </form>
              </fieldset>
              {previewSubmitting && <div className="mt-3">
                <PreviewProgress action={existingLease ? "Redeploying" : "Creating"} name={previewName.trim()} />
              </div>}
              {previewError && (
                <p className="mt-2 text-xs text-red-600">{previewError}</p>
              )}
            </div>
          </div>
        </div>
      )}

      {/* Promote modal */}
      {showPromoteModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
          <div className="mx-4 w-full max-h-[92dvh] overflow-y-auto max-w-4xl rounded-2xl bg-white p-6 shadow-xl">
            {promoteResult ? (
              <PromoteSuccessView
                result={promoteResult}
                promoteTarget={promoteTarget}
                project={project}
                app={appName}
                onDone={() => {
                  setShowPromoteModal(false);
                  if (!release && promoteTarget) setSelectedEnvName(promoteTarget);
                }}
              />
            ) : (
              <>
                <div className="mb-4 flex h-10 w-10 items-center justify-center rounded-full bg-gray-100 text-gray-600">
                  {icons.rocket}
                </div>
                <h3 className="text-lg font-semibold text-gray-900">
                  {rollout.review ? "Review promotion" : "Promote " + appName}
                </h3>
                <p className="mt-1 text-sm text-gray-500">
                  {'Promote this project from'}{" "}
                  <span className="font-medium capitalize">{promoteSource}</span>{" "}
                  to{" "}
                  <span className="font-medium capitalize">{promoteTarget}</span>
                  .
                </p>

                <div className="mt-4 grid items-start gap-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
                <div className="min-w-0">
                {/* Source → target visual */}
                <div className="mt-4 flex items-center gap-3">
                  <div className="flex-1 rounded-lg border border-gray-200 bg-gray-50 px-3 py-2 text-center">
                    <p className="text-xs text-gray-400">From</p>
                    <p className="font-medium capitalize text-gray-900">
                      {promoteSource}
                    </p>
                  </div>
                  <svg
                    className="h-4 w-4 flex-shrink-0 text-gray-400"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    strokeWidth={2}
                  >
                    <path
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      d="M13.5 4.5 21 12m0 0-7.5 7.5M21 12H3"
                    />
                  </svg>
                  <div className="flex-1 rounded-lg border border-emerald-200 bg-emerald-50 px-3 py-2 text-center">
                    <p className="text-xs text-emerald-600">To</p>
                    <p className="font-medium capitalize text-emerald-700">
                      {promoteTarget}
                    </p>
                  </div>
                </div>

                {release && <>
                  <ReleaseTargets env={data.environments.find(e => e.envName === promoteSource)} />
                  <ReleaseTargets env={data.environments.find(e => e.envName === promoteTarget)} />
                </>}
                {verifiedPromotionAvailable && <label className="mt-4 block text-sm">
                  Verified release
                  <select className="mt-1 w-full rounded border px-3 py-2" value={promoteFreight}
                    onChange={(event) => setPromoteFreight(event.target.value)} disabled={rollout.review || promoteSubmitting || candidatesLoading}>
                    {promotionCandidates.length === 0 && <option value="">{candidatesLoading ? "Loading verified releases…" : promoteError ? "Release verification unavailable" : "No verified releases available"}</option>}
                    {release && promotionCandidates.length > 0 && <option value="" disabled>Select a verified release</option>}
                    {promotionCandidates.map(release => <option key={release} value={release}>{candidateLabels[release] ?? release}</option>)}
                  </select>
                  <span className="mt-1 block text-xs text-slate-500">Promotes this release without changing the upstream environment. Verification is checked again when submitted.</span>
                </label>}
                </div>
                <fieldset className="mt-4 min-w-0" disabled={promoteSubmitting}>{rollout.panel ?? <p className="text-sm text-slate-500">Using configured deployment targets for {promoteTarget}.</p>}</fieldset>
                </div>
                {promoteError && (
                  <div className="mt-3 rounded-md bg-red-50 px-3 py-2">
                    <p className="text-sm text-red-700">{promoteError}</p>
                  </div>
                )}
                <div className="mt-6 flex gap-3">
                  <button
                    onClick={async () => {
                      if (!project || !appName || !promoteTarget) return;
                      if (!rollout.review) {rollout.show(true); return;}
                      setPromoteSubmitting(true);
                      setPromoteError(null);
                      try {
                        const result = await promoteApp(project, appName, {
                          targetEnvironment: promoteTarget,
                          targets: rollout.targets,
                          freight: promoteFreight.trim() || undefined,
                        });
                        setPromoteResult(result);
                        release?.onChanged();
                        if (result.kargoPromotion) {
                          toast.info("Kargo promotion initiated", {
                            description: `Promoting to ${promoteTarget} — tracking phase…`,
                          });
                        } else {
                          toast.success("Promotion succeeded", {
                            description: `${appName} promoted to ${promoteTarget}.`,
                          });
                        }
                      } catch (err) {
                        const msg = err instanceof Error ? err.message : "Promotion failed";
                        setPromoteError(msg);
                        toast.error("Promotion failed", { description: msg });
                      } finally {
                        setPromoteSubmitting(false);
                      }
                    }}
                    disabled={rollout.invalid || (rollout.review && rollout.needsConfirmation) || promoteSubmitting || !promoteTarget || candidatesLoading || (verifiedPromotionAvailable && !promoteFreight)}
                    className="flex-1 rounded-lg bg-blue-700 py-2 text-sm font-medium text-white transition-colors hover:bg-blue-800 disabled:opacity-50"
                  >
                    {promoteSubmitting ? "Promoting…" : !rollout.review ? "Review promotion" : `Promote to ${promoteTarget}`}
                  </button>
                  <button
                    onClick={() => rollout.review ? rollout.show(false) : setShowPromoteModal(false)}
                    disabled={promoteSubmitting}
                    className="flex-1 rounded-lg border border-gray-300 bg-white py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:opacity-50"
                  >
                    {rollout.review ? "Back" : "Cancel"}
                  </button>
                </div>
              </>
            )}
          </div>
        </div>
      )}

      {/* Template upgrade dialog — one row per component, because the pin lives
          per component and a composed app can mix templates entirely. */}
      {showUpgradeDialog && data && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
          <div className="mx-4 w-full max-w-2xl rounded-2xl bg-white p-6 shadow-xl">
            <h3 className="text-lg font-semibold text-gray-900">
              Upgrade template{upgradeRows.length > 1 ? "s" : ""}
            </h3>
            <p className="mt-1 text-sm text-gray-500">
              {upgradeRows.length > 1
                ? `Pick a version per component of ${appName} and re-publish. Each component renders from its own chart, so they upgrade independently.`
                : `Pin ${appName} to a different version and re-publish.`}{" "}
              ArgoCD will roll the new chart bytes out on its next sync.
            </p>
            <p className="mt-2 text-xs text-amber-700">
              No values migration is performed. A values key the new chart renamed
              or removed goes silently inert — check the chart's values before
              upgrading, and adjust the app's values via the existing flow. Pick a
              different <em>Template</em> to migrate a component onto another
              chart; you will see the overlay keys that chart does not know before
              confirming. Checking rows at their current version and pressing{" "}
              <em>Re-publish current</em> rewrites the repo from suparship's stored
              state — use it when the repo was edited or reverted directly.
            </p>

            {/* Scope: upgrades roll out env by env — the chosen env gets a
                per-env version pin; other envs keep running their version until
                they're upgraded too (pins fold together once all envs match). */}
            <div className="mt-3 flex items-center gap-2">
              <span className="text-xs font-medium uppercase tracking-wide text-gray-500">
                Apply to
              </span>
              <select
                value={upgradeEnv}
                onChange={(e) => setUpgradeEnv(e.target.value)}
                disabled={pendingRetemplates.length > 0}
                title={pendingRetemplates.length > 0 ? "A template migration applies to every environment" : undefined}
                className="rounded-md border border-gray-300 px-2 py-1 text-sm disabled:opacity-50"
              >
                {(data.environments ?? [])
                  .filter((e) => e.envType !== "preview")
                  .map((e) => (
                    <option key={e.envName} value={e.envName}>
                      {e.envName} only
                    </option>
                  ))}
                <option value="">all environments</option>
              </select>
              {upgradeEnv && (
                <span className="text-xs text-gray-400">
                  other environments keep their current version
                </span>
              )}
              {pendingRetemplates.length > 0 && (
                <span className="text-xs text-gray-400">
                  migrations apply to every environment
                </span>
              )}
            </div>

            {upgradeRows.length === 0 ? (
              <p className="mt-4 rounded-md bg-gray-50 px-3 py-2 text-sm text-gray-500">
                No component of this app uses a version-managed template.
              </p>
            ) : (
              <div className="mt-4 max-h-80 overflow-y-auto rounded-lg border border-gray-200">
                <table className="w-full text-sm">
                  <thead className="bg-gray-50 text-left text-xs uppercase tracking-wide text-gray-500">
                    <tr>
                      <th className="w-10 px-3 py-2">
                        <input
                          type="checkbox"
                          aria-label="Select all upgradable components"
                          checked={
                            upgradeRows.length > 0 &&
                            upgradeRows.every((r) => upgradeSelection[r.name])
                          }
                          onChange={(e) =>
                            setUpgradeSelection(
                              Object.fromEntries(
                                upgradeRows.map((r) => [r.name, e.target.checked]),
                              ),
                            )
                          }
                        />
                      </th>
                      <th className="px-3 py-2">Component</th>
                      <th className="px-3 py-2">Template</th>
                      <th className="px-3 py-2">Current</th>
                      <th className="px-3 py-2">Target</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-gray-100">
                    {upgradeRows.map((row) => (
                      <tr key={row.name}>
                        <td className="px-3 py-2">
                          <input
                            type="checkbox"
                            aria-label={`Upgrade ${row.name}`}
                            checked={!!upgradeSelection[row.name]}
                            onChange={(e) =>
                              setUpgradeSelection((s) => ({
                                ...s,
                                [row.name]: e.target.checked,
                              }))
                            }
                          />
                        </td>
                        <td className="px-3 py-2 font-medium text-gray-900">
                          {row.name}
                        </td>
                        <td className="px-3 py-2">
                          <select
                            aria-label={`Template for ${row.name}`}
                            className={`w-full rounded-md border px-2 py-1 text-xs shadow-sm focus:ring-1 ${
                              templateChoiceOf(row) !== row.template
                                ? "border-indigo-300 bg-indigo-50 text-indigo-900 focus:border-indigo-500 focus:ring-indigo-500"
                                : "border-gray-300 font-mono text-gray-600 focus:border-gray-500 focus:ring-gray-500"
                            }`}
                            value={templateChoiceOf(row)}
                            onChange={(e) => onTemplateChoice(row, e.target.value)}
                          >
                            {!retemplateCatalog.some((t) => t.name === row.template) && (
                              <option value={row.template}>{row.template}</option>
                            )}
                            {retemplateCatalog.map((t) => (
                              <option key={t.name} value={t.name}>
                                {t.title}
                                {t.source ? ` (${t.source})` : ""}
                                {t.name === row.template ? " — current" : ""}
                              </option>
                            ))}
                          </select>
                        </td>
                        <td className="px-3 py-2 font-mono text-xs text-gray-500">
                          {templateChoiceOf(row) !== row.template
                            ? `${row.template}@${envCurrentOf(row.name, row.current) || "?"}`
                            : envCurrentOf(row.name, row.current)
                              ? `v${envCurrentOf(row.name, row.current)}`
                              : "—"}
                        </td>
                        <td className="px-3 py-2">
                          <select
                            className="w-full rounded-md border border-gray-300 px-2 py-1 text-sm shadow-sm focus:border-gray-500 focus:ring-1 focus:ring-gray-500"
                            value={upgradeTargets[row.name] ?? row.current}
                            onChange={(e) =>
                              setUpgradeTargets((t) => ({
                                ...t,
                                [row.name]: e.target.value,
                              }))
                            }
                          >
                            {rowVersionsOf(row).map((v) => (
                              <option key={v.version} value={v.version}>
                                v{v.version}
                                {templateChoiceOf(row) === row.template &&
                                v.version === envCurrentOf(row.name, row.current)
                                  ? " (current)"
                                  : ""}
                              </option>
                            ))}
                          </select>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}

            {retemplateWarnings && retemplateWarnings.length > 0 && (
              <div className="mt-4 rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900">
                <p className="font-medium">
                  Some values overlays will go inert on the new chart
                </p>
                <p className="mt-1 text-xs text-amber-800">
                  These keys are set on the component but the target chart's
                  values do not define them. They are kept as-is; rename or
                  remove them in the values editor after migrating.
                </p>
                <ul className="mt-2 space-y-1">
                  {retemplateWarnings.map((w) => (
                    <li key={w.component || "(app)"} className="text-xs">
                      <span className="font-medium">{w.component || appName}:</span>{" "}
                      <span className="font-mono">{w.unknownValueKeys.join(", ")}</span>
                    </li>
                  ))}
                </ul>
              </div>
            )}

            <div className="mt-6 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setShowUpgradeDialog(false)}
                disabled={upgrading}
                className="rounded-md border border-gray-300 bg-white px-4 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={
                  upgrading ||
                  (pendingUpgrades.length === 0 && pendingRetemplates.length === 0 && checkedUnchanged.length === 0)
                }
                onClick={async () => {
                  if (!project || !appName) return;
                  setUpgrading(true);
                  try {
                    // Nothing moves but rows are checked at their current
                    // version: force a re-publish of the stored state.
                    if (pendingUpgrades.length === 0 && pendingRetemplates.length === 0 && checkedUnchanged.length > 0) {
                      await upgradeAppComponents(
                        project,
                        appName,
                        Object.fromEntries(checkedUnchanged.map((r) => [r.name, upgradeTargets[r.name] ?? r.current])),
                        upgradeEnv || undefined,
                        { force: true },
                      );
                      toast.success(`Re-published ${appName} from suparship's stored state`);
                      setShowUpgradeDialog(false);
                      const refreshed = await getApp(project, appName);
                      if (release) release.onChanged();
                      else setData(refreshed.app);
                      void checkDrift(true);
                      return;
                    }
                    if (pendingRetemplates.length > 0) {
                      const targets = Object.fromEntries(
                        pendingRetemplates.map((r) => [
                          r.name,
                          { template: r.template, version: r.target || undefined },
                        ]),
                      );
                      // First pass: dry run. Stop and show the inert-keys
                      // report; the next click (same state) migrates for real.
                      if (retemplateWarnings === null) {
                        const dry = await retemplateAppComponents(project, appName, targets, { dryRun: true });
                        const warns = dry.warnings.filter((w) => w.unknownValueKeys.length > 0);
                        if (warns.length > 0) {
                          setRetemplateWarnings(warns);
                          return;
                        }
                      }
                      const res = await retemplateAppComponents(project, appName, targets);
                      const one = res.components.length === 1 ? res.components[0] : undefined;
                      toast.success(
                        one
                          ? `Migrated ${one.name}: ${one.fromTemplate} → ${one.toTemplate}@${one.toVersion}`
                          : `Migrated ${res.components.length} components of ${appName}`,
                      );
                    }
                    if (pendingUpgrades.length === 0) {
                      setShowUpgradeDialog(false);
                      const refreshed = await getApp(project, appName);
                      if (release) release.onChanged();
                      else setData(refreshed.app);
                      return;
                    }
                    const res = await upgradeAppComponents(
                      project,
                      appName,
                      Object.fromEntries(
                        pendingUpgrades.map((r) => [r.name, r.target]),
                      ),
                      upgradeEnv || undefined,
                    );
                    const moved = res.components ?? [];
                    const only = moved.length === 1 ? moved[0] : undefined;
                    const scope = upgradeEnv ? ` in ${upgradeEnv}` : "";
                    toast.success(
                      only
                        ? `Upgraded ${only.name}${scope}: v${only.fromVersion ?? "?"} → v${only.toVersion}`
                        : `Upgraded ${moved.length} components of ${appName}${scope}`,
                    );
                    setShowUpgradeDialog(false);
                    // Refresh app detail so the pins reflect the new state.
                    const refreshed = await getApp(project, appName);
                    if (release) release.onChanged();
                      else setData(refreshed.app);
                  } catch (err) {
                    toast.error(err instanceof Error ? err.message : "Upgrade failed");
                  } finally {
                    setUpgrading(false);
                  }
                }}
                className="rounded-md bg-gray-900 px-4 py-2 text-sm font-medium text-white hover:bg-gray-800 disabled:opacity-50"
              >
                {upgrading
                  ? pendingRetemplates.length > 0
                    ? "Migrating…"
                    : "Upgrading…"
                  : pendingRetemplates.length > 0
                    ? retemplateWarnings && retemplateWarnings.length > 0
                      ? "Migrate anyway"
                      : pendingUpgrades.length > 0
                        ? `Migrate ${pendingRetemplates.length} & upgrade ${pendingUpgrades.length}`
                        : pendingRetemplates.length > 1
                          ? `Migrate ${pendingRetemplates.length} components`
                          : "Migrate"
                    : pendingUpgrades.length > 1
                      ? `Upgrade ${pendingUpgrades.length} components`
                      : pendingUpgrades.length === 0 && checkedUnchanged.length > 0
                        ? "Re-publish current"
                        : "Upgrade"}
              </button>
            </div>
          </div>
        </div>
      )}

      {!release && <>
      {/* Delete app confirmation modal */}
      {showDeleteConfirm && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
          <div className="mx-4 w-full max-w-md rounded-2xl bg-white p-6 shadow-xl">
            <div className="mb-4 flex h-10 w-10 items-center justify-center rounded-full bg-red-100 text-red-600">
              <svg className="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
                <path strokeLinecap="round" strokeLinejoin="round" d="m14.74 9-.346 9m-4.788 0L9.26 9m9.968-3.21c.342.052.682.107 1.022.166m-1.022-.165L18.16 19.673a2.25 2.25 0 0 1-2.244 2.077H8.084a2.25 2.25 0 0 1-2.244-2.077L4.772 5.79m14.456 0a48.108 48.108 0 0 0-3.478-.397m-12 .562c.34-.059.68-.114 1.022-.165m0 0a48.11 48.11 0 0 1 3.478-.397m7.5 0v-.916c0-1.18-.91-2.164-2.09-2.201a51.964 51.964 0 0 0-3.32 0c-1.18.037-2.09 1.022-2.09 2.201v.916m7.5 0a48.667 48.667 0 0 0-7.5 0" />
              </svg>
            </div>
            <h3 className="text-lg font-semibold text-gray-900">Delete {appName}</h3>
            <p className="mt-1 text-sm text-gray-500">
              {data.legacyService
                ? "This permanently removes the service from Suparship. Deployed resources stay in place."
                : "This permanently removes the app and its environments. Only verified, unchanged GitOps files will be removed. Argo CD may prune managed workloads."}
            </p>
            <p className="mt-3 text-sm text-gray-700">
              Type <span className="font-mono font-semibold text-gray-900">{appName}</span> to confirm.
            </p>
            <input
              type="text"
              value={deleteConfirmInput}
              onChange={(e) => setDeleteConfirmInput(e.target.value)}
              placeholder={appName}
              className="mt-2 w-full rounded-lg border border-gray-300 px-3 py-2 text-sm focus:border-red-400 focus:outline-none focus:ring-1 focus:ring-red-400"
              autoFocus
            />
            {deleteError && (
              <div className="mt-3 rounded-md bg-red-50 px-3 py-2">
                <p className="text-sm text-red-700">{deleteError}</p>
              </div>
            )}
            <div className="mt-6 flex gap-3">
              <button
                onClick={async () => {
                  if (!project || !appName || deleteConfirmInput !== appName) return;
                  setDeleting(true);
                  setDeleteError(null);
                  try {
                    await deleteApp(project, appName);
                    toast.success("App deleted", { description: `${appName} has been removed.` });
                    navigate(`/projects/${project}`);
                  } catch (err) {
                    const msg = err instanceof Error ? err.message : "Delete failed";
                    setDeleteError(msg);
                    toast.error("Failed to delete app", { description: msg });
                  } finally {
                    setDeleting(false);
                  }
                }}
                disabled={deleting || deleteConfirmInput !== appName}
                className="flex-1 rounded-lg bg-red-600 py-2 text-sm font-medium text-white transition-colors hover:bg-red-700 disabled:opacity-50"
              >
                {deleting ? "Deleting…" : data.legacyService ? "Delete service" : "Delete app"}
              </button>
              <button
                onClick={() => setShowDeleteConfirm(false)}
                disabled={deleting}
                className="flex-1 rounded-lg border border-gray-300 bg-white py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:opacity-50"
              >
                Cancel
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Rename app modal */}
      {showRename &&
        (() => {
          const trimmed = renameInput.trim();
          const validName = /^[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(trimmed);
          const canRename =
            !renaming && validName && trimmed !== appName;
          return (
            <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
              <div className="mx-4 w-full max-w-md rounded-2xl bg-white p-6 shadow-xl">
                <h3 className="text-lg font-semibold text-gray-900">
                  Rename {appName}
                </h3>
                <div className="mt-2 rounded-md bg-amber-50 px-3 py-2 text-xs text-amber-700">
                  Renaming recreates the app under the new name and tears down the
                  old one. If it's deployed it will briefly redeploy into a new
                  namespace, and <strong>app-level secrets must be re-entered</strong>{" "}
                  under the new name (they can't be migrated). Values that hardcode
                  the old name aren't rewritten.
                </div>
                <p className="mt-3 text-sm text-gray-700">New name</p>
                <input
                  type="text"
                  value={renameInput}
                  onChange={(e) => setRenameInput(e.target.value)}
                  placeholder="new-app-name"
                  className="mt-1 w-full rounded-lg border border-gray-300 px-3 py-2 text-sm font-mono focus:border-indigo-400 focus:outline-none focus:ring-1 focus:ring-indigo-400"
                  autoFocus
                />
                <p className="mt-1 text-xs text-gray-400">
                  Lowercase letters, digits and hyphens (DNS label), 2–63 chars,
                  starting with a letter.
                </p>
                {renameError && (
                  <div className="mt-3 rounded-md bg-red-50 px-3 py-2">
                    <p className="text-sm text-red-700">{renameError}</p>
                  </div>
                )}
                <div className="mt-6 flex gap-3">
                  <button
                    onClick={async () => {
                      if (!project || !appName || !canRename) return;
                      setRenaming(true);
                      setRenameError(null);
                      try {
                        await renameApp(project, appName, trimmed);
                        toast.success("App renamed", {
                          description: `${appName} → ${trimmed}`,
                        });
                        navigate(
                          `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(trimmed)}`,
                        );
                      } catch (err) {
                        const msg =
                          err instanceof Error ? err.message : "Rename failed";
                        setRenameError(msg);
                        toast.error("Failed to rename app", { description: msg });
                      } finally {
                        setRenaming(false);
                      }
                    }}
                    disabled={!canRename}
                    className="flex-1 rounded-lg bg-gray-900 py-2 text-sm font-medium text-white transition-colors hover:bg-gray-700 disabled:opacity-50"
                  >
                    {renaming ? "Renaming…" : "Rename app"}
                  </button>
                  <button
                    onClick={() => setShowRename(false)}
                    disabled={renaming}
                    className="flex-1 rounded-lg border border-gray-300 bg-white py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:opacity-50"
                  >
                    Cancel
                  </button>
                </div>
              </div>
            </div>
          );
        })()}

      {/* Tab bar — ABOVE the env widget: tabs partition the page, and the env
          widget belongs to the env-scoped tabs' content, not to the page
          chrome. Settings (app-level configuration) renders with no
          environment context at all. */}
      <div className="app-details-tabs border-b border-gray-200">
        <nav className="-mb-px flex flex-wrap items-center gap-x-6 gap-y-3">
          {TABS.map((tab) => (
            <button
              key={tab.id}
              aria-current={activeTab === tab.id ? "page" : undefined}
              onClick={() => setActiveTab(tab.id)}
              className={`pb-3 text-sm font-medium transition-colors ${
                activeTab === tab.id
                  ? "border-b-2 border-gray-900 text-gray-900"
                  : "text-gray-500 hover:text-gray-700"
              }`}
            >
              {tab.label}
            </button>
          ))}
          {/* Settings: the app-level configuration destination — right-aligned
              with a gear, set apart from the env-scoped runtime views. */}
          <button
            onClick={() => setActiveTab("settings")}
            className={`ml-auto inline-flex items-center gap-1.5 pb-3 text-sm font-medium transition-colors ${
              activeTab === "settings"
                ? "border-b-2 border-gray-900 text-gray-900"
                : "text-gray-500 hover:text-gray-700"
            }`}
          >
            <svg className="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M9.594 3.94c.09-.542.56-.94 1.11-.94h2.593c.55 0 1.02.398 1.11.94l.213 1.281c.063.374.313.686.645.87.074.04.147.083.22.127.325.196.72.257 1.075.124l1.217-.456a1.125 1.125 0 0 1 1.37.49l1.296 2.247a1.125 1.125 0 0 1-.26 1.431l-1.003.827c-.293.241-.438.613-.43.992a7.723 7.723 0 0 1 0 .255c-.008.378.137.75.43.991l1.004.827c.424.35.534.955.26 1.43l-1.298 2.247a1.125 1.125 0 0 1-1.369.491l-1.217-.456c-.355-.133-.75-.072-1.076.124a6.47 6.47 0 0 1-.22.128c-.331.183-.581.495-.644.869l-.213 1.281c-.09.543-.56.94-1.11.94h-2.594c-.55 0-1.019-.398-1.109-.94l-.213-1.281c-.062-.374-.312-.686-.644-.87a6.52 6.52 0 0 1-.22-.127c-.325-.196-.72-.257-1.076-.124l-1.217.456a1.125 1.125 0 0 1-1.369-.49l-1.297-2.247a1.125 1.125 0 0 1 .26-1.431l1.004-.827c.292-.24.437-.613.43-.991a6.932 6.932 0 0 1 0-.255c.007-.38-.138-.751-.43-.992l-1.004-.827a1.125 1.125 0 0 1-.26-1.43l1.297-2.247a1.125 1.125 0 0 1 1.37-.491l1.216.456c.356.133.751.072 1.076-.124.072-.044.146-.086.22-.128.332-.183.582-.495.644-.869l.214-1.28Z" />
              <path strokeLinecap="round" strokeLinejoin="round" d="M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z" />
            </svg>
            Settings
          </button>
        </nav>
      </div>

      {/* Environment pipeline bar: stable envs as pipeline nodes, previews as
          pills — the env selector for the runtime tabs below it. */}
      {activeTab !== "settings" && activeTab !== "variables" && activeTab !== "compare" && (
        <EnvPipelineBar
          project={project ?? ""}
          appName={appName ?? ""}
          nonPreviewEnvs={nonPreviewEnvs}
          promotionSources={data.cd?.promotionSources}
          previewEnvs={previewEnvs}
          selectedEnvName={selectedEnvName}
          onSelect={setSelectedEnvName}
          drift={drift}
          driftChecking={driftChecking}
          onCheckDrift={(refresh) => void checkDrift(refresh)}
        />
      )}

      {/* Tab panels */}
      {activeTab === "reviews" && <ChangeReviews key={`${data.project}/${data.name}/${currentEnv?.envName}`} project={data.project} app={data.name} environment={currentEnv?.envType === "preview" ? "" : currentEnv?.envName ?? ""} />}
      {activeTab === "compare" && <CompareEnvironments data={data} onSaved={async () => {const refreshed = await getApp(data.project, data.name); setData(refreshed.app);}} />}
      <div hidden={activeTab !== "overview"}><EditorVisibility value={activeTab === "overview"}>
        <OverviewTab
          key={`${data.project}/${data.name}`}
          data={data}
          currentEnv={currentEnv}
          project={data.project}
          onSaved={async () => {
            const refreshed = await getApp(data.project, data.name);
            setData(refreshed.app);
          }}
          onUpgrade={() => setShowUpgradeDialog(true)}
        />
      </EditorVisibility></div>
      <div hidden={activeTab !== "variables"}><EditorVisibility value={activeTab === "variables"}><EnvVarsTab key={`${data.project}/${data.name}`} project={data.project} appName={data.name} environments={data.environments} selectedEnvName={currentEnv?.envName ?? null} /></EditorVisibility></div>
      {activeTab === "deployments" && (
        <DeploymentsTab
          project={project ?? ""}
          appName={appName ?? ""}
          envName={selectedEnvName ?? data.environments.find((e) => e.envType !== "preview")?.envName ?? ""}
          onChanged={async () => {
            const refreshed = await getApp(project ?? "", appName ?? "");
            setData(refreshed.app);
          }}
        />
      )}
      {activeTab === "previews" && (
        <PreviewsTab
          previewEnvs={visiblePreviewEnvs}
          baseEnv={currentBaseEnv}
          onDeletePreview={handleDeletePreview}
        />
      )}
      {activeTab === "settings" && (
        <SettingsTab
          data={data}
          currentEnv={currentEnv}
          project={data.project}
          onSaved={async () => {
            const refreshed = await getApp(data.project, data.name);
            setData(refreshed.app);
          }}
          onRename={() => {
            setRenameInput("");
            setRenameError(null);
            setShowRename(true);
          }}
          onDelete={openDeleteConfirmation}
        />
      )}
      {activeTab === "logs" && (
        <LogsTab
          project={project ?? ""}
          appName={appName ?? ""}
          selectedEnvName={selectedEnvName ?? ""}
          components={data.components}
          environments={data.environments}
        />
      )}
      {activeTab === "traffic" && <TrafficTab />}
      </>}
    </div>
    </ArgoLinks>
  );
}

// ---------------------------------------------------------------------------
// Tab: Overview
// ---------------------------------------------------------------------------

// DiagnosticsPanel surfaces delivery problems (ArgoCD conditions/health,
// ExternalSecret errors) so an operator can see why an env is stuck or
// "not deployed" without leaving suparship. Renders nothing when healthy.
function DiagnosticsPanel({ diagnostics }: { diagnostics: Diagnostic[] }) {
  if (diagnostics.length === 0) return null;

  const sourceLabel = (s: string) =>
    s === "external-secrets"
      ? "Secrets"
      : s === "argocd" || s === "argocd-platform"
        ? "Delivery"
        : s;

  return (
    <div className="space-y-2">
      <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
        Diagnostics
      </h2>
      {diagnostics.map((d, i) => {
        const isError = d.level === "error";
        return (
          <div
            key={`${d.source}-${i}`}
            className={`rounded-lg border px-4 py-3 ${
              isError
                ? "border-red-200 bg-red-50"
                : "border-amber-200 bg-amber-50"
            }`}
          >
            <div className="flex items-center gap-2">
              <span
                className={`inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide ${
                  isError
                    ? "bg-red-100 text-red-700"
                    : "bg-amber-100 text-amber-700"
                }`}
              >
                {sourceLabel(d.source)}
              </span>
              {d.cluster && (
                <span className="inline-flex items-center rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[10px] font-medium text-gray-600">
                  {d.cluster}
                </span>
              )}
              <span
                className={`text-sm font-medium ${
                  isError ? "text-red-900" : "text-amber-900"
                }`}
              >
                {d.title}
              </span>
            </div>
            {d.detail && (
              <p className="mt-1 whitespace-pre-wrap break-words font-mono text-xs text-gray-600">
                {d.detail}
              </p>
            )}
            {d.hint && (
              <p
                className={`mt-2 text-xs ${
                  isError ? "text-red-800" : "text-amber-800"
                }`}
              >
                <span className="font-medium">Suggested fix: </span>
                {d.hint}
              </p>
            )}
          </div>
        );
      })}
    </div>
  );
}

// AppConfigEditor shows the app's template input Values (and display
// name/description) and lets a project_admin edit them inline. Saving PATCHes
// the app — re-validated server-side against the template's input schema — and
// re-publishes so values.yaml regenerates. Existing values are string-edited;
// non-string values (numbers/bools/objects) are shown read-only with a hint to
// keep the edit surface honest about what it round-trips.
// Disclosure is a small collapsible wrapper for advanced/secondary sections.
function Disclosure({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <div className="rounded-xl border border-gray-200 bg-white">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 px-5 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-400 hover:text-gray-600"
      >
        <svg
          className={`h-3.5 w-3.5 transition-transform ${open ? "rotate-90" : ""}`}
          fill="none"
          viewBox="0 0 24 24"
          stroke="currentColor"
          strokeWidth={2.5}
        >
          <path strokeLinecap="round" strokeLinejoin="round" d="m8.25 4.5 7.5 7.5-7.5 7.5" />
        </svg>
        {title}
      </button>
      {open && <div className="border-t border-gray-100 px-5 py-4">{children}</div>}
    </div>
  );
}

// LegacyConfigNotice surfaces structured config persisted by the old form
// (template input values / per-component config). It's frozen — still published
// by the backend but no longer editable here — shown read-only for discovery.
function LegacyConfigNotice({ data }: { data: AppDetailType }) {
  const hasValues = Object.keys(data.values ?? {}).length > 0;
  if (!hasValues) return null;

  const legacy = { values: data.values };

  return (
    <Disclosure title="Legacy structured config (read-only)">
      <p className="mb-2 text-xs text-gray-500">
        This app carries structured config from the older form. It's still applied
        at deploy but is no longer editable here — express changes as values
        overrides above. It will be migrated/cleared in a future step.
      </p>
      <pre className="max-h-72 overflow-auto rounded-lg bg-gray-50 p-3 font-mono text-xs text-gray-700">
        {JSON.stringify(legacy, null, 2)}
      </pre>
    </Disclosure>
  );
}

// AppValuesEditor edits the developer's override layers — the app-level base
// (rawValues, all envs) and per-environment overrides (envRawValues[env]) — and
// shows a read-only effective preview (chart ⊕ platform/env ⊕ overrides) computed
// by the backend, reflecting unsaved edits.
const BASE_SCOPE = "__base__";
// Reserved EnvironmentDefaults key for the preview band (values applied to every
// preview on top of its base env). Mirrors the backend's domain.PreviewOverrideKey.
const PREVIEW_SCOPE = "preview";

// ValuesLayers shows, read-only, the override layers that compose the effective
// values for the selected env in precedence order (low → high), each collapsible.
// Empty layers render a muted "inherits" note. The chart/canonical/stack
// sub-layers are folded into the template-effective and effective maps.
function ValuesLayers({
  envLabel,
  templateLayer,
  appBase,
  envOverride,
  envOverrideLabel,
  effective,
}: {
  envLabel: string;
  templateLayer: string;
  appBase: string;
  envOverride: string;
  envOverrideLabel: string;
  effective: string;
}) {
  const layers = [
    {
      n: 1,
      title: "Template & platform defaults",
      note: "read-only — chart defaults ⊕ template defaults ⊕ operator override",
      body: templateLayer,
    },
    { n: 2, title: "App base overrides", note: "all environments", body: appBase },
    {
      n: 3,
      title: `${envOverrideLabel} overrides`,
      note: "this environment, on top of the base",
      body: envOverride,
    },
    {
      n: 4,
      title: `Effective — ${envLabel || "selected env"} (as deployed)`,
      note: "everything merged, low → high",
      body: effective,
      open: true,
    },
  ];
  return (
    <div>
      <p className="mb-3 text-xs text-gray-400">
        How the values compose for{" "}
        <span className="font-medium">{envLabel || "the selected environment"}</span>,
        lowest → highest precedence. Read-only.{" "}
        <code className="font-mono">{"((…))"}</code> tokens resolve at deploy.
      </p>
      <div className="space-y-2">
        {layers.map((l) => (
          <details
            key={l.n}
            open={l.open}
            className="group rounded-lg border border-gray-200 bg-white"
          >
            <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-sm">
              <svg
                className="h-3.5 w-3.5 text-gray-400 transition-transform group-open:rotate-90"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                strokeWidth={2}
              >
                <path strokeLinecap="round" strokeLinejoin="round" d="m8.25 4.5 7.5 7.5-7.5 7.5" />
              </svg>
              <span className="flex h-5 w-5 items-center justify-center rounded bg-gray-100 text-xs font-medium text-gray-500">
                {l.n}
              </span>
              <span className="font-medium text-gray-800">{l.title}</span>
              <span className="text-xs text-gray-400">{l.note}</span>
            </summary>
            <div className="border-t border-gray-100 p-3">
              {l.body && l.body.trim() ? (
                <pre className="overflow-x-auto rounded bg-gray-50 p-3 font-mono text-xs text-gray-700">
                  {l.body}
                </pre>
              ) : (
                <p className="text-xs text-gray-400">— inherits (no overrides at this layer)</p>
              )}
            </div>
          </details>
        ))}
      </div>
    </div>
  );
}


export function AppValuesEditor({
  identity,
  data,
  project,
  currentEnvName,
  onSaved,
  composed = false,
}: {
  data: AppDetailType;
  project: string;
  currentEnvName: string | null;
  onSaved: () => Promise<void>;
  identity?: { project: string; service: string };
  // composed hides the app-level VALUES editor (inert for composed apps — each
  // component has its own values), while keeping the delivery/CD/images/previews
  // settings below it, which ARE app-level and apply to composed apps too.
  composed?: boolean;
}) {
  const envs = (data.environments ?? [])
    .filter((e) => e.envType !== "preview")
    .map((e) => e.envName);

  const [scope, setScope] = useState<string>(BASE_SCOPE);
  const [baseText, setBaseText] = useState("");
  const [envTexts, setEnvTexts] = useState<Record<string, string>>({});
  const [yamlError, setYamlError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [configVars, setConfigVars] = useState<ConfigVariables | null>(null);
  const [preview, setPreview] = useState<string>("");
  const [chartAvailable, setChartAvailable] = useState(true);
  // Read-only "Layers" view: the override layers that compose the effective values
  // for the selected env, lowest→highest precedence.
  const [view, setView] = useState<"edit" | "layers">("edit");
  const [templateLayer, setTemplateLayer] = useState<string>("");
  const [cdManaged, setCdManaged] = useState(false);
  const [autoPromote, setAutoPromote] = useState(false);
  const [validationEnvironment, setValidationEnvironment] = useState("");
  const [validationMode, setValidationMode] = useState<"persistent" | "ephemeral">("persistent");
  const [separateValidation, setSeparateValidation] = useState(false);
  const [verification, setVerification] = useState<Record<string, string>>({});
 const [validationPolicies,setValidationPolicies]=useState<Record<string,"retain"|"disposable">>({});
 const [validationValues,setValidationValues]=useState<Record<string,string>>({});
  const [cdSaving, setCdSaving] = useState(false);
  const [deliveryMode, setDeliveryMode] = useState("pipeline");
  const [deliverySaving, setDeliverySaving] = useState(false);
  // Per-env deploy opt-in for direct apps, keyed by env name. Seeded from each
  // env's effective `deploy`.
  const [deployEnvs, setDeployEnvs] = useState<Record<string, boolean>>({});
  const [deploySaving, setDeploySaving] = useState(false);
  // Org environments (for resolving each env's clusterRefs / active cluster).
  const [orgEnvs, setOrgEnvs] = useState<OrgEnvironment[]>([]);
  // Keep the values scope in step with the environment selected above: a preview
  // selects the shared preview band, a stable env selects its own overrides. So
  // the editor (and effective pane) reflect what you're looking at.
  useEffect(() => {
    if (!currentEnvName) return;
    const env = (data.environments ?? []).find((e) => e.envName === currentEnvName);
    if (env?.envType === "preview") setScope(PREVIEW_SCOPE);
    else if (env && envs.includes(env.envName)) setScope(env.envName);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentEnvName]);

  // Template & platform layer (read-only) for the Layers view — chart defaults ⊕
  // template defaults/env ⊕ operator override, scoped to the selected env (a
  // preview uses its base env, since it inherits that env's template values).
  useEffect(() => {
    if (view !== "layers" || !currentEnvName) return;
    const env = (data.environments ?? []).find((e) => e.envName === currentEnvName);
    const tEnv = env?.envType === "preview" ? env.preview?.baseEnv : currentEnvName;
    let cancelled = false;
    fetchTemplateEffectiveValues(data.template.name, tEnv || undefined)
      .then((res) => {
        if (!cancelled) setTemplateLayer(stringifyOverlay(res.values));
      })
      .catch(() => {
        if (!cancelled) setTemplateLayer("");
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [view, currentEnvName, data.template.name]);
  // Images discovered in the effective values (from the values preview below);
  // the user checks which ones Kargo manages.
  const [discoveredImages, setDiscoveredImages] = useState<TemplateImage[]>([]);
  // CD pull rules keyed by UNIQUE image repository (how Kargo watches). Seeded from
  // the app's saved bindings (or inherit-from-template declared defaults) and merged
  // with newly-discovered repos; see the seed effect below.
  const [imageRules, setImageRules] = useState<ImageRules>({});
  const seededDataRef = useRef<string>("");
  // Repos present in the FIRST discovery for this editor. A repo that shows up later
  // (values edited to point somewhere new) has no saved binding for the same reason a
  // brand-new component's does not — it never existed at save time, so it must inherit
  // the template default instead of reading as deliberately disabled. See knownRepos in
  // seedImageRules.
  const baselineReposRef = useRef<ReadonlySet<string> | null>(null);
  const [imagesSaving, setImagesSaving] = useState(false);

  const componentValidationConfigKey = JSON.stringify(data.components.map(c=>[c.name,c.stateful,c.releaseValidationDataPolicy,c.envValues]));
 const environmentConfigKey = JSON.stringify((data.environments ?? []).map(env => [env.envName, env.deploy]));
  // Health-only updates must not reset unsaved settings.

  useEffect(() => {
    setBaseText(stringifyOverlay(data.rawValues));
    const next: Record<string, string> = {};
    for (const env of envs) {
      next[env] = stringifyOverlay(data.envRawValues?.[env]);
    }
    // The preview band is keyed under the reserved "preview" env name.
    next[PREVIEW_SCOPE] = stringifyOverlay(data.envRawValues?.[PREVIEW_SCOPE]);
    setEnvTexts(next);
    setCdManaged(data.cd?.managed ?? false);
    setAutoPromote(data.cd?.autoPromote ?? false);
    setValidationEnvironment(data.cd?.releaseValidationEnvironment ?? "");
    setValidationMode(!data.cd?.releaseValidationEnvironment || data.cd?.releaseValidationMode === "ephemeral" ? "ephemeral" : "persistent");
    setSeparateValidation(Boolean(data.cd?.releaseValidationEnvironment));
    setValidationValues(Object.fromEntries(data.components.filter(c=>c.stateful && c.enabledInReleaseValidation !== false).map(c=>[c.name,stringifyOverlay(c.envValues?.[data.cd?.releaseValidationEnvironment || "release-validation"])])));
    setValidationPolicies(Object.fromEntries(data.components.filter(c=>c.stateful && c.enabledInReleaseValidation !== false).map(c=>[c.name,c.releaseValidationDataPolicy==="disposable"?"disposable":"retain"])));
    setVerification(Object.fromEntries(Object.entries(data.cd?.verification ?? {}).map(([env, names]) => [env, names.join(", ")])));
    setDeliveryMode(data.deliveryMode === "direct" ? "direct" : "pipeline");
    const de: Record<string, boolean> = {};
    for (const e of data.environments ?? []) {
      if (e.envType !== "preview") de[e.envName] = e.deploy;
    }
    setDeployEnvs(de);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data.rawValues, data.envRawValues, data.cd, data.previewsEnabled, data.deliveryMode, componentValidationConfigKey, environmentConfigKey]);

  // Seed the per-unique-image CD rules from the app's saved bindings (or
  // inherit-from-template declared defaults when none), grouped by repository. On a
  // saved-bindings change (after a save reloads the app) re-seed fully; on a
  // discovery-only change (values edited) just add newly-discovered repos so the
  // developer's in-progress rule edits aren't clobbered.
  const composedApp = (data.components?.length ?? 0) > 1;
  useEffect(() => {
    const savedTK = composedApp
      ? savedByTagKeyFromComponents(data.components ?? [])
      : savedByTagKeyFromApp(data.images);
    const seeded = seedImageRules(
      discoveredImages,
      savedTK,
      data.cd?.imagesConfigured,
      baselineReposRef.current ?? undefined,
    );
    const dataId = JSON.stringify([
      data.images ?? null,
      (data.components ?? []).map((c) => c.images ?? null),
    ]);
    setImageRules((cur) => {
      if (seededDataRef.current !== dataId) {
        seededDataRef.current = dataId;
        return seeded; // saved bindings changed → full re-seed
      }
      const next = { ...cur }; // discovered changed → add new repos, keep edits
      for (const repo of Object.keys(seeded)) {
        if (!(repo in next)) next[repo] = seeded[repo]!;
      }
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, discoveredImages, composedApp]);

  useEffect(() => {
    listConfigVariables(project)
      .then(setConfigVars)
      .catch(() => setConfigVars({ platform: [], vars: [] }));
  }, [project]);

  useEffect(() => {
    let cancelled = false;
    listOrgEnvironments()
      .then((res) => {
        if (!cancelled) setOrgEnvs(res.environments ?? []);
      })
      .catch(() => {
        /* org envs optional; the target-clusters picker just won't show */
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const activeText = scope === BASE_SCOPE ? baseText : (envTexts[scope] ?? "");
  function setActiveText(text: string) {
    if (scope === BASE_SCOPE) setBaseText(text);
    else setEnvTexts((cur) => ({ ...cur, [scope]: text }));
  }

  // The env whose effective values we preview: the selected scope env, else the
  // currently-viewed env, else the first env.
  const previewEnv =
    scope !== BASE_SCOPE ? scope : (currentEnvName ?? envs[0] ?? "");

  // Debounced effective-values preview, reflecting unsaved edits to both layers.
  useEffect(() => {
    if (!previewEnv) return;
    const baseParsed = parseYamlOverlay(baseText);
    const envParsed = parseYamlOverlay(envTexts[previewEnv] ?? "");
    if (baseParsed.error || envParsed.error) return; // keep last good preview
    const handle = setTimeout(() => {
      previewAppValues(project, data.name, previewEnv, {
        rawValues: baseParsed.value ?? {},
        envRawValues: { [previewEnv]: envParsed.value ?? {} },
      })
        .then((res) => {
          setPreview(stringifyOverlay(res.values));
          setChartAvailable(res.chartDefaultsAvailable);
          const imgs = res.discoveredImages ?? [];
          // First discovery establishes which repos the saved bindings could have
          // covered; anything appearing later is new (see baselineReposRef).
          if (baselineReposRef.current === null) {
            baselineReposRef.current = new Set(
              groupByRepo(imgs).map((g) => g.repository),
            );
          }
          setDiscoveredImages(imgs);
        })
        .catch(() => {
          /* leave last good preview */
        });
    }, 400);
    return () => clearTimeout(handle);
  }, [project, data.name, previewEnv, baseText, envTexts]);

  // Save covers EVERY edited scope in one request (one publish, one gitops
  // commit) — saving only the active scope silently discarded the other scopes'
  // edits when the post-save reload re-seeded their buffers.
  const valuesScopeLabel = (s: string) =>
    s === BASE_SCOPE ? "base" : s === PREVIEW_SCOPE ? "preview" : s;
  const persistedValuesFor = (s: string): Record<string, unknown> =>
    s === BASE_SCOPE
      ? ((data.rawValues as Record<string, unknown>) ?? {})
      : ((data.envRawValues?.[s] as Record<string, unknown>) ?? {});
  const textFor = (s: string) => (s === BASE_SCOPE ? baseText : (envTexts[s] ?? ""));
  const allValueScopes = [BASE_SCOPE, ...envs, PREVIEW_SCOPE];
  const dirtyValueScopes = allValueScopes.filter((s) => {
    const parsed = parseYamlOverlay(textFor(s));
    return parsed.error !== null || !deepEqual(parsed.value ?? {}, persistedValuesFor(s));
  });

  async function save() {
    const req: UpdateAppRequest = {};
    for (const s of dirtyValueScopes) {
      const parsed = parseYamlOverlay(textFor(s));
      if (parsed.error) {
        setYamlError(parsed.error);
        toast.error(`Invalid YAML in ${valuesScopeLabel(s)} — fix it before saving.`);
        return;
      }
      if (s === BASE_SCOPE) {
        req.rawValues = parsed.value ?? {};
      } else {
        req.envRawValues = { ...(req.envRawValues ?? {}), [s]: parsed.value ?? {} };
      }
    }
    if (!req.rawValues && !req.envRawValues) return;
    setSaving(true);
    const progress = toast.loading("Saving values — publishing to GitOps…");
    try {
      await updateApp(project, data.name, req);
      toast.success(
        `Values saved for ${dirtyValueScopes.map(valuesScopeLabel).join(", ")} and published to GitOps.`,
        { id: progress },
      );
      await onSaved();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to save values", {
        id: progress,
      });
    } finally {
      setSaving(false);
    }
  }

  const cdDirty =
 Object.entries(validationValues).some(([name,text])=>{const parsed=parseYamlOverlay(text);const component=data.components.find(c=>c.name===name);return parsed.error!==null || !deepEqual(parsed.value??{},component?.envValues?.[validationEnvironment||"release-validation"]??{});}) ||
 JSON.stringify(validationPolicies)!==JSON.stringify(Object.fromEntries(data.components.filter(c=>c.stateful && c.enabledInReleaseValidation !== false).map(c=>[c.name,c.releaseValidationDataPolicy==="disposable"?"disposable":"retain"]))) ||
    cdManaged !== (data.cd?.managed ?? false) ||
    autoPromote !== (data.cd?.autoPromote ?? false) ||
    (separateValidation ? validationEnvironment : "") !== (data.cd?.releaseValidationEnvironment ?? "") ||
    (separateValidation ? validationMode : "persistent") !== (data.cd?.releaseValidationMode || "persistent") ||
    JSON.stringify(verification) !== JSON.stringify(Object.fromEntries(Object.entries(data.cd?.verification ?? {}).map(([env, names]) => [env, names.join(", ")])));
  // Direct-delivery apps deploy each env from values — no Kargo, so the CD +
  // image-selection sections don't apply. Derived from the live selector so the
  // sections toggle as the user switches mode.
  const isDirect = deliveryMode === "direct";
  const deliveryDirty =
    deliveryMode !== (data.deliveryMode === "direct" ? "direct" : "pipeline");

  async function saveDelivery() {
    setDeliverySaving(true);
    try {
      await updateApp(project, data.name, { deliveryMode });
      toast.success(
        deliveryMode === "direct"
          ? "Switched to direct delivery — re-publishing (Kargo removed)."
          : "Switched to pipeline delivery — re-publishing.",
      );
      await onSaved();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to save delivery mode",
      );
    } finally {
      setDeliverySaving(false);
    }
  }

  // Stable envs in promotion order, for the per-env deploy toggles (direct apps).
  const stableEnvList = (data.environments ?? []).filter(
    (e) => e.envType !== "preview",
  );
  const deployDirty = stableEnvList.some(
    (e) => (deployEnvs[e.envName] ?? e.deploy) !== e.deploy,
  );

  async function saveDeployEnvs() {
    setDeploySaving(true);
    try {
      await updateApp(project, data.name, { deployEnvs });
      toast.success("Environment deployment updated — re-publishing.");
      await onSaved();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to update environments",
      );
    } finally {
      setDeploySaving(false);
    }
  }

  async function removeFromCluster(envName: string) {
    if (
      !window.confirm(
        `Remove ${data.name} from "${envName}"? This deletes its resources in that environment` +
          ` — for stateful apps (databases/caches) this destroys that environment's data. This cannot be undone.`,
      )
    ) {
      return;
    }
    try {
      await undeployAppEnv(project, data.name, envName);
      toast.success(`Removed from ${envName}.`);
      await onSaved();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to remove from cluster",
      );
    }
  }

  async function redeployEnv(envName: string) {
    try {
      await updateApp(project, data.name, { deployEnvs: { [envName]: true } });
      toast.success(
        `Re-enabled ${envName} — its Kargo stage is back. Promote to deploy it.`,
      );
      await onSaved();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to re-enable");
    }
  }

  async function saveCD() {
    const componentOverrides: Record<string,Record<string,unknown>>={};
 if(separateValidation && validationMode === "ephemeral") {
 for(const [name,text] of Object.entries(validationValues)) {
 const parsed=parseYamlOverlay(text);if(parsed.error){toast.error(`Invalid validation values for ${name}: ${parsed.error}`);return;}componentOverrides[name]=parsed.value??{};
 }
 }
    setCdSaving(true);
    const progress = toast.loading("Saving CD settings — publishing to GitOps…");
    try {
      await updateApp(project, data.name, { componentValidationPolicies: validationPolicies, ...(Object.keys(componentOverrides).length ? {envComponentValues:{[validationEnvironment]:componentOverrides}} : {}), cd: { managed: cdManaged, autoPromote, releaseValidationManaged: separateValidation && (data.cd?.releaseValidationManaged === true || !data.cd?.releaseValidationEnvironment), releaseValidationEnvironment: separateValidation ? validationEnvironment : "", releaseValidationMode: separateValidation ? validationMode : "persistent", verification: Object.fromEntries(Object.entries(verification).map(([env, names]) => [env, names.split(",").map(name => name.trim()).filter(Boolean)])) } });
      toast.success("CD settings saved and published to GitOps.", { id: progress });
      await onSaved();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to save CD settings",
        { id: progress },
      );
    } finally {
      setCdSaving(false);
    }
  }

  // Dirty = the edited rules differ from the saved baseline (re-seeded from the
  // persisted bindings), so Save enables only on an actual change.
  const missingImageBindings = composedApp
    ? missingComponentImageBindings(discoveredImages, imageRules, data.components ?? [])
    : [];
  const imagesDirty = (() => {
    if (missingImageBindings.length > 0) return true;
    const savedTK = composedApp
      ? savedByTagKeyFromComponents(data.components ?? [])
      : savedByTagKeyFromApp(data.images);
    return (
      JSON.stringify(imageRules) !==
      JSON.stringify(
        // Same knownRepos as the seed effect — otherwise a newly-appeared repo seeds
        // watched here but unwatched there and Save is stuck permanently enabled.
        seedImageRules(
          discoveredImages,
          savedTK,
          data.cd?.imagesConfigured,
          baselineReposRef.current ?? undefined,
        ),
      )
    );
  })();

  async function saveImages() {
    setImagesSaving(true);
    const progress = toast.loading("Saving CD images — publishing to GitOps…");
    try {
      if (composedApp) {
        await updateApp(project, data.name, {
          componentImages: imageRulesToComponentImages(
            discoveredImages,
            imageRules,
            (data.components ?? []).map((c) => c.name),
          ),
        });
      } else {
        await updateApp(project, data.name, {
          images: imageRulesToAppImages(discoveredImages, imageRules),
        });
      }
      toast.success("CD images saved and published to GitOps.", { id: progress });
      await onSaved();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to save CD images",
        { id: progress },
      );
    } finally {
      setImagesSaving(false);
    }
  }

  return (
    <div className="rounded-xl border border-gray-200 bg-white">
      {/* The composed (Settings) variant skips the card title — "Settings →
          General → SETTINGS" would say the same thing three times. */}
      <div
        className={
          composed
            ? "hidden"
            : "flex items-center justify-between border-b border-gray-100 px-5 py-3"
        }
      >
        <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
          {composed ? "Settings" : "Values"}
        </h2>
        {!composed && (
          <div className="flex items-center gap-2">
            {/* Edit (editable overrides) vs Layers (read-only precedence stack). */}
            <div className="flex rounded-md border border-gray-200 p-0.5 text-xs">
              {(["edit", "layers"] as const).map((v) => (
                <button
                  key={v}
                  onClick={() => setView(v)}
                  className={`rounded px-2 py-0.5 font-medium capitalize ${
                    view === v ? "bg-gray-900 text-white" : "text-gray-500 hover:text-gray-800"
                  }`}
                >
                  {v}
                </button>
              ))}
            </div>
            {view === "edit" && (
              <>
                <select
                  value={scope}
                  onChange={(e) => {
                    setScope(e.target.value);
                    setYamlError(null);
                  }}
                  className="rounded-md border border-gray-300 px-2 py-1 text-xs"
                >
                  {/* "•" marks scopes with unsaved edits — Save covers them all. */}
                  <option value={BASE_SCOPE}>
                    Base (all environments)
                    {dirtyValueScopes.includes(BASE_SCOPE) ? " •" : ""}
                  </option>
                  {envs.map((env) => (
                    <option key={env} value={env}>
                      {env} overrides{dirtyValueScopes.includes(env) ? " •" : ""}
                    </option>
                  ))}
                  {data.previewsEnabled && (
                    <option value={PREVIEW_SCOPE}>
                      preview overrides (all previews)
                      {dirtyValueScopes.includes(PREVIEW_SCOPE) ? " •" : ""}
                    </option>
                  )}
                </select>
                <button
                  onClick={save}
                  disabled={saving || yamlError !== null || dirtyValueScopes.length === 0}
                  className="rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
                >
                  {saving
                    ? "Saving…"
                    : dirtyValueScopes.length > 1
                      ? `Save (${dirtyValueScopes.length})`
                      : "Save"}
                </button>
              </>
            )}
          </div>
        )}
      </div>
      <div className="px-5 py-4">
        {!composed && view === "layers" && (
          <ValuesLayers
            envLabel={currentEnvName ?? previewEnv}
            templateLayer={templateLayer}
            appBase={stringifyOverlay(data.rawValues)}
            envOverride={activeText}
            envOverrideLabel={scope === PREVIEW_SCOPE ? "preview" : (currentEnvName ?? scope)}
            effective={preview}
          />
        )}
        {!composed && view === "edit" && (
        <>
        <p className="mb-3 text-xs text-gray-400">
          {scope === BASE_SCOPE
            ? "App-level overrides applied to every environment."
            : scope === PREVIEW_SCOPE
              ? "Overrides applied to every preview, layered on top of its base env."
              : `Overrides for ${scope}, layered on top of the base.`}{" "}
          Edit only what you override — empty inherits the chart and platform
          defaults. Reference{" "}
          <code className="font-mono">{"((platform.*))"}</code> /{" "}
          <code className="font-mono">{"((vars.*))"}</code> tokens.
        </p>
        <Suspense
          fallback={
            <div className="rounded-lg border border-gray-200 p-4 text-xs text-gray-400">
              Loading editor…
            </div>
          }
        >
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <ValuesEditor
              variableContext={serviceVariableContext(
                identity?.project ?? project, identity?.service ?? data.name, data.name,
                scope === BASE_SCOPE ? "" : scope, data.components?.length === 1 ? data.components[0]!.name : "",
              )}
              label={scope === BASE_SCOPE ? "Base overrides" : `${scope} overrides`}
              value={activeText}
              configVars={configVars}
              placeholder={
                "# e.g.\nresources:\n  requests:\n    cpu: 200m"
              }
              onChange={setActiveText}
              onValidChange={(_, err) => setYamlError(err)}
            />
            <div>
              <ValuesEditor
                label={
                  scope === PREVIEW_SCOPE
                    ? "Effective — preview (computed)"
                    : previewEnv
                      ? `Effective — ${previewEnv} (as deployed)`
                      : "Effective (as deployed)"
                }
                value={preview}
                readOnly
              />
              {!chartAvailable && (
                <p className="mt-1 text-xs text-gray-400">
                  Chart defaults aren't readable for this template; preview shows
                  the platform base + overrides only.
                </p>
              )}
              <p className="mt-1 text-xs text-gray-400">
                Chart defaults ⊕ platform base ⊕ overrides. Routing/cluster
                resolution and <code className="font-mono">{"((…))"}</code> tokens
                are resolved at deploy.
              </p>
            </div>
          </div>
        </Suspense>
        {yamlError && (
          <p className="mt-2 text-xs text-red-600">Invalid YAML: {yamlError}</p>
        )}
        </>
        )}

        <div className={composed ? "" : "mt-4 border-t border-gray-100 pt-4"}>
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium text-gray-700">Delivery mode</p>
              <select
                value={deliveryMode}
                onChange={(e) => setDeliveryMode(e.target.value)}
                className="mt-2 w-full max-w-md rounded-md border border-gray-300 px-2 py-1 text-sm"
              >
                <option value="pipeline">Pipeline (Kargo + promotion)</option>
                <option value="direct">Direct (deploy each env from values)</option>
              </select>
              <p className="mt-1 text-xs text-gray-400">
                {isDirect
                  ? "Each environment deploys straight from its values — no Kargo, no promotion. Switching to direct removes this app's Kargo resources on the next publish."
                  : "CI image promoted staging→prod via Kargo. Switch to direct for off-the-shelf software with a pinned image."}
              </p>
            </div>
            <button
              onClick={saveDelivery}
              disabled={deliverySaving || !deliveryDirty}
              className="shrink-0 rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
            >
              {deliverySaving ? "Saving…" : "Save"}
            </button>
          </div>
        </div>

        {isDirect && (
          <div className="mt-4 border-t border-gray-100 pt-4">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0 flex-1">
                <p className="text-sm font-medium text-gray-700">Environments</p>
                <p className="mt-1 text-xs text-gray-400">
                  The base env deploys by default; check higher envs to deploy
                  them. Unchecking stops updates but leaves a running env in place
                  — use "Remove from cluster" to delete it.
                </p>
                <div className="mt-3 space-y-2">
                  {stableEnvList.map((e) => (
                    <div
                      key={e.envName}
                      className="flex items-center justify-between gap-3 text-xs text-gray-600"
                    >
                      <label className="flex items-center gap-2">
                        <input
                          type="checkbox"
                          checked={deployEnvs[e.envName] ?? e.deploy}
                          onChange={(ev) =>
                            setDeployEnvs((cur) => ({
                              ...cur,
                              [e.envName]: ev.target.checked,
                            }))
                          }
                          className="h-4 w-4 rounded border-gray-300"
                        />
                        <span className="font-medium capitalize">
                          {e.envName}
                        </span>
                        {e.isBase && (
                          <span className="rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] font-medium text-indigo-600">
                            base
                          </span>
                        )}
                      </label>
                      {e.deploy && (
                        <button
                          onClick={() => removeFromCluster(e.envName)}
                          className="shrink-0 text-[11px] font-medium text-red-600 hover:text-red-800"
                        >
                          Remove from cluster
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              </div>
              <button
                onClick={saveDeployEnvs}
                disabled={deploySaving || !deployDirty}
                className="shrink-0 rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
              >
                {deploySaving ? "Saving…" : "Save"}
              </button>
            </div>
          </div>
        )}

        {!isDirect && (
          <div className="mt-4 border-t border-gray-100 pt-4">
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium text-gray-700">Environments</p>
              <p className="mt-1 text-xs text-gray-400">
                {'Remove this project from an environment'} above the base to take it out
                of the promotion pipeline — its workload is pruned and its Kargo
                stage is dropped, re-linking the chain. The base env can't be
                removed. Re-deploy to add it back, then promote.
              </p>
              <div className="mt-3 space-y-2">
                {stableEnvList.map((e) => (
                  <div
                    key={e.envName}
                    className="flex items-center justify-between gap-3 text-xs text-gray-600"
                  >
                    <span className="flex items-center gap-2">
                      <span className="font-medium capitalize">
                        {e.envName}
                      </span>
                      {e.isBase && (
                        <span className="rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] font-medium text-indigo-600">
                          base
                        </span>
                      )}
                      {!e.deploy && (
                        <span className="rounded bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium text-gray-500">
                          decommissioned
                        </span>
                      )}
                    </span>
                    {data.cd?.releaseValidationManaged && e.envName === "release-validation" ? <span className="text-xs text-gray-500">Managed by delivery settings</span> : !e.isBase &&
                      (e.deploy ? (
                        <button
                          onClick={() => removeFromCluster(e.envName)}
                          className="shrink-0 text-[11px] font-medium text-red-600 hover:text-red-800"
                        >
                          Remove from cluster
                        </button>
                      ) : (
                        <button
                          onClick={() => redeployEnv(e.envName)}
                          className="shrink-0 text-[11px] font-medium text-indigo-600 hover:text-indigo-800"
                        >
                          Re-deploy
                        </button>
                      ))}
                  </div>
                ))}
              </div>
            </div>
          </div>
        )}

        {orgEnvs.filter(o => (o.clusterRefs?.length ?? 0)>1 && stableEnvList.some(e=>e.envName===o.name)).map(o=>
          <div key={o.name} className="mt-4 border-t border-gray-100 pt-4">
            <TargetSettings app={data} env={o} reload={onSaved} />
          </div>
        )}

        {!isDirect && (
          <div className="mt-4 border-t border-gray-100 pt-4">
            <div className="space-y-4">
              <div className="min-w-0">
                <label className="flex items-center gap-2 text-sm font-medium text-gray-700">
                  <input
                    type="checkbox"
                    checked={cdManaged}
                    onChange={(e) => setCdManaged(e.target.checked)}
                    className="h-4 w-4 rounded border-gray-300"
                  />
                  Image tag managed by Kargo
                </label>
                <p className="mt-1 text-xs text-gray-400">
                  When enabled, Kargo owns the image tag: it commits the
                  discovered/promoted tag and re-publishing preserves it instead of
                  resetting to the value in your overrides. Leave the tag out of the
                  overrides above once this is on. Which images Kargo watches is set
                  under Images below.
                </p>
                <label className="mt-3 flex items-center gap-2 text-sm font-medium text-gray-700">
                  <input
                    type="checkbox"
                    checked={autoPromote}
                    onChange={(e) => setAutoPromote(e.target.checked)}
                    className="h-4 w-4 rounded border-gray-300"
                  />
                  Auto-promote to prod
                </label>
                <p className="mt-1 text-xs text-gray-400">
                  Promotes a verified release automatically after the upstream rollout and configured checks pass. A pinned source does not block releases already verified.
                </p>
                <label className="mt-4 flex items-center gap-2 text-sm font-medium text-gray-700">
                  <input type="checkbox" checked={separateValidation} onChange={event => { setSeparateValidation(event.target.checked); if (event.target.checked) { setCdManaged(true); if (!data.cd?.releaseValidationEnvironment) setValidationEnvironment("release-validation"); } }} />
                  Use a separate release validation environment
                </label>
                <p className="mt-1 text-xs text-gray-500">Optional. Keep new releases moving while staging is pinned. Choose whether validation workloads stay running between releases.</p>
                {separateValidation && (
                  <div className="mt-2 space-y-2">
                    {data.cd?.releaseValidationEnvironment && !data.cd?.releaseValidationManaged ? <label className="block text-xs font-medium text-gray-700">
                      Validation environment
                      <select className="mt-1 block w-full rounded border border-gray-300 px-2 py-1" value={validationEnvironment} onChange={event => setValidationEnvironment(event.target.value)}>
                        <option value="">Choose an environment</option>
                        {orgEnvs.filter(env => env.name !== "prod" && env.name !== "production" && env.name !== data.environments.find(e => e.isBase)?.envName && (env.clusterRefs?.length ?? 0) > 0).map(env => <option key={env.name} value={env.name}>{env.displayName || env.name}</option>)}
                      </select>
                    </label> : <p className="text-xs text-gray-700">Managed automatically on the base environment’s cluster, in a dedicated release-validation namespace. No environment or cluster registration is needed.</p>}
                    <label className="block text-xs font-medium text-gray-700">
                      Validation lifecycle
                      <select className="mt-1 block w-full rounded border border-gray-300 px-2 py-1" value={validationMode} onChange={event => setValidationMode(event.target.value as "persistent" | "ephemeral")}>
                        <option value="persistent">{data.cd?.releaseValidationEnvironment && !data.cd?.releaseValidationManaged ? "Persistent (default)" : "Persistent"}</option>
                        <option value="ephemeral">{data.cd?.releaseValidationEnvironment && !data.cd?.releaseValidationManaged ? "Ephemeral — create for each release" : "Ephemeral (default) — create for each release"}</option>
                      </select>
                    </label>
                    <p className="text-xs text-gray-500">{validationMode === "ephemeral" ? "Creates workloads for validation, then deletes them after checks pass. Failed runs remain for one hour for debugging. Chart-managed resources are removed. Stateful components require explicit disposal and temporary storage; keep persistent dependencies outside this environment. Namespace and platform configuration remain. One run at a time; newer queued builds are combined into the latest release." : "Workloads stay running between releases and consume resources continuously. Use this for stable endpoints or stateful dependencies."}</p>
                    <p className="text-xs text-gray-500">Managed validation inherits base values, configuration and secrets, with its own HTTPRoute and hostname. Use release-validation overrides for isolated credentials or different behavior. Shared credentials still access the same external systems. Existing registered validation environments retain their own configuration.</p>
                    {validationEnvironment && <p className="text-xs text-gray-700">Main builds → {validationEnvironment} → downstream release environments. The base staging environment receives main builds independently when unpinned. Configure acceptance checks for {validationEnvironment} below; configure checks explicitly for this validation source.</p>}
                    <p className="text-xs text-gray-500">Disabling restores the ordered pipeline. For ephemeral validation, wait until cleanup finishes before changing lifecycle or environment. Pins and rollbacks require persistent mode; suspension pauses new runs.</p>
                  </div>
                )}
                {separateValidation && validationMode === "ephemeral" && data.components.some(c=>c.stateful && c.enabledInReleaseValidation !== false) && (
 <fieldset className="mt-3 space-y-2 rounded border border-gray-200 p-3">
 <legend className="px-1 text-sm font-medium text-gray-700">Stateful validation data</legend>
 <p className="text-xs text-gray-500">Each stateful component must be explicitly disposable. Disable persistence in its release-validation values. Suparship checks the rendered chart and rejects PVCs, volume claim templates and external storage. Staging and production keep their storage protection.</p>
 {data.components.filter(c=>c.stateful && c.enabledInReleaseValidation !== false).map(c=><div key={c.name} className="space-y-2"><label className="flex items-center gap-2 text-xs text-gray-700"><input type="checkbox" checked={validationPolicies[c.name]==="disposable"} onChange={e=>setValidationPolicies(current=>({...current,[c.name]:e.target.checked?"disposable":"retain"}))} />Dispose of {c.name} data only in ephemeral release validation</label>{validationPolicies[c.name]==="disposable" && <label className="block text-xs text-gray-600">{c.name} validation values<textarea className="mt-1 block w-full rounded border border-gray-300 p-2 font-mono text-xs" rows={4} value={validationValues[c.name]??""} placeholder={"persistence:\n  enabled: false"} onChange={e=>setValidationValues(current=>({...current,[c.name]:e.target.value}))} /><span className="mt-1 block text-gray-500">Only validation is affected. Use the persistence settings supported by this component’s chart; other environments keep their existing values.</span></label>}</div>)}
 </fieldset>
 )}
                <p className="mt-3 text-sm font-medium text-gray-700">Acceptance checks</p>
                <p className="mt-1 text-xs text-gray-500">Enter existing AnalysisTemplate names, separated by commas. Templates must exist in the project's Kargo namespace. Empty means rollout health checks only.</p>
                {Array.from(new Set([...envs, ...(separateValidation && validationEnvironment ? [validationEnvironment] : [])])).filter(env => env !== PREVIEW_SCOPE).map(env => (
                  <label key={env} className="mt-2 block text-xs text-gray-600">
                    {env}
                    <input className="mt-1 block w-full rounded border border-gray-300 px-2 py-1" value={verification[env] ?? ""} placeholder="smoke-tests, integration-tests" onChange={event => setVerification(previous => ({ ...previous, [env]: event.target.value }))} />
                  </label>
                ))}
              </div>
              <div className="flex flex-wrap items-center gap-3 border-t border-gray-100 pt-3">
                <button
                  onClick={saveCD}
                  disabled={cdSaving || !cdDirty || (separateValidation && !validationEnvironment)}
                  className="shrink-0 rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
                >
                  {cdSaving ? "Saving…" : "Save delivery settings"}
                </button>
                {separateValidation && !validationEnvironment && (
                  <p role="status" className="text-xs text-amber-700">
                    Choose a validation environment to save. If none are available, create one and assign a cluster in Settings → Environments first.
                  </p>
                )}
              </div>
            </div>
          </div>
        )}

        {!isDirect && (
          <div className="mt-4 border-t border-gray-100 pt-4">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0 flex-1">
                <p className="text-sm font-medium text-gray-700">
                  Images (CD pull)
                </p>
                <p className="mb-3 mt-1 text-xs text-gray-400">
                  {"Detected from this project's effective values."} One rule per unique
                  image — pick which Kargo watches and how it selects tags.
                </p>
                {missingImageBindings.length > 0 && (
                  <p className="mb-3 text-sm text-amber-700" role="status">
                    The selected image rule is not saved for: {missingImageBindings.join(", ")}.
                    Save to apply it to every listed component.
                  </p>
                )}
                <ImagePullRules
                  discovered={discoveredImages}
                  rules={imageRules}
                  onChange={setImageRules}
                  loading={preview === ""}
                />
              </div>
              <button
                onClick={saveImages}
                disabled={imagesSaving || !imagesDirty}
                className="shrink-0 rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
              >
                {imagesSaving ? "Saving…" : "Save"}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

// ClusterOverridesEditor lets an operator override template values per cluster
// for fan-out ("all" deploy-mode) environments. It reads the env→cluster set
// from the org environments and the current overrides from the app detail, and
// saves via the app-edit PATCH (clusterOverrides), which re-publishes per
// cluster.
type ClusterDraft = { replicas: string; rows: { key: string; value: string }[] };

function ClusterOverridesEditor({
  data,
  project,
  onSaved,
}: {
  data: AppDetailType;
  project: string;
  onSaved: () => Promise<void>;
}) {
  const [fanoutEnvs, setFanoutEnvs] = useState<
    { name: string; clusters: string[] }[]
  >([]);
  const [loading, setLoading] = useState(true);
  const [editing, setEditing] = useState(false);
  const [saving, setSaving] = useState(false);
  // draft[env][cluster] = { replicas, rows }
  const [draft, setDraft] = useState<Record<string, Record<string, ClusterDraft>>>({});

  const seed = useCallback(
    (envs: { name: string; clusters: string[] }[]) => {
      const d: Record<string, Record<string, ClusterDraft>> = {};
      for (const env of envs) {
        const envMap: Record<string, ClusterDraft> = {};
        for (const cluster of env.clusters) {
          const existing = data.clusterOverrides?.[env.name]?.[cluster];
          const rows = Object.entries(existing?.values ?? {}).map(([k, v]) => ({
            key: k,
            value: String(v),
          }));
          envMap[cluster] = {
            replicas: existing?.replicas != null ? String(existing.replicas) : "",
            rows,
          };
        }
        d[env.name] = envMap;
      }
      return d;
    },
    [data],
  );

  useEffect(() => {
    let cancelled = false;
    listOrgEnvironments()
      .then((res) => {
        if (cancelled) return;
        const envs = res.environments
          .filter((e) => e.deployMode === "all" && (e.clusterRefs?.length ?? 0) > 0)
          .map((e) => ({ name: e.name, clusters: e.clusterRefs ?? [] }));
        setFanoutEnvs(envs);
        setDraft(seed(envs));
      })
      .catch(() => {
        /* org envs optional; panel just won't show */
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [seed]);

  function setCluster(env: string, cluster: string, patch: Partial<ClusterDraft>) {
    setDraft((d) => {
      const envMap = d[env] ?? {};
      const cur = envMap[cluster] ?? { replicas: "", rows: [] };
      return { ...d, [env]: { ...envMap, [cluster]: { ...cur, ...patch } } };
    });
  }

  async function save() {
    setSaving(true);
    try {
      const payload: NonNullable<UpdateAppRequest["clusterOverrides"]> = {};
      for (const env of fanoutEnvs) {
        const envPayload: Record<string, ClusterValueOverride> = {...data.clusterOverrides?.[env.name]};
        for (const cluster of env.clusters) {
          const cd = draft[env.name]?.[cluster];
          if (!cd) continue;
          const existing = envPayload[cluster];
          const values: Record<string, unknown> = {};
          for (const r of cd.rows) {
            const key = r.key.trim();
            if (!key) continue;
            // Preserve types of nested YAML and scalar values the user left alone.
            const original = existing?.values?.[key];
            values[key] = original !== undefined && String(original) === r.value ? original : r.value;
          }
          const ov: ClusterValueOverride = {...existing};
          delete ov.replicas;
          delete ov.values;
          const n = parseInt(cd.replicas, 10);
          if (cd.replicas.trim() && !Number.isNaN(n)) ov.replicas = n;
          if (Object.keys(values).length > 0) ov.values = values;
          if (Object.keys(ov).length) envPayload[cluster] = ov;
          else delete envPayload[cluster];
        }
        payload[env.name] = envPayload;
      }
      await updateApp(project, data.name, { clusterOverrides: payload });
      toast.success("Per-cluster overrides saved — re-publishing to GitOps.");
      await onSaved();
      setEditing(false);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to save per-cluster overrides",
      );
    } finally {
      setSaving(false);
    }
  }

  if (loading || fanoutEnvs.length === 0) {
    // Nothing to show until at least one environment is in "all" deploy mode.
    return null;
  }

  const inputCls =
    "w-full rounded-md border border-gray-300 px-2 py-1 text-sm focus:border-blue-500 focus:outline-none focus:ring-1 focus:ring-blue-500";

  return (
    <div className="rounded-xl border border-gray-200 bg-white">
      <div className="flex items-center justify-between border-b border-gray-100 px-5 py-3">
        <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
          Per-cluster overrides
        </h2>
        {editing ? (
          <div className="flex gap-2">
            <button
              onClick={() => {
                setDraft(seed(fanoutEnvs));
                setEditing(false);
              }}
              className="text-xs text-gray-500 hover:text-gray-700"
            >
              Cancel
            </button>
            <button
              onClick={save}
              disabled={saving}
              className="text-xs font-medium text-blue-600 hover:text-blue-800 disabled:opacity-50"
            >
              {saving ? "Saving..." : "Save"}
            </button>
          </div>
        ) : (
          <button
            onClick={() => setEditing(true)}
            className="text-xs font-medium text-blue-600 hover:text-blue-800"
          >
            Edit
          </button>
        )}
      </div>

      <div className="space-y-5 px-5 py-4">
        <p className="text-xs text-gray-400">
          Override replicas and template values for individual clusters in
          fan-out (“All clusters”) environments. Empty fields inherit the
          environment value.
        </p>
        {fanoutEnvs.map((env) => (
          <div key={env.name}>
            <p className="mb-2 text-xs font-medium uppercase tracking-wider text-gray-500">
              {env.name}
            </p>
            <div className="grid gap-3 sm:grid-cols-2">
              {env.clusters.map((cluster) => {
                const cd = draft[env.name]?.[cluster] ?? { replicas: "", rows: [] };
                return (
                  <div
                    key={cluster}
                    className="rounded-lg border border-gray-200 p-3"
                  >
                    <p className="mb-2 font-mono text-xs text-gray-700">{cluster}</p>
                    {editing ? (
                      <div className="space-y-2">
                        <label className="block">
                          <span className="text-xs text-gray-500">Replicas</span>
                          <input
                            type="number"
                            min={0}
                            className={inputCls}
                            value={cd.replicas}
                            placeholder="inherit"
                            onChange={(e) =>
                              setCluster(env.name, cluster, { replicas: e.target.value })
                            }
                          />
                        </label>
                        <div>
                          <span className="text-xs text-gray-500">Values</span>
                          {cd.rows.map((row, i) => (
                            <div key={i} className="mt-1 flex gap-1">
                              <input
                                className={inputCls}
                                placeholder="key"
                                value={row.key}
                                onChange={(e) => {
                                  const rows = cd.rows.map((r, j) =>
                                    j === i ? { ...r, key: e.target.value } : r,
                                  );
                                  setCluster(env.name, cluster, { rows });
                                }}
                              />
                              <input
                                className={inputCls}
                                placeholder="value"
                                value={row.value}
                                onChange={(e) => {
                                  const rows = cd.rows.map((r, j) =>
                                    j === i ? { ...r, value: e.target.value } : r,
                                  );
                                  setCluster(env.name, cluster, { rows });
                                }}
                              />
                              <button
                                onClick={() => {
                                  const rows = cd.rows.filter((_, j) => j !== i);
                                  setCluster(env.name, cluster, { rows });
                                }}
                                className="px-1 text-xs text-red-500 hover:text-red-700"
                                aria-label="Remove"
                              >
                                ✕
                              </button>
                            </div>
                          ))}
                          <button
                            onClick={() =>
                              setCluster(env.name, cluster, {
                                rows: [...cd.rows, { key: "", value: "" }],
                              })
                            }
                            className="mt-1 text-xs text-blue-600 hover:text-blue-800"
                          >
                            + Add value
                          </button>
                        </div>
                      </div>
                    ) : cd.replicas || cd.rows.length > 0 ? (
                      <dl className="space-y-1 text-xs">
                        {cd.replicas && (
                          <div className="flex justify-between">
                            <dt className="text-gray-500">replicas</dt>
                            <dd className="font-mono text-gray-800">{cd.replicas}</dd>
                          </div>
                        )}
                        {cd.rows.map((r, i) => (
                          <div key={i} className="flex justify-between">
                            <dt className="text-gray-500">{r.key}</dt>
                            <dd className="font-mono text-gray-800">{r.value}</dd>
                          </div>
                        ))}
                      </dl>
                    ) : (
                      <p className="text-xs italic text-gray-400">No overrides</p>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

// PinControls promotes a PR preview's image to a stable env without merging and
// pins it (CD paused for that env), or unpins a pinned env. Shown when a preview
// is selected (offer pin) or a pinned stable env is selected (offer unpin).
export function PinControls({
  project,
  app,
  currentEnv,
  environments,
  isDirect,
  onChanged,
}: {
  project: string;
  app: string;
  currentEnv: AppEnvironmentSummary | null;
  environments: AppEnvironmentSummary[];
  isDirect: boolean;
  onChanged: () => Promise<void>;
}) {
  const stableEnvs = environments.filter((e) => e.envType !== "preview");
  const [target, setTarget] = useState<string>(stableEnvs[0]?.envName ?? "");
  const [busy, setBusy] = useState(false);

  // Pinning is pipeline-only, but suspend/resume works for direct apps too — so
  // gate only on currentEnv here and guard the pin branches on !isDirect below.
  if (!currentEnv) return null;

  // Pin state lives in the app spec; the per-env fetch that backs currentEnv may
  // not carry it, so read it from the enriched app-detail env list.
  const enriched = environments.find((e) => e.envName === currentEnv.envName);
  const pinnedTag = enriched?.pinnedTag ?? currentEnv.pinnedTag;
  const pinnedFrom = enriched?.pinnedFrom ?? currentEnv.pinnedFrom;

  // Held stable env (pinned to a preview, or a rollback hold) → offer resuming
  // CD (pipeline-only; direct apps never pin). A rollback hold may carry no
  // single tag (multi-image freight), so gate on either field.
  if (!isDirect && currentEnv.envType !== "preview" && (pinnedTag || pinnedFrom)) {
    const isRollback = pinnedFrom === "rollback";
    async function unpin() {
      setBusy(true);
      try {
        await unpinAppEnv(project, app, currentEnv!.envName);
        toast.success(`${currentEnv!.envName} — normal delivery resumed`);
        await onChanged();
      } catch (err) {
        toast.error(err instanceof Error ? err.message : "Failed to resume");
      } finally {
        setBusy(false);
      }
    }
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-purple-200 bg-purple-50 px-4 py-2.5">
        <span className="text-sm text-purple-900">
          {isRollback ? (
            <>
              ⏪ Rolled back
              {pinnedTag && (
                <>
                  {" "}
                  to <code className="font-mono text-xs">{pinnedTag}</code>
                </>
              )}{" "}
              — CD paused; new images won't deploy here until you resume.
            </>
          ) : (
            <>
              📌 Pinned to{" "}
              <span className="font-medium">{pinnedFrom || "a preview"}</span>{" "}
              <code className="font-mono text-xs">{pinnedTag}</code> — auto-promote
              paused; new images won't deploy here until unpinned.
            </>
          )}
        </span>
        <button
          onClick={unpin}
          disabled={busy}
          className="shrink-0 rounded-md border border-purple-300 bg-white px-3 py-1 text-xs font-medium text-purple-700 hover:bg-purple-50 disabled:opacity-50"
        >
          {busy ? "Resuming…" : isRollback ? "Resume CD" : "Unpin"}
        </button>
      </div>
    );
  }

  // Preview selected → offer pinning it to a stable env (pipeline-only).
  if (!isDirect && currentEnv.envType === "preview") {
    const previewName = currentEnv.preview?.previewName ?? currentEnv.envName;
    const hasImage = !!currentEnv.release?.tag;
    async function pin() {
      if (!target) return;
      setBusy(true);
      try {
        await pinAppEnv(project, app, target, currentEnv!.envName);
        toast.success(`${previewName} pinned to ${target}`);
        await onChanged();
      } catch (err) {
        toast.error(err instanceof Error ? err.message : "Failed to pin");
      } finally {
        setBusy(false);
      }
    }
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-gray-200 bg-white px-4 py-2.5">
        <span className="text-sm text-gray-600">
          Pin this preview's image to a stable env (deploy without merging). The env
          holds it until unpinned.
        </span>
        <div className="flex shrink-0 items-center gap-2">
          <select
            value={target}
            onChange={(e) => setTarget(e.target.value)}
            className="rounded-md border border-gray-300 px-2 py-1 text-xs"
          >
            {stableEnvs.map((e) => (
              <option key={e.envName} value={e.envName}>
                {e.envName}
              </option>
            ))}
          </select>
          <button
            onClick={pin}
            disabled={busy || !target || !hasImage}
            title={hasImage ? "" : "This preview has no image tag yet"}
            className="rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white hover:bg-gray-700 disabled:opacity-50"
          >
            {busy ? "Pinning…" : `Pin to ${target || "env"}`}
          </button>
        </div>
      </div>
    );
  }

  // Non-stable (preview) envs can't be suspended — nothing more to offer.
  if (currentEnv.envType === "preview") return null;

  // Stable, unpinned env → offer suspend/resume (scale the workload down/up
  // without deleting it — no data loss, unlike undeploy). Works for direct apps.
  const suspended = enriched?.suspended ?? currentEnv.suspended ?? false;
  async function toggleSuspend() {
    setBusy(true);
    try {
      if (suspended) {
        await resumeAppEnv(project, app, currentEnv!.envName);
        toast.success(`${currentEnv!.envName} resumed`);
      } else {
        await suspendAppEnv(project, app, currentEnv!.envName);
        toast.success(`${currentEnv!.envName} suspended`);
      }
      await onChanged();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to change suspend state");
    } finally {
      setBusy(false);
    }
  }
  return (
    <div
      className={`flex flex-wrap items-center justify-between gap-2 rounded-lg border px-4 py-2.5 ${
        suspended ? "border-amber-200 bg-amber-50" : "border-gray-200 bg-white"
      }`}
    >
      <span className={`text-sm ${suspended ? "text-amber-900" : "text-gray-600"}`}>
        {suspended
          ? "⏸ Suspended — this env's workload is scaled down. Resume to bring it back."
          : "Suspend this env to scale its workload down without deleting it (no data loss)."}
      </span>
      <button
        onClick={toggleSuspend}
        disabled={busy}
        className="shrink-0 rounded-md border border-gray-300 bg-white px-3 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50"
      >
        {busy ? "…" : suspended ? "Resume" : "Suspend"}
      </button>
    </div>
  );
}

function OverviewTab({
  data,
  currentEnv,
  project,
  onSaved,
  onUpgrade,
}: {
  data: AppDetailType;
  currentEnv: AppEnvironmentSummary | null;
  project: string;
  onSaved: () => Promise<void>;
  /** Opens the app's template-upgrade dialog. */
  onUpgrade: () => void;
}) {
  const replicas = currentEnv
    ? `${currentEnv.status.available}/${currentEnv.status.replicas}`
    : "—";
  // A composed app is meant to run ONE tag across its components, but Kargo
  // selects per image subscription, so a freight can be split (one component
  // promoted, another left on the previous build). The env-level release only
  // carries the first component's tag, which would hide that; when the live
  // component tags disagree, say so and list them.
  // Only CD-bound components take part: a stateful database on a stock image
  // (postgres:16-alpine) is never promoted and must not make the app "mixed".
  const cdBound = new Set(
    data.components.filter((c) => (c.images?.length ?? 0) > 0).map((c) => c.name),
  );
  const componentTags = (currentEnv?.status.components ?? []).filter(
    (c): c is typeof c & { tag: string } => Boolean(c.tag) && cdBound.has(c.component),
  );
  const mixedRelease =
    componentTags.length > 1 &&
    new Set(componentTags.map((c) => c.tag)).size > 1;
  const releaseTag = mixedRelease
    ? "mixed"
    : (currentEnv?.release?.tag ??
      (currentEnv?.release?.image
        ? currentEnv.release.image.split(":").pop() ?? "—"
        : "—"));
  const releaseHint = mixedRelease
    ? componentTags.map((c) => `${c.component}: ${c.tag}`).join("  ·  ")
    : undefined;
  const lastDeployed = formatTime(currentEnv?.status.lastDeployed);
  const urls = [...new Set(currentEnv?.urls ?? [])];

  return (
    <div className="space-y-6">
      <section aria-label="Environment summary" className="overflow-hidden rounded-xl border border-gray-200 bg-white">
        <div className="grid gap-0 divide-y divide-gray-100 sm:grid-cols-2 sm:divide-y-0 lg:grid-cols-4">
          <QuickStat label="Ready replicas" value={replicas} />
          <QuickStat label="Release" value={releaseTag} mono hint={releaseHint} tone={mixedRelease ? "warning" : undefined} />
          <QuickStat label="Last deployed" value={lastDeployed} />
          <div className="min-w-0 px-4 py-3">
            <p className="text-xs text-gray-500">Endpoints</p>
            {urls.length ? urls.map(url => <a key={url} href={url} target="_blank" rel="noopener noreferrer" className="mt-1 block truncate text-sm text-blue-600 hover:underline" title={url}>{url.replace(/^https?:\/\//, "")} ↗</a>) : <p className="mt-1 text-sm text-gray-500">No public endpoint</p>}
          </div>
        </div>
      </section>
      <DiagnosticsPanel diagnostics={currentEnv?.status.diagnostics ?? []} />

      {/* Components: view + per-component values (on-demand) + manage
          (add/remove/retemplate), all in one section. */}
      <ComponentDraftWorkspace data={data} onSaved={onSaved}><ComponentsTable
        data={data}
        components={data.components}
        currentEnv={currentEnv}
        project={project}
        onSaved={onSaved}
        onUpgrade={onUpgrade}
      /></ComponentDraftWorkspace>

      <details className="rounded-lg border border-gray-200 bg-white px-4 py-3" open={!!currentEnv?.suspended || !!currentEnv?.pinnedTag}>
        <summary className="cursor-pointer text-sm font-medium text-gray-600">Environment actions & details</summary>
        <div className="mt-3 space-y-3">
          {currentEnv && <p className="text-xs text-gray-500">Namespace: <code>{currentEnv.namespace}</code></p>}
          <PinControls project={project} app={data.name} currentEnv={currentEnv} environments={data.environments} isDirect={data.deliveryMode === "direct"} onChanged={onSaved} />
        </div>
      </details>

      {/* App-wide settings (delivery / CD-images / previews / clusters) live on
          the Settings tab now — Overview is the app's components + their values. */}

      {/* Secrets */}
      {data.secretRefs.length > 0 && (
        <div className="rounded-xl border border-gray-200 bg-white">
          <div className="border-b border-gray-100 px-5 py-3">
            <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
              Secrets
            </h2>
          </div>
          <dl className="divide-y divide-gray-50">
            {data.secretRefs.map((ref) => (
              <div
                key={ref.name}
                className="flex items-center justify-between px-5 py-2.5"
              >
                <dt className="font-mono text-sm text-gray-500">{ref.name}</dt>
                <dd className="flex items-center gap-1.5 text-sm text-gray-600">
                  {icons.lock}
                  <span className="font-mono">{ref.secretRef}</span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Tab: Settings — app-wide delivery / CD-images / previews / clusters. Values
// editing lives per component on the Overview tab, so this tab is settings-only.
// ---------------------------------------------------------------------------

export function SettingsTab({
  data,
  currentEnv,
  project,
  onSaved,
  onRename,
  hideDanger = false,
  onDelete,
}: {
  data: AppDetailType;
  currentEnv: AppEnvironmentSummary | null;
  project: string;
  onSaved: () => Promise<void>;
  // Open the rename / delete dialogs (owned by the page). Rare management
  // actions live here in the danger zone, not as always-visible header buttons.
  hideDanger?: boolean;
  onRename: () => void;
  onDelete: () => void;
}) {
  return (
    <div className="space-y-6">
        <>
          <AppValuesEditor
            data={data}
            project={project}
            currentEnvName={currentEnv?.envName ?? null}
            onSaved={onSaved}
            composed={true}
          />
          <AppIntegrationSettings data={data} project={project} onSaved={onSaved} />
          <AppChangeReviewSettings data={data} project={project} currentEnvironment={currentEnv?.envName} />
          {/* Legacy structured config (from the old form) — frozen, read-only. */}
          <LegacyConfigNotice data={data} />
          {/* Per-cluster overrides — only for fan-out environments. Advanced. */}
          <Disclosure title="Per-cluster overrides (advanced)">
            <ClusterOverridesEditor data={data} project={project} onSaved={onSaved} />
          </Disclosure>
          {!hideDanger && <>
          {/* Danger zone — the GitHub/Vercel convention for rare, high-impact
              management actions. */}
          <div className="rounded-xl border border-red-200 bg-white p-5">
            <h3 className="text-sm font-semibold text-red-700">Danger zone</h3>
            <div className="mt-3 divide-y divide-red-100">
              <div className="flex items-center justify-between gap-4 pb-3">
                <div>
                  <p className="text-sm font-medium text-gray-900">
                    {'Rename this project'}
                  </p>
                  <p className="text-xs text-gray-500">
                    {'Renames the project and updates its GitOps manifests.'}
                  </p>
                </div>
                <button
                  onClick={onRename}
                  className="shrink-0 rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm font-medium text-gray-700 hover:bg-gray-50"
                >
                  Rename
                </button>
              </div>
              <div className="flex items-center justify-between gap-4 pt-3">
                <div>
                  <p className="text-sm font-medium text-red-700">
                    {'Delete this project'}
                  </p>
                  <p className="text-xs text-gray-500">
                    {'Removes the project and its verified GitOps files.'} This cannot be
                    undone.
                  </p>
                </div>
                <button
                  onClick={onDelete}
                  className="shrink-0 rounded-md border border-red-300 bg-white px-3 py-1.5 text-sm font-medium text-red-600 hover:bg-red-50"
                >
                  Delete
                </button>
              </div>
            </div>
          </div>
          </>}
        </>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Tab: Deployments
// ---------------------------------------------------------------------------

export function DeploymentsTab({
  project,
  appName,
  envName,
  clusterScope,
  hideRollback,
  onChanged,
}: {
  project: string;
  appName: string;
  envName: string;
  clusterScope?: string;
  hideRollback?: boolean;
  onChanged: () => Promise<void>;
}) {
  const [historyData, setHistoryData] = useState<AppDeploymentHistoryResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [unavailable, setUnavailable] = useState(false);

  useEffect(() => {
    if (!project || !appName || !envName) return;
    let cancelled = false;
    setLoading(true);
    setUnavailable(false);
    setHistoryData(null);

    getAppDeploymentHistory(project, appName, envName)
      .then((res) => {
        if (!cancelled) {
          // available=false → no ArgoCD history reader wired; show "unavailable".
          // (Tolerate older servers that omit the field by treating undefined as available.)
          setUnavailable(res.available === false);
          setHistoryData(res.available === false ? null : res);
          setLoading(false);
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          // A 501 from an older server still maps to "unavailable".
          const status = (err as { status?: number })?.status;
          setUnavailable(status === 501);
          setHistoryData(null);
          setLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [project, appName, envName]);

  return (
    <div className="space-y-4">
    {!hideRollback && <RollbackPanel
      clusterScope={clusterScope}
      project={project}
      appName={appName}
      envName={envName}
      onChanged={onChanged}
    />}
    <div className="rounded-xl border border-gray-200 bg-white">
      <div className="border-b border-gray-100 px-5 py-3">
        <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
          Deployment history
          {envName && (
            <span className="ml-2 font-mono normal-case text-gray-300">
              · {envName}
            </span>
          )}
        </h2>
      </div>

      {loading && (
        <div className="px-5 py-10 text-center">
          <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-full bg-gray-100">
            {icons.spinner}
          </div>
          <p className="text-sm text-gray-400">Loading history…</p>
        </div>
      )}

      {!loading && unavailable && (
        <div className="px-5 py-10 text-center">
          <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-full bg-gray-100 text-gray-400">
            {icons.clock}
          </div>
          <p className="text-sm font-medium text-gray-500">
            History unavailable
          </p>
          <p className="mt-1 text-xs text-gray-400">
            ArgoCD integration is not configured on this server.
          </p>
        </div>
      )}

      {!loading && !unavailable && historyData?.history?.length === 0 && (
        <div className="px-5 py-10 text-center">
          <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-full bg-gray-100 text-gray-400">
            {icons.clock}
          </div>
          <p className="text-sm font-medium text-gray-500">
            No deployment history yet
          </p>
          <p className="mt-1 text-xs text-gray-400">
            Syncs will appear here once ArgoCD deploys to{" "}
            <span className="font-mono">{envName}</span>.
          </p>
        </div>
      )}

      {!loading && !unavailable && historyData && historyData.history?.length > 0 && (
        <ul className="divide-y divide-gray-50">
          {historyData.history.map((entry) => (
            <DeploymentHistoryRow key={entry.id} entry={entry} />
          ))}
        </ul>
      )}
    </div>
    </div>
  );
}

// RollbackPanel lists the images (Kargo freight) this env has previously run and
// lets the user roll back to one. Rolling back re-promotes that freight through
// the normal promotion steps and PAUSES CD for the env (a rollback hold — the
// pinned-state banner offers "Resume CD"), so newer builds don't immediately
// promote over the rollback. Hidden when Kargo isn't wired, the app is
// direct-delivery, or there's nothing older to roll back to.
function RollbackPanel({
  project,
  appName,
  envName,
  clusterScope,
  onChanged,
}: {
  project: string;
  appName: string;
  envName: string;
  clusterScope?: string;
  onChanged: () => Promise<void>;
}) {
  const [data, setData] = useState<RollbackCandidatesResponse | null>(null);
  const [busyFreight, setBusyFreight] = useState<string | null>(null);

  const load = useCallback(() => {
    if (!project || !appName || !envName) return;
    getRollbackCandidates(project, appName, envName)
      .then(setData)
      .catch(() => setData(null));
  }, [project, appName, envName]);
  useEffect(() => {
    load();
  }, [load]);

  // Even a lone current image can be redeployed, so only hide when there is none.
  if (!data?.available || data.candidates.length === 0) return null;

  const tagsLabel = (c: RollbackCandidate): string => {
    const tags = [...new Set(c.images.map((im) => im.tag).filter(Boolean))];
    if (tags.length <= 1) return tags[0] ?? c.freight.slice(0, 8);
    // Divergent tags: qualify each by its repo's last path segment.
    return c.images
      .filter((im) => im.tag)
      .map((im) => `${im.repository?.split("/").pop() ?? "?"}:${im.tag}`)
      .join(" · ");
  };

  async function rollback(c: RollbackCandidate) {
    const label = tagsLabel(c);
    if (
      !window.confirm(
        `Roll back ${envName} to ${label}?\n\n` +
          (clusterScope ? `Project ${project}/${appName} · ${clusterScope}\nFreight ${c.freight}\nAll services in this environment may change.\n\n` : "") +
          "The image is re-promoted through the normal pipeline steps, and CD " +
          "for this environment is paused until you resume it — new builds " +
          "won't deploy here while the rollback holds.",
      )
    )
      return;
    setBusyFreight(c.freight);
    try {
      await rollbackAppEnv(project, appName, envName, c.freight);
      toast.success(`Rolling back ${envName} to ${label} — CD paused until resumed.`);
      load();
      await onChanged();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Rollback failed");
    } finally {
      setBusyFreight(null);
    }
  }

  // Redeploy re-runs the current image's promotion so Kargo rewrites this env's
  // image tags in Git. It repairs values that lost the promoted tag; CD is not
  // paused.
  async function redeploy(c: RollbackCandidate) {
    const label = tagsLabel(c);
    if (
      !window.confirm(
        `Redeploy ${label} to ${envName}?\n\n` +
          (clusterScope ? `Project ${project}/${appName} · ${clusterScope}\nFreight ${c.freight}\nAll services in this environment may change.\n\n` : "") +
          "The current image is promoted again through the normal pipeline " +
          "steps, which rewrites its image tags in Git. CD stays on.",
      )
    )
      return;
    setBusyFreight(c.freight);
    try {
      await promoteApp(project, appName, { targetEnvironment: envName, redeploy: true });
      toast.success(`Redeploying ${label} to ${envName}.`);
      load();
      await onChanged();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Redeploy failed");
    } finally {
      setBusyFreight(null);
    }
  }

  return (
    <div className="rounded-xl border border-gray-200 bg-white">
      <div className="border-b border-gray-100 px-5 py-3">
        <h2 className="text-xs font-medium uppercase tracking-wider text-gray-400">
          Previous images
          <span className="ml-2 font-mono normal-case text-gray-300">· {envName}</span>
        </h2>
      </div>
      <ul className="divide-y divide-gray-50">
        {data.candidates.map((c) => (
          <li
            key={c.freight}
            className="flex items-center justify-between gap-3 px-5 py-2.5"
          >
            <div className="min-w-0">
              <span className="font-mono text-xs text-gray-700">{tagsLabel(c)}</span>
              {c.current && (
                <span className="ml-2 rounded-full bg-green-50 px-1.5 py-0.5 text-[10px] font-medium text-green-700">
                  current
                </span>
              )}
              {c.discoveredAt && (
                <span className="ml-2 text-[11px] text-gray-400">
                  built{" "}
                  {new Date(c.discoveredAt).toLocaleString(undefined, {
                    month: "short",
                    day: "numeric",
                    hour: "2-digit",
                    minute: "2-digit",
                  })}
                </span>
              )}
            </div>
            {c.current ? (
              <button
                onClick={() => redeploy(c)}
                disabled={busyFreight !== null}
                className="shrink-0 rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50"
              >
                {busyFreight === c.freight ? "Redeploying…" : "Redeploy"}
              </button>
            ) : (
              <button
                onClick={() => rollback(c)}
                disabled={busyFreight !== null}
                className="shrink-0 rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50"
              >
                {busyFreight === c.freight ? "Rolling back…" : "Roll back"}
              </button>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function DeploymentHistoryRow({ entry }: { entry: DeploymentHistoryEntry }) {
  const shortRev = entry.revision ? entry.revision.slice(0, 8) : null;
  const deployedAtFmt = entry.deployedAt
    ? new Date(entry.deployedAt).toLocaleString(undefined, {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      })
    : null;

  let durationSec: number | null = null;
  if (entry.deployedAt && entry.deployStartedAt) {
    const diff =
      new Date(entry.deployedAt).getTime() -
      new Date(entry.deployStartedAt).getTime();
    if (diff > 0) durationSec = Math.round(diff / 1000);
  }

  return (
    <li className="flex items-start justify-between gap-4 px-5 py-3.5">
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          {/* Sequence badge */}
          <span className="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-xs text-gray-500">
            #{entry.id}
          </span>
          {/* Commit SHA */}
          {shortRev && (
            <span className="font-mono text-xs font-medium text-gray-800">
              {shortRev}
            </span>
          )}
          {/* Duration */}
          {durationSec !== null && (
            <span className="text-xs text-gray-400">
              {durationSec}s
            </span>
          )}
        </div>
        {/* Path */}
        {entry.path && (
          <p className="mt-1 truncate font-mono text-xs text-gray-400">
            {entry.path}
          </p>
        )}
      </div>
      {/* Timestamp */}
      <div className="shrink-0 text-right">
        {deployedAtFmt && (
          <time
            dateTime={entry.deployedAt}
            className="text-xs text-gray-400"
            title={entry.deployedAt}
          >
            {deployedAtFmt}
          </time>
        )}
        {entry.targetRevision && (
          <p className="mt-0.5 font-mono text-xs text-gray-300">
            {entry.targetRevision}
          </p>
        )}
      </div>
    </li>
  );
}

// ---------------------------------------------------------------------------
// Tab: Previews
// ---------------------------------------------------------------------------

export function PreviewsTab({
  allowDelete = true,
  previewEnvs,
  baseEnv,
  onDeletePreview,
}: {
  previewEnvs: AppEnvironmentSummary[];
  baseEnv?: string;
  allowDelete?: boolean;
  onDeletePreview: (previewName: string) => Promise<void>;
}) {
  const [deletingName, setDeletingName] = useState("");
  const [confirmingDelete, setConfirmingDelete] = useState<string | null>(null);

  if (previewEnvs.length === 0) {
    return (
      <div className="rounded-xl border border-dashed border-gray-200 bg-white px-6 py-12 text-center">
        <p className="text-sm font-medium text-gray-500">
          No preview environments{baseEnv ? ` for ${baseEnv}` : ""}
        </p>
        <p className="mx-auto mt-1 max-w-lg text-xs text-gray-400">
          Create an isolated environment to test a branch before release.
        </p>
      </div>
    );
  }

  return (
    <div className="divide-y divide-gray-50 rounded-xl border border-gray-200 bg-white">
      {previewEnvs.map((env) => {
        const previewName = env.preview?.previewName ?? env.envName;
        const isConfirming = confirmingDelete === previewName;
        return (
          <div
            key={env.envName}
            className="flex items-center justify-between px-5 py-3"
          >
            <div className="min-w-0">
              <span className="text-sm font-medium text-gray-900">
                {previewName}
              </span>
              {env.preview?.baseEnv && (
                <span className="ml-2 text-xs text-gray-400">
                  ↳ from {env.preview.baseEnv}
                </span>
              )}
              <span className="ml-2 font-mono text-xs text-gray-400">
                {env.namespace}
              </span>
              {env.preview?.createdAt && (
                <span className="ml-3 text-xs text-gray-400">
                  {new Date(env.preview.createdAt).toLocaleDateString(
                    undefined,
                    { month: "short", day: "numeric" },
                  )}
                </span>
              )}
            </div>
            <div className="component-row-status flex flex-wrap items-center gap-2">
              <StatusBadge status={env.status.phase} />
              {env.urls[0] && (
                <a
                  href={env.urls[0]}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-xs text-blue-600 hover:underline"
                >
                  Open ↗
                </a>
              )}
              {!allowDelete ? null : deletingName === previewName ? <PreviewProgress action="Deleting" name={previewName} /> : isConfirming ? (
                <div className="flex items-center gap-1.5">
                  <span className="text-xs text-gray-500">Delete?</span>
                  <button
                    onClick={() => {
                      setConfirmingDelete(null);
                      setDeletingName(previewName);
                      void onDeletePreview(previewName).finally(() => setDeletingName(""));
                    }}
                    className="rounded-md bg-red-600 px-2 py-0.5 text-xs font-medium text-white hover:bg-red-700"
                  >
                    Yes
                  </button>
                  <button
                    onClick={() => setConfirmingDelete(null)}
                    className="rounded-md border border-gray-200 px-2 py-0.5 text-xs font-medium text-gray-600 hover:bg-gray-50"
                  >
                    No
                  </button>
                </div>
              ) : (
                <button
                  disabled={!!deletingName}
                  onClick={() => setConfirmingDelete(previewName)}
                  className="rounded p-1 text-gray-300 transition-colors hover:bg-red-50 hover:text-red-500"
                  title="Delete preview"
                >
                  <svg
                    className="h-3.5 w-3.5"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    strokeWidth={1.5}
                  >
                    <path
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      d="m14.74 9-.346 9m-4.788 0L9.26 9m9.968-3.21c.342.052.682.107 1.022.166m-1.022-.165L18.16 19.673a2.25 2.25 0 0 1-2.244 2.077H8.084a2.25 2.25 0 0 1-2.244-2.077L4.772 5.79m14.456 0a48.108 48.108 0 0 0-3.478-.397m-12 .562c.34-.059.68-.114 1.022-.165m0 0a48.11 48.11 0 0 1 3.478-.397m7.5 0v-.916c0-1.18-.91-2.164-2.09-2.201a51.964 51.964 0 0 0-3.32 0c-1.18.037-2.09 1.022-2.09 2.201v.916m7.5 0a48.667 48.667 0 0 0-7.5 0"
                    />
                  </svg>
                </button>
              )}
            </div>
          </div>
        );
      })}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Tab: Logs
// ---------------------------------------------------------------------------

const LOGS_TAIL_LINES = 200;
const LOGS_POLL_INTERVAL_MS = 30_000;

interface LogsTabProps {
  project: string;
  appName: string;
  selectedEnvName: string;
  components: ComponentSummary[];
  environments: AppEnvironmentSummary[];
}

export function LogsTab({
  project,
  appName,
  selectedEnvName,
  components,
  environments,
}: LogsTabProps) {
  // The env comes from the page's env pipeline widget — the single selector;
  // a tab-local dropdown would just duplicate (and could disagree with) it.
  const env = selectedEnvName || environments[0]?.envName || "";
  const [component, setComponent] = useState("");
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [pod, setPod] = useState("");
  const [container, setContainer] = useState("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<AppLogsResponse | null>(null);
  const scrollRef = useRef<HTMLPreElement>(null);
  const pollRef = useRef<ReturnType<typeof setInterval> | null>(null);

  // A pod/container picked for one env is meaningless in another — clear them
  // when the widget switches environments.
  useEffect(() => {
    setPod("");
    setContainer("");
  }, [env]);

  const loadLogs = useCallback(async () => {
    if (!env) return;
    setLoading(true);
    setError(null);
    try {
      const data = await fetchAppLogs(project, appName, {
        environment: env,
        component: component || undefined,
        pod: pod || undefined,
        container: container || undefined,
        tailLines: LOGS_TAIL_LINES,
      });
      setResult(data);
      requestAnimationFrame(() => {
        scrollRef.current?.scrollTo(0, scrollRef.current.scrollHeight);
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to fetch logs");
      setResult(null);
    } finally {
      setLoading(false);
    }
  }, [project, appName, env, component, pod, container]);

  // Initial fetch + polling.
  useEffect(() => {
    loadLogs();
    pollRef.current = setInterval(loadLogs, LOGS_POLL_INTERVAL_MS);
    return () => {
      if (pollRef.current !== null) clearInterval(pollRef.current);
    };
  }, [loadLogs]);

  const multiComponent = components.length > 1;

  return (
    <div className="flex flex-col gap-4">
      {/* Primary selectors: the env comes from the widget above; only the
          component (when multiple) is picked here. */}
      <div className="flex flex-wrap items-end gap-3 rounded-lg border border-gray-100 bg-gray-50 px-4 py-3">
        <p className="self-center text-xs text-gray-500">
          Logs from{" "}
          <span className="font-mono font-medium text-gray-900">
            {env || "—"}
          </span>
        </p>

        {multiComponent && (
          <div>
            <label className="mb-1 block text-xs font-medium text-gray-500">
              Component
            </label>
            <select
              value={component}
              onChange={(e) => {
                setComponent(e.target.value);
                setPod("");
                setContainer("");
              }}
              className="rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-xs text-gray-900 focus:border-gray-500 focus:outline-none focus:ring-1 focus:ring-gray-500"
            >
              <option value="">All components</option>
              {components.map((c) => (
                <option key={c.name} value={c.name}>
                  {c.name} ({c.type})
                </option>
              ))}
            </select>
          </div>
        )}

        <button
          onClick={loadLogs}
          disabled={loading || !env}
          className="ml-auto inline-flex items-center gap-1.5 rounded-md border border-gray-200 bg-white px-2.5 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 disabled:opacity-50"
          title="Refresh logs"
        >
          <svg
            className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`}
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            strokeWidth={2}
          >
            <path
              strokeLinecap="round"
              strokeLinejoin="round"
              d="M16.023 9.348h4.992v-.001M2.985 19.644v-4.992m0 0h4.992m-4.993 0 3.181 3.183a8.25 8.25 0 0 0 13.803-3.7M4.031 9.865a8.25 8.25 0 0 1 13.803-3.7l3.181 3.182"
            />
          </svg>
          Refresh
        </button>
      </div>

      {/* Advanced: pod / container — collapsible */}
      <div>
        <button
          onClick={() => setShowAdvanced((v) => !v)}
          className="flex items-center gap-1 text-xs text-gray-400 hover:text-gray-600"
        >
          <svg
            className={`h-3 w-3 transition-transform ${showAdvanced ? "rotate-90" : ""}`}
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            strokeWidth={2}
          >
            <path
              strokeLinecap="round"
              strokeLinejoin="round"
              d="m9 18 6-6-6-6"
            />
          </svg>
          Advanced (pod / container)
        </button>
        {showAdvanced && (
          <div className="mt-2 flex flex-wrap gap-3 rounded-lg border border-gray-100 bg-gray-50/60 px-4 py-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-gray-500">
                Pod
              </label>
              <input
                type="text"
                value={pod}
                onChange={(e) => setPod(e.target.value)}
                placeholder="auto-select"
                className="w-40 rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-xs text-gray-900 placeholder-gray-400 focus:border-gray-500 focus:outline-none focus:ring-1 focus:ring-gray-500"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-gray-500">
                Container
              </label>
              <input
                type="text"
                value={container}
                onChange={(e) => setContainer(e.target.value)}
                placeholder="default"
                className="w-36 rounded-md border border-gray-300 bg-white px-2.5 py-1.5 text-xs text-gray-900 placeholder-gray-400 focus:border-gray-500 focus:outline-none focus:ring-1 focus:ring-gray-500"
              />
            </div>
          </div>
        )}
      </div>

      {/* Resolved runtime unit info */}
      {result && (
        <div className="flex flex-wrap items-center gap-3 text-xs text-gray-400">
          <span>
            pod:{" "}
            <span className="font-mono text-gray-600">{result.pod}</span>
          </span>
          <span>
            container:{" "}
            <span className="font-mono text-gray-600">{result.container}</span>
          </span>
          {result.namespace && (
            <span>
              namespace:{" "}
              <span className="font-mono text-gray-600">
                {result.namespace}
              </span>
            </span>
          )}
        </div>
      )}

      {/* Log output */}
      <div className="relative min-h-64 overflow-hidden rounded-xl border border-gray-200 bg-gray-950">
        {loading && !result && <LogsTabSkeleton />}

        {error && (
          <div className="flex h-64 flex-col items-center justify-center px-6 text-center">
            <div className="mb-3 flex h-10 w-10 items-center justify-center rounded-full bg-red-900/30">
              <svg
                className="h-5 w-5 text-red-400"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                strokeWidth={1.5}
              >
                <path
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  d="M12 9v3.75m9-.75a9 9 0 1 1-18 0 9 9 0 0 1 18 0Zm-9 3.75h.008v.008H12v-.008Z"
                />
              </svg>
            </div>
            <p className="text-sm font-medium text-gray-300">{error}</p>
            <button
              onClick={loadLogs}
              className="mt-3 text-sm text-blue-400 hover:text-blue-300"
            >
              Try again
            </button>
          </div>
        )}

        {!loading && !error && result && result.logs.length === 0 && (
          <div className="flex h-64 flex-col items-center justify-center px-6 text-center">
            <p className="text-sm font-medium text-gray-500">No log output</p>
            <p className="mt-1 text-xs text-gray-600">
              The container has not produced any logs yet.
            </p>
          </div>
        )}

        {result && result.logs.length > 0 && (
          <pre
            ref={scrollRef}
            className="max-h-[32rem] overflow-auto px-4 py-3 font-mono text-xs leading-5 text-gray-200"
          >
            {result.logs}
          </pre>
        )}

        {loading && result && (
          <div className="absolute right-4 top-3">
            <div className="h-4 w-4 animate-spin rounded-full border-2 border-gray-400 border-t-transparent" />
          </div>
        )}
      </div>

      <p className="text-right text-xs text-gray-400">
        Showing last {LOGS_TAIL_LINES} lines &middot; auto-refreshes every{" "}
        {LOGS_POLL_INTERVAL_MS / 1000}s
      </p>
    </div>
  );
}

function LogsTabSkeleton() {
  return (
    <div className="space-y-2 px-4 py-3">
      {Array.from({ length: 12 }).map((_, i) => (
        <div
          key={i}
          className="h-3.5 animate-pulse rounded bg-gray-800"
          style={{ width: `${40 + (i * 7) % 50}%` }}
        />
      ))}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Tab: Traffic (placeholder)
// ---------------------------------------------------------------------------

function TrafficTab() {
  return (
    <div className="rounded-xl border border-dashed border-gray-200 bg-white px-6 py-12 text-center">
      <p className="text-sm font-medium text-gray-500">
        Traffic management coming soon
      </p>
      <p className="mt-1 text-xs text-gray-400">
        Canary and blue/green traffic controls will appear here.
      </p>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Subcomponents
// ---------------------------------------------------------------------------

/**
 * Derives whether a component type exposes an inbound network surface.
 * web → exposed (receives traffic); worker / cron → internal (no inbound route).
 */
function componentVisibilityBadge(comp: ComponentSummary) {
  if (comp.type === "job") {
    return (
      <span className="rounded-full bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-600">
        one-shot
      </span>
    );
  }
  if (comp.type === "web") {
    // A composed web component carries an explicit exposeMode; a legacy web
    // component (no mode) is exposed by default.
    const label =
      comp.exposeMode === "internal"
        ? "internal"
        : comp.exposeMode === "disabled"
          ? "not exposed"
          : "external";
    return (
      <span className="rounded-full bg-blue-50 px-2 py-0.5 text-xs font-medium text-blue-600">
        {label}
      </span>
    );
  }
  return (
    <span className="rounded-full bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-500">
      internal
    </span>
  );
}

function AddServicePanel({open,title,children,onClose}: React.ComponentProps<typeof ComponentDrawer>) {
  useEffect(()=>{
    if(!open) return;
    function close(e: KeyboardEvent){if(e.key==="Escape"&&!e.defaultPrevented) onClose()}
    document.addEventListener("keydown",close);
    return ()=>document.removeEventListener("keydown",close);
  },[open,onClose]);
  return <section role="dialog" aria-label={title} hidden={!open} className="space-y-5">

    {children}
  </section>
}

// Older single-service wizards wrote component overlays. Prefer the actual
// single-source values whenever present, and recover old drafts for editing.
function serviceDrafts(app: AppDetailType) {
  return app.components.map(c => draftFromSummary(app.components.length === 1
    ? {...c, envValues: serviceEnvValues(app, c.name, true)}
    : c));
}

/**
 * Runtime components section.
 *
 * Visibility rules:
 *  - 0 components → renders nothing (topology not yet derived).
 *  - 1+ components → expanded by default so the runtime topology is always
 *    immediately visible without requiring extra interaction.
 */
export function ComponentsTable({
  projectName,
  data,
  components,
  currentEnv,
  project,
  onSaved,
  onUpgrade,
  onCompare,
  serviceScope,
  creation, manageServices = false,
}: {
  projectName?: string;
  creation?: Creation; manageServices?: boolean;
  serviceScope?: ServiceScopeOptions;
  onCompare?: () => void;
  data: AppDetailType;
  components: ComponentSummary[];
  currentEnv: AppEnvironmentSummary | null;
  project: string;
  onSaved: () => Promise<void>;
  /** Opens the app's template-upgrade dialog (rows are per component there). */
  onUpgrade: () => void;
}) {
  const isMulti = components.length > 1;
  // Composed = a multi-source app (more than one component). In the unified model
  // every component carries a template, so the signal is component count.
  const composed = components.length > 1;
  const [expanded, setExpanded] = useState(true);
  const [componentQuery, setComponentQuery] = useState("");
  const [activeComponent, setActiveComponent] = useState<string | null>(null);
  const [drawerEnvs, setDrawerEnvs] = useState<Record<string,string>>({});
  const [visitedEnvs, setVisitedEnvs] = useState<Record<string,string[]>>({});
  function visitEnvironment(component: string, env: string) {
    setDrawerEnvs(old => ({...old, [component]: env}));
    setVisitedEnvs(old => ({...old, [component]: [...new Set([...(old[component] ?? []), env])]}));
  }
  const manageInitialized = useRef(false);
  const manageBaseline = useRef<ComponentDraft[]>([]);
  // Manage mode (merged from the old separate "Edit components" section): add /
  // remove / retemplate components as a draft, saved as the whole list. Structural
  // only — each component's VALUES are edited inline in its card (on-demand).
  const [managing, setManaging] = useState(false);
  const [drafts, setDrafts] = useState<ComponentDraft[]>([]);
  // Per-component editor selection: one segmented control per card ("values" /
  // "env vars"), one panel open at a time, both collapsed by default. Keyed by
  // component name. The env panel writes the widget-selected env's overrides
  // (fallback: first stable env).
  const [cardSection, setCardSection] = useState<
    Record<string, "values" | "env" | "settings" | null>
  >({});
  const savedVersion = useContext(ComponentDraftContext)?.savedVersion;
  useEffect(() => {
    if (savedVersion && serviceScope) {
      manageInitialized.current = false;
      setManaging(false);
      setDrafts([]);
    }
    if (savedVersion && activeComponent && (serviceScope || cardSection[activeComponent] === "values")) {
      setActiveComponent(null);
    }
    // Close only on a successful save, never when opening a subsequent draft.
  }, [savedVersion]);
  const [envSavingFor, setEnvSavingFor] = useState<string | null>(null);
  const envPanelStableNames = (data.environments ?? [])
    .filter((e) => e.envType !== "preview")
    .map((e) => e.envName);
  const envPanelEnv =
    currentEnv && envPanelStableNames.includes(currentEnv.envName)
      ? currentEnv.envName
      : (envPanelStableNames[0] ?? null);
  const [templates, setTemplates] = useState<TemplateSummary[]>([]);
  const [manageConfigVars, setManageConfigVars] = useState<ConfigVariables | null>(
    null,
  );
  const secretDraft=useServiceSecretDrafts();
  const [retrySecrets,setRetrySecrets]=useState(false);
  const [manageSaving, setManageSaving] = useState(false);
  const [manageError, setManageError] = useState<string | null>(null);
  // CD image pull, live in the manage canvas: images DISCOVERED from the draft
  // components' values (so adding / retemplating a component surfaces its image before
  // save), and the per-unique-repo rules the developer edits. Kept here rather than in
  // ComposeComponents because a repo shared by two components is ONE Kargo subscription
  // — the rules are app-wide, not per row.
  const [manageDiscovered, setManageDiscovered] = useState<TemplateImage[]>([]);
  const [manageRules, setManageRules] = useState<ImageRules>({});
  const [manageImagesLoading, setManageImagesLoading] = useState(false);
  const [manageImagesError, setManageImagesError] = useState<string | null>(null);
  // Repos present when manage mode OPENED. A repo missing from this set appeared
  // mid-session, so an absent saved binding means "new", not "the user disabled it" —
  // see seedImageRules' knownRepos. null until the first discovery lands.
  const baselineReposRef = useRef<ReadonlySet<string> | null>(null);
  // Direct-delivery apps have no Kargo pipeline, so no image pull to configure
  // (mirrors the app-level Images panel's gate).
  const isDirect = data.deliveryMode === "direct";
  // Stable envs the manage canvas edits per-component values for. Preview values are
  // tuned in the card (which handles the preview scope). Deduped by name.
  const manageEnvs = [
    ...new Set(
      (data.environments ?? [])
        .filter((e) => e.envType !== "preview")
        .map((e) => e.envName),
    ),
  ];
  // The selected environment remains the canvas editing scope. Image discovery
  // covers every editable environment because CD bindings are app-wide.
  const discEnv = currentEnv?.envName ?? manageEnvs[0] ?? "";

  const location = useLocation();
  const navigate = useNavigate();
  const incoming = location.state?.assistantDraft as import("../lib/assistant").AppDraft | undefined;
  const focusedLink = useRef("");
  useEffect(() => {
    const target = new URLSearchParams(location.search).get("component");
    if (!target || (serviceScope && target !== serviceScope.component) || !envPanelEnv || !components.some(component => component.name === target) || focusedLink.current === location.key) return;
    focusedLink.current = location.key;
    visitEnvironment(target, envPanelEnv);
    const section = new URLSearchParams(location.search).get("section");
    if (section === "settings" && !serviceScope) {
      setFocusedManageIndex(components.findIndex(c => c.name === target));
      beginManage();
      return;
    }
    setCardSection(sections => ({...sections, [target]: section === "settings" ? "settings" : section === "env" ? "env" : "values"}));
    setActiveComponent(target);
  }, [location.key, location.search, envPanelEnv, components]);
  const consumed = useRef("");
  useEffect(() => {
    if (!incoming || incoming.app !== data.name || incoming.project !== project || consumed.current === location.key) return;
    consumed.current = location.key;
    navigate(location.pathname + location.search, { replace: true, state: null });
    if (manageInitialized.current || currentEnv?.envName !== incoming.environment || !manageEnvs.includes(incoming.environment)) {
      beginManage();
      setManageError("Check the selected environment and finish any existing draft before adding a component.");
      setManaging(true);
      return;
    }
    beginManage(incoming);
  }, [location.key]);

  // A catalog handoff opens a draft only. The existing editor owns validation and publication.
  useEffect(() => {
    const next = location.state?.serviceDraft;
    if (!next || next.app !== data.name || next.project !== project || consumed.current === location.key) return;
    consumed.current = location.key;
    navigate(location.pathname + location.search, { replace: true, state: null });
    if (manageInitialized.current) {
      setManaging(true);
      setManageError("Finish the current draft before adding a Service.");
      return;
    }
    if (typeof next.component === "string" && /^[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(next.component)) beginManage(next);
  }, [location.key, data.name, project]);

  function beginManage(add?: Pick<import("../lib/assistant").AppDraft,"component"|"template"|"version">) {
    if (!serviceScope) setActiveComponent(null);
    if (manageInitialized.current) {setManaging(true); return;}
    if (add && manageServices) setFocusedManageIndex(data.components.length);
    placement.reset();
    secretDraft.clear();
    setRetrySecrets(false);
    manageInitialized.current = true;
    manageBaseline.current = serviceDrafts(data);
    setDrafts(manageBaseline.current);
    setManageError(null);
    setManaging(true);
    // Reset discovery so the first pass re-establishes the baseline for this session.
    baselineReposRef.current = null;
    setManageDiscovered([]);
    setManageRules({});
    if (add || templates.length === 0) {
      fetchTemplates()
        .then(({ templates }) => {
          if (!Array.isArray(templates)) {
            setManageError("Template catalog unavailable. Reopen the draft to retry.");
            return;
          }
          setTemplates(templates);
          if (!add || !manageInitialized.current) return;
          const template = templates.find(t => !t.disabled && t.name === add.template && t.version === add.version);
          if (!template || data.components.some(c => c.name === add.component)) {
            setManageError(nativeEditor ? "The template changed or this service already exists. Choose a new template or service name." : "The template changed or this component already exists. Request a fresh draft.");
            return;
          }
          const next = newComponentDraft(template, add.component);
          setDrafts(old => old.some(c => c.name === next.name) ? old : [...old, { ...next, templateVersion: template.version }]);
        })
        .catch(() => setManageError("Could not load templates. Reopen the draft to retry."));
    }
    if (!manageConfigVars) {
      listConfigVariables(project)
        .then(setManageConfigVars)
        .catch(() => setManageConfigVars({ platform: [], vars: [] }));
    }
  }

  // Discover each draft component's images from its LIVE (unsaved) values — one
  // template effective-values preview per component, mirroring the create wizard. The
  // app-level preview endpoint can't be used here: it discovers from the SAVED
  // component specs, so a component being added wouldn't appear.
  const draftsImgKey = drafts
    .map(
      (d) =>
        `${d.name}:${d.template}:${JSON.stringify(d.values)}:${JSON.stringify(
          d.envValues,
        )}`,
    )
    .join("|");
  useEffect(() => {
    if (!managing || isDirect || !discEnv || drafts.length === 0) {
      setManageDiscovered([]);
      return;
    }
    const composedDraft = drafts.length > 1;
    let cancelled = false;
    setManageImagesLoading(true);
    setManageImagesError(null);
    // The first pass runs immediately so it reflects the UNEDITED drafts — that result
    // is the session baseline, and a fast edit must not be able to poison it.
    const delay = baselineReposRef.current === null ? 0 : 400;
    const handle = setTimeout(() => {
      Promise.all(
        drafts.flatMap((d) => manageEnvs.map((imageEnv) =>
          d.template
            ? previewTemplateEffectiveValues(
                d.template,
                imageEnv,
                "",
                {
                  // The component's effective overlay is its legacy all-envs base
                  // merged with the per-env diff — what the backend threads into
                  // DiscoverComponentImages as (values, envOverlay).
                  defaultValues: mergeOverlay(
                    d.values,
                    d.envValues[imageEnv] ?? {},
                  ),
                },
                false, // preview
                true, // asComponentOverlay (merge stored platform override)
                false, // skipChart — need chart defaults to detect the image block
              )
                .then((res) =>
                  (res.discoveredImages ?? []).map((img) => ({
                    ...img,
                    component: composedDraft ? d.name.trim() : undefined,
                  })),
                )
            : Promise.resolve([] as TemplateImage[])),
        ),
      ).then((lists) => {
        if (cancelled) return;
        const flat = [...new Map(lists.flat().map((img) => [
          `${img.component ?? ""}:${img.tagKey}:${img.repository}`, img,
        ])).values()];
        if (baselineReposRef.current === null) {
          baselineReposRef.current = new Set(
            groupByRepo(flat).map((g) => g.repository),
          );
        }
        setManageDiscovered(flat);
        setManageImagesLoading(false);
      }).catch(() => {
        if (cancelled) return;
        setManageImagesError("Could not discover component images. Reopen Manage components to retry before saving.");
        setManageImagesLoading(false);
      });
    }, delay);
    return () => {
      cancelled = true;
      clearTimeout(handle);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [managing, isDirect, discEnv, draftsImgKey]);

  // Seed the per-repo rules from the app's saved bindings, scoped by the session
  // baseline so a repo that appeared mid-session inherits the template default rather
  // than reading as deliberately disabled. Rebuild from the seeded keys so vanished
  // repos are pruned, keeping the developer's in-progress edits for repos that persist.
  useEffect(() => {
    if (!managing) return;
    setManageRules((cur) => {
      const seeded = seedImageRules(
        manageDiscovered,
        savedByTagKeyFromComponents(data.components ?? []),
        data.cd?.imagesConfigured,
        baselineReposRef.current ?? undefined,
      );
      const next: ImageRules = {};
      for (const repo of Object.keys(seeded)) {
        next[repo] = repo in cur ? cur[repo]! : seeded[repo]!;
      }
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [managing, manageDiscovered, data]);

  // The service inspector shares discovery with Manage Services, but only
  // stages the selected definition in the existing review workspace.
  const selectedService = serviceScope?.component;
  const definitionIndex = components.findIndex(c => c.name === selectedService);
  const definitionOpen = selectedService && activeComponent === selectedService && cardSection[selectedService] === "settings";
  useEffect(() => {
    if (definitionOpen && !manageInitialized.current) beginManage();
  }, [definitionOpen]);

  const reportDefinition = useContext(ComponentDraftContext)?.report;
  useEffect(() => {
    if (!selectedService || !reportDefinition || !managing) return;
    const baseline = manageBaseline.current;
    const original = baseline[definitionIndex];
    const draft = drafts[definitionIndex];
    if (!draft || !original) return;
    const key = "definition/" + selectedService;
    const fields = (d: ComponentDraft) => ({
      name: d.name.trim(), template: d.template, version: d.templateVersion,
      type: d.type, exposure: d.exposeMode, stateful: d.stateful,
      releaseValidation: d.releaseValidationEnabled,
    });
    const seeded = seedImageRules(manageDiscovered, savedByTagKeyFromComponents(data.components),
      data.cd?.imagesConfigured, baselineReposRef.current ?? undefined);
    const imagesChanged = !isDirect && !deepEqual(seeded, manageRules);
    const before = {...fields(original), ...(imagesChanged ? {imageTracking: seeded} : {})};
    const after = {...fields(draft), ...(imagesChanged ? {imageTracking: manageRules} : {})};
    if (deepEqual(before, after)) {
      reportDefinition(key, null);
      return;
    }
    const renamed = after.name !== selectedService;
    const retemplated = after.template !== original.template;
    const reset = () => {
      manageInitialized.current = false;
      setManaging(false);
      setDrafts([]);
      reportDefinition(key,null);
    };
    const invalid = !after.name || !after.template || drafts.some((d,i)=>i!==definitionIndex && d.name.trim()===after.name);
    reportDefinition(key, {
      component: selectedService, appLevel: false,
      scopes: {"Service definition": {before, after, error: invalid ? "Choose a unique service name and template." : null}},
      discard: () => {
        reset();
        if (definitionOpen) beginManage();
      },
      committed: reset,
      definition: (latest, mixed) => {
        if (mixed && (renamed || retemplated)) throw new Error("Publish name or template changes separately from values and variables.");
        const current = serviceDrafts(latest);
        // Eligibility saves independently. Keep the latest flag on every service.
        const comparable = (rows: ComponentDraft[]) => rows.map(d=>({...d,previewEnabled:undefined}));
        if (!deepEqual(comparable(current), comparable(baseline)))
          throw new Error("Service configuration changed. Reload before publishing this definition.");
        const patch: UpdateAppRequest = {};
        if (!deepEqual(fields(original),fields(draft))) {
          patch.components = current.map((d,i)=>({
            ...toComponentCreate(i===definitionIndex ? {...draft, previewEnabled:d.previewEnabled} : d),
            enabled: latest.components[i]!.enabled ?? true,
          }));
          if (renamed || retemplated) {
            if (current.length===1) patch.envRawValues=Object.fromEntries(manageEnvs.map(env=>[env,draft.envValues[env]??{}]));
            else patch.envComponentValues=draftsToEnvComponentValues([draft],manageEnvs,true);
            if (renamed) patch.envComponentEnvVars=draftsToEnvComponentEnvVars([draft],manageEnvs);
          }
        }
        if (!isDirect && (imagesChanged || renamed || retemplated)) {
          if (manageImagesLoading || manageImagesError) throw new Error("Wait for image discovery to complete before publishing.");
          const names = drafts.map(d=>d.name.trim());
          patch.images = drafts.length > 1 ? [] : imageRulesToAppImages(manageDiscovered,manageRules);
          patch.componentImages = drafts.length > 1 ? imageRulesToComponentImages(manageDiscovered,manageRules,names) : {[after.name]:[]};
        }
        return patch;
      },
    });
  }, [selectedService, definitionOpen, reportDefinition, managing, drafts, definitionIndex, manageDiscovered, manageRules, manageImagesLoading, manageImagesError, data, isDirect]);

  const inlineDefinition = serviceScope && managing && definitionIndex >= 0 && (
    <section className="mb-4 space-y-3 text-sm" aria-label="Service definition">
      <h3 className="font-semibold">Service definition</h3>
      <p className="text-slate-600">Definition changes apply across environments. Changing the template resets its values and image bindings.</p>
      <ComposeComponents service definitionOnly focusedIndex={definitionIndex} templates={templates}
        components={drafts} onChange={setDrafts} environments={manageEnvs}/>
      {drafts.some((d,i)=>i!==definitionIndex && d.name.trim()===drafts[definitionIndex]?.name.trim()) &&
        <p role="alert" className="text-red-700">A service with this name already exists.</p>}
      {manageError && <p role="alert" className="text-red-700">{manageError}</p>}
      {!isDirect && <details className="rounded-lg border border-slate-200 p-3">
        <summary className="cursor-pointer font-semibold">Image tracking</summary>
        <p className="my-2">Each repository has one rule shared by all services that use it.</p>
        <ImagePullRules discovered={manageDiscovered} rules={manageRules} onChange={setManageRules} loading={manageImagesLoading}/>
        {manageImagesError && <p role="alert" className="text-red-700">{manageImagesError}</p>}
      </details>}
    </section>
  );

  async function saveManage() {
    if (!isDirect && (manageImagesLoading || manageImagesError)) return;
    if (drafts.length === 0) {
      setManageError("Add at least one component.");
      return;
    }
    const names = new Set<string>();
    for (const d of drafts) {
      const nm = d.name.trim();
      if (addingService && d === drafts[components.length] && !/^[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(nm)) {
        setManageError("Use 2–63 lowercase letters, digits or hyphens. Start with a letter and end with a letter or digit.");
        return;
      }
      if (!nm) {
        setManageError(nativeEditor ? "Every service needs a name." : "Every component needs a name.");
        return;
      }
      if (names.has(nm)) {
        setManageError(`Duplicate ${nativeEditor ? "service" : "component"} name "${nm}".`);
        return;
      }
      names.add(nm);
      if (!d.template) {
        setManageError(`Component "${nm}" needs a template.`);
        return;
      }
    }
    if (drafts.some((d) => Object.values(d.envValuesError).some(Boolean))) {
      setManageError(nativeEditor ? "Fix the service values YAML before publishing." : "Fix the component values YAML before saving.");
      return;
    }
    if(secretDraft.items.some(item=>addingService ? item.service!==added?.name.trim() : !names.has(item.service))){
      setManageError("A service with pending secrets was renamed or removed. Discard those secrets or restore the name.");
      return;
    }
    if (addingService && !placement.review) {
      placement.show(true);
      return;
    }
    setManageSaving(true);
    setManageError(null);
    // The whole save (chart syncs + per-env render for every component) runs
    // async server-side; the loading toast holds until the task completes.
    const progress = toast.loading(
      "Publishing services to GitOps…",
    );
    try {
      if (!retrySecrets) {
        const {app: latest} = await getApp(project, data.name);
        if (addingService && placement.changed && JSON.stringify(latest.targetClusters?.[baseName]) !== JSON.stringify(data.targetClusters?.[baseName])) {
          throw new Error("Deployment targets changed. Reload the project before publishing.");
        }
        if (!deepEqual(serviceDrafts(latest), manageBaseline.current)) {
          throw new Error("Service configuration changed while this draft was open. Reopen Manage services to load the latest configuration.");
        }

        // Send the component list (structure + preserved legacy base values) plus the
        // per-env component overlays edited in the canvas. envComponentValues covers
        // every stable env the canvas offered so cleared overlays are pruned server-
        // side; preview values are left untouched (edited in the card).
        const envComponentValues = draftsToEnvComponentValues(
          drafts,
          manageEnvs,
          true, // send cleared overlays as {} so the server prunes them
        );
        // Fan the per-unique-image rules out to bindings. These MUST ride the sibling
        // images / componentImages fields rather than components[].images: only those
        // mark cd.imagesConfigured, without which an intentional "watch nothing" reverts
        // to the template auto-bind on the next publish. The server applies the component
        // list before matching these by name, so a component added here gets its binding
        // in this same request. Send the shape matching the POST-save topology and clear
        // the other, so a 1↔N split or collapse leaves no stale bindings behind.
        const draftNames = drafts.map((d) => d.name.trim());
        const imagePatch: Pick<UpdateAppRequest, "images" | "componentImages"> =
          isDirect
            ? {}
            : drafts.length > 1
              ? {
                  componentImages: imageRulesToComponentImages(
                    manageDiscovered,
                    manageRules,
                    draftNames,
                  ),
                  images: [],
                }
              : {
                  images: imageRulesToAppImages(manageDiscovered, manageRules),
                  componentImages: Object.fromEntries(
                    draftNames.map((n) => [n, []]),
                  ),
                };
        await updateApp(project, data.name, {
          ...(addingService ? placement.patch : {}),
          components: drafts.map(toComponentCreate),
          ...(drafts.length === 1
            ? {envRawValues: Object.fromEntries(manageEnvs.map(env => [env, drafts[0]!.envValues[env] ?? {}]))}
            : {envComponentValues}),
          envComponentEnvVars: draftsToEnvComponentEnvVars(drafts, manageEnvs),
          ...imagePatch,
        });
      }
      if (!(await secretDraft.flush(project, data.name))) {
        setRetrySecrets(true);
        throw new Error("Service saved. Some secret changes still need to be saved or published. Retry to finish.");
      }
      setRetrySecrets(false);
      toast.success("Services published to GitOps.", {
        id: progress,
      });
      await onSaved();
      setManaging(false);
      manageInitialized.current = false;
    } catch (e) {
      const msg = e instanceof Error ? e.message : "Failed to save services";
      toast.error(msg, { id: progress });
      setManageError(msg);
    } finally {
      setManageSaving(false);
    }
  }

  if (components.length === 0) return null;

  const phase = currentEnv?.status.phase ?? "not_deployed";
  const totalReplicas = currentEnv?.status.replicas ?? 0;
  const availableReplicas = currentEnv?.status.available ?? 0;

  // Per-component live health (composed apps): the server reports each
  // component's own phase + replicas, keyed by component name. Empty for
  // single-component apps, where the env aggregate describes the sole workload.
  const componentStatus = new Map(
    (currentEnv?.status.components ?? []).map((c) => [c.component, c]),
  );

  // Replica attribution fallback for apps WITHOUT per-component status (older
  // server or single-component): only unambiguous when exactly one scalable
  // component exists; otherwise show "—" to avoid misleading fractions.
  const scalableComponents = components.filter(
    (c) => c.type === "web" || c.type === "worker",
  );
  const singleScalable = scalableComponents.length === 1;

  function replicaLabel(comp: ComponentSummary): string {
    if (comp.type === "cron" || comp.type === "job") return "—";
    if (singleScalable && totalReplicas > 0) {
      return `${availableReplicas}/${totalReplicas}`;
    }
    return "—";
  }

  const [focusedManageIndex, setFocusedManageIndex] = useState<number | null>(creation ? components.length : null);
  const nativeEditor = manageServices || !!serviceScope;
  const addingService = manageServices && focusedManageIndex === components.length;
  const baseName = data.environments.find(e=>e.isBase && e.envType!=="preview")?.envName ?? manageEnvs[0] ?? "";
  const baseConfig = useEnvironment(addingService ? baseName : "");
  const placement = usePlacement(baseConfig, data);
  const Editor = addingService ? AddServicePanel : ComponentDrawer;
  const added=drafts[components.length];
  const duplicate=addingService && components.some(c=>c.name===added?.name.trim());
  const selected=templates.find(t=>t.name===added?.template);
  const goBack=()=>{if(!manageSaving) creation?.back(added?.name??"")};
  const headerTitle = "Components";
  const openedManager = useRef(false);
  useEffect(() => {
    if (!manageServices || openedManager.current) return;
    openedManager.current = true;
    if (creation) beginManage(creation);
    else if (!location.state?.serviceDraft && !incoming) beginManage();
  }, [manageServices]);

  return (
    <div className={nativeEditor ? "contents" : "app-details-components rounded-xl border border-gray-200 bg-white"}>
      {manageServices && !(addingService && managing) && <section className="pw-panel pw-pad">
        <h2>Services</h2>
        <p className="my-3 text-sm text-slate-600">Manage templates, deployment settings and image tracking for this project.</p>
        <button className="pw-btn pw-main" onClick={() => beginManage()}>{manageInitialized.current ? "Resume service draft" : "Edit services"}</button>
      </section>}
      {!nativeEditor && <>
      {/* Header: a toggle (left) for compact/expand + a Manage action (right).
          Add/remove/retemplate lives here now — no separate "Edit components". */}
      <div className="flex items-center justify-between border-b border-gray-100 px-5 py-3">
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}
          className="flex items-center gap-2 text-left"
        >
          <svg
            className={`h-3.5 w-3.5 text-gray-400 transition-transform ${expanded ? "rotate-90" : ""}`}
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            strokeWidth={2}
            aria-hidden="true"
          >
            <path strokeLinecap="round" strokeLinejoin="round" d="m9 18 6-6-6-6" />
          </svg>
          <h2 className="text-sm font-semibold text-gray-900">
            {headerTitle}
          </h2>
          {composed && (
            <span
              className="rounded-full bg-indigo-50 px-2 py-0.5 text-xs font-medium text-indigo-600"
              title="Each component is rendered by its own template as one multi-source deployment"
            >
              composed
            </span>
          )}
          {isMulti && (
            <span className="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-500">
              {components.length}
            </span>
          )}
        </button>
        <div className="flex items-center gap-3">
          {isMulti && totalReplicas > 0 && (
            <span
              className="text-xs text-gray-400"
              title="Aggregate replicas across all scalable components"
            >
              {availableReplicas}/{totalReplicas} replicas
            </span>
          )}
          {!managing && (
            <button
              type="button"
              onClick={() => {setFocusedManageIndex(null); beginManage();}}
              className="rounded-md border border-gray-300 px-3 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-50"
            >
              {components.length > 1 ? "Manage components" : "Add / split components"}
            </button>
          )}
        </div>
      </div>

      </>}
      {/* Manage mode: the add/remove/retemplate draft canvas (structural only). */}
      {!serviceScope && <Editor service={nativeEditor} open={managing}
        context={nativeEditor ? "Service configuration" : undefined}
        description={nativeEditor ? "Review the deployment targets and settings before publishing to GitOps." : undefined}
        title={addingService ? "Add service" : manageServices ? "Manage services" : "Manage components"} onClose={creation ? goBack : () => setManaging(false)}>
        <div className="space-y-4">
          <div className={addingService ? "sw-grid" : "contents"}>
          {addingService && <aside className="min-w-0 space-y-3 lg:col-start-2 lg:row-start-1">
            <Plan title={selected?.title} version={added?.templateVersion} draft={added} project={data.displayName||data.name} base={baseName} targets={placement.resolved} existing={components.map(c=>c.name)}/>

            <p className="text-xs text-slate-600">Values apply to {baseName}. Service definitions and image tracking are shared across environments.</p>
          </aside>}
          <div className={addingService?"sw-editor space-y-5 lg:col-start-1 lg:row-start-1":"min-w-0 space-y-4"}>
          {addingService&&<Steps step={placement.review?2:1}/>}
          {addingService&&!placement.review&&<>
            <div className="sw-banner"><WorkloadIcon type={added?.type??""}/><b className="flex-1">{selected?.title||"Loading template…"} · v{added?.templateVersion}</b>{creation&&<button className="font-medium text-blue-700" onClick={goBack}>Change template</button>}</div>
            <h2>Configure service</h2>
          </>}
          {addingService && (placement.review ? <ServiceReview drafts={drafts.slice(components.length)} base={baseName}/> :
            drafts.slice(0,components.length).some(d=>d.template===drafts[components.length]?.template) &&
            <label className="block text-sm font-medium">Reuse {baseName} values
              <select className="ml-2 rounded-lg border p-2" value="" onChange={event=>{
                const source = drafts.find(d=>d.name===event.target.value);
                if (!source) return;
                setDrafts(previous=>previous.map((d,i)=>i===components.length?{...d,
                  envValues:{...d.envValues,[baseName]:structuredClone(source.envValues[baseName]??{})},
                  envValuesText:{...d.envValuesText,[baseName]:stringifyOverlay(source.envValues[baseName])},
                  envValuesError:{...d.envValuesError,[baseName]:null}
                }:d));
              }}>
                <option disabled value="">Copy from a matching service</option>
                {drafts.slice(0,components.length).filter(d=>d.template===drafts[components.length]?.template).map(d=><option key={d.name}>{d.name}</option>)}
              </select>
            </label>)}
          <div hidden={addingService && placement.review} className="space-y-4">
          {focusedManageIndex !== null && components[focusedManageIndex] && <div className="component-editor-tabs">
            {(["values", "env"] as const).map(section => <button key={section} aria-pressed={false} className="component-editor-tab" onClick={() => {
              const name = components[focusedManageIndex]?.name;
              if (!name) return;
              setManaging(false);
              setActiveComponent(name);
              setCardSection(previous => ({...previous, [name]: section}));
              const env = drawerEnvs[name] ?? currentEnv?.envName ?? envPanelStableNames[0];
              if (env) visitEnvironment(name, env);
            }}>{section === "values" ? "Values" : "Variables"}</button>)}
            <button aria-pressed={true} className="component-editor-tab">{"Component settings"}</button>
          </div>}
          {!addingService && focusedManageIndex !== null && <button className="text-sm text-cyan-700" onClick={()=>setFocusedManageIndex(null)}>{nativeEditor ? "Show all services" : "Show all components"}</button>}
          <p hidden={addingService} className="text-xs text-gray-400">
            {nativeEditor ? "Changes to a service template apply across environments. Values and variables apply to the selected environment." : <>Add, remove, or retemplate components. Two or more make this a composed
            app (one chart source each). Expand a component's <em>values</em> to set
            its per-env overrides here, or edit them later in its card. Saving
            re-publishes to GitOps.</>}
          </p>
          <ComposeComponents
            secretDraft={nativeEditor ? secretDraft : undefined}
            projectName={projectName ?? project}
            service={nativeEditor}
            wizard={addingService} startWithValues={addingService}
            focusedIndex={addingService ? 0 : focusedManageIndex}
            templates={templates}
            components={addingService ? drafts.slice(components.length) : drafts}
            onChange={addingService ? change => setDrafts(prev => {
              const pending = prev.slice(components.length);
              const next = typeof change === "function" ? change(pending) : change;
              return next === pending ? prev : [...prev.slice(0, components.length), ...next];
            }) : setDrafts}
            configVars={manageConfigVars}
            environments={addingService ? [baseName] : manageEnvs}
            // Open the canvas on the env selected in the page header (a preview
            // selection isn't in manageEnvs and falls back to the first env).
            initialEnv={addingService ? baseName : currentEnv?.envName}
            // Existing app: the variables drawer can show the inherited-keys
            // checklist.
            appRef={{ project, appName: data.name }}
          />
          {duplicate&&<p role="alert" className="text-red-700">This project already has a service with that name.</p>}
          {addingService&&!placement.review&&<fieldset disabled={manageSaving}>{placement.panel}</fieldset>}
          <details open={!addingService}><summary hidden={!addingService || isDirect} className="cursor-pointer font-medium text-slate-600">Image tracking</summary>
          {/* CD image pull for the DRAFT components — one row per unique repo across
              all of them, so a component added above is wired to Kargo by the same
              Save instead of needing a second trip to Settings. */}
          {!isDirect && (
            <div className="border-t border-gray-100 pt-4">
              <p className="text-sm font-medium text-gray-700">Images (CD pull)</p>
              <p className="mb-3 mt-1 text-xs text-gray-400">
                {nativeEditor ? "Detected from service values across environments." : "Detected from these components' values across environments."} One rule per unique image — pick
                which Kargo watches and how it selects tags.
              </p>
              <ImagePullRules
                discovered={manageDiscovered}
                rules={manageRules}
                onChange={setManageRules}
                loading={manageImagesLoading}
              />
            </div>
          )}
          </details></div>
          {secretDraft.summary&&<p className="break-all text-sm">Service secrets · {secretDraft.summary} {!retrySecrets&&<button type="button" className="text-blue-700" onClick={secretDraft.clear}>Discard secrets</button>}</p>}
          {addingService&&placement.review&&placement.panel}
          {manageImagesError && <p className="text-sm text-red-600">{manageImagesError}</p>}
          {manageError && <p className="text-sm text-red-600">{manageError}</p>}
          <div className={addingService ? "sw-actions flex-row-reverse" : "flex items-center gap-2"}>
            <button
              type="button"
              onClick={saveManage}
              disabled={manageSaving || duplicate || (addingService && (placement.invalid || (placement.review && placement.needsConfirmation) || drafts.length<=components.length)) || (!isDirect && (manageImagesLoading || !!manageImagesError))}
              className="rounded-lg bg-blue-700 px-4 py-2 text-sm font-medium text-white transition-colors hover:bg-blue-800 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {manageSaving ? "Saving…" : retrySecrets ? "Retry secrets" : addingService ? placement.review ? "Create service" : "Review service" : nativeEditor ? "Publish services" : "Save components"}
            </button>
            <button
              type="button"
              onClick={() => {if(retrySecrets){secretDraft.clear();setManaging(false);manageInitialized.current=false;void onSaved();return;} if (addingService && placement.review) {placement.show(false); return;} if (creation) {goBack();return;} if (window.confirm(nativeEditor ? "Discard service changes?" : "Discard component-management changes?")) {setManaging(false); setFocusedManageIndex(null); manageInitialized.current = false;}}}
              disabled={manageSaving}
              className="rounded-md px-4 py-2 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100"
            >
              {retrySecrets?"Close":addingService && (placement.review || creation) ? "Back" : "Cancel"}
            </button>
          </div>
        </div></div></div>
      </Editor>}

      {!nativeEditor && <input aria-label="Search components" placeholder="Search components…" value={componentQuery} onChange={(e) => setComponentQuery(e.target.value)} className="m-4 w-[calc(100%-2rem)] max-w-sm rounded-lg border border-gray-200 bg-gray-50 px-3 py-2 text-sm focus:border-cyan-600 focus:outline-none focus:ring-2 focus:ring-cyan-100" />}
      <div hidden={!expanded}>
        {!nativeEditor && <div className="component-table-head"><span>Component</span><span>Template</span><span>Status & replicas</span><span>Actions</span></div>}
        <div className="divide-y divide-gray-50">
          {components.map((comp) => {
            if (manageServices || (serviceScope && serviceScope.component !== comp.name)) return null;
            const cs = componentStatus.get(comp.name);
            // Prefer the component's own live status; fall back to the app-level
            // phase + the aggregate replica heuristic when it isn't reported.
            const excludedFromValidation = currentEnv?.envName === data.cd?.releaseValidationEnvironment && comp.enabledInReleaseValidation === false;
 const compPhase = cs?.phase ?? phase;
            const replicas =
              comp.type === "cron" || comp.type === "job"
                ? "—"
                : cs
                  ? `${cs.available}/${cs.replicas}`
                  : replicaLabel(comp);
            const drawerEnv = drawerEnvs[comp.name] ?? envPanelEnv;
            return (
              <div key={comp.name} hidden={!comp.name.toLowerCase().includes(componentQuery.toLowerCase())} className={serviceScope ? "contents" : "component-table-row"}>
                {!serviceScope && <>
                <div className="component-row-content">
                  {/* Left: name + type + visibility, plus the component's template. */}
                  <div className="component-row-identity">
                    <div className="component-row-name flex min-w-0 flex-wrap items-center gap-2">
                      <span className="font-mono text-sm text-gray-900">
                        {comp.name}
                      </span>
                      <span className="rounded bg-gray-100 px-1.5 py-0.5 text-xs capitalize text-gray-500">
                        {comp.type}
                      </span>
                      {componentVisibilityBadge(comp)}
                      <ArgoLink component={comp.name} />
                    </div>
                    {comp.template && (() => {
                      // Version + upgrade badge for the environment selected at
                      // the top of the page: its own pin when it has one, else the
                      // app-wide pin. An env-scoped upgrade moves staging alone, so
                      // the app-wide pin (and prod) can legitimately stay behind.
                      const envPin = envPanelEnv ? data.envTemplateVersions?.[envPanelEnv]?.[comp.name] : undefined;
                      const effVersion = envPin ?? comp.templateVersion;
                      const behind =
                        envPanelEnv && comp.envUpgradeAvailable?.[envPanelEnv] !== undefined
                          ? comp.envUpgradeAvailable[envPanelEnv]
                          : !!comp.upgradeAvailable;
                      return (
                      <div className="component-row-template flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-gray-500">
                        <span className="truncate">
                          template{" "}
                          <span className="font-medium text-gray-500">
                            {comp.template}
                            {effVersion && (
                              <span className="text-gray-400">
                                {" "}
                                v{effVersion}
                                {envPin && envPin !== comp.templateVersion && (
                                  <span
                                    className="ml-1 rounded bg-gray-100 px-1 py-px text-[10px] text-gray-500"
                                    title={`${envPanelEnv} pins v${envPin}; the app-wide pin is v${comp.templateVersion}`}
                                  >
                                    {envPanelEnv} only · app-wide v{comp.templateVersion}
                                  </span>
                                )}
                              </span>
                            )}
                          </span>
                        </span>
                        {behind && (
                          <button
                            type="button"
                            onClick={onUpgrade}
                            className="rounded-full border border-amber-300 bg-amber-50 px-2 py-0.5 font-medium text-amber-800 hover:bg-amber-100"
                            title={`Upgrade available in ${envPanelEnv ?? "this environment"}: v${comp.latestVersion}`}
                          >
                            upgrade → v{comp.latestVersion}
                          </button>
                        )}
                        {(() => {
                          const eff = effectiveComponentEnvVars(comp, comp.envEnvVars, envPanelEnv);
                          if (eff.inheritAppVars) return null;
                          return (
                            <span
                              className="rounded-full bg-amber-50 px-2 py-0.5 font-medium text-amber-700"
                              title={
                                eff.envVars.length > 0
                                  ? `Curated in ${envPanelEnv ?? "this env"}: ${eff.envVars.map((e) => e.name).join(", ")}`
                                  : "Does not inherit app vars"
                              }
                            >
                              scoped env
                              {eff.envVars.length > 0 ? ` (${eff.envVars.length})` : ""}
                            </span>
                          );
                        })()}
                      </div>
                      );
                    })()}
                  </div>

                  {/* Right: replicas + status + preview eligibility */}
                  <div className="component-row-status flex flex-wrap items-center gap-2">
                    {!excludedFromValidation && replicas !== "—" && (
                      <span className="text-xs text-gray-400">
                        {replicas}{" "}
                        <span className="text-gray-300">replicas</span>
                      </span>
                    )}
                    {excludedFromValidation ? <span className="text-xs text-gray-500">Excluded from validation</span> : <StatusBadge status={compPhase} />}
                    {!comp.enabledInPreview && (
                      <span className="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-500">
                        no preview
                      </span>
                    )}
                  </div>
                </div>

                {/* One segmented control per card ("Values | Variables") instead
                    of stacked text disclosures — the two editors are peers, one
                    open at a time; clicking the active segment collapses it. */}
                {(() => {
                  const section = cardSection[comp.name] ?? null;
                  const appLevel = components.length === 1;
                  const hasValueOverrides = appLevel
                    ? Object.keys(data.rawValues ?? {}).length > 0 ||
                      Object.values(data.envRawValues ?? {}).some(
                        (v) => Object.keys(v ?? {}).length > 0,
                      )
                    : Object.keys(comp.values ?? {}).length > 0 ||
                      Object.values(comp.envValues ?? {}).some(
                        (v) => Object.keys(v ?? {}).length > 0,
                      );
                  // Badges reflect the environment selected at the top of the
                  // page: what this component actually renders with there.
                  const effEnv = effectiveComponentEnvVars(comp, comp.envEnvVars, envPanelEnv);
                  const envOverrideCount = effEnv.envVars.length;
                  const pick = (s: "values" | "env") => {
                    setManaging(false);
                    setActiveComponent(comp.name);
                    if (drawerEnv) visitEnvironment(comp.name, drawerEnv);
                    setCardSection((cur) => ({...cur, [comp.name]: s}));
                  };
                  const segClass = (active: boolean) =>
                    `inline-flex items-center gap-1 px-2.5 py-1 ${
                      active
                        ? "bg-gray-900 text-white"
                        : "bg-white text-gray-500 hover:bg-gray-50"
                    }`;
                  return (
                    <div className="component-row-actions inline-flex w-fit overflow-hidden rounded-md border border-gray-200 text-xs font-medium">
                      <button
                        type="button"
                        onClick={() => pick("values")}
                        aria-expanded={section === "values"}
                        className={segClass(section === "values")}
                      >
                        Values
                        {hasValueOverrides && section !== "values" && (
                          <span className="rounded-full bg-indigo-50 px-1.5 py-px text-[10px] text-indigo-600">
                            overrides
                          </span>
                        )}
                      </button>
                      <button
                        type="button"
                        onClick={() => pick("env")}
                        aria-expanded={section === "env"}
                        className={`${segClass(section === "env")} border-l border-gray-200`}
                      >
                        Variables
                        {!effEnv.inheritAppVars && section !== "env" && (
                          <span className="rounded-full bg-amber-50 px-1.5 py-px text-[10px] text-amber-700">
                            curated
                          </span>
                        )}
                        {effEnv.inheritAppVars && envOverrideCount > 0 && section !== "env" && (
                          <span
                            className="rounded-full bg-indigo-50 px-1.5 py-px text-[10px] text-indigo-600"
                            title={envPanelEnv ? `${envOverrideCount} variable(s) in ${envPanelEnv}` : undefined}
                          >
                            +{envOverrideCount}
                          </span>
                        )}
                      </button>
                      <button type="button" className="border-l border-gray-200 px-2.5 py-1 text-gray-500 hover:bg-gray-50" aria-label={`Settings for ${comp.name}`} onClick={() => {setActiveComponent(null); setFocusedManageIndex(components.indexOf(comp)); beginManage();}}>Settings</button>
                    </div>
                  );
                })()}
                </>}
                {/* Every component — single-source or composed — edits its
                    values through the same rich panel (scope tabs + effective
                    preview + layers). A single-component app edits the app-level
                    overlay (the sole component IS the app); composed components
                    edit their own values. Always mounted so unsaved buffers
                    survive switching sections; `open` controls rendering. */}
                <ComponentDrawer service={!!serviceScope} context={serviceScope ? "Service configuration" : undefined}
                  description={serviceScope ? "" : undefined}
                  open={activeComponent === comp.name} title={serviceScope?.title ?? `${comp.name} · ${drawerEnv ?? "Values"}`} onClose={() => setActiveComponent(null)}>
                {serviceScope ? (
                  <>
                  <div className="sw-banner mb-4 flex items-center gap-3"><WorkloadIcon type={comp.type??""}/><strong className="flex-1 text-sm">{comp.template || data.template.name} · v{data.envTemplateVersions?.[drawerEnv??""]?.[comp.name] || comp.templateVersion || data.template.version}</strong>
                    <Link className="text-sm font-medium text-blue-700" target="_blank" rel="noreferrer" to={`/templates/${encodeURIComponent(comp.template || data.template.name)}`}>Template details</Link></div>
                  <ServiceScope options={serviceScope} environment={drawerEnv ?? ""}
                    environments={envPanelStableNames} change={env => visitEnvironment(comp.name,env)} /></>
                ) : <label className="mb-4 flex items-center gap-3 text-sm">Environment
                  <select aria-label="Environment" value={drawerEnv ?? ""} onChange={e => visitEnvironment(comp.name,e.target.value)} className="rounded-md border border-gray-300 bg-white px-3 py-2">
                    {envPanelStableNames.map(env => <option key={env}>{env}</option>)}
                  </select>
                </label>}
                {!serviceScope && (
                <div className="component-editor-tabs">
                <button aria-pressed={cardSection[comp.name] === "values"} className="component-editor-tab" onClick={() => setCardSection(c => ({...c, [comp.name]: "values"}))}>Values</button>
                <button aria-pressed={cardSection[comp.name] === "env"} className="component-editor-tab" onClick={() => setCardSection(c => ({...c, [comp.name]: "env"}))}>Variables</button>
                <button aria-pressed={false} className="component-editor-tab" onClick={() => {setActiveComponent(null); setFocusedManageIndex(components.indexOf(comp)); beginManage();}}>{"Component settings"}</button>
                {onCompare && <button type="button" className="component-editor-tab" onClick={() => { setActiveComponent(null); onCompare(); }}>Compare environments</button>}
                </div>
                )}
                <ComponentValuesPanel
                  service={serviceScope && {
                    projectName: projectName ?? project,
                    serviceName: serviceScope.title,
                    envOpen: cardSection[comp.name] === "env",
                    settingsOpen: cardSection[comp.name] === "settings",
                    showSettings: () => setCardSection(c => ({...c, [comp.name]: "settings"})),
                    details: <>{inlineDefinition}{serviceScope.settings(drawerEnv ?? "")}</>,
                    clusters: serviceScope.clusters(drawerEnv ?? ""),
                    values: () => setCardSection(c => ({...c, [comp.name]: "values"})),
                    compare: () => { setActiveComponent(null); onCompare?.(); },
                    variables: () => setCardSection(c => ({...c, [comp.name]: "env"})),
                  }}
                  data={data}
                  project={project}
                  comp={comp}
                  currentEnvName={drawerEnv}
                  onSaved={onSaved}
                  appLevel={components.length === 1}
                  open={activeComponent === comp.name && (!!serviceScope || cardSection[comp.name] === "values")}
                />
                {/* Per-component env vars: add/override is the default view;
                    inheritance curation sits collapsed inside the panel. */}
                <div>
                  {(visitedEnvs[comp.name] ?? []).map(panelEnv => {
                      // The write is scoped to the environment selected at the
                      // top of the page (a preview edits its base env). The
                      // panel shows and edits the EFFECTIVE settings for it.
                      const eff = effectiveComponentEnvVars(comp, comp.envEnvVars, panelEnv);
                      return (
                        <div key={panelEnv} hidden={cardSection[comp.name] !== "env" || drawerEnv !== panelEnv}><ComponentEnvPanel
                          service={!!serviceScope}
                          componentName={comp.name}
                          env={panelEnv}
                          value={eff}
                          appCtx={{ project, appName: data.name, env: panelEnv }}
                          saving={envSavingFor === comp.name}
                          onSave={async (next) => {
                            if (!panelEnv) return;
                            setEnvSavingFor(comp.name);
                            const progress = toast.loading(
                              `Saving component variables for ${panelEnv} — publishing to GitOps…`,
                            );
                            try {
                              const req: UpdateAppRequest = {
                                envComponentEnvVars: {
                                  [panelEnv]: {
                                    [comp.name]: {
                                      inheritAppVars: next.inheritAppVars,
                                      envVars: next.envVars,
                                    },
                                  },
                                },
                              };
                              await updateApp(project, data.name, req);
                              toast.success(
                                `Component variables saved for ${panelEnv} and published.`,
                                { id: progress },
                              );
                              await onSaved();
                            } catch (e) {
                              toast.error(
                                e instanceof Error
                                  ? e.message
                                  : "Failed to save component variables",
                                { id: progress },
                              );
                            } finally {
                              setEnvSavingFor(null);
                            }
                          }}
                        /></div>
                      );
                    })}
                </div>
                {serviceScope && <ServiceDraftFooter/>}
                </ComponentDrawer>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

// ComponentValuesPanel is the ONE per-component values editor used for every
// component (single-source or composed). The developer edits a minimal per-env
// (or preview) override; the full "Effective (as deployed)" is hidden behind a
// disclosure and, when shown, tints each value by origin (your env / your all-envs
// / inherited) with hover click-to-override/reset. There is no "all envs" tab — the
// template/platform layer owns cross-env defaults, merged into each env's base. A
// single-component app's sole component IS the app, so it edits app-level
// envRawValues and previews via previewAppValues; a composed component edits
// envComponentValues and previews via previewTemplateEffectiveValues
// (asComponentOverlay, so the stored platform overrides are included).
//
// COMP_BASE_SCOPE is tracked read-only (the developer's existing all-envs overlay)
// to feed the preview base and the "your all-envs" tint; it is not an editable tab.
const COMP_BASE_SCOPE = "__base__";

const isPathPrefix = (a: string[], b: string[]) =>
  a.length <= b.length && a.every((s, i) => b[i] === s);

// countExtraOverrides counts the overlay leaves NOT owned by any projected path —
// surfaced in the form view so overrides made in Advanced (or saved before the
// projection existed) stay visible instead of silently riding along.
function countExtraOverrides(
  obj: Record<string, unknown>,
  projected: string[][],
  prefix: string[] = [],
): number {
  let n = 0;
  for (const [k, v] of Object.entries(obj)) {
    const path = [...prefix, k];
    if (projected.some((p) => isPathPrefix(p, path))) continue;
    const isMap = typeof v === "object" && v !== null && !Array.isArray(v);
    if (isMap && Object.keys(v as object).length > 0) {
      // A projected path deeper in this subtree may still own parts of it.
      n += countExtraOverrides(v as Record<string, unknown>, projected, path);
    } else {
      n += 1;
    }
  }
  return n;
}

function ComponentValuesPanel({
  service,
  data,
  project,
  comp,
  currentEnvName,
  onSaved,
  appLevel,
  open,
}: {
  data: AppDetailType;
  project: string;
  comp: ComponentSummary;
  service?: { serviceName:string; projectName:string; envOpen:boolean; settingsOpen:boolean; showSettings:()=>void; details:React.ReactNode; clusters:string[]; values:()=>void; compare: () => void; variables: () => void };
  currentEnvName: string | null;
  onSaved: () => Promise<void>;
  // appLevel = the app has exactly one component, so this panel edits the
  // app-level overlay (rawValues) rather than the component's own values.
  appLevel: boolean;
  // Controlled by the card's "Values | Variables" segmented control — the panel
  // owns no toggle of its own. State (buffers, dirty scopes) survives close/
  // reopen because the component stays mounted; we just render nothing.
  open: boolean;
}) {
  const workspace = useContext(ComponentDraftContext);
  const stableEnvs = (data.environments ?? [])
    .filter((e) => e.envType !== "preview")
    .map((e) => e.envName);
  // Scopes: base (all envs) + each stable env + the shared preview band. The
  // preview scope shows when the app supports previews — for a composed component
  // only when that component is actually rendered into previews (enabledInPreview).
  // Single-source stores the band under envRawValues.preview; a composed component
  // under EnvironmentDefaults.preview.ComponentValues (surfaced as envValues.preview).
  const showPreview =
    data.previewsEnabled !== false &&
    (appLevel || comp.enabledInPreview);
  // Editable scopes (tabs): each stable env + the preview band. The component
  // "all envs" scope is dropped — the template/platform layer owns cross-env
  // defaults (already merged into each env's base). `scopes` still tracks
  // COMP_BASE_SCOPE read-only (the developer's existing all-envs overlay) so it
  // keeps feeding the preview base and tints as "your all-envs".
  const tabScopes = [...stableEnvs, ...(showPreview ? [PREVIEW_SCOPE] : [])];
  const scopes = [COMP_BASE_SCOPE, ...tabScopes];

  // devAllEnvs is the developer's legacy shared (all-envs) overlay. There's no
  // "all envs" tab anymore, but any existing one keeps deploying — folded into every
  // env's base below so per-env diffs stay minimal, and tinted "your all-envs".
  const devAllEnvs = (appLevel ? data.rawValues : comp.values) ?? {};
  // storedOverride is the developer's persisted overlay for a scope — the minimal
  // diff we save and diff the editor against.
  const storedOverride = (s: string): Record<string, unknown> => {
    if (s === COMP_BASE_SCOPE) return devAllEnvs;
    return serviceEnvValues(data, comp.name, appLevel)[s] ?? {};
  };
  const savedText = (s: string): string => stringifyOverlay(storedOverride(s));

  // The environment is chosen ONLY by the page's env pipeline widget — the
  // panel follows it (one selector; the panel can never disagree with the
  // header). The preview band is the one scope the widget can't express, so it
  // stays a local toggle, snapping back whenever the widget selection changes.
  const [previewBand, setPreviewBand] = useState(false);
  useEffect(() => {
    setPreviewBand(false);
    setYamlError(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentEnvName]);
  const selectedIsPreview =
    (data.environments ?? []).find((e) => e.envName === currentEnvName)
      ?.envType === "preview";
  const followedEnv =
    currentEnvName && stableEnvs.includes(currentEnvName)
      ? currentEnvName
      : (stableEnvs[0] ?? null);
  const scope =
    (previewBand || selectedIsPreview) && showPreview
      ? PREVIEW_SCOPE
      : (followedEnv ?? COMP_BASE_SCOPE);
  const [showEffective, setShowEffective] = useState(false);
  const [previewError, setPreviewError] = useState(false);
  // baseByScope caches the CONCISE platform base per scope (template ⊕ platform ⊕
  // shared dev overlay for the env, WITHOUT chart defaults) — fetched lazily to seed
  // the editor. See the fetch effect below.
  const [baseByScope, setBaseByScope] = useState<
    Record<string, Record<string, unknown>>
  >({});
  // The template's developer-facing values projection, and the chart-INCLUSIVE base
  // used only to prefill it (the projected keys' defaults live in the chart layer
  // that baseByScope drops). fullByScope is fetched only when a projection exists.
  const [sections, setSections] = useState<ValueSection[]>([]);
  const [projection, setProjection] = useState<ValueField[]>([]);
  const [fullByScope, setFullByScope] = useState<
    Record<string, Record<string, unknown>>
  >({});
  // Set once the developer asks to see the whole platform base (one-way reveal).
  const [showAllValues, setShowAllValues] = useState(false);
  // When a projection exists, the DEFAULT surface is a tri-state form (a lens
  // over the same YAML buffer); "Advanced" shows the buffer itself. Revealing all
  // platform values forces YAML — the form can't represent the whole base.
  const [viewMode, setViewMode] = useState<"form" | "yaml">("form");
  const [formInvalid, setFormInvalid] = useState(false);
  const [bannerDismissed, setBannerDismissed] = useState(false);
  // seedText is what the editor shows: the platform base for the scope with the
  // developer's stored override merged on top. Before the base loads it is just the
  // stored override (base = {}), so the same buffer round-trips unchanged.
  const seedText = (s: string): string =>
    stringifyOverlay(mergeOverlay(baseByScope[s] ?? {}, storedOverride(s)));
  const [texts, setTexts] = useState<Record<string, string>>(() => {
    const m: Record<string, string> = {};
    for (const s of scopes) m[s] = savedText(s);
    return m;
  });
  const [yamlError, setYamlError] = useState<string | null>(null);
  const saving = workspace?.locked ?? false;
  const [preview, setPreview] = useState<Record<string, unknown> | null>(null);
  const [chartAvailable, setChartAvailable] = useState(true);
  const [configVars, setConfigVars] = useState<ConfigVariables | null>(null);
  const { user } = useAuth();
  const isOrgAdmin = user?.role === "org_admin";

  const templateName = appLevel ? data.template.name : comp.template ?? "";

  const draftBaselines = useRef<Record<string, Record<string, unknown>>>({});
  const persistedValuesKey = JSON.stringify(scopes.map(s => [s, storedOverride(s)]));
  // Re-seed pristine editors whenever the persisted overlays change (e.g. after a save
  // reloads the app) — back to base ⊕ the new stored override.
  useEffect(() => {
    const m: Record<string, string> = {};
    for (const s of scopes) if (!touchedScopesRef.current.has(s)) {m[s] = seedText(s); draftBaselines.current[s] = structuredClone(storedOverride(s));}
    setTexts(current => ({...current, ...m}));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [persistedValuesKey]);

  useEffect(() => {
    listConfigVariables(project)
      .then(setConfigVars)
      .catch(() => setConfigVars({ platform: [], vars: [] }));
  }, [project]);

  // Scopes the USER actually edited (typed, used the form, or revealed all
  // values). Programmatic writes — persisted-state seeding, the projection
  // seed — don't count, so a merely-VISITED tab (whose projection seed diffs
  // structurally via its live required fields) is never saved as a side effect
  // of saving another tab. Cleared only after a successful explicit save.
  const touchedScopesRef = useRef<Set<string>>(new Set());
  const activeText = texts[scope] ?? "";
  const setActiveText = (t: string) => {
    if (saving) return;
    touchedScopesRef.current.add(scope);
    setTexts((cur) => ({ ...cur, [scope]: t }));
  };
  // overlayFor is what save would persist for a scope: its buffer diffed
  // against the concise platform base. A never-visited scope is inherently
  // clean (its buffer is the stored-only text and its base is unfetched, so the
  // diff reproduces the stored override exactly).
  const overlayFor = (s: string) => {
    const parsed = parseYamlOverlay(texts[s] ?? "");
    return {
      overlay: diffOverlay(baseByScope[s] ?? {}, parsed.value ?? {}),
      error: parsed.error,
    };
  };
  // Save covers EVERY edited env tab in one request (one publish, one gitops
  // commit) — saving only the active tab silently discarded the other tabs'
  // edits on the post-save reload. Structural comparison keeps a reformat or an
  // untouched projection seed from reading as dirty.
  const dirtyScopes = tabScopes.filter((s) => {
    if (!touchedScopesRef.current.has(s)) return false;
    const { overlay, error } = overlayFor(s);
    return error !== null || !deepEqual(overlay, storedOverride(s));
  });
  const parsedActive = parseYamlOverlay(activeText);
  const activeOverlay = diffOverlay(
    baseByScope[scope] ?? {},
    parsedActive.value ?? {},
  );
  // Which surface to show: the tri-state form is the default whenever the
  // template declares a projection and the developer hasn't revealed the whole
  // base (the form can't represent "everything", so reveal forces YAML).
  const fields = useMemo(() => service && !hasProjection(projection)
    ? scalarFields(mergeOverlay(fullByScope[scope] ?? baseByScope[scope] ?? {}, storedOverride(scope)))
    : projection, [!!service, projection, fullByScope, baseByScope, scope, persistedValuesKey]);
  const projectionActive = hasProjection(projection) && !showAllValues;
  const formAvailable = service ? hasProjection(fields) : projectionActive;
  const view = formAvailable ? viewMode : "yaml";
  const sharedScopes = Object.fromEntries(dirtyScopes.map(s => [s, {
    before: draftBaselines.current[s] ?? {},
    after: overlayFor(s).overlay,
    error: s === scope && view === "form" && formInvalid ? "Invalid form" : overlayFor(s).error,
  }]));
  const sharedKey = JSON.stringify(sharedScopes);
  useEffect(() => {
    workspace?.report(comp.name, dirtyScopes.length ? {
      component: comp.name, appLevel, scopes: sharedScopes,
      discard: env => {
        const targets = env ? [env] : dirtyScopes;
        for (const target of targets) touchedScopesRef.current.delete(target);
        setTexts(old => ({...old, ...Object.fromEntries(targets.map(s => [s, seedText(s)]))}));
        if (targets.includes(scope)) setYamlError(null);
      },
      committed: () => {
        for (const [s, change] of Object.entries(sharedScopes)) {
          touchedScopesRef.current.delete(s);
          draftBaselines.current[s] = structuredClone(change.after);
        }
      },
    } : null);
  }, [sharedKey, workspace?.report]);
  useEffect(() => () => workspace?.report(comp.name, null), [workspace?.report, comp.name]);


  // The env whose effective values we preview: the selected env scope, else the
  // currently-viewed env, else the first stable env.
  const previewEnv =
    scope !== COMP_BASE_SCOPE && scope !== PREVIEW_SCOPE
      ? scope
      : currentEnvName && stableEnvs.includes(currentEnvName)
        ? currentEnvName
        : stableEnvs[0] ?? "";

  const isPreviewScope = scope === PREVIEW_SCOPE;

  // Lazily fetch the CONCISE platform base for the active scope (template ⊕ platform
  // ⊕ the shared dev overlay for the env, WITHOUT the chart's default keys) so the
  // editor can be pre-filled with the platform-curated values instead of a blank
  // box. skipChart keeps it to the opinionated surface; asComponentOverlay merges
  // the stored platform override for the env.
  useEffect(() => {
    if (!open) return;
    const targetEnv = isPreviewScope ? previewEnv : scope;
    if (!targetEnv || scope === COMP_BASE_SCOPE || baseByScope[scope] !== undefined)
      return;
    let cancelled = false;
    const req = appLevel
      ? previewAppValues(
          project,
          data.name,
          targetEnv,
          { rawValues: devAllEnvs, envRawValues: {} },
          isPreviewScope,
          true, // skipChart
        )
      : previewTemplateEffectiveValues(
          templateName,
          targetEnv,
          "",
          { defaultValues: devAllEnvs, envValues: {} },
          isPreviewScope,
          true, // asComponentOverlay
          true, // skipChart
        );
    req
      .then((res) => {
        if (cancelled) return;
        setBaseByScope((c) => ({
          ...c,
          [scope]: (res.values as Record<string, unknown>) ?? {},
        }));
        // The projection rides this response. When the template declares one, also
        // pull the chart-INCLUSIVE base for prefilling it — the projected keys'
        // real defaults live in the chart layer that skipChart drops above.
        const fields = res.developerValues ?? [];
        setSections(res.developerValueSections ?? []);
        setProjection(fields);
        if ((!service && !hasProjection(fields)) || fullByScope[scope] !== undefined) return;
        const fullReq = appLevel
          ? previewAppValues(
              project,
              data.name,
              targetEnv,
              { rawValues: devAllEnvs, envRawValues: {} },
              isPreviewScope,
              false, // keep chart defaults
            )
          : previewTemplateEffectiveValues(
              templateName,
              targetEnv,
              "",
              { defaultValues: devAllEnvs, envValues: {} },
              isPreviewScope,
              true,
              false, // keep chart defaults
            );
        fullReq
          .then((full) => {
            if (!cancelled)
              setFullByScope((c) => ({
                ...c,
                [scope]: (full.values as Record<string, unknown>) ?? {},
              }));
          })
          .catch(() => {
            if (!cancelled) setFullByScope((c) => ({ ...c, [scope]: {} }));
          });
      })
      .catch(() => {
        if (!cancelled) setBaseByScope((c) => ({ ...c, [scope]: {} }));
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, scope, previewEnv, isPreviewScope, appLevel, project, data.name, templateName]);

  // Once the base arrives, seed the editor with base ⊕ stored override — but only if
  // the developer hasn't already started editing (buffer still the stored-only text).
  //
  // When the template declares a projection and this scope has no stored override,
  // the seed is the PROJECTION instead — the keys that are the developer's, prefilled
  // from the chart-inclusive base. A scope that already carries an override keeps the
  // plain base ⊕ override seed; we never rewrite existing work.
  useEffect(() => {
    const base = baseByScope[scope];
    if (base === undefined) return;
    const stored = storedOverride(scope);
    const useProjection =
      hasProjection(projection) &&
      !showAllValues &&
      Object.keys(stored).length === 0;
    const full = fullByScope[scope];
    if (useProjection && full === undefined) return; // wait for the full base
    setTexts((cur) => {
      const buf = cur[scope] ?? "";
      if (buf !== stringifyOverlay(stored)) return cur;
      const seeded = useProjection
        ? stringifyProjection(full, projection)
        : stringifyOverlay(mergeOverlay(base, stored));
      return buf === seeded ? cur : { ...cur, [scope]: seeded };
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [baseByScope, fullByScope, projection, showAllValues, scope]);

  // Reveal the whole platform base for this scope. One-way and non-destructive: the
  // developer's current buffer is merged on top so nothing typed is lost.
  function revealAllValues() {
    const base = baseByScope[scope] ?? {};
    const parsed = parseYamlOverlay(texts[scope] ?? "").value ?? {};
    setShowAllValues(true);
    touchedScopesRef.current.add(scope);
    setTexts((cur) => ({
      ...cur,
      [scope]: stringifyOverlay(mergeOverlay(base, parsed)),
    }));
  }

  // Debounced effective-values preview, reflecting unsaved edits to both layers.
  useEffect(() => {
    // Only fetch the effective when it's actually on screen (panel open + the
    // hidden-by-default effective expanded) — a page of components would otherwise
    // fire a preview per component on mount.
    if (!open || !showEffective || !previewEnv) return;
    let live = true;
    if (service) { setPreview(null); setPreviewError(false); }
    const baseParsed = parseYamlOverlay(texts[COMP_BASE_SCOPE] ?? "");
    const previewParsed = parseYamlOverlay(texts[PREVIEW_SCOPE] ?? "");
    const envParsed = parseYamlOverlay(texts[previewEnv] ?? "");
    if (baseParsed.error || envParsed.error || previewParsed.error) return; // keep last good preview
    // The editor buffers hold base ⊕ the developer's diff; send only the DIFF as the
    // per-env / preview overlay so the effective is layered exactly like it deploys
    // (the platform base is already included server-side, not re-sent as a raw
    // overlay). devAllEnvs (COMP_BASE) is the shared overlay and goes in verbatim.
    const envDiff = diffOverlay(baseByScope[previewEnv] ?? {}, envParsed.value ?? {});
    const previewDiff = diffOverlay(
      baseByScope[PREVIEW_SCOPE] ?? {},
      previewParsed.value ?? {},
    );
    const handle = setTimeout(() => {
      // Composed component on the preview scope: preview the base env's effective
      // with the template's preview defaults + the preview override on top.
      const req =
        !appLevel && isPreviewScope
          ? previewTemplateEffectiveValues(
              templateName,
              previewEnv,
              "",
              {
                defaultValues: baseParsed.value ?? {},
                envValues: { preview: previewDiff },
              },
              true,
              true, // asComponentOverlay: merge the stored platform override
            )
          : appLevel
            ? isPreviewScope
              ? // Single-component app on the preview scope: same as composed —
                // layer the template's preview defaults + the preview override
                // (sent under the reserved "preview" key) on the base env.
                previewAppValues(
                  project,
                  data.name,
                  previewEnv,
                  {
                    rawValues: baseParsed.value ?? {},
                    envRawValues: { preview: previewDiff },
                  },
                  true,
                )
              : previewAppValues(project, data.name, previewEnv, {
                  rawValues: baseParsed.value ?? {},
                  envRawValues: { [previewEnv]: envDiff },
                })
            : previewTemplateEffectiveValues(
                templateName,
                previewEnv,
                "",
                {
                  defaultValues: baseParsed.value ?? {},
                  envValues: { [previewEnv]: envDiff },
                },
                false,
                true, // asComponentOverlay: merge the stored platform override
              );
      req
        .then((res) => {
          if (!live) return;
          setPreview((res.values as Record<string, unknown>) ?? {});
          setChartAvailable(res.chartDefaultsAvailable);
        })
        .catch(() => {
          if (live && service) setPreviewError(true);
        });
    }, 400);
    return () => { live = false; clearTimeout(handle); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, showEffective, project, data.name, previewEnv, texts, appLevel, templateName, isPreviewScope]);

  async function reloadScope() {
    if (!window.confirm(`Discard your ${scope} draft and load its latest saved values?`)) return;
    try {
      const {app: latest} = await getApp(project, data.name);
      const stored = serviceEnvValues(latest, comp.name, appLevel)[scope] ?? {};
      draftBaselines.current[scope] = structuredClone(stored);
      touchedScopesRef.current.delete(scope);
      setTexts(old => ({...old, [scope]: stringifyOverlay(mergeOverlay(baseByScope[scope] ?? {}, stored))}));
      setYamlError(null);
      await onSaved();
    } catch {toast.error("Could not load the latest values. Your draft is preserved.");}
  }

  const scopeLabel = (s: string) =>
    s === COMP_BASE_SCOPE ? "all envs" : s === PREVIEW_SCOPE ? "preview" : s;
  const overridden = (s: string): boolean => {
    if (s === COMP_BASE_SCOPE) return false;
    const src = storedOverride(s);
    return !!src && Object.keys(src).length > 0;
  };

  // Origin-tint inputs for the Effective view: the leaf paths this env's override
  // sets ("your {env}") — the DIFF of the editor vs the platform base — and the
  // developer's read-only all-envs overlay ("your all-envs").
  const scopePaths = leafPaths(activeOverlay);
  const basePaths = leafPaths(devAllEnvs);

  const extraCount = projectionActive
    ? countExtraOverrides(
        activeOverlay,
        projection.flatMap((f) => declaredPaths(f).map(splitPath)),
      )
    : 0;

  // Click-to-override / reset: mutate the CURRENT scope's overlay buffer (marks it
  // dirty; the debounced preview + tints refresh automatically). Uses Helm-safe
  // set/delete (arrays whole; empty ancestors pruned).
  const editScope = (fn: (o: Record<string, unknown>) => Record<string, unknown>) => {
    if (saving) return;
    const cur = parseYamlOverlay(texts[scope] ?? "").value ?? {};
    touchedScopesRef.current.add(scope);
    setTexts((c) => ({ ...c, [scope]: stringifyOverlay(fn(cur)) }));
    setYamlError(null);
  };
  const onOverride = (path: string[], value: unknown) =>
    editScope((o) => setAtPath(o, path, value));
  const onReset = (path: string[]) => editScope((o) => deleteAtPath(o, path));
  // Form fan-out: a field's primary path + mirrors are written/cleared in ONE
  // buffer update — sequential editScope calls in the same tick would each parse
  // the stale buffer and drop the earlier write.
  const onSetMany = (paths: string[][], value: unknown) =>
    editScope((o) => paths.reduce((acc, p) => setAtPath(acc, p, value), o));
  const onInheritMany = (paths: string[][]) =>
    editScope((o) => paths.reduce((acc, p) => deleteAtPath(acc, p), o));

  if (!open) return null;
  return (
    <div className={service ? "service-values" : "mt-2"}>
      {service ? <>
        <div className="component-editor-tabs">
          {formAvailable && <button aria-pressed={!service.envOpen && !service.settingsOpen && view === "form"} disabled={!!parsedActive.error} onClick={()=>{service.values();setViewMode("form")}}><SlidersHorizontal size={15}/>Form</button>}
          <button aria-pressed={!service.envOpen && !service.settingsOpen && view === "yaml"} onClick={()=>{service.values();setViewMode("yaml")}}><CodeXml size={15}/>Values</button>
          <button aria-pressed={service.envOpen} onClick={service.variables}><Braces size={15}/>Variables &amp; secrets</button>
          <button aria-pressed={service.settingsOpen} onClick={service.showSettings}>Settings</button>
        </div>
        {service.settingsOpen ? service.details : <>
        <p className="mb-3 text-xs text-slate-500">{comp.name} · {service.envOpen ? currentEnvName : scopeLabel(scope)} · {service.envOpen ? "Service overrides take precedence over project variables." : "Cluster overrides take precedence."}</p>
        {service.envOpen ? null : <div className="mb-3 flex flex-wrap gap-4 text-xs text-blue-700">
          {showPreview && !selectedIsPreview && <button onClick={() => setPreviewBand(v => !v)}>{isPreviewScope ? "Back to environment" : "Preview overrides"}</button>}
          <button onClick={service.compare}>Compare environments</button>
        </div>}
        </>}
      </> : (
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
        {/* The env comes from the page's env widget (one selector); only the
            preview band — which the widget can't express — toggles here.
            Unsaved edits across envs still batch into ONE save: switch env
            up top, edit, switch back — buffers persist per env. */}
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-[11px] font-medium text-gray-600">
            {scopeLabel(scope)}
            {overridden(scope) ? " ●" : ""} values
          </span>
          {showPreview && !selectedIsPreview && (
            <button
              type="button"
              onClick={() => setPreviewBand((v) => !v)}
              title={
                scope === PREVIEW_SCOPE
                  ? `Back to ${followedEnv ?? "the selected environment"}`
                  : "Values applied to every preview, on top of the base env"
              }
              className={`rounded-full px-2 py-0.5 text-[11px] font-medium transition-colors ${
                scope === PREVIEW_SCOPE
                  ? "bg-indigo-600 text-white"
                  : "border border-indigo-200 text-indigo-600 hover:bg-indigo-50"
              }`}
            >
              Preview band
            </button>
          )}
          {dirtyScopes.length > 0 && (
            <span className="text-[11px] text-amber-600">
              unsaved: {dirtyScopes.map(scopeLabel).join(", ")}
            </span>
          )}
        </div>
        <div className="flex items-center gap-2">
          {projectionActive && (
            <div className="inline-flex overflow-hidden rounded-md border border-gray-200 text-[11px] font-medium">
              <button
                type="button"
                onClick={() => {
                  // The form derives from the buffer, so it needs a parseable one.
                  if (parsedActive.error) {
                    toast.error(
                      "Fix the YAML first — the form needs a valid document.",
                    );
                    return;
                  }
                  setViewMode("form");
                }}
                className={`px-2 py-0.5 ${
                  view === "form"
                    ? "bg-gray-900 text-white"
                    : "bg-white text-gray-500 hover:bg-gray-50"
                }`}
              >
                Form
              </button>
              <button
                type="button"
                onClick={() => setViewMode("yaml")}
                className={`px-2 py-0.5 ${
                  view === "yaml"
                    ? "bg-gray-900 text-white"
                    : "bg-white text-gray-500 hover:bg-gray-50"
                }`}
              >
                Advanced
              </button>
            </div>
          )}

        </div>
      </div>

      )}
      <div hidden={service?.envOpen || service?.settingsOpen}>
      <div className={service ? "service-editor-grid" : "contents"}>
      <div className={service ? "min-w-0" : "contents"}>
      {/* Curate-nudge for platform admins: this template gives developers no
          focused surface, so they're looking at the whole platform base. */}
      {isOrgAdmin && !hasProjection(fields) &&
        !bannerDismissed &&
        !hasProjection(projection) &&
        baseByScope[scope] !== undefined &&
        templateName !== "" && (
          <div className="mb-2 flex items-start justify-between gap-2 rounded-md bg-amber-50 px-3 py-2">
            <p className="text-xs text-amber-700">
              This template doesn't declare developer values, so developers see
              the full platform base here.{" "}
              <Link
                to={`/templates/${encodeURIComponent(templateName)}#developer-values`}
                className="font-medium underline"
              >
                Curate developer values
              </Link>{" "}
              on the template page to give them a focused surface.
            </p>
            <button
              type="button"
              onClick={() => setBannerDismissed(true)}
              className="shrink-0 text-xs text-amber-500 hover:text-amber-700"
            >
              ✕
            </button>
          </div>
        )}

      {view === "form" ? (
        <>
          {!service && <p className="mb-2 text-xs text-gray-400">
            The settings this template exposes for{" "}
            {isPreviewScope ? "previews" : scope}. Untouched fields inherit the
            platform value and save nothing — only fields you set are stored.
          </p>}
          {fullByScope[scope] === undefined ? (
            <div className="rounded-lg border border-gray-200 p-4 text-xs text-gray-400">
              Loading fields…
            </div>
          ) : (
            <ProjectionForm
              sections={sections}
              service={!!service}
              key={scope}
              fields={fields}
              overlay={activeOverlay}
              effectiveFull={fullByScope[scope] ?? null}
              onSet={onSetMany}
              onInherit={onInheritMany}
              onValidity={(ok) => setFormInvalid(!ok)}
            />
          )}
          {extraCount > 0 && (
            <p className="mt-2 text-xs text-gray-400">
              {extraCount} additional override{extraCount === 1 ? "" : "s"} set
              outside these fields —{" "}
              <button
                type="button"
                onClick={() => setViewMode("yaml")}
                className="underline hover:text-gray-600"
              >
                view in {service ? "Values" : "Advanced"}
              </button>
              .
            </p>
          )}
        </>
      ) : (
        <>
          {service ? projectionActive && <button type="button" className="mb-2 text-xs text-blue-700" onClick={revealAllValues}>Show all platform values</button> : projectionActive ? (
            <p className="mb-2 text-xs text-gray-400">
              The settings this template exposes for{" "}
              {isPreviewScope ? "previews" : scope}, pre-filled with their current
              values — uncomment a line to override it.{" "}
              <span className="rounded-sm bg-indigo-50 px-1 text-indigo-600">
                Your changes
              </span>{" "}
              are highlighted; only the difference is saved.{" "}
              <button
                type="button"
                onClick={revealAllValues}
                className="underline hover:text-gray-600"
              >
                Show all platform values
              </button>{" "}
              for anything not listed.
            </p>
          ) : (
            <p className="mb-2 text-xs text-gray-400">
              Pre-filled with the platform base for{" "}
              {isPreviewScope ? "previews" : scope} (template ⊕ platform defaults).{" "}
              <span className="rounded-sm bg-indigo-50 px-1 text-indigo-600">
                Your changes
              </span>{" "}
              are highlighted; only the difference is saved. Expand the effective
              below for the full as-deployed values. Reference{" "}
              <code className="font-mono">{"((platform.*))"}</code> /{" "}
              <code className="font-mono">{"((vars.*))"}</code> tokens.
            </p>
          )}
          <Suspense
            fallback={
              <div className="rounded-lg border border-gray-200 p-4 text-xs text-gray-400">
                Loading editor…
              </div>
            }
          >
            <ValuesEditor
              key={scope}
              readOnly={saving}
              variableContext={service ? {
                ...serviceVariableContext(service.projectName, service.serviceName, data.name, isPreviewScope ? "" : scope, comp.name),
                "((platform.cluster))": service.clusters.join(", "),
              } : undefined}
              label={service ? `values.yaml · ${scopeLabel(scope)}` : `Your override — ${scopeLabel(scope)}`}
              value={activeText}
              configVars={configVars}
              highlightBase={baseByScope[scope]}
              placeholder={"# e.g.\nresources:\n  requests:\n    cpu: 200m"}
              onChange={setActiveText}
              onValidChange={(_, err) => setYamlError(err)}
            />
          </Suspense>
          {yamlError && (
            <p className="mt-2 text-xs text-red-600">Invalid YAML: {yamlError}</p>
          )}
        </>
      )}

      {service && <>
        <button className="my-3 text-sm text-blue-700" disabled={saving} onClick={reloadScope}>Reload saved values</button>
        <details><summary className="cursor-pointer text-sm font-semibold">Overrides · {scopeLabel(scope)}</summary>
          <pre>{parsedActive.error || stringifyOverlay(activeOverlay) || "No overrides"}</pre>
        </details>
      </>}
      </div>
      <div className={service ? "min-w-0" : "contents"}>
      {service ? <button className="text-sm font-semibold" onClick={()=>setShowEffective(v=>!v)}>{showEffective?"▾":"▸"} Effective values</button> : (
      <button
        type="button"
        onClick={() => setShowEffective((v) => !v)}
        aria-expanded={showEffective}
        className="mt-3 inline-flex items-center gap-1 text-xs font-medium text-gray-500 hover:text-gray-700"
      >
        <span className={`transition-transform ${showEffective ? "rotate-90" : ""}`}>
          ▸
        </span>
        {showEffective ? "Hide" : "Show"} effective —{" "}
        {isPreviewScope ? "preview" : previewEnv || "env"} (as deployed)
      </button>)}
      {service ? showEffective && <><pre>{parsedActive.error ? "Fix the YAML to preview changes." : previewError ? "Preview unavailable" : preview ? stringifyOverlay(preview) : "Loading effective values…"}</pre><p className="text-xs text-slate-500">Before cluster overrides and token resolution.{!chartAvailable && " Chart defaults unavailable."}</p></> : showEffective && (
        <div className="mt-2">
          <EffectiveValuesView
            effective={preview}
            scopePaths={scopePaths}
            basePaths={basePaths}
            scopeLabel={scopeLabel(scope)}
            onOverride={onOverride}
            onReset={onReset}
          />
          {!chartAvailable && (
            <p className="mt-1 text-xs text-gray-400">
              Chart defaults aren't readable for this template; effective shows the
              platform base + overrides only.
            </p>
          )}
          <p className="mt-1 text-xs text-gray-400">
            Routing/cluster resolution and{" "}
            <code className="font-mono">{"((…))"}</code> tokens are resolved at
            deploy.
          </p>
        </div>
      )}
      </div></div>
      {service && <div className="mt-4 rounded-xl border border-slate-200 p-4 text-sm">
        <strong>Deployment plan · {scopeLabel(scope)}</strong>
        <p className="mt-2 break-words text-slate-600">{isPreviewScope ? "Shared preview overrides" : service.clusters.join(", ") || "Environment defaults"}</p>
      </div>}
      </div>
      {!service && <div className="inspector-savebar sticky bottom-0 mt-4 flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 bg-white py-3">
        <button type="button" disabled={saving} onClick={reloadScope} className="text-xs text-gray-600 hover:text-gray-900">Reload saved values</button>
      </div>}
    </div>
  );
}

function QuickStat({
  label,
  value,
  mono,
  hint,
  tone,
}: {
  label: string;
  value: string;
  mono?: boolean;
  /** One-line detail under the value (e.g. per-component tags when mixed). */
  hint?: string;
  /** "warning" tints the value amber — the number needs a second look. */
  tone?: "warning";
}) {
  return (
    <div className="min-w-0 px-4 py-3">
      <p className="text-xs text-gray-500">{label}</p>
      <p
        className={`mt-0.5 text-lg font-semibold ${tone === "warning" ? "text-amber-700" : "text-gray-900"} ${mono ? "font-mono" : ""}`}
      >
        {value}
      </p>
      {hint && (
        <p className="mt-0.5 truncate font-mono text-xs text-gray-500" title={hint}>
          {hint}
        </p>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Tab: Env Vars
// ---------------------------------------------------------------------------

// Source badge colours matching the hierarchy levels
const sourceBadge: Record<string, { bg: string; label: string }> = {
  org: { bg: "bg-blue-50 text-blue-700", label: "Org" },
  environment: { bg: "bg-purple-50 text-purple-700", label: "Env-type" },
  project: { bg: "bg-amber-50 text-amber-700", label: "Project" },
  "project-environment": { bg: "bg-amber-50 text-amber-800", label: "Project-Env" },
  stack: { bg: "bg-teal-50 text-teal-700", label: "Stack" },
  "stack-environment": { bg: "bg-teal-50 text-teal-800", label: "Stack-Env" },
  app: { bg: "bg-emerald-50 text-emerald-700", label: "App" },
  "app-environment": { bg: "bg-gray-100 text-gray-700", label: "App-Env" },
};

function SourceBadge({ source }: { source: string }) {
  const cfg = sourceBadge[source] ?? { bg: "bg-gray-100 text-gray-600", label: source };
  return (
    <span className={`inline-block rounded-full px-2 py-0.5 text-xs font-medium ${cfg.bg}`}>
      {cfg.label}
    </span>
  );
}

function ResolvedEnvPanel({
  project,
  appName,
  envName,
}: {
  project: string;
  appName: string;
  envName: string;
}) {
  const [vars, setVars] = useState<ResolvedEnvVar[]>([]);
  const [configMapName, setConfigMapName] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    setLoading(true);
    setError(null);
    getResolvedEnvConfig(project, appName, envName)
      .then((res) => {
        setVars(res.vars ?? []);
        setConfigMapName(res.configMapName ?? "");
      })
      .catch((err) => setError(err instanceof Error ? err.message : "Failed to load"))
      .finally(() => setLoading(false));
  }, [project, appName, envName]);

  useEffect(() => { load(); }, [load]);

  return (
    <div className="rounded-lg border border-gray-200 bg-white">
      <div className="flex items-center justify-between border-b border-gray-100 px-6 py-4">
        <div>
          <div className="flex items-center gap-2">
            <h3 className="text-sm font-medium text-gray-900">Resolved variables</h3>
            {!loading && vars.length > 0 && (
              <span className="rounded-full bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-600">
                {vars.length}
              </span>
            )}
          </div>
          <p className="mt-0.5 text-xs text-gray-500">
            Merged view for <span className="font-mono font-medium">{envName}</span> — shows which hierarchy level wins each key.
          </p>
          {configMapName && (
            <p className="mt-0.5 text-xs text-gray-400">
              K8s ConfigMap:{" "}
              <code className="rounded bg-gray-100 px-1 py-0.5 font-mono text-xs">
                {configMapName}
              </code>
              <span className="ml-1">(plain vars; secret keys come from the env Secret)</span>
            </p>
          )}
        </div>
        <button
          onClick={load}
          disabled={loading}
          className="rounded border border-gray-200 px-2.5 py-1 text-xs text-gray-600 hover:bg-gray-50 disabled:opacity-50"
        >
          {loading ? "Loading…" : "Refresh"}
        </button>
      </div>
      <div className="px-6 py-4">
        {loading ? (
          <div className="space-y-2">
            {[0, 1, 2].map((i) => (
              <div key={i} className="h-7 animate-pulse rounded bg-gray-100" />
            ))}
          </div>
        ) : error ? (
          <p className="text-sm text-red-600">{error}</p>
        ) : vars.length === 0 ? (
          <p className="text-sm italic text-gray-400">No variables at this environment.</p>
        ) : (
          <table className="w-full">
            <thead>
              <tr className="text-left text-xs font-medium uppercase tracking-wider text-gray-400">
                <th className="pb-2 pr-4">Key</th>
                <th className="pb-2 pr-4">Value</th>
                <th className="pb-2">Source</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-50">
              {vars.map((v) => (
                <tr key={v.key} className="hover:bg-gray-50">
                  <td className="py-1.5 pr-4 font-mono text-xs font-medium text-gray-900">
                    {v.key}
                  </td>
                  <td className="py-1.5 pr-4 font-mono text-xs text-gray-600 max-w-xs truncate">
                    {v.isSecret ? (
                      <span className="italic text-gray-400">••••••</span>
                    ) : (
                      v.value || <span className="italic text-gray-300">(empty)</span>
                    )}
                  </td>
                  <td className="py-1.5">
                    <SourceBadge source={v.source} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}

// AppClusterSecrets renders one SecretEditor per cluster bound to the given
// environment. Cluster overrides are per-(env, cluster) — the items live in
// the env vault — so the editor needs the env context.
function AppClusterSecrets({
  project,
  appName,
  env,
}: {
  project: string;
  appName: string;
  env: string;
}) {
  const [boundClusters, setBoundClusters] = useState<string[]>([]);

  useEffect(() => {
    let cancelled = false;
    listOrgEnvironments()
      .then((resp) => {
        if (cancelled) return;
        const orgEnv = (resp.environments || []).find((e) => e.name === env);
        const refs = orgEnv?.clusterRefs?.length
          ? orgEnv.clusterRefs
          : orgEnv?.activeClusterRef
            ? [orgEnv.activeClusterRef]
            : [];
        setBoundClusters(refs);
      })
      .catch(() => {
        /* best-effort: no bound clusters resolved */
      });
    return () => {
      cancelled = true;
    };
  }, [env]);

  if (boundClusters.length === 0) {
    return null;
  }

  return (
    <>
      {boundClusters.map((cluster) => (
        <SecretEditor
          key={`cluster-secrets-${env}-${cluster}`}
          title={`"${cluster}" cluster secrets in "${env}"`}
          description={`Secrets for this app only when ${env} runs on the ${cluster} cluster (cluster scope, stored in the "${env}" env vault). Override global and env secrets.`}
          resourceKey={`${project}/${appName}/env/${env}/cluster/${cluster}`}
            revealFn={(key) => revealAppSecret(project, appName, `env/${encodeURIComponent(env)}/cluster/${encodeURIComponent(cluster)}`, key)}
          fetchFn={() => listAppClusterSecretKeys(project, appName, env, cluster)}
          upsertFn={(entries) =>
            upsertAppClusterSecrets(project, appName, env, cluster, entries)
          }
          deleteFn={(key) =>
            deleteAppClusterSecretKey(project, appName, env, cluster, key)
          }
        />
      ))}
    </>
  );
}

function ResolvedSecretsPanel({
  project,
  appName,
  envName,
}: {
  project: string;
  appName: string;
  envName: string;
}) {
  const [secrets, setSecrets] = useState<ResolvedSecretEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    setLoading(true);
    setError(null);
    getResolvedSecrets(project, appName, envName)
      .then((res) => setSecrets(res.secrets ?? []))
      .catch((err) => setError(err instanceof Error ? err.message : "Failed to load"))
      .finally(() => setLoading(false));
  }, [project, appName, envName]);

  useEffect(() => { load(); }, [load]);

  return (
    <div className="rounded-lg border border-gray-200 bg-white">
      <div className="flex items-center justify-between border-b border-gray-100 px-6 py-4">
        <div>
          <div className="flex items-center gap-2">
            <h3 className="text-sm font-medium text-gray-900">Resolved secrets</h3>
            {!loading && secrets.length > 0 && (
              <span className="rounded-full bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-600">
                {secrets.length}
              </span>
            )}
          </div>
          <p className="mt-0.5 text-xs text-gray-500">
            Merged secret keys for <span className="font-mono font-medium">{envName}</span> — shows which hierarchy level provides each key. Values are never shown.
          </p>
        </div>
        <button
          onClick={load}
          disabled={loading}
          className="rounded border border-gray-200 px-2.5 py-1 text-xs text-gray-600 hover:bg-gray-50 disabled:opacity-50"
        >
          {loading ? "Loading\u2026" : "Refresh"}
        </button>
      </div>
      <div className="px-6 py-4">
        {loading ? (
          <div className="space-y-2">
            {[0, 1].map((i) => (
              <div key={i} className="h-7 animate-pulse rounded bg-gray-100" />
            ))}
          </div>
        ) : error ? (
          <p className="text-sm text-red-600">{error}</p>
        ) : secrets.length === 0 ? (
          <p className="text-sm italic text-gray-400">No secrets at this environment.</p>
        ) : (
          <table className="w-full">
            <thead>
              <tr className="text-left text-xs font-medium uppercase tracking-wider text-gray-400">
                <th className="pb-2 pr-4">Key</th>
                <th className="pb-2 pr-4">Value</th>
                <th className="pb-2">Source</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-50">
              {secrets.map((s) => (
                <tr key={s.key} className="hover:bg-gray-50">
                  <td className="py-1.5 pr-4 font-mono text-xs font-medium text-gray-900">
                    {s.key}
                  </td>
                  <td className="py-1.5 pr-4 font-mono text-xs text-gray-400 italic">
                    ••••••
                  </td>
                  <td className="py-1.5">
                    <SourceBadge source={s.source} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}

export function EnvVarsTab({project, appName, environments, selectedEnvName, readOnly = false}: {
  readOnly?: boolean;
  project: string; appName: string; environments: AppEnvironmentSummary[]; selectedEnvName: string | null;
}) {
  const visible = useContext(EditorVisibility);
  const envs = environments.filter(e => e.envType !== "preview").sort((a,b) => a.order-b.order);
  const initial = selectedEnvName && envs.some(e => e.envName === selectedEnvName) ? selectedEnvName : envs[0]?.envName ?? "all";
  const [scope, setScope] = useState(initial);
  const [visited, setVisited] = useState<string[]>([initial]);
  function select(next: string) {setScope(next); setVisited(old => [...new Set([...old,next])]);}
  return <div className="space-y-5">
    <div><h2 className="text-xl font-semibold tracking-tight text-gray-900">Variables & secrets</h2><p className="mt-2 text-sm text-gray-500">Find, inspect, and update application configuration in one place.</p></div>
    <div className="flex flex-wrap items-center gap-2"><span className="text-sm font-medium text-gray-700">Scope</span>
      {[...envs.map(e => e.envName), "all"].map(name => <button key={name} type="button" onClick={() => select(name)} aria-pressed={scope === name}
        className={`rounded-full border px-3 py-1 text-xs font-medium ${scope === name ? "border-gray-900 bg-gray-900 text-white" : "border-gray-200 bg-white text-gray-600 hover:bg-gray-50"}`}>
        {name === "all" ? "All environments" : `${name} only`}
      </button>)}
    </div>
    {visited.map(name => <div key={name} hidden={scope !== name}><EditorVisibility value={visible && scope === name}>
      <fieldset disabled={readOnly} className="min-w-0">
        {readOnly && <legend className="mb-3 text-sm text-slate-600">Read only · Developer access is required to edit variables and secrets.</legend>}
        <EnvVarsScope project={project} appName={appName} environments={environments} scope={name}/>
      </fieldset>
    </EditorVisibility></div>)}
  </div>;
}

function EnvVarsScope({
  project,
  appName,
  environments,
  scope,
}: {
  project: string;
  appName: string;
  environments: import("../types").AppEnvironmentSummary[];
  scope: string;
}) {
  // Only non-preview environments are meaningful for per-env env-var overrides.
  // Sort by promotion order so stableEnvs[0] is the first stable env (the
  // default preview base env), matching the server's base-env resolution.
  const stableEnvs = environments
    .filter((e) => e.envType !== "preview")
    .sort((a, b) => a.order - b.order || a.envName.localeCompare(b.envName));
  const activeEnv = scope !== "all" ? scope : null;

  // The blast-radius gate for app-wide writes (the "invalid env value took
  // down prod" incident): one deliberate confirm, only when production exists.
  const hasProd = stableEnvs.some((e) => e.envType === "prod");
  const stableEnvNames = stableEnvs.map((e) => e.envName).join(", ");

  // Legacy all-previews band: the old single preview-vars band, still applied
  // beneath each env's own preview band for back-compat. Surfaced (under the
  // app-wide scope) only while it carries anything, so migrated apps stop
  // seeing it.
  const [hasLegacyPreviewVars, setHasLegacyPreviewVars] = useState(false);
  useEffect(() => {
    getAppEnvEnvConfig(project, appName, "preview")
      .then((cfg) => setHasLegacyPreviewVars(Object.keys(cfg.vars ?? {}).length > 0))
      .catch(() => setHasLegacyPreviewVars(false));
  }, [project, appName]);
  const confirmAllEnvs = hasProd
    ? () =>
        window.confirm(
          `This applies to EVERY environment of ${appName}: ${stableEnvNames} — including production.\n\nSave?`,
        )
    : undefined;

  const fetchAppCfg = useCallback(
    () => getAppEnvConfig(project, appName),
    [project, appName],
  );
  const saveAppCfg = useCallback(
    (cfg: EnvConfig) => updateAppEnvConfig(project, appName, cfg),
    [project, appName],
  );
  const fetchEnvCfg = useCallback(
    () =>
      activeEnv
        ? getAppEnvEnvConfig(project, appName, activeEnv)
        : Promise.resolve<EnvConfig>({}),
    [project, appName, activeEnv],
  );
  const saveEnvCfg = useCallback(
    (cfg: EnvConfig) =>
      activeEnv
        ? updateAppEnvEnvConfig(project, appName, activeEnv, cfg)
        : Promise.resolve(null),
    [project, appName, activeEnv],
  );

  return (
    <div className="space-y-6">
      {scope === "all" && (
        <>
          <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-2.5 text-sm text-amber-800">
            Everything in this scope applies to{" "}
            <strong>every environment</strong> of {appName}
            {stableEnvNames ? ` (${stableEnvNames})` : ""}
            {hasProd ? " — including production" : ""}. For a single
            environment, use its scope above.
          </div>
          <AppConfigurationTable scope="All environments" fetchConfig={fetchAppCfg} saveConfig={saveAppCfg}
            fetchSecrets={() => listAppGlobalSecretKeys(project, appName)}
            saveSecrets={entries => upsertAppGlobalSecrets(project, appName, entries)}
            deleteSecret={key => deleteAppGlobalSecretKey(project, appName, key)}
            reveal={key => revealAppSecret(project, appName, "global", key)} confirmSave={confirmAllEnvs}/>
          {hasLegacyPreviewVars && (
            <EnvConfigEditor
              title="Legacy all-previews variables (deprecated)"
              description="Applied to EVERY preview regardless of its base env, beneath each env's own preview variables. Move these into the per-env 'Previews of …' sections and clear this band — it disappears once empty."
              fetchFn={() => getAppEnvEnvConfig(project, appName, "preview")}
              saveFn={(cfg) => updateAppEnvEnvConfig(project, appName, "preview", cfg)}
            />
          )}
        </>
      )}

      {/* Preview band — one config applied to every preview, layered on top of
          the base env. Stored as preview-scoped items inside the base env vault
          (no per-preview vault). */}
      {/* Per-environment section — the scope bar above picks the env, so no
          inner picker. */}
      {stableEnvs.length === 0 && (
        <p className="text-sm text-gray-400 italic">
          No stable environments found. {'Deploy the project first.'}
        </p>
      )}
      {activeEnv && (
        <div className="space-y-3">
          <>
            <p className="text-xs text-gray-500">
              Everything below applies to the{" "}
              <span className="font-mono font-medium">{activeEnv}</span>{" "}
              environment only.
            </p>
            {/* The scope pill already names the env — generic titles, with the
                single contextual mention living in each description. */}
            <AppConfigurationTable scope={activeEnv} fetchConfig={fetchEnvCfg} saveConfig={saveEnvCfg}
              fetchSecrets={() => listAppEnvSecretKeys(project, appName, activeEnv)}
              saveSecrets={entries => upsertAppEnvSecrets(project, appName, activeEnv, entries)}
              deleteSecret={key => deleteAppEnvSecretKey(project, appName, activeEnv, key)}
              reveal={key => revealAppSecret(project, appName, `env/${encodeURIComponent(activeEnv)}`, key)}/>
            {/* Cluster-scoped overrides for this env's bound cluster(s) */}
            <Disclosure title="Cluster overrides"><AppClusterSecrets
              key={`cluster-secrets-${activeEnv}`}
              project={project}
              appName={appName}
              env={activeEnv}
            /></Disclosure>
            {/* Previews of THIS env: previews clone a base env, so their band
                lives under it — vars via EnvironmentOverride.PreviewEnvConfig,
                secrets as preview-scoped items in this env's vault. Previews of
                staging and previews of production can differ. */}
            <Disclosure title="Previews">
              <div className="space-y-4">
                <EnvConfigEditor
                  key={`preview-vars-${activeEnv}`}
                  title="Preview variables"
                  description={`Applied to every preview whose base env is ${activeEnv}, on top of its own variables. Overridden by per-preview values.`}
                  fetchFn={() => getAppPreviewEnvConfig(project, appName, activeEnv)}
                  saveFn={(cfg) =>
                    updateAppPreviewEnvConfig(project, appName, activeEnv, cfg)
                  }
                />
                <SecretEditor
                  key={`preview-secrets-${activeEnv}`}
                  title="Preview secrets"
                  description={`Applied to every preview whose base env is ${activeEnv}. Stored as the "${appName}-env-preview" item in the "${activeEnv}" env vault.`}
                  resourceKey={`${project}/${appName}/env/${activeEnv}/preview`}
            revealFn={(key) => revealAppSecret(project, appName, `env/${encodeURIComponent(activeEnv)}/preview`, key)}
                  fetchFn={() => listAppPreviewSecretKeys(project, appName, activeEnv)}
                  upsertFn={(entries) =>
                    upsertAppPreviewSecrets(project, appName, activeEnv, entries)
                  }
                  deleteFn={(key) =>
                    deleteAppPreviewSecretKey(project, appName, activeEnv, key)
                  }
                />
              </div>
            </Disclosure>
            <Disclosure title="Resolved configuration"><ResolvedEnvPanel
              key={`resolved-${activeEnv}`}
              project={project}
              appName={appName}
              envName={activeEnv}
            />
            <ResolvedSecretsPanel
              key={`resolved-secrets-${activeEnv}`}
              project={project}
              appName={appName}
              envName={activeEnv}
            /></Disclosure>
          </>
        </div>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Skeleton
// ---------------------------------------------------------------------------

function DetailSkeleton() {
  return (
    <div className="space-y-6">
      <div className="h-4 w-40 animate-pulse rounded bg-gray-100" />
      <div className="flex items-start justify-between">
        <div className="space-y-2">
          <div className="h-8 w-56 animate-pulse rounded bg-gray-100" />
          <div className="h-5 w-72 animate-pulse rounded bg-gray-50" />
        </div>
        <div className="flex gap-2">
          {[1, 2, 3, 4].map((n) => (
            <div
              key={n}
              className="h-9 w-24 animate-pulse rounded-lg bg-gray-100"
            />
          ))}
        </div>
      </div>
      <div className="flex gap-2">
        {[1, 2].map((n) => (
          <div key={n} className="h-7 w-20 animate-pulse rounded-full bg-gray-100" />
        ))}
      </div>
      <div className="h-px w-full bg-gray-200" />
      <div className="grid gap-4 sm:grid-cols-4">
        {[1, 2, 3, 4].map((n) => (
          <div key={n} className="h-16 animate-pulse rounded-xl bg-gray-50" />
        ))}
      </div>
      <div className="h-40 animate-pulse rounded-xl bg-gray-50" />
    </div>
  );
}
