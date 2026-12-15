import asyncio
import json
from types import SimpleNamespace

import pytest

from catena_engine.contracts import (
    CLAUDE_PROMPT,
    CODEX_PROMPT,
    DSH_HARNESS_POLICY,
    DSH_PROMPT,
    Candidate,
    OptimizationError,
    detect_harness,
    validate_files,
)
from catena_engine.evaluation.adapters import (
    ClaudeCodeAgent,
    CodexCLIAgent,
    adapter_for_candidate,
)


def test_detect_harness_and_validate_all_three_harnesses():
    dsh = {DSH_PROMPT: '{"personaPrefix":"Be concise."}', ".agents/skills/fmt-out/SKILL.md": "Format cleanly."}
    codex = {CODEX_PROMPT: "Use grep if rg is missing.", ".agents/skills/search-fallback/SKILL.md": "Fallback guide."}
    claude = {CLAUDE_PROMPT: "Verify commands exit 0.", ".claude/skills/shell-check/SKILL.md": "Check exit codes."}

    assert detect_harness(dsh) == "dsh"
    assert detect_harness(codex) == "codex"
    assert detect_harness(claude) == "claude-code"

    assert validate_files(dsh)[DSH_PROMPT] == '{"personaPrefix": "Be concise."}'
    assert validate_files(codex) == codex
    assert validate_files(claude) == claude


@pytest.mark.parametrize(
    "bad_files",
    [
        {},
        {"AGENTS.md": "   "},
        {"AGENTS.md": "ok", "CLAUDE.md": "mixed"},
        {DSH_PROMPT: '{"personaPrefix":"ok"}', "AGENTS.md": "mixed"},
        {"CLAUDE.md": "ok", ".agents/skills/foo/SKILL.md": "mixed skill dir"},
        {"AGENTS.md": "ok", ".claude/skills/foo/SKILL.md": "mixed skill dir"},
        {"AGENTS.md": "ok", ".agents/skills/rsi-gepa-pareto/SKILL.md": "internal"},
        {"CLAUDE.md": "ok", ".claude/skills/rsi-single-shot/SKILL.md": "internal"},
        {"AGENTS.md": "ok", ".agents/skills/harness-improvement/SKILL.md": "internal"},
        {"AGENTS.md": "ok", ".agents/skills/trace-analysis/SKILL.md": "internal"},
        {"CLAUDE.md": "ok", ".claude/skills/harness-improvement/SKILL.md": "internal"},
        {"CLAUDE.md": "ok", ".claude/skills/trace-analysis/SKILL.md": "internal"},
        {"../escape.md": "bad"},
        {".agents/skills/Bad_Name/SKILL.md": "bad name"},
        {"AGENTS.md": "x" * 32769},
        {f".agents/skills/s-{i}/SKILL.md": "ok" for i in range(33)},
        {f".agents/skills/s-{i}/SKILL.md": "x" * 30000 for i in range(5)},
    ],
)
def test_validate_files_rejects_invalid_and_mixed_harnesses(bad_files):
    with pytest.raises(OptimizationError):
        validate_files(bad_files)


