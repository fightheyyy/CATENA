"""Private pipeline transport. Identity is supplied only by authenticated Go."""

from __future__ import annotations

import hmac
import json
import os
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from .case_drafter import CaseConflictError, draft_case_from_signal, register_confirmed_cases
from .contracts import OptimizationError, safe_id
from .executions import Executions
from .workflow_harness import dispatch_tool, execution

MAX_BODY_BYTES = 2 * 1024 * 1024


def create_server(address, token="", improvement_handler=None, receipt_root=None):
    host, _, port = address.rpartition(":")
    concurrency = int(os.environ.get("OPENFLYWHEEL_ENGINE_CONCURRENCY", "4"))
    if not 1 <= concurrency <= 32:
        raise ValueError("Engine concurrency must be between 1 and 32")
    slots = threading.BoundedSemaphore(concurrency)
    executions = Executions(receipt_root or os.environ.get("OPENFLYWHEEL_ENGINE_EXECUTIONS_ROOT", ".local/executions"))

    class Handler(BaseHTTPRequestHandler):
        def _json(self, status, body):
            data = json.dumps(body, ensure_ascii=False).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(data)

        def _authorized(self):
            supplied = self.headers.get("Authorization", "")
            if not token or not hmac.compare_digest(supplied.encode(), ("Bearer " + token).encode()):
                self._json(401, {"error": "private service authentication required"})
                return False
            return True

        def _owner(self):
            owner = self.headers.get("X-OpenFlywheel-Owner", "")
            if not owner or len(owner) > 128:
                raise OptimizationError("authenticated owner context is required")
            return owner

        def do_GET(self):
            if self.path in ("/healthz", "/readyz"):
                self._json(200, {"status": "ready", "service": "catena-engine"})
                return
            if not self._authorized():
                return
            try:
                if self.path == "/v2/manifest":
                    self._json(
                        200,
                        {"schema": "catena.engine_manifest.v2", "status": "ready", "pipelines": ["analyze", "improve"]},
                    )
                elif self.path == "/v2/cases":
                    path = os.environ.get("OPENFLYWHEEL_CASES_MANIFEST")
                    cases = json.loads(Path(path).read_text(encoding="utf-8")) if path and Path(path).exists() else {}
                    self._json(
                        200,
                        {
                            "cases": [
                                {
                                    "id": key,
                                    "harness": val.get("harness") if isinstance(val, dict) else None,
                                    "role": val.get("role") if isinstance(val, dict) else None,
                                    "source_signal_id": val.get("source_signal_id") if isinstance(val, dict) else None,
                                    "regression_suite": val.get("regression_suite") if isinstance(val, dict) else None,
                                    "title": val.get("title") if isinstance(val, dict) else None,
                                }
                                for key, val in cases.items()
                                if isinstance(val, dict) and val.get("owner") in (None, self._owner())
                            ]
                        },
                    )
                elif self.path.startswith("/v2/cases/"):
                    from .evaluation.harbor import HarborCase

                    case_id = safe_id(self.path.rsplit("/", 1)[1])
                    manifest = os.environ.get("OPENFLYWHEEL_CASES_MANIFEST")
                    value = json.loads(Path(manifest).read_text()).get(case_id) if manifest and Path(manifest).exists() else None
                    if not value or value.get("owner") not in (None, self._owner()) or not str(value.get("confirmed_by", "")).strip():
                        self._json(404, {"error": "Case is not registered and confirmed"})
                        return
                    task = HarborCase.load(value["path"], value["sha256"], value.get("artifacts", []))
                    self._json(
                        200,
                        {
                            "instruction": (task.path / "instruction.md").read_text(),
                            "sha256": task.sha256,
                            "harness": value.get("harness"),
                        },
                    )
                elif self.path.startswith("/v2/executions/"):
                    status, result = executions.lookup(self._owner(), self.path.rsplit("/", 1)[1])
                    self._json(status, result)
                else:
                    self._json(404, {"error": "endpoint retired or unknown"})
            except (OptimizationError, ValueError):
                self._json(400, {"error": "invalid private request"})
            except Exception:
                self._json(503, {"error": "pipeline configuration unavailable"})

        def do_DELETE(self):
            if not self._authorized():
                return
            try:
                if self.path.startswith("/v2/executions/"):
                    status, result = executions.cancel(self._owner(), self.path.rsplit("/", 1)[1])
                    self._json(status, result)
                else:
                    self._json(404, {"error": "unknown execution"})
            except OptimizationError:
                self._json(400, {"error": "invalid execution identity"})

        def do_POST(self):
            if not self._authorized():
                return
            try:
                owner = self._owner()
                length = int(self.headers.get("Content-Length", "0"))
                if not 0 < length <= MAX_BODY_BYTES:
                    raise OptimizationError("invalid body size")
                payload = json.loads(self.rfile.read(length))
                if not isinstance(payload, dict):
                    raise OptimizationError("request must be an object")
                if self.path.startswith("/internal/harness/tool/"):
                    job, callback = self.path.removeprefix("/internal/harness/tool/").split("/")
                    self._json(200, dispatch_tool(owner, safe_id(job), safe_id(callback), payload))
                elif self.path == "/v2/cases/draft":
                    self._json(200, draft_case_from_signal(payload.get("signal"), payload.get("harness", "")))
                elif self.path == "/v2/cases/register":
                    manifest_path = os.environ.get("OPENFLYWHEEL_CASES_MANIFEST", "")
                    self._json(
                        200,
                        register_confirmed_cases(
                            payload.get("cases"),
                            payload.get("confirmed_by", ""),
                            manifest_path,
                            owner,
                        ),
                    )
                elif self.path in ("/v3/analyze", "/v3/improve"):
                    capability = payload.pop("harness_capability", "")
                    if not isinstance(capability, str):
                        raise OptimizationError("invalid Harness capability")
                    handler = improvement_handler
                    if handler is None:
                        if self.path == "/v3/analyze":
                            from .analysis import run_payload
                        else:
                            from .improvement import run_payload
                        handler = run_payload

                    cached = executions.replay(owner, payload)
                    if cached is not None:
                        self._json(*cached)
                        return
                    if not slots.acquire(blocking=False):
                        self._json(429, {"error": "analysis capacity is full"})
                        return
                    try:
                        def run(event):
                            binding = execution.set((owner, payload["request_id"], capability))
                            try:
                                return handler(payload, event)
                            finally:
                                execution.reset(binding)

                        status, result = executions.execute(
                            owner,
                            payload,
                            run,
                        )
                        self._json(status, result)
                    finally:
                        slots.release()
                else:
                    self._json(404, {"error": "endpoint retired or unknown"})

            except CaseConflictError:
                self._json(409, {"error": "case already exists with different content"})
            except (OptimizationError, ValueError, TypeError):
                self._json(400, {"error": "invalid pipeline request"})
            except Exception:
                self._json(503, {"error": "pipeline unavailable"})

        def log_message(self, *_):
            pass

    server = ThreadingHTTPServer((host or "127.0.0.1", int(port)), Handler)
    server.executions = executions
    return server


def main():
    server = create_server(
        os.environ.get("OPENFLYWHEEL_ENGINE_ADDR", "0.0.0.0:8790"), os.environ.get("OPENFLYWHEEL_ENGINE_TOKEN", "")
    )
    try:
        server.serve_forever()
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
