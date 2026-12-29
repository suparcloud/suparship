import { Unavailable } from "../components/Unavailable";
import { Navigate, useLocation, useParams } from "react-router-dom";
import {
  nativeProjectPath,
  nativeServicePath,
  useNativeProjects,
} from "../lib/nativeProjects";
import { CatalogProblem, NativeProjectDetail } from "./NativeProjects";

export function ProjectDetail() {
  const { project, app, stack } = useParams();
  const { search, state, hash } = useLocation();
  const catalog = useNativeProjects();
  if (catalog.mode === "loading") return <p>Loading project…</p>;
  if (catalog.mode === "error")
    return (
      <CatalogProblem message={catalog.message} refresh={catalog.refresh} />
    );
  if (stack) return <Unavailable message="This link doesn’t identify a unique accessible project. Choose a project to continue." />;
  const current = catalog.projects.find((p) => p.id === project);
  if (current && !app) return <NativeProjectDetail project={current} />;
  // Old project names can cover several apps. Never choose an arbitrary one.
  const matches = catalog.projects.filter(
    (p) => p.sourceProject === project && (!app || p.sourceApp === app),
  );
  if (matches.length !== 1) return <Unavailable message="This link doesn’t identify a unique accessible project. Choose a project to continue." />;
  const owner = matches[0]!;
  const params = new URLSearchParams(search);
  const component = params.get("component");
  const service =
    component &&
    owner.services.find(
      (s) => s.sourceComponent === component || s.name === component,
    );
  params.delete("component");
  const tab = params.get("tab");
  if (!service && (tab === "compare" || tab === "reviews")) {
    params.set("tab", "deployments");
    params.set("action", tab);
  }
  if (state?.serviceDraft || state?.assistantDraft) params.set("tab", "add");
  const path = service
    ? nativeServicePath(owner, service)
    : nativeProjectPath(owner);
  return (
    <Navigate
      replace
      to={{ pathname: path, search: params.toString(), hash }}
      state={state}
    />
  );
}
