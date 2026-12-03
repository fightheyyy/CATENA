import { createInterface } from "node:readline";
import { Context } from "@deepseek-ai/cordis";
import AgentRegistry from "@deepseek-ai/dsh-agent";
import AgentLoop from "@deepseek-ai/dsh-agent-loop";
import LlmRuntime, { LlmAdapter, createUserMessage } from "@deepseek-ai/dsh-llm";
import SessionStore, { SessionId } from "@deepseek-ai/dsh-session";
import SessionProjection from "@deepseek-ai/dsh-session-projection";
import Skills from "@deepseek-ai/dsh-skill";
import * as ToolSkill from "@deepseek-ai/dsh-tool-skill";
import SystemPrompt from "@deepseek-ai/dsh-system-prompt";
import * as NativeExecutor from "@deepseek-ai/dsh-tool-executor-native";
import ToolRuntime from "@deepseek-ai/dsh-tools";

import { readFile } from "node:fs/promises";
import assert from "node:assert/strict";
import { applyTextHooks, loadGuardedPlugins, resolveHarnessPolicy } from "./plugins.mjs";

const input = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
const request = JSON.parse((await input.next()).value);
const config = JSON.parse(await readFile(process.argv[2], "utf8"));
assert.ok(Object.keys(config).every(key => ["personaPrefix", "skills", "harnessPolicy", "plugins"].includes(key)));
assert.equal(typeof config.personaPrefix, "string");
assert.ok(config.personaPrefix.trim() && !config.personaPrefix.includes("{{"));
const policy = resolveHarnessPolicy(config.harnessPolicy);
const guardedPlugins = loadGuardedPlugins(config.plugins);
const textOf = message => typeof message.content === "string"
  ? message.content : message.content.filter(block => block.type === "text").map(block => block.text).join("\n");
let usage = null;

class Responses extends LlmAdapter {
  async resolveModel(provider, model) {
    return { provider, id: model, name: model };
  }

  async *stream(call) {
    const input = call.messages.map(message => ({ role: message.role, content: textOf(message) }));
    const deadlineSignal = AbortSignal.timeout(policy.maxTurnSeconds * 1000);
    const signal = call.signal ? AbortSignal.any([call.signal, deadlineSignal]) : deadlineSignal;
    const response = await fetch(request.base_url.replace(/\/$/, "") + "/responses", {
      method: "POST", redirect: "error", signal,
      headers: { authorization: "Bearer " + request.api_key, "content-type": "application/json" },
      body: JSON.stringify({ model: request.model, input, stream: false, store: false }),
    });
    if (!response.ok) throw new Error("Responses gateway rejected the DSH model request");
    const body = await response.json();
    if (body.status !== "completed" || !Array.isArray(body.output)) throw new Error("Incomplete DSH model response");
    let index = 0;
    for (const item of body.output) {
      if (item.type === "function_call") throw new Error("DSH target has no executable tools");
      if (item.type === "message" && item.role === "assistant") {
        for (const part of item.content) {
          const text = part.type === "refusal" ? part.refusal : part.text;
          if (!text) continue;
          yield { type: "block-start", index, blockType: "text" };
          yield { type: "text-delta", index, text };
          yield { type: "block-end", index: index++, block: { type: "text", text } };
        }
      }
    }
    if (!index) throw new Error("Empty DSH model response");
    if (body.usage) {
      usage = { inputTokens: body.usage.input_tokens, outputTokens: body.usage.output_tokens };
      yield { type: "usage", usage };
    }
    yield { type: "finish", reason: { kind: "stop" } };
  }
}

const ctx = new Context();
try {
  await ctx.plugin(LlmRuntime);
  await ctx.plugin(SessionStore);
  await ctx.plugin(SessionProjection);
  await ctx.plugin(SystemPrompt, {
    includeHarnessIdentity: policy.includeHarnessIdentity,
    includeRuntimeContext: policy.includeRuntimeContext,
    personaPrefix: config.personaPrefix,
  });
  await ctx.plugin(ToolRuntime);
  await ctx.plugin(NativeExecutor);
  await ctx.plugin(AgentRegistry);
  await ctx.plugin(AgentLoop, { agents: [], maxParallelToolCalls: policy.maxParallelToolCalls });
  ctx.llm.registerAdapter(["openflywheel"], new Responses());
  let final = "";
  let completed = false;
  const handle = await ctx.agents.create({
    sessionId: SessionId(request.run_id),
    meta: { cwd: process.cwd() },
    agentOptions: { provider: "openflywheel", model: request.model },
    async setup(scope) {
      scope.provide("workingDirectory", { ensure: async () => process.cwd() });
      for (const [idx, section] of guardedPlugins.promptSections.entries()) {
        scope.systemPrompt.section({
          name: section.name,
          order: 10 + idx,
          complete: true,
          interpolate: false,
          text: () => section.text,
        });
      }
      await scope.plugin(Skills);
      for (const [name, content] of Object.entries(config.skills ?? {})) {
        assert.equal(typeof content, "string");
        scope.get("skills").register({ name, description: name, content, source: "bundled" });
      }
      await scope.plugin(ToolSkill);
      scope.on("session/event", (session, event) => {
        if (session.id !== request.run_id) return;
        if (event.type === "assistant/message") final = textOf(event.data.message);
        if (event.type === "turn/end") completed = event.data.reason?.kind === "completed";
      });
    },
  });
  const transformedInput = applyTextHooks(guardedPlugins.beforeInputHooks, request.input);
  handle.agent.followup(createUserMessage({ source: { kind: "user" },
    content: [{ type: "text", text: Object.keys(config.skills ?? {}).map(name => "/" + name).join(" ") + "\n" + transformedInput }] }));
  await handle.agent.whenIdle();
  if (!completed || !final) throw new Error("DSH turn failed");
  const transformedOutput = applyTextHooks(guardedPlugins.afterOutputHooks, final).slice(0, policy.maxOutputChars);
  console.log(JSON.stringify({ text: transformedOutput, usage, policy }));
} finally {
  await ctx.fiber.dispose();
  process.stdin.destroy();
}