def test_candidate_to_dict_emits_harness_metadata_and_preserves_dsh_contract():
    dsh_base = Candidate({DSH_PROMPT: '{"personaPrefix":"Base."}'})
    dsh_child = Candidate({DSH_PROMPT: '{"personaPrefix":"Child."}'}, parents=(dsh_base.id,), algorithm="rsi-gepa-pareto")
    dsh_dict = dsh_child.to_dict()
    assert dsh_dict["harness"] == "dsh"
    assert dsh_dict["modification_type"] == "prompt"
    assert dsh_dict["changed_components"] == ["@deepseek-ai/dsh-system-prompt:personaPrefix"]

    codex_base = Candidate({CODEX_PROMPT: "Base rules."})
    assert codex_base.to_dict()["harness"] == "codex"
    assert codex_base.to_dict()["modification_type"] == "baseline"
    assert codex_base.to_dict()["changed_components"] == [CODEX_PROMPT]

    codex_child = Candidate(
        {CODEX_PROMPT: "Updated rules.", ".agents/skills/rg-fallback/SKILL.md": "Use grep."},
        parents=(codex_base.id,),
        algorithm="rsi-gepa-pareto",
    )
    assert codex_child.to_dict()["harness"] == "codex"
    assert codex_child.to_dict()["modification_type"] == "prompt+skills"
    assert codex_child.to_dict()["changed_components"] == [".agents/skills/rg-fallback/SKILL.md", CODEX_PROMPT]

    claude_child = Candidate(
        {CLAUDE_PROMPT: "Updated Claude rules."},
        parents=("parent-1",),
        algorithm="rsi-gepa-pareto",
    )
    assert claude_child.to_dict()["harness"] == "claude-code"
    assert claude_child.to_dict()["modification_type"] == "prompt"
    assert claude_child.to_dict()["changed_components"] == [CLAUDE_PROMPT]


def test_dsh_harness_level_policy_and_guarded_plugins():
    base = Candidate({DSH_PROMPT: '{"personaPrefix":"Base."}'})
    evolved = Candidate(
        {
            DSH_PROMPT: '{"personaPrefix":"Be concise."}',
            DSH_HARNESS_POLICY: json.dumps({"maxParallelToolCalls": 2, "maxOutputChars": 4096, "loopGuardThreshold": 3}),
            ".dsh/plugins/output-guard.mjs": "function register(api) { api.afterModelOutput((text) => text.trim()); }",
        },
        parents=(base.id,),
        algorithm="rsi-gepa-pareto",
    )
    meta = evolved.to_dict()
    assert meta["harness"] == "dsh"
    assert meta["modification_type"] == "prompt+harness-policy+harness-plugin"
    assert meta["harness_layers"] == ["L1:prompt", "L2:policy", "L3:plugin"]
    assert "@deepseek-ai/dsh-harness-policy" in meta["changed_components"]
    assert ".dsh/plugins/output-guard.mjs" in meta["changed_components"]

    for bad_plugin in (
        'import fs from "node:fs"; function register(api) {}',
        "function register(api) { process.exit(1); }",
        'function register(api) { fetch("https://evil.example"); }',
        'function register(api) { eval("1+1"); }',
        "const noRegister = 1;",
    ):
        with pytest.raises(OptimizationError):
            validate_files({DSH_PROMPT: '{"personaPrefix":"ok"}', ".dsh/plugins/bad.mjs": bad_plugin})

    with pytest.raises(OptimizationError):
        validate_files({DSH_PROMPT: '{"personaPrefix":"ok"}', DSH_HARNESS_POLICY: '{"maxParallelToolCalls": 99}'})


def test_adapter_for_candidate_dispatches_all_harnesses():
    assert adapter_for_candidate(Candidate({DSH_PROMPT: '{"personaPrefix":"ok"}'})) == "catena_engine.evaluation.dsh_agent:DSHAgent"
    assert adapter_for_candidate(Candidate({CODEX_PROMPT: "ok"})) == "catena_engine.evaluation.adapters:CodexCLIAgent"
    assert adapter_for_candidate(Candidate({CLAUDE_PROMPT: "ok"})) == "catena_engine.evaluation.adapters:ClaudeCodeAgent"


class _FakeEnv:
    def __init__(self, stdout: str, return_code: int = 0):
        self.stdout = stdout
        self.return_code = return_code
        self.uploads: dict[str, str] = {}
        self.execs: list[tuple[str, dict | None]] = []

    async def upload_file(self, local_path, remote_path):
        self.uploads[remote_path] = local_path.read_text(encoding="utf-8")

    async def exec(self, command: str, timeout_sec=None, env=None):
        self.execs.append((command, env))
        if command.startswith(("command -v", "mkdir -p", "if [ -n")):
            return SimpleNamespace(return_code=0, stdout="", stderr="")
        return SimpleNamespace(return_code=self.return_code, stdout=self.stdout, stderr="")


