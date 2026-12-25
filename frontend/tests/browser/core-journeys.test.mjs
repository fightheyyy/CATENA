import assert from "node:assert/strict";
import { before, after, test } from "node:test";
import fs from "node:fs/promises";
import path from "node:path";
import { chromium } from "playwright";
import { fixtureServer, fakeToken } from "./fixture.mjs";
import { populateWorkspace } from "./workspace-sample.mjs";

let browser;
before(async () => { browser = await chromium.launch({ headless: true, executablePath: process.env.OPENFLYWHEEL_BROWSER_EXECUTABLE || undefined }); });
after(async () => { await browser?.close(); });

async function setup(t, options = {}) {
  const fixture = await fixtureServer();
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, permissions: ["clipboard-read", "clipboard-write"], ...options });
  const page = await context.newPage();
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  t.after(async () => { await context.close(); await fixture.close(); assert.deepEqual(errors, [], "no uncaught browser exceptions"); });
  return { ...fixture, page, context };
}

async function visible(locator) { await locator.waitFor({ state: "visible" }); }
async function noOverflow(page) { assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth), false); }
async function screenshot(page, name) {
  if (!process.env.OPENFLYWHEEL_BROWSER_ARTIFACTS) return;
  await fs.mkdir(process.env.OPENFLYWHEEL_BROWSER_ARTIFACTS, { recursive: true });
  await page.screenshot({ path: path.join(process.env.OPENFLYWHEEL_BROWSER_ARTIFACTS, name + "-viewport.png") });
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.screenshot({ path: path.join(process.env.OPENFLYWHEEL_BROWSER_ARTIFACTS, name + ".png"), fullPage: true });
}

test("Settings and Agent routes avoid unrelated endpoints; failed reads remain recoverable", async (t) => {
  const { page, origin, state } = await setup(t);
  await page.goto(origin + "/settings");
  await visible(page.getByRole("heading", { name: "设置", exact: true }));
  assert.deepEqual(state.requests.map((item) => item.path), ["/v1/auth/session"]);
  state.failAgents = true;
  await page.goto(origin + "/agents");
  await visible(page.getByText("Agent query temporarily failed", { exact: true }));
  await page.locator(".account-trigger").click();
  await page.getByRole("menuitem", { name: /设置/ }).click();
  await visible(page.getByRole("heading", { name: "设置", exact: true }));
  state.failAgents = false;
  await page.goto(origin + "/agents");
  await visible(page.locator(".agent-trace-list button").nth(1));
  assert.equal(state.requests.some((item) => ["/v1/issues", "/v1/cases", "/v1/runtimes", "/v1/traces"].includes(item.path)), false);
  state.failAgents = true;
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await visible(page.getByText("Agent query temporarily failed", { exact: true }));
  await visible(page.locator(".agent-detail"));
  state.failAgents = false;
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await page.getByText("Agent query temporarily failed", { exact: true }).waitFor({ state: "hidden" });
});

test("An empty workspace starts at Traces with four top-level modules", async (t) => {
  const { page, origin, state } = await setup(t);
  state.agents = []; state.emptyTraces = true; state.jobs = false;
  await page.goto(origin);
  await visible(page.getByText("等待第一条 Trace", { exact: true }));
  assert.deepEqual(await page.locator(".sidebar nav button").allTextContents(), ["Traces", "评测 CI", "Managed Agent", "接入与模型"]);
  assert.equal(state.requests.some(item => ["/v1/analysis-jobs"].includes(item.path)), false);
});

test("Leaving a slow route cancels its request and permits Settings immediately", async (t) => {
  const { page, origin, state } = await setup(t);
  state.holdAgents = true;
  await page.goto(origin + "/agents");
  await visible(page.locator(".sidebar"));
  await page.locator(".account-trigger").click();
  await page.getByRole("menuitem", { name: /设置/ }).click();
  await visible(page.getByRole("heading", { name: "设置", exact: true }));
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.equal(state.heldClosed, true);
});

test("Recent Trace opens the exact record, including reload, history and an out-of-window deep link", async (t) => {
  const { page, origin, state } = await setup(t);
  await page.goto(origin + "/agents");
  await page.locator(".agent-trace-list button").nth(1).click();
  await page.waitForURL(/trace=trace-second/);
  await visible(page.locator("#selected-trace-detail").getByText("trace-second", { exact: true }));
  const beforeRefresh = state.requests.filter((item) => item.path === "/v1/traces/trace-second").length;
  const refreshedDetail = page.waitForResponse((response) => response.url().endsWith("/v1/traces/trace-second"));
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await refreshedDetail;
  assert.ok(state.requests.filter((item) => item.path === "/v1/traces/trace-second").length > beforeRefresh);
  await page.reload();
  await visible(page.locator("#selected-trace-detail").getByText("trace-second", { exact: true }));
  await page.goBack();
  await visible(page.locator(".agent-detail"));
  state.emptyTraces = true;
  await page.goto(origin + "/traces?agent=agent-fixture&trace=trace-outside-window");
  await visible(page.locator('.trace-detail-identity [title="trace-outside-window"]'));
  await noOverflow(page);
  await screenshot(page, "trace-desktop");
});

