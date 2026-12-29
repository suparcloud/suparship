import { createContext, useContext, useEffect, useId, useState, type ReactNode } from "react";
import { api } from "../lib/api";

interface Target {
  cluster: string;
  name: string;
  url: string;
  components: string[];
  dedicated?: boolean;
}

const Targets = createContext<Target[]>([]);

// Load once per selection. Navigation is optional and never blocks the app view.
export function ArgoLinks({ project, app, env, children }: {
  project: string; app: string; env?: string; children: ReactNode;
}) {
  const path = env && `/projects/${encodeURIComponent(project)}/apps/${encodeURIComponent(app)}/environments/${encodeURIComponent(env)}/argocd-links`;
  const [result, setResult] = useState<{ path: string; links: Target[] }>();
  useEffect(() => {
    if (!path) return;
    let active = true;
    api.get<Target[]>(path).then(links => {
      if (active && Array.isArray(links)) setResult({ path, links });
    }).catch(() => { if (active) setResult(undefined); });
    return () => { active = false; };
  }, [path]);
  return <Targets.Provider value={result && result.path === path ? result.links : []}>{children}</Targets.Provider>;
}

export function ArgoLink({ component, allServices = false }: { component?: string; allServices?: boolean }) {
  const targets = useContext(Targets);
  const id = useId();
  const shared = targets.filter(t => !t.dedicated);
  const links = component ? targets.filter(t => t.components.includes(component)) : !allServices && shared.length ? shared : targets;
  if (!links.length) return null;
  const label = component ? `ArgoCD for ${component}` : allServices ? "ArgoCD for project" : "ArgoCD for app";
  const style = component
    ? "inline-flex items-center gap-1 text-xs font-medium text-cyan-700 hover:underline"
    : "inline-flex items-center gap-1.5 rounded-lg border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 shadow-sm hover:bg-gray-50";
  if (links.length === 1 && links[0]) {
    return <a className={style} href={links[0].url} title={links[0].name} aria-label={label} target="_blank" rel="noopener noreferrer">ArgoCD <span aria-hidden>↗</span></a>;
  }
  return <>
    <button type="button" className={style} aria-label={label} popoverTarget={id}
      onClick={e => {
        const rect = e.currentTarget.getBoundingClientRect();
        const panel = document.getElementById(id)!;
        panel.style.left = Math.max(8, Math.min(rect.left, window.innerWidth - 344)) + "px";
        const above = rect.bottom > window.innerHeight / 2;
        panel.style.top = above ? "auto" : rect.bottom + 6 + "px";
        panel.style.bottom = above ? window.innerHeight - rect.top + 6 + "px" : "auto";
      }}>ArgoCD <span aria-hidden>▾</span></button>
    <div popover="auto" id={id} className="fixed m-0 max-h-[40dvh] w-[336px] max-w-[95vw] overflow-auto rounded-lg border border-gray-200 bg-white p-2 shadow-lg">
      <p className="px-2 py-1 text-xs font-medium text-gray-500">Open in ArgoCD</p>
      {links.map(t => <a key={t.cluster + "/" + t.name} href={t.url} target="_blank" rel="noopener noreferrer"
        onClick={e => e.currentTarget.parentElement?.hidePopover()}
        className="block rounded p-2 text-sm text-gray-800 hover:bg-cyan-50 focus:bg-cyan-50">
        {!component && t.components.length > 0 && t.components.join(", ") + " · "}{t.cluster} ↗
        <span className="block break-all text-xs text-gray-500">{t.name}</span>
      </a>)}
    </div>
  </>;
}
