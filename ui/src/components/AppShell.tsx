import "./TemplatesWorkspace.css";
import "./WorkspaceShell.css";
import "./SettingsWorkspace.css";
import { AssistantProvider, AssistantWidget } from "./Assistant";
import { useAuth } from "../lib/AuthContext";
import { SettingsNavigation } from "./SettingsDirectory";
import { useState } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { Header } from "./Header";
import { Sidebar } from "./Sidebar";
import { NativeProjectsProvider } from "../lib/nativeProjects";

export function AppShell() {
  const { user } = useAuth();
  const { pathname, search } = useLocation();
  const assistant = pathname === "/assistant";
  const settings =
    pathname.startsWith("/settings/") &&
    !(
      pathname === "/settings/org" &&
      new URLSearchParams(search).get("tab") === "overview"
    );
  const [nav, setNav] = useState(false);
  return (
    <NativeProjectsProvider key={user?.username}>
      <AssistantProvider key={user?.username}>
        <div className="flex relative h-dvh flex-col" data-workspace-shell>
          <Header toggleNav={() => setNav(!nav)} />
          <AssistantWidget />
          <div className="flex flex-1 overflow-hidden workspace-body">
            {nav && (
              <button
                aria-label="Dismiss navigation"
                className="fixed inset-0 top-14 z-40 bg-black/20 md:hidden"
                onClick={() => setNav(false)}
              />
            )}
            <div
              data-navigation
              className={
                nav
                  ? "absolute inset-y-0 top-14 left-0 z-50 flex md:static"
                  : "hidden md:flex"
              }
              onClick={() => setNav(false)}
            >
              <Sidebar />
            </div>
            <main
              data-templates={pathname.startsWith("/templates") || undefined}
              data-settings={
                settings && user?.role === "org_admin"
                  ? pathname.split("/").pop()
                  : undefined
              }
              className={
                assistant
                  ? "flex min-w-0 flex-1 flex-col overflow-hidden"
                  : "min-w-0 flex-1 overflow-auto bg-slate-50 p-4 text-slate-900 sm:p-7 lg:p-10"
              }
            >
              {user?.role === "org_admin" && <SettingsNavigation />}
              <Outlet context={user?.role === "org_admin"} />
            </main>
          </div>
        </div>
      </AssistantProvider>
    </NativeProjectsProvider>
  );
}