test("Trace mobile detail supports direct links, failures, retry and return to the index", async (t) => {
  const { page, origin, state } = await setup(t, { viewport: { width: 390, height: 844 } });
  state.failTrace = true;
  await page.goto(origin + "/traces?agent=agent-fixture&trace=trace-second");
  await visible(page.getByText("Requested Trace was not found", { exact: true }));
  await visible(page.getByRole("button", { name: "返回 Trace 列表" }));
  state.failTrace = false;
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await visible(page.locator("#selected-trace-detail").getByText("trace-second", { exact: true }));
  await noOverflow(page);
  await screenshot(page, "trace-mobile");
  await page.getByRole("button", { name: "返回 Trace 列表" }).click();
  assert.equal(await page.locator(".trace-index").isVisible(), true);
  assert.equal(await page.locator(".trace-detail-shell").isVisible(), false);
});

test("Analysis polling publishes sourced unverified artifacts and cancellation retains acknowledgement", async (t) => {
 const {page,origin,state}=await setup(t);
 await page.goto(origin+"/evolution?job=job-fixture");
 await visible(page.getByRole("heading",{name:"评测 CI",exact:true}));
 await page.getByRole("button",{name:"取消任务",exact:true}).click();
 await page.getByRole("button",{name:"取消任务",exact:true}).waitFor();
 state.jobComplete=true;
 await visible(page.getByRole("heading",{name:"候选与验证"}));
 await page.getByText("AGENTS.md", {exact:true}).click();
 await visible(page.getByText('Inspect evidence before acting.',{exact:false}));
 await page.getByText("来源与执行详情",{exact:true}).click();
 await visible(page.getByText("No real verifier executed",{exact:false}));
 assert.equal(state.requests.some(r=>r.path==="/v1/analysis-jobs/job-fixture/cancel"),true);
 assert.equal(state.requests.some(r=>r.path.startsWith("/v1/experiments")||r.path.startsWith("/v1/evolution-jobs")),false);
 await page.setViewportSize({width:390,height:844}); await noOverflow(page);
});

test("Agent setup copies a shell-safe secret only to clipboard and recovers first-data checks", async (t) => {
  const { page, origin, state } = await setup(t);
  state.agents = [];
  state.failConnection = true;
  await page.goto(origin + "/api-keys");
  await page.getByRole("textbox", { name: "目标 Agent 名称", exact: true }).fill("O'Brien 本地 Agent");
  await page.getByRole("button", { name: "生成接入密钥", exact: true }).click();
  await visible(page.getByText("检测失败，尚未确认接入状态", { exact: true }));
  const guide = page.locator(".agent-connection-guide");
  await guide.getByRole("combobox").selectOption("powershell");
  assert.ok((await guide.locator("pre").innerText()).includes("<OPENFLYWHEEL_API_KEY>"));
  await guide.getByRole("button", { name: "复制完整配置" }).click();
  await visible(guide.getByRole("button", { name: "配置已复制" }));
  const clipboard = await page.evaluate(() => navigator.clipboard.readText());
  assert.ok(clipboard.includes(fakeToken));
  assert.ok(clipboard.includes("O''Brien"));
  assert.equal((await page.content()).includes(fakeToken), false);
  assert.equal(await page.evaluate((key) => JSON.stringify(localStorage).includes(key), fakeToken), false);
  await noOverflow(page);
  await screenshot(page, "setup-desktop");
  state.failConnection = false;
  await guide.getByRole("button", { name: "重新检测" }).click();
  await visible(page.getByText("等待首条 Trace 或对话", { exact: true }));
  state.connected = true;
  await visible(page.getByText("已收到这个 Agent 的数据", { exact: true }));
  await guide.getByRole("button", { name: "查看 Agent", exact: true }).click();
  await page.waitForURL(/agents\?agent=new-agent/);
  await visible(page.locator(".agent-detail h2").getByText("O'Brien 本地 Agent", { exact: true }));
});

test("Connection setup fits 390px in English and dark appearance", async (t) => {
  const { page, origin } = await setup(t, { viewport: { width: 390, height: 844 } });
  await page.addInitScript(() => { localStorage.setItem("catena.locale", "en"); localStorage.setItem("catena.theme", "dark"); });
  await page.goto(origin + "/api-keys");
  await page.getByRole("button", { name: "Setup", exact: true }).click();
  await visible(page.locator(".agent-connection-guide"));
  await noOverflow(page);
  assert.deepEqual(await page.locator(".sidebar nav button").evaluateAll((buttons) => buttons.filter((button) => button.scrollWidth > button.clientWidth).map((button) => button.textContent.trim())), []);
  await screenshot(page, "setup-mobile-dark-en");
});

