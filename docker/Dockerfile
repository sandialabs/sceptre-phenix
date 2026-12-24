# check=skip=SecretsUsedInArgOrEnv,FromPlatformFlagConstDisallowed

# Builds the phenix image with Docker or Podman. Base images are fully
# qualified so Podman doesn't need short-name resolution.
#
# Steps are ordered so the layer cache survives a normal code change: tools,
# dependencies and external downloads come before the phenix source, and
# per-commit build args are declared as late as possible (an ARG invalidates
# every RUN that follows it when its value changes).

# Update GitHub workflow config to change the minimum version of minimega
# required for use with phenix. This build stage is needed for making sure the
# latest version of the minimega Python module is installed.
#
# The minimega image is published for linux/amd64 only. This stage only gives
# its pure-Python library to a COPY, so the pin needs no emulation on arm64.
ARG  MM_MIN_REV=latest
# hadolint ignore=DL3029
FROM --platform=linux/amd64 ghcr.io/sandia-minimega/minimega:${MM_MIN_REV} AS minimega


# ** jsbuilder **
FROM docker.io/library/node:24.22.1 AS jsbuilder

ARG INSTALL_CERTS=
COPY docker/install-certs.sh /tmp/install-certs.sh
RUN /tmp/install-certs.sh && \
  npm config set cafile /etc/ssl/certs/ca-certificates.crt

WORKDIR /phenix/src/js

COPY src/js/package.json src/js/package-lock.json ./
RUN npm ci --no-fund --no-audit

COPY src/js ./

ARG PHENIX_WEB_AUTH=disabled
ARG PHENIX_BASE_PATH=/

ENV VITE_AUTH=${PHENIX_WEB_AUTH}
ENV VITE_BASE_PATH=${PHENIX_BASE_PATH}

# Packages get the smallest Brotli copies of Builder's files, which the
# server sends with a one-year cache; other UI builds use the faster quality
# 9 (see src/js/plugins/builder-assets.js).
ARG PHENIX_BROTLI_QUALITY=11
ENV PHENIX_BROTLI_QUALITY=${PHENIX_BROTLI_QUALITY}

RUN npm run build

COPY src/go/web/public/docs/openapi.yml /phenix/src/go/web/public/docs/openapi.yml
COPY scripts/api-docs.sh /tmp/api-docs.sh

WORKDIR /phenix/src/go/web/public/docs

# scripts/api-docs.sh pins the Redocly CLI version for every build.
RUN /tmp/api-docs.sh build openapi.yml index.html


# ** websharkbuilder **
# WebShark (https://github.com/QXIP/webshark) views packet captures in the
# browser; phenix serves its UI at /webshark/. Its license (AGPL-3.0) and a
# NOTICE naming the source it was built from ship with it, in
# /opt/phenix/webshark.
FROM docker.io/library/node:24.22.1 AS websharkbuilder

ARG INSTALL_CERTS=
COPY docker/install-certs.sh /tmp/install-certs.sh
RUN /tmp/install-certs.sh && \
  npm config set cafile /etc/ssl/certs/ca-certificates.crt

ARG WEBSHARK_REPO=https://github.com/QXIP/webshark.git
ARG WEBSHARK_REF=25f2233e0c0d96dd73b568345cf598a8119b3cdd

RUN git clone ${WEBSHARK_REPO} /webshark \
  && git -C /webshark checkout --detach ${WEBSHARK_REF}

COPY docker/build-webshark.sh /tmp/build-webshark.sh
RUN /tmp/build-webshark.sh /webshark /opt/webshark


# ** opcassets **
# The Python installer and the wheels that the SCORCH opcexport component
# copies to the OPC server VM. They are not in the repository: fetch-assets.sh
# downloads them and checks the SHA-256 of each one.
FROM docker.io/library/ubuntu:24.04 AS opcassets

