"""Opt-in cross-process protocol fixture, never a real model/provider benchmark."""

import os

from catena_engine.server import create_server


def rsi(payload, event):
    if payload.get("schema") == "catena.analysis_request.v2":
        return {"schema":"catena.analysis_result.v1","status":"completed","summary":"Protocol fixture only","problems":[]}
    return {
        "status": "completed",
        "candidates": [{"id": "fixture-candidate", "files": {"dsh-system-prompt.json": '{"personaPrefix":"Inspect evidence before acting."}'}}],
        "trials": [{"phase": "validation", "fixture": True, "valid": False, "error": "No real verifier executed"}],
        "validation_case_ids": [],
    }


if __name__ == "__main__":
    server = create_server("127.0.0.1:0", "fixture-private", rsi, os.environ["OPENFLYWHEEL_ENGINE_EXECUTIONS_ROOT"])
    print(f"http://127.0.0.1:{server.server_port}", flush=True)
    server.serve_forever()
