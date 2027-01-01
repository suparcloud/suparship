import { useEffect, useState } from "react";

export function PreviewProgress({ action, name }: {
  action: "Creating" | "Deleting" | "Redeploying" | "Extending";
  name: string;
}) {
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    const start = Date.now();
    const timer = setInterval(() => setSeconds(Math.floor((Date.now() - start) / 1000)), 1000);
    return () => clearInterval(timer);
  }, []);

  return (
    <div className="flex items-center gap-2 rounded-lg bg-blue-50 px-3 py-2 text-sm font-medium text-blue-800">
      <span aria-hidden="true" className="h-4 w-4 shrink-0 rounded-full border-2 border-blue-200 border-t-blue-700 motion-safe:animate-spin" />
      <span role="status" className="break-all">{action} preview {name}…</span>
      <span aria-hidden="true" className="ml-auto text-xs tabular-nums">{seconds}s</span>
    </div>
  );
}