RUN apt-get update \
  && apt-get install -y ca-certificates python3 python3-pip wget \
  && rm -rf /var/lib/apt/lists/*

ARG INSTALL_CERTS=
COPY docker/install-certs.sh /tmp/install-certs.sh
RUN /tmp/install-certs.sh

# Allow the use of PyPI mirrors via build args
ARG PIP_INDEX_URL="https://pypi.org/simple"
# Optional mirror URL of the Python installer; the script still checks its SHA-256
ARG OPC_PYTHON_URL=

COPY src/python/phenix_apps/apps/scorch/opcexport/fetch-assets.sh \
  src/python/phenix_apps/apps/scorch/opcexport/windows-requirements.txt /opcexport/
RUN bash /opcexport/fetch-assets.sh /assets


# ** gobuilder **
FROM docker.io/library/golang:1.24.13 AS gobuilder

RUN apt-get update \
  && apt-get install -y protobuf-compiler xz-utils

ARG INSTALL_CERTS=
COPY docker/install-certs.sh /tmp/install-certs.sh
RUN /tmp/install-certs.sh

# The build reads version info from the bind-mounted .git, whose owner
# differs from the build user.
RUN git config --global --add safe.directory '*'

WORKDIR /phenix/src/go

COPY src/go/go.mod src/go/go.sum ./
RUN go mod download

WORKDIR /phenix

COPY Makefile ./
COPY src/go ./src/go

# The Go build cache is a cache mount, not a layer: a later build on the same
# builder compiles only the packages that changed, for any commit.
# sharing=locked: one step at a time uses the mount.
# generate-go only: jsbuilder renders the API reference, and this stage has no Node.js.
RUN --mount=type=cache,id=phenix-go-build,sharing=locked,target=/root/.cache/go-build \
  make generate-go

COPY --from=jsbuilder /phenix/src/js/dist ./src/js/dist
COPY --from=jsbuilder /phenix/src/go/web/public/docs/index.html ./src/go/web/public/docs/index.html

# Fall back to the bind-mounted .git for any of these left unset. A git
# worktree's .git is only a pointer file, so pass all three when building from one.
ARG PHENIX_COMMIT
ARG PHENIX_TAG
ARG PHENIX_REPO

# Build phenix binary (skip the UI and API reference builds, since jsbuilder
# already produced both and this image has no Node.js). make builds for the
# host, so GOOS=linux only states it; GOARCH stays the platform of this stage.
RUN --mount=type=bind,source=.git,target=/phenix/.git \
  --mount=type=cache,id=phenix-go-build,sharing=locked,target=/root/.cache/go-build \
  COMMIT=${PHENIX_COMMIT} TAG=${PHENIX_TAG} REPO=${PHENIX_REPO} make bin/phenix SKIP_UI=1 SKIP_API_DOCS=1 GOOS=linux
RUN --mount=type=bind,source=.git,target=/phenix/.git \
  --mount=type=cache,id=phenix-go-build,sharing=locked,target=/root/.cache/go-build \
  COMMIT=${PHENIX_COMMIT} make -C src/go phenix-tunneler
RUN --mount=type=bind,source=.git,target=/phenix/.git \
  --mount=type=cache,id=phenix-go-build,sharing=locked,target=/root/.cache/go-build \
  COMMIT=${PHENIX_COMMIT} TAG=${PHENIX_TAG} make -C src/go phenix-app-mirror


# ** Build the phenix image **
FROM docker.io/library/ubuntu:24.04

# General image metadata
# Reference: https://github.com/opencontainers/image-spec/blob/main/annotations.md
LABEL org.opencontainers.image.authors="Sandia National Laboratories <emulytics@sandia.gov>, Bryan Richardson <bryan@activeshadow.com>" \
  org.opencontainers.image.documentation="https://phenix.sceptre.dev/" \
  org.opencontainers.image.source="https://github.com/sandialabs/sceptre-phenix" \
  org.opencontainers.image.vendor="Sandia National Laboratories" \
  org.opencontainers.image.licenses="GPL-3.0-only" \
  org.opencontainers.image.title="phenix" \
  org.opencontainers.image.description="phenix is an orchestration tool and GUI for Sandia's minimega platform"

# Set timezone
ENV TZ="Etc/UTC"
RUN ln -snf /usr/share/zoneinfo/$TZ /etc/localtime && echo $TZ > /etc/timezone

# Use bash with pipefail so a failed command earlier in a pipe isn't masked
SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# The apps build from this repository, so these arguments were removed. Stop,
# rather than build an image without the apps that the caller asked for.
ARG APPS_REPO=
ARG APPS_BRANCH=
ARG APPS_REF=
ARG GO_APPS_REPO=
ARG GO_APPS_BRANCH=
ARG GO_APPS_REF=
ARG PY_APPS_REPO=
ARG PY_APPS_BRANCH=
ARG PY_APPS_REF=
RUN removed="${APPS_REPO}${APPS_BRANCH}${APPS_REF}${GO_APPS_REPO}${GO_APPS_BRANCH}${GO_APPS_REF}${PY_APPS_REPO}${PY_APPS_BRANCH}${PY_APPS_REF}" \
  && if [ -n "${removed}" ]; then \
    echo "The APPS_*, GO_APPS_* and PY_APPS_* build arguments were removed: the image has the apps of this repository. See https://phenix.sceptre.dev/latest/apps-migration/" >&2; \
    exit 1; \
  fi

# tshark needed for scorch tcpdump component
RUN apt-get update \
  && echo 'wireshark-common wireshark-common/install-setuid boolean false' | debconf-set-selections \
  && apt-get install -y cmdtest cpio debootstrap git iproute2 iputils-ping kpartx locales nano parted psmisc python3 python3-jinja2 python3-pip python3-yaml qemu-utils tshark vim wget xz-utils zerofree guestfish \
  && locale-gen en_US.UTF-8 \
  && apt-get autoremove -y \
  && apt-get clean -y \
  && rm -rf /var/lib/apt/lists/* \
  && rm -rf /var/cache/apt/archives/*

ENV LANG="en_US.UTF-8" \
  LC_ALL="en_US.UTF-8" \
  PIP_DISABLE_PIP_VERSION_CHECK=1

ARG INSTALL_CERTS=
COPY docker/install-certs.sh /tmp/install-certs.sh
RUN /tmp/install-certs.sh

# The downloads below map TARGETARCH (amd64 or arm64), which BuildKit and
# Podman set, to the name each project uses, and stop on any other value.
ARG TARGETARCH

# used by scorch
ARG GLOW_VERSION=3.0.0
ARG GLOW_SHA256_AMD64=13e05e4b2acc18d2aee44291aefe6325b077ec321b631a0cfa780e8e3bc33f78
ARG GLOW_SHA256_ARM64=810c39f4691feb75e675a5f5f54b9fa091354e7599d9cf9c9fc9b97e47a99759
RUN case "${TARGETARCH}" in \
    amd64) glow_arch=x86_64 glow_sha256="${GLOW_SHA256_AMD64}" ;; \
    arm64) glow_arch=arm64 glow_sha256="${GLOW_SHA256_ARM64}" ;; \
    *) echo "unsupported TARGETARCH for glow: '${TARGETARCH}'" >&2; exit 1 ;; \
  esac \
  && wget --progress=dot:giga -O glow.tgz \
  "https://github.com/charmbracelet/glow/releases/download/v${GLOW_VERSION}/glow_${GLOW_VERSION}_Linux_${glow_arch}.tar.gz" \
  && echo "${glow_sha256}  glow.tgz" | sha256sum -c - \
  && tar -xzf glow.tgz --strip-components=1 "glow_${GLOW_VERSION}_Linux_${glow_arch}/glow" \
  && mv glow /usr/local/bin/glow \
  && rm glow.tgz

# used by scorch
ARG FILEBEAT_VERSION=7.17.29
ARG FILEBEAT_SHA512_AMD64=9dedc942dd2c8cc1ae2b3728b130e68d9bf82e91b1815f25d4bf3249ddba3916ebb8c0dc0b7f6e9d9d65edb3f9ece0dba166b7d9e61ec625e71430aafede544d
ARG FILEBEAT_SHA512_ARM64=ac30514a352d1649b62c31df1d44ed11cdaf3ec5e47b612971216a3a9fcc3fd494f49f07a5152d6723475006bcb488f23c5054dfe225d294e6ecab73b358e730
RUN case "${TARGETARCH}" in \
    amd64) filebeat_sha512="${FILEBEAT_SHA512_AMD64}" ;; \
    arm64) filebeat_sha512="${FILEBEAT_SHA512_ARM64}" ;; \
    *) echo "unsupported TARGETARCH for filebeat: '${TARGETARCH}'" >&2; exit 1 ;; \
  esac \
  && wget --progress=dot:giga -O filebeat.deb \
  "https://artifacts.elastic.co/downloads/beats/filebeat/filebeat-${FILEBEAT_VERSION}-${TARGETARCH}.deb" \
  && echo "${filebeat_sha512}  filebeat.deb" | sha512sum -c - \
  && dpkg -i filebeat.deb \
  && rm filebeat.deb

# needed to build Kali images with phenix
RUN wget --progress=dot:giga https://archive.kali.org/archive-keyring.gpg -O /usr/share/keyrings/kali-archive-keyring.gpg

# vmdb2 runs as root during image builds, so it is pinned to a reviewed commit
# that an upstream force-push cannot change. Override VMDB2_REF to try another.
ARG VMDB2_REF=1826b99a36b1c0201c0eedefb1974f3f5abb5ea4
RUN git clone https://gitlab.com/glattercj/vmdb2 /opt/vmdb2 \
  && git -C /opt/vmdb2 checkout --quiet --detach "${VMDB2_REF}" \
  && ln -s /opt/vmdb2/vmdb2 /usr/bin/vmdb2

# Allow the use of PyPI mirrors via build args
ARG PIP_INDEX_URL="https://pypi.org/simple"

# Do this before installing phenix-apps so minimega package is latest version
COPY --from=minimega /opt/minimega/lib /tmp/minimega
RUN python3 -m pip install --break-system-packages --no-cache-dir /tmp/minimega

# Install the Python apps (src/python). The build writes into its source
# directory, so it runs on a copy; the bind mounts stay read-only. The
# opcexport files from opcassets and the LICENSE of the repository go into the
# copy, so the package has them. /tmp/minimega is in the command because
# --ignore-installed takes each dependency that it does not name from PyPI.
# The package gets the phenix version from a release tag (v, then digits and
# dots). The copy has no git data, so another tag gives version 0.0.0.dev0.
ARG PHENIX_TAG
RUN --mount=type=bind,source=src/python,target=/tmp/phenix-apps-src \
  --mount=type=bind,from=opcassets,source=/assets,target=/tmp/opcexport-assets \
  --mount=type=bind,source=LICENSE,target=/tmp/phenix-license \
  cp -r /tmp/phenix-apps-src /tmp/phenix-apps \
  && cp /tmp/phenix-license /tmp/phenix-apps/LICENSE \
  && cp /tmp/opcexport-assets/* /tmp/phenix-apps/phenix_apps/apps/scorch/opcexport/ \
  && case "${PHENIX_TAG#v}" in \
    "${PHENIX_TAG}" | "" | *[!0-9.]*) ;; \
    *) export SETUPTOOLS_SCM_PRETEND_VERSION_FOR_PHENIX_APPS="${PHENIX_TAG#v}" ;; \
  esac \
  && python3 -m pip install --break-system-packages --ignore-installed --no-cache-dir /tmp/minimega /tmp/phenix-apps \
  && rm -rf /tmp/phenix-apps

# Copy binaries from the build stages
COPY --from=gobuilder /phenix/src/go/bin/phenix-app-mirror /usr/local/bin/phenix-app-mirror
COPY --from=gobuilder /phenix/bin/phenix   /usr/local/bin/phenix

COPY --from=gobuilder /phenix/src/go/bin/phenix-tunneler-* /opt/phenix/downloads/tunneler/
COPY --from=websharkbuilder /opt/webshark /opt/phenix/webshark

# Update GitHub workflow config to change the minimum version of minimega
# required for use with phenix.
ARG   MM_MIN_REV=latest
ARG   PHENIX_COMMIT
LABEL gov.sandia.phenix.minimega-min-revision="ghcr.io/sandia-minimega/minimega:${MM_MIN_REV}" \
  org.opencontainers.image.revision="${PHENIX_COMMIT}"

# `pip install --user` in the container installs apps under base-dir.apps, on
# the /phenix volume: scripts in /phenix/apps/bin, packages in /phenix/apps/lib.
# phenix finds the scripts there without PATH, so pip does not warn about PATH
# (pip reads 0 as --no-warn-script-location).
ENV PYTHONUSERBASE=/phenix/apps \
  PIP_BREAK_SYSTEM_PACKAGES=1 \
  PIP_NO_WARN_SCRIPT_LOCATION=0

WORKDIR /opt/phenix

# No HEALTHCHECK: most commands run from this image serve no UI. The UI's
# check, `phenix healthcheck`, is set in docker-compose.yml and podman/pod.yml.

CMD ["phenix", "help"]
