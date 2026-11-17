#!/usr/bin/env bash
set -euo pipefail

deploy_dir="$(cd "$(dirname "$0")" && pwd)"
env_file="$deploy_dir/.env"

if [[ ! -f "$env_file" ]]; then
  echo "missing $env_file; start from .env.public.example" >&2
  exit 1
fi

required=(
  OPENFLYWHEEL_DOMAIN
  OPENFLYWHEEL_GATEWAY_SECRET
  OPENFLYWHEEL_API_TOKEN_SECRET
  OPENFLYWHEEL_GITHUB_CLIENT_ID
  OPENFLYWHEEL_GITHUB_CLIENT_SECRET
  OPENFLYWHEEL_POSTGRES_ADMIN_PASSWORD
  OPENFLYWHEEL_CORE_DB_PASSWORD
  OPENFLYWHEEL_CLICKHOUSE_PASSWORD
  OPENFLYWHEEL_ENGINE_TOKEN
)

set -a
# shellcheck disable=SC1090
source "$env_file"
set +a

# Public IPv4 certificates use Let's Encrypt's short-lived profile. Caddy
# 2.10.x completes IPv4 issuance through HTTP-01; the IP-specific Caddyfile
# disables the TLS-ALPN challenge because that path predates the relevant
# IP-address fixes in this pinned release.
if [[ "${OPENFLYWHEEL_DOMAIN:-}" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
  export OPENFLYWHEEL_CADDYFILE="${OPENFLYWHEEL_CADDYFILE:-./Caddyfile.ip}"
else
  export OPENFLYWHEEL_CADDYFILE="${OPENFLYWHEEL_CADDYFILE:-./Caddyfile}"
fi

for name in "${required[@]}"; do
  value="${!name:-}"
  if [[ -z "$value" || "$value" == *"change-me"* || "$value" == replace-with-* ]]; then
    echo "$name must be configured with a non-default value" >&2
    exit 1
  fi
done

for name in OPENFLYWHEEL_GATEWAY_SECRET OPENFLYWHEEL_API_TOKEN_SECRET OPENFLYWHEEL_POSTGRES_ADMIN_PASSWORD OPENFLYWHEEL_CORE_DB_PASSWORD OPENFLYWHEEL_CLICKHOUSE_PASSWORD OPENFLYWHEEL_ENGINE_TOKEN; do
  value="${!name}"
  if (( ${#value} < 24 )); then
    echo "$name must contain at least 24 characters" >&2
    exit 1
  fi
done

compose=(
  docker compose
  --project-directory "$deploy_dir"
  -f "$deploy_dir/compose.yml"
  -f "$deploy_dir/compose.public.yml"
  --env-file "$env_file"
)

action="${1:-up}"
case "$action" in
  config)
    "${compose[@]}" config
    ;;
  build)
    "${compose[@]}" build catena-engine catena-core
    ;;
  up)
    "${compose[@]}" up -d --build --wait --wait-timeout 1200
    "$deploy_dir/smoke-public.sh"
    ;;
  start)
    # Start from preloaded, architecture-matched images. This is useful on
    # hosts that cannot reach Docker Hub and deliberately performs no pull or
    # build, so an incomplete registry response cannot alter the release.
    "${compose[@]}" up -d --no-build --pull never --wait --wait-timeout 1200
    "$deploy_dir/smoke-public.sh"
    ;;
  smoke)
    "$deploy_dir/smoke-public.sh"
    ;;
  logs)
    "${compose[@]}" logs -f --tail=200 caddy catena-core catena-engine
    ;;
  down)
    "${compose[@]}" down --remove-orphans
    ;;
  *)
    echo "usage: $0 {config|build|up|start|smoke|logs|down}" >&2
    exit 2
    ;;
esac
