"""Harbor agent adapters for Codex CLI and Claude Code target harnesses."""

from __future__ import annotations

import json
import shlex
import tempfile
from pathlib import Path, PurePosixPath
from typing import Any

from ..contracts import (
    CLAUDE_PROMPT,
    CODEX_PROMPT,
    Candidate,
    OptimizationError,
    detect_harness,
    validate_files,
)

try:
    from harbor.agents.base import BaseAgent
    from harbor.agents.capabilities import AgentCapabilities
    from harbor.models.trajectories.trajectory import Trajectory
except ImportError:  # pragma: no cover
    BaseAgent = object  # type: ignore[assignment,misc]
    AgentCapabilities = None  # type: ignore[assignment,misc]
    Trajectory = None  # type: ignore[assignment,misc]

ADAPTER_PATHS: dict[str, str] = {
    "dsh": "catena_engine.evaluation.dsh_agent:DSHAgent",
    "codex": "catena_engine.evaluation.adapters:CodexCLIAgent",
    "claude-code": "catena_engine.evaluation.adapters:ClaudeCodeAgent",
}

_MAX_OUTPUT_HEAD = 512


def adapter_for_candidate(candidate: Candidate | dict[str, str]) -> str:
    files = candidate.files if isinstance(candidate, Candidate) else candidate
    harness = detect_harness(files)
    if harness not in ADAPTER_PATHS:
        raise OptimizationError(f"unsupported target harness: {harness}")
    return ADAPTER_PATHS[harness]


def _command_record(command: Any, exit_code: Any, output: Any) -> dict[str, Any]:
    cmd = str(command) if command is not None else ""
    code = exit_code if isinstance(exit_code, int) and not isinstance(exit_code, bool) else None
    head = str(output or "")[:_MAX_OUTPUT_HEAD]
    return {"command": cmd, "exit_code": code, "output_head": head}


def _parse_codex_output(stdout: str) -> tuple[str, list[dict[str, Any]], int | None, int | None]:
    commands: list[dict[str, Any]] = []
    answer_parts: list[str] = []
    input_tokens: int | None = None
    output_tokens: int | None = None
    parsed_any = False

    for raw_line in stdout.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if not isinstance(event, dict) or event.get("type") == "item.started":
            continue
        parsed_any = True
        usage = event.get("usage")
        if isinstance(usage, dict):
            if isinstance(usage.get("input_tokens"), int):
                input_tokens = (input_tokens or 0) + usage["input_tokens"]
            if isinstance(usage.get("output_tokens"), int):
                output_tokens = (output_tokens or 0) + usage["output_tokens"]

        item = event.get("item") if isinstance(event.get("item"), dict) else event
        item_type = item.get("type", "")
        if item_type in ("command_execution", "shell_call", "local_shell_call"):
            cmd = item.get("command") or item.get("cmd") or ""
            exit_code = item.get("exit_code")
            output = item.get("aggregated_output") or item.get("output") or ""
            commands.append(_command_record(cmd, exit_code, output))
        elif item_type in ("agent_message", "message") and item.get("text"):
            answer_parts.append(str(item["text"]))
        elif event.get("type") == "response.completed" and isinstance(event.get("text"), str):
            answer_parts.append(event["text"])

    answer = "\n".join(part for part in answer_parts if part).strip()
    if not answer and not parsed_any:
        answer = stdout.strip()
    elif not answer and stdout.strip():
        answer = stdout.strip()
    return answer, commands, input_tokens, output_tokens


