import { NavLink } from "react-router-dom";

export function DeploymentViews() {
  return (
    <nav aria-label="Deployment views" className="flex w-fit rounded-lg border border-slate-200 bg-white p-1 text-sm font-medium text-slate-600">
      {["Deployments", "Previews"].map(label => (
        <NavLink key={label} to={"/" + label.toLowerCase()}
          className="rounded-md px-4 py-1.5 hover:bg-slate-50 aria-[current=page]:bg-blue-50 aria-[current=page]:text-blue-700">
          {label}
        </NavLink>
      ))}
    </nav>
  );
}
