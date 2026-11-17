# Contributing to OpenFlywheel

Go 1.25+, Python 3.12, Node 24, pnpm 10.24 and Docker Compose are used in CI.

```sh
(cd backend && go test ./... && go vet ./...)
(cd engine && python -m pip install -e '.[dev,evaluation]' && python -m pytest && ruff check)
(cd frontend && pnpm install --frozen-lockfile && pnpm test && pnpm build)
```

Browser checks use `pnpm test:browser` after a frontend build and Playwright browser installation. Integration tests use disposable PostgreSQL and ClickHouse credentials. See the [CI workflow](.github/workflows/catena-mvp1-ci.yml) for their environment variables. Use `deploy/catena-mvp1` for the integration stack and pin the DSH dependencies with `engine/dsh/package-lock.json`.

## Resident Brain

Build `deploy/sandbox/Dockerfile.harness` and use the pinned Bun lockfile in
`engine/brain`. Run `bun test` and `bun run typecheck` there. For real worker
recovery checks, configure `OPENFLYWHEEL_TEST_DATABASE_URL` and
`OPENFLYWHEEL_TEST_BRAIN_IMAGE`, then run:

```sh
cd backend
go test -race -run TestPostgresResidentBrainRecovery -v ./internal/control
```

The test starts actual Bun/DSH workers in Docker and uses a controlled model
HTTP fixture to assert concurrency, isolation, SIGKILL takeover and fencing.
`scripts/flywheel_smoke.py` exercises the actual HTTP workflow, configured
provider, Harbor containers, review/export and follow-up OTLP ingestion. It
requires `OPENFLYWHEEL_TEST_TRACE_ID` and preconfirmed train/validation cases.
Its review action is supplied explicitly by the acceptance script.
