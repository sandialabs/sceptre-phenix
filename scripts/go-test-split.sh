#!/usr/bin/env bash
# `make test-split`: runs `go test` with the given flags in two processes at once, so that a slow package
# does not start last. One process tests TEST_FIRST_PKGS, the other the rest of TEST_REST_PKGS with -p TEST_REST_P.
# Shows the output of the second as it runs, then that of the first, also on an interrupt. Merges their
# profiles into COVERPROFILE, and fails if either failed.

set -euo pipefail

TEST_FIRST_PKGS="${TEST_FIRST_PKGS:-./web}"
TEST_REST_PKGS="${TEST_REST_PKGS:-./...}"
TEST_REST_P="${TEST_REST_P:-3}"
COVERPROFILE="${COVERPROFILE:-}"

cd "$(dirname "$0")/../src/go"

# -e keeps a broken package in the list, so that go test reports it and still tests the others.
# shellcheck disable=SC2086 # the variables hold lists of packages
first_pkgs="$(go list -e $TEST_FIRST_PKGS)"
# shellcheck disable=SC2086
all_pkgs="$(go list -e $TEST_REST_PKGS)"
rest_pkgs="$(grep -vxF -f <(printf '%s\n' "$first_pkgs") <<< "$all_pkgs" || true)"

if [ -z "$first_pkgs" ] || [ -z "$rest_pkgs" ]; then
  echo "go-test-split: each process needs at least one package; use make test instead" >&2
  exit 1
fi

tmp="$(mktemp -d)"
pids=()

# start <name> <packages> <go test flags>: tests the packages in the background, with the profile in <name>.out.
start() {
  local name="$1" pkgs="$2"
  shift 2

  if [ -n "$COVERPROFILE" ]; then
    set -- "$@" -coverprofile="$tmp/$name.out"
  fi

  : > "$tmp/$name.out"
  # shellcheck disable=SC2086
  go test "$@" $pkgs &
  pids+=("$!")
}

print_first() {
  echo "=== go test: ${TEST_FIRST_PKGS}"
  cat "$tmp/first.log"
}

# Job control gives each process its own group, so that an interrupt also stops the test binaries.
set -m
# A terminal with `stty tostop` must not stop the process that writes live.
trap '' TTOU
trap 'rm -rf "$tmp"' EXIT
# Stops the tests before it prints, because a closed terminal or pipe makes the print fail.
trap 'kill -- "${pids[@]/#/-}" 2> /dev/null || true; print_first || true; exit 130' INT TERM HUP

echo "=== go test: ${TEST_REST_PKGS} without ${TEST_FIRST_PKGS}"
start first "$first_pkgs" "$@" > "$tmp/first.log" 2>&1
start rest "$rest_pkgs" "$@" -p "$TEST_REST_P"

status=0

wait "${pids[1]}" || status=1
wait "${pids[0]}" || status=1
print_first

if [ -n "$COVERPROFILE" ]; then
  rm -f "$COVERPROFILE"

  if [ -s "$tmp/first.out" ] || [ -s "$tmp/rest.out" ]; then
    awk 'NR == 1 || !/^mode:/' "$tmp/first.out" "$tmp/rest.out" > "$COVERPROFILE"
  fi
fi

exit "$status"
