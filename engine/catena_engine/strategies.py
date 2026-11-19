"""Pluggable RSI / Harness optimization strategies with strict anti-leakage boundaries."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from typing import Any

from .contracts import Candidate, OptimizationError, Trial

STRATEGIES: dict[str, dict[str, str]] = {
    "single-shot": {
        "method": "Single-round evidence reflection against frozen Train probe",
        "paper_family": "Baseline Single-Shot",
    },
    "reflexion-multi-round": {
        "method": "Multi-round textual gradient reflection over sanitized Train probe diffs (no rewards/held-out)",
        "paper_family": "Reflexion / TextGrad",
    },
    "gepa-pareto": {
        "method": "Lineage archive evolution with Pareto frontier selection over Train probe cost & latency",
        "paper_family": "GEPA / DGM Archive",
    },
}

MAX_GUIDANCE_BYTES = 4096


@dataclass(frozen=True)
class StrategyConfig:
    name: str = "single-shot"
    guidance: str = ""

    def __post_init__(self):
        if not isinstance(self.name, str) or self.name not in STRATEGIES:
            raise OptimizationError(
                f"unsupported optimization strategy; choose one of: {', '.join(sorted(STRATEGIES))}"
            )
        if not isinstance(self.guidance, str) or len(self.guidance.encode("utf-8")) > MAX_GUIDANCE_BYTES:
            raise OptimizationError(f"strategy_guidance must be text of at most {MAX_GUIDANCE_BYTES} bytes")


@dataclass(frozen=True)
class ArchiveEntry:
    round: int
    candidate_id: str
    content_sha256: str
    parent_id: str
    notes: str
    probe_trial_id: str
    probe_input_tokens: int | None
    probe_output_tokens: int | None
    probe_seconds: float | None
    probe_tool_calls: int | None
    pareto_frontier: bool = False

    def total_tokens(self) -> int:
        if self.probe_input_tokens is None and self.probe_output_tokens is None:
            return 10**9
        return (self.probe_input_tokens or 0) + (self.probe_output_tokens or 0)

    def duration(self) -> float:
        return self.probe_seconds if self.probe_seconds is not None else 1e9

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


def compute_pareto_frontier(entries: list[ArchiveEntry]) -> list[ArchiveEntry]:
    """Mark entries non-dominated on (total_tokens, duration) — lower is better."""
    if not entries:
        return []
    result: list[ArchiveEntry] = []
    for idx, item in enumerate(entries):
        dominated = False
        for jdx, other in enumerate(entries):
            if idx == jdx:
                continue
            tok_le = other.total_tokens() <= item.total_tokens()
            dur_le = other.duration() <= item.duration()
            strictly_better = other.total_tokens() < item.total_tokens() or other.duration() < item.duration()
            if tok_le and dur_le and strictly_better:
                dominated = True
                break
        result.append(
            ArchiveEntry(
                round=item.round,
                candidate_id=item.candidate_id,
                content_sha256=item.content_sha256,
                parent_id=item.parent_id,
                notes=item.notes,
                probe_trial_id=item.probe_trial_id,
                probe_input_tokens=item.probe_input_tokens,
                probe_output_tokens=item.probe_output_tokens,
                probe_seconds=item.probe_seconds,
                probe_tool_calls=item.probe_tool_calls,
                pareto_frontier=not dominated,
            )
        )
    return result


def select_best_candidate(
    strategy: StrategyConfig,
    candidates_by_id: dict[str, Candidate],
    archive: list[ArchiveEntry],
) -> tuple[Candidate, list[ArchiveEntry]]:
    """Return the winning candidate and Pareto-annotated archive."""
    annotated = compute_pareto_frontier(archive)
    if strategy.name == "gepa-pareto":
        frontier = [entry for entry in annotated if entry.pareto_frontier]
        # Prefer the lowest-token frontier entry, breaking ties by latest round (most refined).
        winner = min(frontier, key=lambda e: (e.total_tokens(), e.duration(), -e.round))
    else:
        winner = annotated[-1]
    return candidates_by_id[winner.candidate_id], annotated


def select_parent_for_round(
    strategy: StrategyConfig,
    baseline: Candidate,
    candidates_by_id: dict[str, Candidate],
    archive: list[ArchiveEntry],
) -> Candidate:
    if not archive:
        return baseline
    if strategy.name == "gepa-pareto":
        annotated = compute_pareto_frontier(archive)
        frontier = [entry for entry in annotated if entry.pareto_frontier]
        chosen = min(frontier, key=lambda e: (e.total_tokens(), e.duration(), -e.round))
        return candidates_by_id[chosen.candidate_id]
    return candidates_by_id[archive[-1].candidate_id]


def build_round_payload(
    *,
    strategy: StrategyConfig,
    round_index: int,
    total_rounds: int,
    evidence: str,
    evidence_refs: tuple[str, ...],
    task_prompt: str,
    baseline: Candidate,
    parent: Candidate,
    baseline_observation: dict[str, Any],
    prior_observations: list[dict[str, Any]],
    archive: list[ArchiveEntry],
) -> dict[str, Any]:
    """Construct an anti-leakage optimizer input payload (NEVER includes rewards or held-out cases)."""
    payload: dict[str, Any] = {
        "evidence": evidence,
        "evidence_refs": evidence_refs,
        "evaluation_case_instruction_untrusted": task_prompt,
        "baseline": dict(baseline.files),
        "baseline_observation": baseline_observation,
    }
    if strategy.name != "single-shot" or strategy.guidance or round_index > 1:
        payload["strategy"] = {
            "name": strategy.name,
            "paper_family": STRATEGIES[strategy.name]["paper_family"],
            "round": round_index,
            "total_rounds": total_rounds,
        }
    if strategy.guidance:
        payload["user_strategy_guidance_untrusted"] = strategy.guidance
    if round_index > 1:
        payload["current_parent"] = {
            "candidate_id": parent.id,
            "files": dict(parent.files),
            "notes": parent.notes,
        }
        payload["prior_train_probe_observations"] = prior_observations
        if strategy.name == "gepa-pareto":
            payload["pareto_archive"] = [entry.to_dict() for entry in compute_pareto_frontier(archive)]
    return payload


def make_archive_entry(round_index: int, cand: Candidate, probe_trial: Trial, parent: Candidate) -> ArchiveEntry:
    return ArchiveEntry(
        round=round_index,
        candidate_id=cand.id,
        content_sha256=cand.content_sha256,
        parent_id=parent.id,
        notes=cand.notes,
        probe_trial_id=probe_trial.id,
        probe_input_tokens=probe_trial.input_tokens,
        probe_output_tokens=probe_trial.output_tokens,
        probe_seconds=probe_trial.seconds,
        probe_tool_calls=probe_trial.tool_calls,
    )
