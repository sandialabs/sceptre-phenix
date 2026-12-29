#!/bin/bash
set -eo pipefail
umask 022

# This script builds the phenix docker image, extracts all artifacts from it,
# and builds a native .deb package from them and the files in packaging/debian.

# Ensure we're in the project root
cd "$(dirname "$0")/.."
PROJECT_ROOT=$(pwd)

PACKAGING_DIR=${PROJECT_ROOT}/packaging/debian
BUILD_DIR=${PROJECT_ROOT}/build/deb
BIN_DIR=${BUILD_DIR}/bin
DEBIAN_DIR=${BUILD_DIR}/debian

# The Python packages have their own directory, because the distribution's
# python3-* packages own files with the same names in dist-packages.
PYTHON_DIR=/opt/phenix/python

echo "Starting .deb package build process..."

BUILD_IMAGE=${PHENIX_BUILD_IMAGE:-phenix-build-env}

if [ -z "${PHENIX_BUILD_IMAGE}" ]; then
    # 1. Build the phenix docker image
    # This image will contain all the binaries, scripts, and dependencies.
    echo "Building phenix docker image..."
    docker build -t "${BUILD_IMAGE}" -f docker/Dockerfile .
else
    echo "Using provided docker image: ${BUILD_IMAGE}..."
fi

# The package architecture is the architecture of the image, which can differ
# from the host when the image was built for another platform.
DEB_ARCH=$(docker run --rm "${BUILD_IMAGE}" dpkg --print-architecture)
if [ -z "${DEB_ARCH}" ]; then
    echo "Error: could not read the architecture of ${BUILD_IMAGE}"
    exit 1
fi
echo "Packaging for architecture: ${DEB_ARCH}"

# 2. Create the debian packaging directory
echo "Creating packaging directories..."
rm -rf "${BIN_DIR}" "${DEBIAN_DIR}"
mkdir -p "${BIN_DIR}"
mkdir -p "${DEBIAN_DIR}"/DEBIAN
mkdir -p "${DEBIAN_DIR}"/etc
mkdir -p "${DEBIAN_DIR}"/opt/phenix/downloads
mkdir -p "${DEBIAN_DIR}${PYTHON_DIR}"
mkdir -p "${DEBIAN_DIR}"/usr/bin
mkdir -p "${DEBIAN_DIR}"/usr/lib/python3/dist-packages
mkdir -p "${DEBIAN_DIR}"/usr/local/bin
mkdir -p "${DEBIAN_DIR}"/usr/share/bash-completion/completions
mkdir -p "${DEBIAN_DIR}"/usr/share/doc/phenix
mkdir -p "${DEBIAN_DIR}"/usr/share/fish/vendor_completions.d
mkdir -p "${DEBIAN_DIR}"/usr/share/lintian/overrides
mkdir -p "${DEBIAN_DIR}"/usr/share/man/man1
mkdir -p "${DEBIAN_DIR}"/usr/share/zsh/vendor-completions

# 3. Extract artifacts from the docker image. A missing one stops the build.
echo "Extracting artifacts from the docker image..."
CONTAINER_ID=$(docker create "${BUILD_IMAGE}")
trap 'docker rm -f ${CONTAINER_ID} ${PACKAGE_CONTAINER_ID} > /dev/null' EXIT

copy_artifact() {
    echo "  - Copying $1..."
    docker cp -q "${CONTAINER_ID}":"$1" "${2:-${DEBIAN_DIR}$(dirname "$1")/}"
}

# phenix, glow, and the phenix-app-*, phenix-scheduler-*, and phenix-scorch-* programs
copy_artifact "/usr/local/bin/." "${BIN_DIR}/"
cp "${BIN_DIR}"/glow "${BIN_DIR}"/phenix "${BIN_DIR}"/phenix-* "${DEBIAN_DIR}"/usr/local/bin/

copy_artifact "/opt/phenix/downloads/tunneler"
copy_artifact "/opt/phenix/webshark"

# Filebeat
copy_artifact "/etc/filebeat"
copy_artifact "/usr/bin/filebeat"
copy_artifact "/usr/share/filebeat"

# vmdb2, without its version control and Debian packaging files
copy_artifact "/opt/vmdb2"
for name in .ambient .git .gitignore .radicle debian; do
    rm -rf "${DEBIAN_DIR}/opt/vmdb2/${name}"
done
ln -s /opt/vmdb2/vmdb2 "${DEBIAN_DIR}"/usr/bin/vmdb2
gzip -9n < "${DEBIAN_DIR}"/opt/vmdb2/vmdb2.1 > "${DEBIAN_DIR}"/usr/share/man/man1/vmdb2.1.gz

# phenix-apps, minimega, and each package that they need: pip installed these, and nothing else, in the image.
SITE_PACKAGES=$(docker run --rm "${BUILD_IMAGE}" python3 -c "import site; print(site.getsitepackages()[0])")
PYTHON_VERSION=$(docker run --rm "${BUILD_IMAGE}" python3 -c "import sys; print('%d.%d' % sys.version_info[:2])")
copy_artifact "${SITE_PACKAGES}/." "${DEBIAN_DIR}${PYTHON_DIR}/"
find "${DEBIAN_DIR}/opt" -type d -name __pycache__ -prune -exec rm -rf {} +

