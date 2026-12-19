import type { ValueField } from "../types";
export interface AssistantScope {
  page: string;
  project?: string;
  app?: string;
  template?: string;
  environment?: string;
}
export interface FormProposal {
  template: string;
  revision: string;
  overrideRevision: string;
  before: ValueField[];
  fields: ValueField[];
}
export interface AppDraft {
  project: string;
  app: string;
  environment: string;
  component: string;
  template: string;
  version: string;
}
export interface ChatMessage {
  role: "user" | "assistant";
  content: string;
  draft?: AppDraft;
  proposal?: FormProposal;
  proposalError?: string;
  saved?: boolean;
}
export interface AssistantReply {
  message: string;
  draft?: AppDraft;
  proposal?: FormProposal;
  proposalError?: string;
}
export interface ModelProvider {
  name: string;
  model: string;
}
export function scopeFromPath(path: string): AssistantScope {
  const p = path.split("/").filter(Boolean).map(decodeURIComponent);
  if (p[0] === "projects" && p[1])
    return {
      page: p[2] === "apps" ? "app" : "project",
      project: p[1],
      app: p[2] === "apps" && p[3] && p[3] !== "new" ? p[3] : undefined,
    };
  if (p[0] === "templates")
    return {
      page:
        p[1] === "sources"
          ? "template-sources"
          : p[1] === "import"
            ? "template-import"
            : "templates",
      template:
        p[1] && !["sources", "import"].includes(p[1]) ? p[1] : undefined,
    };
  return {
    page:
      p[0] === "settings"
        ? `settings/${p[1] ?? "platform"}`
        : p[0] === "assistant"
          ? "workspace"
          : (p[0] ?? "dashboard"),
  };
}
export function scopeLabel(c: AssistantScope) {
  return [
    c.template ? `Template: ${c.template}` : c.app ? `App: ${c.app}` : c.page,
    c.project,
    c.environment,
  ]
    .filter(Boolean)
    .join(" / ");
}
export async function assistantRequest<T>(
  path: string,
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const response = await fetch(`/api/v1/assistant/${path}`, {
    method: body === undefined ? "GET" : "POST",
    headers: { "Content-Type": "application/json" },
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error ?? "Assistant request failed");
  return data as T;
}
