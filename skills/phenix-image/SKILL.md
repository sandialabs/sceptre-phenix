---
name: phenix-image
description: 'Builds and debugs phēnix (phenix) VM disk images with `phenix image` and vmdb2. Use when creating or editing an Image config, writing image build scripts or overlays, choosing a release, variant, or format, injecting miniccc, minirouter, or protonuke into a disk, or when the vmdb2, debootstrap, apt, or script step of an image build fails.'
license: GPL-3.0-only
---

# phenix image building

`phenix image` builds amd64 Linux disk images for Ubuntu, Debian, and Kali. It
renders a stored `Image` config to `<name>.vmdb`, then
[vmdb2](https://gitlab.com/glattercj/vmdb2) (a phenix fork) runs debootstrap,
apt, the overlays, and the scripts, and writes `<name>.qc2`. Make Windows and
RPM-based images elsewhere and copy them into the images directory. The web UI
does not build images.

Run `phenix image <subcommand> --help` for flags. This skill holds what the
help does not say. The user guide is <https://phenix.sceptre.dev/latest/image/>.

## Workflow

A build needs root (or a privileged container with `/dev` from the host), free
loop devices, and `vmdb2`, `debootstrap`, `qemu-img`, `kpartx`, and `parted` on
`PATH`. The phenix container has all of them. Elsewhere, `phenix doctor`
reports each missing tool except `parted`. The arm64 phenix image cannot build images.

In a container deployment, run each command as `docker exec phenix phenix image
...`. Script, overlay, and `-o` paths resolve inside the phenix container, and
only `/phenix` is shared with the host, so give absolute paths under `/phenix`.

```bash
# 1. Store the config. Script contents are copied into it; overlay paths are stored.
phenix image create -r noble -v mingui -s 20G -P nginx,jq \
  -O /phenix/images-src/overlays/foo -T /phenix/images-src/scripts/foo.sh foo

# 2. Build. -c keeps foo.tar (the rootfs cache), -x writes foo.log.
phenix image build -o /phenix/images -c -x foo

# 3. Add the minimega agent (minimega must be running). Get the binary with:
#    docker cp minimega:/opt/minimega/bin/miniccc /phenix/
phenix image inject-miniexe /phenix/miniccc /phenix/images/foo.qc2

# 4. Use it in a topology: hardware.drives[].image: foo.qc2
```

vmdb2 prints almost nothing until it fails, so build with `-x` and follow
`<out>/<name>.log`. The output directory needs room for the raw image of
`--size`, the converted copy, and `<name>.tar`.

Inspect and check:

```bash
phenix config get image/foo                         # packages, overlays, scripts, script_order
phenix image build --dry-run -o /phenix/images foo  # render foo.vmdb, print the vmdb2 command
# qemu-img and guestfish are in the phenix container too (docker exec phenix ...).
qemu-img info /phenix/images/foo.qc2
guestfish --ro -a /phenix/images/foo.qc2 -i ls /usr/local/bin  # miniccc is there after step 3
```

Change a config with `phenix image append` or `remove` (`-P`, `-T`, `-O`),
`update`, or `edit`. For a clean rebuild, run `phenix image delete <name>`,
remove `<out>/<name>.{tar,vmdb,log,qc2}`, and create it again.

## Gotchas

None of these gives an error message.

- **A script is a copy.** `create`, `append`, and `create-from` copy each
  script into the config. After you edit a script file, run
  `phenix image update <name>`, or the build uses the old copy. `update`
  rereads only scripts whose path exists where phenix runs, and keeps their
  order. Overlays are different: the config holds their paths, and each build
  reads the directories.
- **`<out>/<name>.tar` is always reused.** When the file exists, vmdb2 unpacks
  it and skips debootstrap and apt, with or without `-c`. Release, mirror, and
  package changes then do nothing. Delete the file to bootstrap again.
- **The build puts no miniccc in the image.** It writes only a
  `miniccc.service` unit. A VM from that image never checks in to minimega
  until `inject-miniexe` adds the binary. Each build makes a new image, so
  inject again after each build.
- **Without `-o /phenix/images`, the image is lost.** `-o` defaults to the
  current directory, and the working directory of the phenix container
  (`/opt/phenix`) is not shared with the host.
- **All scripts run as one `sh -ec` block in the chroot.** The shell is dash,
  so bash syntax fails. The first failing command stops the build, `exit`
  skips every later script, and `cd` and variables carry into the next script.
  phenix removes empty lines. Your scripts run after the built-in `POSTBUILD_*`
  scripts. See [references/scripts.md](references/scripts.md).
- **A release that is not on the Debian or Kali list is built as Ubuntu.**
  `create` takes the mirror, the components, and the kernel packages from the
  family of the release, so a release on a list needs no `--mirror`. The lists
  are exact names: Debian is `jessie stretch buster bullseye bookworm trixie
  forky`, and Kali is `kali kali-dev kali-rolling kali-last-snapshot
  kali-bleeding-edge`. Any other release gets the Ubuntu mirror, components,
  and `linux-image-generic`. For such a release, pass the `--mirror` and
  `--components` of its family to `create` (the table in
  [references/image-config.md](references/image-config.md#what-create-adds)
  has the values), then replace the kernel packages:
  `phenix image remove -P linux-image-generic,linux-headers-generic <name>` and
  `phenix image append -P linux-image-amd64,linux-headers-amd64 <name>`.
- **Only `create` chooses the mirror, components, and packages.** A release
  changed later with `edit` keeps the old ones.
- **`--kernel-args` replaces the vmdb2 defaults** (`biosdevname=0 net.ifnames=0
  consoleblank=0 rw`). Give those again with your own:
  `-k net.ifnames=0,biosdevname=0,consoleblank=0,rw,foo=bar`. In a stored
  config, the arguments are the `spec.kernel` list: change it with
  `phenix image edit <name>`, then build again.
- **Build `qcow2` (the default).** Its output is `<name>.qc2`, and `raw` output
  is `<name>`. `vmdk`, `vdi`, and `vhdx` output is not usable: convert the
  `.qc2` with `qemu-img convert` instead.
- **The default `--size` of `10G` is small.** The upstream GUI and Kali images
  use 50G to 80G.
- **`phenix config create <file>` fills in `${NAME}` before it stores the
  file.** That rewrites shell variables in the scripts of an exported Image
  config. Write `$${NAME}` in the file, or change the stored config with
  `phenix image edit`, which does not expand.
- **Short flags change between subcommands.** `-c` is `--compress` on `create`
  and `--cache` on `build`; `-v` is `--variant` on `create` and `--verbose` on
  `build`.
- **`build` reads an argument that contains `.vmdb` as a file.** Keep image
  names to letters, digits, `-`, and `_`.

## References

- [references/scripts.md](references/scripts.md): read before you write or
  review a build script or an overlay. It has the execution model, the script
  order, what the chroot provides, and working patterns.
- [references/image-config.md](references/image-config.md): read to write an
  `Image` config by hand, to see what `create` adds for each release and
  variant (packages, components, mirror, built-in scripts), to follow the
  vmdb2 steps of a build, or to build from your own `.vmdb` (UEFI, another
  partition layout).
- <https://phenix.sceptre.dev/latest/image/#kali-image>: host setup to build
  Kali on a host that is not Kali.
- <https://phenix.sceptre.dev/latest/disks/>: where phenix looks for images and
  how a topology names them.
- <https://github.com/sandialabs/sceptre-phenix-images>: the upstream scripts,
  overlays, and Makefile. Built images:
  `oras pull ghcr.io/sandialabs/sceptre-phenix-images/bennu.qc2:latest`.
- The `phenix` skill covers the rest of the CLI and the configs that use these
  images.

## Troubleshooting

For most failures the CLI prints `Unable to <action> the <name> image (search
error logs for <id>)`. The cause is in the log line above it.

| Message or symptom | Cause and fix |
|---|---|
| `vmdb2 app does not exist in your path` | Run in the phenix container, or install the vmdb2 fork and put `vmdb2` on `PATH`. |
| `getting image config <name> from store` | No config has that name. Check `phenix image list`. |
| `storing image config: config already exists` | `create` does not overwrite. Run `phenix image delete <name>` first. |
| `invalid --size "<value>"` | Give a number and `M` or `G`, such as `10G` or `1.5G`. |
| `must provide an image name as the only argument` | A flag with several values had spaces. Use commas. |
| `variant <x> is not implemented` | The variants are `minbase` and `mingui`. |
| `opening script file: open <path>: no such file or directory` | The `-T` path does not exist where phenix runs (inside the container). |
| `scheme <x> not supported for scripts` | `-T` takes a path, or a `file://`, `http://`, or `https://` URL. |
| `only miniccc, protonuke, and minirouter are supported for Linux`, or `only miniccc.exe and protonuke.exe are supported for Windows` | `inject-miniexe` decides by the file name. Give the binary its real name. |
| `unknown service <x> specified` | `--init-system` is `systemd` or `sysinitv` for Linux. `startup` is for Windows. |
| `E: Invalid Release file`, or debootstrap gets a 404 | The mirror does not hold the release. Set `mirror` and `components` for the release family (see Gotchas). |
| `linux-image-generic has no installation candidate` | The release is not on the Debian or Kali list (see Gotchas). |
| `No such script: /usr/share/debootstrap/scripts/kali-rolling` | The host is not set up for Kali (see References). |
| `[[: not found`, or `Syntax error: "(" unexpected` | A script uses bash syntax. Write it for POSIX `sh`. |
| The build stops and your script shows no error | A script earlier in `script_order` failed. Build with `-x` and read `<name>.log`. |
| `Temporary failure resolving` in a script | The `/etc/resolv.conf` of the host does not work in the chroot, or the config sets `no_virtuals`. |
| `kpartx`, loop device, or mount failures | Run as root or in a privileged container with `/dev` from the host. `phenix doctor` checks this. |
| The VM has `ens3` style interface names, or its console blanks | `--kernel-args` replaced the defaults (see Gotchas). |
