import { useCallback, useMemo, useRef } from "react";
import CodeMirror from "@uiw/react-codemirror";
import { yaml } from "@codemirror/lang-yaml";
import { linter, lintGutter, type Diagnostic } from "@codemirror/lint";
import {
  Decoration,
  EditorView,
  ViewPlugin,
  type DecorationSet,
  type ViewUpdate,
} from "@codemirror/view";
import { RangeSetBuilder } from "@codemirror/state";
import { parse } from "yaml";

import type { ConfigVariables } from "../lib/configVars";
import { diffOverlay, parseYamlOverlay } from "../lib/yamlDoc";
import { leafPaths, linePathsOfText, pathKey } from "../lib/valuesTree";
import { VariablePicker } from "./VariablePicker";

interface ValuesEditorProps {
  variableContext?: Record<string,string>;
  value: string;
  onChange?: (text: string) => void;
  /** When provided (and not readOnly), shows a VariablePicker in the header. */
  configVars?: ConfigVariables | null;
  readOnly?: boolean;
  placeholder?: string;
  /** Editor height (CSS), e.g. "16rem". Defaults to "18rem". */
  height?: string;
  /**
   * Called on every change with the parsed overlay (null when invalid) and an
   * error message (null when valid). Empty text is valid → {}.
   */
  onValidChange?: (
    parsed: Record<string, unknown> | null,
    error: string | null,
  ) => void;
  /** Header label. Omit to hide the header entirely. */
  label?: string;
  /** Extra header controls (e.g. a "Load chart defaults" button). */
  toolbar?: React.ReactNode;
  /**
   * When set, the editor is seeded with this platform base and highlights each
   * line whose value the developer has changed away from it (their override). Pass
   * a stable reference (memoize) — it rebuilds the highlighter on identity change.
   */
  highlightBase?: Record<string, unknown> | null;
}

// yamlLinter parses the buffer with the `yaml` package and surfaces parse errors
// as CodeMirror diagnostics positioned at the offending range when known.
const yamlLinter = linter((view): Diagnostic[] => {
  const text = view.state.doc.toString();
  if (text.trim() === "") return [];
  try {
    parse(text);
    return [];
  } catch (e: unknown) {
    const err = e as { message?: string; pos?: [number, number] };
    const len = view.state.doc.length;
    const from = err.pos?.[0] ?? 0;
    const to = err.pos?.[1] ?? len;
    return [
      {
        from: Math.min(from, len),
        to: Math.min(Math.max(to, from + 1), len),
        severity: "error",
        message: err.message ?? "Invalid YAML",
      },
    ];
  }
});

// overrideHighlightTheme tints lines the developer has changed away from the
// seeded platform base — matching EffectiveValuesView's "your scope" indigo.
const overrideHighlightTheme = EditorView.theme({
  ".cm-your-override": { backgroundColor: "rgba(99, 102, 241, 0.10)" },
});

// overrideHighlighter highlights each editor line whose value differs from the
// seeded `base` (the platform base for the scope). The diff is recomputed against
// the live buffer on every change, so a value reverts to un-highlighted the moment
// it matches the base again. Rebuilt only when `base` identity changes (scope
// switch), never per keystroke. Invalid mid-edit YAML → no highlight.
function overrideHighlighter(base: Record<string, unknown> | null) {
  const lineDeco = Decoration.line({ attributes: { class: "cm-your-override" } });
  const build = (view: EditorView): DecorationSet => {
    const { value: parsed } = parseYamlOverlay(view.state.doc.toString());
    if (!parsed) return Decoration.none;
    const overridden = leafPaths(diffOverlay(base, parsed));
    if (overridden.size === 0) return Decoration.none;
    const rows = linePathsOfText(view.state.doc.toString());
    const builder = new RangeSetBuilder<Decoration>();
    const lines = view.state.doc.lines;
    for (let i = 0; i < rows.length; i++) {
      const r = rows[i];
      if (!r?.path || (r.kind !== "leaf" && r.kind !== "arrayKey")) continue;
      if (!overridden.has(pathKey(r.path))) continue;
      const lineNo = i + 1;
      if (lineNo > lines) break;
      const from = view.state.doc.line(lineNo).from;
      builder.add(from, from, lineDeco);
    }
    return builder.finish();
  };
  return ViewPlugin.fromClass(
    class {
      decorations: DecorationSet;
      constructor(view: EditorView) {
        this.decorations = build(view);
      }
      update(u: ViewUpdate) {
        if (u.docChanged) this.decorations = build(u.view);
      }
    },
    { decorations: (v) => v.decorations },
  );
}

// ValuesEditor is a CodeMirror-backed YAML editor for Helm values overlays. The
// developer edits ONLY their override layer; a sibling read-only instance is used
// for the effective-values preview. VariablePicker inserts ((platform.*))/((vars.*))
// tokens at the cursor via a CodeMirror transaction (no <textarea> to target).
export function ValuesEditor({
  variableContext,
  value,
  onChange,
  configVars,
  readOnly = false,
  placeholder,
  height = "18rem",
  onValidChange,
  label,
  toolbar,
  highlightBase,
}: ValuesEditorProps) {
  const viewRef = useRef<EditorView | null>(null);

  const extensions = useMemo(() => {
    if (readOnly) return [yaml()];
    const base = [yaml(), lintGutter(), yamlLinter];
    if (highlightBase !== undefined) {
      base.push(
        overrideHighlighter(highlightBase ?? {}),
        overrideHighlightTheme,
      );
    }
    return base;
  }, [readOnly, highlightBase]);

  const handleChange = useCallback(
    (text: string) => {
      onChange?.(text);
      if (onValidChange) {
        const { value: parsed, error } = parseYamlOverlay(text);
        onValidChange(parsed, error);
      }
    },
    [onChange, onValidChange],
  );

  const insertToken = useCallback((token: string) => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch(view.state.replaceSelection(token));
    view.focus();
  }, []);

  return (
    <div className={variableContext ? "yaml-dark" : undefined}>
      {(label || (configVars && !readOnly) || toolbar) && (
        <div className={variableContext ? "yaml-bar" : "mb-2 flex items-center justify-between gap-3"}>
          <span className={variableContext ? "text-sm font-medium" : "text-xs font-medium uppercase tracking-wide text-gray-500"}>
            {label}
          </span>
          <div className="flex items-center gap-2">
            {toolbar}
            {configVars && !readOnly && (
              <VariablePicker context={variableContext} variables={configVars} onInsert={insertToken} />
            )}
          </div>
        </div>
      )}
      <div className={variableContext ? "" : "overflow-hidden rounded-lg border border-gray-300 focus-within:border-indigo-500 focus-within:ring-1 focus-within:ring-indigo-500"}>
        <CodeMirror
          theme={variableContext ? "dark" : "light"}
          value={value}
          height={height}
          editable={!readOnly}
          readOnly={readOnly}
          extensions={extensions}
          placeholder={placeholder}
          onChange={handleChange}
          onCreateEditor={(view) => {
            viewRef.current = view;
          }}
          basicSetup={{
            lineNumbers: true,
            foldGutter: true,
            highlightActiveLine: !readOnly,
            autocompletion: false,
          }}
        />
      </div>
    </div>
  );
}

export default ValuesEditor;
