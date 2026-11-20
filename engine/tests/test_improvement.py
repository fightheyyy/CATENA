import json
import threading
from dataclasses import replace

import pytest

from catena_engine.contracts import DSH_PROMPT, SCHEMA, Budget, Candidate, Context, OptimizationError, Trial
from catena_engine.improvement import Experiment, candidate, parse

ATIF = json.dumps(
    {
        "schema_version": "ATIF-v1.6",
        "agent": {"name": "fixture", "version": "1"},
        "steps": [{"step_id": 1, "source": "agent", "message": "inspected amounts"}],
    }
)


class Evaluator:
    def __init__(self, *args):
        self.seen = []

    def preflight(self):
        pass

    def task_prompt(self, case_id):
        return "Inspect the signed amounts."

    def probe(self, case_id, harness, timeout, cancelled=None):
        self.seen.append((case_id, harness.id))
        return Trial(
            str(len(self.seen)),
            case_id,
            harness.id,
            ATIF,
            "final reply",
            True,
            {"HIDDEN_VERIFIER_SENTINEL": 1},
            20,
            3,
            deliverables={"/workspace/result.json": "2"},
        )


class Runtime:
    def __init__(self, *args):
        self.prompts = []

    def preflight(self):
        pass

    def run(self, prompt, timeout, tool, output, cancelled, *, mode):
        self.prompts.append(prompt)
        assert tool is None and mode == "dsh-optimize"
        assert "HIDDEN_VERIFIER_SENTINEL" not in prompt and "heldout" not in prompt
        return {"value": {"text": "Hypothesis: format error. Evidence: trace-one.",
                          "personaPrefix": "Return the raw value."},
                "input_tokens": 10, "output_tokens": 2}


def context():
    return Context(
        "request",
        "training",
        Candidate({DSH_PROMPT: '{"personaPrefix":"Follow the task."}'}),
        "Observed missing search tool.",
        ("trace-one",),
    )


def payload():
    return {
        "schema": SCHEMA,
        "request_id": "request",
        "case_id": "training",
        "baseline": {DSH_PROMPT: '{"personaPrefix":"Follow the task."}'},
        "model": {
            "provider": "openai",
            "base_url": "https://example.test/v1",
            "model": "fixture",
            "api_key": "DO_NOT_PERSIST",
        },
    }


def test_dsh_proposal_uses_one_candidate_for_probe_and_comparison(tmp_path):
    baseline = Candidate({DSH_PROMPT: '{"personaPrefix":"Return the input."}'})
    ctx = replace(context(), baseline=baseline)
    evaluator = Evaluator()

    class DSHRuntime:
        def run(self, prompt, timeout, tool, output, cancelled, *, mode):
            assert tool is None
            assert mode == "dsh-optimize"
            return {"value": {"text": "Format error", "personaPrefix": "Return the raw value."},
                    "input_tokens": 10, "output_tokens": 2}

    result = Experiment(ctx, DSHRuntime(), evaluator, Budget(trials=6), 4, tmp_path).run(["heldout"])
    candidate_id = result["candidates"][0]["id"]
    assert evaluator.seen == [
        ("training", baseline.id), ("training", candidate_id),
        ("training", baseline.id), ("training", candidate_id),
        ("heldout", baseline.id), ("heldout", candidate_id),
    ]


def test_workflow_freezes_candidate_then_compares_and_keeps_grades_out(tmp_path):
    ctx, runtime, evaluator = context(), Runtime(), Evaluator()
    experiment = Experiment(ctx, runtime, evaluator, Budget(trials=6), 4, tmp_path)
    result = experiment.run(["heldout"])
    assert [t["phase"] for t in result["trials"]] == ["probe"] * 2 + ["validation"] * 4
    assert [t[0] for t in evaluator.seen] == ["training"] * 4 + ["heldout"] * 2
    frozen = json.loads((tmp_path / "candidate.json").read_text())
    assert frozen == result["candidates"][0]
    assert all(pair["candidate"]["candidate_id"] == frozen["id"] for pair in result["compare"])
    assert frozen["parents"] == [ctx.baseline.id]
    assert result["usage"]["agent_turns"] == 1 and result["usage"]["attempted_trials"] == 6
    assert "HIDDEN_VERIFIER_SENTINEL" not in runtime.prompts[0]
    assert "trajectory" not in result["trials"][0] and result["trials"][0]["deliverable_sha256"]
    assert result["decision"] == "review_required"


