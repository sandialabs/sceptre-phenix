#!/bin/bash
# usage: scripts/test-deb.sh <lint|install> <phenix .deb package>
# lint runs lintian on the package. install installs the package in a clean
# container, runs its programs, and purges it. Both need only Docker.
set -euo pipefail

if [ $# -ne 2 ] || [ ! -f "$2" ]; then
    sed -n '2,4s/^# //p' "$0" >&2
    exit 2
fi

ROOT=$(cd "$(dirname "$0")/.." && pwd)
DEB_DIR=$(cd "$(dirname "$2")" && pwd)
DEB=$(basename "$2")

# Makes an Ubuntu image named $1 for platform $2 (the platform of the host when
# it is empty) with the packages $3. Docker caches it, so only the first run downloads them.
make_image() {
    docker build -q ${2:+--platform "$2"} -t "$1" - > /dev/null <<DOCKERFILE
FROM docker.io/library/ubuntu:24.04
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends $3
DOCKERFILE
}

# Runs the command $3 and its arguments in a container of image $1 for platform $2.
# No bind mount: the Docker host does not have the paths of the development container.
run_check() {
    CONTAINER_ID=$(docker create --network none ${2:+--platform "$2"} "$1" "${@:3}")
    trap 'docker rm -f "${CONTAINER_ID}" > /dev/null' EXIT
    docker cp -qL "${DEB_DIR}/${DEB}" "${CONTAINER_ID}:/${DEB}"
    docker cp -q "${ROOT}/packaging/debian" "${CONTAINER_ID}:/packaging"
    docker start -a "${CONTAINER_ID}"
}

case "$1" in
    lint)
        make_image phenix-deb-lint "" lintian
        run_check phenix-deb-lint "" \
            lintian --allow-root --fail-on error,warning --tag-display-limit 0 "/${DEB}"
        echo "lintian found no errors and no warnings in ${DEB}"
        ;;
    install)
        ARCH=${DEB%.deb}
        ARCH=${ARCH##*_}
        # Only what the package depends on, so the check finds a missing dependency
        DEPENDS=$(sed -n 's/^Depends: //p' "${ROOT}/packaging/debian/control.in" | sed -e 's/ ([^)]*)//g' -e 's/,//g')
        make_image "phenix-deb-test-${ARCH}" "linux/${ARCH}" "bash-completion ${DEPENDS}"
        run_check "phenix-deb-test-${ARCH}" "linux/${ARCH}" /packaging/test-install.sh "/${DEB}"
        ;;
    *)
        echo "unknown check: $1" >&2
        exit 2
        ;;
esac
