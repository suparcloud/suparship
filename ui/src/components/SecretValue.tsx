import { useEffect, useRef, useState } from "react";

/** Plaintext exists only in this mounted row, for at most 30 seconds. */
export function SecretValue({
  name,
  reveal,
}: {
  name: string;
  reveal: () => Promise<{ value: string }>;
}) {
  const [value, setValue] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const generation = useRef(0);
  useEffect(() => {
    const hide = () => {
      generation.current++;
      setValue(null);
      setBusy(false);
    };
    document.addEventListener("visibilitychange", hide);
    window.addEventListener("blur", hide);
    return () => {
      generation.current++;
      document.removeEventListener("visibilitychange", hide);
      window.removeEventListener("blur", hide);
    };
  }, []);
  useEffect(() => {
    if (value === null) return;
    const timer = setTimeout(() => setValue(null), 30000);
    return () => clearTimeout(timer);
  }, [value]);
  async function show() {
    const request = ++generation.current;
    setBusy(true);
    setError("");
    try {
      const result = await reveal();
      if (request === generation.current) setValue(result.value);
    } catch {
      if (request === generation.current)
        setError("Unable to reveal. Project maintainer access is required.");
    } finally {
      if (request === generation.current) setBusy(false);
    }
  }
  return (
    <div className="flex flex-wrap items-center gap-3">
      <span className="max-w-md break-all font-mono text-xs">
        {value ?? "••••••••"}
      </span>
      <button
        type="button"
        aria-label={`${value === null ? "Reveal" : "Hide"} ${name}`}
        disabled={busy}
        className="rounded border border-gray-200 px-2 py-1 text-xs text-gray-700 hover:bg-gray-50 disabled:opacity-50"
        onClick={() => (value === null ? void show() : setValue(null))}
      >
        {busy ? "Loading…" : value === null ? "Reveal" : "Hide"}
      </button>
      {value !== null && (
        <span className="text-xs text-gray-500">Hides after 30 seconds</span>
      )}
      {error && (
        <span role="alert" className="text-xs text-red-600">
          {error}
        </span>
      )}
    </div>
  );
}
