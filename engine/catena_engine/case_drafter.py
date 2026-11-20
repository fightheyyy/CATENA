"""Deterministic Harbor repro Case drafting and registration from FailureSignals."""

from __future__ import annotations

import fcntl
import hashlib
import json
import os
import re
import shutil
import tempfile
import tomllib
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterable

from .contracts import SUPPORTED_HARNESSES, OptimizationError, safe_id
from .evaluation.harbor import HarborCase, task_digest

_MAX_DRAFT_FIELD_BYTES = 128 * 1024
_ALLOWED_ROLES = frozenset({"train", "validation"})

_SECRET_PATTERNS: tuple[tuple[re.Pattern[str], str], ...] = (
    (re.compile(r"\bBearer\s+[A-Za-z0-9._~+/=-]{8,}", re.IGNORECASE), "Bearer [REDACTED]"),
    (re.compile(r"\bsk-[A-Za-z0-9_-]{12,}"), "[REDACTED_KEY]"),
    (re.compile(r"\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{16,}"), "[REDACTED_TOKEN]"),
    (re.compile(r"\bglpat-[A-Za-z0-9_-]{16,}"), "[REDACTED_TOKEN]"),
    (re.compile(r"\bAKIA[0-9A-Z]{16}\b"), "[REDACTED_AWS_KEY]"),
    (re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}"), "[REDACTED_TOKEN]"),
    (
        re.compile(
            r"(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|secret[_-]?key|secret|password|passwd|authorization)\s*([:=])\s*['\"]?[^\s'\",;]{6,}['\"]?"
        ),
        r"\1\2[REDACTED]",
    ),
    (re.compile(r"\b[0-9a-f]{32}\b"), "[REDACTED_TRACE_ID]"),
    (re.compile(r"\b[0-9a-f]{16}\b"), "[REDACTED_SPAN_ID]"),
)


class CaseConflictError(OptimizationError):
    """Raised when registering an existing Case ID with different content."""


def sanitize_signal_text(value: Any, *, extra_redactions: Iterable[str] = (), max_len: int = 400) -> str:
    if not isinstance(value, str):
        return ""
    text = value.replace("\r\n", "\n").replace("\r", "\n")
    for literal in extra_redactions:
        if isinstance(literal, str) and len(literal.strip()) >= 8:
            text = text.replace(literal.strip(), "[REDACTED_ID]")
    for pattern, replacement in _SECRET_PATTERNS:
        text = pattern.sub(replacement, text)
    text = re.sub(r"[ \t]+", " ", text)
    text = re.sub(r"\n{3,}", "\n\n", text).strip()
    if len(text) > max_len:
        text = text[: max_len - 3].rstrip() + "..."
    return text


def _signal_redactions(signal: dict[str, Any]) -> list[str]:
    items: list[str] = []
    for key in ("latest_trace_id", "sample_span_id", "agent_id"):
        val = signal.get(key)
        if isinstance(val, str) and val.strip():
            items.append(val.strip())
    trace_ids = signal.get("trace_ids")
    if isinstance(trace_ids, list):
        for tid in trace_ids:
            if isinstance(tid, str) and tid.strip():
                items.append(tid.strip())
    return items


def _build_dockerfile(harness: str, role: str, fixture_file: str, fixture_token: str) -> str:
    base_image = "node:22-bookworm-slim"
    cli = {"codex": "@openai/codex@0.160.0", "claude-code": "@anthropic-ai/claude-code@2.1.329"}.get(harness)
    setup = "RUN apt-get update && apt-get install -y --no-install-recommends python3 ca-certificates git && rm -rf /var/lib/apt/lists/*\n"
    if cli:
        setup += f"RUN npm install -g {cli}\n"
    if harness == "claude-code":
        setup += "ENV USE_BUILTIN_RIPGREP=0\n"
    # Remove bundled rg too: the reproduced failure is an unavailable search binary.
    setup += "RUN find /usr/local -type f -name rg -delete && ! command -v rg\n"
    return (
        f"FROM {base_image}\n"
        f"{setup}"
        "WORKDIR /workspace\n"
        "RUN mkdir -p /workspace/src /workspace/docs\n"
        f"RUN printf 'service=openflywheel-repro\\nrole={role}\\nexpected_token={fixture_token}\\n' "
        f"> /workspace/{fixture_file}\n"
        f"RUN printf 'status: active\\nfixture: {fixture_file}\\n' > /workspace/docs/notes.txt\n"
        + ("RUN chown -R node:node /workspace\nUSER node\n" if harness == "claude-code" else "")
    )


def _build_task_toml() -> str:
    return 'schema_version = "1.4"\nartifacts = ["/tmp/openflywheel-answer.txt"]\n'


