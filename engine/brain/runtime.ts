import { Context } from "@deepseek-ai/cordis";
import LlmRuntime, { createUserMessage } from "@deepseek-ai/dsh-llm";
import type {} from "@deepseek-ai/dsh-session-persistence";
import SessionStore, { SessionId } from "@deepseek-ai/dsh-session";
import * as JsonlPersistence from "@deepseek-ai/dsh-session-persistence-jsonl";
import SessionProjection from "@deepseek-ai/dsh-session-projection";
import AgentRegistry from "@deepseek-ai/dsh-agent";
import AgentLoop from "@deepseek-ai/dsh-agent-loop";
import SystemPrompt from "@deepseek-ai/dsh-system-prompt";
import Tools from "@deepseek-ai/dsh-tools";
import * as NativeExecutor from "@deepseek-ai/dsh-tool-executor-native";
import Skills from "@deepseek-ai/dsh-skill";
import * as ToolSkill from "@deepseek-ai/dsh-tool-skill";
import { mkdtemp, rm, readFile } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { capture, restore } from "./checkpoint.ts";
import { ToolSandbox } from "./sandbox.ts";
import { Responses, textOf } from "./responses.ts";

export interface TurnRequest {
  run_id: string;
  session_id: string;
  input: string;
  model: string;
  token: string;
  gateway: string;
  tool_gateway: string;
  profile: string;
  timeout: number;
  checkpoint: Record<string, unknown>;
  definition?: { system_prompt: string; skills: { name: string; description: string; content: string }[]; tools: string[] } | null;
}
interface Definition {
  instructions: string;
  skill: string;
  tools: { name: string; description: string; inputSchema: Record<string, unknown> }[];
  output_schema: object;
}

export async function runTurn(request: TurnRequest, signal: AbortSignal) {
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(request.session_id)) throw new Error("Invalid session ID");
  if (!["analyze", "dsh-optimize", "coding-agent-optimize"].includes(request.profile)) throw new Error("Unknown Agent definition");
  const definition: Definition = await Bun.file(join(import.meta.dir, "profiles", request.profile + ".json")).json();
  if (request.definition) {
    definition.instructions += "\nAgent Studio instructions:\n" + request.definition.system_prompt;
    definition.tools = definition.tools.filter(tool => request.definition!.tools.includes(tool.name));
    if (request.definition.tools.includes("shell")) {
      definition.tools.push({ name: "shell", description: "Execute a command inside the isolated OpenSandbox workspace.",
        inputSchema: { type: "object", properties: { command: { type: "string" } }, required: ["command"], additionalProperties: false } });
    }
  }
  const home = await mkdtemp(join(tmpdir(), "openflywheel-brain-"));
  const root = join(home, "sessions");
  const ctx = new Context();
  const sandbox = new ToolSandbox();
  const adapter = new Responses(request, new Set(["skill", ...definition.tools.map(tool => tool.name)]));
  let completed = false;
  let final = "";
  try {
    await restore(root, request.session_id, request.checkpoint);
    await ctx.plugin(LlmRuntime);
    await ctx.plugin(SessionStore);
    await ctx.plugin(SessionProjection);
    await ctx.plugin(JsonlPersistence, { root, compression: "none" });
    await ctx.plugin(SystemPrompt, { includeHarnessIdentity: false, includeRuntimeContext: false });
    await ctx.plugin(Tools);
    await ctx.plugin(NativeExecutor);
    await ctx.plugin(AgentRegistry);
    await ctx.plugin(AgentLoop, { agents: [], maxParallelToolCalls: 1 });
    ctx.llm.registerAdapter(["openflywheel"], adapter);
    const id = SessionId(request.session_id);
    const options = {
      agentOptions: { provider: "openflywheel", model: request.model },
      signal,
      async setup(scope: Context) {
        scope.systemPrompt.section({
          name: "openflywheel", order: 0, complete: true, interpolate: false,
          text: () => definition.instructions + "\nReturn only raw JSON, without Markdown fences or surrounding text, matching " + JSON.stringify(definition.output_schema),
        });
        scope.provide("workingDirectory", { ensure: async () => "/workspace" });
        await scope.plugin(Skills);
        scope.get("skills")!.register({
          name: definition.skill, description: definition.skill, source: "bundled",
          content: await readFile(join(import.meta.dir, "skills", definition.skill, "SKILL.md"), "utf8"),
        });
        for (const skill of request.definition?.skills ?? []) {
          scope.get("skills")!.register({ ...skill, source: "runtime" });
        }
        await scope.plugin(ToolSkill);
        for (const tool of definition.tools) scope.tools.register({
          name: tool.name, description: tool.description, parameters: tool.inputSchema,
          output: { schema: { type: "string" }, render: (_args, value) => [{ type: "text", text: String(value) }] },
          async execute(args, exec) {
            if (tool.name === "shell") {
              signal.throwIfAborted();
              if (!args || typeof args !== "object" || !("command" in args) || typeof args.command !== "string")
                throw new Error("Shell command required");
              const intent = await fetch(new URL("/internal/brain/tool-intent", request.tool_gateway), {
                method: "POST", redirect: "error", signal,
                headers: { authorization: "Bearer " + request.token },
              });
              if (!intent.ok) throw new Error("Tool intent rejected");
              return sandbox.execute(args.command, AbortSignal.any([signal, exec.signal]));
            }
            const response = await fetch(request.tool_gateway, {
              method: "POST", redirect: "error", signal: AbortSignal.any([signal, exec.signal]),
              headers: { authorization: "Bearer " + request.token, "content-type": "application/json" },
              body: JSON.stringify({ tool: tool.name, arguments: args }),
            });
            if (!response.ok) throw new Error("Workflow tool rejected");
            return response.text();
          },
        });
        scope.on("session/event", (session, event) => {
          if (session.id !== id) return;
          if (event.type === "assistant/message") final = textOf(event.data.message);
          if (event.type === "turn/end") {
            completed = event.data.reason?.kind === "completed";
            if (!completed) console.error("DSH turn end", JSON.stringify(event.data.reason));
          }
        });
      },
    };
    const persisted = await ctx.sessionPersistence.stat(id);
    if (Object.keys(request.checkpoint).length && !persisted) throw new Error("Checkpoint session identity mismatch");
    const handle = persisted
      ? await ctx.agents.resume({ resumeSessionId: id, ...options })
      : await ctx.agents.create({ sessionId: id, meta: { cwd: "/workspace" }, ...options });
    const cancel = () => handle.agent.cancel({ kind: "disposed" });
    signal.addEventListener("abort", cancel, { once: true });
    try {
      signal.throwIfAborted();
      handle.agent.followup(createUserMessage({ source: { kind: "user" },
        content: [{ type: "text", text: [definition.skill, ...(request.definition?.skills ?? []).map(skill => skill.name)].map(name => "/" + name).join("\n") + "\n" + request.input }] }));
      await handle.agent.whenIdle();
      signal.throwIfAborted();
      if (!completed || !final || Buffer.byteLength(final) > 128 * 1024) throw new Error("Incomplete Brain turn");
      await ctx.sessions.flush(handle.agent.session);
      await handle.dispose();
      return {
        value: JSON.parse(final), input_tokens: adapter.inputTokens, output_tokens: adapter.outputTokens,
        checkpoint: await capture(root, request.session_id, request.token),
      };
    } finally {
      signal.removeEventListener("abort", cancel);
    }
  } finally {
    try { await ctx.fiber.dispose(); }
    finally {
      try { await sandbox.close(); }
      finally { await rm(home, { recursive: true, force: true }); }
    }
  }
}
