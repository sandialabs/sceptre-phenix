#!/usr/bin/env bash
# Runs once after the container is created.
set -euo pipefail

# updateRemoteUserUID can change the ubuntu UID after the image build, and the
# workspace volumes start out owned by root. Give /go and all volumes to the user.
sudo chown -R "$(id -u):$(id -g)" /go "${HOME}/.cache/go-build" \
  src/js/node_modules src/go/bin examples/.venv docs/.venv

make install-dev