test("Studio saves Skills and tool permissions, reloads them and runs the saved definition", async (t) => {
  const { page, origin, state } = await setup(t);
  state.modelConfigured = true;
  await page.goto(origin + "/studio");
  await page.getByRole("textbox", { name: "分析 Agent 名称", exact: true }).fill("格式分析 Agent");
  await page.getByRole("textbox", { name: "System Prompt", exact: true }).fill("Investigate formatting with evidence");
  await page.getByRole("button", { name: "Skills", exact: true }).click();
  await page.getByRole("button", { name: "添加 Skill", exact: true }).click();
  await page.getByRole("textbox", { name: /Skill 名称/ }).fill("format-analysis");
  await page.getByRole("textbox", { name: "SKILL.md", exact: true }).fill("Check JSON formatting first");
  await page.getByRole("button", { name: "Tools", exact: true }).click();
  await page.getByRole("checkbox", { name: /列出任务记录/ }).uncheck();
  await page.getByRole("button", { name: "保存分析 Agent", exact: true }).click();
  await visible(page.getByRole("status"));
  assert.deepEqual(state.definitions[0].tools, ["get_trace"]);
  assert.equal(state.definitions[0].skills[0].content, "Check JSON formatting first");
  await page.reload();
  await visible(page.getByRole("heading", { name: "格式分析 Agent", exact: true }));
  await page.getByRole("button", { name: "选择分析对象", exact: true }).click();
  await page.getByRole("button", { name: "开始分析", exact: true }).click();
  await page.waitForURL(/job=job-fixture/);
  assert.equal(state.analysisInput.agent_definition_id, "definition-fixture");
  assert.equal(state.analysisInput.trace_id, "trace-first");
  await visible(page.locator(".report-participants").getByText("格式分析 Agent · v1", { exact: true }));
  await visible(page.locator(".report-participants").getByText("浏览器测试 Agent", { exact: true }));
});

test("Traces and Eval CI preserve exact evidence, datasets and review links", async (t) => {
  const { page, origin, state } = await setup(t);
  populateWorkspace(state);
  await page.goto(origin + "/traces");
  await visible(page.locator(".trace-index"));
  await page.goto(origin + "/traces?agent=agent-fixture&trace=sample-trace-3");
  await visible(page.locator('.trace-detail-identity [title="sample-trace-3"]'));
  await page.locator(".sidebar nav").getByRole("button", { name: "评测 CI", exact: true }).click();
  await visible(page.getByRole("button", { name: "冻结数据集", exact: true }));
  await visible(page.getByRole("button", { name: "对比评测", exact: true }));
  await page.getByRole("button", { name: "对比评测", exact: true }).click();
  await visible(page.getByRole("heading", { name: "评测 CI", exact: true }));
  await noOverflow(page);
});

test("Reports retains tasks when reads fail and can retry", async (t) => {
  const { page, origin, state } = await setup(t);
  state.failJobs = true;
  await page.goto(origin + "/reports");
  await visible(page.getByRole("alert").filter({ hasText: "Output query temporarily failed" }));
  state.failJobs = false;
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await page.getByRole("alert").filter({ hasText: "Output query temporarily failed" }).waitFor({ state: "hidden" });
});

test("Four mobile modules remain reachable and old assistant links open Managed Agent", async (t) => {
  const { page, origin } = await setup(t, { viewport: { width: 390, height: 844 } });
  await page.goto(origin);
  await visible(page.locator(".trace-index"));
  await noOverflow(page);
  const nav = await page.locator(".sidebar nav").boundingBox();
  assert.ok(nav.y >= 740 && nav.y + nav.height <= 845);
  await page.locator(".sidebar nav").getByRole("button", { name: "Managed Agent", exact: true }).click();
  await visible(page.getByRole("heading", { name: "Managed Agent", exact: true }));
  await noOverflow(page);
  await page.goto(origin + "/assistant?agent=agent-fixture");
  await visible(page.getByRole("heading", { name: "Managed Agent", exact: true }));
  assert.equal(await page.locator('.sidebar nav [aria-current="page"]').innerText(), "Managed Agent");
});

