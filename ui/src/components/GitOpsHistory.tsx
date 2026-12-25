import { useState, useEffect } from "react";
import { Link } from "react-router-dom";
import { api } from "../lib/api";
type History = {
  branch: string;
  commits: {
    hash: string;
    subject: string;
    author: string;
    date: string;
    files: string[];
  }[];
};
export function GitOpsHistory() {
  const [data, setData] = useState<History>();
  const [error, fail] = useState("");
  const [refresh, reload] = useState(0);
  const [filter, find] = useState("");
  useEffect(() => {
    let active = true;
    setData(undefined);
    fail("");
    api
      .get<History>("/gitops/commits")
      .then((r) => {
        if (active) setData(r);
      })
      .catch(() => {
        if (active)
          fail(
            "Unable to load commits. Check the repository connection and branch.",
          );
      });
    return () => {
      active = false;
    };
  }, [refresh]);
  const rows = data?.commits.filter((c) =>
    [c.hash, c.author, c.subject, ...c.files].some((v) =>
      v.toLowerCase().includes(filter.trim().toLowerCase()),
    ),
  );
  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1>GitOps</h1>
        <Link
          className="rounded-lg border border-slate-200 bg-white px-4 py-2"
          to="/settings/gitops"
        >
          Repository settings
        </Link>
      </header>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-lg font-semibold">
          Commits {data && "· " + (data.branch || "main")}
        </h2>
        <input
          aria-label="Search commits"
          placeholder="Search recent commits and files"
          className="min-w-0 w-80"
          value={filter}
          onChange={(e) => find(e.target.value)}
        />
        <button
          className="text-blue-700"
          disabled={!data && !error}
          onClick={() => reload((n) => n + 1)}
        >
          Refresh
        </button>
      </div>
      {error ? (
        <p role="alert">{error}</p>
      ) : !data ? (
        <p>Loading commits…</p>
      ) : !rows?.length ? (
        <p>No matching commits.</p>
      ) : (
        rows.map((c) => (
          <details
            key={c.hash}
            className="rounded-xl border border-slate-200 bg-white p-5 [overflow-wrap:anywhere]"
          >
            <summary className="cursor-pointer font-semibold">
              {c.subject || "Untitled commit"}
              <span className="mt-2 block text-sm font-normal text-slate-500">
                <code className="text-blue-700">{c.hash.slice(0, 10)}</code> ·{" "}
                {c.author} · {new Date(c.date).toLocaleString()} ·{" "}
                {c.files.length} changed files
              </span>
            </summary>
            <code className="mt-4 block border-t py-3">{c.hash}</code>
            <ul>
              {c.files.map((f) => (
                <li key={f} className="font-mono text-sm py-1">
                  {f}
                </li>
              ))}
            </ul>
          </details>
        ))
      )}
    </div>
  );
}