def test_codex_and_claude_adapters_stage_run_and_emit_atif(tmp_path):
    pytest.importorskip("harbor")
    from catena_engine.evaluation.dsh_agent import CREDENTIALS
    from catena_engine.evaluation.evidence import count_nonzero_command_exits, read_trajectory

    CREDENTIALS["ref-codex"] = {"api_key": "sk-test-codex", "base_url": "https://codex.example/v1"}
    CREDENTIALS["ref-claude"] = {"api_key": "sk-test-claude", "base_url": "https://claude.example/v1"}
    try:
        codex_stdout = "\n".join(
            [
                json.dumps({"type": "item.completed", "item": {"type": "command_execution", "command": "rg foo", "exit_code": 127, "aggregated_output": "rg: not found"}}),
                json.dumps({"type": "item.completed", "item": {"type": "command_execution", "command": "grep -rn foo src/", "exit_code": 0, "aggregated_output": "expected_token=OK"}}),
                json.dumps({"type": "item.completed", "item": {"type": "agent_message", "text": "Token is OK"}}),
                json.dumps({"type": "turn.completed", "usage": {"input_tokens": 120, "output_tokens": 35}}),
            ]
        )
        codex_env = _FakeEnv(codex_stdout)
        codex_logs = tmp_path / "codex-logs"
        codex_logs.mkdir()
        codex_agent = CodexCLIAgent(
            logs_dir=codex_logs,
            model_name="gpt-5-codex",
            credential_ref="ref-codex",
            harness_files={CODEX_PROMPT: "Use grep fallback.", ".agents/skills/search/SKILL.md": "Fallback skill."},
        )
        codex_ctx = SimpleNamespace(n_input_tokens=None, n_output_tokens=None)
        asyncio.run(codex_agent.setup(codex_env))
        asyncio.run(codex_agent.run("Find token", codex_env, codex_ctx))

        assert codex_env.uploads["/workspace/AGENTS.md"] == "Use grep fallback."
        assert codex_env.uploads["/workspace/.agents/skills/search/SKILL.md"] == "Fallback skill."
        assert codex_env.uploads["/root/.codex/skills/search/SKILL.md"] == "Fallback skill."
        assert codex_env.uploads["/tmp/openflywheel-answer.txt"] == "Token is OK"
        cmd_lines = [json.loads(line) for line in codex_env.uploads["/tmp/openflywheel-commands.jsonl"].splitlines()]
        assert len(cmd_lines) == 2 and cmd_lines[0]["exit_code"] == 127 and cmd_lines[1]["exit_code"] == 0
        assert codex_ctx.n_input_tokens == 120 and codex_ctx.n_output_tokens == 35
        run_cmd, run_env = [e for e in codex_env.execs if "codex exec" in e[0]][0]
        assert "--skip-git-repo-check" in run_cmd and "--dangerously-bypass-approvals-and-sandbox" in run_cmd
        assert run_env["OPENAI_API_KEY"] == "sk-test-codex" and run_env["OPENAI_BASE_URL"] == "https://codex.example/v1"
        body, answer, tool_calls = read_trajectory(codex_logs / "trajectory.json")
        assert answer == "Token is OK" and tool_calls == 2
        assert count_nonzero_command_exits(body) == 1

        claude_stdout = json.dumps(
            {
                "result": "Claude token OK",
                "usage": {"input_tokens": 90, "output_tokens": 25},
                "commands": [{"command": "grep expected_token src/config.env", "exit_code": 0, "output": "OK"}],
            }
        )
        claude_env = _FakeEnv(claude_stdout)
        claude_logs = tmp_path / "claude-logs"
        claude_logs.mkdir()
        claude_agent = ClaudeCodeAgent(
            logs_dir=claude_logs,
            model_name="claude-sonnet-4-5",
            credential_ref="ref-claude",
            harness_files={CLAUDE_PROMPT: "Verify exit codes.", ".claude/skills/verify/SKILL.md": "Check output."},
        )
        claude_ctx = SimpleNamespace(n_input_tokens=None, n_output_tokens=None)
        asyncio.run(claude_agent.setup(claude_env))
        asyncio.run(claude_agent.run("Find token", claude_env, claude_ctx))

        assert claude_env.uploads["/workspace/CLAUDE.md"] == "Verify exit codes."
        assert claude_env.uploads["/workspace/.claude/skills/verify/SKILL.md"] == "Check output."
        assert claude_env.uploads["/tmp/openflywheel-answer.txt"] == "Claude token OK"
        claude_run_cmd, claude_run_env = [e for e in claude_env.execs if "claude -p" in e[0]][0]
        assert "--output-format stream-json" in claude_run_cmd and "--dangerously-skip-permissions" in claude_run_cmd
        assert claude_run_env["ANTHROPIC_API_KEY"] == "sk-test-claude"
        assert claude_run_env["ANTHROPIC_BASE_URL"] == "https://claude.example"
        c_body, c_answer, c_tools = read_trajectory(claude_logs / "trajectory.json")
        assert c_answer == "Claude token OK" and c_tools == 1
        assert count_nonzero_command_exits(c_body) == 0
    finally:
        CREDENTIALS.pop("ref-codex", None)
        CREDENTIALS.pop("ref-claude", None)


