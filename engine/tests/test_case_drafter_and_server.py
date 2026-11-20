import json
import threading

import pytest
from test_server import call

from catena_engine.case_drafter import CaseConflictError, draft_case_from_signal, register_confirmed_cases
from catena_engine.contracts import OptimizationError
from catena_engine.evaluation.harbor import task_digest
from catena_engine.server import create_server


def _sample_signal():
    return {
        "id": "sig-deadbeef",
        "fingerprint": "tool_error:exec:127",
        "category": "tool_error",
        "title": "Missing rg command with token sk-supersecret1234567890",
        "signature": "exec exit_code=127 rg not found",
        "tool_name": "rg",
        "exit_code": "127",
        "latest_trace_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        "sample_span_id": "1234567890abcdef",
        "trace_ids": ["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"],
        "sample_error": "Authorization: Bearer my-secret-jwt-token-value; trace aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa failed",
        "recommended_objective": "Fall back from rg to grep -rn when rg is unavailable.",
    }


@pytest.mark.parametrize("harness", ["codex", "claude-code", "dsh"])
def test_draft_case_from_signal_sanitizes_and_creates_distinct_train_validation(harness):
    drafted = draft_case_from_signal(_sample_signal(), harness)
    assert set(drafted) == {"train", "validation"}
    train, val = drafted["train"], drafted["validation"]

    assert train["harness"] == harness and val["harness"] == harness
    assert train["role"] == "train" and val["role"] == "validation"
    assert train["case_id"].endswith("-train") and val["case_id"].endswith("-validation")
    assert train["source_signal_id"] == "sig-deadbeef"
    assert train["instruction_md"] != val["instruction_md"]
    assert train["dockerfile"] != val["dockerfile"]
    assert train["test_sh"] != val["test_sh"]
    assert "/tmp/openflywheel-answer.txt" in train["task_toml"]
    assert "/logs/verifier/reward.txt" in train["test_sh"]
    assert train["verifier_summary"]

    combined = json.dumps(drafted)
    assert "sk-supersecret1234567890" not in combined
    assert "my-secret-jwt-token-value" not in combined
    assert "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" not in combined
    assert "1234567890abcdef" not in combined
    for forbidden_net in ("curl ", "wget ", "http://", "https://"):
        assert forbidden_net not in train["test_sh"]
        assert forbidden_net not in val["test_sh"]


def test_register_confirmed_cases_materializes_and_tracks_regression_suite(tmp_path):
    manifest_path = tmp_path / "cases.json"
    first = draft_case_from_signal(_sample_signal(), "codex")
    res1 = register_confirmed_cases([first["train"], first["validation"]], "owner-alice", str(manifest_path))
    assert len(res1["cases"]) == 2
    assert res1["regression_case_ids"] == []
    assert res1["cases"][0]["sha256"] != res1["cases"][1]["sha256"]

    # Idempotent re-register with identical content succeeds.
    res_idem = register_confirmed_cases([first["train"]], "owner-alice", str(manifest_path))
    assert res_idem["cases"][0]["id"] == first["train"]["case_id"]
    assert res_idem["regression_case_ids"] == [first["validation"]["case_id"]]

    # Conflicting content raises CaseConflictError.
    mutated = {**first["train"], "instruction_md": first["train"]["instruction_md"] + "\nExtra line.\n"}
    with pytest.raises(CaseConflictError):
        register_confirmed_cases([mutated], "owner-alice", str(manifest_path))

    # Empty confirmed_by rejected.
    with pytest.raises(OptimizationError):
        register_confirmed_cases([first["train"]], "   ", str(manifest_path))

    # Second codex signal sees prior codex cases as regression_case_ids, not claude-code cases.
    claude_draft = draft_case_from_signal({**_sample_signal(), "id": "sig-claude01", "fingerprint": "claude-fp"}, "claude-code")
    register_confirmed_cases([claude_draft["train"]], "owner-alice", str(manifest_path))

    second = draft_case_from_signal({**_sample_signal(), "id": "sig-codex02", "fingerprint": "codex-fp-2"}, "codex")
    res2 = register_confirmed_cases([second["train"], second["validation"]], "owner-alice", str(manifest_path))
    assert set(res2["regression_case_ids"]) == {first["train"]["case_id"], first["validation"]["case_id"]}

    # Verify disk layout and task_digest.
    train_dir = tmp_path / "cases" / first["train"]["case_id"]
    assert (train_dir / "instruction.md").is_file()
    assert (train_dir / "task.toml").is_file()
    assert (train_dir / "environment" / "Dockerfile").is_file()
    assert (train_dir / "tests" / "test.sh").is_file()
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    assert manifest[first["train"]["case_id"]]["sha256"] == task_digest(train_dir)


