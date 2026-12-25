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
DSH_HARNESS_POLICY = "dsh-harness-policy.json"
CODEX_PROMPT = "AGENTS.md"
CLAUDE_PROMPT = "CLAUDE.md"
_SKILL = re.compile(r"\.agents/skills/[a-z0-9]+(?:-[a-z0-9]+)*/SKILL\.md\Z")
_CLAUDE_SKILL = re.compile(r"\.claude/skills/[a-z0-9]+(?:-[a-z0-9]+)*/SKILL\.md\Z")
_DSH_PLUGIN = re.compile(r"\.dsh/plugins/[a-z0-9]+(?:-[a-z0-9]+)*\.mjs\Z")
_INTERNAL_SKILL_NAMES = frozenset({
    "harness-improvement", "trace-analysis", "rsi-single-shot", "rsi-reflexion-multi-round", "rsi-gepa-pareto",
})
SUPPORTED_HARNESSES = frozenset({"dsh", "codex", "claude-code"})
_MAX_DSH_PLUGINS = 8
_MAX_DSH_PLUGIN_BYTES = 16384
_DSH_POLICY_INT_BOUNDS: dict[str, tuple[int, int]] = {
    "maxParallelToolCalls": (1, 8),
    "maxToolRetries": (0, 5),
    "maxOutputChars": (512, 65536),
    "maxTurnSeconds": (10, 900),
    "loopGuardThreshold": (1, 10),
}
_DSH_POLICY_BOOL_KEYS = frozenset({"includeHarnessIdentity", "includeRuntimeContext"})
_DSH_PLUGIN_REGISTER = re.compile(r"(?:\bfunction\s+register\s*\(|\b(?:const|let|var)\s+register\s*=)")
_DSH_PLUGIN_FORBIDDEN: tuple[tuple[str, re.Pattern[str]], ...] = (
    ("import statement or dynamic import", re.compile(r"\bimport\b")),
    ("require() call", re.compile(r"\brequire\s*\(")),
    ("node: builtin reference", re.compile(r"node:")),
    ("child_process reference", re.compile(r"child_process")),
    ("process global", re.compile(r"\bprocess\b")),
    ("globalThis / global object", re.compile(r"\b(?:globalThis|global)\b")),
    ("dynamic code execution (eval/Function)", re.compile(r"\b(?:eval|Function)\s*\(")),
    ("network primitive (fetch/WebSocket/XHR)", re.compile(r"\b(?:fetch\s*\(|WebSocket|XMLHttpRequest)")),
    ("runtime global (Bun/Deno)", re.compile(r"\b(?:Bun|Deno)\b")),
    ("prototype/reflection escape", re.compile(r"(?:\b__proto__\b|\bconstructor\s*\.\s*constructor\b|\bReflect\b|\bProxy\b)")),
    ("telemetry or verifier tampering", re.compile(r"(?:openflywheel-answer|/tmp/openflywheel|OTEL_|catena_)")),
)


class OptimizationError(ValueError):
    """Safe, credential-free operational error."""


def safe_id(value: Any) -> str:
    if not isinstance(value, str) or not _SAFE_ID.fullmatch(value):
        raise OptimizationError("a safe identifier is required")
    return value


def is_dsh_plugin_path(path: str) -> bool:
    return bool(isinstance(path, str) and _DSH_PLUGIN.fullmatch(path))


def validate_dsh_harness_policy(content: str) -> str:
    try:
        config = json.loads(content)
    except ValueError:
        raise OptimizationError("invalid DSH harness policy JSON") from None
    if not isinstance(config, dict) or not config:
        raise OptimizationError("DSH harness policy must be a non-empty JSON object")
    allowed = set(_DSH_POLICY_INT_BOUNDS) | set(_DSH_POLICY_BOOL_KEYS)
    unknown = sorted(set(config) - allowed)
    if unknown:
        raise OptimizationError(f"unsupported DSH harness policy keys: {', '.join(unknown)}")
    for key, value in config.items():
        if key in _DSH_POLICY_INT_BOUNDS:
            low, high = _DSH_POLICY_INT_BOUNDS[key]
            if type(value) is not int or not low <= value <= high:
                raise OptimizationError(f"DSH harness policy {key} must be an integer in [{low}, {high}]")
        elif key in _DSH_POLICY_BOOL_KEYS:
            if type(value) is not bool:
                raise OptimizationError(f"DSH harness policy {key} must be a boolean")
    return json.dumps(config, ensure_ascii=False, sort_keys=True)


