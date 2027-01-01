import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { fetchProjectRBAC } from "../lib/settings";
import type { RoleBinding } from "../types";
import { ProjectTokensSection } from "./ProjectTokensSection";

function Bindings({ project }: { project: string }) {
  const [rows, setRows] = useState<RoleBinding[]>();
  const [failed, fail] = useState(false);
  useEffect(() => {
    let active = true;
    fetchProjectRBAC(project)
      .then((r) => {
        if (active) setRows(r.roleBindings ?? []);
      })
      .catch(() => {
        if (active) fail(true);
      });
    return () => {
      active = false;
    };
  }, [project]);
  if (failed) return <p role="alert">Unable to load project access.</p>;
  if (!rows) return <p>Loading access…</p>;
  if (!rows.length) return <p>No role bindings reported.</p>;
  return (
    <table className="my-4 w-full text-left text-sm">
      <thead>
        <tr>
          <th>Team or group</th>
          <th>Scope</th>
          <th>Role</th>
        </tr>
      </thead>
      <tbody>
        {rows.map((r) => (
          <tr
            className="border-t border-slate-100"
            key={JSON.stringify([r.project, r.team, r.group, r.role])}
          >
            <td className="py-3">{r.team || r.group}</td>
            <td>{r.project === "*" ? "Organization" : r.project}</td>
            <td>{r.role}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function ProjectAccess({
  project,
  admin,
}: {
  project: string;
  admin: boolean;
}) {
  const [access, showAccess] = useState(false);
  const [tokens, showTokens] = useState(false);
  return (
    <>
      <details
        className="pw-panel mb-4 p-5"
        onToggle={(e) => showAccess(e.currentTarget.open)}
      >
        <summary className="font-semibold">
          Access<small>Teams, groups and roles shared across {project}</small>
        </summary>
        {access && <Bindings project={project} />}
        {admin && (
          <Link className="pw-link mt-4" to="/settings/org?tab=bindings">
            Manage role bindings →
          </Link>
        )}
      </details>
      <details
        className="pw-panel mb-4 p-5"
        onToggle={(e) => showTokens(e.currentTarget.open)}
      >
        <summary className="font-semibold">
          API tokens
          <small>
            Automation access applies to all projects backed by {project}
          </small>
        </summary>
        {tokens && (
          <div className="mt-4">
            <ProjectTokensSection projectName={project} />
          </div>
        )}
      </details>
    </>
  );
}
