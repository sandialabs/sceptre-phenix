#!/usr/bin/env bash
# Runs once after the container is created.
set -euo pipefail

# updateRemoteUserUID can change the ubuntu UID after the image build, and the
# node_modules volume starts out owned by root. Give all cache volumes to the user.
sudo chown -R "$(id -u):$(id -g)" /go/pkg/mod "${HOME}/.cache/go-build" src/js/node_modules

make install-dev
