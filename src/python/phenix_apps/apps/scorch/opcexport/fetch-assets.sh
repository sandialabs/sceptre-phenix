#!/usr/bin/env bash
# Downloads the files that the opcexport component copies to the OPC server VM:
# the Windows installer of Python and an archive of the wheels that it installs.
# These files are not in the repository. The phenix image build runs this script.
#
# Usage: fetch-assets.sh [directory]   (default: the directory of this script)
# OPC_PYTHON_URL replaces the python.org URL of the installer, for a mirror.
# PIP_INDEX_URL does the same for the wheels.

set -euo pipefail

PYTHON_VERSION=3.8.9
PYTHON_SHA256=e15bc52914b6daee9630360bfe3708ee646d4e4ce34bf5368066213009af70a6

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
dest="${1:-$here}"
installer="python-${PYTHON_VERSION}-amd64.exe"
url="${OPC_PYTHON_URL:-https://www.python.org/ftp/python/${PYTHON_VERSION}/${installer}}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

if command -v wget > /dev/null; then
  wget --no-verbose -O "$tmp/$installer" "$url"
elif command -v curl > /dev/null; then
  curl --fail --silent --show-error --location -o "$tmp/$installer" "$url"
else
  echo "wget or curl is necessary to download $installer" >&2
  exit 1
fi

if command -v sha256sum > /dev/null; then
  sum="$(sha256sum "$tmp/$installer")"
else
  sum="$(shasum -a 256 "$tmp/$installer")"
fi

if [ "${sum%% *}" != "$PYTHON_SHA256" ]; then
  echo "$installer has the SHA-256 ${sum%% *}, not $PYTHON_SHA256" >&2
  exit 1
fi

python3 -m pip download --quiet --disable-pip-version-check --no-deps --require-hashes \
  --only-binary=:all: --platform win_amd64 --python-version 3.8 --implementation cp \
  --abi cp38 --abi abi3 --abi none \
  --dest "$tmp/pip_package_download" --requirement "$here/windows-requirements.txt"

(cd "$tmp" && python3 -m zipfile -c opc_pip_packages.zip pip_package_download)

mkdir -p "$dest"
mv "$tmp/$installer" "$tmp/opc_pip_packages.zip" "$dest/"
echo "wrote $dest/$installer and $dest/opc_pip_packages.zip"
