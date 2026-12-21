import "./TemplatesWorkspace.css";
import "./WorkspaceShell.css";
import { WorkspacePreviewContext } from "./WorkspacePreview";
import "./SettingsWorkspace.css";
import { AssistantProvider, AssistantWidget } from "./Assistant";
import { useAuth } from "../lib/AuthContext";
import { SettingsNavigation } from "./SettingsDirectory";
import { useState } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { ReadFreshness } from "./ReadFreshness";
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
  const [preview, setPreview] = useState(() => {
    try {
      const choice = sessionStorage.getItem("workspace-preview");
      return choice === null ? window.location.hostname === "suparship.localhost" : choice === "on";
    } catch {
      return false;
    }
  });
  const [nav, setNav] = useState(false);
  return (
    <NativeProjectsProvider key={user?.username}>
      <AssistantProvider key={user?.username}>
        <WorkspacePreviewContext.Provider value={preview}>
          <div
            className="flex relative h-dvh flex-col"
            data-workspace-preview={preview || undefined}
          >
            <Header
              preview={preview}
              togglePreview={() => {
                try {
                  sessionStorage.setItem(
                    "workspace-preview",
                    preview ? "off" : "on",
                  );
                } catch {
                  // Storage may be disabled. Keep the switch usable in memory.
                }
                setNav(false);
                setPreview(!preview);
              }}
              toggleNav={assistant || preview ? () => setNav(!nav) : undefined}
            />
            <AssistantWidget />
            <div className="flex flex-1 overflow-hidden workspace-body">
              {(assistant || preview) && nav && (
                <button
                  aria-label="Dismiss navigation"
                  className="fixed inset-0 top-14 z-40 bg-black/20 md:hidden"
                  onClick={() => setNav(false)}
                />
              )}
              <div
                data-navigation={preview || undefined}
                className={
                  assistant || preview
                    ? nav
                      ? "absolute inset-y-0 top-14 left-0 z-50 flex md:static"
                      : "hidden md:flex"
                    : "flex"
                }
                onClick={() => setNav(false)}
              >
                <Sidebar preview={preview} />
              </div>
              <main
                data-templates={
                  (preview && pathname.startsWith("/templates")) || undefined
                }
                data-settings={
                  preview && settings && user?.role === "org_admin"
                    ? pathname.split("/").pop()
                    : undefined
                }
                className={
                  assistant
                    ? "flex min-w-0 flex-1 flex-col overflow-hidden"
                    : preview
                      ? "min-w-0 flex-1 overflow-auto bg-slate-50 p-4 text-slate-900 sm:p-7 lg:p-10"
                      : "flex-1 overflow-y-auto p-6"
                }
              >
                {!preview && <ReadFreshness />}
                {preview && user?.role === "org_admin" && (
                  <SettingsNavigation />
                )}
                <Outlet context={preview && user?.role === "org_admin"} />
              </main>
            </div>
          </div>
        </WorkspacePreviewContext.Provider>
      </AssistantProvider>
    </NativeProjectsProvider>
  );
}
