#!/usr/bin/env bash
set -euo pipefail
repo_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${repo_dir}"
if [[ -z "${TEST_DATABASE_URL:-}" ]]; then
  echo '请配置一次性隔离 PostgreSQL 连接串 TEST_DATABASE_URL；拒绝在无隔离库环境下运行回归测试。' >&2
  exit 1
fi
go vet ./...
go test -race -count=1 -p 4 ./...
