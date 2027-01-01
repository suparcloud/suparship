import { PreviewTimeline } from "./PreviewTimeline";
import { useEffect, useState } from "react";
import { PreviewProgress } from "./PreviewProgress";
import { toast } from "sonner";
import { Link } from "react-router-dom";
import { storageModes } from "./PreviewStorage";
import { nativeServicePath, type NativeProject } from "../lib/nativeProjects";
import { PreviewExceptions, readOverrides } from "./PreviewOverrides";
import { createProjectPreview, projectPreviewPath, extendProjectPreview, deleteProjectPreview } from "../lib/previews";
import type { AppEnvironmentSummary } from "../types";
import github from "../workflows/github.yml?raw";
import gitlab from "../workflows/gitlab.yml?raw";
import gitea from "../workflows/gitea.yml?raw";

const workflows = [
  { name: "GitHub Actions", path: ".github/workflows/suparship-preview.yml", yaml: github,
    hint: "On the default branch, enable /preview, /preview api worker --duration=96h, /preview extend 24h and /preview destroy. Set SUPARSHIP_SERVICE for a single default service. Closing the PR requests cleanup." },
  { name: "GitLab CI", path: ".gitlab/suparship-preview.yml", yaml: gitlab,
    hint: "Include this file from .gitlab-ci.yml. Use a trusted detached merge request pipeline with a build stage. The job installs Bash, curl and jq with apk. Run suparship_deploy or suparship_stop." },
  { name: "Gitea Actions", path: ".gitea/workflows/suparship-preview.yml", yaml: gitea,
    hint: "Use a runner with Bash, curl and jq. Run the default branch workflow manually with the PR number, deploy and the full SHA. Use destroy to clean up early." },
];

export function PreviewCI({ id }: { id: string }) {
  const [index, select] = useState(0);
  const [message, report] = useState("");
  const current = workflows[index]!;
  return <details className="mb-4 rounded-lg border border-gray-200 bg-white p-4 text-sm">
    <summary className="cursor-pointer font-medium">Trigger a project preview from CI</summary>
    <div className="mt-4 space-y-3">
      <div className="flex flex-wrap gap-2">{workflows.map((w,i) =>
        <button key={w.name} className={i===index?"pw-btn pw-main":"pw-btn"} aria-pressed={i===index} onClick={()=>{select(i);report("")}}>{w.name}</button>)}</div>
      <p>Set this CI variable and store a project Developer token as the SUPARSHIP_TOKEN secret. Only expose it to trusted workflows.</p>
      <pre className="overflow-auto bg-slate-50 p-2">SUPARSHIP_PREVIEW_URL={window.location.origin}/api/v2{projectPreviewPath(id)}</pre>
      <p>Publish images tagged with the full head SHA for each selected service first. By default the workflow targets every eligible service.</p>
      <p>These workflows check task status every 3 seconds for up to 10 minutes. A successful task means SuparShip finished the request. Check deployment health here.</p>
      <p>{current.hint}</p>
      <div className="flex flex-wrap items-center gap-3"><code className="break-all">{current.path}</code>
        <button className="pw-btn" onClick={async()=>{try{await navigator.clipboard.writeText(current.yaml);report("Copied")}catch{report("Select the workflow below and copy it manually.")}}}>Copy workflow</button>
        <span role="status">{message}</span>
      </div>
      <pre className="max-h-72 select-all overflow-auto rounded bg-slate-900 p-4 text-xs text-white">{current.yaml}</pre>
    </div>
  </details>
}

type Props = {
  project: NativeProject;
  items: AppEnvironmentSummary[];
  hours: number;
  manage: (operation:()=>Promise<unknown>)=>Promise<void>;
};

type PreviewAction = "Deleting" | "Redeploying" | "Extending";