@pytest.mark.parametrize(
    "path", ["../secret", "/AGENTS.md", "scripts/a.py", ".codex/hooks.json", ".agents/skills/../../x/SKILL.md"]
)
def test_candidate_cannot_expand_edit_surface(path):
    with pytest.raises(OptimizationError):
        Candidate({"AGENTS.md": "Task", path: "malicious"})


def test_duplicate_files_and_mutable_candidate_rejected():
    ctx = context()
    with pytest.raises(OptimizationError):
        candidate({"text": "x", "files": [{"path": "AGENTS.md", "content": "x"}] * 2}, ctx.baseline)
    with pytest.raises(TypeError):
        ctx.baseline.files["AGENTS.md"] = "changed"


def test_internal_analysis_skill_cannot_cross_into_target_harness():
    from catena_engine.workflow_profiles import SKILL

    for path, content in [
        (".agents/skills/harness-improvement/SKILL.md", "host analysis instructions"),
        (".agents/skills/copied-analysis/SKILL.md", SKILL.read_text()),
    ]:
        with pytest.raises(OptimizationError, match="internal analysis Skill"):
            candidate({"text": "proposal", "files": [{"path": path, "content": content}]}, context().baseline)


@pytest.mark.parametrize(
    "patch",
    [
        {"schema": "catena.rsi_request.v2"},
        {"harness2": {}},
        {"algorithms": []},
        {"composition": "parallel"},
        {"case_id": "../outside"},
        {"budget": {"model_calls": 1}},
        {"budget": {"agent_turns": True}},
        {"budget": {"agent_turns": 5}},
        {"strategy": "unknown-algorithm"},
        {"strategy_guidance": "x" * 5000},
        {"validation_case_ids": ["training"]},
        {"validation_case_ids": ["heldout", "heldout"]},
    ],
)
def test_request_rejects_retired_options_and_unsafe_limits(patch):
    with pytest.raises(OptimizationError):
        parse({**payload(), **patch})


def test_probe_failure_cannot_publish_candidate(tmp_path):
    class Bad(Evaluator):
        def probe(self, *args):
            return replace(super().probe(*args), valid=False)

    failed = Experiment(context(), Runtime(), Bad(), Budget(), 2, tmp_path)
    with pytest.raises(OptimizationError):
        failed.run([])
    assert not (tmp_path / "candidate.json").exists()


def test_cancellation_waits_for_harbor_cleanup(tmp_path):
    entered, cleaned = threading.Event(), threading.Event()

    class Slow(Evaluator):
        def probe(self, case, harness, timeout, cancelled):
            entered.set()
            assert cancelled.wait(3)
            cleaned.set()
            raise OptimizationError("cancelled")

    experiment = Experiment(context(), Runtime(), Slow(), Budget(), 2, tmp_path)
    thread = threading.Thread(target=lambda: pytest.raises(OptimizationError, experiment.run, []))
    thread.start()
    assert entered.wait(2)
    experiment.cancelled.set()
    thread.join(3)
    assert cleaned.is_set() and not thread.is_alive()


