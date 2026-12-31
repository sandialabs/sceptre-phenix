# phēnix development container

A Linux build and test environment for phēnix, for development on macOS or
Windows. It is not the deployment image, which lives in `docker/Dockerfile`.

It has the same Ubuntu, Go, and Node.js versions as `docker/Dockerfile`, the
Python 3.12 that CI uses, and `protoc`. The host Docker socket is mounted, so
`make docker` and `make deb` work from inside the container. When the
container is created, it runs `make install-dev`.

The Debian package is amd64 only. On an arm64 host, such as a Mac with Apple
silicon, set `DOCKER_DEFAULT_PLATFORM=linux/amd64` in the container shell for
`make deb`.

## Start with VS Code

1. Install Docker Desktop, configured for Linux containers, and the VS Code
   [Dev Containers extension](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers).
2. Open the repository root in VS Code. Use the main checkout, not a git
   worktree. The `.git` file of a worktree points to a host path that the
   container does not have, so git and `prek install` fail.
3. Run **Dev Containers: Reopen in Container** from the Command Palette.
4. After changing anything in `.devcontainer/`, run
   **Dev Containers: Rebuild Container**.

The repository is bind-mounted, so edits and generated files stay on the host.

On Windows, clone the repository inside WSL, or set `core.autocrlf=false`
before you clone. With `core.autocrlf=true`, the shell scripts get CRLF line
endings and fail in the container with `env: 'bash\r'`.

## Run checks

```bash
make generate
make test
make check
make build
```

## Networks that intercept TLS

A network can intercept TLS with a CA that the container does not trust. Then
`go mod download`, `npm ci`, and `prek` fail inside the container with
`x509: certificate signed by unknown authority` or `UnknownIssuer`. Export
`INSTALL_CERTS` with a comma-separated list of CA certificate URLs, then
rebuild the container. The build gives it to `docker/install-certs.sh`, the
same helper that the deployment image uses.

```bash
export INSTALL_CERTS=https://example.internal/root-ca.crt
```

## What cannot run in here

Starting experiments, VM lifecycle operations, and `phenix image` builds all
need minimega and KVM. Docker Desktop on macOS does not expose `/dev/kvm` to
containers, so those must run on a Linux host with KVM regardless of this
container.

## Design notes

**Docker outside of Docker.** The host Docker socket is mounted instead of
running a nested daemon. Docker Desktop already runs a Linux VM. A nested
second daemon duplicates image storage and still provides no KVM.

**Published image.** The `devcontainer` workflow builds this `Dockerfile` for
amd64 and arm64. From `main`, it publishes the image as
`ghcr.io/sandialabs/sceptre-phenix/devcontainer:latest`. `cacheFrom` in
`devcontainer.json` names that image, so a local build pulls its layers and
builds only the layers that differ. The `INSTALL_CERTS` step is last in the
`Dockerfile`, so a build with certificates also reuses the earlier layers.
The Docker CLI feature of `devcontainer.json` is still built locally.

**No `GOFLAGS`.** phēnix does not vendor its dependencies. With
`GOFLAGS=-mod=vendor`, every `go` command fails. Leave `GOFLAGS` unset.

**An init process.** `"init": true` starts the container with an init process
that reaps orphaned processes. Without it, the process group tests in
`src/go/util/shell` fail.

**Named volumes for caches.** `/go/pkg/mod`, the Go build cache, and
`src/js/node_modules` live in named volumes rather than on the bind mount.
Bind-mount I/O through VirtioFS is the dominant performance cost on macOS, and
leaving those directories on it makes `npm ci` and Go builds far slower. All
phēnix devcontainers share the two Go cache volumes. Go keys these caches by
content and locks them, so clones can share them safely. Each devcontainer
gets its own `node_modules` volume, because `npm ci` in one clone replaces the
packages of all clones that share the volume.

`src/go/bin`, `examples/.venv`, and `docs/.venv` also live in named volumes, one
for each devcontainer. They hold tools and Python environments that `make`
builds for one OS. On the bind mount, the host and the container run each
other's binaries.

`initializeCommand` makes the mount folders in the checkout before the container
starts. Otherwise, Docker on a Linux host makes them as root, and builds on the
host cannot write to them.

**Root access to the host Docker.** The `ubuntu` user has passwordless `sudo`,
and the container can use the host Docker socket. Each process in the
container, such as a coding agent or an npm install script, can start
containers on the host with root access. Open only trusted code in it.

**Pinned versions.** Dependabot updates the Go patch release in
`docker/Dockerfile` and in this `Dockerfile`. Change the other Go and Node.js
versions by hand, in all of these places at the same time:

- Go minor release:
  - The `golang` image tags in `docker/Dockerfile` and
    `.devcontainer/Dockerfile`.
  - `GO_VERSION` in the `ci`, `e2e`, `fuzz`, `lint`, `security`, and `stress`
    workflows.
  - For a new minimum Go version, also `default_language_version.golang` in
    `prek.toml`, `src/go/prek.toml`, and `examples/go/prek.toml`.
  - For a new minimum Go version, also the `go` line in `src/go/go.mod` and
    `examples/go/go.mod`, and the requirements in `README.md`.
  - For a new minimum Go version, also the `gomod` version limits in
    `.github/dependabot.yml`.
  - For a Go release with a new Unicode version, also `caseTableUnicode` in
    `src/go/types/builder/case_test.go`. Then run `make generate` in `src/go`,
    which writes the Builder's copies of Go's case mapping. The tests of those
    copies skip, and do not fail, while the two versions differ.
- Node.js release:
  - The `node` image tags in `docker/Dockerfile` and
    `.devcontainer/Dockerfile`.
  - `NODE_VERSION` and `NODE_SHA256` in `docker/jit/Dockerfile`.
  - For a new major release, also `NODE_VERSION` in the `ci`, `e2e`,
    `frontend`, `lint`, and `security` workflows, and `node-version` in the
    `docs` workflow.
  - For a new major release, also `src/js/.nvmrc`, `engines` in
    `src/js/package.json`, and the requirements in `README.md`.
- For a new minimum version, also each other text that names it. Find them
  with `git grep -niE 'go 1\.[0-9]+|node(\.js)?[ @][0-9]{2}'`.

`make install-dev` installs the other tools at the versions that the repository
pins: prek, golangci-lint, `mockgen`, and `protoc-gen-go`.

`devcontainer-lock.json` pins the version and digest of the Docker CLI feature.
To update it, run `devcontainer upgrade --workspace-folder .`.

**No agent or editor tooling.** Keep personal tools (shell settings, coding
agents) in dotfiles or an untracked local devcontainer configuration rather
than in this image.
