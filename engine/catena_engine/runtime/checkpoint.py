"""Persist only native Codex rollout files, with a portable bounded payload."""

import base64
import json
import re
import zlib
from pathlib import Path

from ..contracts import OptimizationError

THREAD = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")
LIMIT = 8 * 1024 * 1024
WIRE_LIMIT = 1024 * 1024


def restore(home: Path, checkpoint: dict) -> str:
    thread = checkpoint["thread_id"]
    if not THREAD.fullmatch(thread):
        raise OptimizationError("Invalid Codex thread identity")
    packed = base64.b64decode(checkpoint["rollout"], validate=True)
    if len(packed) > WIRE_LIMIT:
        raise OptimizationError("Codex checkpoint exceeds compressed limit")
    decoder = zlib.decompressobj()
    data = decoder.decompress(packed, LIMIT + 1)
    if not decoder.eof or decoder.unused_data or len(data) > LIMIT:
        raise OptimizationError("Invalid or oversized Codex checkpoint")
    name = checkpoint["filename"]
    if not re.fullmatch(r"rollout-[0-9T-]+-" + thread + r"\.jsonl", name):
        raise OptimizationError("Invalid Codex rollout filename")
    folder = home / "sessions"
    folder.mkdir()
    (folder / name).write_bytes(data)
    return thread


def capture(home: Path, thread: str, token: str) -> dict:
    if not THREAD.fullmatch(thread):
        raise OptimizationError("Invalid Codex thread identity")
    files = list((home / "sessions").rglob(f"rollout-*-{thread}.jsonl"))
    if len(files) != 1 or files[0].stat().st_size > LIMIT:
        raise OptimizationError("Codex rollout is unavailable or oversized")
    raw = files[0].read_bytes()
    if token.encode() in raw:
        raise OptimizationError("Codex rollout contains a transient credential")
    if not raw.endswith(b"\n") or json.loads(raw.splitlines()[0]).get("payload", {}).get("id") != thread:
        raise OptimizationError("Codex rollout identity or write is incomplete")
    last = json.loads(raw.rstrip(b"\n").rsplit(b"\n", 1)[-1])
    if last.get("type") != "event_msg" or last.get("payload", {}).get("type") != "task_complete":
        raise OptimizationError("Codex rollout has no completed turn")
    packed = zlib.compress(raw)
    if len(packed) > WIRE_LIMIT:
        raise OptimizationError("Codex checkpoint exceeds compressed limit")
    return {"thread_id": thread, "filename": files[0].name, "rollout": base64.b64encode(packed).decode()}
