import { useState } from "react";
import { api } from "./api";

export function serviceSecretsPath(
  project: string,
  app: string,
  service: string,
) {
  return `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}/services/${encodeURIComponent(service)}/secrets/`;
}

type Item = {
  service: string;
  scope: string;
  entries: Record<string, string>;
  syncOnly?: boolean;
};

// Intentionally separate from ComponentDraft, which is serialized for GitOps.
export function useServiceSecretDrafts() {
  const [items, setItems] = useState<Item[]>([]);
  function stage(
    service: string,
    scope: string,
    entries: Record<string, string>,
    remove?: string,
  ) {
    setItems((current) => {
      const match = (item: Item) =>
        item.service === service && item.scope === scope;
      const next = { ...current.find(match)?.entries, ...entries };
      if (remove) delete next[remove];
      const rest = current.filter((item) => !match(item));
      return Object.keys(next).length
        ? [...rest, { service, scope, entries: next }]
        : rest;
    });
  }
  async function flush(project: string, app: string) {
    const retry: Item[] = [];
    for (const item of items) {
      const base = serviceSecretsPath(project, app, item.service);
      try {
        const result = await api.post<{ publishPending: boolean }>(
          base + (item.syncOnly ? "sync" : item.scope),
          item.syncOnly ? undefined : { entries: item.entries },
        );
        if (result.publishPending)
          retry.push({ ...item, entries: {}, syncOnly: true });
      } catch {
        retry.push(item);
      }
    }
    setItems(retry);
    return retry.length === 0;
  }
  const summary = items
    .map(
      (item) =>
        item.service +
        " · " +
        (item.scope === "global"
          ? "All stable environments"
          : decodeURIComponent(item.scope.slice(4))) +
        " · " +
        (item.syncOnly
          ? "Publication pending"
          : Object.keys(item.entries).join(", ")),
    )
    .join(" / ");
  return { items, stage, flush, summary, clear: () => setItems([]) };
}
export type ServiceSecretDrafts = ReturnType<typeof useServiceSecretDrafts>;
