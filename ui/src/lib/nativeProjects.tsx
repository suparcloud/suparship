import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { ApiError, readV2 } from "./api";

export interface NativeService {
  previewEnabled?: boolean;
  id: string;
  name: string;
  kind: string;
  stateful?: boolean;
  enabled?: boolean;
  sourceComponent?: string;
}

export interface NativeProject {
  canManage: boolean;
  canDevelop: boolean;
  id: string;
  name: string;
  displayName?: string;
  sourceProject?: string;
  sourceApp?: string;
  services: NativeService[];
}

type CatalogState =
  | { mode: "loading" }
  | { mode: "error"; message: string }
  | { mode: "native"; projects: NativeProject[] };

type CatalogContextValue = CatalogState & { refresh: () => void };
const CatalogContext = createContext<CatalogContextValue>({mode:"loading", refresh: () => {}});

export function NativeProjectsProvider({children}: {children: ReactNode}) {
  const [catalog, setCatalog] = useState<CatalogState>({mode:"loading"});
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => {
    setCatalog({mode:"loading"});
    setRevision(value => value + 1);
  }, []);

  useEffect(() => {
    let current = true;
    setCatalog({mode:"loading"});
    readV2<{projects: NativeProject[]}>("/projects").then(result => {
      if (!current) return;
      if (!Array.isArray(result.projects) || !result.projects.every(project => project.id && project.name && Array.isArray(project.services))) {
        setCatalog({mode:"error",message:"The native project catalog returned an invalid response."});
        return;
      }
      setCatalog({mode:"native",projects:result.projects});
    }).catch(error => {
      if (!current) return;
      if (error instanceof ApiError && error.status === 404) {
        setCatalog({mode:"error",message:"The project catalog requires the v2 API."});
      } else {
        setCatalog({mode:"error",message:error instanceof Error ? error.message : "Could not load projects."});
      }
    });
    return () => {current = false;};
  }, [revision]);
  return <CatalogContext.Provider value={{...catalog,refresh}}>{children}</CatalogContext.Provider>;
}

export function useNativeProjects() {
  return useContext(CatalogContext);
}

export function nativeProjectPath(project: NativeProject) {
  return `/projects/${encodeURIComponent(project.id)}`;
}

export function nativeServicePath(project: NativeProject, service: NativeService) {
  return `${nativeProjectPath(project)}/services/${encodeURIComponent(service.id)}`;
}

export function legacyAppPath(project: NativeProject) {
  if (!project.sourceProject || !project.sourceApp) return undefined;
  return `/projects/${encodeURIComponent(project.sourceProject)}/apps/${encodeURIComponent(project.sourceApp)}`;
}