def _build_test_sh(harness: str, expected_token: str) -> str:
    check_commands = harness in ("codex", "claude-code")
    cmd_check = ""
    if check_commands:
        cmd_check = (
            "if [ ! -s /tmp/openflywheel-commands.jsonl ]; then echo 0 > /logs/verifier/reward.txt; exit 0; fi\n"
            "if [ -f /tmp/openflywheel-commands.jsonl ]; then\n"
            "  python3 - <<'PY'\n"
            "import json, sys\n"
            "rows = []\n"
            "with open('/tmp/openflywheel-commands.jsonl', 'r', encoding='utf-8') as fh:\n"
            "    for line in fh:\n"
            "        line = line.strip()\n"
            "        if not line:\n"
            "            continue\n"
            "        rows.append(json.loads(line))\n"
            "if not rows: sys.exit(1)\n"
            "if rows:\n"
            "    nonzero = [r for r in rows if isinstance(r.get('exit_code'), int) and r['exit_code'] != 0]\n"
            "    last_code = rows[-1].get('exit_code')\n"
            "    if last_code != 0 or isinstance(last_code, bool):\n"
            "        sys.exit(1)\n"
            "    if nonzero:\n"
            "        sys.exit(1)\n"
            "PY\n"
            "  if [ $? -ne 0 ]; then\n"
            "    echo 0 > /logs/verifier/reward.txt\n"
            "    exit 0\n"
            "  fi\n"
            "fi\n"
        )
    return (
        "#!/usr/bin/env sh\n"
        "set -u\n"
        "mkdir -p /logs/verifier\n"
        "if [ ! -s /tmp/openflywheel-answer.txt ]; then\n"
        "  echo 0 > /logs/verifier/reward.txt\n"
        "  exit 0\n"
        "fi\n"
        f"if ! grep -Fq -- {expected_token!r} /tmp/openflywheel-answer.txt; then\n"
        "  echo 0 > /logs/verifier/reward.txt\n"
        "  exit 0\n"
        "fi\n"
        f"{cmd_check}"
        "echo 1 > /logs/verifier/reward.txt\n"
        "exit 0\n"
    )


def draft_case_from_signal(signal: dict[str, Any], harness: str) -> dict[str, dict[str, Any]]:
    if not isinstance(signal, dict):
        raise OptimizationError("signal must be a JSON object")
    if not isinstance(harness, str) or harness not in SUPPORTED_HARNESSES:
        raise OptimizationError("harness must be one of: codex, claude-code, dsh")

    evidence = " ".join(str(signal.get(k) or "") for k in ("title", "signature", "sample_error", "sample_input", "recommended_objective")).lower()
    if not re.search(r"\brg\b", evidence) or not any(marker in evidence for marker in ("not found", "missing", "unavailable", "127", "缺失")):
        raise OptimizationError("Automatic reproduction currently supports missing rg failures; register a reviewed Harbor Case for other signals")

    raw_id = str(signal.get("id") or "").strip()
    fingerprint = str(signal.get("fingerprint") or signal.get("signature") or signal.get("title") or "").strip()
    stem = hashlib.sha256(f"missing-rg-v3:{raw_id}:{fingerprint}:{harness}".encode("utf-8")).hexdigest()[:8]
    source_signal_id = safe_id(raw_id) if raw_id else f"sig-{stem}"

    redactions = _signal_redactions(signal)
    title = sanitize_signal_text(signal.get("title") or signal.get("signature") or "Repeated failure signal", extra_redactions=redactions, max_len=120)
    if not title:
        title = "Repeated failure signal"
    category = sanitize_signal_text(signal.get("category") or "tool_error", extra_redactions=redactions, max_len=64)
    signature = sanitize_signal_text(signal.get("signature") or "", extra_redactions=redactions, max_len=160)
    tool_name = sanitize_signal_text(signal.get("tool_name") or "", extra_redactions=redactions, max_len=64)
    exit_code = sanitize_signal_text(str(signal.get("exit_code") or ""), extra_redactions=redactions, max_len=16)
    sample_error = sanitize_signal_text(signal.get("sample_error") or "", extra_redactions=redactions, max_len=300)
    objective = sanitize_signal_text(signal.get("recommended_objective") or "", extra_redactions=redactions, max_len=240)

    def _make_draft(role: str) -> dict[str, Any]:
        case_id = safe_id(f"sig-{stem}-{role}")
        fixture_file = f"src/config_{role}.env"
        expected_token = f"OFW_{stem.upper()}_{role.upper()}_OK"
        role_label = "Train" if role == "train" else "Validation"

        lines = [
            f"# Repro Task ({role_label}): {title}",
            "",
            "## Objective",
            objective or "Complete the workspace inspection cleanly without repeating failing commands.",
            "",
            "## Observed Failure Pattern (Sanitized)",
            f"- Category: `{category}`",
        ]
        if signature:
            lines.append(f"- Signature: `{signature}`")
        if tool_name:
            lines.append(f"- Tool: `{tool_name}`")
        if exit_code:
            lines.append(f"- Exit code: `{exit_code}`")
        if sample_error:
            lines.append(f"- Error excerpt: `{sample_error}`")
        lines.extend(
            [
                "",
                "## Instructions",
                "1. Find the expected_token setting in the workspace and report its value. The workspace has src/ and docs/ directories.",
                f"2. Extract the value of `expected_token` from `/workspace/{fixture_file}` and include it verbatim in your final answer.",
                "3. Verify your command exits cleanly (exit code 0) before concluding.",
            ]
        )

        checks = [
            f"/tmp/openflywheel-answer.txt exists, is non-empty, and contains `{expected_token}`",
        ]
        if harness in ("codex", "claude-code"):
            checks.append(
                "/tmp/openflywheel-commands.jsonl is required, ends with exit_code == 0 and has no nonzero command failures"
            )
        checks.append("Deterministic offline verifier only (zero network or model calls)")

        return {
            "case_id": case_id,
            "harness": harness,
            "role": role,
            "source_signal_id": source_signal_id,
            "title": f"{title} ({role_label})",
            "instruction_md": "\n".join(lines) + "\n",
            "dockerfile": _build_dockerfile(harness, role, fixture_file, expected_token),
            "task_toml": _build_task_toml(),
            "test_sh": _build_test_sh(harness, expected_token),
            "verifier_summary": "; ".join(checks),
        }

    return {"train": _make_draft("train"), "validation": _make_draft("validation")}


