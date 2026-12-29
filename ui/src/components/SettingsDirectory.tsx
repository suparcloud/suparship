import { useEffect, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import {
  ArrowRight,
  Boxes,
  Building2,
  KeyRound,
  Network,
  Rocket,
  Search,
  Server,
  Users,
} from "lucide-react";
import { listOrgEnvironments, type OrgEnvironment } from "../lib/settings";

const org = "/settings/org";
export const directoryPath = org + "?tab=overview";
const groups = [
  {
    name: "Organization",
    icon: Building2,
    tone: "bg-blue-50 text-blue-700",
    links: [
      ["General", org, "display name domain"],
      [
        "Integrations",
        org + "?tab=integrations",
        "Slack GitHub notifications alerts",
      ],
      ["AI credentials", org + "?tab=ai", "OpenAI Claude assistant"],
    ],
  },
  {
    name: "Infrastructure",
    icon: Server,
    tone: "bg-amber-50 text-amber-700",
    links: [
      ["Environments", org + "?tab=environments", "order deployment targets"],
      ["Clusters", "/settings/clusters", "Kubernetes registration"],
      ["Platform health", "/settings/platform", "export prerequisites"],
    ],
  },
  {
    name: "Delivery",
    icon: Rocket,
    tone: "bg-violet-50 text-violet-700",
    links: [
      ["GitOps repository", "/settings/gitops", "Argo CD Git"],
      ["Container registries", "/settings/registry", "registry images ECR ACR"],
      ["Change reviews", org + "?tab=change-reviews", "approval diff"],
    ],
  },
  {
    name: "Access",
    icon: Users,
    tone: "bg-indigo-50 text-indigo-700",
    links: [
      ["Teams", "/settings/teams", "members groups"],
      ["Role bindings", org + "?tab=bindings", "RBAC permissions"],
      ["Authentication", "/settings/auth", "SSO OIDC users invites"],
    ],
  },
  {
    name: "Configuration",
    icon: KeyRound,
    tone: "bg-teal-50 text-teal-700",
    links: [
      ["Variables & secrets", org + "?tab=variables", "overrides"],
      ["Secrets backend", org + "?tab=secrets", "Vault 1Password"],
    ],
  },
  {
    name: "Routing & naming",
    icon: Network,
    tone: "bg-cyan-50 text-cyan-700",
    links: [
      ["Routing", org + "?tab=routing", "gateway ingress TLS HTTPS"],
      ["Naming", org + "?tab=naming", "namespace application"],
    ],
  },
] as const;

export function SettingsNavigation() {
  const { pathname, search } = useLocation();
  const navigate = useNavigate();
  const tab = new URLSearchParams(search).get("tab");
  if (
    !pathname.startsWith("/settings/") ||
    (pathname === "/settings/gitops" && new URLSearchParams(search).get("view") === "commits") ||
    (pathname === org && tab === "overview")
  )
    return null;
  const path =
    pathname === org && tab && tab !== "general"
      ? org + "?tab=" + tab
      : pathname;
  const group = groups.find((g) => g.links.some(([, url]) => url === path));
  const Icon = group?.icon || Building2;
  return (
    <nav
      aria-label="Organization settings"
      className="mb-6 flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 pb-4 text-sm"
    >
      <span className="flex items-center gap-3 text-slate-500">
        <span className={"rounded-lg p-2 " + group?.tone}>
          <Icon size={18} />
        </span>
        <Link
          className="font-medium text-blue-700 hover:underline"
          to={directoryPath}
        >
          All settings
        </Link>{" "}
        / {group?.name || "Organization"}
      </span>
      <select
        aria-label="Switch setting"
        className="rounded-lg border border-slate-200 bg-white px-3 py-2"
        value={group ? path : org}
        onChange={(e) => navigate(e.target.value)}
      >
        {groups.map((g) => (
          <optgroup key={g.name} label={g.name}>
            {g.links.map(([label, url]) => (
              <option key={url} value={url}>
                {label}
              </option>
            ))}
          </optgroup>
        ))}
      </select>
      {group && (
        <div className="flex w-full flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-500">
          <span>Related settings</span>
          {group.links
            .filter(([, url]) => url !== path)
            .map(([name, url]) => (
              <Link
                className="font-medium text-blue-700 hover:underline"
                key={url}
                to={url}
              >
                {name}
              </Link>
            ))}
        </div>
      )}
    </nav>
  );
}

export function SettingsDirectory() {
  const [query, setQuery] = useState("");
  const [environments, setEnvironments] = useState<OrgEnvironment[]>();
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let active = true;
    listOrgEnvironments()
      .then(({ environments }) => {
        if (active)
          setEnvironments(
            [...(environments ?? [])].sort((a, b) => a.order - b.order),
          );
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
    };
  }, []);
  const words = query.toLowerCase().trim().split(/\s+/);
  const filtered = groups
    .map((g) => ({
      ...g,
      links: g.links.filter(([label, , tags]) =>
        words.every((w) =>
          [g.name, label, tags].join(" ").toLowerCase().includes(w),
        ),
      ),
    }))
    .filter((g) => g.links.length);
  return (
    <div className="mx-auto max-w-6xl space-y-6 text-slate-900">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-3xl font-bold tracking-tight">
            Platform operations
          </h1>
          <p className="mt-1 text-sm text-slate-500">Organization settings</p>
        </div>
        <Link
          to="/templates"
          className="flex items-center gap-2 rounded-lg bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700"
        >
          <Boxes size={17} />
          Templates
        </Link>
      </div>
      <label className="flex items-center gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3 text-slate-500 focus-within:ring-2 focus-within:ring-blue-500">
        <Search size={18} />
        <input
          type="search"
          aria-label="Find a setting"
          className="min-w-0 flex-1 text-sm text-slate-900 outline-none"
          placeholder="Find a setting, e.g. Slack, registry or OIDC"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </label>
      <div className="grid gap-4 lg:grid-cols-2 xl:grid-cols-3">
        {filtered.map(({ name, links, icon: Icon, tone }) => (
          <section
            key={name}
            className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs"
          >
            <h2 className="mb-3 flex items-center gap-3 text-lg font-semibold tracking-tight">
              <span className={"rounded-lg p-2 " + tone}>
                <Icon size={19} />
              </span>
              {name}
            </h2>
            {links.map(([label, url]) => (
              <Link
                key={url}
                to={url}
                className="flex items-center justify-between rounded-lg px-2 py-2 text-sm font-medium text-slate-600 hover:bg-blue-50 hover:text-blue-700"
              >
                {label}
                <ArrowRight size={15} />
              </Link>
            ))}
          </section>
        ))}
      </div>
      {!filtered.length && (
        <p role="status">
          No matching settings.{" "}
          <button className="text-blue-700" onClick={() => setQuery("")}>
            Clear search
          </button>
        </p>
      )}
      {!query.trim() && (
        <section className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="mb-4 flex items-center justify-between">
            <h2 className="text-lg font-semibold">Environment order</h2>
            <Link
              className="text-sm font-medium text-blue-700"
              to={org + "?tab=environments"}
            >
              Manage
            </Link>
          </div>
          {failed ? (
            "Could not load environments."
          ) : !environments ? (
            "Loading environments…"
          ) : !environments.length ? (
            "No environments registered."
          ) : (
            <ol className="flex flex-wrap gap-3">
              {environments.map((e) => (
                <li
                  key={e.name}
                  className="min-w-0 flex-auto rounded-lg bg-slate-50 p-4 break-all"
                >
                  <small className="text-slate-500">Order {e.order}</small>
                  <strong className="block">{e.displayName || e.name}</strong>
                  <span className="text-sm text-slate-600">
                    {e.clusterRefs
                      ?.map(
                        (c) =>
                          c +
                          (e.deployMode !== "all" &&
                          c === (e.activeClusterRef || e.clusterRefs?.[0])
                            ? " (active)"
                            : ""),
                      )
                      .join(" · ") || "No clusters"}
                  </span>
                </li>
              ))}
            </ol>
          )}
        </section>
      )}
    </div>
  );
}
