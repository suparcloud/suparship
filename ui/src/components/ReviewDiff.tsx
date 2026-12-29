import { useMemo, useState } from "react";
import { structuredPatch } from "diff";
import { stringify } from "yaml";

function yaml(value: unknown) {
  return value === undefined ? "" : stringify(value, { sortMapEntries: true, lineWidth: 0 });
}

export function ValuesDiff({ before, after }: {before: unknown; after: unknown}) {
  const [full, setFull] = useState(false);
  const patch = useMemo(() => structuredPatch("saved", "proposed", yaml(before), yaml(after), "", "", {
    context: full ? Infinity : 3, timeout: 300,
  }), [before, after, full]);
  if (!patch) return <div className="grid gap-2 md:grid-cols-2">{[before,after].map((v,i)=><div key={i}>{i ? "Proposed" : "Saved"}<pre className="overflow-auto text-xs">{yaml(v)}</pre></div>)}</div>;
  if (!patch.hunks.length) return <p className="p-3 text-sm text-slate-600">No visible differences. Sensitive fields may be redacted.</p>;
  const lines = patch.hunks.flatMap(h=>h.lines);
  return <div className="min-w-0 overflow-hidden rounded-lg border border-slate-200 bg-white">
    <div className="flex items-center gap-4 border-b bg-slate-50 px-3 py-2 text-xs font-medium">
      <span className="text-emerald-800">+ {lines.filter(l=>l.startsWith("+")).length} added</span>
      <span className="text-rose-800">− {lines.filter(l=>l.startsWith("-")).length} removed</span>
      <button type="button" className="ml-auto text-cyan-800 underline" onClick={()=>setFull(!full)}>{full ? "Changes only" : "Show full YAML"}</button>
    </div>
    <div className="max-h-96 overflow-auto font-mono text-xs leading-6 text-slate-800" tabIndex={0}>
      <div className="min-w-max">{patch.hunks.map(h=>{
        let old=h.oldStart, next=h.newStart;
        return <div key={old} className="border-t border-slate-200 first:border-0">
          {h.lines.map((line,i)=>{
            const add=line[0]==="+", del=line[0]==="-";
            return <div key={i} className={add?"bg-emerald-50 text-emerald-900":del?"bg-rose-50 text-rose-900":""}>
              <span aria-hidden className="inline-block w-12 pr-2 text-right text-slate-500">{add?"":old++}</span>
              <span aria-hidden className="mr-3 inline-block w-12 border-r pr-2 text-right text-slate-500">{del?"":next++}</span>
              <code className="whitespace-pre pr-4">{line}</code>
            </div>;
          })}
        </div>;
      })}</div>
    </div>
  </div>;
}

// Older requests store redacted JSON pairs. Keep the raw comparison visible
// for CLI text and any future response format we don't recognize.
function resources(text: string) {
  if (!/^(Added|Removed|Modified) /.test(text)) return [];
  try {
    return text.trim().split(/\n\n(?=Added |Removed |Modified )/).map(block=>{
      const [name, pair] = block.split("\nBefore:\n");
      const [before, after] = pair!.split("\nProposed:\n");
      return {name:name?.replace("/<nil>/","/"), before: JSON.parse(before!) ?? undefined, after: JSON.parse(after!) ?? undefined};
    });
  } catch { return []; }
}

export function ArgoDiff({desired, live}: {desired?: string; live?: string}) {
  const [cluster,setCluster] = useState(false);
  const text = (cluster ? live : desired) || "Comparison pending.";
  const items = useMemo(()=>resources(text),[text]);
  return <section aria-label="ArgoCD comparison" className="min-w-0 space-y-3 rounded-xl border border-slate-200 bg-white p-4 text-slate-900">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h3 className="font-semibold">ArgoCD diff</h3>
      <div className="flex rounded-lg bg-slate-100 p-1">{["GitOps → proposed","Live → proposed"].map((label,i)=>
        <button type="button" key={label} aria-pressed={cluster===!!i} onClick={()=>setCluster(!!i)} className="rounded-md px-3 py-1.5 text-sm aria-pressed:bg-white aria-pressed:font-medium aria-pressed:text-cyan-800 aria-pressed:shadow-sm">{label}</button>)}</div>
    </div>
    <p className="text-sm text-slate-600">{cluster?"Includes existing drift between the cluster and GitOps.":"Shows what your edit changes in the rendered Kubernetes resources."} Sensitive fields are redacted.</p>
    {items.length ? <><p className="text-xs font-medium text-slate-600">{items.length} {items.length===1?"resource":"resources"} changed</p>
      {items.map(({name,before,after},i)=><details key={text.slice(0,40)+name+i} open={i===0} className="border-t pt-2"><summary className="cursor-pointer break-all py-2 font-mono text-sm">{name}</summary><ValuesDiff before={before} after={after}/></details>)}</>
      : <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-lg bg-slate-50 p-3 text-xs">{text}</pre>}
  </section>;
}
