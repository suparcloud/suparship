import { useState, useEffect, type ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { parse, stringify } from "yaml";
import { toast } from "sonner";
import { useAuth } from "../lib/AuthContext";
import { deepEqual } from "../lib/yamlDoc";
import {
  fetchTemplate,
  fetchTemplates,
  fetchTemplateOverride,
  updateTemplateOverride,
  updateTemplateMetadata,
  listTemplateVersions,
  importTemplate,
} from "../lib/templates";
import type { TemplateDetail, TemplateVersionInfo } from "../types";
import {
  DraftContext,
  drafts,
  draftKey,
  type Draft,
  type Upload,
} from "../components/TemplateDraft";
import { DeveloperPreview, UseTemplate } from "../components/TemplateJourney";
import { DeveloperValuesSection } from "../components/DeveloperValuesSection";
import {
  MetadataSection,
  ImagesSection,
  PlatformOverridesEditor,
  SecretInputCard,
} from "./TemplateDetail";

function Versions({ name }: { name: string }) {
  const [versions, set] = useState<TemplateVersionInfo[]>();
  const [error, fail] = useState("");
  useEffect(() => {
    let live = true;
    listTemplateVersions(name)
      .then((r) => {
        if (live) set(r.versions ?? []);
      })
      .catch((e) => {
        if (live) fail(String(e));
      });
    return () => {
      live = false;
    };
  }, [name]);
  return (
    <section className="tb-card">
      <h2>Published versions</h2>
      <p>
        Chart versions available for pinning. Editing platform defaults leaves
        the chart version unchanged.
      </p>
      {error ? (
        <p role="alert">{error}</p>
      ) : !versions ? (
        "Loading versions…"
      ) : !versions.length ? (
        "No versions available"
      ) : (
        versions.map((v) => (
          <div
            key={v.version}
            className="flex justify-between border-t border-slate-100 py-3"
          >
            <strong>v{v.version}</strong>
            {v.createdAt && new Date(v.createdAt).toLocaleString()}
          </div>
        ))
      )}
    </section>
  );
}

export function TemplateBuilder({
  base,
  upload,
  actions,
  onBack,
  onPublished,
}: {
  base: TemplateDetail;
  upload?: Upload;
  actions?: ReactNode;
  onBack?: () => void;
  onPublished?: (t: TemplateDetail) => void;
}) {
  const { user } = useAuth();
  const navigate = useNavigate();
  const key = draftKey(user!.username, upload ? "" : base.name);
  const [draft, set] = useState<Draft>(
    () => drafts.get(key) ?? { base, upload, patch: {} },
  );
  const [panel, select] = useState("Overview");
  const [busy, lock] = useState(false);
  const [error, fail] = useState("");
  const [revision, reset] = useState(0);
  const template = { ...draft.base, ...draft.patch, disabled: base.disabled };
  const doc = upload ? parse(upload.yaml) : null;
  if (doc) {
    Object.assign(doc.spec, draft.patch);
    if (draft.override) Object.assign(doc.spec, draft.override);
  }
  const changes = Object.keys(draft.patch);
  const dirty = !!(upload || changes.length || draft.override);
  function keep(next: Draft) {
    drafts.set(key, next);
    set(next);
    fail("");
  }
  function discard() {
    if (!confirm("Discard this draft and all unapplied edits?")) return;
    drafts.delete(key);
    if (upload) {
      onBack?.();
      return;
    }
    set({ base, patch: {} });
    reset((n) => n + 1);
    select("Overview");
    fail("");
  }
  async function publish() {
    lock(true);
    fail("");
    try {
      if (upload) {
        if (drafts.has(draftKey(user!.username, base.name)))
          throw Error(
            "An edit draft already exists for this template. Publish or discard it first.",
          );
        const { templates } = await fetchTemplates();
        if (
          templates.some((t) => t.name === base.name) &&
          !confirm("This name exists. Import over " + base.name + "?")
        )
          return;
        const result = await importTemplate(upload.file, stringify(doc));
        drafts.delete(key);
        navigate("/templates/" + encodeURIComponent(result.name));
      } else {
        const current = await fetchTemplate(base.name);
        if (!deepEqual(current, draft.base))
          throw Error(
            "Template changed upstream. Review the latest template before publishing.",
          );
        if (
          draft.override &&
          !deepEqual(await fetchTemplateOverride(base.name), draft.original)
        )
          throw Error(
            "Platform overrides changed. Discard the draft and reload before editing.",
          );
        let saved = current;
        if (changes.length) {
          saved = await updateTemplateMetadata(base.name, draft.patch);
          if (draft.override) {
            onPublished?.(saved);
            keep({ ...draft, base: saved, patch: {} });
          }
        }
        if (draft.override) {
          try {
            await updateTemplateOverride(base.name, draft.override);
          } catch (e) {
            throw Error(
              (changes.length ? "Metadata published. " : "") +
                "Overrides pending. " +
                String(e),
            );
          }
        }
        drafts.delete(key);
        onPublished?.(saved);
        set({ base: saved, patch: {} });
        reset((n) => n + 1);
        select("Overview");
      }
      toast.success("Template published");
    } catch (e) {
      fail(String(e));
    } finally {
      lock(false);
    }
  }
  const tabs = [
    "Overview",
    "Chart",
    "Overrides",
    "Form",
    "Delivery",
    "Preview",
    "Versions",
  ];
  return (
    <DraftContext.Provider
      value={{
        creating: !!upload,
        stage: async (_, patch) => {
          const next = {
            ...draft,
            base: dirty ? draft.base : base,
            patch: { ...draft.patch, ...patch },
          };
          keep(next);
          return { ...template, ...patch };
        },
        override:
          draft.override ??
          (upload
            ? {
                defaultValues: doc.spec.defaultValues,
                envValues: doc.spec.envValues,
                previewDefaultValues: doc.spec.previewDefaultValues,
              }
            : undefined),
        stageOverride: (original, override) =>
          keep({
            ...draft,
            base: dirty ? draft.base : base,
            original: draft.original ?? original,
            override,
          }),
      }}
    >
      <div className="space-y-5">
        <Link className="text-sm text-blue-700" to="/templates">
          ← Templates
        </Link>
        <fieldset disabled={busy} className="min-w-0 space-y-5">
          <div className="tb-row">
            <div>
              <div className="tb-label">
                Template builder ·{" "}
                {upload
                  ? "New template"
                  : base.source?.externalRepo ||
                    base.source?.origin ||
                    "Platform"}
              </div>
              <h1>
                {template.title}{" "}
                <span className="text-sm font-medium text-slate-500">
                  v{template.version}
                  {base.disabled ? " · Disabled" : ""}
                </span>
              </h1>
            </div>
            <div className="tb-row">
              {dirty && (
                <button className="tb-secondary" onClick={discard}>
                  Discard draft
                </button>
              )}
              <button className="tb-primary" onClick={() => select("Review")}>
                Review publication
              </button>
            </div>
          </div>
          <div className="tb-note">
            {dirty ? "Draft · Saved in memory until reload. " : "Published · "}
            Apply each section to the draft before reviewing.{" "}
            {base.editable
              ? "Changes update this template."
              : "Overrides survive source sync."}
          </div>
          <nav className="tb-tabs" aria-label="Template builder">
            {tabs.map((t) => (
              <button
                key={t}
                aria-pressed={panel === t}
                onClick={() => select(t)}
              >
                {t}
              </button>
            ))}
          </nav>
          <div key={revision} className="space-y-4">
            <div hidden={panel !== "Overview"} className="space-y-4">
              {template.description && (
                <p className="text-sm text-slate-600">{template.description}</p>
              )}
              <MetadataSection template={template} onUpdated={() => {}} />
              {!upload && !base.disabled && <UseTemplate template={base} />}
              {base.secretInputs.map((input) => (
                <SecretInputCard key={input.name} input={input} />
              ))}
              {!dirty && (
                <details className="tb-card">
                  <summary>Availability and deletion</summary>
                  <div className="mt-3 flex gap-2">{actions}</div>
                </details>
              )}
            </div>
            {panel === "Chart" && (
              <section className="tb-card">
                <h2>Chart source</h2>
                <p>
                  {upload?.file.name ||
                    base.source?.externalRepo ||
                    base.source?.origin ||
                    "Helm"}{" "}
                  · {base.name} · v{base.version}
                </p>
                {base.source?.syncedAt && (
                  <p>
                    Last synced{" "}
                    {new Date(base.source.syncedAt).toLocaleString()}
                  </p>
                )}
                {upload ? (
                  <pre className="overflow-auto">{stringify(doc)}</pre>
                ) : (
                  <Link to="/templates/sources">Manage external sources →</Link>
                )}
              </section>
            )}
            <div hidden={panel !== "Overrides"}>
              <PlatformOverridesEditor templateName={base.name} />
            </div>
            <div hidden={panel !== "Form"}>
              <DeveloperValuesSection
                template={template}
                onUpdated={() => {}}
              />
            </div>
            <div hidden={panel !== "Delivery"}>
              <ImagesSection template={template} onUpdated={() => {}} />
            </div>
            {panel === "Preview" && <DeveloperPreview template={template} />}
            {panel === "Versions" &&
              (upload ? (
                <p>Publish this chart to register its first version.</p>
              ) : (
                <Versions name={base.name} />
              ))}
            {panel === "Review" && (
              <section className="tb-card">
                <h2>Review publication</h2>
                <p>
                  {upload
                    ? "Import " + upload.file.name
                    : "Update " + base.name + " in place"}{" "}
                  · v{base.version}
                </p>
                {!dirty ? (
                  <p>No applied changes.</p>
                ) : (
                  <>
                    <pre className="max-h-96 overflow-auto rounded-xl bg-slate-900 p-5 text-xs text-white">
                      {stringify(
                        upload
                          ? doc
                          : {
                              metadata: draft.patch,
                              overrides: draft.override,
                            },
                      )}
                    </pre>
                    {!upload && changes.length > 0 && draft.override && (
                      <p>
                        Metadata publishes first. If overrides fail, retry the
                        remaining changes here.
                      </p>
                    )}
                    {error && (
                      <p role="alert" className="text-red-700">
                        {error}
                      </p>
                    )}
                    <button
                      className="tb-primary"
                      disabled={busy}
                      onClick={publish}
                    >
                      {busy ? "Publishing…" : "Publish template"}
                    </button>
                  </>
                )}
              </section>
            )}
          </div>
        </fieldset>
      </div>
    </DraftContext.Provider>
  );
}
