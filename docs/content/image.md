# Virtual Disk Images Management

Disk images are built only with the command line binary. The
[Disks](disks.md) page of the web UI lists the images the phēnix server has,
both in the minimega files directory (and its folders) and wherever a topology
points to them. It can snapshot, clone, rename, download, upload and delete the
images in the files directory; images outside it are listed but not changed.

Click the `In use` count above the table to show only the images in use.
Click it again, or click the `X` beside the search box, to show all images.

If the file of an image is a symbolic link (symlink), the Disks page shows
`Symlink to` and the target of the link under the name of the image. The
details card of the image also shows the target. A relative target is relative
to the folder of the image. The table of `phenix disk list` shows the target
after the path, for example `link.qc2 -> win/win10.qc2`.

Before it deletes an image, phēnix checks for images that it backs and for
experiments that use it. If it finds any, the Disks page lists them, and you can
cancel or select **Delete anyway**.

## Listing disk images

```shell
phenix image list
```

## Creating a disk image

The [`vmdb2` utility](https://gitlab.com/glattercj/vmdb2) is required -- in path
-- to create the disk images. This utility is included with the phenix Docker image.

```shell
phenix image create <image-name>
```

The `phenix image create --help` will output:

```text
Create a disk image configuration

  Used to create a virtual disk image configuration from which to build
	an image.

	When specifying the --size option, the following units can be used:

	M - Megabytes
	G - Gigabytes

Usage:
  phenix image create <image name> [flags]

Examples:

  phenix image create <image name>
  phenix image create --size 2G --variant mingui --release noble --compress --overlays foobar --packages foo --scripts bar <image name>

Flags:
  -l, --components string    List of components from the mirror to download packages from (separated by comma)
  -c, --compress             Compress image after creation (does not apply to raw image)
  -f, --format string        Format of disk image (default "qcow2")
  -h, --help                 help for create
  -k, --kernel-args string   List of parameters which grub will pass to the Linux kernel (e.g. 'net.ifnames=0','consoleblank=0'); separated by comma). Warning: each comma starts a new parameter, so a value with a comma, such as console=ttyS0,115200n8, is split, which can make the build fail.
  -m, --mirror string        Debootstrap mirror (must match release) (default "http://us.archive.ubuntu.com/ubuntu")
      --no-virtuals          Don't add virtual filesystem mounts to chroot before executing scripts when running vmdb2 (default is 'false')
  -O, --overlays string      List of overlay names (include full path; separated by comma)
  -P, --packages string      List of packages to include in addition to those provided by variant (separated by comma)
  -R, --ramdisk              Create a kernel/initrd pair in addition to a disk image
  -r, --release string       OS release codename (default "noble")
  -T, --scripts string       List of scripts to include in addition to the defaults (include full path; separated by comma)
  -s, --size string          Image size to use (default "10G")
      --skip-default-pkgs    Skip default packages typically included in all builds
  -v, --variant string       Image variant to use (default "minbase")
```

The `vmdb2` configuration file can be read by running the following command:

```shell
phenix cfg get image/<image-name>
```

## Building a disk image

Building a disk image requires an existing configuration in the store
(i.e., the `create` command should be run first to create a configuration);
running `phenix image build --help` will output:

```text
Build a virtual disk image

  Used to build a new virtual disk using an existing configuration; vmdb2 must
  be in path.

Usage:
  phenix image build <configuration name> [flags]

Examples:

  phenix image build <configuration name>
  phenix image build --very-verbose --output </path/to/dir/>

Flags:
  -c, --cache           Cache rootfs as tar archive
      --dry-run         Do everything but actually call out to vmdb2
  -h, --help            help for build
  -o, --output string   Specify the output directory for the disk image to be saved to
  -v, --verbose         Enable verbose output
  -x, --very-verbose    Enable very verbose output, additionally writes output log file to <image name>.log
```

The build makes a `vmdb2` config file from the image config, then runs
`vmdb2` with it. The default output folder is the current directory.

```mermaid
flowchart LR
    create[phenix image create] --> config[(Image config in the store)]
    config -->|phenix image build| vmdb["vmdb2 config file (.vmdb)"]
    vmdb --> vmdb2[vmdb2]
    vmdb2 --> disk["Disk image in the output folder (qcow2 by default)"]
```

## Miscellaneous Commands

### append

The disk image management tool will allow you to add packages, overlays,
and scripts to existing configurations using the `append` command.
Command usage is:

```shell
phenix image append <configuration-name> [flags]
```

Flags are for the overlays, packages, and scripts that you want to append.

### create-from

Run this command if you have an existing configuration that you would like
to use as the base to create a new configuration from. The usage involves
referencing the existing configuration, the new configuration name, and
then additional packages, overlays, and scripts.

```shell
phenix image create-from <existing-configuration> <new-configuration> [flags]
```

Flags are for the overlays, packages, and scripts that you want to add to
the new configuration.

### delete

```shell
phenix image delete <image-name>...
```

You can give more than one name. If one can't be deleted, the command keeps
going with the rest, then exits with an error that lists each failure. Add
`--dry-run` to see which configurations it would delete.

A name can contain the wildcard `*`, which matches zero or more characters.
Other characters, such as `?` and `[`, match only themselves. Put quotation
marks around a pattern. If you do not, zsh stops with "no matches found", and
bash can change the pattern to the names of local files.

```shell
phenix image delete 'cm-*' --dry-run
phenix image delete 'cm-*'
```

Before phenix deletes the configurations that a pattern selects, it shows
their names and their count. The pattern `'*'` selects all image
configurations. Another pattern that selects no configuration is an error.

An alternative could be to use the configuration management tool.

```shell
phenix cfg delete image/<image-name>
```

### remove

The `remove` command will allow you to remove any packages, overlays,
and scripts from an existing image configuration.

```shell
phenix image remove <configuration-name> [flags]
```

Flags are for the overlays, packages, and scripts that you want to remove.

### update

This `update` command is used to update the script on an existing image
configuration. The path to a script is tracked in the code. The image
configuration gets updated with the script in the path; if no changes were
made no harm. If the path no longer exists, phenix will leave the
configuration alone.

```shell
phenix image update <configuration-name>
```

The scripts keep their order. `update` doesn't add or remove scripts or change
packages or overlays; use `append` or `remove` for that.

## Kali Image

The Docker image for phenix includes everything needed to build a Kali image. If
phenix is installed locally, the following will be needed to create and build a
Kali image.

To build a Kali release on a non-Kali (but still Debian-based) operating system,
the following steps must be taken to prepare the host (Debian-based) OS first.
These steps are based on the official Kali documentation located at:

<https://www.kali.org/tutorials/build-kali-with-live-build-on-debian-based-systems/>.

1. Download and install the latest version of the Kali archive keyring package.
   At time of writing, the latest version was 2025.3.

```shell
wget http://http.kali.org/kali/pool/main/k/kali-archive-keyring/kali-archive-keyring_2025.3_all.deb
sudo dpkg -i kali-archive-keyring_2025.3_all.deb
```

2. Next, create the `debootstrap` build script for Kali, based entirely off the
   existing Debian Sid build script. Note that the following commands will
   likely need to be run as root.

```shell
cd /usr/share/debootstrap/scripts
sed -e "s/debian-archive-keyring.gpg/kali-archive-keyring.gpg/g" sid > kali
ln -s kali kali-rolling
```

At this point, you should be able to build a Kali release with `phenix image`.

## See Also

* [phenix image](cli/image.md): every image command and flag.
* [Image](configuration.md#image): the Image config that a build reads.
* [Disks](disks.md): manage the built images from the web UI.
* [Troubleshooting](troubleshooting.md#phenix-image-build-fails-before-or-in-debootstrap): when a build fails.
