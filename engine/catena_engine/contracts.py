"""Evidence, candidate, budget and Harbor trial contracts."""

from __future__ import annotations

import hashlib
import json
import re
from dataclasses import dataclass, field
from types import MappingProxyType
from typing import Any

SCHEMA = "catena.improvement_request.v1"
RESULT_SCHEMA = "catena.improvement_result.v1"
_SAFE_ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,127}\Z")
DSH_PROMPT = "dsh-system-prompt.json"
_SKILL = re.compile(r"\.agents/skills/[a-z0-9][a-z0-9_-]*/SKILL\.md\Z")


class OptimizationError(ValueError):
    """Safe, credential-free operational error."""


def safe_id(value: Any) -> str:
    if not isinstance(value, str) or not _SAFE_ID.fullmatch(value):
        raise OptimizationError("a safe identifier is required")
    return value


def validate_files(files: dict[str, str]) -> dict[str, str]:
    if not isinstance(files, dict) or not 1 <= len(files) <= 32:
        raise OptimizationError("harness must contain 1–32 files")
    if DSH_PROMPT in files:
        content = files[DSH_PROMPT]
        if set(files) != {DSH_PROMPT} or not isinstance(content, str) or len(content.encode()) > 32768:
            raise OptimizationError("DSH targets accept one dsh-system-prompt.json component")
        try:
            config = json.loads(content)
        except ValueError:
            raise OptimizationError("invalid DSH SystemPrompt configuration") from None
        if (not isinstance(config, dict) or set(config) != {"personaPrefix"} or
                not isinstance(config["personaPrefix"], str) or not config["personaPrefix"].strip() or
                "{{" in config["personaPrefix"]):
            raise OptimizationError("DSH SystemPrompt requires a literal personaPrefix")
        return {DSH_PROMPT: json.dumps(config, ensure_ascii=False)}
    if not isinstance(files.get("AGENTS.md"), str) or not files["AGENTS.md"].strip():
        raise OptimizationError("nonempty AGENTS.md is required")
    for path, content in files.items():
        if not isinstance(path, str) or not (path == "AGENTS.md" or _SKILL.fullmatch(path)):
            raise OptimizationError("only AGENTS.md and .agents/skills/<name>/SKILL.md may be edited")
        if not isinstance(content, str) or len(content.encode()) > 32_768:
            raise OptimizationError("harness files must be text of at most 32 KiB each")
    if sum(len(v.encode()) for v in files.values()) > 128 * 1024:
        raise OptimizationError("harness exceeds 128 KiB")
    return dict(sorted(files.items()))


@dataclass(frozen=True)
class Candidate:
    files: dict[str, str]
    parents: tuple[str, ...] = ()
    algorithm: str = "baseline"
    notes: str = ""
    id: str = field(init=False)
    content_sha256: str = field(init=False)

    def __post_init__(self):
        files = validate_files(self.files)
        object.__setattr__(self, "files", MappingProxyType(files))
        content = hashlib.sha256(json.dumps(files, ensure_ascii=False, sort_keys=True).encode()).hexdigest()
        object.__setattr__(self, "content_sha256", content)
        digest = hashlib.sha256(json.dumps([content, self.parents, self.algorithm]).encode()).hexdigest()
        object.__setattr__(self, "id", digest)

    def to_dict(self) -> dict:
        return {
            "id": self.id,
            "content_sha256": self.content_sha256,
            "parents": list(self.parents),
            "algorithm": self.algorithm,
            "notes": self.notes,
            "files": dict(self.files),
            "status": "unverified",
            **({"harness": "dsh", "modification_type": "prompt", "changed_components": ["@deepseek-ai/dsh-system-prompt:personaPrefix"]}
               if DSH_PROMPT in self.files and self.parents else {}),
        }


@dataclass(frozen=True)
class Budget:
    agent_turns: int = 1
    trials: int = 4
    seconds: int = 900

    def __post_init__(self):
        for value, limit in ((self.agent_turns, 1), (self.trials, 64), (self.seconds, 3600)):
            if type(value) is not int or not 1 <= value <= limit:
                raise OptimizationError("budget requires positive agent_turns=1, trials ≤64 and seconds ≤3600")


@dataclass(frozen=True)
class Context:
    request_id: str
    case_id: str
    baseline: Candidate
    evidence: str = ""
    evidence_refs: tuple[str, ...] = ()


@dataclass(frozen=True)
class Trial:
    id: str
    case_id: str
    candidate_id: str
    trajectory: str
    answer: str
    valid: bool
    rewards: dict[str, float] = field(default_factory=dict)
    input_tokens: int | None = None
    output_tokens: int | None = None
    seconds: float | None = None
    phase: str = "probe"
    artifact_dir: str | None = None
    cost_usd: float | None = None
    tool_calls: int | None = None
    nonzero_command_exits: int | None = None
    result_sha256: str | None = None
    deliverables: dict[str, str] = field(default_factory=dict)
