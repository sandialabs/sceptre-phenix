#!/usr/bin/env bash
# Prints run=false when a push only rebased a pull request and WORKFLOW passed for its previous head, else run=true.
# Reads GH_TOKEN, REPO, WORKFLOW (file name), BASE (branch), BEFORE and AFTER (the previous and new head SHA).
# Also writes the result to $GITHUB_OUTPUT and $GITHUB_STEP_SUMMARY when set. Exits 0; any doubt gives run=true.

set -uo pipefail

# finish <true|false> <reason>: reports the result and ends the script.
finish() {
  echo "$2" >> "${GITHUB_STEP_SUMMARY:-/dev/stderr}"

  if [ -n "${GITHUB_OUTPUT:-}" ]; then
    echo "run=$1" >> "$GITHUB_OUTPUT"
  fi

  echo "run=$1"
  exit 0
}

# diff_id <sha>: prints the patch id of the changes in <sha> since its merge base with BASE.
# --verbatim is --stable that also counts whitespace, which has a meaning in YAML and Python.
# The id holds no line numbers: it does not see a hunk that moves between two places with the same context.
# patch-id skips the "diff --git" line that follows a binary file, so sed gives it each such line two times.
diff_id() {
  gh api -H "Accept: application/vnd.github.diff" "repos/$REPO/compare/$BASE...$1" |
    LC_ALL=C sed '/^diff --git /p' | git patch-id --verbatim | cut -d ' ' -f 1
}

for name in REPO WORKFLOW BASE BEFORE AFTER; do
  if [ -z "${!name:-}" ]; then
    finish true "The jobs run: $name is not set."
  fi
done

if [[ "$BEFORE" =~ ^0+$ ]]; then
  finish true "The jobs run: the push has no previous commit."
fi

# The newest run that did run decides: a later failure for the same commit cancels an earlier pass.
if ! passed="$(gh api "repos/$REPO/actions/workflows/$WORKFLOW/runs?head_sha=$BEFORE&event=pull_request&per_page=20" \
  --jq '[.workflow_runs[] | select(.conclusion != null and .conclusion != "skipped")] | sort_by(.created_at) | last
    | if .conclusion == "success" then .html_url else "" end')"; then
  finish true "The jobs run: the $WORKFLOW runs of the previous commit $BEFORE could not be read."
fi

if [ -z "$passed" ]; then
  finish true "The jobs run: $WORKFLOW did not pass for the previous commit $BEFORE."
fi

if ! before_id="$(diff_id "$BEFORE")" || ! after_id="$(diff_id "$AFTER")" ||
  [ -z "$before_id" ] || [ -z "$after_id" ]; then
  finish true "The jobs run: the pull request's changes before and after the push could not be compared."
fi

if [ "$before_id" != "$after_id" ]; then
  finish true "The jobs run: the push changed the pull request."
fi

finish false "The jobs do not run: this push only rebased the pull request, and $WORKFLOW passed for the previous commit in $passed. Add the ci-full label to run them on each push."
