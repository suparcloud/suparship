import {useContext} from "react";
import {WorkspacePreviewContext} from "../components/WorkspacePreview";
import {ProjectsWorkspace, ProjectWorkspace} from "./ProjectWorkspace";
import {ServiceWorkspace} from "./ServiceWorkspace";
import { useEffect, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { StatusBadge } from "../components/StatusBadge";
import { fetchAppLogs, getApp } from "../lib/apps";
import { legacyAppPath, nativeProjectPath, nativeServicePath, useNativeProjects, type NativeProject, type NativeService } from "../lib/nativeProjects";
import { usePagedSearch } from "../components/Pagination";
import type { AppDetail, AppEnvironmentSummary } from "../types";

export function CatalogProblem({message, refresh}: {message: string; refresh: () => void}) {
  return <section role="alert" className="space-y-3 rounded-xl border border-red-200 bg-red-50 p-4">
    <h1 className="text-base font-semibold text-red-800">Could not load projects</h1>
    <p className="text-sm text-red-700">{message}</p>
    <button onClick={refresh} className="rounded-md border border-red-300 px-3 py-1.5 text-sm font-medium text-red-800">Retry</button>
  </section>;
}

export function NativeDashboard({projects, refresh}: {projects: NativeProject[]; refresh: () => void}) {
  const {query, setQuery, page, setPage, pageItems, pageCount, total} = usePagedSearch(
    projects, (project, term) => project.name.toLowerCase().includes(term) || (project.displayName ?? "").toLowerCase().includes(term), 12,
  );
  if(useContext(WorkspacePreviewContext))return <ProjectsWorkspace projects={projects}/>;
  const serviceCount = projects.reduce((count, project) => count + project.services.length, 0);
  const names = new Map<string, number>();
  for (const project of projects) names.set(project.name, (names.get(project.name) ?? 0) + 1);
  return <div className="space-y-6">
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div><h1 className="text-2xl font-semibold text-gray-900">Projects</h1><p className="mt-1 text-sm text-gray-500">Browse projects and their services.</p></div>
      <div className="flex flex-wrap gap-2">
        <Link to="/legacy-projects" className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700">Legacy projects</Link>
        <button onClick={refresh} className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700">Refresh</button>
      </div>
    </header>
    <div className="grid max-w-xl grid-cols-2 gap-4">
      <div className="rounded-xl border border-gray-200 bg-white p-5"><p className="text-sm text-gray-500">Projects</p><p className="mt-1 text-2xl font-semibold text-gray-900">{projects.length}</p></div>
      <div className="rounded-xl border border-gray-200 bg-white p-5"><p className="text-sm text-gray-500">Services</p><p className="mt-1 text-2xl font-semibold text-gray-900">{serviceCount}</p></div>
    </div>
    {projects.length === 0 ? <p className="rounded-xl border border-gray-200 bg-white p-5 text-sm text-gray-500">No projects available in the native catalog.</p> : <section className="space-y-3">
      <label className="block max-w-sm text-sm font-medium text-gray-600">Search projects<input value={query} onChange={event => setQuery(event.target.value)} className="mt-1 block w-full rounded-md border border-gray-300 bg-white px-3 py-2" /></label>
      <div className="overflow-hidden rounded-xl border border-gray-200 bg-white">
        <table className="w-full text-left text-sm"><thead className="border-b border-gray-200 bg-gray-50 text-gray-600"><tr><th className="p-3">Project</th><th className="p-3">Services</th></tr></thead>
          <tbody className="divide-y divide-gray-100">{pageItems.map(project => <tr key={project.id}>
            <td className="p-3"><Link to={nativeProjectPath(project)} className="font-medium text-blue-700 hover:underline">{project.displayName || project.name}</Link>{project.displayName && <p className="mt-0.5 text-xs text-gray-500">{project.name}</p>}{(names.get(project.name) ?? 0) > 1 && project.sourceProject && <p className="mt-0.5 text-xs text-gray-500">{project.sourceProject}/{project.sourceApp || project.name}</p>}</td>
            <td className="p-3 text-gray-700">{project.services.length}</td>
          </tr>)}</tbody>
        </table>
        {total === 0 && <p className="p-4 text-sm text-gray-500">No matching projects.</p>}
      </div>
      {pageCount > 1 && <div className="flex items-center justify-end gap-3 text-sm">
        <button onClick={() => setPage(page - 1)} disabled={page <= 1} className="rounded border border-gray-200 px-2 py-1 disabled:opacity-50">Previous</button><span>Page {page} of {pageCount}</span><button onClick={() => setPage(page + 1)} disabled={page >= pageCount} className="rounded border border-gray-200 px-2 py-1 disabled:opacity-50">Next</button>
      </div>}
    </section>}
  </div>;
}

function ProjectTools({path}: {path:string}) {
  const tabs = [["variables","Variables & secrets"],["compare","Compare environments"],["deployments","Deployments"],["reviews","Change reviews"],["previews","Previews"]];
  return <nav aria-label="Project operations" className="flex flex-wrap gap-2">
    {tabs.map(([id,label])=><Link key={id} to={path+"?tab="+id}
      className="rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm font-medium text-gray-700 hover:border-blue-400">{label}</Link>)}
  </nav>;
}

export function NativeProjectDetail({project, refresh}: {project: NativeProject; refresh: () => void}) {
  if(useContext(WorkspacePreviewContext))return <ProjectWorkspace key={project.id} project={project}/>;
  const legacyPath = legacyAppPath(project);
  return <div className="space-y-6">
    <header className="space-y-3">
      <nav className="text-sm text-gray-500"><Link to="/" className="hover:text-gray-800">Projects</Link> / {project.name}</nav>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div><h1 className="text-2xl font-semibold text-gray-900">{project.displayName || project.name}</h1><p className="mt-1 text-sm text-gray-500">{project.services.length} {project.services.length === 1 ? "service" : "services"}</p></div>
        <div className="flex gap-2">{legacyPath && <Link to={legacyPath} className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700">Open legacy app</Link>}<button onClick={refresh} className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700">Refresh</button></div>
      </div>
    </header>
    {legacyPath && <div className="flex flex-wrap gap-3">
      <Link className="rounded-lg bg-gray-900 px-4 py-2 text-sm text-white" to={`/templates?target=${encodeURIComponent(project.id)}`}>Add Service</Link>
      <ProjectTools path={legacyPath} />
    </div>}
    {project.services.length ? <section aria-label="Services" className="overflow-hidden rounded-xl border border-gray-200 bg-white">
      <table className="w-full text-left text-sm"><thead className="border-b border-gray-200 bg-gray-50 text-gray-600"><tr><th className="p-3">Service</th><th className="p-3">Kind</th><th className="p-3">Storage</th></tr></thead>
        <tbody className="divide-y divide-gray-100">{project.services.map(service => <tr key={service.id}><td className="p-3"><Link className="font-medium text-blue-700 hover:underline" to={nativeServicePath(project,service)}>{service.name}</Link></td><td className="p-3 capitalize text-gray-700">{service.kind || "Unknown"}</td><td className="p-3 text-gray-700">{service.stateful ? "Stateful" : "Stateless"}{service.enabled === false && " · Disabled"}</td></tr>)}</tbody>
      </table>
    </section> : <p className="rounded-xl border border-gray-200 bg-white p-5 text-sm text-gray-500">This project has no services.</p>}
    <p className="text-sm text-gray-500">This catalog provides service inventory and runtime information.{legacyPath && " Existing management is available through the legacy app."}</p>
  </div>;
}

export function NativeServiceRoute({legacy}: {legacy: ReactNode}) {
  const preview = useContext(WorkspacePreviewContext);
  const catalog = useNativeProjects();
  const {project, service} = useParams<{project: string; service: string}>();
  if (catalog.mode === "loading") return <p className="text-sm text-gray-500">Loading service…</p>;
  if (catalog.mode === "error") return <CatalogProblem message={catalog.message} refresh={catalog.refresh} />;
  const nativeProject = catalog.mode === "native" ? catalog.projects.find(item => item.id === project) : undefined;
  if (!nativeProject) return legacy;
  const nativeService = nativeProject.services.find(item => item.id === service) ?? nativeProject.services.find(item => item.name === service);
  if (!nativeService) return <div className="space-y-3"><Link to={nativeProjectPath(nativeProject)} className="text-sm text-blue-700">Back to project</Link><p role="alert" className="text-sm text-red-700">Service not found.</p></div>;
  if(preview)return <ServiceWorkspace key={nativeProject.id+nativeService.id} project={nativeProject} service={nativeService}/>;
  return <NativeServiceDetail key={nativeService.id} project={nativeProject} service={nativeService} />;
}

function NativeServiceDetail({project, service}: {project: NativeProject; service: NativeService}) {
  const [app, setApp] = useState<AppDetail>();
  const [loading, setLoading] = useState(Boolean(project.sourceProject && project.sourceApp));
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  const [logEnv,setLogEnv] = useState("");
  const legacyPath = legacyAppPath(project);
  useEffect(() => {
    if (!project.sourceProject || !project.sourceApp) return;
    let active = true;
    setLoading(true);
    setError("");
    getApp(project.sourceProject,project.sourceApp).then(result => {if (active) setApp(result.app);}).catch(err => {
      if (active) {setApp(undefined);setError(err instanceof Error ? err.message : "Could not load service runtime.");}
    }).finally(() => {if (active) setLoading(false);});
    return () => {active = false;};
  },[project.sourceProject,project.sourceApp,revision]);
  const source = service.sourceComponent;
  const component = source ? app?.components?.find(item => item.name === source) : undefined;
  const scopeKnown = !!app && (source ? !!component : (app.components ?? []).length <= 1);
  const template = source ? component?.template : app?.template.name;
  const templateVersion = source ? component?.templateVersion : app?.template.version;
  const scopedLegacyPath = legacyPath && source ? `${legacyPath}?component=${encodeURIComponent(source)}` : legacyPath;
  return <div className="space-y-6">
    <header className="space-y-3">
      <nav className="text-sm text-gray-500"><Link to="/" className="hover:text-gray-800">Projects</Link> / <Link to={nativeProjectPath(project)} className="hover:text-gray-800">{project.name}</Link> / {service.name}</nav>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div><h1 className="text-2xl font-semibold text-gray-900">{service.name}</h1><p className="mt-1 text-sm text-gray-500 capitalize">{service.kind || "Unknown kind"} · {service.stateful ? "Stateful" : "Stateless"}{service.enabled === false && " · Disabled"}</p></div>
        {scopedLegacyPath && <Link to={scopedLegacyPath} className="rounded-lg border border-gray-300 px-4 py-2 text-sm font-medium text-gray-700">Open legacy app</Link>}
      </div>
    </header>
    {scopeKnown && scopedLegacyPath && <nav aria-label="Service configuration" className="flex flex-wrap gap-3">
      <Link className="rounded-lg bg-gray-900 px-4 py-2 text-sm text-white" to={scopedLegacyPath}>Configure Service</Link>
      {source && <Link className="rounded-lg border border-gray-300 bg-white px-4 py-2 text-sm" to={scopedLegacyPath+"&section=env"}>Service variables</Link>}
    </nav>}
    <section aria-label="Service identity" className="space-y-2 rounded-xl border border-gray-200 bg-white p-5">
      <h2 className="text-lg font-semibold text-gray-900">Service details</h2>
      <dl className="grid grid-cols-[8rem_1fr] gap-2 text-sm"><dt className="text-gray-500">Service ID</dt><dd className="break-all font-mono text-gray-800">{service.id}</dd>
        {template && <><dt className="text-gray-500">Template</dt><dd><Link to={`/templates/${encodeURIComponent(template)}`} className="text-blue-700 hover:underline">{template}</Link>{templateVersion && ` · ${templateVersion}`}</dd></>}
      </dl>
      {scopedLegacyPath && <p className="text-xs text-gray-500">Configuration opens the existing editor. Project operations below can affect other Services.</p>}
    </section>
    {legacyPath && <ProjectTools path={legacyPath} />}
    <section aria-label="Environments" className="space-y-3 rounded-xl border border-gray-200 bg-white p-5">
      <div className="flex items-center justify-between gap-2"><h2 className="text-lg font-semibold text-gray-900">Environments</h2>{legacyPath && <button disabled={loading} onClick={() => setRevision(value=>value+1)} className="rounded-md border border-gray-300 px-3 py-1.5 text-sm disabled:opacity-50">Refresh</button>}</div>
      {loading ? <p className="text-sm text-gray-500">Loading runtime status…</p> : error ? <p role="alert" className="text-sm text-red-700">{error}</p> : !legacyPath ? <p className="text-sm text-gray-500">Runtime information is unavailable for this service.</p> : !scopeKnown ? <p className="text-sm text-gray-500">The original workload mapping is unavailable; no aggregate status or logs are shown.</p> : app?.environments.length ? <div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead className="border-b border-gray-200 text-gray-500"><tr><th className="p-2">Environment</th><th className="p-2">Health</th><th className="p-2">Replicas</th><th className="p-2">Image</th><th className="p-2">Namespace</th><th className="p-2">Logs</th></tr></thead>
      <tbody className="divide-y divide-gray-100">{app.environments.map(env => <ServiceEnvironmentRow key={env.envName} env={env} sourceComponent={source} onLogs={()=>setLogEnv(env.envName)} />)}</tbody></table></div> : <p className="text-sm text-gray-500">No environments reported.</p>}
    </section>
    {logEnv && scopeKnown && project.sourceProject && project.sourceApp && <ServiceLogs key={logEnv} project={project.sourceProject} app={project.sourceApp} sourceComponent={source} environment={logEnv} onClose={()=>setLogEnv("")} />}
  </div>;
}

function ServiceEnvironmentRow({env,sourceComponent,onLogs}: {env:AppEnvironmentSummary;sourceComponent?:string;onLogs:()=>void}) {
  const status = sourceComponent ? env.status.components?.find(item => item.component === sourceComponent) : env.status;
  const image = sourceComponent ? env.status.components?.find(item => item.component === sourceComponent)?.image : env.release?.image || env.release?.tag;
  return <tr>
    <td className="p-2 font-medium text-gray-900">{env.envName}{env.envType === "preview" && <span className="ml-2 text-xs text-gray-500">Preview</span>}</td>
    <td className="p-2"><StatusBadge status={status?.phase ?? "unknown"} /></td>
    <td className="p-2 text-gray-700">{status ? `${status.available}/${status.replicas}` : "—"}</td>
    <td className="break-all p-2 font-mono text-xs text-gray-700">{image || "—"}</td>
    <td className="p-2 font-mono text-xs text-gray-700">{env.namespace}</td>
    <td className="p-2"><button disabled={!status || status.phase==="not_deployed"} onClick={onLogs} className="text-blue-700 hover:underline disabled:text-gray-400">View logs</button></td>
  </tr>;
}

function ServiceLogs({project,app,sourceComponent,environment,onClose}: {project:string;app:string;sourceComponent?:string;environment:string;onClose:()=>void}) {
  const [logs,setLogs] = useState("");
  const [error,setError] = useState("");
  const [loading,setLoading] = useState(true);
  const [revision,setRevision] = useState(0);
  useEffect(()=>{
    let current = true;
    setLoading(true);setError("");
    fetchAppLogs(project,app,{environment,component:sourceComponent,tailLines:200}).then(result=>{if(current)setLogs(result.logs);}).catch(err=>{if(current)setError(err.message);}).finally(()=>{if(current)setLoading(false);});
    return ()=>{current=false;};
  },[project,app,sourceComponent,environment,revision]);
  return <section aria-label="Service logs" className="space-y-3 rounded-xl border border-gray-200 bg-white p-5">
    <div className="flex flex-wrap items-center justify-between gap-2"><h2 className="text-lg font-semibold">Logs · {environment}</h2><div className="flex gap-2"><button disabled={loading} onClick={()=>setRevision(value=>value+1)} className="rounded border border-gray-300 px-3 py-1 text-sm">Refresh logs</button><button onClick={onClose} className="rounded border border-gray-300 px-3 py-1 text-sm">Close logs</button></div></div>
    {loading ? <p className="text-sm text-gray-500">Loading logs…</p> : error ? <p role="alert" className="text-sm text-red-700">{error}</p> : <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-gray-900 p-4 text-xs text-gray-100">{logs || "No log lines returned."}</pre>}
  </section>;
}