def _parse_claude_output(stdout: str) -> tuple[str, list[dict[str, Any]], int | None, int | None]:
    commands: list[dict[str, Any]] = []
    answer_parts: list[str] = []
    input_tokens: int | None = None
    output_tokens: int | None = None

    pending_cmds: dict[str, str] = {}

    def _consume(obj: Any) -> None:
        nonlocal input_tokens, output_tokens
        if isinstance(obj, list):
            for entry in obj:
                _consume(entry)
            return
        if not isinstance(obj, dict):
            return
        usage = obj.get("usage")
        if isinstance(usage, dict):
            n_in = sum(usage.get(key, 0) for key in ("input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens") if isinstance(usage.get(key, 0), int))
            n_out = usage.get("output_tokens")
            if obj.get("type") == "result":
                input_tokens, output_tokens = n_in, n_out if isinstance(n_out, int) else None
            else:
                input_tokens = (input_tokens or 0) + n_in
                if isinstance(n_out, int):
                    output_tokens = (output_tokens or 0) + n_out
        if isinstance(obj.get("result"), str) and obj["result"].strip():
            answer_parts[:] = [obj["result"]]
        if isinstance(obj.get("commands"), list):
            for entry in obj["commands"]:
                if isinstance(entry, dict):
                    commands.append(
                        _command_record(
                            entry.get("command", ""),
                            entry.get("exit_code"),
                            entry.get("output_head") or entry.get("output", ""),
                        )
                    )
        message = obj.get("message")
        content = message.get("content") if isinstance(message, dict) else obj.get("content")
        if isinstance(content, list):
            for block in content:
                if not isinstance(block, dict):
                    continue
                btype = block.get("type")
                if btype == "tool_use" and str(block.get("name", "")).lower() in ("bash", "shell", "exec"):
                    inp = block.get("input") or {}
                    cmd = inp.get("command", "") if isinstance(inp, dict) else ""
                    bid = str(block.get("id") or "")
                    if bid:
                        pending_cmds[bid] = cmd
                    else:
                        commands.append(_command_record(cmd, None, ""))
                elif btype == "tool_result":
                    bid = str(block.get("tool_use_id") or "")
                    cmd = pending_cmds.pop(bid, None)
                    is_err = bool(block.get("is_error"))
                    exit_code = block.get("exit_code")
                    if exit_code is None and is_err:
                        exit_code = 1
                    elif exit_code is None and bid:
                        exit_code = 0
                    if cmd is not None:
                        commands.append(_command_record(cmd, exit_code, block.get("content", "")))
                elif btype == "text" and isinstance(block.get("text"), str):
                    answer_parts.append(block["text"])

    text = stdout.strip()
    parsed_any = False
    if text:
        try:
            _consume(json.loads(text))
            parsed_any = True
        except ValueError:
            for raw_line in text.splitlines():
                line = raw_line.strip()
                if not line:
                    continue
                try:
                    _consume(json.loads(line))
                    parsed_any = True
                except ValueError:
                    continue

    answer = "\n".join(part for part in answer_parts if part).strip()
    if not answer and not parsed_any:
        answer = text
    elif not answer and text:
        answer = text
    return answer, commands, input_tokens, output_tokens


def _build_atif_steps(instruction: str, commands: list[dict[str, Any]], answer: str) -> list[dict[str, Any]]:
    steps: list[dict[str, Any]] = [{"step_id": 1, "source": "user", "message": instruction}]
    step_id = 2
    for idx, rec in enumerate(commands, start=1):
        call_id = f"cmd-{idx}"
        exit_code = rec.get("exit_code")
        head = rec.get("output_head", "")
        obs = f"[exit_code={exit_code}]\n{head}" if exit_code is not None else head
        steps.append(
            {
                "step_id": step_id,
                "source": "agent",
                "message": "",
                "tool_calls": [
                    {
                        "tool_call_id": call_id,
                        "function_name": "shell",
                        "arguments": {"command": rec.get("command", "")},
                    }
                ],
                "observation": {"results": [{"source_call_id": call_id, "content": obs}]},
            }
        )
        step_id += 1
    steps.append({"step_id": step_id, "source": "agent", "message": answer})
    return steps


async def _upload_text(environment: Any, remote_path: str, content: str) -> None:
    parent = str(PurePosixPath(remote_path).parent)
    await environment.exec(f"mkdir -p {shlex.quote(parent)}", timeout_sec=15)
    with tempfile.TemporaryDirectory() as temp:
        local = Path(temp) / "payload.txt"
        local.write_text(content, encoding="utf-8")
        await environment.upload_file(local, remote_path)


async def _write_outputs(
    agent: Any,
    environment: Any,
    instruction: str,
    answer: str,
    commands: list[dict[str, Any]],
) -> None:
    await _upload_text(environment, "/tmp/openflywheel-answer.txt", answer)
    jsonl = "\n".join(json.dumps(rec, ensure_ascii=False) for rec in commands)
    if jsonl:
        jsonl += "\n"
    await _upload_text(environment, "/tmp/openflywheel-commands.jsonl", jsonl)

    payload = {
        "session_id": getattr(agent, "session_id", "session"),
        "agent": {
            "name": agent.name(),
            "version": agent.version(),
            "model_name": getattr(agent, "model_name", None),
        },
        "steps": _build_atif_steps(instruction, commands, answer),
    }
    if Trajectory is not None:
        trajectory_text = Trajectory.model_validate(payload).model_dump_json(exclude_none=True)
    else:  # pragma: no cover
        trajectory_text = json.dumps({"schema_version": "ATIF-v1.6", **payload}, ensure_ascii=False)
    (Path(agent.logs_dir) / "trajectory.json").write_text(trajectory_text, encoding="utf-8")


