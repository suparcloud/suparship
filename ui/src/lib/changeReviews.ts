import { deepEqual } from "./yamlDoc";

export const reviewBase = (project: string, app: string, environment: string) =>
  `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}/environments/${encodeURIComponent(environment)}/change-requests`;

export type ReviewAvailability = {
  previewOnly?: boolean;
  scope: { component?: string };
  identity: { login?: string };
  canEdit: boolean;
  requireApproval?: boolean;
  requests: { state: string }[];
};

// Send the complete override document. The API computes presence-aware changes:
// omitted keys are deletions; null, empty maps and arrays remain literal values.
export function reviewValues(before: Record<string, unknown>, after: Record<string, unknown>) {
  if (deepEqual(before, after)) throw new Error("There are no changed values to review.");
  return structuredClone(after);
}
