export const primaryNavigationRoutes = ["traces", "reports", "studio", "connections"] as const;

export const routePaths = {
  traces: "/traces",
  signals: "/signals",
  reports: "/reports",
  connections: "/connections",
  studio: "/studio",
  home: "/",
  assistant: "/assistant",
  agents: "/agents",
  apiKeys: "/api-keys",
  issues: "/issues",
  datasets: "/datasets",
  evolution: "/experiments",
  versions: "/versions",
  settings: "/settings",
} as const;

export type Route = keyof typeof routePaths;
export type EvidenceSelection = { agentID?: string; traceID?: string; spanID?: string; jobID?: string };

export function readNavigation(location: { pathname: string; search: string }) {
  const matched = (Object.keys(routePaths) as Route[]).find((key) => routePaths[key] === location.pathname) ?? (location.pathname === "/evolution" ? "evolution" : "home");
  const query = new URLSearchParams(location.search);
  const route = matched === "home" && !query.has("job") ? "traces"
    : matched === "assistant" || (matched === "evolution" && query.has("agent") && !query.has("job")) ? "studio" : matched;
  const spanID = query.get("span") || "";
  return {
    route,
    agentID: query.get("agent") || "",
    traceID: query.get("trace") || "",
    jobID: query.get("job") || "",
    ...(spanID ? { spanID } : {}),
  };
}

export function navigationURL(route: Route, selection: EvidenceSelection = {}) {
  const query = new URLSearchParams();
  if (selection.agentID && ["home", "agents", "assistant", "traces", "signals", "evolution", "studio", "reports"].includes(route)) query.set("agent", selection.agentID);
  if (selection.traceID && route === "traces") query.set("trace", selection.traceID);
  if (selection.spanID && route === "traces" && selection.traceID) query.set("span", selection.spanID);
  if (selection.jobID && ["home", "issues", "evolution", "versions", "reports"].includes(route)) query.set("job", selection.jobID);
  return routePaths[route === "assistant" ? "studio" : route] + (query.size ? `?${query}` : "");
}

export function navigationModule(route: Route): "traces" | "reports" | "studio" | "connections" {
  if (["traces", "signals", "agents"].includes(route)) return "traces";
  if (["reports", "issues", "datasets", "evolution", "versions", "home"].includes(route)) return "reports";
  if (["studio", "assistant"].includes(route)) return "studio";
  return "connections";
}
