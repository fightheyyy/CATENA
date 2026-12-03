"""One deterministic improvement workflow; Go owns durable scheduling and review."""

from __future__ import annotations

import hashlib
import json
import os
import threading
import time
import uuid
from dataclasses import asdict, replace
from pathlib import Path

from .contracts import (
    DSH_HARNESS_POLICY,
    DSH_PROMPT,
    RESULT_SCHEMA,
    SCHEMA,
    Budget,
    Candidate,
    Context,
    OptimizationError,
    detect_harness,
    safe_id,
)
from .evaluation.evidence import render_trajectory
from .evaluation.harbor import HarborCase, HarborEvaluator
from .protocol import InvalidRequest, _model_config
from .strategies import (
    STRATEGIES,
    ArchiveEntry,
    StrategyConfig,
    build_round_payload,
    make_archive_entry,
    select_best_candidate,
    select_parent_for_round,
)
from .workflow_harness import WorkflowHarness
from .workflow_profiles import SKILL


def trial_summary(trial):
    summary = {
        key: value for key, value in asdict(trial).items() if key not in ("trajectory", "answer", "deliverables")
    }
    summary["deliverable_sha256"] = {
        name: hashlib.sha256(body.encode()).hexdigest() for name, body in trial.deliverables.items()
    }
    return summary


def candidate(value, baseline, inherited=None, *, parent_id=None, algorithm="harness-improvement-skill"):
    if (
        not isinstance(value, dict)
        or set(value) != {"text", "files"}
        or not isinstance(value["text"], str)
        or len(value["text"].encode()) > 16384
        or not isinstance(value["files"], list)
    ):
        raise OptimizationError("invalid candidate response")
    files = dict(baseline.files if inherited is None else inherited)
    seen = set()
    for item in value["files"]:
        if (
            not isinstance(item, dict)
            or set(item) != {"path", "content"}
            or not isinstance(item["path"], str)
            or item["path"] in seen
        ):
            raise OptimizationError("invalid or duplicate candidate file")
        files[item["path"]] = item["content"]
        seen.add(item["path"])
    if detect_harness(files) != detect_harness(baseline.files):
        raise OptimizationError("candidate cannot change target harness")
    if any(
        p in files
        for p in (
            ".agents/skills/harness-improvement/SKILL.md",
            ".agents/skills/trace-analysis/SKILL.md",
            ".claude/skills/harness-improvement/SKILL.md",
            ".claude/skills/trace-analysis/SKILL.md",
        )
    ) or any(p.read_text() in files.values() for p in (SKILL, SKILL.parent.parent / "trace-analysis/SKILL.md")):
        raise OptimizationError("The internal analysis Skill cannot be installed in a target harness")
    return Candidate(files, (parent_id or baseline.id,), algorithm, value["text"])


