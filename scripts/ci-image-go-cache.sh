#!/usr/bin/env bash
# CI only: moves the Go build cache of the phenix image between a tar file and the cache mount of the buildx builder.
# Usage: scripts/ci-image-go-cache.sh inject|extract <dir>
# inject puts <dir>/go-build.tar into the mount before the image build. extract writes the mount to that file after it.
# inject also sets trim.txt to now: if not, the first go build command deletes each entry that is more than 5 days old.

set -euo pipefail

if [ "$#" -ne 2 ] || { [ "$1" != inject ] && [ "$1" != extract ]; }; then
  echo "usage: $0 inject|extract <dir>" >&2
  exit 2
fi

mode="$1"
dir="$2"
dockerfile="$(dirname "$0")/../docker/Dockerfile"
mount="type=cache,id=phenix-go-build,sharing=locked,target=/root/.cache/go-build"

# The helper builds use the image of the gobuilder stage, which the image build pulls in any case.
image="$(sed -n 's/^FROM \(.*\) AS gobuilder$/\1/p' "$dockerfile")"

if [ -z "$image" ] || ! grep -qF -- "--mount=$mount" "$dockerfile"; then
  echo "$dockerfile has no gobuilder stage that uses --mount=$mount" >&2
  exit 1
fi

# A build with --no-cache gets a new, empty cache mount. The stamp makes each RUN line new in its place.
stamp="$(date +%s)-$$"

if [ "$mode" = inject ]; then
  # The build context is <dir>, and the bind mount shows it at /seed.
  docker buildx build --progress=plain --file - "$dir" << DOCKERFILE
FROM $image
RUN --mount=$mount --mount=type=bind,target=/seed echo $stamp && tar -xf /seed/go-build.tar -C /root/.cache/go-build && date +%s > /root/.cache/go-build/trim.txt
DOCKERFILE
  exit 0
fi

context="$(mktemp -d)"
mkdir -p "$dir"

docker buildx build --progress=plain --output "type=local,dest=$dir" --file - "$context" << DOCKERFILE
FROM $image AS pack
RUN --mount=$mount echo $stamp && tar -cf /go-build.tar -C /root/.cache/go-build .
FROM scratch
COPY --from=pack /go-build.tar /
DOCKERFILE

rmdir "$context"