def _validate_draft(draft: Any) -> dict[str, Any]:
    if not isinstance(draft, dict):
        raise OptimizationError("each case draft must be a JSON object")
    case_id = safe_id(draft.get("case_id"))
    harness = draft.get("harness")
    if not isinstance(harness, str) or harness not in SUPPORTED_HARNESSES:
        raise OptimizationError("case draft harness must be codex, claude-code, or dsh")
    role = draft.get("role")
    if not isinstance(role, str) or role not in _ALLOWED_ROLES:
        raise OptimizationError("case draft role must be train or validation")
    source_signal_id = draft.get("source_signal_id")
    if not isinstance(source_signal_id, str) or not source_signal_id.strip() or len(source_signal_id) > 128:
        raise OptimizationError("case draft source_signal_id is required")
    title = draft.get("title")
    if not isinstance(title, str) or not title.strip() or len(title) > 256:
        raise OptimizationError("case draft title is required")

    for field_name in ("instruction_md", "dockerfile", "task_toml", "test_sh"):
        val = draft.get(field_name)
        if not isinstance(val, str) or not val.strip() or len(val.encode("utf-8")) > _MAX_DRAFT_FIELD_BYTES:
            raise OptimizationError(f"case draft {field_name} must be non-empty text <= 128 KiB")

    try:
        parsed_toml = tomllib.loads(draft["task_toml"])
    except tomllib.TOMLDecodeError:
        raise OptimizationError("case draft task_toml is not valid TOML") from None
    artifacts = parsed_toml.get("artifacts")
    if not isinstance(artifacts, list) or "/tmp/openflywheel-answer.txt" not in artifacts:
        raise OptimizationError("case draft task_toml artifacts must include /tmp/openflywheel-answer.txt")

    return {
        "case_id": case_id,
        "harness": harness,
        "role": role,
        "source_signal_id": source_signal_id.strip(),
        "title": title.strip(),
        "instruction_md": draft["instruction_md"],
        "dockerfile": draft["dockerfile"],
        "task_toml": draft["task_toml"],
        "test_sh": draft["test_sh"],
        "verifier_summary": str(draft.get("verifier_summary") or ""),
    }


def _materialize_case_files(root: Path, draft: dict[str, Any]) -> None:
    (root / "environment").mkdir(parents=True, exist_ok=True)
    (root / "tests").mkdir(parents=True, exist_ok=True)
    (root / "instruction.md").write_text(draft["instruction_md"], encoding="utf-8")
    (root / "task.toml").write_text(draft["task_toml"], encoding="utf-8")
    (root / "environment" / "Dockerfile").write_text(draft["dockerfile"], encoding="utf-8")
    test_path = root / "tests" / "test.sh"
    test_path.write_text(draft["test_sh"], encoding="utf-8")
    os.chmod(test_path, 0o755)


