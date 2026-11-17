# Contributing to OpenFlywheel

Go 1.25+, Python 3.12, Node 24, pnpm 10.24 and Docker Compose are used in CI.

```sh
(cd backend && go test ./... && go vet ./...)
(cd engine && python -m pip install -e '.[dev,evaluation,sandbox]' && python -m pytest && ruff check)
(cd frontend && pnpm install --frozen-lockfile && pnpm test && pnpm build)
```

Browser checks use `pnpm test:browser` after a frontend build and Playwright browser installation. Integration tests use disposable PostgreSQL and ClickHouse credentials. See the [CI workflow](.github/workflows/catena-mvp1-ci.yml) for their environment variables. Use `deploy/catena-mvp1` for the integration stack and pin the DSH dependencies with `engine/dsh/package-lock.json`.