class CodexCLIAgent(BaseAgent):
    if AgentCapabilities is not None:
        capabilities = AgentCapabilities(atif=True)

    def __init__(self, *args: Any, credential_ref: str, harness_files: dict[str, str], **kwargs: Any):
        super().__init__(*args, **kwargs)
        from .dsh_agent import CREDENTIALS

        self.credentials = CREDENTIALS[credential_ref]
        self.harness_files = validate_files(harness_files)
        if detect_harness(self.harness_files) != "codex":
            raise OptimizationError("CodexCLIAgent requires a codex target harness")

    @staticmethod
    def name() -> str:
        return "openflywheel-codex"

    def version(self) -> str:
        return "0.1.0"

    async def setup(self, environment: Any) -> None:
        check = await environment.exec("command -v codex", timeout_sec=15)
        if check.return_code != 0:
            raise RuntimeError("Harbor Codex task image requires the codex CLI")
        for rel_path, content in self.harness_files.items():
            await _upload_text(environment, f"/workspace/{rel_path}", content)
            if rel_path != CODEX_PROMPT:
                # Mirror .agents/skills/<name>/SKILL.md into /root/.codex/skills and $HOME/.codex/skills.
                skill_rel = rel_path.removeprefix(".agents/")
                root_dest = f"/root/.codex/{skill_rel}"
                await _upload_text(environment, root_dest, content)
                home_copy = (
                    f'if [ -n "$HOME" ] && [ "$HOME" != "/root" ]; then '
                    f'mkdir -p "$(dirname "$HOME/.codex/{skill_rel}")" && '
                    f'cp {shlex.quote(root_dest)} "$HOME/.codex/{skill_rel}"; fi'
                )
                await environment.exec(home_copy, timeout_sec=15)

    async def run(self, instruction: str, environment: Any, context: Any) -> None:
        await _upload_text(environment, "/tmp/openflywheel-instruction.txt", instruction)
        model_flag = ' --model "$OPENFLYWHEEL_MODEL"' if getattr(self, "model_name", None) else ""
        provider = 'model_providers.openflywheel={name="OpenFlywheel",base_url=' + json.dumps(self.credentials["base_url"]) + ',env_key="OPENAI_API_KEY",wire_api="responses"}'
        cmd = (
            "cd /workspace && codex exec --skip-git-repo-check "
            f"--dangerously-bypass-approvals-and-sandbox --json{model_flag} "
            f"-c 'model_provider=\"openflywheel\"' -c {shlex.quote(provider)} "
            '"$(cat /tmp/openflywheel-instruction.txt)"'
        )
        env = {
            "OPENAI_API_KEY": self.credentials["api_key"],
            "OPENAI_BASE_URL": self.credentials["base_url"],
        }
        if getattr(self, "model_name", None):
            env["OPENFLYWHEEL_MODEL"] = str(self.model_name)
        result = await environment.exec(cmd, env=env)
        if result.return_code != 0:
            raise RuntimeError("Codex CLI execution failed")
        answer, commands, n_in, n_out = _parse_codex_output(result.stdout or "")
        if n_in is not None:
            context.n_input_tokens = n_in
        if n_out is not None:
            context.n_output_tokens = n_out
        await _write_outputs(self, environment, instruction, answer, commands)


class ClaudeCodeAgent(BaseAgent):
    if AgentCapabilities is not None:
        capabilities = AgentCapabilities(atif=True)

    def __init__(self, *args: Any, credential_ref: str, harness_files: dict[str, str], **kwargs: Any):
        super().__init__(*args, **kwargs)
        from .dsh_agent import CREDENTIALS

        self.credentials = CREDENTIALS[credential_ref]
        self.harness_files = validate_files(harness_files)
        if detect_harness(self.harness_files) != "claude-code":
            raise OptimizationError("ClaudeCodeAgent requires a claude-code target harness")

    @staticmethod
    def name() -> str:
        return "openflywheel-claude-code"

    def version(self) -> str:
        return "0.1.0"

    async def setup(self, environment: Any) -> None:
        check = await environment.exec("command -v claude", timeout_sec=15)
        if check.return_code != 0:
            raise RuntimeError("Harbor Claude Code task image requires the claude CLI")
        for rel_path, content in self.harness_files.items():
            if rel_path == CLAUDE_PROMPT or rel_path.startswith(".claude/skills/"):
                await _upload_text(environment, f"/workspace/{rel_path}", content)

    async def run(self, instruction: str, environment: Any, context: Any) -> None:
        await _upload_text(environment, "/tmp/openflywheel-instruction.txt", instruction)
        model_flag = ' --model "$OPENFLYWHEEL_MODEL"' if getattr(self, "model_name", None) else ""
        cmd = (
            "cd /workspace && claude -p --verbose --output-format stream-json "
            f"--dangerously-skip-permissions{model_flag} "
            '"$(cat /tmp/openflywheel-instruction.txt)"'
        )
        env = {
            "ANTHROPIC_API_KEY": self.credentials["api_key"],
            "ANTHROPIC_BASE_URL": self.credentials["base_url"].rstrip("/").removesuffix("/v1"),
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
        }
        if getattr(self, "model_name", None):
            env["OPENFLYWHEEL_MODEL"] = str(self.model_name)
        result = await environment.exec(cmd, env=env)
        if result.return_code != 0:
            raise RuntimeError("Claude Code CLI execution failed")
        answer, commands, n_in, n_out = _parse_claude_output(result.stdout or "")
        if n_in is not None:
            context.n_input_tokens = n_in
        if n_out is not None:
            context.n_output_tokens = n_out
        await _write_outputs(self, environment, instruction, answer, commands)
