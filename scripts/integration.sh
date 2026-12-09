#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
# Integration tests use the actual private Compose services. Caller supplies test
# DB/Redis endpoints when running Go on host; no production ports are published.
: "${TEST_DATABASE_URL:?Set TEST_DATABASE_URL to an isolated PostgreSQL test database}"
: "${TEST_REDIS_ADDR:?Set TEST_REDIS_ADDR to the isolated Redis address}"
go test -count=1 -race ./...
