#!/usr/bin/env bash
# Installs the phenix-tunneler build for this Linux or macOS computer. See usage below.
# install-tunneler.ps1 does the same on Windows: keep the options of the two scripts alike.

set -euo pipefail

usage() {
  cat <<'EOF'
Usage: install-tunneler.sh [--url URL | --release TAG] [--dir DIR]

Installs the phenix-tunneler build for this Linux or macOS computer from the
latest phenix release on GitHub, and adds it to the PATH.

  --url URL      Download from the phenix server at URL, not from GitHub
  --release TAG  Download the GitHub release TAG, not the latest one
  --dir DIR      Install in DIR, and do not change the PATH
                 (default: /usr/local/bin for root, else ~/.local/bin)
EOF
}

fail() {
  echo "install-tunneler: $*" >&2
  exit 1
}

# download <url> <file>
download() {
  if command -v curl > /dev/null; then
    curl -fsSL -o "$2" "$1"
  else
    wget -qO "$2" "$1"
  fi
}

# add_to_path <dir>: adds <dir> to the PATH in the startup file of the user's shell.
add_to_path() {
  local line="export PATH=\"$1:\$PATH\"" profile='' file

  case "${SHELL:-}:$(uname -s)" in
    */zsh:*) profile="${ZDOTDIR:-$HOME}/.zshrc" ;;
    */bash:Darwin)
      # A login shell, which Terminal starts, reads only the first of these that exists.
      for file in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
        if [ -f "$file" ]; then
          profile="$file"
          break
        fi
      done
      profile="${profile:-$HOME/.bash_profile}"
      ;;
    */bash:*) profile="$HOME/.bashrc" ;;
  esac

  if [ -n "$profile" ] && { grep -qsxF "$line" "$profile" || printf '\n%s\n' "$line" >> "$profile"; }; then
    echo "$profile adds $1 to the PATH. Open a new terminal to use phenix-tunneler."
  else
    echo "Add $1 to your PATH to use phenix-tunneler."
  fi
}

main() {
  local releases=https://github.com/sandialabs/sceptre-phenix/releases
  local url='' release='' dir='' add_path=false os arch base build version

  while [ $# -gt 0 ]; do
    case "$1" in
      -h | --help)
        usage
        return
        ;;
      --url) url="${2:?--url needs a URL}" ;;
      --release) release="${2:?--release needs a tag}" ;;
      --dir) dir="${2:?--dir needs a directory}" ;;
      *) fail "unknown option $1 (see --help)" ;;
    esac
    shift 2
  done

  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "no build for $(uname -s). On Windows, use install-tunneler.ps1" ;;
  esac

  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "no build for $(uname -m)" ;;
  esac

  if [ -n "$url" ] && [ -n "$release" ]; then
    fail "use --url or --release, not both"
  elif [ -n "$url" ]; then
    base="${url%/}/downloads/tunneler"
  elif [ -n "$release" ]; then
    base="$releases/download/$release"
  else
    base="$releases/latest/download"
  fi

  if [ -z "$dir" ]; then
    add_path=true
    dir="$HOME/.local/bin"
    if [ "$(id -u)" -eq 0 ]; then
      dir=/usr/local/bin
    fi
  fi

  # mv would move the program into that directory.
  [ ! -d "$dir/phenix-tunneler" ] || fail "$dir/phenix-tunneler is a directory"

  build="phenix-tunneler-$os-$arch"
  mkdir -p "$dir"
  tmp="$(mktemp "$dir/.phenix-tunneler.XXXXXX")"
  trap 'rm -f "$tmp"' EXIT

  echo "Downloading $base/$build"
  download "$base/$build" "$tmp" || fail "could not download $build"

  # A phenix server with no tunneler builds sends its web page, which bash would run as a script.
  case "$(head -c 4 "$tmp" | od -An -tx1 | tr -d ' \n')" in
    7f454c46 | cffaedfe) ;; # ELF, Mach-O
    *) fail "$base has no $build: the download is not a program" ;;
  esac

  chmod 755 "$tmp"
  version="$("$tmp" --version)" || fail "$build does not run on this computer"
  mv -f "$tmp" "$dir/phenix-tunneler"
  echo "Installed $version in $dir"

  case ":$PATH:" in
    *":$dir:"*) ;;
    *)
      if "$add_path"; then
        add_to_path "$dir"
      fi
      ;;
  esac
}

# On the last line, so that bash runs nothing of a piped script that arrives incomplete.
main "$@"
