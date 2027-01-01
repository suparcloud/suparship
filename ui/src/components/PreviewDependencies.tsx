import type { AppDetail, PreviewLease, PreviewMount } from "../types";
import { storageModes } from "./PreviewStorage";

type Dependency = {
  resource: string;
  mode?: PreviewMount["mode"];
  consumers: Set<string>;
};

// Match the server's SanitizePreviewName when looking up an existing lease.
export function previewLookupName(raw: string) {
  if (!raw.trim()) return "";
  const slug = raw.toLowerCase().replace(/[^\p{L}\p{Nd}]+/gu, "-").replace(/^-|-$/g, "");
  return slug.replace(/^(?=\d)/, "pr-").slice(0, 63).replace(/-$/, "") || "preview";
}

export function previewDependencies(
  app: AppDetail, base: string, selected: string[], lease?: PreviewLease,
) {
  const rows = new Map<string, Dependency>();
  function add(resource: string, service: string, mode?: PreviewMount["mode"]) {
    const row = rows.get(resource) ?? { resource, mode, consumers: new Set<string>() };
    row.consumers.add(service);
    rows.set(resource, row);
  }
  if (lease) {
    for (const [service, mounts] of Object.entries(lease.storage ?? {})) {
      for (const mount of mounts) add(mount.resource ?? mount.name, service, mount.mode);
    }
  } else {
    for (const dep of app.previewDependencies?.[base] ?? []) {
      if (!selected.includes(dep.service)) continue;
      add(dep.resource === "<ambiguous>" ? dep.claim : dep.resource, dep.service,
        app.previewStorage?.[dep.resource]?.[0]?.mode);
    }
  }
  return [...rows.values()];
}

export function PreviewDependencies({ rows, existing }: {rows: Dependency[]; existing: boolean}) {
  return (
    <div className="w-full min-w-0 text-sm empty:hidden" aria-live="polite">
      {rows.length > 0 && <section aria-label="Storage dependencies" className="rounded-lg border border-slate-200 bg-white p-4">
        <h4 className="font-semibold text-slate-900">Storage dependencies</h4>
        <p className="mt-1 text-xs text-slate-600">
          {existing ? "Redeploying keeps the storage from the existing lease." :
            "Storage is included automatically for the selected services."}
        </p>
        <div className="mt-3 overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="text-xs text-slate-500">
              <tr>{["Resource", "Strategy", "Used by"].map(title =>
                <th key={title} scope="col" className="pb-2 pr-4 font-medium">{title}</th>)}</tr>
            </thead>
            <tbody>{rows.map(({resource, mode, consumers}) =>
              <tr key={resource} className="border-t border-slate-100">
                <th scope="row" className="py-2 pr-4 font-medium">{resource}</th>
                <td className="py-2 pr-4">{mode ? storageModes[mode] : "Unavailable"}</td>
                <td className="py-2">{[...consumers].join(", ")}</td>
              </tr>)}</tbody>
          </table>
        </div>
        {rows.some(row => !row.mode) && <p role="alert" className="mt-2 rounded-md bg-amber-50 p-3 text-amber-900">
          Required storage is disabled or ambiguous. Check the PVC service under Configure Service → Settings or deselect the affected workloads.
        </p>}
        {rows.some(row => row.mode === "shared-read-write") && <p className="mt-2 text-xs text-amber-800">
          Shared read-write storage allows this preview to modify files used by other previews.
        </p>}
      </section>}
    </div>
  );
}
