import {
  Settings,
  LayoutGrid,
  Boxes,
  Bot,
  GitBranch,
  Layers,
  Rocket,
  ListChecks,
  GitFork,
} from "lucide-react";
import { useEffect, useState } from "react";
import { fetchOrg } from "../lib/settings";
import { directoryPath } from "./SettingsDirectory";
import { NavLink, useLocation } from "react-router-dom";

import { useAuth } from "../lib/AuthContext";
import { nativeProjectPath, useNativeProjects } from "../lib/nativeProjects";

const mainNav = [
  { to: "/", label: "Dashboard", icon: LayoutGrid },
  { to: "/assistant", label: "Assistant", icon: Bot },
  { to: "/templates", label: "Templates", icon: Boxes },
  { to: "/previews", label: "Previews", icon: GitBranch },
];

const settingsNav = [
  { to: "/settings/org", label: "Organization" },
  { to: "/settings/teams", label: "Teams" },
  { to: "/settings/clusters", label: "Clusters" },
  { to: "/settings/gitops", label: "GitOps" },
  { to: "/settings/registry", label: "Registry" },
  { to: "/settings/platform", label: "Platform" },
  { to: "/settings/auth", label: "Auth" },
];

function navLinkClass({ isActive }: { isActive: boolean }) {
  return `rounded-md px-3 py-2 text-sm font-medium transition-colors ${
    isActive
      ? "bg-gray-100 text-gray-900"
      : "text-gray-600 hover:bg-gray-50 hover:text-gray-900"
  }`;
}

const workspaceNav = [
  { to: "/", label: "Projects", icon: LayoutGrid },
  { to: "/deployments", label: "Deployments", icon: Rocket },
  { to: "/approvals", label: "Approvals", icon: ListChecks },
  ...mainNav.slice(2),
];
function OrganizationBadge({ admin }: { admin: boolean }) {
  const [name, setName] = useState("");
  useEffect(() => {
    if (!admin) return;
    let active = true;
    const saved = (event: Event) => {
      active = false;
      setName((event as CustomEvent<string>).detail);
    };
    window.addEventListener("org-profile-saved", saved);
    fetchOrg()
      .then((org) => {
        if (active) setName(org.displayName || org.name);
      })
      .catch(() => {});
    return () => {
      active = false;
      window.removeEventListener("org-profile-saved", saved);
    };
  }, [admin]);
  return (
    <div className="ws-org">
      <Boxes size={17} />
      <span>{name || "Workspace"}</span>
    </div>
  );
}

export function Sidebar({ preview }: { preview: boolean }) {
  const location = useLocation();
  const style = ({ isActive }: { isActive: boolean }) =>
    preview
      ? "flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium " +
        (isActive
          ? "bg-blue-50 text-blue-700"
          : "text-slate-600 hover:bg-slate-50")
      : navLinkClass({ isActive });
  const { user } = useAuth();
  const catalog = useNativeProjects();
  // Org-level Settings are an org_admin/platform area; the read APIs behind
  // them are org_admin-gated, so hide the section for non-admins (they'd only
  // hit 403s). Developers use environments/profiles via the app flows.
  const isOrgAdmin = user?.role === "org_admin";

  return (
    <aside className="flex w-56 flex-col overflow-y-auto border-r border-gray-200 bg-white py-4">
      {preview && (
        <>
          <NavLink to="/" aria-label="Suparship home">
            <img className="ws-logo" src="/logo.png" alt="Suparship" />
          </NavLink>
          <OrganizationBadge admin={isOrgAdmin} />
        </>
      )}
      <nav className="flex flex-1 flex-col gap-1 px-3">
        {(preview ? workspaceNav : mainNav).map((item) => (
          <NavLink
            key={item.to}
            to={item.to}
            end={item.to === "/"}
            className={style}
          >
            {preview && <item.icon size={17} />}
            {item.label}
          </NavLink>
        ))}

        {isOrgAdmin && preview && (
          <>
            <div className="mt-5 px-3 text-xs font-semibold uppercase tracking-wider text-slate-500">
              Platform
            </div>
            <NavLink
              to={directoryPath}
              className={style({
                isActive:
                  location.pathname.startsWith("/settings/") &&
                  location.pathname !== "/settings/gitops",
              })}
            >
              <Settings size={17} />
              Organization
            </NavLink>
            <NavLink to="/settings/gitops?view=commits" className={style}>
              <GitFork size={17} />
              GitOps
            </NavLink>
          </>
        )}
        {catalog.mode === "native" && catalog.projects.length > 0 && (
          <>
            <div className="mb-1 mt-5 px-3 text-xs font-semibold uppercase tracking-wider text-gray-400">
              Projects
            </div>
            {catalog.projects.map((project, index) => (
              <NavLink
                key={project.id}
                to={nativeProjectPath(project)}
                className={style}
              >
                {preview && (
                  <Layers
                    size={16}
                    className={"ws-project ws-tone-" + (index % 3)}
                  />
                )}
                <div
                  className={preview ? "min-w-0 truncate" : undefined}
                  title={
                    preview ? project.displayName || project.name : undefined
                  }
                >
                  {project.displayName || project.name}
                  {catalog.projects.filter((item) =>
                    preview
                      ? (item.displayName || item.name) ===
                        (project.displayName || project.name)
                      : item.name === project.name,
                  ).length > 1 &&
                    (project.sourceProject || preview) && (
                      <span className="block truncate text-xs font-normal text-gray-500">
                        {preview &&
                        project.displayName &&
                        project.displayName !== project.name
                          ? project.name
                          : project.sourceProject}
                      </span>
                    )}
                </div>
              </NavLink>
            ))}
          </>
        )}

        {isOrgAdmin && !preview && (
          <>
            <div className="mb-1 mt-5 px-3 text-xs font-semibold uppercase tracking-wider text-gray-400">
              Settings
            </div>
            {settingsNav.map((item) => (
              <NavLink key={item.to} to={item.to} className={style}>
                {item.label}
              </NavLink>
            ))}
          </>
        )}
        {preview && (
          <NavLink
            className={style}
            style={{ marginTop: "auto" }}
            to="/assistant"
          >
            <Bot size={17} />
            Assistant
          </NavLink>
        )}
      </nav>
      {preview && user && (
        <div className="ws-account">
          <span>{user.username.slice(0, 2).toUpperCase()}</span>
          <div className="min-w-0">
            <strong className="block truncate">{user.username}</strong>
            <span>
              {isOrgAdmin ? "Organization admin" : user.role.replace(/_/g, " ")}
            </span>
          </div>
        </div>
      )}
    </aside>
  );
}
