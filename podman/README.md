# Podman Usage

This directory contains a Kubernetes pod configuration that can be used to run
phenix and minimega using Podman. The image is built from the same
`docker/Dockerfile` that Docker uses.

## Usage

First, build the phenix image with Podman from the repository root.

> NOTE: If you don't have `/etc/sub*id` configured for your user to run Podman
> in rootless mode, then you will need to run the following command as root.

```text
podman build -f docker/Dockerfile -t phenix .
```

> NOTE: On an arm64 host, use a Podman version later than 4.9. Podman 4.9
> builds the later stages for amd64, because the minimega stage is pinned to
> amd64.

Next, run the `headnode` pod with Podman.

> NOTE: The following command must be run as root since the pod is configured to
> run privileged containers and use host networking.

```text
podman play kube podman/pod.yml
```

## Health Checks

`pod.yml` gives the phenix container a liveness probe (`phenix healthcheck`),
which Podman uses as its health check. To run the checks by hand:

```text
podman healthcheck run headnode-phenix && echo healthy
podman exec headnode-phenix phenix healthcheck --ready
```

`docker/Dockerfile` itself sets no `HEALTHCHECK`, so containers that run other
phenix commands have no check. See the
[health checks documentation](https://phenix.sceptre.dev/latest/health/).

## Aliases

Aliases for `phenix` and `mm` can be created similar to how they were done for
Docker.

```text
alias mm="podman exec -it headnode-minimega /opt/minimega/bin/minimega -e"
alias phenix="podman exec -it headnode-phenix phenix"
```