def test_private_api_runs_new_workflow_and_persists_only_safe_report(monkeypatch, tmp_path):
    from test_server import call

    from catena_engine import improvement
    from catena_engine.evaluation.harbor import task_digest
    from catena_engine.server import create_server

    monkeypatch.setattr(improvement, "WorkflowHarness", Runtime)
    monkeypatch.setattr(improvement, "HarborEvaluator", Evaluator)
    task = tmp_path / "task"
    task.mkdir()
    (task / "task.toml").write_text('schema_version = "1.4"\nartifacts = ["/workspace/result.json"]\n')
    (task / "instruction.md").write_text("Inspect the amounts.")
    heldout = tmp_path / "heldout"
    heldout.mkdir()
    (heldout / "task.toml").write_text((task / "task.toml").read_text())
    (heldout / "instruction.md").write_text("Inspect held-out amounts.")
    manifest = tmp_path / "cases.json"
    manifest.write_text(
        json.dumps({
            "training": {"path": str(task), "sha256": task_digest(task), "confirmed_by": "protocol-fixture"},
            "heldout": {"path": str(heldout), "sha256": task_digest(heldout), "confirmed_by": "protocol-fixture"},
        })
    )
    monkeypatch.setenv("OPENFLYWHEEL_CASES_MANIFEST", str(manifest))
    monkeypatch.setenv("OPENFLYWHEEL_RUNS_ROOT", str(tmp_path / "runs"))
    server = create_server("127.0.0.1:0", token="private", receipt_root=tmp_path / "receipts")
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        base = f"http://127.0.0.1:{server.server_port}"
        request = {**payload(), "dataset_id": "frozen", "validation_case_ids": ["heldout"],
                   "case_hashes": {"training": task_digest(task), "heldout": task_digest(heldout)},
                   "budget": {"trials": 6}}
        status, receipt = call(base + "/v3/improve", request, "private")
        assert status == 200 and receipt["state"] == "completed"
        result = receipt["output"]
        assert result["status"] == "completed" and result["usage"]["attempted_trials"] == 6
        report = tmp_path / "runs" / result["experiment_id"] / "result.json"
        assert json.loads(report.read_text()) == result and report.stat().st_mode & 0o777 == 0o600
        assert "DO_NOT_PERSIST" not in report.read_text()
        assert call(base + "/v2/rsi", payload(), "private")[0] == 404
        assert call(base + "/v2/rsi/adapters", token="private")[0] == 404
    finally:
        server.shutdown()
        server.server_close()


def test_dsh_candidate_inherits_prompt_and_adds_validated_skill():
    ctx = context()
    path = ".agents/skills/format-output/SKILL.md"
    improved = candidate({"text": "A reusable output rule.", "files": [
        {"path": path, "content": "---\nname: format-output\ndescription: Format values.\n---\nReturn the raw value."},
    ]}, ctx.baseline)
    assert improved.files[DSH_PROMPT] == ctx.baseline.files[DSH_PROMPT]
    assert path in improved.files


def test_reflexion_multi_round_feeds_sanitized_train_diff_without_leakage(tmp_path):
    ctx = context()
    evaluator = Evaluator()

    class MultiRoundRuntime:
        def __init__(self):
            self.prompts = []

        def run(self, prompt, timeout, tool, output, cancelled, *, mode):
            self.prompts.append(prompt)
            assert "HIDDEN_VERIFIER_SENTINEL" not in prompt and "heldout" not in prompt
            turn = len(self.prompts)
            if turn == 1:
                assert "prior_train_probe_observations" not in prompt
                assert "Focus on tool fallback." in prompt
                return {
                    "value": {"text": "Round 1 hypothesis", "personaPrefix": "Check rg first."},
                    "input_tokens": 12,
                    "output_tokens": 4,
                }
            assert "prior_train_probe_observations" in prompt
            assert "Round 1 hypothesis" in prompt
            return {
                "value": {"text": "Round 2 refined rule", "personaPrefix": "Fall back from rg to grep -rn immediately."},
                "input_tokens": 15,
                "output_tokens": 5,
            }

    from catena_engine.strategies import StrategyConfig

    runtime = MultiRoundRuntime()
    strategy = StrategyConfig(name="reflexion-multi-round", guidance="Focus on tool fallback.")
    result = Experiment(ctx, runtime, evaluator, Budget(agent_turns=2, trials=7), 4, tmp_path, strategy=strategy).run(["heldout"])
    assert result["usage"]["agent_turns"] == 2
    assert result["usage"]["input_tokens"] == 27 and result["usage"]["output_tokens"] == 9
    assert len(result["archive"]) == 2
    assert result["archive"][1]["parent_id"] == result["archive"][0]["candidate_id"]
    assert result["candidates"][0]["id"] == result["archive"][1]["candidate_id"]
    assert result["usage"]["attempted_trials"] == 7


