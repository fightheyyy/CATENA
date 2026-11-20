import json

import pytest
from test_improvement import ATIF

from catena_engine.contracts import (
    CLAUDE_PROMPT,
    CODEX_PROMPT,
    SCHEMA,
    Budget,
    Candidate,
    Context,
    OptimizationError,
    Trial,
)
from catena_engine.improvement import Experiment, parse, run_payload
from catena_engine.strategies import StrategyConfig


class _CodingAgentEvaluator:
    def __init__(self, *, regress_case: str | None = None):
        self.seen = []
        self.regress_case = regress_case

    def preflight(self):
        pass

    def task_prompt(self, case_id):
        return "Inspect /workspace/src/config_train.env and return expected_token."

    def probe(self, case_id, harness, timeout, cancelled=None):
        self.seen.append((case_id, harness.id))
        is_baseline = not harness.parents
        if case_id == self.regress_case and not is_baseline:
            score = 0.0
        elif case_id == "train-case" and is_baseline:
            score = 0.0
        else:
            score = 1.0
        return Trial(
            str(len(self.seen)),
            case_id,
            harness.id,
            ATIF,
            "final reply",
            True,
            {"HIDDEN_VERIFIER_SENTINEL": score},
            input_tokens=100 if is_baseline else 60,
            output_tokens=20 if is_baseline else 15,
            seconds=2.5 if is_baseline else 1.2,
            tool_calls=3 if is_baseline else 1,
            nonzero_command_exits=2 if is_baseline else 0,
            deliverables={"/tmp/openflywheel-answer.txt": "OFW_OK"},
        )


@pytest.mark.parametrize(
    ("harness", "prompt_file", "skill_path"),
    [
        ("codex", CODEX_PROMPT, ".agents/skills/search-fallback/SKILL.md"),
        ("claude-code", CLAUDE_PROMPT, ".claude/skills/search-fallback/SKILL.md"),
    ],
)
def test_coding_agent_gepa_pareto_telemetry_and_anti_leakage(tmp_path, harness, prompt_file, skill_path):
    baseline = Candidate({prompt_file: "Initial agent rules."})
    ctx = Context("req-1", "train-case", baseline, "Observed rg exit_code=127.", ("sig-1",))
    evaluator = _CodingAgentEvaluator()

    class _CodingRuntime:
        def __init__(self):
            self.prompts = []

        def run(self, prompt, timeout, tool, output, cancelled, *, mode):
            self.prompts.append(prompt)
            assert tool is None
            assert mode == "coding-agent-optimize"
            assert "HIDDEN_VERIFIER_SENTINEL" not in prompt
            assert "heldout" not in prompt
            assert "reg-1" not in prompt
            parsed = json.loads(prompt)
            tel = parsed["baseline_observation"]["telemetry"]
            assert tel["tool_calls"] == 3
            assert tel["nonzero_command_exits"] == 2
            assert tel["seconds"] == 2.5
            turn = len(self.prompts)
            if turn == 1:
                return {
                    "value": {
                        "text": "Round 1: add grep fallback rule.",
                        "files": [{"path": prompt_file, "content": "Always fall back to grep -rn when rg is absent."}],
                    },
                    "input_tokens": 20,
                    "output_tokens": 10,
                }
            return {
                "value": {
                    "text": "Round 2: add dedicated fallback skill.",
                    "files": [
                        {"path": prompt_file, "content": "Fall back to grep -rn and verify exit_code=0."},
                        {"path": skill_path, "content": "Use grep -rn when rg is unavailable."},
                    ],
                },
                "input_tokens": 22,
                "output_tokens": 12,
            }

    runtime = _CodingRuntime()
    strategy = StrategyConfig(name="gepa-pareto")
    result = Experiment(
        ctx,
        runtime,
        evaluator,
        Budget(agent_turns=2, trials=12),
        reserved=6,
        output=tmp_path,
        strategy=strategy,
    ).run(["heldout", "reg-1"])

    assert result["harness"] == harness
    assert result["candidates"][0]["harness"] == harness
    assert result["regression_summary"] == {
        "total_cases": 3,
        "held_out_cases": 2,
        "passed_cases": 3,
        "regressed_cases": 0,
        "zero_regressions": True,
        "candidate_passes_train": True,
    }


def test_regression_summary_detects_held_out_regression(tmp_path):
    baseline = Candidate({CODEX_PROMPT: "Initial rules."})
    ctx = Context("req-reg", "train-case", baseline, "Observed failure.", ("sig-2",))
    evaluator = _CodingAgentEvaluator(regress_case="reg-1")

    class _SingleRuntime:
        def run(self, prompt, timeout, tool, output, cancelled, *, mode):
            assert mode == "coding-agent-optimize"
            return {
                "value": {
                    "text": "Candidate change.",
                    "files": [{"path": CODEX_PROMPT, "content": "Updated rules."}],
                },
                "input_tokens": 10,
                "output_tokens": 5,
            }

    result = Experiment(
        ctx,
        _SingleRuntime(),
        evaluator,
        Budget(agent_turns=1, trials=10),
        reserved=6,
        output=tmp_path,
        strategy=StrategyConfig(name="single-shot"),
    ).run(["heldout", "reg-1"])

    assert result["regression_summary"] == {
        "total_cases": 3,
        "held_out_cases": 2,
        "passed_cases": 2,
        "regressed_cases": 1,
        "zero_regressions": False,
        "candidate_passes_train": True,
    }


def test_parse_allows_up_to_16_validation_cases_and_run_payload_enforces_frozen_dataset(monkeypatch, tmp_path):
    base_payload = {
        "schema": SCHEMA,
        "request_id": "req-codex",
        "case_id": "train-case",
        "baseline": {CODEX_PROMPT: "Rules."},
        "model": {
            "provider": "openai",
            "base_url": "https://example.test/v1",
            "model": "gpt-5",
            "api_key": "DO_NOT_PERSIST",
        },
    }
    _, _, _, cases, _ = parse({**base_payload, "validation_case_ids": [f"val-{i}" for i in range(16)]})
    assert len(cases) == 16

    with pytest.raises(OptimizationError, match="sixteen"):
        parse({**base_payload, "validation_case_ids": [f"val-{i}" for i in range(17)]})

    manifest = tmp_path / "cases.json"
    manifest.write_text("{}", encoding="utf-8")
    monkeypatch.setenv("OPENFLYWHEEL_CASES_MANIFEST", str(manifest))
    monkeypatch.setenv("OPENFLYWHEEL_RUNS_ROOT", str(tmp_path / "runs"))

    # Missing dataset_id / case_hashes must be rejected for codex & claude-code too.
    with pytest.raises(OptimizationError, match="frozen dataset"):
        run_payload({**base_payload, "validation_case_ids": ["heldout"]})

    # Duplicate case_hashes rejected.
    same_hash = "a" * 64
    with pytest.raises(OptimizationError, match="frozen dataset"):
        run_payload(
            {
                **base_payload,
                "dataset_id": "ds-1",
                "validation_case_ids": ["heldout"],
                "case_hashes": {"train-case": same_hash, "heldout": same_hash},
            }
        )
