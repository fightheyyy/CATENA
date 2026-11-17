"""Harness worker with lazy OpenSandbox execution for approved tools."""

import asyncio
import hmac
import json
import logging
import os
import re
import shutil
from contextlib import suppress
from datetime import timedelta
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

from opensandbox.config import ConnectionConfig
from opensandbox.manager import SandboxManager
from opensandbox.models.execd import ExecutionHandlers, RunCommandOpts
from opensandbox.models.sandboxes import NetworkPolicy
from opensandbox.sandbox import Sandbox
from opensandbox.transport import RetryPolicy

from .workflow_profiles import SKILLS, agent_profile

TURN_LIMIT = 2 * 1024 * 1024
TOOL_LIMIT = 64 * 1024


def connection():
    return ConnectionConfig(
        domain=os.environ["OPEN_SANDBOX_DOMAIN"],
        api_key=os.environ["OPEN_SANDBOX_API_KEY"],
        use_server_proxy=True,
        request_timeout=timedelta(seconds=60),
        retry_policy=RetryPolicy.disabled(),
        disable_metrics=True,
    )


async def run_turn(data):
    run, timeout = data["run_id"], data["timeout"]
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}", run) or type(timeout) is not int or not 1 <= timeout <= 1800:
        raise ValueError("invalid turn")
    gateway = urlsplit(os.environ["OPENFLYWHEEL_SANDBOX_GATEWAY_URL"])
    origin = f"{gateway.scheme}://{gateway.netloc}"
    if (data["gateway"] != origin + "/internal/harness/model" or
            data["tool_gateway"] != origin + "/internal/harness/tool" or data["profile"] not in ("analyze", "improve", "dsh-optimize")):
        raise ValueError("invalid gateway or profile")
    profile = agent_profile(data["profile"])
    data.update(
        instructions=profile.instructions, tools=profile.tools, schema=profile.output_schema,
        skill_path=str(SKILLS / profile.skill / "SKILL.md"),
    )
    bun = shutil.which("bun")
    if bun is None:
        raise RuntimeError("Bun is required by the harness worker")
    brain = Path(os.environ.get("OPENFLYWHEEL_BRAIN_DIR", "/opt/openflywheel-brain")) / "bridge.ts"
    process = await asyncio.create_subprocess_exec(
        bun, str(brain), stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.DEVNULL, limit=TURN_LIMIT, env={"PATH": os.defpath},
    )
    sandbox = config = None
    result = None
    try:
        async with asyncio.timeout(timeout):
            process.stdin.write(json.dumps(data).encode() + b"\n")
            await process.stdin.drain()
            while line := await process.stdout.readline():
                frame = json.loads(line)
                if set(frame) == {"result"} and result is None:
                    result = frame["result"]
                    continue
                command = frame.get("shell")
                if result is not None or set(frame) != {"shell"} or not isinstance(command, str) or not 0 < len(command) <= 8192:
                    raise RuntimeError("Invalid harness worker frame")
                try:
                    if sandbox is None:
                        config = connection()
                        sandbox = await Sandbox.create(
                            os.environ.get("OPENFLYWHEEL_SANDBOX_IMAGE", "ubuntu:24.04"),
                            connection_config=config, timeout=timedelta(seconds=timeout + 180),
                            ready_timeout=timedelta(seconds=90), resource={"cpu": "1", "memory": "1Gi"},
                            network_policy=NetworkPolicy(default_action="deny"),
                            metadata={"openflywheel.job": run},
                        )
                    reply = await shell(sandbox, command)
                except Exception as error:
                    logging.warning("Isolated tool failed: %s", type(error).__name__)
                    reply = {"error": "Isolated tool failed; its outcome may be unknown"}
                process.stdin.write(json.dumps(reply).encode() + b"\n")
                await process.stdin.drain()
            if await process.wait() != 0 or not isinstance(result, dict):
                raise RuntimeError("Harness turn did not complete")
        return result
    finally:
        if process.returncode is None:
            with suppress(ProcessLookupError):
                process.kill()
            await process.communicate()
        if sandbox is not None:
            try:
                manager = await SandboxManager.create(connection_config=config)
                try:
                    await manager.kill_sandbox(sandbox.id)
                finally:
                    await manager.close()
            finally:
                await sandbox.close()


async def shell(sandbox, command):
    output = bytearray()
    truncated = False

    async def receive(message):
        nonlocal truncated
        fragment = message.text.encode()
        available = TOOL_LIMIT - len(output)
        output.extend(fragment[:available])
        truncated |= len(fragment) > available

    result = await sandbox.commands.run(
        command, opts=RunCommandOpts(timeout=timedelta(seconds=120), working_directory="/tmp"),
        handlers=ExecutionHandlers(on_stdout=receive, on_stderr=receive, skip_accumulation=True),
    )
    if result.exit_code is None:
        raise RuntimeError("Sandbox command outcome unavailable")
    return {"output": output.decode(errors="replace"), "exit_code": result.exit_code, "truncated": truncated}


def main():
    token = os.environ["OPENFLYWHEEL_SANDBOX_RUNNER_TOKEN"]
    if len(token) < 32:
        raise ValueError("runner token must have at least 32 characters")

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            if self.path != "/v1/turn":
                self.send_error(404)
                return
            if not hmac.compare_digest(self.headers.get("Authorization", ""), f"Bearer {token}"):
                self.send_error(401)
                return
            try:
                length = int(self.headers.get("Content-Length", "0"))
                if not 0 < length <= 4 * 1024 * 1024:
                    raise ValueError("invalid request length")
                body = json.dumps(asyncio.run(run_turn(json.loads(self.rfile.read(length))))).encode()
            except (ValueError, TypeError, KeyError):
                self.send_error(400)
                return
            except Exception as error:
                logging.warning("Harness worker turn failed: %s", type(error).__name__)
                self.send_error(502)
                return
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_args):
            pass

    host, port = os.environ.get("OPENFLYWHEEL_SANDBOX_RUNNER_ADDR", "127.0.0.1:8791").rsplit(":", 1)
    ThreadingHTTPServer((host, int(port)), Handler).serve_forever()


if __name__ == "__main__":
    main()
