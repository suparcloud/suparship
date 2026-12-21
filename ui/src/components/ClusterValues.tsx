import { useState } from "react";
import type { AppDetail } from "../types";
import { getApp, updateApp } from "../lib/apps";
import { deepEqual, parseYamlOverlay, stringifyOverlay } from "../lib/yamlDoc";
import { ComponentDrawer } from "./ComponentDrawer";
import { ValuesDiff } from "./ReviewDiff";

export function ClusterValues({
  app,
  environment,
  cluster,
  component,
  onSaved,
  close,
}: {
  app: AppDetail;
  environment: string;
  cluster: string;
  component?: string;
  onSaved: () => void;
  close: () => void;
}) {
  const [base] = useState(() => {
    const target = app.clusterOverrides?.[environment]?.[cluster];
    return (
      (component ? target?.componentValues?.[component] : target?.values) ?? {}
    );
  });
  const [text, setText] = useState(() => stringifyOverlay(base));
  const [error, fail] = useState("");
  const [busy, setBusy] = useState(false);
  const parsed = parseYamlOverlay(text);
  const dirty = !!parsed.error || !deepEqual(parsed.value, base);
  function dismiss() {
    if (!busy && (!dirty || window.confirm("Discard changes to this cluster?")))
      close();
  }
  async function save() {
    if (!parsed.value || busy || !dirty) return;
    setBusy(true);
    fail("");
    try {
      // PATCH replaces every override in this environment. Refresh siblings
      // first, retaining structured settings and other clusters verbatim.
      const { app: latest } = await getApp(app.project, app.name);
      const siblings = { ...latest.clusterOverrides?.[environment] };
      const target = { ...siblings[cluster] };
      if (
        !deepEqual(
          base,
          (component ? target.componentValues?.[component] : target.values) ??
            {},
        )
      )
        throw new Error(
          "These overrides changed while you were editing. Reopen the editor to review them.",
        );
      if (component) {
        const services = { ...target.componentValues };
        if (Object.keys(parsed.value).length)
          services[component] = parsed.value;
        else delete services[component];
        if (Object.keys(services).length) target.componentValues = services;
        else delete target.componentValues;
      } else if (Object.keys(parsed.value).length) target.values = parsed.value;
      else delete target.values;
      if (Object.keys(target).length) siblings[cluster] = target;
      else delete siblings[cluster];
      await updateApp(app.project, app.name, {
        clusterOverrides: { [environment]: siblings },
      });
      onSaved();
      close();
    } catch (e) {
      fail(
        e instanceof Error ? e.message : "Unable to save cluster overrides.",
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <ComponentDrawer service
      open
      title={environment + " · " + cluster}
      context={
        component
          ? component + " cluster overrides"
          : "Project cluster overrides"
      }
      description="Clear the YAML to inherit environment values on this cluster."
      onClose={dismiss}
    >
      <label className="block text-sm font-semibold">
        Cluster values.yaml
        <textarea
          className="mt-3 block min-h-64 w-full rounded-lg border border-slate-300 p-3 font-mono text-sm font-normal"
          spellCheck={false}
          value={text}
          disabled={busy}
          onChange={(e) => setText(e.target.value)}
        />
      </label>
      {(error || parsed.error) && (
        <p className="text-sm text-red-700" role="alert">
          {parsed.error || error}
        </p>
      )}
      {dirty && parsed.value && (
        <ValuesDiff before={base} after={parsed.value} />
      )}
      <button
        className="rounded-lg bg-blue-600 px-4 py-2 text-white disabled:opacity-50"
        disabled={busy || !dirty || !!parsed.error}
        onClick={save}
      >
        {busy ? "Saving…" : "Publish cluster overrides"}
      </button>
    </ComponentDrawer>
  );
}