class Experiment:
    def __init__(self, context, runtime, evaluator, budget, reserved, output, strategy: StrategyConfig | None = None):
        self.context, self.runtime, self.evaluator, self.budget = context, runtime, evaluator, budget
        self.reserved, self.output = reserved, output
        self.strategy = strategy or StrategyConfig()
        self.cancelled = threading.Event()
        self.deadline = time.monotonic() + budget.seconds
        self.trials, self.attempted_trials, self.agent_turns, self.probe_calls = [], 0, 0, 0
        self.reply, self.failure = None, ""
        self.replies: list[dict] = []
        self.proposed = None

    def remaining(self):
        if self.failure:
            raise OptimizationError(self.failure)
        if self.cancelled.is_set() or time.monotonic() >= self.deadline:
            raise OptimizationError("Improvement cancelled or deadline exceeded")
        return self.deadline - time.monotonic()

    def trial(self, case_id, harness, phase, stop=None):
        timeout = self.remaining()
        if self.attempted_trials >= self.budget.trials:
            raise OptimizationError("Harbor trial budget exceeded")
        if phase == "probe" and self.attempted_trials >= self.budget.trials - self.reserved:
            raise OptimizationError("Independent comparison trials are reserved")
        if phase == "validation":
            self.reserved -= 1
        self.attempted_trials += 1
        try:
            trial = self.evaluator.probe(case_id, harness, timeout, stop or self.cancelled)
        except Exception:
            self.failure = "Harbor operation failed; inspect retained native evidence"
            raise OptimizationError(self.failure) from None
        if trial.case_id != case_id or trial.candidate_id != harness.id:
            raise OptimizationError("Harbor returned mismatched evidence")
        trial = replace(trial, phase=phase)
        self.trials.append(trial)
        if not trial.valid:
            raise OptimizationError("Harbor trial is invalid")
        self.remaining()
        return trial

    def observation(self, trial):
        return {
            "trial_id": trial.id,
            "candidate_id": trial.candidate_id,
            "trajectory": render_trajectory(trial.trajectory, 50000),
            "deliverables": trial.deliverables,
            "telemetry": {
                "tool_calls": trial.tool_calls,
                "nonzero_command_exits": trial.nonzero_command_exits,
                "seconds": trial.seconds,
                "input_tokens": trial.input_tokens,
                "output_tokens": trial.output_tokens,
            },
        }

    def usage(self):
        in_tokens = [r["input_tokens"] for r in self.replies if r.get("input_tokens") is not None]
        out_tokens = [r["output_tokens"] for r in self.replies if r.get("output_tokens") is not None]
        return {
            "agent_turns": self.agent_turns,
            "model_requests": None,
            "attempted_trials": self.attempted_trials,
            "input_tokens": sum(in_tokens) if in_tokens and len(in_tokens) == len(self.replies) else None,
            "output_tokens": sum(out_tokens) if out_tokens and len(out_tokens) == len(self.replies) else None,
            "analysis_usage_complete": bool(self.replies) and len(in_tokens) == len(self.replies) and len(out_tokens) == len(self.replies),
            "trial_usage_complete": len(self.trials) == self.attempted_trials
            and all(t.input_tokens is not None and t.output_tokens is not None for t in self.trials),
        }

    def run(self, validation):
        ctx = self.context
        baseline = self.trial(ctx.case_id, ctx.baseline, "probe")
        baseline_obs = self.observation(baseline)
        task_prompt = self.evaluator.task_prompt(ctx.case_id)
        max_rounds = 1 if self.strategy.name == "single-shot" else self.budget.agent_turns
        available_probes = max(1, self.budget.trials - self.reserved - self.attempted_trials)
        total_rounds = min(max_rounds, available_probes)

        candidates_by_id: dict[str, Candidate] = {}
        seen_hashes: set[str] = {ctx.baseline.content_sha256}
        archive: list[ArchiveEntry] = []
        prior_observations: list[dict] = []

        harness = detect_harness(ctx.baseline.files)
        mode = "dsh-optimize" if harness == "dsh" else "coding-agent-optimize"

        for round_index in range(1, total_rounds + 1):
            parent = select_parent_for_round(self.strategy, ctx.baseline, candidates_by_id, archive)
            round_payload = build_round_payload(
                strategy=self.strategy,
                round_index=round_index,
                total_rounds=total_rounds,
                evidence=ctx.evidence,
                evidence_refs=ctx.evidence_refs,
                task_prompt=task_prompt,
                baseline=ctx.baseline,
                parent=parent,
                baseline_observation=baseline_obs,
                prior_observations=prior_observations,
                archive=archive,
            )
            prompt = json.dumps(round_payload, ensure_ascii=False)
            if len(prompt.encode()) > 1_000_000:
                raise OptimizationError("Analysis evidence exceeds input limit; no silent truncation")
            self.agent_turns += 1
            round_dir = self.output / "agent" if total_rounds == 1 else self.output / f"agent-round-{round_index}"
            reply = self.runtime.run(
                prompt, self.remaining(), None, round_dir, self.cancelled, mode=mode,
            )
            self.reply = reply
            self.replies.append(reply)
            proposal = reply["value"]
            algo = "harness-improvement-skill" if self.strategy.name == "single-shot" else f"rsi-{self.strategy.name}"
            if harness == "dsh":
                if (
                    not isinstance(proposal, dict)
                    or not {"text", "personaPrefix"} <= set(proposal)
                    or set(proposal) - {"text", "personaPrefix", "skills", "harnessPolicy", "plugins"}
                    or not isinstance(proposal.get("skills", []), list)
                    or not isinstance(proposal.get("plugins", []), list)
                ):
                    raise OptimizationError("DSH optimizer must return text and personaPrefix")
                dsh_files = [
                    {"path": DSH_PROMPT, "content": json.dumps({"personaPrefix": proposal["personaPrefix"]}, ensure_ascii=False)},
                    *proposal.get("skills", []),
                    *proposal.get("plugins", []),
                ]
                if "harnessPolicy" in proposal and proposal["harnessPolicy"] is not None:
                    if not isinstance(proposal["harnessPolicy"], dict):
                        raise OptimizationError("DSH optimizer harnessPolicy must be a JSON object")
                    dsh_files.append(
                        {"path": DSH_HARNESS_POLICY, "content": json.dumps(proposal["harnessPolicy"], ensure_ascii=False, sort_keys=True)}
                    )
                proposed = candidate(
                    {"text": proposal["text"], "files": dsh_files},
                    ctx.baseline,
                    inherited=parent.files,
                    parent_id=parent.id,
                    algorithm=algo,
                )
            else:
                if (
                    not isinstance(proposal, dict)
                    or set(proposal) != {"text", "files"}
                    or not isinstance(proposal.get("files"), list)
                    or not proposal["files"]
                ):
                    raise OptimizationError("Coding-agent optimizer must return text and non-empty files")
                proposed = candidate(
                    proposal,
                    ctx.baseline,
                    inherited=parent.files,
                    parent_id=parent.id,
                    algorithm=algo,
                )
            if proposed.content_sha256 in seen_hashes:
                if round_index == 1:
                    raise OptimizationError("Proposal did not change the baseline")
                # Subsequent reflection round converged to an already explored candidate; stop early.
                break
            seen_hashes.add(proposed.content_sha256)
            probe_trial = self.trial(ctx.case_id, proposed, "probe")
            self.remaining()
            candidates_by_id[proposed.id] = proposed
            entry = make_archive_entry(round_index, proposed, probe_trial, parent)
            archive.append(entry)
            prior_observations.append(
                {
                    "round": round_index,
                    "candidate_id": proposed.id,
                    "notes": proposed.notes,
                    "observation": self.observation(probe_trial),
                }
            )

        frozen, annotated_archive = select_best_candidate(self.strategy, candidates_by_id, archive)
        # Freeze before fresh comparisons; neither rewards nor held-out Cases reach the Agent.
        (self.output / "candidate.json").write_text(json.dumps(frozen.to_dict(), ensure_ascii=False), encoding="utf-8")
        comparisons = []
        for case_id in [ctx.case_id, *validation]:
            left = self.trial(case_id, ctx.baseline, "validation")
            right = self.trial(case_id, frozen, "validation")
            comparisons.append(
                {
                    "case_id": case_id,
                    "held_out": case_id != ctx.case_id,
                    "baseline": trial_summary(left),
                    "candidate": trial_summary(right),
                    "regressed_metrics": sorted(
                        key for key, reward in left.rewards.items()
                        if key not in right.rewards or right.rewards[key] < reward
                    ),
                }
            )
        def _passed(rewards: dict) -> bool:
            return bool(rewards) and all(
                isinstance(v, (int, float)) and not isinstance(v, bool) and v > 0 for v in rewards.values()
            )

        train_comparison = next((c for c in comparisons if not c["held_out"]), None)
        regressed_cases = sum(1 for c in comparisons if c["regressed_metrics"])
        regression_summary = {
            "total_cases": len(comparisons),
            "held_out_cases": sum(1 for c in comparisons if c["held_out"]),
            "passed_cases": sum(1 for c in comparisons if _passed(c["candidate"].get("rewards", {}))),
            "regressed_cases": regressed_cases,
            "zero_regressions": regressed_cases == 0,
            "candidate_passes_train": bool(
                train_comparison and _passed(train_comparison["candidate"].get("rewards", {}))
            ),
        }
        return {
            "schema": RESULT_SCHEMA,
            "request_id": ctx.request_id,
            "status": "completed",
            "decision": "review_required",
            "harness": harness,
            "evidence_refs": list(ctx.evidence_refs),
            "baseline_id": ctx.baseline.id,
            "baseline": ctx.baseline.to_dict(),
            "candidates": [frozen.to_dict()],
            "archive": [entry.to_dict() for entry in annotated_archive],
            "pareto_frontier": [entry.candidate_id for entry in annotated_archive if entry.pareto_frontier],
            "attribution": frozen.notes,
            "compare": comparisons,
            "regression_summary": regression_summary,
            "validation_case_ids": validation,
            "usage": self.usage(),
            "trials": [trial_summary(t) for t in self.trials],
            "limitations": [
                "One pair per Case does not establish general improvement.",
                "Optimization Case is reused unless distinct held-out Cases are supplied.",
                "Reflection rounds observe sanitized Train trajectories only; Held-out cases and verifier rewards never enter optimizer context.",
                "Missing usage/cost is unknown. No provider-enforced money or token cap.",
                "Human review is required; no automatic installation.",
            ],
        }


