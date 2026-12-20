#!/usr/bin/env bash
# Seeds an empty database with the demo projects, the dense one and the empty
# one, then runs trackd on it for the browser tests. Playwright starts this
# script and stops it when the tests end.
set -euo pipefail

: "${E2E_DATABASE_URL:?set E2E_DATABASE_URL to an empty Postgres database}"
port="${E2E_PORT:-8931}"
storage="${E2E_STORAGE_ROOT:-$(mktemp -d)}"

DATABASE_URL="$E2E_DATABASE_URL" go run ./cmd/seed -scale -username=demo -password=correct-horse-battery -name="Demo User" -project-prefix=DEMO
DATABASE_URL="$E2E_DATABASE_URL" PORT="$port" TRACK_SLASH_STORAGE_LOCAL_ROOT="$storage" go run ./cmd/trackd
