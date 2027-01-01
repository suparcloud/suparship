import { ProjectWorkspace } from "./ProjectWorkspace";
import { ServiceWorkspace } from "./ServiceWorkspace";
import { Unavailable } from "../components/Unavailable";
import { Link, Navigate, useLocation, useParams } from "react-router-dom";
import {
  nativeProjectPath,
  nativeServicePath,
  useNativeProjects,
  type NativeProject,
} from "../lib/nativeProjects";

export function CatalogProblem({
  message,
  refresh,
}: {
  message: string;
  refresh: () => void;
}) {
  return (
    <section
      role="alert"
      className="space-y-3 rounded-xl border border-red-200 bg-red-50 p-4"
    >
      <h1 className="text-base font-semibold text-red-800">
        Could not load projects
      </h1>
      <p className="text-sm text-red-700">{message}</p>
      <button
        onClick={refresh}
        className="rounded-md border border-red-300 px-3 py-1.5 text-sm font-medium text-red-800"
      >
        Retry
      </button>
    </section>
  );
}

export function NativeProjectDetail({ project }: { project: NativeProject }) {
  if (project.sourceProject && !project.sourceApp && !project.services.length) {
    const path = "/projects/" + encodeURIComponent(project.sourceProject);
    return (
      <section className="space-y-4 rounded-xl border border-gray-200 bg-white p-6">
        <Link className="text-sm text-blue-700" to="/">
          Back to projects
        </Link>
        <h1 className="text-2xl font-semibold">
          {project.displayName || project.name}
        </h1>
        <p className="text-sm text-gray-600">
          This project has no services yet.
        </p>
        {project.canManage && <div className="flex flex-wrap gap-3">
          <Link
            className="rounded-lg bg-blue-600 px-4 py-2 text-sm font-semibold text-white"
            to={path + "/services/new?workspace=1"}
          >
            Add first service
          </Link>
          <Link
            className="rounded-lg border px-4 py-2 text-sm font-medium"
            to={path + "/settings"}
          >
            Project settings
          </Link>
        </div>}
      </section>
    );
  }
  return <ProjectWorkspace key={project.id} project={project} />;
}

export function NativeServiceRoute() {
  const catalog = useNativeProjects();
  const { search, hash } = useLocation();
  const { project, service } = useParams<{
    project: string;
    service: string;
  }>();
  if (catalog.mode === "loading")
    return <p className="text-sm text-gray-500">Loading service…</p>;
  if (catalog.mode === "error")
    return (
      <CatalogProblem message={catalog.message} refresh={catalog.refresh} />
    );
  const nativeProject = catalog.projects.find((item) => item.id === project);
  if (!nativeProject) {
    const matches = catalog.projects
      .filter((item) => item.sourceProject === project)
      .flatMap((owner) =>
        owner.services
          .filter(
            (s) =>
              s.name === service ||
              s.id === service ||
              s.sourceComponent === service,
          )
          .map((s) => nativeServicePath(owner, s)),
      );
    if (matches.length === 1)
      return <Navigate replace to={{ pathname: matches[0], search, hash }} />;
    return <Unavailable message="This link doesn’t identify a unique accessible project. Choose a project to continue." />;
  }
  const nativeService =
    nativeProject.services.find((item) => item.id === service) ??
    nativeProject.services.find((item) => item.name === service);
  if (!nativeService)
    return (
      <div className="space-y-3">
        <Link
          to={nativeProjectPath(nativeProject)}
          className="text-sm text-blue-700"
        >
          Back to project
        </Link>
        <p role="alert" className="text-sm text-red-700">
          Service not found.
        </p>
      </div>
    );
  return (
    <ServiceWorkspace
      key={nativeProject.id + nativeService.id}
      project={nativeProject}
      service={nativeService}
    />
  );
}