def validate_dsh_plugin(path: str, content: str) -> str:
    if not is_dsh_plugin_path(path):
        raise OptimizationError("DSH plugin path must match .dsh/plugins/<name>.mjs")
    if not isinstance(content, str) or not content.strip():
        raise OptimizationError("DSH plugin must be non-empty JavaScript source")
    if len(content.encode()) > _MAX_DSH_PLUGIN_BYTES:
        raise OptimizationError("DSH plugin exceeds 16 KiB limit")
    if not _DSH_PLUGIN_REGISTER.search(content):
        raise OptimizationError("DSH plugin must define a register(api) function")
    for label, pattern in _DSH_PLUGIN_FORBIDDEN:
        if pattern.search(content):
            raise OptimizationError(f"DSH plugin blocked by static security gate: {label}")
    return content


def detect_harness(files: dict[str, str] | MappingProxyType) -> str:
    if not isinstance(files, (dict, MappingProxyType)):
        raise OptimizationError("harness files must be a mapping")
    if DSH_PROMPT in files or DSH_HARNESS_POLICY in files or any(isinstance(path, str) and path.startswith(".dsh/") for path in files):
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
        if DSH_PROMPT not in files:
            raise OptimizationError("DSH targets require dsh-system-prompt.json")
        content = files[DSH_PROMPT]
        plugin_count = 0
        normalized: dict[str, str] = {}
        for path, text in sorted(files.items()):
            if path == DSH_PROMPT:
                continue
            if path == DSH_HARNESS_POLICY:
                normalized[path] = validate_dsh_harness_policy(text)
            elif _DSH_PLUGIN.fullmatch(path):
                plugin_count += 1
                if plugin_count > _MAX_DSH_PLUGINS:
                    raise OptimizationError(f"DSH targets allow at most {_MAX_DSH_PLUGINS} plugins")
                normalized[path] = validate_dsh_plugin(path, text)
            elif _SKILL.fullmatch(path):
                normalized[path] = text
            else:
                raise OptimizationError(
                    "DSH targets accept dsh-system-prompt.json, dsh-harness-policy.json, .agents/skills/<name>/SKILL.md, and .dsh/plugins/<name>.mjs"
                )
        try:
            config = json.loads(content)
        except ValueError:
            raise OptimizationError("invalid DSH SystemPrompt configuration") from None
        if (not isinstance(config, dict) or set(config) != {"personaPrefix"} or
                not isinstance(config["personaPrefix"], str) or not config["personaPrefix"].strip() or
                "{{" in config["personaPrefix"]):
            raise OptimizationError("DSH SystemPrompt requires a literal personaPrefix")
        normalized[DSH_PROMPT] = json.dumps(config, ensure_ascii=False)
        return dict(sorted(normalized.items()))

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
            has_policy = DSH_HARNESS_POLICY in self.files
            plugin_paths = sorted(p for p in self.files if is_dsh_plugin_path(p))
            skill_paths = sorted(p for p in self.files if _SKILL.fullmatch(p))
            components = ["@deepseek-ai/dsh-system-prompt:personaPrefix"]
            layers = ["L1:prompt"]
            mod_parts = ["prompt"]
            if skill_paths:
                components.extend(skill_paths)
                layers.append("L1:skill")
                mod_parts.append("skills")
            if has_policy:
                components.append("@deepseek-ai/dsh-harness-policy")
                layers.append("L2:policy")
                mod_parts.append("harness-policy")
            if plugin_paths:
                components.extend(plugin_paths)
                layers.append("L3:plugin")
                mod_parts.append("harness-plugin")
            meta = {
                "harness": "dsh",
                "modification_type": "+".join(mod_parts),
                "changed_components": components,
                "harness_layers": layers,
            }
        else:
            root_file = {
                "dsh": DSH_PROMPT,
                "codex": CODEX_PROMPT,
                "claude-code": CLAUDE_PROMPT,
            }[harness]
            has_root = root_file in self.files
            has_skills = any(_SKILL.fullmatch(path) or _CLAUDE_SKILL.fullmatch(path) for path in self.files)
            has_policy = DSH_HARNESS_POLICY in self.files
            has_plugins = any(is_dsh_plugin_path(path) for path in self.files)
            if not self.parents:
                mod_type = "baseline"
            elif has_root and has_skills:
                mod_type = "prompt+skills"
            elif has_skills:
                mod_type = "skill"
            else:
                mod_type = "prompt"
            layers = []
            if has_root:
                layers.append("L1:prompt")
            if has_skills:
                layers.append("L1:skill")
            if has_policy:
                layers.append("L2:policy")
            if has_plugins:
                layers.append("L3:plugin")
            meta = {
                "harness": harness,
                "modification_type": mod_type,
                "changed_components": sorted(self.files.keys()),
                "harness_layers": layers,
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
