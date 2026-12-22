#!/usr/bin/env bash
# Canonical notification service test runner. Modes: unit | integration | all (default: all).
# Fails closed when prerequisites or provider integration test discovery are missing,
# runs every step in the selected mode, and exits non-zero if any step failed.
set -uo pipefail
cd "$(dirname "$0")/.."

DISCOVERY_REGEX='TestNotificationProvider'
DISCOVERY_PKGS=(./internal/api ./internal/repository/mysql)

usage() {
  cat <<'EOF'
Usage: ./scripts/test-notification.sh [unit|integration|all] [--help]

Canonical notification service test runner. Default mode: all.

Modes:
  unit         go vet ./...
               go build -o <tmpdir>/ngo-notification ./cmd/server (no binary written
               into the repo)
               go test ./... -count=1 -p 1
               Requires: Go.

  integration  Requires MYSQL_TEST_DSN and NATS_TEST_URL to be set and reachable;
               missing or unreachable values fail closed (no silent pass).
               Discovery guard: go test -list 'TestNotificationProvider'
               ./internal/api ./internal/repository/mysql must find at least one
               ^Test line; zero discovered tests fails closed.
               Runs: go test ./... -count=1 -p 1 -v (MYSQL_TEST_DSN gates MySQL tests)
                     go test ./internal/natsjs -count=1 -p 1 -run Integration -v
               Requires: Go, MySQL and NATS reachable at the configured addresses.

  all          Runs unit, then integration, then make test-cover (COVER_MIN=80, with
               MYSQL_TEST_DSN exported) and make build. Fails if any step fails.
               Requires: everything from unit and integration.

Prerequisites:
  Go toolchain (see go.mod).
  MYSQL_TEST_DSN  MySQL DSN for integration/coverage tests (for example from
                  docker compose up -d mysql; see docker-compose.yml).
  NATS_TEST_URL   NATS URL for JetStream integration tests (for example from
                  docker compose up -d nats; see docker-compose.yml).
  Docker is not started by this script; bring up MySQL and NATS yourself.

Integration test naming: every new notification provider integration test must
start with TestNotificationProvider so the discovery guard finds it. integration
and all fail closed while zero matching tests exist.

Exit status: 0 only if every step succeeds; 1 if any step failed; 2 for unknown
or empty mode or invalid arguments.
EOF
}

failed=()
fail() {
  printf 'ERROR: %s\n' "$*" >&2
  failed+=("$*")
}

run() {
  printf '\n==> %s\n' "$*"
  "$@" || failed+=("$*")
}

require_cmd() {
  local cmd=$1 hint=$2
  if ! command -v "$cmd" >/dev/null 2>&1; then
    fail "missing prerequisite '$cmd': $hint"
    return 1
  fi
}

require_integration_env() {
  local missing=0
  if [ -z "${MYSQL_TEST_DSN:-}" ]; then
    fail "MYSQL_TEST_DSN is not set: export MYSQL_TEST_DSN (e.g. start MySQL with 'docker compose up -d mysql' and use the compose DSN, see docker-compose.yml)."
    missing=1
  fi
  if [ -z "${NATS_TEST_URL:-}" ]; then
    fail "NATS_TEST_URL is not set: export NATS_TEST_URL (e.g. start NATS with 'docker compose up -d nats' and use the compose URL, see docker-compose.yml)."
    missing=1
  fi
  return "$missing"
}

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

run_unit() {
  require_cmd go "install Go (see go.mod toolchain) and put it on PATH." || return
  run go vet ./...
  printf '\n==> go build -o %s ./cmd/server\n' "$tmpdir/ngo-notification"
  go build -o "$tmpdir/ngo-notification" ./cmd/server \
    || failed+=("go build -o $tmpdir/ngo-notification ./cmd/server")
  run go test ./... -count=1 -p 1
}

discover_provider_tests() {
  local list_file="$tmpdir/discovered-tests.txt"
  printf '\n==> discovery guard: go test -list %q %s\n' \
    "$DISCOVERY_REGEX" "${DISCOVERY_PKGS[*]}"
  local discovered
  if ! discovered=$(go test -list "$DISCOVERY_REGEX" "${DISCOVERY_PKGS[@]}" 2>&1); then
    printf '%s\n' "$discovered"
    fail "notification provider test discovery failed: 'go test -list' exited non-zero (missing packages or compile error)."
    return 1
  fi
  printf '%s\n' "$discovered"
  printf '%s\n' "$discovered" >"$list_file"
  if ! grep -Eq '^Test' "$list_file"; then
    fail "notification provider test discovery found zero tests matching '^Test' for regex '$DISCOVERY_REGEX' in ${DISCOVERY_PKGS[*]}; name provider integration tests TestNotificationProvider... so integration fails closed until tests exist."
    return 1
  fi
  printf 'Discovered %s notification provider test(s).\n' "$(grep -Ec '^Test' "$list_file")"
}

run_integration() {
  local prereq=0
  require_cmd go "install Go (see go.mod toolchain) and put it on PATH." || prereq=1
  require_integration_env || prereq=1
  [ "$prereq" -eq 0 ] || return
  discover_provider_tests || return
  run go test ./... -count=1 -p 1 -v
  run go test ./internal/natsjs -count=1 -p 1 -run Integration -v
}

run_all() {
  run_unit
  run_integration
  run make test-cover
  run make build
}

mode=all
if [ "$#" -gt 1 ]; then
  printf 'ERROR: unexpected arguments: %s\n\n' "${*:2}" >&2
  usage >&2
  exit 2
fi
if [ "$#" -eq 1 ]; then
  case "$1" in
    -h|--help) usage; exit 0 ;;
    unit|integration|all) mode=$1 ;;
    *)
      printf 'ERROR: unknown or empty mode %q\n\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
fi

case "$mode" in
  unit) run_unit ;;
  integration) run_integration ;;
  all) run_all ;;
esac

printf '\n==> summary (%s)\n' "$mode"
if [ "${#failed[@]}" -gt 0 ]; then
  printf 'FAILED (%d):\n' "${#failed[@]}"
  printf '  - %s\n' "${failed[@]}"
  exit 1
fi
printf 'All checks passed (%s).\n' "$mode"
