# Build scripts and overlays

## Contents

- [How scripts run](#how-scripts-run)
- [Script order](#script-order)
- [Writing a script](#writing-a-script)
- [Overlays](#overlays)
- [Build time and run time](#build-time-and-run-time)

## How scripts run

phenix joins every script, in `script_order`, into one vmdb2 `chroot` step.
vmdb2 runs that step as `chroot <rootfs> sh -ec "<all scripts>"`, as root,
after debootstrap, after the packages are installed, and after the overlays
are copied.

- The shell is `/bin/sh` (dash). A shebang line is a comment. `[[ ]]`, arrays,
  `source`, `function`, `set -o pipefail`, and `${x^^}` are errors that stop
  the build. But `if [[ ... ]]` does not stop it: the condition is always
  false.
- `-e` is on for the whole block. The first command that fails stops the
  build, also in a script you did not write.
- `exit` ends the whole block, so no later script runs.
- `cd`, variables, exported environment, and started daemons carry into the
  next script.
- phenix removes each empty line from a script. If a heredoc needs one, write
  it with `printf '\n' >> file`.
- `/proc`, `/dev`, `/run`, `/sys`, and `/sys/fs/cgroup` are mounted, and the
  `/etc/resolv.conf` of the host is copied in. So `apt`, downloads,
  `systemctl enable`, and daemons such as `dockerd` work. With
  `no_virtuals: true` the chroot has none of these mounts.
- For most releases, the apt sources name `mirror+file:` in place of the image
  mirror (see [the build steps](image-config.md#what-a-build-runs)). A later
  step puts the mirror back, also in the files that a script adds.
- No experiment data exists at build time: no experiment name, VM name, or
  topology. `DEBIAN_FRONTEND` is not set.

## Script order

`create` puts the built-in scripts first, then the `--scripts` entries from
left to right:

1. `POSTBUILD_GUI` or `POSTBUILD_KALI_GUI` (`mingui` only)
2. `POSTBUILD_APT_CLEANUP`
3. `POSTBUILD_NO_ROOT_PASSWD`
4. `POSTBUILD_PHENIX_HOSTNAME`
5. `POSTBUILD_PHENIX_BASE`
6. your scripts

Your scripts can therefore change the hostname, the root password, and the
systemd units that phenix set. The apt cleanup has already run, so clean the
apt cache in your own script if the size matters.

`append` and `create-from` add a new script at the end. A script that the
config already has keeps its place and gets the new contents. `remove` takes a
script out of `script_order` too. `update` keeps the order. To change the
order, use `phenix image edit <name>`.

## Writing a script

Start with this header:

```sh
#!/bin/sh
set -ex
export DEBIAN_FRONTEND=noninteractive LC_ALL=C PIP_DISABLE_PIP_VERSION_CHECK=1
apt-get update
apt-get install -y --no-install-recommends <packages>
```

- Use `--packages` for plain apt installs. Use a script for other package
  sources, `.deb` or pip installs, service configuration, and users.

- Do not prompt. Add `|| true` to a command that can fail safely:

  ```sh
  useradd --create-home --shell /bin/bash ubuntu || true
  echo 'ubuntu:ubuntu' | chpasswd
  ```

- A daemon can run during the build, for example to pull container images
  into the disk image:

  ```sh
  curl -fsSL https://get.docker.com -o /tmp/get-docker.sh
  sh /tmp/get-docker.sh
  DOCKER_RAMDISK=true /etc/init.d/docker start
  while [ ! -S /var/run/docker.sock ]; do sleep 1; done
  ```

- Behind a proxy, put a script that exports the proxy variables and installs
  the CA certificates first in `--scripts`. The later scripts get its
  environment.

- A script given as a URL is downloaded at `create`, not at build time.

## Overlays

Each `--overlays` entry is an absolute directory path. The build copies the
directory onto `/` of the image before the scripts run. It skips a directory
that does not exist, with no error. Use an overlay for configuration files,
systemd drop-ins, and static files, instead of heredocs in a script.

vmdb2 writes each file and directory as `root:root`, with the source mode and
no write bit for group or other. Executable bits and `0600` stay. Files also
keep setuid and setgid bits.

## Build time and run time

`POSTBUILD_PHENIX_BASE` installs two services:

- `phenix.service` runs each file in `/etc/phenix/startup/` at every boot.
- `miniccc.service` connects to minimega and runs as `root` with `HOME=/root`.
  `cc exec` commands get that environment.

Anything that depends on the experiment (hostname, interfaces, injected files)
goes in `/etc/phenix/startup/`. The phenix apps write those files when the
experiment starts. Do not do that work in a build script.

When a node has the `phenix/startup-via-cc` annotation, or its first drive has
`inject_partition: 0` (usual for LVM images), phenix sends the startup scripts
through miniccc and runs them from `/tmp/miniccc/files` instead. Such an image
also needs miniccc from `inject-miniexe`.
