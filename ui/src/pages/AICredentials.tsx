import { useOutletContext } from "react-router-dom";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { api } from "../lib/api";

interface AIStatus {
  ai: { provider: string; model: string; credentialRef: string } | null;
  configured: boolean;
}

export function AICredentials() {
  const preview=useOutletContext<boolean>();
  const [status, setStatus] = useState<AIStatus>();
  const [provider, setProvider] = useState("openai");
  const [model, setModel] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    api.get<AIStatus>("/org/ai").then((result) => {
      if (!active) return;
      setStatus(result);
      setModel(result.ai?.model ?? "");
      setProvider(result.ai?.provider ?? "openai");
    }).catch(() => {
      if (active) setError("Unable to load AI settings. Organization admin access is required.");
    });
    return () => { active = false; };
  }, []);

  async function save() {
    setSaving(true);
    setError("");
    try {
      setStatus(await api.put<AIStatus>("/org/ai", { provider, model: model.trim(), apiKey }));
      toast.success("AI credentials saved");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save AI credentials.");
    } finally {
      setApiKey("");
      setSaving(false);
    }
  }

  if (!status) return <p className="text-sm">{error || "Loading AI settings…"}</p>;
  return (
    <form className="max-w-xl space-y-4 rounded-lg border border-gray-200 bg-white p-6"
      onSubmit={(event) => { event.preventDefault(); void save(); }}>
      {preview ? <dl className="settings-facts">
        <div><dt>Active provider</dt><dd>{status.ai?.provider||"None configured"}</dd></div>
        <div><dt>Active model</dt><dd>{status.ai?.model||"—"}</dd></div>
      </dl> : <h2 className="text-lg font-semibold">AI credentials</h2>}
      <p className="text-sm text-gray-600">
        The API key is stored in the organization’s secrets backend. Only one provider is active at a time.
        Switching providers leaves the previous key in the backend.
      </p>
      {status.ai && (
        <p className="text-sm" role="status">
          {status.ai.provider} · {status.configured ? "Key stored" : "Key unavailable in the current backend"}
        </p>
      )}
      <label className="block text-sm font-medium">
        Provider
        <select className="mt-1 block w-full rounded-md border border-gray-300 p-2"
          value={provider} disabled={saving} onChange={(e) => { setProvider(e.target.value); setModel(""); setApiKey(""); }}>
          <option value="openai">OpenAI</option>
          <option value="claude">Anthropic Claude</option>
        </select>
      </label>
      <label className="block text-sm font-medium">
        Model ID
        <input required value={model} disabled={saving} onChange={(e) => setModel(e.target.value)}
          className="mt-1 block w-full rounded-md border border-gray-300 p-2" />
      </label>
      <label className="block text-sm font-medium">
        API key
        <input required type="password" autoComplete="new-password" value={apiKey}
          className="mt-1 block w-full rounded-md border border-gray-300 p-2"
          disabled={saving} onChange={(e) => setApiKey(e.target.value)}
          placeholder={status.configured && provider === status.ai?.provider ? "Enter a replacement key" : "Enter API key"} />
      </label>
      {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
      <button type="submit" disabled={saving || !apiKey.trim()}
        className="rounded-md bg-indigo-600 px-4 py-2 text-sm font-medium text-white disabled:opacity-50">
        {saving ? "Saving…" : "Save credentials"}
      </button>
    </form>
  );
}
