import { recordReadState } from "./readViews";

let lastMutation = 0;
const BASE_URL = "/api/v1";

// __VITE_DEBUG__ is injected at build time by vite.config.ts.
// Set VITE_DEBUG=true in your .env to enable verbose API request logs.
declare const __VITE_DEBUG__: boolean;
const DEBUG =
  typeof __VITE_DEBUG__ !== "undefined" ? __VITE_DEBUG__ : false;

export class ApiError extends Error {
  constructor(
    public readonly status: number,
    message: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

async function request<T>(path: string, options?: RequestInit, attempt = 0, baseURL = BASE_URL): Promise<T> {
  const method = options?.method ?? "GET";
  const sensitive = path.includes("/secrets/") || path.startsWith("/org/integrations") || path.startsWith("/org/change-reviews") || path.startsWith("/change-reviews/identity");
  const url = `${baseURL}${path}`;

  // Multipart bodies must NOT carry an explicit Content-Type — the browser
  // sets it (with boundary) when it sees a FormData body. JSON bodies still
  // get the default applied below.
  const isFormData =
    typeof FormData !== "undefined" && options?.body instanceof FormData;

  if (DEBUG && !sensitive) {
    const body = options?.body;
    if (isFormData) {
      console.debug(`[api] --> ${method} ${url}`, "[FormData]");
    } else {
      console.debug(`[api] --> ${method} ${url}`, body ? JSON.parse(body as string) : "");
    }
  }

  const start = performance.now();
  const headers: HeadersInit = isFormData
    ? { ...options?.headers }
    : { "Content-Type": "application/json", ...options?.headers };
  if (baseURL === BASE_URL && method !== "GET" && document.querySelector('[data-workspace-preview="true"]')) {
    Object.assign(headers, { "X-Suparship-Workspace": "services" });
  }
  const res = await fetch(url, {
    ...options,
    headers,
  });
  recordReadState(baseURL === BASE_URL ? path : `${baseURL}${path}`, res.headers);
  const readState = res.headers.get("X-Read-State");
  // Cold views never trigger remote reads inline. Bounded retry keeps the page
  // loading while workers synchronize; after our writes also wait for freshness.
  if (method === "GET" && attempt < 30 &&
      ((res.status === 503 && readState === "synchronizing") ||
       (res.ok && readState === "stale" && Date.now() - lastMutation < 15000))) {
    await res.body?.cancel();
    await new Promise(resolve => setTimeout(resolve, 1000));
    return request<T>(path, options, attempt + 1, baseURL);
  }
  if (method !== "GET" && res.ok) lastMutation = Date.now();
  const elapsed = Math.round(performance.now() - start);

  if (DEBUG && !sensitive) {
    console.debug(`[api] <-- ${res.status} ${method} ${url} (${elapsed}ms)`);
  }

  if (!res.ok) {
    // Session expired or never set — redirect to login so the user doesn't see
    // a cryptic "not authenticated" error buried inside a component.
    if (res.status === 401 && !path.startsWith("/auth/")) {
      window.location.href = "/login";
      // Return a never-resolving promise so callers don't process a stale response.
      return new Promise<never>(() => {});
    }

    let message = res.statusText;
    try {
      const body = (await res.json()) as { error?: string };
      if (DEBUG && !sensitive) console.debug(`[api] error body`, body);
      message = body.error ?? message;
    } catch {
      message = await res.text().catch(() => res.statusText);
    }
    throw new ApiError(res.status, message);
  }

  if (res.status === 204) {
    return undefined as T;
  }

  if (!(res.headers.get("Content-Type") ?? "").toLowerCase().includes("application/json")) {
    throw new ApiError(502, "The server returned an unexpected response. Check that this feature is enabled and the UI and API versions match.");
  }
  const data = await res.json();
  if (DEBUG && !sensitive) console.debug(`[api] response`, data);
  return data as T;
}

export const api = {
  get<T>(path: string): Promise<T> {
    return request<T>(path);
  },

  post<T>(path: string, body?: unknown): Promise<T> {
    return request<T>(path, {
      method: "POST",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  },

  // postFormData uploads a multipart body. The browser fills in the
  // Content-Type header with the boundary; do not set it manually.
  postFormData<T>(path: string, formData: FormData): Promise<T> {
    return request<T>(path, { method: "POST", body: formData });
  },

  put<T>(path: string, body?: unknown): Promise<T> {
    return request<T>(path, {
      method: "PUT",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  },

  patch<T>(path: string, body?: unknown): Promise<T> {
    return request<T>(path, {
      method: "PATCH",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  },

  del<T = void>(path: string, body?: unknown): Promise<T> {
    return request<T>(path, {
      method: "DELETE",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  },
};

export function readV2<T>(path: string): Promise<T> {
  return request<T>(path, undefined, 0, "/api/v2");
}


export function writeV2<T>(path: string, method: "POST" | "DELETE", body?: unknown): Promise<T> {
  return request<T>(path, { method, body: JSON.stringify(body) }, 0, "/api/v2");
}
