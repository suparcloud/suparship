import { useContext } from "react";
import { useLocation } from "react-router-dom";
import { WorkspacePreviewContext } from "./WorkspacePreview";

// Explicit app deep links still render Classic during migration.
export function useWorkspaceView() {
  const preview = useContext(WorkspacePreviewContext);
  const { pathname } = useLocation();
  return preview && !/^\/projects\/[^/]+\/(apps|stacks)\//.test(pathname);
}

export function WorkspaceCopy({ workspace, classic }: { workspace: string; classic: string }) {
  return useWorkspaceView() ? workspace : classic;
}
