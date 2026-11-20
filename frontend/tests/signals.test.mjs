import assert from "node:assert/strict";
import test from "node:test";
import {
  buildBaselineMap,
  buildCliApplyCommand,
  buildCliEvolveCommand,
  buildCliPullCommand,
  buildCliRollbackCommand,
  buildCodingAgentPrompt,
  defaultBaselineForHarness,
  deriveFallbackSignals,
  filterSignals,
  inferTargetHarness,
  signalStageMeta,
} from "../src/signals.ts";

test("deriveFallbackSignals ignores healthy traces, computes metrics/trends, and flags post-release regressions", () => {
  const agents = [{ agent_id: "codex-1", display_name: "我的 Codex" }];
  const traces = [
    {
      trace_id: "ok-1",
      agent_id: "codex-1",
      root_name: "agent.turn",
      service_name: "Codex",
      span_count: 5,
      error_count: 0,
      duration_ms: 900,
      start_time: "2026-11-19T10:00:00Z",
      end_time: "2026-11-19T10:00:01Z",
    },
    {
      trace_id: "err-1",
      agent_id: "codex-1",
      root_name: "agent.turn",
      input_preview: "查找 handleCommand",
      service_name: "Codex",
      span_count: 4,
      error_count: 2,
      duration_ms: 2100,
      start_time: "2026-11-19T10:01:00Z",
      end_time: "2026-11-19T10:01:02Z",
    },
    {
      trace_id: "err-2",
      agent_id: "codex-1",
      root_name: "agent.turn",
      input_preview: "查找 AuthMiddleware",
      service_name: "Codex",
      span_count: 6,
      error_count: 2,
      duration_ms: 2500,
      start_time: "2026-11-19T10:15:00Z",
      end_time: "2026-11-19T10:15:02Z",
    },
  ];
  const jobs = [
    {
      job_id: "job-analyze-1",
      pipeline: "analyze",
      state: "completed",
      source_trace_ids: ["err-1"],
      stages: [],
      artifacts: [],
      created_at: "2026-11-19T10:06:00Z",
      updated_at: "2026-11-19T10:06:30Z",
    },
    {
      job_id: "job-improve-1",
      pipeline: "improve",
      analysis_job_id: "job-analyze-1",
      state: "completed",
      source_trace_ids: ["err-1"],
      stages: [],
      artifacts: [{ id: "art-1", job_id: "job-improve-1", type: "improvement_candidate", schema_version: "1", evidence_refs: [], payload: {}, provenance: {}, validation_status: "review_required", created_at: "2026-11-19T10:07:00Z" }],
      reviews: [{ artifact_id: "art-1", decision: "adopt", reason: "Pass 1/1, regression 0", reviewer: "chan", created_at: "2026-11-19T10:08:00Z" }],
      created_at: "2026-11-19T10:07:00Z",
      updated_at: "2026-11-19T10:08:00Z",
    },
  ];

  const result = deriveFallbackSignals(traces, jobs, agents);
  assert.equal(result.summary.scanned_traces, 3);
  assert.equal(result.summary.failing_traces, 2);
  assert.equal(result.summary.p95_duration_ms, 2500);
  assert.equal(result.summary.error_rate, 0.667);
  assert.equal(result.summary.regressed_count, 1);
  assert.equal(result.signals.length, 1);
  assert.equal(result.signals[0].severity, "critical");
  assert.equal(result.signals[0].affected_traces, 2);
  assert.equal(result.signals[0].occurrence_count, 4);
  assert.equal(result.signals[0].latest_trace_id, "err-2");
  assert.equal(result.signals[0].stage, "regressed");
  assert.equal(result.signals[0].regressed, true);
  assert.equal(result.signals[0].trend_buckets?.length, 7);
});

