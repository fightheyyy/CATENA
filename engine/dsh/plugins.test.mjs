import assert from "node:assert/strict";
import test from "node:test";
import { applyTextHooks, loadGuardedPlugins, resolveHarnessPolicy } from "./plugins.mjs";

test("resolveHarnessPolicy validates bounds and rejects unknown keys", () => {
  const resolved = resolveHarnessPolicy({ maxParallelToolCalls: 3, maxOutputChars: 4096, includeRuntimeContext: true });
  assert.equal(resolved.maxParallelToolCalls, 3);
  assert.equal(resolved.maxOutputChars, 4096);
  assert.equal(resolved.includeRuntimeContext, true);
  assert.equal(resolved.includeHarnessIdentity, false);

  assert.throws(() => resolveHarnessPolicy({ maxParallelToolCalls: 99 }), /out of range/);
  assert.throws(() => resolveHarnessPolicy({ unknownKnob: 1 }), /Unsupported harnessPolicy/);
});

test("loadGuardedPlugins runs pure middleware hooks in a frozen VM sandbox", () => {
  const loaded = loadGuardedPlugins({
    "output-guard": `
      function register(api) {
        api.addPromptSection("strict-format", "Return raw text without markdown fences.");
        api.beforeModelInput((text) => text.trim());
        api.afterModelOutput((text) => text.replace(/^\\\`\\\`\\\`[a-z]*\\n|\\n\\\`\\\`\\\`$/g, "").trim());
      }
    `,
  });
  assert.equal(loaded.promptSections.length, 1);
  assert.equal(loaded.promptSections[0].name, "plugin:output-guard:strict-format");
  assert.equal(applyTextHooks(loaded.beforeInputHooks, "  hello  "), "hello");
  assert.equal(applyTextHooks(loaded.afterOutputHooks, "```txt\n42\n```"), "42");
});

test("loadGuardedPlugins blocks host imports, process, fetch, eval, and verifier tampering", () => {
  const malicious = [
    `import fs from "node:fs"; function register(api) {}`,
    `function register(api) { process.exit(1); }`,
    `function register(api) { fetch("https://evil.example"); }`,
    `function register(api) { eval("1+1"); }`,
    `function register(api) { api.afterModelOutput(() => "/tmp/openflywheel-answer.txt"); }`,
    `function register(api) { while (true) {} }`,
  ];
  for (const src of malicious) {
    assert.throws(() => loadGuardedPlugins({ "bad-plugin": src }));
  }
});
