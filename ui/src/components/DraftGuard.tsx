import { useBeforeUnload, useBlocker } from "react-router-dom";

export function DraftGuard() {
  useBeforeUnload(event => {
    event.preventDefault();
    event.returnValue = true;
  });
  useBlocker(({currentLocation: from, nextLocation: to}) => {
    const current = new URLSearchParams(from.search);
    const next = new URLSearchParams(to.search);
    // Closing a component drawer keeps the pending changes bar mounted.
    const leaving = from.pathname !== to.pathname ||
      current.get("configure") !== next.get("configure") ||
      (!from.pathname.includes("/services/") && current.get("tab") !== next.get("tab"));
    return leaving && !window.confirm("Discard unsaved service changes and leave this page?");
  });
  return null;
}
