#!/usr/bin/env python3
"""Run the real Trace -> investigation -> Harbor -> review/export -> Trace association API path."""

import base64
import json
import os
import time
import uuid
import urllib.request
import urllib.error
from pathlib import Path


def main():
    base = os.environ.get("OPENFLYWHEEL_TEST_BASE_URL", "http://127.0.0.1:18795")
    trace = os.environ["OPENFLYWHEEL_TEST_TRACE_ID"]
    followup = os.environ.get("OPENFLYWHEEL_TEST_FOLLOWUP_TRACE_ID")
    output = Path(os.environ.get("OPENFLYWHEEL_TEST_RESULT", "/tmp/openflywheel-flywheel-result.json"))

    def call(path, body=None, headers=None):
        request = urllib.request.Request(
            base + path,
            json.dumps(body).encode() if body is not None else None,
            headers={"Content-Type": "application/json", "Idempotency-Key": uuid.uuid4().hex, **(headers or {})},
        )
        with urllib.request.urlopen(request, timeout=40) as response:
            return json.load(response)

    existing = os.environ.get("OPENFLYWHEEL_TEST_FLYWHEEL_ID")
    run = {"id": existing} if existing else call("/v1/flywheels", {
        "trace_id": trace,
        "objective": "Inspect the format error using get_trace. Cite inspected span IDs and separate uncertainty.",
        "train_case_id": "train", "validation_case_id": "validation",
        "train_expected": "Return the raw value without brackets or surrounding prose.",
        "validation_expected": "Return the raw value without brackets or surrounding prose.",
        "baseline": {"dsh-system-prompt.json": '{"personaPrefix":"Echo the whole input including punctuation."}'},
    })
    print("flywheel", run["id"], flush=True)
    for _ in range(900):
        run = call("/v1/flywheels/" + run["id"])
        if run["state"] == "failed":
            raise RuntimeError(run)
        if run["state"] == "awaiting_review":
            break
        time.sleep(1)
    else:
        raise TimeoutError(run)
    job = call("/v1/analysis-jobs/" + run["improvement_job_id"])
    assert job["state"] == "completed"
    for pair in job["checkpoint"]["compare"]:
        assert pair["baseline"]["valid"] and pair["candidate"]["valid"]
    artifact = next(artifact for artifact in job["artifacts"] if artifact["type"] == "improvement_candidate")
    # This script is an operator-invoked acceptance test. It explicitly supplies its review action.
    if not any(review["artifact_id"] == artifact["id"] and review["decision"] == "adopt"
               for review in job.get("reviews", [])):
        call("/v1/analysis-jobs/" + job["job_id"] + "/reviews", {
            "artifact_id": artifact["id"], "decision": "adopt", "reason": "Local integration acceptance",
        })
    exported = call("/v1/analysis-jobs/" + job["job_id"] + "/deliveries", {
        "artifact_id": artifact["id"], "version": "candidate",
    })
    if followup is None:
        source = call("/v1/traces/" + trace)
        agent = call("/v1/agents/" + source["summary"]["agent_id"])
        credential = call("/v1/me/api-tokens/" + agent["credential"]["id"] + "/reveal", {})["token"]
        followup = uuid.uuid4().hex
        now = time.time_ns()
        candidate = job["checkpoint"]["compare"][-1]["candidate"]
        def attribute(key, value):
            return {"key": key, "value": {"stringValue": str(value)}}
        acknowledgement = call("/v1/otlp/v1/traces", {"resourceSpans": [{
            "resource": {"attributes": [attribute("service.name", "openflywheel-harbor-followup"),
                                        attribute("agent.runtime", "dsh")]},
            "scopeSpans": [{"scope": {"name": "openflywheel.integration"}, "spans": [{
                "traceId": base64.b64encode(bytes.fromhex(followup)).decode(),
                "spanId": base64.b64encode(uuid.uuid4().bytes[:8]).decode(),
                "name": "Harbor candidate validation observation",
                "startTimeUnixNano": str(now), "endTimeUnixNano": str(now + 1000000),
                "status": {"code": 1},
                "attributes": [attribute("openflywheel.version_id", exported["delivery"]["version_id"]),
                               attribute("harbor.trial_id", candidate["id"]),
                               attribute("harbor.rewards", json.dumps(candidate["rewards"]))],
            }]}],
        }]}, {"Authorization": "Bearer " + credential})
        assert not acknowledgement.get("partialSuccess", {}).get("rejectedSpans"), acknowledgement
        print("follow-up trace", followup, flush=True)
        for _ in range(60):
            try:
                call("/v1/traces/" + followup)
                break
            except urllib.error.HTTPError as error:
                if error.code != 404:
                    raise
                time.sleep(1)
        else:
            raise TimeoutError("Follow-up Trace did not reach ClickHouse")
    linked = call("/v1/flywheels/" + run["id"] + "/traces", {
        "trace_id": followup, "version_id": exported["delivery"]["version_id"],
    })
    output.write_text(json.dumps({"workflow": run, "experiment": job, "delivery": exported, "trace": linked}, indent=2))
    print(json.dumps({"state": run["state"], "compare": [
        {"case_id": pair["case_id"], "baseline": pair["baseline"]["rewards"], "candidate": pair["candidate"]["rewards"]}
        for pair in job["checkpoint"]["compare"]
    ]}), flush=True)


if __name__ == "__main__":
    main()
