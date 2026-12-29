import { useNativeProjects } from "../lib/nativeProjects";
import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { toast } from "sonner";

import { listClusters } from "../lib/clusters";
import type { Cluster } from "../lib/clusters";
import {
  createProjectEnvironment,
  deleteProjectEnvironment,
  listProjectEnvironments,
  updateProjectEnvironment,
  getProjectNaming,
  updateProjectNaming,
} from "../lib/projects";
import type { ProjectEnvironment, ProjectNaming } from "../lib/projects";
import { deleteProject, projectDeletionPlan, type ProjectDeletionPlan } from "../lib/settings";
import {
  getProjectEnvConfig,
  updateProjectEnvConfig,
  getProjectEnvEnvConfig,
  updateProjectEnvEnvConfig,
} from "../lib/envconfig";
import {
  listProjectGlobalSecretKeys,
  upsertProjectGlobalSecrets,
  deleteProjectGlobalSecretKey,
  listProjectEnvSecretKeys,
  upsertProjectEnvSecrets,
  deleteProjectEnvSecretKey,
} from "../lib/secrets";
import { EnvConfigEditor } from "../components/EnvConfigEditor";
import { ProjectTokensSection } from "../components/ProjectTokensSection";
import { SecretEditor } from "../components/SecretEditor";

// ── Origin badge ──────────────────────────────────────────────────────────────

function OriginBadge({ origin }: { origin?: string }) {
  if (origin === "org") {
    return (
      <span className="rounded-full bg-blue-50 px-2 py-0.5 text-xs font-medium text-blue-700">
        inherited
      </span>
    );
  }
  if (origin === "override") {
    return (
      <span className="rounded-full bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-700">
        override
      </span>
    );
  }
  if (origin === "project") {
    return (
      <span className="rounded-full bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-600">
        project-only
      </span>
    );
  }
  return null;
}

// ── Environment form modal ────────────────────────────────────────────────────

interface EnvFormProps {
  projectName: string;
  clusters: Cluster[];
  /** When provided we are editing/overriding an existing env. */
  initial?: ProjectEnvironment;
  /** True when initial is an org-inherited env with no current override. */
  isFirstOverride?: boolean;
  onClose: () => void;
  onSaved: () => void;
}

