#!/bin/bash
# Makes the recordings in this folder with the recorder of minimega.
# Usage: make.sh <minimega checkout>
set -eo pipefail

here=$(cd "$(dirname "$0")" && pwd)
cd "$1"

# In the container: the test files of the package go away, the generator takes
# their place, and the second run has the recorder of the tag 3.4.0. An overlay
# does this, so the checkout does not change.
# shellcheck disable=SC2016 # the container expands these variables
.devcontainer/run.sh '
set -e
pkg=$PWD/internal/vnc
tmp=$(mktemp -d)
mkdir "$tmp/out"
cat >"$tmp/fixtures_test.go"
git show 3.4.0:internal/vnc/recorder.go >"$tmp/recorder.go"
overlay() {
    printf "{\"Replace\":{"
    for f in "$pkg"/*_test.go; do printf "\"%s\":\"\"," "$f"; done
    printf "%s\"%s\":\"%s\"}}\n" "$1" "$pkg/fixtures_test.go" "$tmp/fixtures_test.go"
}
overlay "" >"$tmp/3.6.0.json"
overlay "\"$pkg/server_reader.go\":\"\",\"$pkg/recorder.go\":\"$tmp/recorder.go\"," >"$tmp/3.4.0.json"
for v in 3.4.0 3.6.0; do
    FIXTURES=$tmp/out go test -count=1 -overlay "$tmp/$v.json" -run TestFixture ./internal/vnc >&2
done
tar -C "$tmp/out" -cf - .
' <"$here/fixtures_test.go" | tar -xf - -C "$here"
