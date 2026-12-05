# Image config and build internals

## Contents

- [Config document](#config-document)
- [What `create` adds](#what-create-adds)
- [What a build runs](#what-a-build-runs)
- [Output files](#output-files)
- [Building from your own `.vmdb`](#building-from-your-own-vmdb)

## Config document

Image configs are in the phenix store. `phenix config get image/<name>` prints
one, and `phenix image edit <name>` changes it. The field reference is
<https://phenix.sceptre.dev/latest/schema/>.

```yaml
apiVersion: phenix.sandia.gov/v1
kind: Image
metadata:
  name: foo
spec:
  variant: minbase            # minbase or mingui
  release: noble              # debootstrap release name
  format: qcow2               # raw or qcow2
  size: 10G                   # a number and M or G
  mirror: http://us.archive.ubuntu.com/ubuntu
  compress: false             # qemu-img convert -c; no effect on raw
  ramdisk: false              # also write <name>.kernel and <name>.initrd
  skip_default_packages: false
  no_virtuals: false          # true: scripts get no /proc, /sys, /dev, /run, or DNS
  components: [main, restricted, universe, multiverse]
  packages: [curl, vim]
  overlays: [/phenix/images-src/overlays/foo]   # absolute paths, copied onto /
  kernel: [net.ifnames=0]     # replaces the default kernel parameters
  script_order:               # the scripts run in this order
    - POSTBUILD_APT_CLEANUP
    - POSTBUILD_NO_ROOT_PASSWD
    - POSTBUILD_PHENIX_HOSTNAME
    - POSTBUILD_PHENIX_BASE
    - /phenix/images-src/scripts/foo.sh
  scripts:                    # name to script contents
    POSTBUILD_APT_CLEANUP: |
      apt clean || apt-get clean || echo "unable to clean apt cache"
    /phenix/images-src/scripts/foo.sh: |
      set -ex
      apt-get install -y --no-install-recommends nginx
```

A script name is the path or URL given to `--scripts`. Only a name in
`script_order` runs. `phenix image update` drops a `script_order` name that has
no `scripts` entry, and adds a `scripts` entry that is missing from
`script_order` (and is a file on disk) at the end.

## What `create` adds

`create` fills these in once. `edit`, `append`, and `remove` do not calculate
them again.

Default packages (not with `--skip-default-pkgs`): `curl`, `ethtool`, `ncat`,
`net-tools`, `openssh-server`, `rsync`, `ssh`, `tcpdump`, `tmux`, `vim`, `wget`.

The release family decides the rest. `--skip-default-pkgs` does not remove
these packages.

| Family (exact `release` name) | `minbase` packages | More for `mingui` | Components | Mirror when `--mirror` is not given |
|---|---|---|---|---|
| Debian: `jessie`, `stretch`, `buster`, `bullseye`, `bookworm`, `trixie`, `forky` | `dbus`, `gpg`, `initramfs-tools`, `linux-image-amd64`, `linux-headers-amd64`, `locales` | `wmctrl`, `xdotool`, `xfce4`, `xfce4-terminal` | `main contrib non-free non-free-firmware` | `http://ftp.us.debian.org/debian` |
| Kali: `kali`, `kali-dev`, `kali-rolling`, `kali-last-snapshot`, `kali-bleeding-edge` | `linux-image-amd64`, `linux-headers-amd64`, `default-jdk` | `kali-desktop-xfce`, `wmctrl`, `xdotool` | `main contrib non-free non-free-firmware` | `http://http.kali.org/kali` |
| Ubuntu: every other name | `linux-image-generic`, `linux-headers-generic` | `wmctrl`, `xdotool`, `xubuntu-desktop` | `main restricted universe multiverse` | `http://us.archive.ubuntu.com/ubuntu` |

An explicit `--mirror` or `--components` is stored as given. The build passes
release `kali` to debootstrap as `kali-rolling`.

`create` also adds these scripts, in this order, before the `--scripts`
entries:

| Script | Effect |
|---|---|
| `POSTBUILD_GUI` (`POSTBUILD_KALI_GUI` on Kali) | `mingui` only: lightdm root autologin, xfce theme, fixed resolution |
| `POSTBUILD_APT_CLEANUP` | `apt clean` |
| `POSTBUILD_NO_ROOT_PASSWD` | Empty root password; SSH permits root and empty passwords |
| `POSTBUILD_PHENIX_HOSTNAME` | Hostname `phenix`, `/etc/hosts`, MOTD |
| `POSTBUILD_PHENIX_BASE` | `miniccc.service` (for `/opt/minimega/bin/miniccc`), `phenix.service`, `/usr/local/bin/phenix-start.sh`, `/etc/phenix/startup/` |

## What a build runs

`build` renders `<out>/<name>.vmdb` and runs:

```text
vmdb2 <out>/<name>.vmdb --output <out>/<name> --rootfs-tarball <out>/<name>.tar
```

`-v` adds `-v`, and `-x` adds `-v --log <out>/<name>.log`. `--dry-run` renders
the file and prints the command. The rendered steps, in order:

1. `mkimg`: a raw image of `size`.
2. `mklabel: msdos`, one `primary` partition for the whole disk, `kpartx`,
   `mkfs: ext4`, `mount`.
3. `unpack-rootfs`: unpacks `<name>.tar` when the file exists.
4. `debootstrap` with the release, mirror, and components. Skipped when the
   tarball was unpacked.
5. `virtual-filesystems` (not with `no_virtuals`): mounts `/proc`, `/dev`,
   `/dev/pts`, `/dev/shm`, `/run`, `/sys`, and `/sys/fs/cgroup`, and copies the
   `/etc/resolv.conf` of the host into the chroot for the build.
6. `chroot`: sets the apt sources to `mirror+file:`. If a download fails, apt
   then tries the distribution's own mirrors. Only for apt 1.6 or later and an
   `http(s)` mirror that is not `ubuntu-ports`.
7. `apt: install` of `packages`. Skipped when the tarball was unpacked.
8. `cache-rootfs` (only with `--cache`): writes `<name>.tar` if it is missing.
9. `copy-dir: /` for each overlay.
10. `chroot` with all scripts in one `shell:` block.
11. `chroot` (only with step 6): puts the image mirror back in the apt sources.
12. `fstab`, `grub: bios` (with `kernel` as its parameters when set), and
    `ramdisk` when set.

## Output files

For `phenix image build -o <dir> <name>`:

| File | When |
|---|---|
| `<name>.qc2` | `format: qcow2`. `compress` does not change the name. |
| `<name>` | `format: raw` |
| `<name>.vmdb` | Always |
| `<name>.tar` | Written with `--cache` when missing; used whenever it exists |
| `<name>.log` | With `-x` |
| `<name>.kernel`, `<name>.initrd` | With `ramdisk: true` |

The schema also accepts `vmdk`, `vdi`, and `vhdx`. With `compress` their output
is `<name>_c` with no extension; without it, the conversion writes onto the raw
file. Convert the `.qc2` instead.

`<name>.qc2` is ready for a topology when `-o` is the minimega files directory
(`/phenix/images` in the Docker Compose deployment). Move the `.tar`, `.vmdb`,
and `.log` files out to keep that directory clean.

## Building from your own `.vmdb`

The template always makes an msdos label, one ext4 partition, and BIOS grub.
For UEFI or another layout, render the file with `--dry-run`, and edit it (the
vmdb2 documentation has the steps, such as `grub: uefi` with an EFI partition).
Save the edited file under another name: `phenix image build <name>`, also with
`--dry-run`, writes `<name>.vmdb` again. Then build the file:

```bash
phenix image build -o /phenix/images -x /phenix/images/foo-uefi.vmdb
```

The image name is the file name without its extension. `--cache` has no effect
on a `.vmdb` argument: add a `cache-rootfs` step to the file yourself.