def test_server_case_draft_register_and_enriched_get_endpoints(monkeypatch, tmp_path):
    manifest_path = tmp_path / "cases.json"
    manifest_path.write_text(json.dumps({"legacy-case": {"path": "/tmp/legacy", "sha256": "0" * 64}}), encoding="utf-8")
    monkeypatch.setenv("OPENFLYWHEEL_CASES_MANIFEST", str(manifest_path))

    server = create_server("127.0.0.1:0", token="secret", receipt_root=tmp_path / "receipts")
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        base = f"http://127.0.0.1:{server.server_port}"

        status, drafted = call(base + "/v2/cases/draft", {"signal": _sample_signal(), "harness": "codex"}, "secret")
        assert status == 200 and "train" in drafted and "validation" in drafted

        bad_status, _ = call(base + "/v2/cases/draft", {"signal": _sample_signal(), "harness": "invalid"}, "secret")
        assert bad_status == 400

        empty_conf, _ = call(base + "/v2/cases/register", {"cases": [drafted["train"]], "confirmed_by": ""}, "secret")
        assert empty_conf == 400

        reg_status, reg_body = call(
            base + "/v2/cases/register",
            {"cases": [drafted["train"], drafted["validation"]], "confirmed_by": "owner-bob"},
            "secret",
        )
        assert reg_status == 200
        assert len(reg_body["cases"]) == 2
        assert reg_body["regression_case_ids"] == []

        conflict_status, _ = call(
            base + "/v2/cases/register",
            {"cases": [{**drafted["train"], "instruction_md": "changed"}], "confirmed_by": "owner-bob"},
            "secret",
        )
        assert conflict_status == 409

        list_status, list_body = call(base + "/v2/cases", token="secret")
        assert list_status == 200
        by_id = {c["id"]: c for c in list_body["cases"]}
        assert by_id["legacy-case"] == {
            "id": "legacy-case",
            "harness": None,
            "role": None,
            "source_signal_id": None,
            "regression_suite": None,
            "title": None,
        }
        train_id = drafted["train"]["case_id"]
        assert by_id[train_id]["harness"] == "codex"
        assert by_id[train_id]["role"] == "train"
        other_status, other_body = call(base + "/v2/cases", token="secret", owner="other-owner")
        assert other_status == 200 and train_id not in {c["id"] for c in other_body["cases"]}
        assert call(base + "/v2/cases/" + train_id, token="secret", owner="other-owner")[0] == 404
        assert by_id[train_id]["regression_suite"] is True
        assert by_id[train_id]["source_signal_id"] == "sig-deadbeef"

        get_status, get_body = call(base + f"/v2/cases/{train_id}", token="secret")
        assert get_status == 200
        assert get_body["harness"] == "codex"
        assert get_body["sha256"] == reg_body["cases"][0]["sha256"]
        assert "Repro Task (Train)" in get_body["instruction"]
    finally:
        server.shutdown()
        server.server_close()


def test_drafting_rejects_unsupported_failure_instead_of_fabricating_reproduction():
    with pytest.raises(OptimizationError, match="register a reviewed Harbor Case"):
        draft_case_from_signal({"id": "sig-other", "title": "Database query failed"}, "codex")
    for harness, cli in [("codex", "@openai/codex@0.160.0"), ("claude-code", "@anthropic-ai/claude-code@2.1.329")]:
        draft = draft_case_from_signal(_sample_signal(), harness)["train"]
        assert cli in draft["dockerfile"]
        assert "-name rg -delete" in draft["dockerfile"]
        assert "! command -v rg" in draft["dockerfile"]
        assert "! -s /tmp/openflywheel-commands.jsonl" in draft["test_sh"]


def test_confirmed_cases_do_not_leak_between_owners(tmp_path):
    manifest_path = tmp_path / 'cases.json'
    alice = draft_case_from_signal(_sample_signal(), 'codex')
    register_confirmed_cases(list(alice.values()), 'alice', str(manifest_path), owner='alice')
    bob = draft_case_from_signal({**_sample_signal(), 'id': 'sig-bob'}, 'codex')
    result = register_confirmed_cases(list(bob.values()), 'bob', str(manifest_path), owner='bob')
    assert result['regression_case_ids'] == []
    with pytest.raises(CaseConflictError):
        register_confirmed_cases(list(alice.values()), 'bob', str(manifest_path), owner='bob')


def test_generated_verifier_rejects_unknown_and_failed_command_outcomes(tmp_path):
    import re
    import subprocess
    draft = draft_case_from_signal(_sample_signal(), 'codex')['train']
    token = re.search(r'expected_token=(\w+)', draft['dockerfile'])[1]
    (tmp_path/'answer').write_text(token)
    script = draft['test_sh'].replace('/tmp/openflywheel-answer.txt', str(tmp_path/'answer')).replace('/tmp/openflywheel-commands.jsonl', str(tmp_path/'commands')).replace('/logs/verifier', str(tmp_path/'verifier'))
    for code, expected in [(None, '0'), (127, '0'), (0, '1')]:
        (tmp_path/'commands').write_text(json.dumps({'command':'grep token file','exit_code':code})+'\n')
        subprocess.run(['/bin/sh'], input=script, text=True, check=True)
        assert (tmp_path/'verifier/reward.txt').read_text().strip() == expected
