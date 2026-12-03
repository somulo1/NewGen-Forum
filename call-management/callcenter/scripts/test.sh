#!/usr/bin/env bash
# Runs every callcenter test against the test database and fails below the coverage floor (COVER_MIN, default 80%).
set -euo pipefail
cd "$(dirname "$0")/.."
: "${CC_TEST_OWNER_URL:?set CC_TEST_OWNER_URL (owner role of the test database)}"
: "${CC_TEST_APP_URL:?set CC_TEST_APP_URL (application role of the test database)}"
min="${COVER_MIN:-80}"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT

go vet ./...
test -z "$(gofmt -l .)" || { gofmt -l .; echo "gofmt needed"; exit 1; }
go test -count=1 -p 1 -race ./...
pkgs="$(go list ./internal/... | grep -v /testenv | paste -sd, -)"
go test -count=1 -p 1 -coverpkg="$pkgs" -coverprofile="$out/cover.out" ./... >/dev/null
total="$(go tool cover -func="$out/cover.out" | awk '/^total:/ {sub("%", "", $3); print $3}')"
echo "coverage: ${total}% (floor ${min}%)"
awk -v t="$total" -v m="$min" 'BEGIN { exit !(t + 0 >= m + 0) }' || { echo "coverage below the floor"; exit 1; }
