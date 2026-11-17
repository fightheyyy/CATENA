export const primaryNavigationRoutes = ["home", "agents", "traces", "issues", "datasets", "evolution", "versions"] as const;

export const routePaths = {
  home: "/", assistant: "/assistant", agents: "/agents", apiKeys: "/api-keys",
  traces: "/traces", issues: "/issues", datasets: "/datasets", evolution: "/experiments", versions: "/versions", settings: "/settings",
} as const;

export type Route = keyof typeof routePaths;
export type EvidenceSelection = { agentID?: string; traceID?: string; jobID?: string };

export function readNavigation(location: { pathname: string; search: string }) {
  const matched = (Object.keys(routePaths) as Route[]).find((key) => routePaths[key] === location.pathname) ?? (location.pathname === "/evolution" ? "evolution" : "home");
  const query = new URLSearchParams(location.search);
  const route = matched === "assistant" || (matched === "evolution" && query.has("agent") && !query.has("job")) ? "home" : matched;
  return { route, agentID: query.get("agent") || "", traceID: query.get("trace") || "", jobID: query.get("job") || "" };
}

export function navigationURL(route: Route, selection: EvidenceSelection = {}) {
  const query = new URLSearchParams();
  if (selection.agentID && ["home", "agents", "assistant", "traces", "evolution"].includes(route)) query.set("agent", selection.agentID);
  if (selection.traceID && route === "traces") query.set("trace", selection.traceID);
  if (selection.jobID && ["home", "issues", "evolution", "versions"].includes(route)) query.set("job", selection.jobID);
  return routePaths[route === "assistant" ? "home" : route] + (query.size ? `?${query}` : "");
}
