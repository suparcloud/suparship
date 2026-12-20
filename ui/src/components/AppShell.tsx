import { AssistantProvider, AssistantWidget } from "./Assistant";
import { useAuth } from "../lib/AuthContext";
import { useState } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { ReadFreshness } from "./ReadFreshness";
import { Header } from "./Header";
import { Sidebar } from "./Sidebar";
import { NativeProjectsProvider } from "../lib/nativeProjects";

export function AppShell() {
  const { user } = useAuth();
  const assistant = useLocation().pathname === "/assistant";
  const [nav, setNav] = useState(false);
  return (
    <NativeProjectsProvider key={user?.username}>
    <AssistantProvider key={user?.username}>
      <div className="flex h-dvh flex-col">
        <Header toggleNav={assistant ? () => setNav(!nav) : undefined} />
        <AssistantWidget />
        <div className="flex flex-1 overflow-hidden">
          {assistant && nav && (
            <button
              aria-label="Dismiss navigation"
              className="fixed inset-0 top-14 z-40 bg-black/20 md:hidden"
              onClick={() => setNav(false)}
            />
          )}
          <div
            className={
              assistant
                ? nav
                  ? "absolute inset-y-0 top-14 left-0 z-50 flex md:static"
                  : "hidden md:flex"
                : "flex"
            }
            onClick={() => setNav(false)}
          >
            <Sidebar />
          </div>
          <main
            className={
              assistant
                ? "flex min-w-0 flex-1 flex-col overflow-hidden"
                : "flex-1 overflow-y-auto p-6"
            }
          >
            <ReadFreshness />
            <Outlet />
          </main>
        </div>
      </div>
    </AssistantProvider>
    </NativeProjectsProvider>
  );
}
