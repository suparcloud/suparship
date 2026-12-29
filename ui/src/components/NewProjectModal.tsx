import { useState } from "react";
import { useNativeProjects } from "../lib/nativeProjects";
import { createProject } from "../lib/settings";

const projectNameRE = /^[a-z][a-z0-9-]{0,46}[a-z0-9]$/;

export function NewProjectModal({
  provisionDelivery,
  onClose,
  onCreated,
}: {
  onClose: () => void;
  provisionDelivery?: boolean;
  onCreated: (name: string) => void;
}) {
  const catalog = useNativeProjects();
  const [name, setName] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [description, setDescription] = useState("");
  const [connect, setConnect] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!projectNameRE.test(name)) {
      setError(
        "Use 2–48 lowercase letters, digits, or hyphens. Start with a letter and end with a letter or digit.",
      );
      return;
    }
    setSaving(true);
    setError(null);
    try {
      await createProject({ name, connect, provisionDelivery: !connect && provisionDelivery, displayName: displayName || undefined, description: description || undefined });
      catalog.refresh();
      onCreated(name);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create project");
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
      <div className="w-full max-w-md rounded-xl bg-white p-6 shadow-xl">
        <h3 className="mb-4 text-base font-semibold text-gray-900">New project</h3>
        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">
              Name <span className="text-red-500">*</span>
            </label>
            <input
              required
              autoFocus
              className="w-full rounded-lg border border-gray-300 px-3 py-2 font-mono text-sm focus:border-gray-900 focus:outline-none focus:ring-1 focus:ring-gray-900"
              placeholder="my-project"
              value={name}
              onChange={(e) => {
                setName(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ""));
                setConnect(false);
                setError(null);
              }}
            />
            <p className="mt-1 text-xs text-gray-400">
              Lowercase letters, digits, hyphens only. Used in namespaces and URLs.
            </p>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">Display name</label>
            <input
              className="w-full rounded-lg border border-gray-300 px-3 py-2 text-sm focus:border-gray-900 focus:outline-none focus:ring-1 focus:ring-gray-900"
              placeholder="My Project"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-gray-700">Description</label>
            <textarea
              rows={2}
              className="w-full resize-none rounded-lg border border-gray-300 px-3 py-2 text-sm focus:border-gray-900 focus:outline-none focus:ring-1 focus:ring-gray-900"
              placeholder="What does this project do?"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>

          <label className="flex items-start gap-2 text-sm text-gray-700">
            <input type="checkbox" className="mt-1" checked={connect} onChange={e => { setConnect(e.target.checked); setError(null); }} />
            <span>Connect an existing GitOps or Argo CD project
              <span className="mt-1 block text-xs text-gray-500">Use the existing project name. Its AppProject stays externally managed. Existing services and settings are not imported.</span>
            </span>
          </label>
          {error && (
            <p className="rounded bg-red-50 px-3 py-2 text-xs text-red-700">{error}</p>
          )}

          <div className="flex justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              disabled={saving}
              className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={saving || !name}
              className="rounded-lg bg-gray-900 px-4 py-2 text-sm font-medium text-white hover:bg-gray-700 disabled:opacity-50"
            >
              {saving ? "Saving…" : connect ? "Connect project" : "Create project"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
