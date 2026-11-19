export const primaryNavigationRoutes = ["connections", "studio", "reports"] as const;

export const routePaths = {
 connections:"/connections",studio:"/studio",reports:"/reports",
  home: "/", assistant: "/assistant", agents: "/agents", apiKeys: "/api-keys",
  traces: "/traces", issues: "/issues", datasets: "/datasets", evolution: "/experiments", versions: "/versions", settings: "/settings",
} as const;

export type Route = keyof typeof routePaths;
export type EvidenceSelection = { agentID?: string; traceID?: string; jobID?: string };

export function readNavigation(location: { pathname: string; search: string }) {
  const matched = (Object.keys(routePaths) as Route[]).find((key) => routePaths[key] === location.pathname) ?? (location.pathname === "/evolution" ? "evolution" : "home");
  const query = new URLSearchParams(location.search);
  const route = matched === "home" && !query.has("job") ? (query.has("agent") ? "studio" : "connections")
    : matched === "assistant" || (matched === "evolution" && query.has("agent") && !query.has("job")) ? "studio" : matched;
  return { route, agentID: query.get("agent") || "", traceID: query.get("trace") || "", jobID: query.get("job") || "" };
}

export function navigationURL(route: Route, selection: EvidenceSelection = {}) {
  const query = new URLSearchParams();
  if (selection.agentID && ["home", "agents", "assistant", "traces", "evolution", "studio", "reports"].includes(route)) query.set("agent", selection.agentID);
  if (selection.traceID && route === "traces") query.set("trace", selection.traceID);
  if (selection.jobID && ["home", "issues", "evolution", "versions", "reports"].includes(route)) query.set("job", selection.jobID);
  return routePaths[route === "assistant" ? "studio" : route] + (query.size ? `?${query}` : "");
}

export function navigationModule(route: Route): "connections" | "studio" | "reports" {
 if (["studio","datasets","assistant"].includes(route)) return "studio";
 if (["reports","issues","evolution","versions","home"].includes(route)) return "reports";
 return "connections";
}
