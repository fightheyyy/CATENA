"""One isolated Codex app-server session with one explicit Skill and a bounded tool."""

from __future__ import annotations

import asyncio
import json
import os
import shutil
import signal
import subprocess
import tempfile
from contextlib import ExitStack
from pathlib import Path

from ..contracts import OptimizationError
from ..protocol import JsonRequest
from ..workflow_profiles import SKILL as SKILL
from ..workflow_profiles import AgentProfile, agent_profile
from .checkpoint import capture, restore

_MAX_STREAM_BYTES = 4 * 1024 * 1024
_MAX_OUTPUT_BYTES = 128 * 1024


def _config(request: JsonRequest, profile: AgentProfile) -> str:
    # JSON strings are TOML basic strings for these validated text values.
    def q(value):
        return json.dumps(value, ensure_ascii=False)

    return f"""model = {q(request.model.model)}
model_provider = "catena"
model_reasoning_effort = {q(os.environ.get("OPENFLYWHEEL_CODEX_REASONING_EFFORT", "low"))}
developer_instructions = {q(profile.instructions)}
approval_policy = "never"
sandbox_mode = "read-only"
project_doc_max_bytes = 0
web_search = "disabled"
[skills]
include_instructions = true
[skills.bundled]
enabled = false
[features]
shell_tool = false
enable_request_compression = false
apps = false
multi_agent = false
skip_host_skill_discovery = true
plugins = false
remote_plugin = false
hooks = false
workspace_dependencies = false
image_generation = false
browser_use = false
computer_use = false
[shell_environment_policy]
inherit = "none"
set = {{ PATH = "/usr/local/bin:/usr/bin:/bin", HOME = "/home/agent" }}
[model_providers.catena]
name = "OpenFlywheel owner model"
base_url = {q(request.model.base_url.rstrip("/"))}
env_key = "OPENFLYWHEEL_TURN_API_KEY"
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
"""


async def _read_stream(stream: asyncio.StreamReader) -> bytes:
    data = bytearray()
    while chunk := await stream.read(65536):
        data.extend(chunk)
        if len(data) > _MAX_STREAM_BYTES:
            raise ValueError("CLI stream exceeded the size limit")
    return bytes(data)


