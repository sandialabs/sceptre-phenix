# phenix disk

Every command on this page also accepts the [global flags](https://phenix.sceptre.dev/latest/cli/#options).

## phenix disk

Disk image file management

### Synopsis

```text
Disk image file management

  Lists, inspects and changes the disk images in the minimega files
  directory, as the Disks page of the web UI does. A disk is a path relative
  to the minimega files directory, or an absolute path inside it. The
  commands run in the CLI process, and do not need phenix ui to run.
```

```text
phenix disk [flags]
```

### Options

```text
  -h, --help   help for disk
```

## phenix disk checksum

Print the SHA-256 checksum of a disk image

### Synopsis

```text
Print the SHA-256 checksum of a disk image

  Reads the whole image, which can take a long time for a large image. The
  output has the format of sha256sum: the checksum, two spaces and the path.
  -o json and -o yaml print the body of GET /disks/checksum.
```

```text
phenix disk checksum <disk> [flags]
```

### Options

```text
  -h, --help            help for checksum
  -o, --output string   Output format (table, json, yaml) (default "table")
```

## phenix disk clone

Copy a disk image to a new file

### Synopsis

```text
Copy a disk image to a new file

  <new> is as for phenix disk snapshot, but the copy keeps the format of
  <disk>, so it gets the extension of <disk>. A name with the extension of
  another image format is refused. The copy never replaces a file. The
  command prints the path of the copy.
```

```text
phenix disk clone <disk> <new> [flags]
```

### Options

```text
  -h, --help   help for clone
```

## phenix disk commit

Write a disk image into its backing image

### Synopsis

```text
Write a disk image into its backing image

  Both images must be inside the minimega files directory. All images backed
  by the backing image then see the changes.
```

```text
phenix disk commit <disk> [flags]
```

### Options

```text
      --dry-run   Show what the command would change, and change nothing
  -h, --help      help for commit
```

## phenix disk delete

Delete a disk image

### Synopsis

```text
Delete a disk image

  Refuses an image that other images use as their backing image, or that
  experiments use, and names them. Give --force to delete it anyway: those
  images and experiments then cannot start.
```

```text
phenix disk delete <disk> [flags]
```

### Options

```text
      --dry-run   Show what the command would change, and change nothing
      --force     delete the image even when other images or experiments use it
  -h, --help      help for delete
```

## phenix disk details

Show what phenix reads from a disk image

### Synopsis

```text
Show what phenix reads from a disk image

  Shows the format, sizes, header, partitions and file systems of the image,
  the images backed by it, and the VMs whose drives use it, as the details
  card of the Disks page does. The image must be in the disk list. -o json
  and -o yaml print the body of GET /disks/details.
```

```text
phenix disk details <disk> [flags]
```

### Options

```text
  -h, --help            help for details
  -o, --output string   Output format (table, json, yaml) (default "table")
```

## phenix disk list

Display a table of disk images

### Synopsis

```text
Display a table of disk images

  Lists the images in the minimega files directory, and the images that the
  experiments' topologies use. With --experiment, the topology images are
  only those of that experiment. -o json and -o yaml print each image with
  the fields of GET /disks. When the file of an image is a symlink, the
  Path column also shows its target: link.qc2 -> win/win10.qc2.
```

```text
phenix disk list [flags]
```

### Examples

```text
# Every VM and ISO image
phenix disk list --type vm,iso

# The images of one experiment, inspected again
phenix disk list --experiment exp1 --refresh
```

### Options

```text
  -e, --experiment string   only the topology images of this experiment
  -h, --help                help for list
  -o, --output string       Output format (table, json, yaml) (default "table")
      --refresh             inspect every image again, not from the cache
      --type string         only images of these kinds, separated by commas (vm, container, iso, unknown)
```

## phenix disk rebase

Change the backing image of a disk image

### Synopsis

```text
Change the backing image of a disk image

  Without --unsafe, qemu writes into <disk> the differences between the old
  and the new backing chains, so both chains must stay in the minimega files
  directory. With --unsafe, only the name of the backing image changes: use
  it only when the new backing image holds the same data. Give --independent
  in place of <backing> to copy all data into <disk> and remove its backing
  image. That copy is necessary, so --independent does not work with --unsafe.
```

```text
phenix disk rebase <disk> [<backing>] [flags]
```

### Examples

```text
# Rebase onto another base image
phenix disk rebase win10-snap.qcow2 win10-base.qcow2

# Make the image independent of its backing image
phenix disk rebase win10-snap.qcow2 --independent
```

### Options

```text
      --dry-run       Show what the command would change, and change nothing
  -h, --help          help for rebase
      --independent   remove the backing image, and copy its data into the image
      --unsafe        change only the backing image name, and copy no data
```

## phenix disk rename

Rename a disk image

### Synopsis

```text
Rename a disk image

  <new> is as for phenix disk clone. The rename never replaces a file. Images
  backed by <disk> and experiments that use it do not change, so check
  phenix disk details first. The command prints the new path.
```

```text
phenix disk rename <disk> <new> [flags]
```

### Options

```text
      --dry-run   Show what the command would change, and change nothing
  -h, --help      help for rename
```

## phenix disk resize

Change the virtual size of a disk image

### Synopsis

```text
Change the virtual size of a disk image

  <size> is an integer followed by one of K, M, G, T, P, E: the new size, or
  with + or - before it, the change in size. A smaller size removes the data
  at the end of the disk. The image must keep all of its data in itself.
```

```text
phenix disk resize <disk> <size> [flags]
```

### Examples

```text
# Add 10 GiB
phenix disk resize win10.qcow2 +10G
```

### Options

```text
      --dry-run   Show what the command would change, and change nothing
  -h, --help      help for resize
```

## phenix disk snapshot

Create a qcow2 snapshot backed by a disk image

### Synopsis

```text
Create a qcow2 snapshot backed by a disk image

  <new> is relative to the folder of <disk>, or absolute, and must be inside
  the minimega files directory. The snapshot gets the .qcow2 extension unless
  <new> ends in .qcow2 or .qc2. The command prints the path of the snapshot.
```

```text
phenix disk snapshot <disk> <new> [flags]
```

### Options

```text
  -h, --help   help for snapshot
```

## See Also

- [Disks](https://phenix.sceptre.dev/latest/disks/index.md): the Disks page, backing chains and image formats.
- [Images](https://phenix.sceptre.dev/latest/image/index.md): how to build a disk image.
