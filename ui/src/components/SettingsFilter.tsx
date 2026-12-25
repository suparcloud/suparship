import { useState } from "react";
import { useOutletContext } from "react-router-dom";

// Match in place so an editor always addresses its original record, even
// when filtering a list that uses indices to update a draft.
export function useSettingsFilter(label: string) {
  const preview = useOutletContext<boolean>();
  const [query, setQuery] = useState("");
  function matches(...fields: (string | undefined)[]) {
    const text = fields.join(" ").toLowerCase();
    return (
      !preview ||
      query
        .trim()
        .toLowerCase()
        .split(/\s+/)
        .every((word) => text.includes(word))
    );
  }
  const input = preview && (
    <div className="flex items-center gap-3 p-4">
      <input
        type="search"
        aria-label={label}
        placeholder={label}
        className="w-full"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      {query && (
        <button
          type="button"
          className="text-sm font-medium text-blue-700"
          onClick={() => setQuery("")}
        >
          Clear
        </button>
      )}
    </div>
  );
  return { matches, input, preview };
}
