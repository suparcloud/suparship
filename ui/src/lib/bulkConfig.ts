export interface BulkConfigEntry { key: string; value: string }

/** A literal dotenv subset: no shell execution or variable interpolation. */
export function parseBulkConfig(source: string): BulkConfigEntry[] {
  if (source.length > 1_000_000) throw new Error("Paste at most 1 million characters at a time.");
  const lines = source.replace(/\r\n?/g, "\n").split("\n");
  const entries: BulkConfigEntry[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < lines.length; i++) {
    const lineNumber = i + 1;
    const line = lines[i]!.trimStart();
    if (!line.trim() || line.startsWith("#")) continue;
    const match = /^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/.exec(line);
    if (!match) throw new Error(`Line ${lineNumber}: expected KEY=value with a valid environment variable name.`);
    const key = match[1]!, raw = match[2]!;
    if (seen.has(key)) throw new Error(`Line ${lineNumber}: duplicate key ${key}. Keep one entry per key.`);
    let value = raw;
    if (raw.startsWith('"') || raw.startsWith("'")) {
      const quote = raw[0];
      let content = raw.slice(1), end = -1, scan = 0;
      for (;;) {
        for (; scan < content.length; scan++) {
          if (quote === '"' && content[scan] === "\\") { scan++; continue; }
          if (content[scan] === quote) { end = scan; break; }
        }
        if (end >= 0) break;
        if (++i >= lines.length) throw new Error(`Line ${lineNumber}: unclosed quoted value.`);
        scan = quote === '"' && content.endsWith("\\") ? content.length - 1 : content.length;
        content += "\n" + lines[i];
      }
      const suffix = content.slice(end + 1).trim();
      if (suffix && !suffix.startsWith("#")) throw new Error(`Line ${lineNumber}: unexpected text after quoted value.`);
      value = content.slice(0, end);
      if (quote === '"') value = value.replace(/\\([nrt"\\])/g, (_, c: string) => ({n:"\n", r:"\r", t:"\t", '"':'"', "\\":"\\"}[c]!));
    } else {
      // Only whitespace-delimited inline comments; URL fragments remain literal.
      value = raw.replace(/\s+#.*$/, "").trimEnd();
    }
    entries.push({key, value}); seen.add(key);
    if (entries.length > 500) throw new Error("Add at most 500 keys per batch.");
  }
  if (!entries.length) throw new Error("Paste at least one KEY=value entry.");
  return entries;
}
