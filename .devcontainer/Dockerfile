# Development container for phenix. This is a build and test environment, not
# the deployment image; that one lives in docker/Dockerfile.
#
# Keep the Go, Node.js, and Ubuntu tags the same as in docker/Dockerfile.
# Ubuntu 24.04 has Python 3.12, the version that CI uses.
FROM docker.io/library/golang:1.24.13 AS go
FROM docker.io/library/node:24.22.1 AS node

FROM docker.io/library/ubuntu:24.04

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# libprotobuf-dev has the well-known .proto files for `make generate`. CI also
# installs qemu-utils, fdisk, and dosfstools, so that the Go tests use them.
RUN export DEBIAN_FRONTEND=noninteractive \
  && apt-get update \
  && apt-get install -y --no-install-recommends \
    build-essential \
    ca-certificates \
    curl \
    dosfstools \
    e2fsprogs \
    fdisk \
    git \
    libprotobuf-dev \
    protobuf-compiler \
    python3 \
    python3-venv \
    qemu-utils \
    sudo \
    wget \
    xz-utils \
  && rm -rf /var/lib/apt/lists/*

COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
  && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
  && ln -s ../lib/node_modules/corepack/dist/corepack.js /usr/local/bin/corepack

# The Go settings of the golang image. GOFLAGS stays unset: phenix does not
# vendor. ~/.local/bin is where `make install-dev` puts prek.
ENV GOPATH=/go \
  GOTOOLCHAIN=local \
  PATH="/home/ubuntu/.local/bin:/go/bin:/usr/local/go/bin:${PATH}"

# A login through sudo -i or su resets PATH from /etc/environment.
# hadolint ignore=SC2016
RUN echo 'export PATH="/go/bin:/usr/local/go/bin:$PATH"' > /etc/profile.d/go-path.sh

# The base image has the ubuntu user. Make the cache volume targets in
# devcontainer.json first, so that a new volume gets this owner.
RUN echo "ubuntu ALL=(root) NOPASSWD:ALL" > /etc/sudoers.d/ubuntu \
  && chmod 0440 /etc/sudoers.d/ubuntu \
  && mkdir -p /go/pkg/mod /home/ubuntu/.cache/go-build /home/ubuntu/.local/bin \
  && chown -R ubuntu:ubuntu /go /home/ubuntu/.cache /home/ubuntu/.local

# For networks that intercept TLS: INSTALL_CERTS lists CA certificate URLs, as
# in docker/Dockerfile. The variables make prek and Node.js use the system CAs.
# This step is last, so a build with INSTALL_CERTS reuses each earlier layer of
# the published image (cacheFrom in devcontainer.json).
ARG INSTALL_CERTS=
COPY docker/install-certs.sh /tmp/install-certs.sh
RUN /tmp/install-certs.sh && rm /tmp/install-certs.sh
ENV SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt \
  NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt

# devcontainer.json names this user, so a numeric ID is not necessary
# hadolint ignore=DL3066
USER ubuntu
