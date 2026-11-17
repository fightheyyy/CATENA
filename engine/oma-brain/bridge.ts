import { Context } from "@deepseek-ai/cordis";
import { SessionId } from "@deepseek-ai/dsh-session";
import type {} from "@deepseek-ai/dsh-session-persistence";
import { isUserInvocable } from "@deepseek-ai/dsh-skill";
import * as JsonlPersistence from "@deepseek-ai/dsh-session-persistence-jsonl";
import { mkdtemp, readFile, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { createInterface } from "node:readline";
import { OmaApi } from "./src/api.ts";
import { mountKernel } from "./src/kernel.ts";
import { SessionRuntime } from "./src/runtime/session.ts";
import type { ToolExecutionBridge } from "./src/runtime/contracts.ts";
import * as Skills from "./src/skills/index.ts";
import { parseSkillCatalog } from "./src/skills/catalog.ts";
import { capture, restore } from "./checkpoint.ts";
import { Responses, textOf } from "./responses.ts";

const reader = createInterface({ input: process.stdin });
const input = reader[Symbol.asyncIterator]();
async function readFrame() {
  const next = await input.next();
  if (next.done) throw new Error("Harness worker disconnected");
  return JSON.parse(next.value);
}
const request = await readFrame();
const id = request.session_id || request.run_id;
if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(id)) throw new Error("Invalid OMA session ID");

const directory = join(import.meta.dir, "profiles");
const profileFile = Bun.file(join(directory, request.profile + ".json"));
const profile = await profileFile.exists() ? await profileFile.json() : {};
if (profile.model !== undefined && profile.model !== request.model)
  throw new Error("Owner model does not match the shared Agent profile");
const resources = async (name: string) => {
  const path = await realpath(join(directory, name));
  if (!path.startsWith(directory + "/")) throw new Error("Extension escapes the installed profile directory");
  return path;
};
const skillPaths = profile.skills
  ? await Promise.all(profile.skills.map(resources))
  : [request.skill_path];
const catalog = await Promise.all(skillPaths.map(async (path: string) => {
  const name = path.split("/").at(-2)!;
  return { name, description: name, path: "/root/.claude/skills/" + name + "/SKILL.md", document: await readFile(path, "utf8") };
}));
const [defaultSkill] = parseSkillCatalog({ skills: catalog });
if (!defaultSkill || !isUserInvocable(defaultSkill)) throw new Error("The OMA workflow profile requires an invocable Skill");
const skillsApi = Object.assign(new OmaApi("http://local"), {
  assignment: () => ({ ingress_token: "" }),
  async request(path: string) {
    const directory = new URL(path, "http://local").searchParams.get("directory");
    return { skills: catalog.filter(skill => directory === null || skill.name === directory) };
  },
});

const toolNames: string[] = request.tools.map((tool: { name: string }) => tool.name);
const allowed = new Set<string>(profile.tools ?? toolNames);
const execution: ToolExecutionBridge = {
  async approve(tool) { return { allowed: tool.available === true && allowed.has(tool.toolName) }; },
  async runTool(_id, execute) { return execute(); },
  approvalChanged() {},
};
const home = await mkdtemp(join(tmpdir(), "openflywheel-oma-"));
const root = join(home, "sessions");
process.env.DSH_HOME = home;
const ctx = new Context();
const adapter = new Responses(request, new Set(["skill", ...allowed]));
let completed = false;
let final = "";
let runtime: SessionRuntime | undefined;
try {
  if (request.checkpoint) await restore(root, id, request.checkpoint);
  await mountKernel(ctx);
  await ctx.plugin(JsonlPersistence, { root, compression: "none" });
  if (request.checkpoint?.format && !await ctx.sessionPersistence.stat(SessionId(id)))
    throw new Error("OMA checkpoint does not identify a resumable session");
  ctx.llm.registerAdapter(["openflywheel"], adapter);
  runtime = new SessionRuntime(ctx, {
    id, provider: "openflywheel", model: request.model, workDir: "/workspace",
    systemPrompt: (profile.system_prompt ?? request.instructions) + "\nFollow the invoked workflow Skill."
      + "\nReturn only JSON matching this schema, without Markdown: " + JSON.stringify(request.schema),
    tools: ["skill", ...allowed],
    async setup(scope) {
      scope.provide("sandboxExecutor", {
        async call() { throw new Error("Tool outside the OpenFlywheel sandbox profile"); },
      });
    },
    async setupTools(scope) {
      await scope.plugin(Skills, { api: skillsApi, sessionId: id, workDir: "/workspace" });
      if (allowed.has("shell")) scope.tools.register({
        name: "shell",
        description: "Run a foreground shell command in this turn's isolated sandbox. Files are shared by shell calls in the same turn.",
        parameters: {
          type: "object", properties: { command: { type: "string", maxLength: 8192 } },
          required: ["command"], additionalProperties: false,
        },
        output: { schema: { type: "string" }, render: (_args, value) => [{ type: "text", text: String(value) }] },
        async execute(args, exec) {
          exec.signal.throwIfAborted();
          console.log(JSON.stringify({ shell: args.command }));
          const reply = await readFrame();
          exec.signal.throwIfAborted();
          if (reply.error) throw new Error(reply.error);
          return JSON.stringify(reply);
        },
      });
      for (const extension of profile.plugins ?? []) {
        const plugin = await import(pathToFileURL(await resources(extension)).href);
        await scope.plugin(plugin.default ?? plugin);
      }
      for (const tool of request.tools) {
        if (!allowed.has(tool.name)) continue;
        scope.tools.register({
          name: tool.name, description: tool.description, parameters: tool.inputSchema,
          output: { schema: { type: "string" }, render: (_args, value) => [{ type: "text", text: String(value) }] },
          async execute(args, exec) {
            const response = await fetch(request.tool_gateway, {
              method: "POST", redirect: "error", signal: exec.signal,
              headers: { authorization: "Bearer " + request.token, "content-type": "application/json" },
              body: JSON.stringify({ tool: tool.name, arguments: args }),
            });
            if (!response.ok) throw new Error("Workflow tool rejected (" + response.status + ")");
            return await response.text();
          },
        });
      }
    },
  }, {
    onEvent(event) {
      if (event.type === "assistant/message") final = textOf(event.data.message);
      if (event.type === "turn/end" && event.data.reason?.kind !== "completed")
        console.error("OMA turn ended:", event.data.reason?.kind);
    },
    onStream() {},
    stop() { runtime?.stop(); },
  }, execution);
  await runtime.open();
  await runtime.run("/" + defaultSkill.name + "\n" + request.input, {
    async beforeRun() {},
    async afterRun(ok) { completed = ok; },
  });
  if (!completed || !final || Buffer.byteLength(final) > 128 * 1024) throw new Error("OMA turn did not produce a bounded result");
  await runtime.close();
  runtime = undefined;
  const value = JSON.parse(final);
  const checkpoint = request.checkpoint ? await capture(root, id, request.token) : undefined;
  console.log(JSON.stringify({ result: { value, input_tokens: adapter.inputTokens, output_tokens: adapter.outputTokens, checkpoint } }));
} finally {
  try {
    await runtime?.close();
    await ctx.fiber.dispose();
  } finally {
    reader.close();
    process.stdin.destroy();
    await rm(home, { force: true, recursive: true });
  }
}
