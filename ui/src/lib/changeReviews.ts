import { deepEqual } from "./yamlDoc";

export const reviewBase = (project: string, app: string, environment: string) =>
  `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}/environments/${encodeURIComponent(environment)}/change-requests`;

export type ReviewAvailability = {
  scope: { component?: string };
  identity: { login?: string };
  canEdit: boolean;
  requests: { state: string }[];
};

// Only changed leaves are sent. Unrelated saved values remain untouched.
// Reject the whole draft if any edit cannot be represented by the review API.
export function reviewPatch(before: Record<string, unknown>, after: Record<string, unknown>) {
  const patch: Record<string, unknown> = {};
  const map = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
  function walk(old: Record<string, unknown>, next: Record<string, unknown>, path: string[], out: Record<string, unknown>) {
    for (const key of new Set([...Object.keys(old), ...Object.keys(next)])) {
      if (deepEqual(old[key], next[key])) continue;
      const full = [...path, key];
      if (!(key in next)) throw new Error("Removing overrides is not supported by peer review yet. Use direct save or keep editing.");
      const leaf = full.join(".");
      if (full.length === 1 && leaf === "replicaCount") {
        if (!Number.isInteger(next[key]) || Number(next[key]) < 0 || Number(next[key]) > 10000) throw new Error("Replicas must be an integer between 0 and 10000.");
        out[key] = next[key];
      } else if (full.length === 3 && /^resources\.(requests|limits)\.(cpu|memory)$/.test(leaf) && typeof next[key] === "string") {
        out[key] = next[key];
      } else if ((full.length === 1 && leaf === "resources" || full.length === 2 && ["resources.requests", "resources.limits"].includes(leaf)) && map(next[key]) && (old[key] === undefined || map(old[key]))) {
        const nested: Record<string, unknown> = {};
        walk(map(old[key]) ? old[key] : {}, next[key], full, nested);
        out[key] = nested;
      } else {
        throw new Error("Peer review currently supports replicaCount and CPU/memory changes only. This draft contains other edits; keep editing or use direct save.");
      }
    }
  }
  walk(before, after, [], patch);
  if (!Object.keys(patch).length) throw new Error("There are no changed values to review.");
  return patch;
}
