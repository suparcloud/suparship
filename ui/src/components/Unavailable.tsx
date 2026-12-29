import { Link } from "react-router-dom";

export function Unavailable({ message = "This page is unavailable. Check the link or choose a project." }: { message?: string }) {
  return <section className="space-y-3 rounded-xl border border-slate-200 bg-white p-6">
    <p role="alert">{message}</p>
    <Link className="inline-block text-blue-700 underline" to="/">Back to projects</Link>
  </section>;
}