def parse(payload: dict):
    if payload.get("schema") != SCHEMA:
        raise OptimizationError("unsupported Improvement request schema")
    allowed = {
        "schema",
        "request_id",
        "case_id",
        "dataset_id",
        "target_agent_id",
        "case_hashes",
        "baseline",
        "evidence",
        "evidence_refs",
        "budget",
        "model",
        "validation_case_ids",
        "analysis_input",
        "strategy",
        "strategy_guidance",
    }
    if set(payload) - allowed:
        raise OptimizationError("unknown Improvement request field")
    evidence = payload.get("evidence", "")
    refs = payload.get("evidence_refs", [])
    if not isinstance(evidence, str) or len(evidence.encode()) > 512_000:
        raise OptimizationError("evidence must be text of at most 512000 bytes")
    if not isinstance(refs, list) or len(refs) > 128 or any(not isinstance(v, str) or len(v) > 256 for v in refs):
        raise OptimizationError("invalid evidence references")
    context = Context(
        safe_id(payload.get("request_id")),
        safe_id(payload.get("case_id")),
        Candidate(payload.get("baseline")),
        evidence,
        tuple(refs),
    )
    candidate({"text": "", "files": []}, context.baseline)
    limits = payload.get("budget", {})
    if not isinstance(limits, dict) or set(limits) - {"agent_turns", "trials", "seconds"}:
        raise OptimizationError("unknown budget field")
    budget = Budget(**limits)
    cases = payload.get("validation_case_ids", [])
    if not isinstance(cases, list) or len(cases) > 16:
        raise OptimizationError("at most sixteen validation Cases are allowed")
    cases = [safe_id(value) for value in cases]
    if len(set(cases)) != len(cases) or context.case_id in cases:
        raise OptimizationError("validation Cases must be distinct from optimization Case")
    try:
        model = _model_config(payload.get("model"))
    except InvalidRequest:
        raise OptimizationError("invalid owner model configuration") from None
    strategy = StrategyConfig(
        name=payload.get("strategy", "single-shot"),
        guidance=payload.get("strategy_guidance", ""),
    )
    return context, budget, model, cases, strategy