# Python programs of the host, such as a custom user app, find the packages
# after those of the distribution. The programs in this package find them first.
echo "${PYTHON_DIR}" > "${DEBIAN_DIR}"/usr/lib/python3/dist-packages/phenix.pth

set_python_path() {
    sed '/^import sys$/a\
sys.path.insert(0, "'"${PYTHON_DIR}"'")' "$1" > "${BIN_DIR}/patched"
    if ! grep -q '^sys\.path\.insert' "${BIN_DIR}/patched"; then
        echo "Error: could not set the Python path of $1"
        exit 1
    fi
    cat "${BIN_DIR}/patched" > "$1"
}

for program in "${DEBIAN_DIR}"/usr/local/bin/phenix-*; do
    if head -n 1 "${program}" | LC_ALL=C grep -q '^#!.*python'; then
        set_python_path "${program}"
    fi
done
# The Kafka component starts this script with python3, so the script does not get the path of the component.
set_python_path "${DEBIAN_DIR}${PYTHON_DIR}"/phenix_apps/apps/scorch/kafka/kafka_listener.py

# Shell completion
docker run --rm "${BUILD_IMAGE}" phenix completion bash > "${DEBIAN_DIR}"/usr/share/bash-completion/completions/phenix
docker run --rm "${BUILD_IMAGE}" phenix completion fish > "${DEBIAN_DIR}"/usr/share/fish/vendor_completions.d/phenix.fish
docker run --rm "${BUILD_IMAGE}" phenix completion zsh > "${DEBIAN_DIR}"/usr/share/zsh/vendor-completions/_phenix

# 4. Add the package metadata
echo "Adding package metadata..."

# Package version: PHENIX_VERSION if set, else the latest tag.
TAG=$(git describe --tags --abbrev=0 2>/dev/null || true)
VERSION=${PHENIX_VERSION:-${TAG:-1.0.0}}
VERSION=${VERSION#v}

# Builds that aren't on a tag get the number of commits since the tag and the
# commit appended (e.g. 2026.10.02+git.14.1a2b3c4), which Debian sorts after the
# tag itself and after the builds of earlier commits.
if [ -z "${PHENIX_VERSION}" ] && git rev-parse --is-inside-work-tree >/dev/null 2>&1 \
    && ! git describe --exact-match --tags HEAD >/dev/null 2>&1; then
    VERSION="${VERSION}+git.$(git rev-list --count "${TAG:+${TAG}..}HEAD").$(git rev-parse --short HEAD)"
fi

fill_template() {
    sed -e "s/@VERSION@/${VERSION}/g" \
        -e "s/@ARCH@/${DEB_ARCH}/g" \
        -e "s/@DATE@/$(LC_ALL=C date -R)/g" \
        -e "s/@INSTALLED_SIZE@/${INSTALLED_SIZE}/g" \
        -e "s/@PYTHON_VERSION@/${PYTHON_VERSION}/g" \
        "${PACKAGING_DIR}/$1"
}

cp "${PACKAGING_DIR}"/copyright "${DEBIAN_DIR}"/usr/share/doc/phenix/copyright
fill_template changelog.in | gzip -9n > "${DEBIAN_DIR}"/usr/share/doc/phenix/changelog.gz
cp "${PACKAGING_DIR}"/lintian-overrides "${DEBIAN_DIR}"/usr/share/lintian/overrides/phenix

INSTALLED_SIZE=$(du -sk "${DEBIAN_DIR}" | cut -f 1)
fill_template control.in > "${DEBIAN_DIR}"/DEBIAN/control
fill_template postinst.in > "${DEBIAN_DIR}"/DEBIAN/postinst
cp "${PACKAGING_DIR}"/preinst "${PACKAGING_DIR}"/prerm "${PACKAGING_DIR}"/postrm "${DEBIAN_DIR}"/DEBIAN/
chmod 755 "${DEBIAN_DIR}"/DEBIAN/{preinst,postinst,prerm,postrm}

# dpkg keeps the changes that a user makes to these files
(cd "${DEBIAN_DIR}" && find etc -type f | sed 's|^|/|' | LC_ALL=C sort) > "${DEBIAN_DIR}"/DEBIAN/conffiles

# 5. Build the .deb package with the dpkg-deb of the image, so the host needs
# only Docker. All files belong to root, not to the user who runs this script.
echo "Building .deb package..."
DEB=${BUILD_DIR}/phenix_${VERSION}_${DEB_ARCH}.deb
# No bind mount: the Docker host does not have the paths of the development container.
PACKAGE_CONTAINER_ID=$(docker create "${BUILD_IMAGE}" dpkg-deb --root-owner-group --build /package /phenix.deb)
docker cp -q "${DEBIAN_DIR}" "${PACKAGE_CONTAINER_ID}":/package
docker start -a "${PACKAGE_CONTAINER_ID}"
docker cp -q "${PACKAGE_CONTAINER_ID}":/phenix.deb "${DEB}.tmp"
mv "${DEB}.tmp" "${DEB}"

echo "Done! The .deb package is located at ${DEB}"
