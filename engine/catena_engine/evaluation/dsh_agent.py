"""Run the pinned DSH composition inside a disposable Harbor environment."""

import json
import os
import tempfile
from pathlib import Path
from uuid import uuid4

from harbor.agents.base import BaseAgent
from harbor.agents.capabilities import AgentCapabilities
from harbor.models.trajectories.trajectory import Trajectory

from ..contracts import DSH_HARNESS_POLICY, DSH_PROMPT, is_dsh_plugin_path, validate_files

CREDENTIALS: dict[str, dict[str, str]] = {}


class DSHAgent(BaseAgent):
    capabilities = AgentCapabilities(atif=True)

    def __init__(self, *args, credential_ref, harness_files, **kwargs):
        super().__init__(*args, **kwargs)
        self.credentials = CREDENTIALS[credential_ref]
        files = validate_files(harness_files)
        payload = {
            **json.loads(files[DSH_PROMPT]),
            "skills": {
                path.split("/")[-2]: content
                for path, content in files.items()
                if path not in (DSH_PROMPT, DSH_HARNESS_POLICY) and not is_dsh_plugin_path(path)
            },
        }
        if DSH_HARNESS_POLICY in files:
            payload["harnessPolicy"] = json.loads(files[DSH_HARNESS_POLICY])
        plugins = {
            path.split("/")[-1][:-4]: content
            for path, content in files.items()
            if is_dsh_plugin_path(path)
        }
        if plugins:
            payload["plugins"] = plugins
        self.config = json.dumps(payload, ensure_ascii=False)

    @staticmethod
    def name():
        return "openflywheel-dsh"

    def version(self):
        return "0.2.2-rc.3"

    async def setup(self, environment):
        bundle = Path(os.environ["OPENFLYWHEEL_DSH_BUNDLE"])
        await environment.upload_file(bundle, "/tmp/openflywheel-dsh.tar")
        setup = await environment.exec(
            "node --version && mkdir -p /tmp/openflywheel-dsh && tar -xf /tmp/openflywheel-dsh.tar -C /tmp/openflywheel-dsh",
            timeout_sec=30,
        )
        if setup.return_code != 0:
            raise RuntimeError("Harbor DSH task image requires Node.js 22+ and tar")

    async def run(self, instruction, environment, context):
        request = {"input": instruction, "model": self.model_name, "run_id": uuid4().hex, **self.credentials}
        with tempfile.TemporaryDirectory() as temp:
            config = Path(temp) / "prompt.json"
            config.write_text(self.config)
            await environment.upload_file(config, "/tmp/openflywheel-dsh/prompt.json")
        result = await environment.exec(
            'printf "%s\\n" "$OPENFLYWHEEL_DSH_REQUEST" | node /tmp/openflywheel-dsh/brain.mjs /tmp/openflywheel-dsh/prompt.json',
            env={"OPENFLYWHEEL_DSH_REQUEST": json.dumps(request)},
        )
        if result.return_code != 0:
            raise RuntimeError("DSH model execution failed")
        reply = json.loads(result.stdout)
        usage = reply["usage"] or {}
        context.n_input_tokens = usage.get("inputTokens")
        context.n_output_tokens = usage.get("outputTokens")
        with tempfile.TemporaryDirectory() as temp:
            answer = Path(temp) / "answer.txt"
            answer.write_text(reply["text"], encoding="utf-8")
            await environment.upload_file(answer, "/tmp/openflywheel-answer.txt")
        trajectory = Trajectory.model_validate({
            "session_id": self.session_id,
            "agent": {"name": self.name(), "version": self.version(), "model_name": self.model_name},
            "steps": [
                {"step_id": 1, "source": "user", "message": instruction},
                {"step_id": 2, "source": "agent", "message": reply["text"]},
            ],
        })
        (self.logs_dir / "trajectory.json").write_text(trajectory.model_dump_json(exclude_none=True))
        with tempfile.TemporaryDirectory() as temp:
            answer = Path(temp) / "answer.txt"
            answer.write_text(reply["text"])
            await environment.upload_file(answer, "/tmp/openflywheel-answer.txt")
