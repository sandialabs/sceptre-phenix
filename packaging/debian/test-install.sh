#!/bin/bash
# Installs the phenix package $1, runs its programs, and purges it. It changes
# the system: scripts/test-deb.sh runs it in a container that has the
# dependencies of the package and bash-completion.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

fail() {
    echo "FAIL: $*" >&2
    exit 1
}

check_owner() {
    local wrong
    wrong=$(dpkg -L phenix | tr '\n' '\0' | xargs -0 stat -c '%u %n' | sed -n '/^0 /!p')
    [ -z "$wrong" ] || fail "not owned by root after the $1: $wrong"
}

echo "--- install"
# Packages up to v2026.12.21 gave their files to the user who built the package,
# and their removal can leave this directory.
mkdir -p /opt/vmdb2/vmdb
chown -R 1001:1001 /opt/vmdb2
apt-get install -y -qq --no-install-recommends "$1" > /tmp/install.log 2>&1 \
    || { tail -n 40 /tmp/install.log; fail "apt-get cannot install $1"; }
if grep '^phenix: warning' /tmp/install.log; then
    fail "the Python packages do not fit the Python version of this release"
fi
check_owner install

echo "--- programs"
phenix version
glow --version
filebeat version
vmdb2 --version
for prefix in phenix-app- phenix-scheduler- phenix-scorch-component-; do
    compgen -c "$prefix" > /dev/null || fail "the package has no ${prefix}* program"
done

# phenix finds the user apps and schedulers on PATH. No grep -q: it stops
# early, and pipefail then reports the program that still writes to the pipe.
phenix experiment apps 2> /dev/null | grep -w scale > /dev/null || fail "phenix does not list the scale app"
phenix experiment schedulers 2> /dev/null | grep '^single-node' > /dev/null || fail "phenix does not list the single-node scheduler"

echo "--- Python programs"
# A run name other than __main__ does all the imports of a program and does not start it.
# The false pydantic stands for an older package of the distribution, which must not win.
grep -lI '^#!.*python' /usr/local/bin/phenix-* > /tmp/programs
echo 'raise ImportError("this is the package of the distribution")' > /usr/lib/python3/dist-packages/pydantic.py
xargs -P "$(nproc)" -n 1 python3 -c 'import runpy, sys; runpy.run_path(sys.argv[1], run_name="check")' \
    < /tmp/programs || fail "not all Python programs load"
rm /usr/lib/python3/dist-packages/pydantic.py
echo "$(wc -l < /tmp/programs) Python programs load"

# A custom user app has no path to the packages of phenix in its code
python3 -c 'import minimega; from phenix_apps.apps import AppBase' || fail "a custom app cannot import the phenix packages"

echo "--- bash completion"
bash --norc --noprofile -c '
    source /usr/share/bash-completion/bash_completion
    _completion_loader phenix
    compopt() { :; } # bash has it only while it completes
    COMP_WORDS=(phenix exp) COMP_CWORD=1 COMP_LINE="phenix exp" COMP_POINT=10
    __start_phenix
    printf "%s\n" "${COMPREPLY[@]}"
' | grep '^experiment' > /dev/null || fail "bash does not complete phenix experiment"

echo "--- purge"
dpkg -L phenix > /tmp/files
apt-get purge -y -qq phenix > /tmp/purge.log 2>&1 || { cat /tmp/purge.log; fail "apt-get cannot purge the package"; }
left=$(while IFS= read -r path; do
    if [ -L "$path" ] || { [ -e "$path" ] && [ ! -d "$path" ]; }; then
        echo "$path"
    fi
done < /tmp/files)
for path in /etc/filebeat /opt/phenix /opt/vmdb2 /usr/share/doc/phenix /usr/share/filebeat; do
    if [ -e "$path" ]; then
        left="$left $path"
    fi
done
[ -z "$left" ] || fail "left after the purge: $left"
[ -d /usr/local/bin ] || fail "the purge removed /usr/local/bin"

echo "--- upgrade"
# From a package that gives its files to the user who built it
old=/tmp/old
mkdir -p "$old/DEBIAN" "$old/opt/vmdb2" "$old/usr/local/bin"
printf 'Package: phenix\nVersion: 0\nArchitecture: all\nMaintainer: test <test@example.com>\nDescription: test\n' > "$old/DEBIAN/control"
touch "$old/usr/local/bin/phenix"
dpkg-deb --fsys-tarfile "$1" | tar -x -C "$old" ./etc/filebeat
chown -R 1001:1001 "$old"
{ dpkg-deb --build "$old" /tmp/old.deb && dpkg -i /tmp/old.deb && dpkg -i "$1" < /dev/null; } > /tmp/upgrade.log 2>&1 \
    || { cat /tmp/upgrade.log; fail "dpkg cannot upgrade an old package"; }
check_owner upgrade

echo "The package installs, runs, purges, and upgrades"