test("filterSignals, signalStageMeta, and Coding Agent bridge helpers work cleanly", () => {
  const sample = [
    {
      id: "sig-1",
      fingerprint: "sig-1",
      detector_id: "tool_retry_loop",
      category: "retry_loop",
      severity: "critical",
      title: "工具 shell 连续退出异常 exit_code=127",
      signature: "rg: command not found",
      agent_id: "codex-1",
      agent_name: "我的 Codex",
      tool_name: "shell",
      exit_code: "127",
      occurrence_count: 4,
      affected_traces: 2,
      first_seen_at: "2026-11-19T10:00:00Z",
      last_seen_at: "2026-11-19T10:05:00Z",
      latest_trace_id: "t-2",
      sample_input: "rg handleCommand .",
      sample_error: "zsh: command not found: rg (exit_code=127)",
      trace_ids: ["t-1", "t-2"],
      stage: "regressed",
      regressed: true,
      recommended_objective: "fix rg",
    },
    {
      id: "sig-2",
      fingerprint: "sig-2",
      detector_id: "tool_execution_error",
      category: "tool_error",
      severity: "high",
      title: "工具 read_file 执行失败",
      signature: "permission denied",
      agent_id: "claude-1",
      agent_name: "Claude",
      tool_name: "read_file",
      occurrence_count: 1,
      affected_traces: 1,
      first_seen_at: "2026-11-19T10:00:00Z",
      last_seen_at: "2026-11-19T10:05:00Z",
      latest_trace_id: "t-3",
      trace_ids: ["t-3"],
      stage: "resolved",
      recommended_objective: "fix read_file",
    },
  ];

  assert.equal(filterSignals(sample, "rg:", "all", "all").length, 1);
  assert.equal(filterSignals(sample, "", "all", "regressed").length, 1);
  assert.equal(filterSignals(sample, "", "all", "closed").length, 1);
  assert.equal(signalStageMeta("regressed", "zh").label, "发版后复发");
  assert.equal(signalStageMeta("adopted", "en").step, 4);

  const cmd = buildCliPullCommand("sig-1", "http://127.0.0.1:8080/");
  assert.equal(cmd, "openflywheel-cli pull sig-1 --url 'http://127.0.0.1:8080'");
  const prompt = buildCodingAgentPrompt(sample[0], "http://127.0.0.1:8080");
  assert.ok(prompt.includes("REGRESSED AFTER RELEASE"));
  assert.ok(prompt.includes("rg handleCommand ."));
});

test("multi-harness baseline builders, harness inference, and CLI evolve/apply/rollback helpers", () => {
  assert.equal(inferTargetHarness({ runtime_kind: "claude_code", display_name: "Claude", agent_id: "c1" }), "claude-code");
  assert.equal(inferTargetHarness({ runtime_kind: "codex", display_name: "Codex", agent_id: "x1" }), "codex");
  assert.equal(inferTargetHarness({ runtime_kind: "dsh", display_name: "DSH", agent_id: "d1" }), "dsh");
  assert.equal(inferTargetHarness(undefined), "codex");

  assert.equal(defaultBaselineForHarness("codex").filePath, "AGENTS.md");
  assert.equal(defaultBaselineForHarness("claude-code").filePath, "CLAUDE.md");
  assert.equal(defaultBaselineForHarness("dsh").filePath, "dsh-system-prompt.json");

  assert.deepEqual(buildBaselineMap("codex", "# rules"), { "AGENTS.md": "# rules" });
  assert.deepEqual(buildBaselineMap("claude-code", "# claude"), { "CLAUDE.md": "# claude" });
  assert.deepEqual(buildBaselineMap("dsh", "Be helpful."), {
    "dsh-system-prompt.json": JSON.stringify({ personaPrefix: "Be helpful." }),
  });
  assert.deepEqual(buildBaselineMap("dsh", '{"personaPrefix":"Already JSON"}'), {
    "dsh-system-prompt.json": JSON.stringify({ personaPrefix: "Already JSON" }),
  });

  assert.equal(buildCliEvolveCommand("sig-1"), "openflywheel-cli evolve sig-1 --yes --wait");
  assert.equal(buildCliApplyCommand("job-9"), "openflywheel-cli apply job-9 --adopt");
  assert.equal(buildCliRollbackCommand("job-9"), "openflywheel-cli rollback job-9");
});
