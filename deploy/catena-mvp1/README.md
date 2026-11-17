# Deploy OpenFlywheel

Copy `.env.example` to `.env` and configure unique secrets and database passwords.
The base Compose stack retains the Go API, Python Harbor Engine and trace
pipeline. The evaluation overlay also starts the resident Bun Brain Worker.

Set `OPENFLYWHEEL_BRAIN_TOKEN` to a private token of at least 32 characters and keep
the control API and gateway private. The Compose overlay connects Brain Workers
to the core through the private service network. Provider credentials are stored in Go.

Set `OPENFLYWHEEL_EVALUATION_WORKSPACE` to an absolute operator-owned directory,
`OPENFLYWHEEL_DOCKER_GID` to the Docker socket group, then run:

```sh
docker compose -f compose.yml -f compose.evaluation.yml up -d --build
```

Register confirmed Harbor tasks in `cases.json` in that workspace. Each record
contains `path`, `sha256` and `confirmed_by`. Compute the task hash with
`catena_engine.evaluation.harbor.task_digest`. The DSH target needs Node 22+
and tar. Example cases are under `evals/dsh-exact`.

Brain concurrency defaults to four Sessions. Set `OPENFLYWHEEL_BRAIN_CAPACITY`
per worker and `OPENFLYWHEEL_JOB_WORKERS` for workflow concurrency. Multiple Brain
replicas share PostgreSQL claims. SIGTERM drains active turns. A killed worker
loses its lease after 15 seconds. Review uncertain tool executions before retrying.

OpenSandbox is optional for the packaged investigation and improvement profiles.
To enable a shell tool, follow `engine/brain/profiles/README.md` and configure
`OPEN_SANDBOX_DOMAIN` and `OPEN_SANDBOX_API_KEY` on the Brain Worker.

## Migration

Back up PostgreSQL, trace storage and Harbor receipts before upgrading.
Keep the existing encryption secret and Compose volume names. Migration 010
retains hosting records in `retired_hosting`. Migrations 011–016 add Session,
Turn, workflow and event records. Historical Codex artifacts remain readable.
Start a new session for historical Codex-native checkpoints.

The `OPENFLYWHEEL_SANDBOX_RUNNER_*` settings remain compatibility aliases for
older env files. The resident Brain uses `OPENFLYWHEEL_BRAIN_TOKEN` and
`OPENFLYWHEEL_BRAIN_GATEWAY_URL`. The old Python runner is removed.