export function ProjectPreviews({project, items, hours, manage}: Props) {
  const [now, tick] = useState(Date.now);
  useEffect(()=>{tick(Date.now());const timer=setInterval(()=>tick(Date.now()),30000);return ()=>clearInterval(timer)},[items]);
  const [deleting,confirm] = useState("");
  const [busy, setBusy] = useState<{name:string; action:PreviewAction}>();
  async function run(name:string, action:PreviewAction, operation:()=>Promise<unknown>) {
    setBusy({name, action});
    try {
      await manage(operation);
    } finally {
      setBusy(undefined);
    }
  }
  if (!items.length) return <div className="rounded-xl border border-dashed p-8 text-center">No preview environments</div>;
  return <div className="space-y-3">{items.map(env=>{
    const name=env.envName;
    const lease=env.preview?.lease;
    const remaining=lease?Math.ceil((Date.parse(lease.expiresAt)-now)/60000):0;
    const members=lease?.services ?? [];
    return <article key={name} className="space-y-3 rounded-xl border border-slate-200 bg-white p-4 text-sm">
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="font-semibold">{name}</h3>
        <span>{env.status.phase}</span>
        {lease && <span className={remaining<=60?"font-medium text-amber-800":"text-slate-600"}>
          {remaining>0 ? Math.floor(remaining/60)+"h "+remaining%60+"m left":"Awaiting cleanup"} · {lease.owner}
        </span>}
        {busy?.name === name && <div className="ml-auto"><PreviewProgress {...busy} /></div>}
        {project.canDevelop && <div className={busy?.name === name ? "hidden" : "ml-auto flex flex-wrap gap-2"}>
          {lease && remaining>0 && env.preview?.baseEnv && <details>
            <summary className="pw-btn cursor-pointer">Redeploy</summary>
            <form className="mt-2 max-w-lg space-y-3 rounded border p-3" onSubmit={e=>{
              e.preventDefault();
              const form=e.currentTarget;
              void run(name,"Redeploying",()=>createProjectPreview(project.id,{
                name, baseEnv:env.preview?.baseEnv,
                overrides:project.canManage?readOverrides(form,members):undefined,
              }));
            }}>
              <p>Redeploy {name} from {env.preview.baseEnv} with its current services, image selection, storage and expiry.</p>
              {project.canManage && <PreviewExceptions key={JSON.stringify(lease.overrides)} services={members} saved={lease.overrides}/>}
              <button className="pw-btn pw-main">Redeploy preview</button>
            </form>
          </details>}
          {lease && remaining>0 && <details>
            <summary className="pw-btn cursor-pointer">Extend lease</summary>
            <form className="mt-2 flex flex-wrap items-end gap-2" onSubmit={e=>{
              e.preventDefault();
              const duration=new FormData(e.currentTarget).get("hours")+"h";
              void run(name,"Extending",()=>extendProjectPreview(project.id,name,duration));
            }}>
              <label>Hours to add<input className="ml-2 w-20 rounded border p-1" name="hours" type="number" min="1" required defaultValue={hours}/></label>
              <button className="pw-btn pw-main">Extend all services</button>
            </form>
          </details>}
          {deleting===name ? <div className="flex items-center gap-2">Delete the entire preview?
            <button className="pw-btn text-red-700" onClick={()=>{confirm("");void run(name,"Deleting",async()=>{
              await deleteProjectPreview(project.id,name);
              toast.success("Preview deleted", {description:name});
            })}}>Yes</button>
            <button className="pw-btn" onClick={()=>confirm("")}>No</button>
          </div> : <button title="Delete preview" className="pw-btn" onClick={()=>confirm(name)}>Delete</button>}
        </div>}
      </div>
      <p className="break-all text-xs text-slate-600">{env.namespace} · {lease?"Shared expiry "+new Date(lease.expiresAt).toLocaleString():"No automatic expiry"}</p>
      {lease?.timeline && <PreviewTimeline key={lease.timeline.requestedAt} timeline={lease.timeline} />}
      {members.map(member=>{
        const state=env.status.components?.find(c=>c.component===member);
        const service=project.services.find(s=>(s.sourceComponent||s.name)===member) ?? (project.services.length===1?project.services[0]:undefined);
        return <div key={member} className="flex flex-wrap items-center gap-3 border-t border-slate-100 pt-2">
          <strong>{member}</strong>
          <span>{state?state.phase+" · "+state.available+"/"+state.replicas+" ready":members.length===1?env.status.phase:"Waiting for status"}</span>
          {state?.tag && <code>{state.tag}</code>}
          {service && <Link className="ml-auto text-blue-700" to={nativeServicePath(project,service)+"?tab=logs&env="+encodeURIComponent(name)}>View logs</Link>}
          {lease?.storage?.[member]?.map(m=><div className="w-full break-all text-xs text-slate-600" key={m.name}>
            {m.name} · {storageModes[m.mode]} · {m.claim ?? m.storageClass} {m.size} → <code>{m.mountPath}</code>
          </div>)}
        </div>
      })}
      {env.urls?.filter(url=>/^https?:\/\//i.test(url)).map(url=><a key={url} className="block break-all text-blue-700" target="_blank" rel="noopener noreferrer" href={url}>{url}</a>)}
    </article>
  })}</div>
}
