import assert from "node:assert/strict";
import test from "node:test";
import { primaryNavigationRoutes, readNavigation, navigationURL } from "../src/navigation.ts";

test("primary navigation follows the focused cloud workspace", () => {
  assert.deepEqual(primaryNavigationRoutes, ["traces", "reports", "connections"]);
  assert.equal(primaryNavigationRoutes.includes("home"), false);
  assert.equal(primaryNavigationRoutes.includes("studio"), false);
  assert.equal(primaryNavigationRoutes.includes("settings"), false);
});

test("evidence links retain exact IDs through URL encoding and reload", () => {
  const url = new URL(navigationURL("traces", { agentID: "Agent / 中文", traceID: "trace:second&old=1" }), "http://localhost");
  assert.deepEqual(readNavigation(url), { route: "traces", agentID: "Agent / 中文", traceID: "trace:second&old=1", jobID: "" });
  assert.equal(navigationURL("settings", { agentID: "private-agent", traceID: "trace" }), "/settings");
  assert.equal(navigationURL("evolution", { agentID: "a", jobID: "j" }), "/experiments?agent=a&job=j");
  assert.equal(navigationURL("assistant", { agentID: "a" }), "/studio?agent=a");
  assert.deepEqual(readNavigation(new URL("http://localhost/assistant?agent=a")), {route: "studio", agentID: "a", traceID: "", jobID: ""});
  assert.equal(readNavigation(new URL(navigationURL("home", {jobID: "j"}), "http://localhost")).jobID, "j");
  assert.equal(readNavigation(new URL("http://localhost/evolution?agent=a")).route, "studio");
  assert.equal(readNavigation(new URL("http://localhost/evolution?agent=a&job=j")).route, "evolution");

  const spanUrl = new URL(navigationURL("traces", { agentID: "codex-1", traceID: "t-1", spanID: "sp-99" }), "http://localhost");
  assert.equal(spanUrl.pathname + spanUrl.search, "/traces?agent=codex-1&trace=t-1&span=sp-99");
  assert.deepEqual(readNavigation(spanUrl), { route: "traces", agentID: "codex-1", traceID: "t-1", jobID: "", spanID: "sp-99" });
});
