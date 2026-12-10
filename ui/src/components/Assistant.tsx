import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Link, useLocation } from "react-router-dom";
import {
  assistantRequest,
  scopeFromPath,
  scopeLabel,
  type AssistantScope,
  type ChatMessage,
  type AssistantReply,
  type FormProposal,
  type ModelProvider,
} from "../lib/assistant";
import { useAuth } from "../lib/AuthContext";
import { fetchTemplates } from "../lib/templates";
import { ProjectionForm } from "./ProjectionForm";
import { setAtPath } from "../lib/valuesTree";

interface Chat {
  id: string;
  title: string;
  scope: AssistantScope;
  messages: ChatMessage[];
}
interface State {
  chats: Chat[];
  active: string | null;
  setActive: (id: string | null) => void;
  create: (scope: AssistantScope) => string;
  send: (id: string, text: string) => Promise<void>;
  save: (id: string, index: number) => Promise<void>;
  providers: ModelProvider[];
  provider: string;
  setProvider: (s: string) => void;
  pending: string | null;
  saving: boolean;
  error: string;
  cancel: () => void;
  environment: { path: string; name: string } | null;
  setEnvironment: (e: { path: string; name: string } | null) => void;
  statusLoading: boolean;
}
const AssistantState = createContext<State | null>(null);
const button =
  "rounded-md border border-gray-300 bg-white px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-50";
const primary =
  "rounded-md bg-gray-900 px-3 py-2 text-sm font-medium text-white hover:bg-gray-700 disabled:opacity-50";
