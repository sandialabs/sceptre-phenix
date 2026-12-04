ARG PHENIX_REPO=sandialabs/sceptre-phenix
ARG PHENIX_BRANCH=main
ARG PHENIX_IMG=ghcr.io/${PHENIX_REPO}/phenix:${PHENIX_BRANCH}

FROM $PHENIX_IMG

# https://docs.docker.com/reference/dockerfile/#understand-how-arg-and-from-interact
ARG PHENIX_REPO
ARG PHENIX_BRANCH

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Install Node.js, which calls the amd64 build x64
ENV NODE_VERSION=24.22.1
ARG TARGETARCH
ARG NODE_SHA256_AMD64=6c172a9ab6718f7b801fb5a7bd486af2ee5e32758086a04b84fcce2aa77095e6
ARG NODE_SHA256_ARM64=dbabf7a1cbf947e6059ffad2c27b80041db97dea1e553b62afdee7f13fca336e
RUN case "${TARGETARCH}" in \
    amd64) node_arch=x64 node_sha256="${NODE_SHA256_AMD64}" ;; \
    arm64) node_arch=arm64 node_sha256="${NODE_SHA256_ARM64}" ;; \
    *) echo "unsupported TARGETARCH for Node.js: '${TARGETARCH}'" >&2; exit 1 ;; \
  esac \
  && wget --progress=dot:giga -O node.txz "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${node_arch}.tar.xz" \
  && echo "${node_sha256}  node.txz" | sha256sum -c - \
  && tar -xJf node.txz -C /usr/local --strip-components=1 --no-same-owner && rm node.txz \
  && ln -s /usr/local/bin/node /usr/local/bin/nodejs

RUN git clone --branch ${PHENIX_BRANCH} https://github.com/${PHENIX_REPO}.git /usr/local/src/phenix \
  && mkdir -p /opt/phenix/web \
  && cp -a /usr/local/src/phenix/src/go/web/public /opt/phenix/web

WORKDIR /usr/local/src/phenix/src/js
RUN npm ci --no-fund --no-audit && npm cache clean --force

# API documentation, rendered with the Redocly version pinned in the cloned
# branch's scripts/api-docs.sh
WORKDIR /opt/phenix/web/public
RUN /usr/local/src/phenix/scripts/api-docs.sh build docs/openapi.yml docs/index.html \
  && npm cache clean --force

COPY phenix-ui-entrypoint.sh /phenix-ui-entrypoint.sh
RUN  chmod +x /phenix-ui-entrypoint.sh

WORKDIR /opt/phenix

ENTRYPOINT ["/phenix-ui-entrypoint.sh"]
