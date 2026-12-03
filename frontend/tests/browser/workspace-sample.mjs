// Synthetic data for browser acceptance and local design previews only.
import { agent, traces } from "./fixture.mjs";

export function populateWorkspace(state) {
  const now = Date.now();
  const iso = (minutes) => new Date(now - minutes * 60000).toISOString();
  state.agents = [
    { ...agent, display_name: "我的 Codex", trace_count: 4, span_count: 32 },
    { ...agent, agent_id: "claude-fixture", display_name: "Claude · 日常开发", runtime_kind: "claude_code", trace_count: 3, span_count: 19 },
    { ...agent, agent_id: "research-fixture", display_name: "研究助手", runtime_kind: "generic", trace_count: 1, span_count: 8 },
  ];
  const titles = [
    "把 CATENA 的首页，变成一个舒服的工作空间",
    "梳理这周的产品思考，保留有用的决定",
    "为什么这次部署变慢了？一起检查请求链路",
    "为新功能补上空状态和错误恢复",
    "整理 Agent 的使用习惯与重复问题",
    "重构记忆页面，让内容更容易阅读",
    "比较几种 Trace 的导出方式",
    "核对改动，再写一份简洁的更新记录",
  ];
  state.traces = titles.map((title, i) => ({ ...traces[i % 2], trace_id: `sample-trace-${i + 1}`,
    agent_id: state.agents[i % 3].agent_id, service_name: state.agents[i % 3].display_name,
    session_id: `sample-session-${i + 1}`, input_preview: title, span_count: 4 + i,
    error_count: i === 2 ? 1 : 0, start_time: iso(i * 76 + 10), end_time: iso(i * 76 + 9) }));
  state.jobComplete = true;
  state.completedJob.objective = "消除工具重试循环并规范最终输出格式（L1 Prompt + L2 Harness Policy + L3 DSH Plugin）";
  state.completedJob.artifacts[0].payload.files = {
    "dsh-system-prompt.json": JSON.stringify({ personaPrefix: "先检查工具结果与退出码，再进入下一步；返回干净的最终结果。" }, null, 2),
    "dsh-harness-policy.json": JSON.stringify({ maxParallelToolCalls: 2, maxToolRetries: 2, maxOutputChars: 8192, loopGuardThreshold: 3 }, null, 2),
    ".dsh/plugins/output-guard.mjs": [
      "// Guarded DSH Cordis middleware — runs in frozen VM with zero host imports",
      "function register(api) {",
      '  api.addPromptSection("clean-output", "Return raw verified values without extra markdown wrappers.");',
      "  api.afterModelOutput((text) => text.replace(/^```[a-z]*\\n|\\n```$/g, \"\").trim());",
      "}",
    ].join("\n"),
  };
  state.completedJob.source_trace_ids = state.traces.slice(0, 2).map(t=>t.trace_id);
  state.memories = [
    "CATENA 的界面应该精简、优美，让人愿意每天打开。复杂的运行详情可以按需展开，内容本身应该优先。",
    "产品需要连接多个 Agent，把经历、记忆与可复用产出放在同一个空间。",
    "每个结论都要保留它的来源，方便回到当时的对话或 Trace 重新理解。",
    "上线前先在本地验证主要流程，尤其是空状态、错误提示和手机阅读体验。",
    "一份好用的方法应该可以带走，在下一次 Agent 工作时继续使用。",
    "用实际的任务经历理解工作习惯，避免从零散记录中给一个人贴标签。",
  ].map((content, i) => ({ id: String(i + 1), content, created_at: iso(i * 125),
    metadata: { conversation_id: `sample-conversation-${i + 1}`, agent_id: state.agents[i % 3].agent_id } }));
  state.systemStatus = {
    status: "ready",
    trace_store: "available",
    harness: {
      mode: "managed_resident_brain",
      sandbox_policy: "lazy_turn_local_no_egress",
      brain_turns: {
        active_workers: 2,
        running: 1,
        queued: 0,
        completed: 14,
        failed: 1,
        unsafe_side_effect_blocked: 0,
      },
    },
  };
  state.modelConfigured = true;
  state.definitions = [
    {
      id: "def-codex-investigator",
      revision: 3,
      name: "Codex 根因诊断与 RSI 飞轮",
      description: "自动排查工具重试与环境缺失故障，产出 Harbor 验证补丁",
      model: "",
      system_prompt: "根据目标 Agent 的运行记录定位根因，引用具体 Trace/Span 证据，输出可验证的 AGENTS.md / SKILL.md 改进方案。",
      skills: [{ name: "trace-forensics", content: "先检查 error span 与非零退出码，再验证上下文是否缺依赖命令。" }],
      tools: ["list_traces", "get_trace", "shell"],
      workflow: "flywheel",
    },
    {
      id: "def-claude-auditor",
      revision: 1,
      name: "Claude Code 链路取证 Agent",
      description: "只读调查跨工具调用失败，不触发沙箱副作用",
      model: "",
      system_prompt: "仅使用只读 Trace 工具定位 Claude Code 失败原因，明确列出观察事实、根因假设与不确定性。",
      skills: [],
      tools: ["list_traces", "get_trace"],
      workflow: "investigate",
    },
  ];
  state.memoryReady = true;
  state.memorySearch = { success: true, query: "产品", search_time_ms: 21,
    facts: [{ ...state.memories[0], score: .93 }],
    conversations: [{ id: "conversation-match", title: "关于工作空间的讨论", content: "把阅读体验放在第一位，先展示内容，再按需查看技术详情。", score: .86, metadata: { conversation_id: "sample-conversation-1" } }],
    topics: [{ id: "topic-match", title: "产品方向", content: "从经历中积累可以带走的方法。", score: .81 }] };
}