// UI protocol fixture only; this synthetic table is not Agent quality evidence.
test("Compare preserves unknown cost and Human Review records an explicit decision", async (t) => {
 const { page, origin, state } = await setup(t);
 state.jobComplete = true;
 const artifact = state.completedJob.artifacts[0];
 artifact.validation_status = "review_required";
 const trial = { valid: true, rewards: { reward: 1 }, input_tokens: 10, output_tokens: 2, seconds: 1.5, cost_usd: null, tool_calls: 5, nonzero_command_exits: null };
 artifact.provenance = {compare: [{case_id: "protocol-fixture", held_out: false, baseline: trial, candidate: trial}]};
 await page.goto(origin + "/evolution?job=job-fixture");
 await visible(page.getByRole("heading", {name: "基线 / 候选对比", exact: true}));
 assert.match(await page.locator("table").innerText(), /1 \/ 1/);
 assert.match(await page.locator("table").innerText(), /\? \/ 5/);
 const form = page.getByRole("form", {name: "Human Review", exact: true});
 await form.getByLabel("决定理由", {exact: true}).fill("Reviewed synthetic UI fixture only.");
 await form.getByRole("button", {name: "保存审阅决定"}).click();
 await visible(page.getByRole("heading", {name: "人工审阅 · 已拒绝", exact: true}));
 assert.equal(state.completedJob.reviews.length, 1);
 assert.equal(await page.getByRole("button", {name: "删除任务", exact: true}).isDisabled(), true);
 await page.reload();
 await visible(page.getByRole("heading", {name: "人工审阅 · 已拒绝", exact: true}));
 await noOverflow(page);
});

// Presentation fixture: verify reading order and the explicit human gate, not Agent quality.
test("Analysis report is visible before collapsed history on narrow screens", async (t) => {
 const {page, origin, state} = await setup(t, {viewport: {width: 765, height: 755}});
 state.jobComplete = true;
 state.completedJob.pipeline = "analyze";
 state.completedJob.objective = "核对路径发现失败";
 state.completedJob.artifacts[0].type = "analysis_report";
 state.completedJob.artifacts[0].payload = {summary: "执行目录与预期不一致。", problems: [{title: "错误的路径假设", evidence: "工具报告路径不存在。", evidence_refs: ["trace-first:span-1"], hypothesis: "未先发现实际目录。", uncertainty: "尚未独立复现。"}]};
 await page.goto(origin + "/issues?job=job-fixture");
 await visible(page.getByText("执行目录与预期不一致。", {exact: true}));
 assert.equal(await page.locator("#analysis-job-list").isVisible(), false);
 assert.ok((await page.locator(".analysis-summary").boundingBox()).y < 650);
 assert.equal(state.requests.some(r=>r.path === "/v1/evaluation-cases"), false);
 await page.getByRole("button", {name: "选择数据集，启动优化", exact: true}).click();
 await page.getByLabel("数据集版本", {exact: true}).selectOption("fixture-dataset");
 await page.getByRole("button", {name: "暂不优化", exact: true}).click();
 assert.equal(state.requests.some(r=>r.path === "/v1/analysis-jobs" && r.method === "POST"), false);
 await page.getByRole("button", {name: /任务记录/}).click();
 await visible(page.locator("#analysis-job-list"));
 await page.locator(".analysis-job-row").click();
 assert.equal(await page.locator("#analysis-job-list").isVisible(), false);
 await page.setViewportSize({width:390,height:844});
 await noOverflow(page);
 await screenshot(page, "analysis-report-mobile");
});

test("Managed Agent limits RSI skills across save, reload and launch", async t => {
  const { page, origin, state } = await setup(t);
  state.modelConfigured = true;
  await page.goto(origin + "/studio");
  await page.getByRole("textbox", { name: "分析 Agent 名称", exact: true }).fill("代码审查助手");
  const workflow = page.getByRole("button", { name: "Workflows", exact: true });
  await page.getByRole("button", { name: "Skills", exact: true }).click();
  await page.getByRole("button", { name: "在工作流中配置 RSI Skills" }).click();
  await page.getByLabel("运行流程").selectOption("flywheel");
  const methods = page.locator(".rsi-methods");
  await methods.getByLabel(/GEPA/).uncheck();
  await screenshot(page, "rsi-methods");
  await methods.getByLabel(/Single-shot/).uncheck();
  assert.ok(await methods.getByLabel(/Reflexion/).isDisabled());
  await page.getByRole("button", { name: "保存分析 Agent", exact: true }).click();
  await visible(page.getByRole("status"));
  assert.deepEqual(state.definitions[0].strategies, ["reflexion-multi-round"]);
  await page.reload();
  await visible(page.getByRole("heading", { name: "代码审查助手", exact: true }));
  await page.getByRole("button", { name: "选择分析对象", exact: true }).click();
  assert.deepEqual(await page.locator('select[name="strategy"] option').allTextContents(), ["Reflexion"]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "选择分析对象", exact: true }).click();
  await workflow.click();
  await visible(methods);
  await noOverflow(page);
  await screenshot(page, "rsi-mobile");
});
