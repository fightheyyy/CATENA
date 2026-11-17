# Deploy OpenFlywheel

Use Docker Compose v2.20+ with Docker Engine or Docker Desktop. Copy `.env.example` to `.env`, set unique secrets and database passwords, then run `docker compose up -d --build` here. The console defaults to `http://127.0.0.1:5570`. Its local mode is for trusted access. Configure GitHub authentication for a shared deployment.

## Enable experiments

1. Run `scripts/prepare_oma_brain.sh /path/to/open-managed-agents` from the repository root with the pinned OMA commit available locally. Build the private Harness Worker image using `docker build -f deploy/sandbox/Dockerfile.harness -t openflywheel/harness-worker:local .`. The pinned upstream source is staged locally. Configure [shared Agent definitions](../../engine/oma-brain/profiles/README.md) before building.
2. Run the Harness Worker on an address the core can reach. Set `OPENFLYWHEEL_SANDBOX_RUNNER_ADDR=0.0.0.0:8791` for a container and configure `OPENFLYWHEEL_SANDBOX_RUNNER_TOKEN` and `OPENFLYWHEEL_SANDBOX_GATEWAY_URL`. Profiles that enable the `shell` tool also require an OpenSandbox server, `OPEN_SANDBOX_DOMAIN` and `OPEN_SANDBOX_API_KEY`. Set `OPENFLYWHEEL_SANDBOX_IMAGE` to choose the shell image.
3. Set the same worker token and gateway URL in the core's `.env`, plus `OPENFLYWHEEL_SANDBOX_RUNNER_URL` pointing to the worker. The gateway must use a numeric IP reachable from the worker on the dedicated listener (port 18788 by default). Keep the worker and gateway private.
4. Keep the same `OPENFLYWHEEL_API_TOKEN_SECRET` across restarts. It also encrypts internal session checkpoints. Existing Codex checkpoints stay in the database. Start a new analysis or improvement session after switching to OMA. Configure your Responses-compatible provider in Connections. For independent evals, set `OPENFLYWHEEL_EVALUATION_WORKSPACE` to an operator-owned absolute directory and `OPENFLYWHEEL_DOCKER_GID` to the Docker socket's group. Start with `docker compose -f compose.yml -f compose.evaluation.yml up -d --build`. Engine needs write access to `runs/` in that workspace.
5. Register trusted Harbor tasks in the workspace's `cases.json` as `{"case-id":{"path":"/absolute/task/path","sha256":"…","confirmed_by":"operator"}}`. Compute the digest with `catena_engine.evaluation.harbor.task_digest(Path(path))`. DSH task images require Node.js 22+ and tar. Use `evals/dsh-exact` for small examples. Each task declares `/tmp/openflywheel-answer.txt` as an artifact.

## Upgrade from CATENA

Stop the old core and workers, drain jobs and take a PostgreSQL dump plus backups of ClickHouse, Kafka and Engine receipt and run volumes. Reuse the previous database, encryption key and named volumes. Rename environment keys from `CATENA_` or `BARENA_` to `OPENFLYWHEEL_`. The Compose project now defaults to `openflywheel`. Use `docker compose -p catena …` during upgrade to retain existing volumes. Keep the same trace read mode until you have verified parity. Migration 010 moves hosting tables into `retired_hosting` without deleting records. Internal tenant, trace and artifact storage names stay stable.

Potentially active historical sandboxes must be terminated through the old provider before upgrading. For a binary rollback restore the backed-up database and volumes. Migration 010 changes the schema expected by the previous runtime.