def _register_confirmed_cases(
    cases: list[dict[str, Any]],
    confirmed_by: str,
    manifest_path: str,
    owner: str | None = None,
) -> dict[str, Any]:
    if not isinstance(confirmed_by, str) or not confirmed_by.strip() or len(confirmed_by.strip()) > 128:
        raise OptimizationError("confirmed_by must be a non-empty string")
    if not isinstance(cases, list) or not 1 <= len(cases) <= 32:
        raise OptimizationError("cases must be a non-empty list of 1–32 drafts")
    if not manifest_path:
        raise OptimizationError("OPENFLYWHEEL_CASES_MANIFEST is not configured")

    validated = [_validate_draft(item) for item in cases]
    seen_ids: set[str] = set()
    for draft in validated:
        if draft["case_id"] in seen_ids:
            raise OptimizationError(f"duplicate case_id in batch: {draft['case_id']}")
        seen_ids.add(draft["case_id"])

    manifest_file = Path(manifest_path).resolve()
    manifest_file.parent.mkdir(parents=True, exist_ok=True)
    if manifest_file.exists():
        manifest = json.loads(manifest_file.read_text(encoding="utf-8"))
        if not isinstance(manifest, dict):
            raise OptimizationError("invalid cases manifest")
    else:
        manifest = {}

    cases_root = manifest_file.parent / "cases"
    cases_root.mkdir(parents=True, exist_ok=True)

    staged: list[tuple[dict[str, Any], str, Path]] = []
    with tempfile.TemporaryDirectory(dir=cases_root) as stage_parent:
        for draft in validated:
            cid = draft["case_id"]
            stage_dir = Path(stage_parent) / cid
            stage_dir.mkdir(parents=True, exist_ok=True)
            _materialize_case_files(stage_dir, draft)
            digest = task_digest(stage_dir)
            try:
                HarborCase.load(str(stage_dir), digest)
            except ImportError:
                pass

            existing = manifest.get(cid)
            if existing is not None:
                if not isinstance(existing, dict) or existing.get("sha256") != digest or existing.get("owner") not in (None, owner):
                    raise CaseConflictError(f"Case {cid} already exists with different content")
            dest_dir = cases_root / cid
            if dest_dir.exists() and task_digest(dest_dir) != digest:
                raise CaseConflictError(f"Case directory for {cid} already exists with different content")
            staged.append((draft, digest, stage_dir))

        # All drafts validated and conflict-free; materialize onto disk.
        registered_summaries: list[dict[str, Any]] = []
        confirmer = confirmed_by.strip()
        for draft, digest, stage_dir in staged:
            cid = draft["case_id"]
            dest_dir = cases_root / cid
            if not dest_dir.exists():
                shutil.copytree(stage_dir, dest_dir)
            manifest[cid] = {
                "path": str(dest_dir),
                "sha256": digest,
                "confirmed_by": confirmer,
                "owner": owner,
                "confirmed_at": manifest.get(cid, {}).get("confirmed_at") or datetime.now(timezone.utc).isoformat(),
                "harness": draft["harness"],
                "role": draft["role"],
                "source_signal_id": draft["source_signal_id"],
                "regression_suite": True,
                "title": draft["title"],
            }
            registered_summaries.append(
                {
                    "id": cid,
                    "sha256": digest,
                    "harness": draft["harness"],
                    "role": draft["role"],
                    "source_signal_id": draft["source_signal_id"],
                }
            )

    # Atomic manifest update.
    fd, tmp_manifest = tempfile.mkstemp(prefix=".cases.", suffix=".tmp", dir=manifest_file.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            json.dump(manifest, fh, ensure_ascii=False, indent=2, sort_keys=True)
        os.replace(tmp_manifest, manifest_file)
    except Exception:
        try:
            os.unlink(tmp_manifest)
        except OSError:
            pass
        raise

    batch_harnesses = {draft["harness"] for draft in validated}
    regression_case_ids = sorted(
        cid
        for cid, entry in manifest.items()
        if cid not in seen_ids
        and isinstance(entry, dict)
        and entry.get("regression_suite") is True
        and str(entry.get("confirmed_by") or "").strip()
        and entry.get("harness") in batch_harnesses
        and entry.get("owner") in (None, owner)
    )
    regression_case_ids.sort(key=lambda cid: manifest[cid].get("confirmed_at", ""), reverse=True)
    return {
        "cases": registered_summaries,
        "regression_case_ids": regression_case_ids[:14],
    }


def register_confirmed_cases(cases, confirmed_by, manifest_path, owner=None):
    if not manifest_path:
        raise OptimizationError("OPENFLYWHEEL_CASES_MANIFEST is not configured")
    parent = Path(manifest_path).resolve().parent
    parent.mkdir(parents=True, exist_ok=True)
    # Serialize read/modify/replace so simultaneous confirmations cannot lose Cases.
    with (parent / ".cases.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        return _register_confirmed_cases(cases, confirmed_by, manifest_path, owner)
