const key = "suparship.sso.destination";

export function loginDestination(path: unknown) {
  if (typeof path !== "string" || !/^\/(?!\/)/.test(path) || /[\\\x00-\x1f]/.test(path)) return "/";
  const url = new URL(path, window.location.origin);
  if (url.origin !== window.location.origin || /^\/login\/?$/i.test(url.pathname)) return "/";
  return path;
}

// The OIDC callback returns to the root in the initiating tab.
export function rememberSSO(path: string) {
  try {
    sessionStorage.setItem(key, JSON.stringify({path, expires: Date.now() + 600000}));
  } catch { /* Sign-in still works if storage is blocked. */ }
}

export function consumeSSO() {
  try {
    const value = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
    if (value) {
      const {path, expires} = JSON.parse(value);
      if (expires > Date.now()) return loginDestination(path);
    }
  } catch { /* Ignore unavailable or invalid storage. */ }
  return "/";
}
