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
CODEX_PROMPT = "AGENTS.md"
CLAUDE_PROMPT = "CLAUDE.md"
_SKILL = re.compile(r"\.agents/skills/[a-z0-9]+(?:-[a-z0-9]+)*/SKILL\.md\Z")
_CLAUDE_SKILL = re.compile(r"\.claude/skills/[a-z0-9]+(?:-[a-z0-9]+)*/SKILL\.md\Z")
_INTERNAL_SKILL_NAMES = frozenset({"harness-improvement", "trace-analysis"})
SUPPORTED_HARNESSES = frozenset({"dsh", "codex", "claude-code"})


class OptimizationError(ValueError):
    """Safe, credential-free operational error."""


def safe_id(value: Any) -> str:
    if not isinstance(value, str) or not _SAFE_ID.fullmatch(value):
        raise OptimizationError("a safe identifier is required")
    return value


def detect_harness(files: dict[str, str] | MappingProxyType) -> str:
    if not isinstance(files, (dict, MappingProxyType)):
        raise OptimizationError("harness files must be a mapping")
    if DSH_PROMPT in files:
        return "dsh"
    if CLAUDE_PROMPT in files or any(isinstance(path, str) and path.startswith(".claude/") for path in files):
        return "claude-code"
    return "codex"


def _skill_name(path: str) -> str | None:
    if _SKILL.fullmatch(path) or _CLAUDE_SKILL.fullmatch(path):
        return path.split("/")[-2]
    return None


def validate_files(files: dict[str, str]) -> dict[str, str]:
    if not isinstance(files, dict) or not 1 <= len(files) <= 32:
        raise OptimizationError("harness must contain 1–32 files")
    if any(not isinstance(path, str) for path in files):
        raise OptimizationError("harness file paths must be strings")
    for path in files:
        name = _skill_name(path)
        if name in _INTERNAL_SKILL_NAMES:
            raise OptimizationError("The internal analysis Skill cannot be installed in a target harness")
    if any(not isinstance(text, str) or not text.strip() or len(text.encode()) > 32768 for text in files.values()):
        raise OptimizationError("harness components must be nonempty text of at most 32 KiB")
    if sum(len(text.encode()) for text in files.values()) > 128 * 1024:
        raise OptimizationError("harness exceeds 128 KiB")

    harness = detect_harness(files)
    if harness == "dsh":
        content = files[DSH_PROMPT]
        if any(path != DSH_PROMPT and not _SKILL.fullmatch(path) for path in files):
            raise OptimizationError("DSH targets accept one dsh-system-prompt.json component and .agents/skills/<name>/SKILL.md")
        try:
            config = json.loads(content)
        except ValueError:
            raise OptimizationError("invalid DSH SystemPrompt configuration") from None
        if (not isinstance(config, dict) or set(config) != {"personaPrefix"} or
                not isinstance(config["personaPrefix"], str) or not config["personaPrefix"].strip() or
                "{{" in config["personaPrefix"]):
            raise OptimizationError("DSH SystemPrompt requires a literal personaPrefix")
        return {**dict(sorted(files.items())), DSH_PROMPT: json.dumps(config, ensure_ascii=False)}

    if harness == "claude-code":
        if any(path != CLAUDE_PROMPT and not _CLAUDE_SKILL.fullmatch(path) for path in files):
            raise OptimizationError("Claude Code targets accept CLAUDE.md and .claude/skills/<name>/SKILL.md only")
        return dict(sorted(files.items()))

    if any(path != CODEX_PROMPT and not _SKILL.fullmatch(path) for path in files):
        raise OptimizationError("Codex targets accept AGENTS.md and .agents/skills/<name>/SKILL.md only")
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
        harness = detect_harness(self.files)
        if harness == "dsh" and self.parents:
            meta = {
                "harness": "dsh",
                "modification_type": "prompt",
                "changed_components": ["@deepseek-ai/dsh-system-prompt:personaPrefix"],
            }
        else:
            root_file = {
                "dsh": DSH_PROMPT,
                "codex": CODEX_PROMPT,
                "claude-code": CLAUDE_PROMPT,
            }[harness]
            has_root = root_file in self.files
            has_skills = any(path != root_file for path in self.files)
            if not self.parents:
                mod_type = "baseline"
            elif has_root and has_skills:
                mod_type = "prompt+skills"
            elif has_skills:
                mod_type = "skill"
            else:
                mod_type = "prompt"
            meta = {
                "harness": harness,
                "modification_type": mod_type,
                "changed_components": sorted(self.files.keys()),
            }
        return {
            "id": self.id,
            "content_sha256": self.content_sha256,
            "parents": list(self.parents),
            "algorithm": self.algorithm,
            "notes": self.notes,
            "files": dict(self.files),
            "status": "unverified",
            **meta,
        }


@dataclass(frozen=True)
class Budget:
    agent_turns: int = 1
    trials: int = 4
    seconds: int = 900

    def __post_init__(self):
        for value, limit in ((self.agent_turns, 4), (self.trials, 64), (self.seconds, 3600)):
            if type(value) is not int or not 1 <= value <= limit:
                raise OptimizationError("budget requires positive agent_turns ≤4, trials ≤64 and seconds ≤3600")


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