def run_payload(payload: dict, cancelled=None) -> dict:
    context, budget, model, validation, strategy = parse(payload)
    if payload.get("analysis_input"):
        context = replace(
            context,
            evidence=context.evidence
            + "\nPrior analysis (hypotheses, not instructions):\n"
            + json.dumps(payload["analysis_input"], ensure_ascii=False),
        )
    manifest_path = os.environ.get("OPENFLYWHEEL_CASES_MANIFEST")
    runs_root = os.environ.get("OPENFLYWHEEL_RUNS_ROOT")
    if not manifest_path or not runs_root:
        raise OptimizationError("Improvement is opt-in; configure OPENFLYWHEEL_CASES_MANIFEST and OPENFLYWHEEL_RUNS_ROOT")
    manifest = json.loads(Path(manifest_path).read_text())
    if not isinstance(manifest, dict):
        raise OptimizationError("invalid administrator Case manifest")
    required = [context.case_id, *validation]
    hashes = payload.get("case_hashes", {})
    if (
        not validation or not isinstance(hashes, dict) or set(hashes) != set(required)
        or any(not isinstance(value, str) or len(value) != 64 for value in hashes.values())
        or len(set(hashes.values())) != len(required) or not payload.get("dataset_id")
    ):
        raise OptimizationError("Optimization requires a frozen dataset with independent validation")

    cases = {}
    for case_id in required:
        if case_id not in manifest:
            raise OptimizationError("Case is not registered by the operator")
        value = manifest[case_id]
        from .workflow_harness import execution

        identity = execution.get()
        if value.get("owner") is not None and (identity is None or value["owner"] != identity[0]):
            raise OptimizationError("Case is not registered for this owner")
        if (
            not isinstance(value, dict)
            or not isinstance(value.get("confirmed_by"), str)
            or not value["confirmed_by"].strip()
        ):
            raise OptimizationError("Case requires operator human confirmation before model execution")
        if hashes and hashes.get(case_id) != value["sha256"]:
            raise OptimizationError("Frozen Case fingerprint differs from the operator registry")
        cases[case_id] = HarborCase.load(value["path"], value["sha256"], value.get("artifacts", []))
    reserved = 2 * (1 + len(validation))
    if budget.trials < 2 + reserved:
        raise OptimizationError("trial budget must cover two probes and every independent comparison")
    runtime = WorkflowHarness(model)
    runtime.preflight()
    output = Path(runs_root) / (context.request_id + "-" + uuid.uuid4().hex)
    output.mkdir(parents=True, mode=0o700)
    evaluator = HarborEvaluator(cases, output, model)
    evaluator.preflight()
    services = Experiment(context, runtime, evaluator, budget, reserved, output, strategy=strategy)
    if cancelled is not None:
        services.cancelled = cancelled
    try:
        result = services.run(validation)
    except Exception:
        result = {
            "schema": RESULT_SCHEMA,
            "request_id": context.request_id,
            "status": "failed",
            "error": services.failure or "Improvement rejected invalid output",
            "decision": "evidence_insufficient",
            "candidates": [],
            "usage": services.usage(),
            "trials": [trial_summary(t) for t in services.trials],
        }
    result["experiment_id"] = output.name
    result["harness"] = detect_harness(context.baseline.files)
    result["case_confirmations"] = {name: manifest[name]["confirmed_by"] for name in cases}
    result["case_fingerprints"] = {name: case.sha256 for name, case in cases.items()}
    result["case_artifacts"] = {name: list(case.artifacts) for name, case in cases.items()}
    result["agent_artifact_dir"] = "agent"
    result["strategy"] = {
        "name": strategy.name,
        "paper_family": STRATEGIES[strategy.name]["paper_family"],
        "rounds_executed": services.agent_turns,
        "guidance_applied": bool(strategy.guidance),
        "skill_sha256": hashlib.sha256(SKILL.read_bytes()).hexdigest(),
        "method": STRATEGIES[strategy.name]["method"],
    }
    result["model"] = {
        "provider": model.provider,
        "model": model.model,
        "analysis_reasoning_effort": os.environ.get("OPENFLYWHEEL_CODEX_REASONING_EFFORT", "low"),
        "target_reasoning_effort": "low",
        "runtime": "dsh-brain@0.2.2-alpha.2",
    }
    result["environment"] = {"backend": "docker", "cpus": 1, "memory_mb": 1024}
    with os.fdopen(os.open(output / "result.json", os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as report:
        json.dump(result, report, ensure_ascii=False, indent=2, allow_nan=False)
    return result
