from __future__ import annotations

import json

from catena_tap.exporter import trace_to_otlp


def _minimal_graph_and_trace():
    trace = {
        "turn_id": "turn-1",
        "trace_id": "11111111111111111111111111111111",
        "state": "ok",
        "nodes": [
            {
                "key": "root",
                "name": "agent.turn",
                "kind": "turn",
                "state": "ok",
                "start_time_unix_nano": "1700000000000000000",
                "end_time_unix_nano": "1700000001000000000",
                "source_event_ids": ["ev-1"],
            }
        ],
    }
    graph = {
        "schema_version": "catena.canonical.v1",
        "runtime": "claude-code",
        "session_id": "sess-1",
        "traces": [trace],
    }
    return graph, trace


def _resource_attr_map(payload):
    attrs = payload["resourceSpans"][0]["resource"]["attributes"]
    return {item["key"]: next(iter(item["value"].values())) for item in attrs}


def test_config_version_from_env(monkeypatch, tmp_path):
    monkeypatch.chdir(tmp_path)
    monkeypatch.setenv("OPENFLYWHEEL_CONFIG_VERSION", "cand-v2")
    monkeypatch.setenv("OPENFLYWHEEL_CONFIG_SHA256", "abc123def456")

    graph, trace = _minimal_graph_and_trace()
    attrs = _resource_attr_map(trace_to_otlp(graph, trace))

    assert attrs["openflywheel.config.version"] == "cand-v2"
    assert attrs["openflywheel.config.sha256"] == "abc123def456"


def test_config_version_walks_parents_for_active_version_file(monkeypatch, tmp_path):
    monkeypatch.delenv("OPENFLYWHEEL_CONFIG_VERSION", raising=False)
    monkeypatch.delenv("OPENFLYWHEEL_CONFIG_SHA256", raising=False)

    meta_dir = tmp_path / ".openflywheel"
    meta_dir.mkdir()
    (meta_dir / "active-version.json").write_text(
        json.dumps({"version_id": "ver-007", "content_sha256": "sha-999"}),
        encoding="utf-8",
    )
    nested = tmp_path / "packages" / "app"
    nested.mkdir(parents=True)
    monkeypatch.chdir(nested)

    graph, trace = _minimal_graph_and_trace()
    attrs = _resource_attr_map(trace_to_otlp(graph, trace))

    assert attrs["openflywheel.config.version"] == "ver-007"
    assert attrs["openflywheel.config.sha256"] == "sha-999"


def test_config_version_env_overrides_file_and_corrupt_file_fails_open(monkeypatch, tmp_path):
    monkeypatch.delenv("OPENFLYWHEEL_CONFIG_VERSION", raising=False)
    monkeypatch.delenv("OPENFLYWHEEL_CONFIG_SHA256", raising=False)

    meta_dir = tmp_path / ".openflywheel"
    meta_dir.mkdir()
    (meta_dir / "active-version.json").write_text("{not-valid-json", encoding="utf-8")
    monkeypatch.chdir(tmp_path)

    graph, trace = _minimal_graph_and_trace()
    attrs = _resource_attr_map(trace_to_otlp(graph, trace))
    assert "openflywheel.config.version" not in attrs
    assert "openflywheel.config.sha256" not in attrs

    monkeypatch.setenv("OPENFLYWHEEL_CONFIG_VERSION", "env-ver")
    attrs = _resource_attr_map(trace_to_otlp(graph, trace))
    assert attrs["openflywheel.config.version"] == "env-ver"
    assert "openflywheel.config.sha256" not in attrs
