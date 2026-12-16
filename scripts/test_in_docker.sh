#!/usr/bin/env bash
set -euo pipefail
if [[ $# -lt 1 || $# -gt 2 || ( $# == 2 && "$2" != --smoke-only ) ]]; then
  echo '用法：bash scripts/test_in_docker.sh <应用镜像> [--smoke-only]' >&2
  exit 1
fi
app_image="$1"
pg_image="${POSTGRES_TEST_IMAGE:-postgres:16-alpine}"
repo_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
docker image inspect "${app_image}" >/dev/null
docker image inspect "${pg_image}" >/dev/null
resource_dir="$(mktemp -d "${TMPDIR:-/tmp}/geolook-regression.XXXXXXXX")"
resource_name="geolook-test-$(basename "${resource_dir}" | tr '[:upper:].' '[:lower:]-')"
network_name="${resource_name}-network"
pg_name="${resource_name}-pg"
app_name="${resource_name}-app"
test_image="${resource_name}-go-tests"
test_name="${resource_name}-go-tests"
cleanup() {
  docker rm -fv "${app_name}" "${pg_name}" "${test_name}" >/dev/null 2>&1 || true
  docker network rm "${network_name}" >/dev/null 2>&1 || true
  docker image rm "${test_image}" >/dev/null 2>&1 || true
  rmdir "${resource_dir}"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
docker network create "${network_name}" >/dev/null
docker run -d --pull=never --name "${pg_name}" --network "${network_name}" \
  --network-alias test-postgres \
  -e POSTGRES_USER=geolook \
  -e POSTGRES_PASSWORD=geolook \
  -e POSTGRES_DB=geolook \
  "${pg_image}" \
  postgres -c max_connections=200 -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null
pg_ready=false
for attempt in {1..30}; do
  if docker exec "${pg_name}" pg_isready -h 127.0.0.1 -p 5432 -U geolook -d geolook >/dev/null 2>&1; then
    pg_ready=true
    break
  fi
  sleep 1
done
if [[ "${pg_ready}" != true ]]; then
  docker logs "${pg_name}" || true
  echo '隔离 PostgreSQL 未就绪。' >&2
  exit 1
fi
pg_dsn="postgres://geolook:geolook@test-postgres:5432/geolook?sslmode=disable"
if [[ "${2:-}" != --smoke-only ]]; then
  docker build --pull=false --target test --tag "${test_image}" "${repo_dir}"
  docker run --rm --pull=never --name "${test_name}" --network "${network_name}" \
    --env TEST_DATABASE_URL="${pg_dsn}" "${test_image}"
fi
docker run --rm --pull=never --network "${network_name}" \
  --env DATABASE_URL="${pg_dsn}" "${app_image}" db migrate
docker run --rm --pull=never --network "${network_name}" \
  --env DATABASE_URL="${pg_dsn}" "${app_image}" db status
# This check runs the compiled production binary with env-only configuration.
docker run -d --pull=never --name "${app_name}" --network "${network_name}" \
  --env DATABASE_URL="${pg_dsn}" \
  --env GEOLOOK_HOST=0.0.0.0 \
  --env GEOLOOK_TOKEN=isolated-regression-token \
  "${app_image}" >/dev/null
app_ready=false
for attempt in {1..30}; do
  if docker exec "${app_name}" wget -q -O - \
    --header='X-Geolook-Token: isolated-regression-token' \
    http://127.0.0.1:8765/api/health 2>/dev/null \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["ok"] is True and d["storage"] == "postgres"' 2>/dev/null; then
    app_ready=true
    break
  fi
  sleep 1
done
if [[ "${app_ready}" != true ]]; then docker logs "${app_name}"; exit 1; fi
docker exec "${app_name}" wget -q -O - \
  --header='X-Geolook-Token: isolated-regression-token' \
  http://127.0.0.1:8765/ \
  | python3 -c 'import sys; assert "GeoLook" in sys.stdin.read()'
docker exec "${app_name}" wget -q -O - \
  --header='X-Geolook-Token: isolated-regression-token' \
  http://127.0.0.1:8765/api/projects \
  | python3 -c 'import json,sys; assert isinstance(json.load(sys.stdin), list)'
