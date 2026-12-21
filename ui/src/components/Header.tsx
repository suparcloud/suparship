import { ReadFreshness } from "./ReadFreshness";
import { Layers, ChevronRight, Menu } from "lucide-react";
import { useNativeProjects, nativeProjectPath } from "../lib/nativeProjects";
import { Link, useLocation, useNavigate } from "react-router-dom";

import { useAuth } from "../lib/AuthContext";

export function Header({
  toggleNav,
  preview,
  togglePreview,
}: {
  toggleNav?: () => void;
  preview: boolean;
  togglePreview: () => void;
}) {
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
        {preview ? (
          <Breadcrumbs />
        ) : (
          <>
            <img src="/logo-icon.png" alt="" className="h-6 w-6" />
            <span className="hidden text-lg font-semibold tracking-tight min-[370px]:inline">
              supar<span className="text-cyan-500">ship</span>
            </span>
          </>
        )}
      </div>
      {user && (
        <div className="flex items-center gap-3">
          {preview && <ReadFreshness compact />}
          <button
            type="button"
            aria-pressed={preview}
            onClick={togglePreview}
            className="rounded-full bg-blue-50 px-3 py-1.5 text-xs font-medium text-blue-700 hover:bg-blue-100"
          >
            {preview ? "Classic UI" : "Try new UI"}
          </button>
          {!preview && (
            <span className="hidden truncate text-sm text-gray-500 sm:block">
              {user.username}
            </span>
          )}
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
  const service = project?.services.find((s) => s.id === child);
  const titles: Record<string, string> = {
    "legacy-projects": "Legacy projects",
    assistant: "Assistant",
    templates: "Templates",
    settings: pathname === "/settings/gitops" && new URLSearchParams(search).get("view")==="commits" ? "GitOps" : "Organization settings",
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
    <nav className="ws-crumbs" aria-label="Breadcrumb">
      <Layers size={17} />
      {detail ? (
        <>
          <Link to={parent}>{title}</Link>
          <ChevronRight size={14} />
          {service && project ? (
            <>
              <Link to={nativeProjectPath(project)}>{detail}</Link>
              <ChevronRight size={14} />
              <span>{service.name}</span>
            </>
          ) : (
            <span>{detail}</span>
          )}
        </>
      ) : (
        <span>{title}</span>
      )}
    </nav>
  );
}
