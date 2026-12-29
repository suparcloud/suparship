import type { Creation } from "./ServiceWizard";
import { useSearchParams } from "react-router-dom";
import type { AppDetail } from "../types";
import { ComponentsTable } from "../pages/AppDetail";
import { ComponentDraftWorkspace } from "./ComponentDraftWorkspace";

export function WorkspaceAddService({
  app,
  projectName,
  environment,
  onSaved,
  creation,
}: {
  app: AppDetail;
  projectName: string;
  creation?: Creation;
  environment?: string;
  onSaved: () => Promise<void>;
}) {
  const [, change] = useSearchParams();
  const stable = app.environments.filter((e) => e.envType !== "preview");
  const current =
    stable.find((e) => e.envName === environment) ?? stable[0] ?? null;
  function open(action: string) {
    change({ tab: "deployments", action, environment: current?.envName ?? "" });
  }
  return (
    <ComponentDraftWorkspace data={app} onSaved={onSaved}>
      <ComponentsTable
        projectName={projectName}
        manageServices
        creation={creation}
        data={app}
        components={app.components ?? []}
        currentEnv={current}
        project={app.project}
        onSaved={onSaved}
        onUpgrade={() => open("deployments")}
        onCompare={() => open("compare")}
      />
    </ComponentDraftWorkspace>
  );
}
