import assert from "node:assert/strict";
import vm from "node:vm";

const POLICY_INT_BOUNDS = {
  maxParallelToolCalls: [1, 8],
  maxToolRetries: [0, 5],
  maxOutputChars: [512, 65536],
  maxTurnSeconds: [10, 900],
  loopGuardThreshold: [1, 10],
};
const POLICY_BOOL_KEYS = new Set(["includeHarnessIdentity", "includeRuntimeContext"]);
const PLUGIN_NAME_RE = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
const PLUGIN_REGISTER_RE = /(?:\bfunction\s+register\s*\(|\b(?:const|let|var)\s+register\s*=)/;
const PLUGIN_FORBIDDEN = [
  ["import statement or dynamic import", /\bimport\b/],
  ["require() call", /\brequire\s*\(/],
  ["node: builtin reference", /node:/],
  ["child_process reference", /child_process/],
  ["process global", /\bprocess\b/],
  ["globalThis / global object", /\b(?:globalThis|global)\b/],
  ["dynamic code execution (eval/Function)", /\b(?:eval|Function)\s*\(/],
  ["network primitive (fetch/WebSocket/XHR)", /\b(?:fetch\s*\(|WebSocket|XMLHttpRequest)/],
  ["runtime global (Bun/Deno)", /\b(?:Bun|Deno)\b/],
  ["prototype/reflection escape", /(?:\b__proto__\b|\bconstructor\s*\.\s*constructor\b|\bReflect\b|\bProxy\b)/],
  ["telemetry or verifier tampering", /(?:openflywheel-answer|\/tmp\/openflywheel|OTEL_|catena_)/],
];

export const DEFAULT_HARNESS_POLICY = Object.freeze({
  maxParallelToolCalls: 1,
  maxToolRetries: 2,
  maxOutputChars: 65536,
  maxTurnSeconds: 180,
  loopGuardThreshold: 3,
  includeHarnessIdentity: false,
  includeRuntimeContext: false,
});

export function resolveHarnessPolicy(raw) {
  if (raw == null) return { ...DEFAULT_HARNESS_POLICY };
  assert.ok(typeof raw === "object" && !Array.isArray(raw), "harnessPolicy must be an object");
  const resolved = { ...DEFAULT_HARNESS_POLICY };
  for (const [key, value] of Object.entries(raw)) {
    if (key in POLICY_INT_BOUNDS) {
      const [low, high] = POLICY_INT_BOUNDS[key];
      assert.ok(Number.isInteger(value) && value >= low && value <= high, `harnessPolicy.${key} out of range [${low}, ${high}]`);
      resolved[key] = value;
    } else if (POLICY_BOOL_KEYS.has(key)) {
      assert.equal(typeof value, "boolean", `harnessPolicy.${key} must be boolean`);
      resolved[key] = value;
    } else {
      throw new Error(`Unsupported harnessPolicy key: ${key}`);
    }
  }
  return resolved;
}

export function validatePluginSource(name, source) {
  assert.ok(typeof name === "string" && PLUGIN_NAME_RE.test(name), `Invalid DSH plugin name: ${name}`);
  assert.ok(typeof source === "string" && source.trim().length > 0, `Empty DSH plugin: ${name}`);
  assert.ok(Buffer.byteLength(source, "utf8") <= 16384, `DSH plugin exceeds 16 KiB: ${name}`);
  assert.ok(PLUGIN_REGISTER_RE.test(source), `DSH plugin ${name} must define register(api)`);
  for (const [label, pattern] of PLUGIN_FORBIDDEN) {
    if (pattern.test(source)) {
      throw new Error(`DSH plugin ${name} blocked by static security gate: ${label}`);
    }
  }
}

export function loadGuardedPlugins(pluginsMap) {
  const beforeInputHooks = [];
  const afterOutputHooks = [];
  const promptSections = [];
  if (!pluginsMap) return { beforeInputHooks, afterOutputHooks, promptSections };
  assert.ok(typeof pluginsMap === "object" && !Array.isArray(pluginsMap), "plugins must be a mapping");
  const entries = Object.entries(pluginsMap);
  assert.ok(entries.length <= 8, "DSH targets allow at most 8 plugins");

  for (const [name, source] of entries) {
    validatePluginSource(name, source);
    const api = Object.freeze({
      beforeModelInput(fn) {
        assert.equal(typeof fn, "function", `plugin ${name}: beforeModelInput expects a function`);
        beforeInputHooks.push({ name, fn });
      },
      afterModelOutput(fn) {
        assert.equal(typeof fn, "function", `plugin ${name}: afterModelOutput expects a function`);
        afterOutputHooks.push({ name, fn });
      },
      addPromptSection(sectionName, text) {
        assert.ok(typeof sectionName === "string" && sectionName.trim(), `plugin ${name}: sectionName required`);
        assert.ok(typeof text === "string" && text.trim(), `plugin ${name}: section text required`);
        assert.ok(!text.includes("{{"), `plugin ${name}: template markers not allowed`);
        promptSections.push({ name: `plugin:${name}:${sectionName.trim()}`, text });
      },
    });
    const sandbox = Object.create(null);
    sandbox.__openflywheelApi = api;
    vm.createContext(sandbox, { codeGeneration: { strings: false, wasm: false } });
    const wrapped = `"use strict";\n${source}\n;if (typeof register !== "function") { throw new Error("register(api) not defined"); }\nregister(__openflywheelApi);\n`;
    vm.runInContext(wrapped, sandbox, { filename: `dsh-plugin:${name}.mjs`, timeout: 200 });
  }

  return { beforeInputHooks, afterOutputHooks, promptSections };
}

export function applyTextHooks(hooks, initialText) {
  let current = String(initialText ?? "");
  for (const { name, fn } of hooks) {
    const next = fn(current);
    assert.equal(typeof next, "string", `DSH plugin ${name} hook must return a string`);
    current = next;
  }
  return current;
}