function useAssistant() {
  const s = useContext(AssistantState);
  if (!s) throw new Error("Assistant provider missing");
  return s;
}
export function AssistantProvider({ children }: { children: ReactNode }) {
  const [chats, setChats] = useState<Chat[]>([]);
  const [active, setActive] = useState<string | null>(null);
  const [providers, setProviders] = useState<ModelProvider[]>([]);
  const [provider, setProvider] = useState("");
  const [pending, setPending] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [statusLoading, setStatusLoading] = useState(true);
  const [environment, setEnvironment] = useState<{
    path: string;
    name: string;
  } | null>(null);
  const controller = useRef<AbortController | null>(null);
  useEffect(() => {
    const abort = new AbortController();
    assistantRequest<{ providers: ModelProvider[] | null }>(
      "status",
      undefined,
      abort.signal,
    )
      .then((r) => {
        setProviders(r.providers ?? []);
        setProvider(r.providers?.[0]?.name ?? "");
      })
      .catch((e) => {
        if (!abort.signal.aborted) setError(e.message);
      })
      .finally(() => {
        if (!abort.signal.aborted) setStatusLoading(false);
      });
    return () => {
      abort.abort();
      controller.current?.abort();
    };
  }, []);
  function create(scope: AssistantScope) {
    const id = crypto.randomUUID();
    setChats((c) => [
      { id, title: "New conversation", scope, messages: [] },
      ...c,
    ]);
    setActive(id);
    setError("");
    return id;
  }
  async function send(id: string, text: string) {
    const chat = chats.find((c) => c.id === id);
    if (!chat || !text.trim() || controller.current) return;
    const messages: ChatMessage[] = [
      ...chat.messages,
      { role: "user", content: text.trim() },
    ];
    const abort = new AbortController();
    controller.current = abort;
    setPending(id);
    setError("");
    try {
      const reply = await assistantRequest<AssistantReply>(
        "chat",
        {
          provider,
          context: {
            ...chat.scope,
            includeUsage: /usage|uses|using|used/i.test(text),
          },
          messages: messages.map((m) => ({
            role: m.role,
            content:
              m.content +
              (m.proposal
                ? "\nPrevious form proposal (not saved unless explicitly stated): " +
                  JSON.stringify(
                    m.proposal.fields.map(
                      ({ default: _default, ...field }) => field,
                    ),
                  ) +
                  (m.saved ? "\nThe user saved this proposal." : "")
                : ""),
          })),
        },
        abort.signal,
      );
      setChats((c) =>
        c.map((v) =>
          v.id === id
            ? {
                ...v,
                title: v.messages.length ? v.title : text.slice(0, 48),
                messages: [
                  ...messages,
                  {
                    role: "assistant",
                    content: reply.message,
                    proposal: reply.proposal,
                    proposalError: reply.proposalError,
                  },
                ],
              }
            : v,
        ),
      );
    } catch (e) {
      if (!abort.signal.aborted)
        setError(e instanceof Error ? e.message : "Assistant request failed");
    } finally {
      controller.current = null;
      setPending(null);
    }
  }
  async function save(id: string, index: number) {
    const p = chats.find((c) => c.id === id)?.messages[index]?.proposal;
    if (!p || controller.current) return;
    const abort = new AbortController();
    controller.current = abort;
    setPending(id);
    setSaving(true);
    setError("");
    try {
      await assistantRequest(
        "template-form",
        {
          template: p.template,
          revision: p.revision,
          overrideRevision: p.overrideRevision,
          fields: p.fields,
        },
        abort.signal,
      );
      setChats((c) =>
        c.map((v) =>
          v.id === id
            ? {
                ...v,
                messages: v.messages.map((m, i) =>
                  i === index ? { ...m, saved: true } : m,
                ),
              }
            : v,
        ),
      );
    } catch (e) {
      if (!abort.signal.aborted)
        setError(e instanceof Error ? e.message : "Could not save form");
    } finally {
      controller.current = null;
      setPending(null);
      setSaving(false);
    }
  }
  return (
    <AssistantState
      value={{
        chats,
        active,
        setActive,
        create,
        send,
        save,
        providers,
        provider,
        setProvider,
        pending,
        saving,
        error,
        cancel: () => controller.current?.abort(),
        environment,
        setEnvironment,
        statusLoading,
      }}
    >
      {children}
    </AssistantState>
  );
}
// AppDetail publishes the actual selected environment, rather than having the
// assistant infer it from labels or scrape the DOM. No unsaved values are sent.
export function useAssistantEnvironment(path: string, name: string | null) {
  const state = useContext(AssistantState);
  const set = state?.setEnvironment;
  useEffect(() => {
    set?.(name ? { path, name } : null);
    return () => set?.(null);
  }, [path, name, set]);
}
function Proposal({
  proposal,
  saved,
  onSave,
  busy,
}: {
  proposal: FormProposal;
  saved?: boolean;
  onSave: () => void;
  busy: boolean;
}) {
  const { user } = useAuth();
  const [review, setReview] = useState(false);
  const [view, setView] = useState<"diff" | "preview">("diff");
  const [overlay, setOverlay] = useState<Record<string, unknown>>({});
  const validity = useCallback(() => {}, []);
  return (
    <div className="mt-3 space-y-3 rounded-lg border border-gray-200 bg-white p-4">
      <h3 className="text-sm font-semibold">
        {saved
          ? "Form saved"
          : review
            ? "Review template form"
            : "Proposed template form"}
      </h3>
      <p className="text-xs text-gray-500">
        {proposal.template} · {proposal.before.length} →{" "}
        {proposal.fields.length} fields
      </p>
      <div className="flex gap-2">
        <button
          className={button}
          aria-pressed={view === "diff"}
          onClick={() => setView("diff")}
        >
          Changes
        </button>
        <button
          className={button}
          aria-pressed={view === "preview"}
          onClick={() => setView("preview")}
        >
          Form preview
        </button>
      </div>
      {view === "diff" ? (
        <div className="space-y-3">
          <details>
            <summary className="cursor-pointer text-xs text-gray-600">
              Current fields
            </summary>
            <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-gray-50 p-2 text-xs">
              {JSON.stringify(proposal.before, null, 2)}
            </pre>
          </details>
          <p className="text-xs font-medium">Proposed fields</p>
          <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-gray-50 p-2 text-xs">
            {JSON.stringify(proposal.fields, null, 2)}
          </pre>
        </div>
      ) : (
        <>
          <p className="text-xs text-gray-500">
            Preview only. Inherited values are omitted; changes here are not
            saved.
          </p>
          <ProjectionForm
            fields={proposal.fields}
            overlay={overlay}
            effectiveFull={null}
            onSet={(paths, value) =>
              setOverlay((prev) =>
                paths.reduce((v, p) => setAtPath(v, p, value), prev),
              )
            }
            onInherit={() => setOverlay({})}
            onValidity={validity}
          />
        </>
      )}
      {saved ? (
        <p role="status" className="text-sm text-green-700">
          Saved. Existing app values and shared defaults were not changed.
          Reload the template page to see the updated fields.
        </p>
      ) : user?.role !== "org_admin" ? (
        <p className="text-xs text-gray-500">
          An organization administrator must save template form changes.
        </p>
      ) : review ? (
        <>
          <p className="text-sm text-gray-600">
            Replace this template’s developer field list with the proposal
            above. Review removed fields and changed constraints. This updates
            the form for all users; it does not deploy apps or change their
            values.
          </p>
          <div className="flex flex-wrap gap-2">
            <button className={primary} disabled={busy} onClick={onSave}>
              Save template form
            </button>
            <button
              className={button}
              disabled={busy}
              onClick={() => setReview(false)}
            >
              Back to draft
            </button>
          </div>
        </>
      ) : (
        <button
          className={primary}
          disabled={busy}
          onClick={() => setReview(true)}
        >
          Review changes
        </button>
      )}
    </div>
  );
}
function prompts(scope: AssistantScope) {
  if (scope.template)
    return ["Explain this template", "Improve the developer form"];
  if (scope.app)
    return [
      "Explain this app’s configuration",
      "Help configure this environment",
    ];
  if (scope.page.startsWith("settings/"))
    return ["Help configure these settings", "What should I configure next?"];
  if (scope.page === "templates")
    return ["Help choose a template", "Explain template defaults"];
  return ["Help configure Suparship", "Help create an app"];
}
function Conversation({ chat }: { chat: Chat }) {
  const state = useAssistant();
  const [text, setText] = useState("");
  const [localError, setLocalError] = useState("");
  const end = useRef<HTMLDivElement>(null);
  useEffect(() => {
    setText("");
    end.current?.scrollIntoView({ block: "nearest" });
  }, [chat.messages.length]);
  async function send() {
    if (!text.trim()) {
      setLocalError("Enter a question or describe a change.");
      return;
    }
    setLocalError("");
    await state.send(chat.id, text);
  }
  return (
    <div className="space-y-4">
      <div className="rounded-md bg-gray-50 p-3 text-xs text-gray-600">
        {scopeLabel(chat.scope)}
        <span className="mt-1 block text-gray-400">
          Permission-checked metadata is attached when you send.
        </span>
      </div>
      {chat.messages.length === 0 && (
        <div className="space-y-2">
          <p className="text-sm text-gray-600">
            How can I help with this context?
          </p>
          {prompts(chat.scope).map((p) => (
            <button
              className={button + " block w-full text-left"}
              key={p}
              onClick={() => setText(p)}
            >
              {p}
            </button>
          ))}
        </div>
      )}
      <div className="space-y-5" aria-live="polite">
        {chat.messages.map((m, i) => (
          <div
            key={i}
            className={m.role === "user" ? "rounded-md bg-gray-100 p-3" : ""}
          >
            <p className="mb-1 text-xs font-medium text-gray-500">
              {m.role === "user" ? "You" : "Assistant"}
            </p>
            <p className="whitespace-pre-wrap break-words text-sm leading-6 text-gray-800">
              {m.content}
            </p>
            {m.proposalError && (
              <p className="mt-2 text-sm text-amber-700">{m.proposalError}</p>
            )}
            {m.proposal && (
              <Proposal
                proposal={m.proposal}
                saved={m.saved}
                busy={!!state.pending}
                onSave={() => void state.save(chat.id, i)}
              />
            )}
          </div>
        ))}
      </div>
      <div ref={end} />
      {state.pending === chat.id && (
        <div
          role="status"
          className="flex items-center justify-between text-sm text-gray-500"
        >
          {state.saving ? "Saving template form…" : "Working…"}
          {!state.saving && (
            <button className={button} onClick={state.cancel}>
              Cancel
            </button>
          )}
        </div>
      )}
      {(state.error || localError) && (
        <p role="alert" className="text-sm text-red-700">
          {localError || state.error}
        </p>
      )}
      <div className="rounded-lg border border-gray-300 bg-white p-3">
        <label className="sr-only" htmlFor={`prompt-${chat.id}`}>
          Message assistant
        </label>
        <textarea
          id={`prompt-${chat.id}`}
          value={text}
          rows={3}
          maxLength={12000}
          className="w-full resize-y bg-white p-1 text-sm outline-none focus:ring-1 focus:ring-gray-400"
          placeholder="Ask about this page or describe a change…"
          onChange={(e) => {
            setText(e.target.value);
            setLocalError("");
          }}
          onKeyDown={(e) => {
            if (
              e.key === "Enter" &&
              !e.shiftKey &&
              !e.nativeEvent.isComposing
            ) {
              e.preventDefault();
              if (!state.pending) void send();
            }
          }}
        />
        <div className="flex flex-wrap items-center justify-between gap-2">
          <label className="text-xs text-gray-500">
            Provider{" "}
            <select
              aria-label="Model provider"
              className="rounded border border-gray-200 bg-white p-1 text-gray-700"
              value={state.provider}
              disabled={!!state.pending}
              onChange={(e) => state.setProvider(e.target.value)}
            >
              {state.providers.map((p) => (
                <option key={p.name} value={p.name}>
                  {p.name === "claude" ? "Claude" : "OpenAI"} · {p.model}
                </option>
              ))}
            </select>
          </label>
          <button
            className={primary}
            disabled={!!state.pending || !state.provider}
            onClick={() => void send()}
          >
            Send
          </button>
        </div>
      </div>
      <p className="text-xs text-gray-400">
        Messages go to the selected provider. Do not paste credentials.
        Conversations are kept only while this session is open.
      </p>
    </div>
  );
}
function Availability() {
  const state = useAssistant();
  return (
    <p
      role="status"
      className="rounded-lg border border-gray-200 bg-white p-4 text-sm text-gray-600"
    >
      {state.statusLoading
        ? "Loading assistant configuration…"
        : state.error ||
          "Assistant is not configured. Ask an administrator to configure an OpenAI or Claude model and API key on the server."}
    </p>
  );
}
export function AssistantPage() {
  const state = useAssistant();
  const chat = state.chats.find((c) => c.id === state.active);
  const [scope, setScope] = useState<AssistantScope>({ page: "workspace" });
  const [templates, setTemplates] = useState<{ name: string }[]>([]);
  useEffect(() => {
    let live = true;
    fetchTemplates()
      .then((r) => {
        if (live) setTemplates(r.templates);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, []);
  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold text-gray-900">Assistant</h1>
          <p className="mt-1 text-sm text-gray-500">
            Configure Suparship, templates, and apps.
          </p>
        </div>
        <button className={button} onClick={() => state.setActive(null)}>
          New chat
        </button>
      </div>
      {!state.providers.length ? (
        <Availability />
      ) : (
        <div className="grid gap-5 lg:grid-cols-[190px_minmax(0,1fr)]">
          <aside>
            <h2 className="mb-3 text-xs font-semibold text-gray-500">
              Conversations
            </h2>
            {state.chats.map((c) => (
              <button
                key={c.id}
                className={
                  "mb-1 block w-full rounded-md px-3 py-2 text-left text-sm " +
                  (chat?.id === c.id
                    ? "bg-gray-100 text-gray-900"
                    : "text-gray-600 hover:bg-gray-50")
                }
                onClick={() => state.setActive(c.id)}
              >
                {c.title}
                <span className="block truncate text-xs text-gray-400">
                  {scopeLabel(c.scope)}
                </span>
              </button>
            ))}
          </aside>
          <div className="mx-auto w-full max-w-3xl">
            {chat ? (
              <Conversation key={chat.id} chat={chat} />
            ) : (
              <div className="space-y-5 rounded-lg border border-gray-200 bg-white p-6">
                <h2 className="text-xl font-semibold">
                  What would you like to configure?
                </h2>
                <p className="text-sm text-gray-500">
                  Start a general conversation, or select a template to discuss
                  its form. For app-specific help, open the assistant on an app
                  page.
                </p>
                <label className="block text-sm">
                  Context
                  <select
                    className="mt-2 block w-full rounded-md border border-gray-300 p-2"
                    aria-label="Context"
                    value={scope.template ?? scope.page}
                    onChange={(e) =>
                      setScope(
                        e.target.value === "workspace" ||
                          e.target.value === "settings/platform"
                          ? { page: e.target.value }
                          : { page: "templates", template: e.target.value },
                      )
                    }
                  >
                    <option value="workspace">Workspace</option>
                    <option value="settings/platform">Platform setup</option>
                    <optgroup label="Templates">
                      {templates.map((t) => (
                        <option key={t.name} value={t.name}>
                          {t.name}
                        </option>
                      ))}
                    </optgroup>
                  </select>
                </label>
                <button className={primary} onClick={() => state.create(scope)}>
                  Start conversation
                </button>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
export function AssistantWidget() {
  const location = useLocation();
  const state = useAssistant();
  const [open, setOpen] = useState(false);
  const launcher = useRef<HTMLButtonElement>(null);
  const scope = scopeFromPath(location.pathname);
  if (state.environment?.path === location.pathname)
    scope.environment = state.environment.name;
  const key = JSON.stringify(scope);
  const chat = state.chats.find((c) => JSON.stringify(c.scope) === key);
  useEffect(() => {
    if (open && location.pathname !== "/assistant" && !chat)
      state.create(scope);
  }, [open, key, chat?.id]); // Context changes start a separate conversation; old requests retain their original scope.
  if (location.pathname === "/assistant") return null;
  return (
    <div
      className="fixed bottom-6 right-6 z-[80]"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          setOpen(false);
          launcher.current?.focus();
        }
      }}
    >
      {open && (
        <section
          aria-label="Assistant"
          id="assistant-widget"
          className="absolute bottom-14 right-0 flex h-[640px] max-h-[calc(100dvh-110px)] w-[420px] max-w-[calc(100vw-32px)] flex-col rounded-lg border border-gray-200 bg-white shadow-xl"
        >
          <header className="flex items-center justify-between border-b border-gray-200 px-4 py-3">
            <h2 className="text-sm font-semibold">Assistant</h2>
            <div className="flex items-center gap-3">
              <Link
                to="/assistant"
                className="text-xs text-gray-500"
                onClick={() => {
                  if (chat) state.setActive(chat.id);
                }}
              >
                Open page ↗
              </Link>
              <button
                aria-label="Close assistant"
                className="px-2 text-gray-500"
                onClick={() => {
                  setOpen(false);
                  launcher.current?.focus();
                }}
              >
                ×
              </button>
            </div>
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto p-4">
            {!state.providers.length ? (
              <Availability />
            ) : chat ? (
              <Conversation key={chat.id} chat={chat} />
            ) : null}
          </div>
        </section>
      )}
      <button
        ref={launcher}
        aria-expanded={open}
        aria-controls="assistant-widget"
        className={button + " shadow-sm"}
        onClick={() => setOpen(!open)}
      >
        <span aria-hidden="true" className="mr-2 text-cyan-600">
          ✧
        </span>
        Assistant
      </button>
    </div>
  );
}
