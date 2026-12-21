import { WorkspacePreviewContext } from "./WorkspacePreview";
import { DraftContext } from "./TemplateDraft";
import { previewTemplateEffectiveValues } from "../lib/templates";
import { useContext, useEffect, useState } from "react";
import { useNativeProjects, legacyAppPath, nativeProjectPath } from "../lib/nativeProjects";
import { Link } from "react-router-dom";
import { fetchProjects, listOrgEnvironments } from "../lib/settings";
import { fetchTemplateEffectiveValues } from "../lib/templates";
import { deleteAtPath, setAtPath } from "../lib/valuesTree";
import { mergeOverlay, stringifyOverlay } from "../lib/yamlDoc";
import type {
  EffectiveValuesResponse,
  Project,
  TemplateDetail,
} from "../types";
import ProjectionForm from "./ProjectionForm";

export function UseTemplate({ template }: { template: TemplateDetail }) {
  const catalog = useNativeProjects();
  const workspace = useContext(WorkspacePreviewContext);
  const [name, setName] = useState("");
  const [projects, setProjects] = useState<Project[]>([]);
  const [project, choose] = useState(
    new URLSearchParams(window.location.search).get("target") ?? "",
  );
  const [message, setMessage] = useState("Loading projects…");
  useEffect(() => {
    let live = true;
    if (catalog.mode !== "legacy") return;
    fetchProjects()
      .then(({ projects }) => {
        if (!live) return;
        setProjects(projects);
        setMessage(projects.length ? "" : "No accessible projects.");
      })
      .catch(() => {
        if (live) setMessage("Could not load projects.");
      });
    return () => {
      live = false;
    };
  }, [catalog.mode]);
  const native = catalog.mode === "native";
  const targets = native
    ? catalog.projects.filter((p) => legacyAppPath(p))
    : [];
  const selected = targets.find((p) => p.id === project);
  const owner = selected && legacyAppPath(selected);
  const usable =
    /^[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(name) &&
    !selected?.services.some((s) => s.name === name);
  if (catalog.mode === "error") return <p role="alert">{catalog.message}</p>;
  if (catalog.mode === "loading") return null;
  return (
    <section className="flex flex-wrap items-center gap-3 rounded-xl border border-gray-200 bg-white p-5">
      <div className="mr-auto">
        <h2 className="font-semibold">Create a Service</h2>
        <p className="text-sm text-gray-500">
          {template.deliveryMode === "direct"
            ? "Direct delivery per environment"
            : "Pipeline delivery with Kargo"}{" "}
          · Review configuration before deploying.
        </p>
      </div>
      {native ? (
        <>
          <select
            aria-label="Target project"
            className="rounded-lg border border-gray-300 p-2 text-sm"
            value={project}
            onChange={(e) => choose(e.target.value)}
          >
            <option value="">
              {targets.length ? "Select project" : "No compatible projects"}
            </option>
            {targets.map((p) => (
              <option key={p.id} value={p.id}>
                {p.displayName || p.name} ({p.sourceProject})
              </option>
            ))}
          </select>
          {owner && selected && (
            <>
              <input
                aria-label="Service name"
                placeholder="Service name"
                className="rounded-lg border border-gray-300 p-2 text-sm"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
              {usable ? (
                <Link
                  className="rounded-lg bg-gray-900 px-4 py-2 text-sm text-white"
                  to={workspace ? nativeProjectPath(selected) + "?tab=add" : owner}
                  state={{
                    serviceDraft: {
                      project: selected.sourceProject,
                      app: selected.sourceApp,
                      component: name,
                      template: template.name,
                      version: template.version,
                    },
                  }}
                >
                  Configure Service
                </Link>
              ) : (
                <span className="text-sm text-gray-600">
                  Choose a unique lowercase name of 2–63 characters.
                </span>
              )}
              <p className="w-full text-sm text-gray-600">
                This Project shares deployment settings. Review all affected
                environments in the editor before saving.
              </p>
            </>
          )}
        </>
      ) : message ? (
        <p className="text-sm text-gray-500">{message}</p>
      ) : (
        <select
          aria-label="Target project"
          className="rounded-lg border border-gray-300 p-2 text-sm"
          value={project}
          onChange={(e) => choose(e.target.value)}
        >
          <option value="">Select project</option>
          {projects.map((p) => (
            <option key={p.name} value={p.name}>
              {p.displayName || p.name}
            </option>
          ))}
        </select>
      )}
      {!native && project && (
        <Link
          className="rounded-lg bg-gray-900 px-4 py-2 text-sm text-white"
          to={`/projects/${encodeURIComponent(project)}/services/new?${new URLSearchParams({ template: template.name, version: template.version })}`}
        >
          Configure Service
        </Link>
      )}
    </section>
  );
}

export function DeveloperPreview({ template }: { template: TemplateDetail }) {
  const draft = useContext(DraftContext);
  const [envs, setEnvs] = useState<string[]>([]);
  const [env, select] = useState("");
  const [error, fail] = useState("");
  useEffect(() => {
    let live = true;
    listOrgEnvironments()
      .then(({ environments }) => {
        if (live)
          setEnvs(
            environments.map((e) => e.name).filter((n) => n !== "preview"),
          );
      })
      .catch(() => {
        if (live)
          fail("Environment list unavailable. Showing shared defaults.");
      });
    return () => {
      live = false;
    };
  }, []);
  return (
    <section className="space-y-4 rounded-xl border border-gray-200 bg-white p-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">Developer preview</h2>
        <select
          aria-label="Preview environment"
          value={env}
          onChange={(e) => select(e.target.value)}
          className="rounded-lg border border-gray-300 p-2 text-sm"
        >
          <option value="">Shared defaults</option>
          {envs.map((n) => (
            <option key={n}>{n}</option>
          ))}
        </select>
      </div>
      <p className="text-sm text-gray-600">
        {draft?.creating
          ? "Form trial only. Chart defaults become available after import."
          : draft
            ? "Test applied changes."
            : "Test the saved template."}{" "}
        Changes here are temporary. Deployment resolves platform variables and
        secret references.
      </p>
      {error && <p role="alert">{error}</p>}
      <FormTrial key={env} template={template} env={env} />
    </section>
  );
}

function FormTrial({
  template,
  env,
}: {
  template: TemplateDetail;
  env: string;
}) {
  const draft = useContext(DraftContext);
  const [base, setBase] = useState<EffectiveValuesResponse>();
  const [error, fail] = useState("");
  const [overlay, setOverlay] = useState<Record<string, unknown>>({});
  const [valid, setValid] = useState(true);
  useEffect(() => {
    let live = true;
    if (draft?.creating) {
      setBase({
        values: mergeOverlay(
          draft.override?.defaultValues,
          draft.override?.envValues?.[env],
        ),
        layers: ["Template"],
        chartDefaultsAvailable: false,
        interpolated: false,
      });
      return;
    }
    (draft?.override
      ? previewTemplateEffectiveValues(template.name, env, "", draft.override)
      : fetchTemplateEffectiveValues(template.name, env || undefined)
    )
      .then((v) => {
        if (live) setBase(v);
      })
      .catch(() => {
        if (live) fail("Could not load effective values for this environment.");
      });
    return () => {
      live = false;
    };
  }, [template.name, env]);
  if (error) return <p role="alert">{error}</p>;
  if (!base) return <p>Loading effective values…</p>;
  const fields = template.developerValues ?? [];
  return (
    <>
      {!base.chartDefaultsAvailable && (
        <p className="text-amber-700">
          Chart defaults unavailable. Only platform layers are shown.
        </p>
      )}
      <div className="grid gap-5 xl:grid-cols-2">
        <div className="min-w-0">
          {fields.length ? (
            <ProjectionForm
              fields={fields}
              effectiveFull={base.values}
              overlay={overlay}
              onSet={(paths, value) =>
                setOverlay((old) =>
                  paths.reduce((v, path) => setAtPath(v, path, value), old),
                )
              }
              onInherit={(paths) =>
                setOverlay((old) =>
                  paths.reduce((v, path) => deleteAtPath(v, path), old),
                )
              }
              onValidity={setValid}
            />
          ) : (
            <p>No curated fields. The Service editor uses YAML.</p>
          )}
        </div>
        <div className="min-w-0 space-y-3">
          <h3 className="font-medium">Service overrides</h3>
          {!valid && <p role="alert">Check the highlighted fields.</p>}
          <pre className="overflow-auto rounded-lg bg-slate-900 p-4 text-xs text-slate-100">
            {stringifyOverlay(overlay) || "{}"}
          </pre>
          <details open>
            <summary className="cursor-pointer text-sm">
              Inherited values · {base.layers.join(" → ")}
            </summary>
            <pre className="mt-2 max-h-96 overflow-auto rounded-lg bg-gray-50 p-4 text-xs">
              {stringifyOverlay(base.values)}
            </pre>
          </details>
        </div>
      </div>
    </>
  );
}
