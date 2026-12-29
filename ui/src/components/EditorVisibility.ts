import { createContext } from "react";

// Mounted editors retain drafts across navigation; sensitive rows and floating
// inspectors must still respect the visibility of their owning page/scope.
export const EditorVisibility = createContext(true);
