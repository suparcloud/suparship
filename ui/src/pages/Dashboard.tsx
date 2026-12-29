import { useNativeProjects } from "../lib/nativeProjects";
import { CatalogProblem } from "./NativeProjects";
import { ProjectsWorkspace } from "./ProjectWorkspace";

export function Dashboard() {
  const catalog = useNativeProjects();
  if (catalog.mode === "loading") return <p>Loading projects…</p>;
  if (catalog.mode === "native")
    return <ProjectsWorkspace projects={catalog.projects} />;
  return <CatalogProblem message={catalog.message} refresh={catalog.refresh} />;
}
