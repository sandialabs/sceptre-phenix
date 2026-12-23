#!/usr/bin/env bash
# `make fuzz`: runs every Go fuzz target in src/go for FUZZTIME (default 30s) each, after `make generate`,
# and fails once all have run if any failed; a failing input is saved in its package's testdata/fuzz/.
# FUZZ_SHARD=2/4 runs only every 4th target, from the 2nd. --list prints the targets and runs nothing.

set -euo pipefail

FUZZTIME="${FUZZTIME:-30s}"
FUZZ_SHARD="${FUZZ_SHARD:-1/1}"

if ! [[ "$FUZZ_SHARD" =~ ^([1-9][0-9]{0,3})/([1-9][0-9]{0,3})$ ]] || [ "${BASH_REMATCH[1]}" -gt "${BASH_REMATCH[2]}" ]; then
  echo "go-fuzz: FUZZ_SHARD must be <shard>/<shards>, such as 2/4, not '${FUZZ_SHARD}'" >&2
  exit 2
fi

shard="${BASH_REMATCH[1]}"
shards="${BASH_REMATCH[2]}"

cd "$(dirname "$0")/../src/go"

# Prints "<package> <target>" for every fuzz target, in the same order on every machine.
list_targets() {
  # shellcheck disable=SC2016 # $2 belongs to awk
  git -c core.quotePath=false ls-files --cached --others --exclude-standard -- '*_test.go' | LC_ALL=C sort |
    while IFS= read -r file; do
      # git still lists a file that was deleted or moved but not staged.
      if [ -e "$file" ]; then printf '%s\n' "$file"; fi
    done |
    xargs awk '/^func Fuzz[A-Za-z0-9_]*\(/ {
      dir = FILENAME
      if (!sub(/\/[^\/]*$/, "", dir)) dir = "."
      split($2, name, "(")
      print "./" dir, name[1]
    }'
}

targets="$(list_targets | awk -v shard="$shard" -v shards="$shards" 'NR % shards == shard % shards')"

if [ "${1:-}" = "--list" ]; then
  if [ -n "$targets" ]; then printf '%s\n' "$targets"; fi
  exit 0
fi

if [ -z "$targets" ]; then
  echo "go-fuzz: no fuzz targets in shard ${FUZZ_SHARD}"
  exit 0
fi

failed=()

while read -r pkg target; do
  echo "::group::${target} (${pkg}, ${FUZZTIME})"

  if ! go test -run '^$' -fuzz "^${target}\$" -fuzztime "$FUZZTIME" "$pkg" < /dev/null; then
    failed+=("${target} (${pkg})")
  fi

  echo "::endgroup::"
done <<< "$targets"

if [ "${#failed[@]}" -gt 0 ]; then
  printf 'Fuzz targets that failed:\n' >&2
  printf '  %s\n' "${failed[@]}" >&2
  exit 1
fi