function EnvForm({
  projectName,
  clusters,
  initial,
  isFirstOverride = false,
  onClose,
  onSaved,
}: EnvFormProps) {
  const isEdit = !!initial;

  const [name, setName] = useState(initial?.name ?? "");
  const [displayName, setDisplayName] = useState(initial?.displayName ?? "");
  const [clusterRefs, setClusterRefs] = useState<string[]>(
    initial?.clusterRefs ?? [],
  );
  const [activeClusterRef, setActiveClusterRef] = useState(
    initial?.activeClusterRef ?? "",
  );
  const [baseDomain, setBaseDomain] = useState(initial?.baseDomain ?? "");
  const [namespacePattern, setNamespacePattern] = useState(
    initial?.namespacePattern ?? "",
  );
  const [order, setOrder] = useState(initial?.order ?? 0);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function toggleCluster(name: string) {
    const has = clusterRefs.includes(name);
    if (has) {
      setClusterRefs((prev) => prev.filter((c) => c !== name));
      if (activeClusterRef === name) setActiveClusterRef("");
    } else {
      setClusterRefs((prev) => [...prev, name]);
    }
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      // Drop the active when it's not in the registered set, so the server
      // falls back to clusterRefs[0] cleanly.
      const active =
        activeClusterRef && clusterRefs.includes(activeClusterRef)
          ? activeClusterRef
          : "";
      // Only send clusterRefs when the project is overriding the cluster
      // binding for this env. isFirstOverride means the row was blank;
      // sending undefined keeps inheritance from the org.
      const refsPayload = clusterRefs.length > 0 ? clusterRefs : undefined;
      if (isEdit) {
        await updateProjectEnvironment(projectName, initial!.name, {
          displayName: displayName || undefined,
          clusterRefs: refsPayload,
          activeClusterRef: active || undefined,
          baseDomain: baseDomain || undefined,
          namespacePattern: namespacePattern || undefined,
          order: order || undefined,
        });
      } else {
        await createProjectEnvironment(projectName, {
          name,
          displayName: displayName || undefined,
          clusterRefs: refsPayload,
          activeClusterRef: active || undefined,
          baseDomain: baseDomain || undefined,
          namespacePattern: namespacePattern || undefined,
          order: order || undefined,
        });
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save");
    } finally {
      setSubmitting(false);
    }
  }

  const title = isFirstOverride
    ? `Override "${initial!.displayName || initial!.name}" for this project`
    : isEdit
      ? `Edit "${initial!.displayName || initial!.name}"`
      : "Add project environment";

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
      <div className="w-full max-w-lg rounded-xl bg-white p-6 shadow-xl">
        <h3 className="mb-1 text-base font-semibold text-gray-900">{title}</h3>
        {isFirstOverride && (
          <p className="mb-4 text-xs text-gray-500">
            Set project-specific values below. Leave a field blank to keep the
            org default.
          </p>
        )}

        <form onSubmit={handleSubmit} className="space-y-4 mt-4">
          {!isEdit && (
            <div>
              <label className="mb-1 block text-xs font-medium text-gray-700">
                Name <span className="text-red-500">*</span>
              </label>
              <input
                required
                className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                placeholder="e.g. canary"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
          )}

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">
              Display name
            </label>
            <input
              className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
              placeholder={isFirstOverride ? "(leave blank to keep org default)" : "e.g. Canary"}
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">
              Clusters
            </label>
            <p className="mb-2 text-xs text-gray-400">
              {isFirstOverride
                ? "Leave empty to inherit the org-level cluster binding. Otherwise, register one or more clusters; only the Active one is deployed to today."
                : "Register one or more clusters. Today only the Active cluster receives deploys; the others are reserved for future multi-cluster fan-out."}
            </p>
            {clusters.length === 0 ? (
              <p className="rounded bg-amber-50 px-3 py-2 text-xs text-amber-700">
                No clusters registered yet. Register a cluster under Settings → Clusters first.
              </p>
            ) : (
              <div className="space-y-1.5 rounded-lg border border-gray-200 p-2">
                {clusters.map((c) => {
                  const checked = clusterRefs.includes(c.name);
                  const isActive =
                    checked &&
                    (activeClusterRef === c.name ||
                      (!activeClusterRef && clusterRefs[0] === c.name));
                  return (
                    <label
                      key={c.name}
                      className="flex items-center gap-3 rounded px-1.5 py-1 hover:bg-gray-50"
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleCluster(c.name)}
                        className="rounded border-gray-300 text-indigo-600 focus:ring-indigo-500"
                      />
                      <span className="flex-1 font-mono text-xs">
                        {c.displayName ? (
                          <>
                            {c.displayName}
                            <span className="ml-1.5 text-gray-400">
                              {c.name}
                            </span>
                          </>
                        ) : (
                          c.name
                        )}
                      </span>
                      {checked && (
                        <label className="flex items-center gap-1.5 text-xs text-gray-600">
                          <input
                            type="radio"
                            name="proj-active-cluster"
                            checked={isActive}
                            onChange={() => setActiveClusterRef(c.name)}
                            className="text-indigo-600 focus:ring-indigo-500"
                          />
                          <span>Active</span>
                        </label>
                      )}
                    </label>
                  );
                })}
              </div>
            )}
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">
              Base domain
            </label>
            <input
              className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm font-mono focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
              placeholder={isFirstOverride ? "(leave blank to keep org default)" : "staging.example.com"}
              value={baseDomain}
              onChange={(e) => setBaseDomain(e.target.value)}
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">
              Namespace pattern
            </label>
            <input
              className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm font-mono focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
              placeholder={isFirstOverride ? "(leave blank to keep org default)" : "{app}  or  {app}-{env}"}
              value={namespacePattern}
              onChange={(e) => setNamespacePattern(e.target.value)}
            />
            <p className="mt-1 text-xs text-gray-400">
              Tokens: {"{app}"}, {"{env}"}, {"{project}"}
            </p>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">
              Order
            </label>
            <input
              type="number"
              className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
              value={order}
              onChange={(e) => setOrder(Number(e.target.value))}
            />
          </div>

          {error && (
            <p className="rounded bg-red-50 px-3 py-2 text-xs text-red-700">
              {error}
            </p>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={onClose}
              disabled={submitting}
              className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={submitting}
              className="rounded-lg bg-gray-900 px-4 py-2 text-sm font-medium text-white hover:bg-gray-700 disabled:opacity-50"
            >
              {submitting
                ? "Saving…"
                : isFirstOverride
                  ? "Save override"
                  : isEdit
                    ? "Save changes"
                    : "Add environment"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

// ── Project namespace naming section ─────────────────────────────────────────

const PROJECT_NS_PRESETS = [
  { label: "{project}-{env}", value: "{project}-{env}" },
  { label: "{project}", value: "{project}" },
  { label: "{org}-{project}-{env}", value: "{org}-{project}-{env}" },
];

const PREVIEW_NS_PRESETS = [
  { label: "{project}-{app}-preview-{name}", value: "{project}-{app}-preview-{name}" },
  { label: "{app}-{name}", value: "{app}-{name}" },
  { label: "{project}-previews (shared)", value: "{project}-previews" },
];

// DEFAULT_PREVIEW_NS_PATTERN mirrors domain.DefaultPreviewNamespacePattern; shown
// as the effective value when the project sets no preview pattern.
const DEFAULT_PREVIEW_NS_PATTERN = "{project}-{app}-preview-{name}";

// ProjectSecretsSection edits the project-scope secrets shared by every app in
// the project: a global (all-environments) editor plus one per environment.
// Reuses the callback-driven SecretEditor — values are write-only and stored
// in the platform secret backend (never shown after saving).
function ProjectSecretsSection({
  projectName,
  envs,
}: {
  projectName: string;
  envs: ProjectEnvironment[];
}) {
  return (
    <div className="rounded-xl border border-gray-200 bg-white">
      <div className="border-b border-gray-100 px-6 py-4">
        <h2 className="text-base font-medium text-gray-900">
          Shared secrets
        </h2>
        <p className="mt-1 text-sm text-gray-500">
          These secrets override organization defaults for all projects in this scope. Each project can override individual keys.
        </p>
      </div>
      <div className="space-y-4 p-6">
        <SecretEditor
          title="Global (all environments)"
          description="Project secrets that are the same in every environment."
          fetchFn={() => listProjectGlobalSecretKeys(projectName)}
          upsertFn={(entries) => upsertProjectGlobalSecrets(projectName, entries)}
          deleteFn={(key) => deleteProjectGlobalSecretKey(projectName, key)}
        />
        {envs.length > 0 && (
          <details className="group rounded-lg border border-gray-100 bg-gray-50/40">
            <summary className="flex cursor-pointer list-none items-center justify-between px-4 py-2.5 text-sm">
              <span className="font-medium text-gray-700">
                Per-environment overrides
                <span className="ml-2 rounded-full bg-gray-200 px-2 py-0.5 text-xs font-medium text-gray-600">
                  {envs.length}
                </span>
              </span>
              <span className="text-xs text-gray-400 group-open:hidden">
                Override the global secrets per environment — click to manage
              </span>
              <svg
                className="h-4 w-4 flex-shrink-0 text-gray-400 transition-transform group-open:rotate-180"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                strokeWidth={2}
              >
                <path strokeLinecap="round" strokeLinejoin="round" d="m19.5 8.25-7.5 7.5-7.5-7.5" />
              </svg>
            </summary>
            <div className="space-y-6 border-t border-gray-100 bg-white p-4">
              {envs.map((env) => (
                <SecretEditor
                  key={env.name}
                  title={`${env.displayName || env.name} secrets`}
                  description={`Project secrets for the ${env.name} environment. Override the global project secrets above.`}
                  fetchFn={() => listProjectEnvSecretKeys(projectName, env.name)}
                  upsertFn={(entries) =>
                    upsertProjectEnvSecrets(projectName, env.name, entries)
                  }
                  deleteFn={(key) =>
                    deleteProjectEnvSecretKey(projectName, env.name, key)
                  }
                />
              ))}
            </div>
          </details>
        )}
      </div>
    </div>
  );
}

// ProjectVariablesSection mirrors ProjectSecretsSection: a Global (all-environments)
// variables editor plus a collapsible "Per-environment overrides" group with one
// editor per environment. Keeps Variables and Secrets visually and structurally
// consistent.
function ProjectVariablesSection({
  projectName,
  envs,
}: {
  projectName: string;
  envs: ProjectEnvironment[];
}) {
  return (
    <div className="rounded-xl border border-gray-200 bg-white">
      <div className="border-b border-gray-100 px-6 py-4">
        <h2 className="text-base font-medium text-gray-900">
          Shared variables
        </h2>
        <p className="mt-1 text-sm text-gray-500">
          These variables override organization defaults for all projects in this scope. Each project can override individual keys.
        </p>
      </div>
      <div className="space-y-4 p-6">
        <EnvConfigEditor
          title="Global (all environments)"
          description="Project variables that are the same in every environment."
          fetchFn={() => getProjectEnvConfig(projectName)}
          saveFn={(cfg) => updateProjectEnvConfig(projectName, cfg)}
        />
        {envs.length > 0 && (
          <details className="group rounded-lg border border-gray-100 bg-gray-50/40">
            <summary className="flex cursor-pointer list-none items-center justify-between px-4 py-2.5 text-sm">
              <span className="font-medium text-gray-700">
                Per-environment overrides
                <span className="ml-2 rounded-full bg-gray-200 px-2 py-0.5 text-xs font-medium text-gray-600">
                  {envs.length}
                </span>
              </span>
              <span className="text-xs text-gray-400 group-open:hidden">
                Override the global variables per environment — click to manage
              </span>
              <svg
                className="h-4 w-4 flex-shrink-0 text-gray-400 transition-transform group-open:rotate-180"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                strokeWidth={2}
              >
                <path strokeLinecap="round" strokeLinejoin="round" d="m19.5 8.25-7.5 7.5-7.5-7.5" />
              </svg>
            </summary>
            <div className="space-y-6 border-t border-gray-100 bg-white p-4">
              {envs.map((env) => (
                <EnvConfigEditor
                  key={env.name}
                  title={`${env.displayName || env.name} variables`}
                  description={`Project variables for the ${env.name} environment. Override the global project variables above.`}
                  fetchFn={() => getProjectEnvEnvConfig(projectName, env.name)}
                  saveFn={(cfg) =>
                    updateProjectEnvEnvConfig(projectName, env.name, cfg)
                  }
                />
              ))}
            </div>
          </details>
        )}
      </div>
    </div>
  );
}

function ProjectNamespaceSection({ projectName }: { projectName: string }) {
  const [naming, setNaming] = useState<ProjectNaming>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    let cancelled = false;
    getProjectNaming(projectName)
      .then((n) => { if (!cancelled) setNaming(n); })
      .catch(() => { if (!cancelled) setNaming({}); })
      .finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [projectName]);

  async function handleSave() {
    setSaving(true);
    setSaveError(null);
    setSaved(false);
    try {
      const updated = await updateProjectNaming(projectName, naming);
      setNaming(updated);
      setSaved(true);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Failed to save");
    } finally {
      setSaving(false);
    }
  }

  function renderProjectPreview(pattern: string): string {
    return pattern
      .replace("{org}", "myorg")
      .replace("{project}", projectName || "myproject")
      .replace("{env}", "staging");
  }

  function renderPreviewNs(pattern: string): string {
    return pattern
      .replace("{project}", projectName || "myproject")
      .replace("{app}", "web")
      .replace("{name}", "pr-42");
  }

  const previewPattern = naming.previewNamespacePattern ?? "";

  return (
    <div className="rounded-lg border border-gray-200 bg-white">
      <div className="border-b border-gray-100 px-6 py-4">
        <h2 className="text-sm font-medium text-gray-900">Namespace patterns</h2>
        <p className="mt-0.5 text-xs text-gray-500">
          Control how Kubernetes namespaces are named for this project's apps and
          preview environments.
        </p>
      </div>
      <div className="px-6 py-4">
        {loading ? (
          <div className="h-16 animate-pulse rounded bg-gray-100" />
        ) : (
          <div className="space-y-6">
            {/* Project namespace pattern */}
            <div className="space-y-3">
              <div>
                <h3 className="text-xs font-semibold uppercase tracking-wide text-gray-500">
                  Project namespace
                </h3>
                <p className="mt-0.5 text-xs text-gray-500">
                  Used by apps with{" "}
                  <code className="font-mono text-xs">namespaceScope: project</code>.
                  Blank inherits from org settings.
                </p>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {PROJECT_NS_PRESETS.map((p) => (
                  <button
                    key={p.value}
                    type="button"
                    onClick={() =>
                      setNaming((n) => ({ ...n, namespacePattern: p.value }))
                    }
                    className={`rounded px-2 py-0.5 text-xs font-mono transition-colors ${
                      naming.namespacePattern === p.value
                        ? "bg-indigo-100 text-indigo-800"
                        : "border border-gray-200 text-gray-600 hover:bg-gray-50"
                    }`}
                  >
                    {p.label}
                  </button>
                ))}
                <button
                  type="button"
                  onClick={() =>
                    setNaming((n) => ({ ...n, namespacePattern: "" }))
                  }
                  className="rounded border border-dashed border-gray-200 px-2 py-0.5 text-xs text-gray-400 hover:text-gray-600"
                >
                  Clear (inherit from org)
                </button>
              </div>
              <input
                className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm font-mono focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                placeholder="e.g. {project}-{env}  (blank = inherit from org)"
                value={naming.namespacePattern ?? ""}
                onChange={(e) =>
                  setNaming((n) => ({
                    ...n,
                    namespacePattern: e.target.value || undefined,
                  }))
                }
              />
              <p className="text-xs text-gray-400">
                Tokens: <code className="font-mono">{"{org}"}</code>,{" "}
                <code className="font-mono">{"{project}"}</code>,{" "}
                <code className="font-mono">{"{env}"}</code>
                {naming.namespacePattern && (
                  <>
                    {" · e.g. "}
                    <code className="font-mono text-gray-700">
                      {renderProjectPreview(naming.namespacePattern)}
                    </code>
                  </>
                )}
              </p>
            </div>

            {/* Preview namespace pattern */}
            <div className="space-y-3 border-t border-gray-100 pt-5">
              <div>
                <h3 className="text-xs font-semibold uppercase tracking-wide text-gray-500">
                  Preview namespace
                </h3>
                <p className="mt-0.5 text-xs text-gray-500">
                  Namespace for previews. Include{" "}
                  <code className="font-mono text-xs">{"{name}"}</code> for a
                  namespace per preview, or omit it for one{" "}
                  <strong>shared</strong> namespace across the project (e.g.{" "}
                  <code className="font-mono text-xs">{"{project}-previews"}</code>)
                  — suparship then suffixes its ConfigMap/Secret per preview, and
                  you suffix workloads via{" "}
                  <code className="font-mono text-xs">{"((platform.previewName))"}</code>{" "}
                  in fullnameOverride. Blank uses the default{" "}
                  <code className="font-mono text-xs">
                    {DEFAULT_PREVIEW_NS_PATTERN}
                  </code>
                  .
                </p>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {PREVIEW_NS_PRESETS.map((p) => (
                  <button
                    key={p.value}
                    type="button"
                    onClick={() =>
                      setNaming((n) => ({
                        ...n,
                        previewNamespacePattern: p.value,
                      }))
                    }
                    className={`rounded px-2 py-0.5 text-xs font-mono transition-colors ${
                      previewPattern === p.value
                        ? "bg-indigo-100 text-indigo-800"
                        : "border border-gray-200 text-gray-600 hover:bg-gray-50"
                    }`}
                  >
                    {p.label}
                  </button>
                ))}
                <button
                  type="button"
                  onClick={() =>
                    setNaming((n) => ({
                      ...n,
                      previewNamespacePattern: "",
                    }))
                  }
                  className="rounded border border-dashed border-gray-200 px-2 py-0.5 text-xs text-gray-400 hover:text-gray-600"
                >
                  Clear (use default)
                </button>
              </div>
              <input
                className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm font-mono focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                placeholder={`e.g. ${DEFAULT_PREVIEW_NS_PATTERN}  (blank = default)`}
                value={previewPattern}
                onChange={(e) =>
                  setNaming((n) => ({
                    ...n,
                    previewNamespacePattern: e.target.value || undefined,
                  }))
                }
              />
              <p className="text-xs text-gray-400">
                Tokens: <code className="font-mono">{"{project}"}</code>,{" "}
                <code className="font-mono">{"{app}"}</code>,{" "}
                <code className="font-mono">{"{name}"}</code>
                {" · e.g. "}
                <code className="font-mono text-gray-700">
                  {renderPreviewNs(previewPattern || DEFAULT_PREVIEW_NS_PATTERN)}
                </code>
              </p>
            </div>

            {saveError && (
              <p className="rounded bg-red-50 px-3 py-2 text-xs text-red-700">
                {saveError}
              </p>
            )}
            {saved && (
              <p className="rounded bg-green-50 px-3 py-2 text-xs text-green-700">
                Namespace patterns saved.
              </p>
            )}
            <div className="flex justify-end">
              <button
                onClick={handleSave}
                disabled={saving}
                className="rounded-lg bg-gray-900 px-4 py-2 text-sm font-medium text-white hover:bg-gray-700 disabled:opacity-50"
              >
                {saving ? "Saving…" : "Save namespace patterns"}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

// ── ProjectSettings page ──────────────────────────────────────────────────────

type SettingsTab =
  | "environments"
  | "namespaces"
  | "variables"
  | "secrets"
  | "tokens"
  | "danger";

const SETTINGS_TABS: { id: SettingsTab; label: string }[] = [
  { id: "environments", label: "Environments" },
  { id: "namespaces", label: "Namespaces" },
  { id: "variables", label: "Variables" },
  { id: "secrets", label: "Secrets" },
  { id: "tokens", label: "API Tokens" },
  { id: "danger", label: "Danger zone" },
];

export function ProjectSettings() {
  const catalog = useNativeProjects();
  const { project = "" } = useParams();
  const navigate = useNavigate();
  const [tab, setTab] = useState<SettingsTab>("environments");
  const [envs, setEnvs] = useState<ProjectEnvironment[]>([]);
  const [clusters, setClusters] = useState<Cluster[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [showAdd, setShowAdd] = useState(false);
  const [editEnv, setEditEnv] = useState<ProjectEnvironment | null>(null);
  const [isFirstOverride, setIsFirstOverride] = useState(false);

  const [plan, setPlan] = useState<ProjectDeletionPlan | null>(null);
  const [detach, setDetach] = useState(false);
  // Delete project
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [deleteConfirmInput, setDeleteConfirmInput] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  useEffect(() => {
    if (!showDeleteConfirm) return;
    let cancelled = false;
    projectDeletionPlan(project).then(result => {
      if (!cancelled) setPlan(result);
    }).catch(err => {
      if (!cancelled) setDeleteError(err instanceof Error ? err.message : "Could not inspect repository");
    });
    return () => { cancelled = true; };
  }, [project, showDeleteConfirm]);

  const reload = useCallback(async () => {
    try {
      const [envsData, clustersData] = await Promise.all([
        listProjectEnvironments(project),
        listClusters().catch(() => [] as Cluster[]),
      ]);
      setEnvs(envsData);
      setClusters(clustersData);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, [project]);

  useEffect(() => {
    reload();
  }, [reload]);

  async function handleDelete(env: ProjectEnvironment) {
    const isInherited = env.origin === "org";
    const isOverride = env.origin === "override";
    const isProjectOnly = env.origin === "project";

    let confirmMsg: string;
    if (isInherited) {
      // Shouldn't normally reach here since inherited has no delete action,
      // but guard defensively.
      return;
    } else if (isOverride) {
      confirmMsg = `Reset "${env.displayName || env.name}" to org defaults?\n\nYour project-level overrides will be removed and the org settings will apply again.`;
    } else if (isProjectOnly) {
      confirmMsg = `Remove environment "${env.displayName || env.name}"?\n\nThis environment is project-specific and will be fully deleted.`;
    } else {
      confirmMsg = `Remove environment "${env.displayName || env.name}"?`;
    }

    if (!confirm(confirmMsg)) return;

    try {
      await deleteProjectEnvironment(project, env.name);
      await reload();
    } catch (err) {
      alert(err instanceof Error ? err.message : "Failed to delete");
    }
  }

  function openEdit(env: ProjectEnvironment) {
    setIsFirstOverride(env.origin === "org");
    setEditEnv(env);
  }

  if (catalog.mode === "loading") return <p>Loading permissions…</p>;
  if (catalog.mode === "error") return <p role="alert">{catalog.message}</p>;
  if (catalog.projects.some(p => (p.id === project || p.sourceProject === project) && !p.canManage))
    return <p role="alert">Project administrator access is required to change settings.</p>;

  if (loading) {
    return (
      <div className="mx-auto max-w-5xl space-y-4">
        <div className="h-8 w-48 animate-pulse rounded bg-gray-100" />
        <div className="h-64 animate-pulse rounded-lg bg-gray-50" />
      </div>
    );
  }

  if (error) {
    return (
      <div className="mx-auto max-w-5xl">
        <div className="rounded-lg border border-red-200 bg-red-50 p-4">
          <p className="text-sm text-red-700">{error}</p>
        </div>
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-5xl space-y-6">
      {/* Header */}
      <div className="flex items-start justify-between">
        <div>
          <div className="flex items-center gap-2 text-sm text-gray-500">
            <Link to={`/projects/${project}`} className="hover:text-gray-700">
              {project}
            </Link>
            <span>/</span>
            <span>Settings</span>
          </div>
          <h1 className="mt-1 text-2xl font-semibold text-gray-900">
            Shared settings
          </h1>
          <p className="mt-1 text-sm text-gray-500">
            Defaults for every project in <span className="font-medium">{project}</span> —
            environments, namespaces, shared variables and secrets.
          </p>
        </div>
        <Link
          to={`/projects/${project}`}
          className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50"
        >
          Back to project
        </Link>
      </div>

      {/* Tab bar */}
      <div className="flex flex-wrap gap-1 border-b border-gray-200">
        {SETTINGS_TABS.map((t) => {
          const active = tab === t.id;
          const danger = t.id === "danger";
          return (
            <button
              key={t.id}
              onClick={() => setTab(t.id)}
              className={`-mb-px border-b-2 px-3 py-2 text-sm font-medium transition-colors ${
                active
                  ? danger
                    ? "border-red-500 text-red-600"
                    : "border-gray-900 text-gray-900"
                  : "border-transparent text-gray-500 hover:text-gray-800"
              }`}
            >
              {t.label}
            </button>
          );
        })}
      </div>

      {/* Environments */}
      {tab === "environments" && (
      <div className="space-y-4">
      <div className="rounded-xl border border-gray-200 bg-white">
        <div className="flex items-center justify-between border-b border-gray-100 px-6 py-4">
          <div>
            <h2 className="text-base font-medium text-gray-900">Environments</h2>
            <p className="mt-1 text-sm text-gray-500">
              Inherited from your org defaults; project-level overrides and
              additions are shown here.
            </p>
          </div>
          <button
            onClick={() => setShowAdd(true)}
            className="shrink-0 rounded-lg bg-gray-900 px-3 py-1.5 text-xs font-medium text-white hover:bg-gray-700"
          >
            Add environment
          </button>
        </div>

        {envs.length === 0 ? (
          <div className="px-6 py-10 text-center">
            <p className="text-sm text-gray-400">No environments configured.</p>
            <p className="mt-1 text-xs text-gray-400">
              Add org-level environments in{" "}
              <Link to="/settings/org" className="text-indigo-600 hover:underline">
                Organization settings
              </Link>
              .
            </p>
          </div>
        ) : (
          <table className="w-full">
            <thead>
              <tr className="border-b border-gray-100 text-left text-xs font-medium uppercase tracking-wider text-gray-500">
                <th className="px-6 py-3">Environment</th>
                <th className="px-6 py-3">Cluster</th>
                <th className="px-6 py-3">Base domain</th>
                <th className="px-6 py-3">Namespace</th>
                <th className="px-6 py-3" />
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-50">
              {envs.map((env) => (
                <tr
                  key={env.name}
                  className={
                    env.origin === "org"
                      ? "bg-gray-50/60 hover:bg-gray-50"
                      : "hover:bg-gray-50"
                  }
                >
                  <td className="px-6 py-3">
                    <div className="flex items-center gap-2">
                      <span className="text-sm font-medium text-gray-900">
                        {env.displayName || env.name}
                      </span>
                      {env.displayName && (
                        <span className="font-mono text-xs text-gray-400">
                          {env.name}
                        </span>
                      )}
                      <OriginBadge origin={env.origin} />
                    </div>
                  </td>
                  <td className="px-6 py-3 font-mono text-xs text-gray-600">
                    {env.clusterRefs && env.clusterRefs.length > 0 ? (
                      <div className="flex flex-wrap gap-1">
                        {env.clusterRefs.map((c) => {
                          const active =
                            c ===
                            (env.activeClusterRef || env.clusterRefs?.[0]);
                          return (
                            <span
                              key={c}
                              className={
                                active
                                  ? "rounded bg-indigo-50 px-1.5 py-0.5 text-indigo-700"
                                  : "rounded bg-gray-50 px-1.5 py-0.5 text-gray-600"
                              }
                              title={
                                active
                                  ? "active deploy target"
                                  : "registered, not active"
                              }
                            >
                              {c}
                              {active && " ●"}
                            </span>
                          );
                        })}
                      </div>
                    ) : (
                      <span className="text-gray-300">—</span>
                    )}
                  </td>
                  <td className="px-6 py-3 font-mono text-xs text-gray-600">
                    {env.baseDomain || <span className="text-gray-300">—</span>}
                  </td>
                  <td className="px-6 py-3 font-mono text-xs text-gray-500">
                    {env.namespace}
                  </td>
                  <td className="px-6 py-3 text-right text-xs">
                    {env.origin === "org" ? (
                      /* Inherited: offer to create a project override */
                      <button
                        onClick={() => openEdit(env)}
                        className="text-indigo-600 hover:text-indigo-800"
                      >
                        Override
                      </button>
                    ) : env.origin === "override" ? (
                      /* Override: edit or reset to org defaults */
                      <span className="flex items-center justify-end gap-3">
                        <button
                          onClick={() => openEdit(env)}
                          className="text-indigo-600 hover:text-indigo-800"
                        >
                          Edit
                        </button>
                        <button
                          onClick={() => handleDelete(env)}
                          className="text-amber-600 hover:text-amber-800"
                        >
                          Reset
                        </button>
                      </span>
                    ) : (
                      /* Project-only: edit or remove */
                      <span className="flex items-center justify-end gap-3">
                        <button
                          onClick={() => openEdit(env)}
                          className="text-indigo-600 hover:text-indigo-800"
                        >
                          Edit
                        </button>
                        <button
                          onClick={() => handleDelete(env)}
                          className="text-red-500 hover:text-red-700"
                        >
                          Remove
                        </button>
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}

        {/* Legend — grouped with the table it explains */}
        {envs.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-gray-100 px-6 py-3 text-xs text-gray-500">
            <span className="flex items-center gap-1.5">
              <span className="inline-block rounded-full bg-blue-50 px-2 py-0.5 font-medium text-blue-700">
                inherited
              </span>
              from org defaults
            </span>
            <span className="flex items-center gap-1.5">
              <span className="inline-block rounded-full bg-amber-50 px-2 py-0.5 font-medium text-amber-700">
                override
              </span>
              project-level fields on top
            </span>
            <span className="flex items-center gap-1.5">
              <span className="inline-block rounded-full bg-gray-100 px-2 py-0.5 font-medium text-gray-600">
                project-only
              </span>
              not in org defaults
            </span>
          </div>
        )}
      </div>

      {/* Env add/edit modals (triggered from this tab) */}
      {showAdd && (
        <EnvForm
          projectName={project}
          clusters={clusters}
          onClose={() => setShowAdd(false)}
          onSaved={reload}
        />
      )}
      {editEnv && (
        <EnvForm
          projectName={project}
          clusters={clusters}
          initial={editEnv}
          isFirstOverride={isFirstOverride}
          onClose={() => {
            setEditEnv(null);
            setIsFirstOverride(false);
          }}
          onSaved={reload}
        />
      )}
      </div>
      )}

      {tab === "namespaces" && <ProjectNamespaceSection projectName={project} />}

      {tab === "variables" && (
        <ProjectVariablesSection projectName={project} envs={envs} />
      )}

      {tab === "secrets" && (
        <ProjectSecretsSection projectName={project} envs={envs} />
      )}

      {tab === "tokens" && <ProjectTokensSection projectName={project} />}

      {/* Danger zone */}
      {tab === "danger" && (
        <div className="rounded-xl border border-red-200 bg-red-50/40 p-6">
          <h2 className="text-base font-semibold text-red-700">Danger zone</h2>
          <p className="mt-1 text-sm text-gray-500">
            Remove the shared scope and all of its projects. Review managed GitOps files before deletion or leave all deployed resources in place.
          </p>
          <button
            onClick={() => {
              setDeleteConfirmInput("");
              setDeleteError(null);
              setPlan(null);
              setDetach(false);
              setShowDeleteConfirm(true);
            }}
            className="mt-4 rounded-lg border border-red-300 bg-white px-4 py-2 text-sm font-medium text-red-600 transition-colors hover:bg-red-50"
          >
            Delete project
          </button>
        </div>
      )}

      {/* Delete project confirmation modal */}
      {showDeleteConfirm && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
          <div className="mx-4 max-h-[95vh] w-full max-w-md overflow-auto rounded-2xl bg-white p-6 shadow-xl">
            <div className="mb-4 flex h-10 w-10 items-center justify-center rounded-full bg-red-100 text-red-600">
              <svg className="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
                <path strokeLinecap="round" strokeLinejoin="round" d="m14.74 9-.346 9m-4.788 0L9.26 9m9.968-3.21c.342.052.682.107 1.022.166m-1.022-.165L18.16 19.673a2.25 2.25 0 0 1-2.244 2.077H8.084a2.25 2.25 0 0 1-2.244-2.077L4.772 5.79m14.456 0a48.108 48.108 0 0 0-3.478-.397m-12 .562c.34-.059.68-.114 1.022-.165m0 0a48.11 48.11 0 0 1 3.478-.397m7.5 0v-.916c0-1.18-.91-2.164-2.09-2.201a51.964 51.964 0 0 0-3.32 0c-1.18.037-2.09 1.022-2.09 2.201v.916m7.5 0a48.667 48.667 0 0 0-7.5 0" />
              </svg>
            </div>
            <h3 className="text-lg font-semibold text-gray-900">Delete {project}</h3>
            <p className="mt-1 text-sm text-gray-500">
              This permanently removes the shared scope and all of its projects from Suparship. Namespaces are preserved.
            </p>
            <label className="my-3 flex items-center gap-2 text-sm">
              <input type="checkbox" disabled={deleting} checked={detach} onChange={e => setDetach(e.target.checked)} />
              Remove from Suparship only and keep all GitOps files
            </label>
            {!detach && !plan && !deleteError && <p role="status">Checking GitOps files…</p>}
            {!detach && plan && <div className="max-h-52 overflow-auto rounded-lg bg-gray-50 p-3 text-xs">
              <p className="font-medium">Remove {plan.remove?.length ?? 0} managed files</p>
              {!!plan.remove?.length && <p className="text-red-700">Argo CD may prune the associated workloads.</p>}
              {plan.remove?.map(path => <div key={path} className="break-all font-mono">{path}</div>)}
              <p className="mt-2 font-medium">Keep {plan.keep?.length ?? 0} external or shared files</p>
              {plan.keep?.map(path => <div key={path} className="break-all font-mono">{path}</div>)}
              <p className="mt-2">{plan.appProject ? `Remove ${plan.appProject} only after Argo CD confirms it is managed and unused.` : "Keep the Argo CD project."}</p>
            </div>}
            <p className="mt-3 text-sm text-gray-700">
              Type <span className="font-mono font-semibold text-gray-900">{project}</span> to confirm.
            </p>
            <input
              type="text"
              value={deleteConfirmInput}
              onChange={(e) => setDeleteConfirmInput(e.target.value)}
              placeholder={project}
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
                  if (!project || deleteConfirmInput !== project) return;
                  setDeleting(true);
                  setDeleteError(null);
                  try {
                    await deleteProject(project, plan?.revision, detach);
                    toast.success("Project deleted", { description: `${project} has been removed.` });
                    catalog.refresh();
                    navigate("/");
                  } catch (err) {
                    const msg = err instanceof Error ? err.message : "Delete failed";
                    setDeleteError(msg);
                    toast.error("Failed to delete project", { description: msg });
                  } finally {
                    setDeleting(false);
                  }
                }}
                disabled={deleting || (!detach && !plan) || deleteConfirmInput !== project}
                className="flex-1 rounded-lg bg-red-600 py-2 text-sm font-medium text-white transition-colors hover:bg-red-700 disabled:opacity-50"
              >
                {deleting ? "Deleting…" : "Delete project"}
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
    </div>
  );
}
