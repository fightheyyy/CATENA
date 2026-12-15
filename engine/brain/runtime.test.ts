import { expect, test } from "bun:test";
import { runTurn } from "./runtime.ts";

test("Studio instructions, native Skills and tool permissions reach the resident DSH loop", async () => {
  const calls: any[] = [];
  const server = Bun.serve({ port: 0, async fetch(req) {
    const body = await req.json();
    calls.push(body);
    return Response.json({ status: "completed", output: calls.length === 1
      ? [{ type: "function_call", call_id: "load-specialist", name: "skill", arguments: JSON.stringify({ name: "format-analysis" }) }]
      : [{ type: "message", role: "assistant", content: [{ type: "output_text", text: JSON.stringify({ summary: "specialist loaded", problems: [] }) }] }], usage: { input_tokens: 10, output_tokens: 10 } });
  } });
  try {
    const result = await runTurn({ run_id: "studio-test", session_id: "studio-session", input: "Investigate this record", model: "test",
      token: "test-checkpoint-token-01234567890123456789", gateway: server.url.origin, tool_gateway: server.url.origin,
      profile: "analyze", timeout: 20, checkpoint: {}, definition: { system_prompt: "STUDIO_PROMPT_SENTINEL",
        tools: ["get_trace"], skills: [{ name: "format-analysis", description: "Formatting specialist", content: "SKILL_CONTENT_SENTINEL" }] } }, AbortSignal.timeout(20000));
    expect(result.value.summary).toBe("specialist loaded");
    expect(calls.length).toBe(2);
    expect(calls[0].tools.map((tool: any) => tool.name).sort()).toEqual(["get_trace", "skill"]);
    expect(JSON.stringify(calls[0].input)).toContain("STUDIO_PROMPT_SENTINEL");
    expect(JSON.stringify(calls[1].input)).toContain("SKILL_CONTENT_SENTINEL");
    expect(Object.keys(result.checkpoint).length).toBeGreaterThan(0);
  } finally { server.stop(true); }
}, 25000);

test("coding-agent-optimize profile runs and returns {text, files}", async () => {
  const calls: any[] = [];
  const server = Bun.serve({ port: 0, async fetch(req) {
    const body = await req.json();
    calls.push(body);
    return Response.json({
      status: "completed",
      output: [{
        type: "message",
        role: "assistant",
        content: [{
          type: "output_text",
          text: JSON.stringify({
            text: "Fall back to grep when rg is unavailable.",
            files: [{ path: "AGENTS.md", content: "Use grep -rn if rg is missing." }],
          }),
        }],
      }],
      usage: { input_tokens: 15, output_tokens: 12 },
    });
  } });
  try {
    const result = await runTurn({
      run_id: "coding-opt-test",
      session_id: "coding-opt-session",
      input: JSON.stringify({ baseline: { "AGENTS.md": "Initial rules." } }),
      model: "test",
      token: "test-checkpoint-token-01234567890123456789",
      gateway: server.url.origin,
      tool_gateway: server.url.origin,
      profile: "coding-agent-optimize",
      definition: { system_prompt: "", tools: [], skills: [
        { name: "rsi-gepa-pareto", description: "Selected method", content: "RSI_METHOD_SENTINEL" },
      ] },
      timeout: 20,
      checkpoint: {},
    }, AbortSignal.timeout(20000));
    expect(result.value.text).toBe("Fall back to grep when rg is unavailable.");
    expect(result.value.files).toEqual([{ path: "AGENTS.md", content: "Use grep -rn if rg is missing." }]);
    expect(calls.length).toBe(1);
    expect(JSON.stringify(calls[0].input)).toContain("AGENTS.md");
    expect(JSON.stringify(calls[0].input)).toContain("RSI_METHOD_SENTINEL");
  } finally { server.stop(true); }
}, 25000);
