import { useWorkspaceView } from "./WorkspaceCopy";
import { nativeProjectPath, useNativeProjects } from "../lib/nativeProjects";
import {
  ArrowUp,
  Blocks,
  Box,
  Check,
  ChevronDown,
  History,
  Layers,
  LoaderCircle,
  Plus,
  Settings2,
  Sparkles,
  X,
} from "lucide-react";
import {
  lazy,
  Suspense,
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

const AssistantReplyBody = lazy(() => import("./AssistantReplyBody"));

interface Chat {
  sending?: string;
  retry?: string;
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
  send: (chat: Chat, text: string) => Promise<void>;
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
  async function send(chat: Chat, text: string) {
    if (!text.trim() || controller.current) return;
    const id = chat.id || create(chat.scope);
    setChats((list) =>
      list.map((c) =>
        c.id === id
          ? {
              ...c,
              sending: text,
              retry: undefined,
              title: c.messages.length ? c.title : text.slice(0, 48),
            }
          : c,
      ),
    );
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
                sending: undefined,
                messages: [
                  ...messages,
                  {
                    role: "assistant",
                    content: reply.message,
                    draft: reply.draft,
                    proposal: reply.proposal,
                    proposalError: reply.proposalError,
                  },
                ],
              }
            : v,
        ),
      );
    } catch (e) {
      setChats((list) =>
        list.map((c) =>
          c.id === id ? { ...c, sending: undefined, retry: text } : c,
        ),
      );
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
        setActive: (id) => {
          setActive(id);
          setError("");
        },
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
  return [
    "Help configure Suparship",
    "Help create an app",
    "Help choose a template",
  ];
}
function contextName(scope: AssistantScope) {
  if (scope.page === "workspace") return "Workspace";
  if (scope.page === "settings/platform") return "Platform setup";
  return scopeLabel(scope);
}

function ContextPicker({
  scope,
  onChange,
}: {
  scope: AssistantScope;
  onChange: (s: AssistantScope) => void;
}) {
  const [templates, setTemplates] = useState<string[]>([]);
  const [status, setStatus] = useState("Loading templates…");
  const [query, setQuery] = useState("");
  const dialog = useRef<HTMLDialogElement>(null);
  function open() {
    setQuery("");
    dialog.current?.showModal();
    fetchTemplates()
      .then((r) => {
        setTemplates(r.templates.map((t) => t.name));
        setStatus("No templates found");
      })
      .catch(() => setStatus("Could not load templates. Reopen to retry."));
  }
  const choices: AssistantScope[] = [
    { page: "workspace" },
    { page: "settings/platform" },
    ...templates.map((template) => ({ page: "templates", template })),
  ];
  const results = choices.filter((c) =>
    contextName(c).toLowerCase().includes(query.trim().toLowerCase()),
  );
  return (
    <>
      <button
        onClick={open}
        aria-haspopup="dialog"
        aria-label={"Context: " + contextName(scope)}
        className="flex min-w-0 items-center gap-1.5 rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50"
      >
        <Layers size={15} className="shrink-0 text-blue-600" />
        <span className="truncate">{contextName(scope)}</span>
        <ChevronDown size={14} className="shrink-0" />
      </button>
      <dialog
        ref={dialog}
        className="m-auto w-[min(420px,90vw)] rounded-2xl bg-white p-4 shadow-xl backdrop:bg-slate-900/25"
        aria-label="Choose context"
      >
        <div className="mb-3 flex items-center justify-between">
          <h2 className="font-semibold">Choose context</h2>
          <button
            aria-label="Close"
            className="rounded-md p-1 hover:bg-slate-100"
            onClick={() => dialog.current?.close()}
          >
            <X size={18} />
          </button>
        </div>
        <input
          autoFocus
          aria-label="Search contexts"
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search workspace and templates"
          className="mb-2 w-full rounded-lg border border-slate-200 px-3 py-2 text-sm outline-blue-600"
        />
        <div className="max-h-[50dvh] overflow-y-auto">
          {results.map((c) => {
            const selected =
              c.page === scope.page && c.template === scope.template;
            return (
              <button
                key={JSON.stringify(c)}
                aria-pressed={selected}
                onClick={() => {
                  onChange(c);
                  dialog.current?.close();
                }}
                className="flex w-full items-center gap-2 rounded-lg p-2 text-left text-sm hover:bg-slate-50 aria-pressed:bg-blue-50 aria-pressed:text-blue-800"
              >
                {c.template ? <Blocks size={16} /> : <Layers size={16} />}
                <span className="min-w-0 flex-1 truncate">
                  {contextName(c)}
                </span>
                {selected && <Check size={16} />}
              </button>
            );
          })}
          {!results.some((c) => c.template) && (
            <p className="p-2 text-sm text-slate-500">{status}</p>
          )}
        </div>
      </dialog>
    </>
  );
}