async def _stop(process: asyncio.subprocess.Process) -> None:
    # Drain pipes after the bounded readers have been cancelled. Otherwise
    # asyncio's process.wait() can hang on a full pipe even after SIGKILL.
    async def discard(stream):
        while await stream.read(65536):
            pass

    waiter = asyncio.gather(process.wait(), discard(process.stdout), discard(process.stderr))
    try:
        os.killpg(process.pid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    try:
        await asyncio.wait_for(asyncio.shield(waiter), 1)
    except TimeoutError:
        pass
    finally:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        await waiter


class CodexRuntime:
    def __init__(self, model):
        self.model = model

    def preflight(self):
        binary = shutil.which(os.environ.get("OPENFLYWHEEL_CODEX_BIN", "codex"))
        try:
            version = (
                subprocess.check_output([binary, "--version"], text=True, stderr=subprocess.DEVNULL, timeout=5)
                if binary
                else ""
            )
        except (OSError, subprocess.SubprocessError):
            version = ""
        if version.strip() != "codex-cli 0.160.0":
            raise OptimizationError("Improvement requires pinned Codex CLI 0.160.0")

    async def _run(self, request, evaluate_candidate, output, mode="improve", *, checkpoint=None):
        profile = agent_profile(mode)
        name = profile.skill
        binary = shutil.which(os.environ.get("OPENFLYWHEEL_CODEX_BIN", "codex"))
        if not binary:
            raise OptimizationError("Codex runtime is unavailable")
        output.mkdir(mode=0o700)
        process, stderr_task = None, None
        with ExitStack() as stack:
            root = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="catena-agent-")))
            audit = stack.enter_context((output / "protocol.jsonl").open("w", encoding="utf-8"))
            home = root / "home"
            home.mkdir(mode=0o700)
            codex_home = root / "codex"
            workspace = root / "workspace"
            for path in (codex_home, workspace):
                path.mkdir(mode=0o700, exist_ok=True)
            resumed_thread = restore(codex_home, checkpoint) if checkpoint else None
            (codex_home / "config.toml").write_text(_config(request, profile), encoding="utf-8")
            skill_root = root / "skills"
            selected = {}
            if name:
                source_skill = SKILL.parent.parent / name / "SKILL.md"
                skill = skill_root / name / "SKILL.md"
                skill.parent.mkdir(parents=True)
                skill.write_bytes(source_skill.read_bytes())
                selected[name] = skill
            env = {
                "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
                "HOME": str(home),
                "CODEX_HOME": str(codex_home),
                "XDG_CONFIG_HOME": str(home / ".config"),
                "TMPDIR": str(root),
                "OPENFLYWHEEL_TURN_API_KEY": request.model.api_key,
            }
            size = 0

            def record(direction, message):
                nonlocal size
                line = json.dumps({"direction": direction, "message": message}, ensure_ascii=False)
                size += len(line.encode())
                if size > _MAX_STREAM_BYTES:
                    raise OptimizationError("Codex protocol exceeds its evidence limit")
                audit.write(line.replace(request.model.api_key, "[REDACTED]") + "\n")
                audit.flush()

            async def send(message):
                record("client", message)
                process.stdin.write((json.dumps(message) + "\n").encode())
                await process.stdin.drain()

            async def start_thread():
                params = {
                    "cwd": str(workspace),
                    "sandbox": "read-only",
                    "approvalPolicy": "never",
                    "baseInstructions": profile.instructions,
                }
                if resumed_thread:
                    params["threadId"] = resumed_thread
                    await send({"id": 2, "method": "thread/resume", "params": params})
                else:
                    params.update(ephemeral=checkpoint is None, dynamicTools=list(profile.tools))
                    await send({"id": 2, "method": "thread/start", "params": params})

            try:
                async with asyncio.timeout(request.timeout_ms / 1000):
                    process = await asyncio.create_subprocess_exec(
                        binary,
                        "app-server",
                        "--listen",
                        "stdio://",
                        cwd=workspace,
                        env=env,
                        stdin=asyncio.subprocess.PIPE,
                        stdout=asyncio.subprocess.PIPE,
                        stderr=asyncio.subprocess.PIPE,
                        start_new_session=True,
                        limit=_MAX_STREAM_BYTES,
                    )
                    stderr_task = asyncio.create_task(_read_stream(process.stderr))
                    await send(
                        {
                            "id": 1,
                            "method": "initialize",
                            "params": {
                                "clientInfo": {"name": "catena", "version": "1"},
                                "capabilities": {"experimentalApi": True},
                            },
                        }
                    )
                    thread_id, turn_id, final, usage, tools = None, None, None, None, {}
                    allowed = {tool["name"] for tool in profile.tools}
                    while raw := await process.stdout.readline():
                        if stderr_task.done():
                            stderr_task.result()
                        message = json.loads(raw)
                        if not isinstance(message, dict):
                            raise OptimizationError("Codex returned an invalid protocol envelope")
                        record("server", message)
                        if "error" in message:
                            raise OptimizationError("Codex app-server rejected the operation; inspect private protocol")
                        if message.get("id") == 1 and "result" in message:
                            await send({"method": "initialized"})
                            if not selected:
                                await start_thread()
                                continue
                            await send(
                                {
                                    "id": 4,
                                    "method": "skills/extraRoots/set",
                                    "params": {"extraRoots": [str(skill_root)]},
                                }
                            )
                        elif message.get("id") == 4 and "result" in message:
                            await send(
                                {
                                    "id": 5,
                                    "method": "skills/list",
                                    "params": {"cwds": [str(workspace)], "forceReload": True},
                                }
                            )
                        elif message.get("id") == 5 and "result" in message:
                            skills = [s for row in message["result"]["data"] for s in row["skills"]]
                            if any(not any(s["name"] == label and s["path"] == str(path) and s["enabled"] for s in skills)
                                   for label, path in selected.items()):
                                raise OptimizationError("Codex did not load the authorized analysis Skill")
                            await start_thread()
                        elif message.get("id") == 2 and "result" in message:
                            thread_id = message["result"]["thread"]["id"]
                            if resumed_thread and resumed_thread != thread_id:
                                raise OptimizationError("Codex resumed the wrong thread")
                            inputs = [{"type": "text", "text": ("$" + name + "\n" if name else "") + request.prompt}]
                            inputs.extend({"type": "skill", "name": label, "path": str(path)} for label, path in selected.items())
                            params = {"threadId": thread_id, "input": inputs}
                            if profile.output_schema:
                                params["outputSchema"] = profile.output_schema
                            await send({"id": 3, "method": "turn/start", "params": params})
                        elif message.get("id") == 3 and "result" in message:
                            turn_id = message["result"]["turn"]["id"]
                        elif "id" in message and "method" in message:
                            params = message.get("params", {})
                            if (
                                message["method"] != "item/tool/call"
                                or params.get("tool") not in allowed
                                or params.get("threadId") != thread_id
                                or params.get("turnId") != turn_id
                                or params.get("namespace") not in (None, "")
                            ):
                                raise OptimizationError("Codex requested an unauthorized operation")
                            call_id = params["callId"]
                            if call_id in tools:
                                arguments, result = tools[call_id]
                                if arguments != (params.get("tool"), params["arguments"]):
                                    raise OptimizationError("Codex reused a tool call id for different inputs")
                            else:
                                result = await evaluate_candidate(params["tool"], params["arguments"]) if profile.kind == "analyze" else await evaluate_candidate(params["arguments"])
                                tools[call_id] = ((params["tool"], params["arguments"]), result)
                            await send(
                                {
                                    "id": message["id"],
                                    "result": {
                                        "success": True,
                                        "contentItems": [
                                            {"type": "inputText", "text": json.dumps(result, ensure_ascii=False)}
                                        ],
                                    },
                                }
                            )
                        elif message.get("method") == "thread/tokenUsage/updated":
                            usage = message["params"]["tokenUsage"]["total"]
                        elif message.get("method") in ("item/started", "item/completed"):
                            item = message["params"]["item"]
                            complete = message["method"] == "item/completed"
                            if item["type"] == "agentMessage" and complete and item.get("phase") != "commentary":
                                final = item["text"]
                            elif item["type"] in ("commandExecution", "fileChange", "mcpToolCall"):
                                raise OptimizationError("Codex used a forbidden execution capability")
                        elif message.get("method") == "turn/completed":
                            completed = message["params"]["turn"]
                            if (completed["id"] != turn_id or message["params"].get("threadId", thread_id) != thread_id
                                    or completed["status"] != "completed"):
                                raise OptimizationError("Codex turn did not reach confirmed quiescence")
                            if final is None or len(final.encode()) > _MAX_OUTPUT_BYTES or usage is None:
                                raise OptimizationError("Codex final output or token usage is missing or oversized")
                            counts = [usage.get(k) for k in ("inputTokens", "outputTokens")]
                            if any(type(n) is not int or n < 0 for n in counts):
                                raise OptimizationError("Codex returned invalid token usage")
                            result = {"value": json.loads(final), "input_tokens": counts[0], "output_tokens": counts[1]}
                            if checkpoint is not None:
                                # Drain the rollout writer before collecting the committed turn.
                                await send({"id": 6, "method": "thread/read", "params": {"threadId": thread_id, "includeTurns": True}})
                            else:
                                return result
                        elif message.get("id") == 6 and "result" in message:
                            result["checkpoint"] = capture(codex_home, thread_id, request.model.api_key)
                            return result
                    raise OptimizationError("Codex app-server exited without completing the turn")
            except (ValueError, KeyError, TypeError, OSError, TimeoutError):
                raise OptimizationError("Codex runtime failed; inspect retained private protocol") from None
            finally:
                if stderr_task:
                    stderr_task.cancel()
                    await asyncio.gather(stderr_task, return_exceptions=True)
                if process:
                    await _stop(process)
