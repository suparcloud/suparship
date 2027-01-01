import { ReleaseTargets } from "./ReleaseTargets";
import { AppDetail } from "../pages/AppDetail";
import type { AppDetail as Details, AppEnvironmentSummary } from "../types";

export type ReleaseContext = {
  projectId: string;
  previewsOnly?: boolean;
  previews?: AppEnvironmentSummary[];
  canManage?: boolean;
  previewService?: string;
  previewPolicy?: {defaultHours:number;maxHours:number};
  app: Details;
  environment?: string;
  onChanged: () => void;
};

// Reuse the same candidate checks, confirmation dialogs and promotion tracking
// in both interfaces. Reset dialog state when the deployment target changes.
export function WorkspaceRelease(props: ReleaseContext) {
  if (props.previewsOnly) return <AppDetail release={props} />;
  return (
    <section className="space-y-3 rounded-xl border border-slate-200 bg-white p-4">
      <h3 className="text-sm font-semibold">
        Project delivery · {props.app.displayName || props.app.name}
      </h3>
      <p className="text-xs text-slate-600">
        These actions apply to the project and can affect all its services.
      </p>
      <ReleaseTargets env={props.app.environments.find(e => e.envName === props.environment)} />
      <AppDetail
        key={JSON.stringify([
          props.app.project,
          props.app.name,
          props.environment,
        ])}
        release={props}
      />
    </section>
  );
}
