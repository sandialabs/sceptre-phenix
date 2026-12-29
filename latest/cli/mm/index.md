# phenix mm

Every command on this page also accepts the [global flags](https://phenix.sceptre.dev/latest/cli/#options).

## phenix mm

Send commands, or attach, to minimega

### Synopsis

```text
Send commands, or attach, to minimega

  Sends a command to minimega and prints the response, or attaches to the
  interactive minimega console. Exits non-zero if minimega reports an error.

  Flags must come before the minimega command. Everything after the first
  minimega argument, including arguments that start with "-", is passed to
  minimega unchanged, and arguments are quoted for minimega as needed. A
  single argument is sent as-is, so a whole command written in minimega's own
  syntax can be passed as one quoted string.
```

```text
phenix mm <minimega args>... [flags]
```

### Examples

```text
phenix mm vm info
phenix mm -n <experiment name> vm info
phenix mm -n <experiment name> cc exec ls -a
phenix mm -n <experiment name> "vm info"
phenix minimega -a -n <experiment name>
```

### Options

```text
  -a, --attach             Attach to minimega console instead of sending commands
  -h, --help               help for mm
  -n, --namespace string   Default minimega namespace to use
```

## See Also

- [minimega](https://phenix.sceptre.dev/latest/minimega/index.md): how phēnix uses minimega.
