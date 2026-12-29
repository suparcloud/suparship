import { ReadFreshness } from "./ReadFreshness";
import { useRef, useState } from "react";
import { Check, Search, ChevronDown, Layers, ChevronRight, Menu } from "lucide-react";
import { type NativeProject, useNativeProjects, nativeProjectPath } from "../lib/nativeProjects";
import { Link, useLocation, useNavigate } from "react-router-dom";

import { useAuth } from "../lib/AuthContext";

export function Header({ toggleNav }: { toggleNav?: () => void }) {
  const { user, logout } = useAuth();
  const navigate = useNavigate();

  const handleLogout = async () => {
    await logout();
    navigate("/login");
  };

  return (
    <header className="flex h-14 shrink-0 items-center justify-between border-b border-gray-200 bg-white px-3 sm:px-6">
      <div className="flex min-w-0 items-center gap-2">
        {toggleNav && (
          <button
            className="md:hidden"
            aria-label="Toggle navigation"
            onClick={toggleNav}
          >
            <Menu size={20} />
          </button>
        )}
        <Breadcrumbs />
      </div>
      {user && (
        <div className="flex items-center gap-3">
          <ReadFreshness compact />
          <button
            onClick={handleLogout}
            className="rounded-md px-3 py-1.5 text-sm text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900"
          >
            Sign out
          </button>
        </div>
      )}
    </header>
  );
}

function Breadcrumbs() {
  const catalog = useNativeProjects();
  const { pathname, search } = useLocation();
  const [, section, id, , child] = pathname.split("/");
  const project =
    section === "projects" && catalog.mode === "native"
      ? catalog.projects.find((p) => p.id === id)
      : undefined;
  const service = project?.services.find((s) => s.id === child || s.name === child);
  const params = new URLSearchParams(search);
  const selected = params.get("env") ?? params.get("environment");
  const titles: Record<string, string> = {
    assistant: "Assistant",
    templates: "Templates",
    settings:
      pathname === "/settings/gitops" &&
      new URLSearchParams(search).get("view") === "commits"
        ? "GitOps"
        : "Organization settings",
    previews: "Previews",
    approvals: "Approvals",
    deployments: "Deployments",
  };
  const title = titles[section ?? ""] || "Projects";
  const parent = section === "templates" ? "/templates" : "/";
  const detail =
    section === "templates" && id
      ? id === "import"
        ? "New template"
        : id === "sources"
          ? "External sources"
          : id
      : project?.displayName || project?.name;
  return (
    <nav className="ws-crumbs relative" aria-label="Breadcrumb">
      <Layers size={17} />
      {section === "previews" ? (
        <><Link to="/deployments">Deployments</Link><ChevronRight size={14} /><span>Previews</span></>
      ) : detail ? (
        <>
          <Link to={parent}>{title}</Link>
          <ChevronRight size={14} />
          {service && project ? <Link className="ws-current-project" to={nativeProjectPath(project) + (selected ? "?environment=" + encodeURIComponent(selected) : "")}>{detail}</Link> : <span>{detail}</span>}
          {project && catalog.mode === "native" && catalog.projects.length > 1 && (
            <ProjectSwitcher key={pathname} current={project} projects={catalog.projects} />
          )}
          {service && (
            <>
              <ChevronRight className="ws-service-divider shrink-0" size={14} />
              <span>{service.name}</span>
            </>
          )}
        </>
      ) : (
        <span>{title}</span>
      )}
    </nav>
  );
}

function ProjectSwitcher({ current, projects }: { current: NativeProject; projects: NativeProject[] }) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const trigger = useRef<HTMLButtonElement>(null);
  const results = projects.filter(p =>
    [p.name, p.displayName, p.sourceProject].some(value => value?.toLowerCase().includes(query.trim().toLowerCase()))
  );
  return (
    <div className="project-switcher -ml-2" onBlur={event => {
      if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
    }} onKeyDown={event => {
      if (event.key === "Escape") {
        setOpen(false);
        trigger.current?.focus();
      }
    }}>
      <button ref={trigger} aria-label="Switch project" aria-expanded={open}
        className="rounded-md p-1 hover:bg-slate-100 aria-expanded:bg-blue-50 aria-expanded:text-blue-700"
        onClick={() => { setQuery(""); setOpen(!open); }}>
        <ChevronDown size={16} />
      </button>
      {open && (
        <div className="fixed inset-x-3 top-13 z-50 rounded-xl border border-slate-200 bg-white p-2 shadow-lg sm:absolute sm:inset-x-auto sm:top-full sm:left-24 sm:mt-2 sm:w-72">
          <label className="flex items-center gap-2 border-b border-slate-100 px-2 pb-2">
            <Search size={16} />
            <input autoFocus type="search" placeholder="Find a project" aria-label="Find a project"
              className="min-w-0 flex-1 py-1 text-slate-900 outline-none"
              value={query} onChange={e => setQuery(e.target.value)} />
          </label>
          <div className="mt-1 max-h-[50vh] overflow-auto">
            {results.map(p => (
              <Link key={p.id} to={nativeProjectPath(p)} onClick={() => setOpen(false)}
                aria-current={p.id === current.id ? "page" : undefined}
                className="flex items-center gap-2 rounded-lg px-3 py-2 text-slate-700 hover:bg-slate-50 aria-[current=page]:bg-blue-50 aria-[current=page]:text-blue-700">
                <Layers size={15} />
                <span className="flex-1">{p.displayName || p.name}
                  <small className="block truncate font-normal text-slate-500">{[p.sourceProject, p.name].filter(Boolean).join(" / ")}</small>
                </span>
                {p.id === current.id && <Check size={15} />}
              </Link>
            ))}
            {!results.length && <p className="p-3">No matching projects</p>}
          </div>
        </div>
      )}
    </div>
  );
}