const column = "mx-auto w-full max-w-[840px] px-4 sm:px-6";
function Conversation({
  chat,
  choose,
}: {
  chat: Chat;
  choose?: (scope: AssistantScope) => void;
}) {
  const catalog = useNativeProjects();
  const workspace = useWorkspaceView() && catalog.mode === "native";
  function draftDestination(draft: {project: string; app?: string; environment: string}) {
    const owner = workspace && catalog.projects.find(p => p.sourceProject === draft.project && p.sourceApp === draft.app);
    if (owner) return nativeProjectPath(owner) + "?tab=add&environment=" + encodeURIComponent(draft.environment);
    const base = "/projects/" + encodeURIComponent(draft.project) + "/apps/";
    return base + (draft.app ? encodeURIComponent(draft.app) + "?environment=" + encodeURIComponent(draft.environment) : "new");
  }
  const state = useAssistant();
  const [text, setText] = useState(chat.retry ?? "");
  const input = useRef<HTMLTextAreaElement>(null);
  const log = useRef<HTMLDivElement>(null);
  const pending = state.pending === chat.id;
  const empty = !chat.messages.length && !chat.sending;
  const welcome = empty && !!choose;
  useEffect(() => {
    if (chat.retry) setText(chat.retry);
  }, [chat.retry, pending]);
  useEffect(() => {
    const el = log.current;
    if (!el) return;
    const reply = el.querySelector("article:last-child");
    if (reply && reply.clientHeight > el.clientHeight - 48) {
      el.scrollTop +=
        reply.getBoundingClientRect().top - el.getBoundingClientRect().top - 16;
    } else {
      el.scrollTop = el.scrollHeight;
    }
  }, [chat.messages.length, chat.sending]);
  function submit() {
    if (!text.trim() || state.pending || !state.provider) return;
    void state.send(chat, text.trim());
    setText("");
    input.current?.focus();
  }
  const suggestions = (
    <div className="flex flex-wrap justify-center gap-2">
      {prompts(chat.scope).map((p, i) => {
        const Icon = [Settings2, Box, Blocks][i] ?? Sparkles;
        return (
          <button
            type="button"
            key={p}
            className="flex items-center gap-2 rounded-full border border-slate-200 bg-white px-3.5 py-2 text-[13px] font-medium text-slate-600 transition hover:border-blue-300 hover:bg-blue-50 hover:text-blue-800"
            onClick={() => {
              setText(p);
              input.current?.focus();
            }}
          >
            <Icon size={15} className="text-blue-600" />
            {p}
          </button>
        );
      })}
    </div>
  );
  return (
    <section
      className={
        "flex min-h-0 min-w-0 flex-1 flex-col " +
        (welcome ? "overflow-y-auto" : "")
      }
    >
      {!welcome && (
        <div
          ref={log}
          className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
          role="log"
          aria-label="Messages"
        >
          <div className={column + " space-y-7 py-6"}>
            {empty && (
              <div className="space-y-4 text-center">
                <p className="text-sm text-slate-600">
                  How can I help with {contextName(chat.scope)}?
                </p>
                {suggestions}
              </div>
            )}
            {chat.messages.map((m, i) =>
              m.role === "user" ? (
                <Question key={i} text={m.content} />
              ) : (
                <article
                  key={i}
                  className="flex items-start gap-3 text-sm leading-6 text-slate-800 [overflow-wrap:anywhere]"
                >
                  <span className="grid size-8 shrink-0 place-items-center rounded-xl bg-blue-50 text-blue-700">
                    <Sparkles size={17} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="mb-1 font-semibold text-slate-950">
                      Assistant
                    </p>
                    <Suspense
                      fallback={
                        <p className="whitespace-pre-wrap">{m.content}</p>
                      }
                    >
                      <AssistantReplyBody content={m.content} />
                    </Suspense>
                    {m.draft && (
                      <div className="mt-3 rounded-xl border border-blue-200 bg-blue-50 p-4 text-sm">
                        <strong>
                          {m.draft.app
                            ? "Add " +
                              m.draft.component +
                              " to " +
                              m.draft.project +
                              "/" +
                              m.draft.app
                            : "New app in " + m.draft.project}
                        </strong>
                        <p className="my-2">
                          {m.draft.template} · {m.draft.version}
                        </p>
                        <p>
                          {m.draft.app
                            ? (workspace ? "Service settings apply to all environments. Edit values for " : "Component structure applies to all environments. Edit values for ") +
                              m.draft.environment +
                              " before saving."
                            : "Choose a name and review settings before creating the app."}
                        </p>
                        <Link
                          className="mt-3 inline-block rounded-lg bg-blue-700 px-3 py-2 font-medium text-white"
                          state={{ assistantDraft: m.draft }}
                          to={draftDestination(m.draft)}
                        >
                          {workspace ? (m.draft.app && !draftDestination(m.draft).includes("/apps/") ? "Review service" : "Configure in Classic UI") : m.draft.app ? "Review component" : "Configure app"}
                        </Link>
                      </div>
                    )}
                    {m.proposalError && (
                      <p className="mt-2 text-sm text-amber-700">
                        {m.proposalError}
                      </p>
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
                </article>
              ),
            )}
            {chat.sending && (
              <>
                <Question text={chat.sending} />
                <div
                  role="status"
                  className="flex items-center gap-2 text-sm text-slate-500"
                >
                  <LoaderCircle
                    className="motion-safe:animate-spin"
                    size={16}
                  />
                  Thinking…
                </div>
              </>
            )}
          </div>
        </div>
      )}
      <div
        className={column + (welcome ? " my-auto py-8" : " shrink-0 pb-3 pt-2")}
      >
        {welcome && (
          <div className="mb-7 text-center">
            <span className="mx-auto mb-4 grid size-12 place-items-center rounded-2xl bg-gradient-to-br from-blue-700 to-cyan-500 text-white shadow-sm">
              <Sparkles size={25} />
            </span>
            <h2 className="text-balance text-2xl font-semibold tracking-tight text-slate-900 sm:text-3xl">
              What would you like to configure?
            </h2>
            <p className="mt-2 text-sm text-slate-500">
              Ask about your workspace or choose a template to review its form.
            </p>
          </div>
        )}
        {state.error && (
          <p
            role="alert"
            className="mb-2 rounded-lg bg-red-50 p-2 text-sm text-red-700"
          >
            {state.error}
          </p>
        )}
        {pending && state.saving && (
          <p role="status" className="mb-2 text-sm">
            Saving template form…
          </p>
        )}
        <div className="rounded-2xl border border-slate-300 bg-white p-3 shadow-[0_4px_20px_rgba(15,23,42,0.06)] transition focus-within:border-blue-500 focus-within:ring-2 focus-within:ring-blue-100">
          <textarea
            ref={input}
            aria-label="Message assistant"
            readOnly={pending}
            autoFocus={!!chat.sending}
            rows={welcome ? 2 : 1}
            maxLength={12000}
            value={text}
            className="block max-h-[24dvh] min-h-10 w-full resize-none px-1 py-1 text-[15px] leading-6 outline-none [field-sizing:content] placeholder:text-slate-400"
            placeholder="Ask Suparship…"
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (
                e.key === "Enter" &&
                !e.shiftKey &&
                !e.nativeEvent.isComposing
              ) {
                e.preventDefault();
                submit();
              }
            }}
          />
          <div className="mt-2 flex items-center gap-2">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
              {choose ? (
                <ContextPicker scope={chat.scope} onChange={choose} />
              ) : (
                <span
                  className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-slate-600"
                  title="Only context you have permission to access is shared"
                >
                  <Layers size={15} className="shrink-0 text-blue-600" />
                  <span className="truncate">{contextName(chat.scope)}</span>
                </span>
              )}
              <label className="relative min-w-0 max-w-full">
                <select
                  aria-label="Model provider"
                  className="max-w-full cursor-pointer appearance-none truncate rounded-lg py-1.5 pl-2 pr-6 text-xs font-medium text-slate-600 hover:bg-slate-50"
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
                <ChevronDown
                  size={14}
                  className="pointer-events-none absolute right-1.5 top-1/2 -translate-y-1/2 text-slate-500"
                />
              </label>
            </div>
            {pending && !state.saving ? (
              <button className={button} onClick={state.cancel}>
                Cancel
              </button>
            ) : (
              <button
                aria-label="Send"
                title="Send (Enter)"
                disabled={!text.trim() || !!state.pending || !state.provider}
                onClick={submit}
                className="grid size-9 shrink-0 place-items-center rounded-xl bg-blue-600 text-white hover:bg-blue-700 disabled:bg-slate-100 disabled:text-slate-400"
              >
                <ArrowUp size={20} />
              </button>
            )}
          </div>
        </div>
        {welcome && <div className="mt-5">{suggestions}</div>}
        <p className="mt-3 text-center text-xs leading-5 text-slate-500">
          Messages go to the selected provider. Keep credentials out of chat.
        </p>
      </div>
    </section>
  );
}
function Question({ text }: { text: string }) {
  return (
    <div className="ml-auto w-fit max-w-[85%] whitespace-pre-wrap rounded-2xl rounded-br-md bg-blue-50 px-4 py-2.5 text-sm leading-6 text-slate-900 [overflow-wrap:anywhere]">
      <span className="sr-only">You</span>
      <span>{text}</span>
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
  const [history, setHistory] = useState(false);
  const [revision, reset] = useState(0);
  const historyButton = useRef<HTMLButtonElement>(null);
  function select(id: string | null) {
    state.setActive(id);
    setHistory(false);
    if (!id) {
      setScope({ page: "workspace" });
      reset((i) => i + 1);
    }
  }
  return (
    <div
      className="relative flex min-h-0 flex-1 flex-col bg-white text-slate-900"
      onKeyDown={(e) => {
        if (e.key === "Escape" && history) {
          setHistory(false);
          historyButton.current?.focus();
        }
      }}
    >
      <header className="flex h-16 shrink-0 items-center justify-between gap-2 border-b border-slate-100 px-4 sm:px-6">
        <h1 className="flex min-w-0 items-center gap-2 text-base font-semibold">
          <Sparkles className="shrink-0 text-blue-600" size={19} />
          Assistant
          {chat && (
            <span className="ml-2 hidden truncate border-l border-slate-200 pl-4 text-sm font-normal text-slate-500 md:block">
              {chat.title}
            </span>
          )}
        </h1>
        <div className="flex shrink-0 items-center gap-2">
          <button
            ref={historyButton}
            aria-label="Conversations"
            aria-expanded={history}
            className="flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium text-slate-600 hover:bg-slate-50 aria-expanded:bg-blue-50 aria-expanded:text-blue-700"
            onClick={() => setHistory(!history)}
          >
            <History size={17} />
            <span className="hidden sm:inline">History</span>
          </button>
          <button
            className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-3 py-2 text-sm font-medium text-white hover:bg-blue-700"
            onClick={() => select(null)}
          >
            <Plus size={16} />
            New chat
          </button>
        </div>
      </header>
      <div className="relative flex min-h-0 flex-1">
        {history && (
          <>
            <button
              tabIndex={-1}
              aria-label="Dismiss history"
              className="absolute inset-0 z-10 bg-slate-900/15 lg:hidden"
              onClick={() => setHistory(false)}
            />
            <aside className="absolute inset-y-0 right-0 z-20 flex w-72 max-w-[90%] shrink-0 flex-col border-l border-slate-200 bg-slate-50 p-3 lg:static lg:order-last">
              <div className="flex items-center justify-between p-2">
                <h2 className="text-sm font-semibold">Conversations</h2>
                <button
                  aria-label="Close history"
                  onClick={() => setHistory(false)}
                >
                  <X size={16} />
                </button>
              </div>
              <p className="mb-3 px-2 text-xs text-slate-500">
                Cleared on reload or sign out.
              </p>
              <div className="min-h-0 flex-1 overflow-auto">
                {!state.chats.length && (
                  <p className="p-2 text-sm text-slate-500">
                    No conversations yet.
                  </p>
                )}
                {state.chats.map((c) => (
                  <button
                    key={c.id}
                    aria-current={chat?.id === c.id}
                    className="mb-1 block w-full rounded-lg px-3 py-2.5 text-left text-sm text-slate-700 hover:bg-slate-100 aria-current:bg-blue-100 aria-current:text-blue-900"
                    onClick={() => select(c.id)}
                  >
                    <span className="block truncate font-medium">
                      {c.title}
                    </span>
                    <span className="mt-0.5 block truncate text-xs text-slate-500">
                      {contextName(c.scope)}
                    </span>
                  </button>
                ))}
              </div>
            </aside>
          </>
        )}
        {!state.providers.length ? (
          <div className="m-auto p-4">
            <Availability />
          </div>
        ) : (
          <Conversation
            key={chat?.id ?? revision}
            chat={chat ?? { id: "", title: "", scope, messages: [] }}
            choose={chat ? undefined : setScope}
          />
        )}
      </div>
    </div>
  );
}
export function AssistantWidget() {
  const location = useLocation();
  const state = useAssistant();
  const [open, setOpen] = useState(false);
  const launcher = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (location.state?.assistantDraft) setOpen(false);
  }, [location.key]);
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
      className="fixed bottom-4 right-4 z-[80]"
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
                  setOpen(false);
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
          <div className="flex min-h-0 flex-1 flex-col">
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
        <span>Assistant</span>
      </button>
    </div>
  );
}