def test_gepa_pareto_selects_frontier_candidate_and_records_lineage(tmp_path):
    ctx = context()

    class CostedEvaluator(Evaluator):
        def __init__(self):
            super().__init__()
            self.costs = [(100, 20, 4.0), (400, 80, 5.0), (150, 30, 2.0)]

        def probe(self, case_id, harness, timeout, cancelled=None):
            idx = len(self.seen)
            in_tok, out_tok, sec = self.costs[idx] if idx < len(self.costs) else (150, 30, 2.0)
            self.seen.append((case_id, harness.id))
            return Trial(
                str(len(self.seen)),
                case_id,
                harness.id,
                ATIF,
                "final reply",
                True,
                {"HIDDEN_VERIFIER_SENTINEL": 1},
                in_tok,
                out_tok,
                seconds=sec,
                deliverables={"/workspace/result.json": "2"},
            )

    class GepaRuntime:
        def __init__(self):
            self.prompts = []

        def run(self, prompt, timeout, tool, output, cancelled, *, mode):
            self.prompts.append(prompt)
            assert "HIDDEN_VERIFIER_SENTINEL" not in prompt and "heldout" not in prompt
            turn = len(self.prompts)
            if turn == 1:
                return {"value": {"text": "Verbose candidate", "personaPrefix": "Verbose instruction."}, "input_tokens": 10, "output_tokens": 2}
            assert "pareto_archive" in prompt
            return {"value": {"text": "Concise Pareto winner", "personaPrefix": "Concise instruction."}, "input_tokens": 10, "output_tokens": 2}

    from catena_engine.strategies import StrategyConfig

    evaluator = CostedEvaluator()
    strategy = StrategyConfig(name="gepa-pareto")
    result = Experiment(ctx, GepaRuntime(), evaluator, Budget(agent_turns=2, trials=7), 4, tmp_path, strategy=strategy).run(["heldout"])
    assert len(result["archive"]) == 2
    # Round 2 (180 tok, 2.0s) strictly dominates Round 1 (480 tok, 5.0s) on the Pareto frontier.
    assert result["pareto_frontier"] == [result["archive"][1]["candidate_id"]]
    assert result["candidates"][0]["id"] == result["archive"][1]["candidate_id"]
    assert result["archive"][1]["parent_id"] == result["archive"][0]["candidate_id"]


def test_gepa_pareto_prefers_higher_quality_over_fast_failing_candidate(tmp_path):
    ctx = context()

    class QualityVsFastFailEvaluator(Evaluator):
        def __init__(self):
            super().__init__()
            # 0: baseline probe, 1: round-1 passing candidate (480 tok, 5.0s), 2: round-2 fast-failing candidate (40 tok, 0.4s)
            self.runs = [
                (100, 20, 4.0, 0.0),
                (400, 80, 5.0, 1.0),
                (30, 10, 0.4, 0.0),
            ]

        def probe(self, case_id, harness, timeout, cancelled=None):
            idx = len(self.seen)
            in_tok, out_tok, sec, score = self.runs[idx] if idx < len(self.runs) else (100, 20, 1.0, 1.0)
            self.seen.append((case_id, harness.id))
            return Trial(
                str(len(self.seen)),
                case_id,
                harness.id,
                ATIF,
                "final reply",
                True,
                {"HIDDEN_VERIFIER_SENTINEL": score},
                in_tok,
                out_tok,
                seconds=sec,
                deliverables={"/workspace/result.json": "2"},
            )

    class GepaQualityRuntime:
        def __init__(self):
            self.prompts = []

        def run(self, prompt, timeout, tool, output, cancelled, *, mode):
            self.prompts.append(prompt)
            assert "HIDDEN_VERIFIER_SENTINEL" not in prompt
            assert "probe_quality_score" not in prompt
            assert "heldout" not in prompt
            turn = len(self.prompts)
            if turn == 1:
                return {"value": {"text": "Thorough passing fix", "personaPrefix": "Run thorough checks."}, "input_tokens": 10, "output_tokens": 2}
            return {"value": {"text": "Fast failing shortcut", "personaPrefix": "Reply immediately."}, "input_tokens": 10, "output_tokens": 2}

    from catena_engine.strategies import StrategyConfig

    evaluator = QualityVsFastFailEvaluator()
    strategy = StrategyConfig(name="gepa-pareto")
    result = Experiment(ctx, GepaQualityRuntime(), evaluator, Budget(agent_turns=2, trials=7), 4, tmp_path, strategy=strategy).run(["heldout"])
    assert len(result["archive"]) == 2
    assert result["candidates"][0]["id"] == result["archive"][0]["candidate_id"]
    assert result["archive"][0]["probe_quality_score"] == 1.0
    assert result["archive"][1]["probe_quality_score"] == 0.0