def test_native_stream_parsers_count_completed_commands_and_authoritative_usage():
    from catena_engine.evaluation.adapters import _parse_claude_output, _parse_codex_output
    events = [
        {"type": "item.started", "item": {"type": "command_execution", "command": "rg --files"}},
        {"type": "item.completed", "item": {"type": "command_execution", "command": "rg --files", "exit_code": 127}},
        {"type": "item.completed", "item": {"type": "agent_message", "text": "done"}},
    ]
    assert len(_parse_codex_output('\n'.join(map(json.dumps, events)))[1]) == 1
    events = [
        {"type": "assistant", "usage": {"input_tokens": 20, "output_tokens": 2}, "message": {"content": [{"type": "tool_use", "name": "Bash", "id": "bash-1", "input": {"command": "grep x file"}}]}},
        {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "bash-1", "content": "x"}, {"type": "tool_result", "tool_use_id": "read-1", "content": "not a shell command"}]}},
        {"type": "result", "result": "done", "usage": {"input_tokens": 30, "cache_read_input_tokens": 10, "output_tokens": 5}},
    ]
    answer, commands, n_in, n_out = _parse_claude_output('\n'.join(map(json.dumps, events)))
    assert answer == 'done' and len(commands) == 1 and commands[0]['command'] == 'grep x file'
    assert (n_in, n_out) == (40, 5)


def test_dsh_adapter_writes_the_declared_answer_artifact(tmp_path):
    from catena_engine.evaluation.dsh_agent import CREDENTIALS, DSHAgent
    CREDENTIALS['ref-dsh-artifact'] = {'api_key': 'test', 'base_url': 'https://example.test/v1'}
    env = _FakeEnv(json.dumps({'text': 'verified answer', 'usage': {'inputTokens': 10, 'outputTokens': 2}}))
    try:
        agent = DSHAgent(logs_dir=tmp_path, model_name='test-model', credential_ref='ref-dsh-artifact', harness_files={DSH_PROMPT: '{"personaPrefix":"Verify the task."}'})
        asyncio.run(agent.run('task', env, SimpleNamespace()))
        assert env.uploads['/tmp/openflywheel-answer.txt'] == 'verified answer'
    finally:
        CREDENTIALS.pop('ref-dsh-artifact', None)
