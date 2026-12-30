#!/bin/bash
# Installs the phenix package $1, runs its programs, and purges it. It changes
# the system: scripts/test-deb.sh runs it in a container that has the
# dependencies of the package and bash-completion.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
packages=/usr/lib/python3/dist-packages

fail() {
    echo "FAIL: $*" >&2
    exit 1
}

# Every path of the package belongs to root, and so does what dpkg does not know in its directories.
check_owner() {
    local wrong
    wrong=$({ dpkg -L phenix; find /etc/filebeat /opt "$packages"; } | tr '\n' '\0' \
        | xargs -0 stat -c '%u %n' | sed -n '/^0 /!p')
    [ -z "$wrong" ] || fail "not owned by root after the $1: $wrong"
}

# Python loads these files when root runs a program, and the user who built an old package can change them.
byte_code=(/opt/vmdb2/vmdb/__pycache__/app.cpython-312.pyc
    "$packages/phenix_apps/apps/__pycache__/scale.cpython-312.pyc"
    "$packages/__pycache__/minimega.cpython-312.pyc")

add_byte_code() {
    local file
    for file in "${byte_code[@]}"; do
        install -D -o 1001 /dev/null "$file"
    done
    ln -s /tmp /opt/vmdb2/__pycache__
}

check_byte_code() {
    local path
    for path in "${byte_code[@]}" /opt/vmdb2/__pycache__; do
        [ ! -e "$path" ] || fail "byte code of an old package is left after the $1: $path"
    done
}

echo "--- install"
# The image makes dpkg skip manual pages, which a host installs.
rm -f /etc/dpkg/dpkg.cfg.d/excludes
# Packages up to v2026.12.21 gave their files to the user who built the package,
# and their removal can leave these paths.
add_byte_code
mkdir -p /etc/filebeat/modules.d
touch /etc/filebeat/modules.d/system.yml
chown -R 1001:1001 /opt/vmdb2 "$packages/phenix_apps" /etc/filebeat
apt-get install -y -qq --no-install-recommends "$1" > /tmp/install.log 2>&1 \
    || { tail -n 40 /tmp/install.log; fail "apt-get cannot install $1"; }
if grep '^phenix: warning' /tmp/install.log; then
    fail "the Python packages do not fit the Python version of this release"
fi
check_byte_code install
check_owner install
rm /etc/filebeat/modules.d/system.yml
[ "$(dpkg-deb -f "$1" Conflicts)" = "filebeat, vmdb2" ] || fail "the package does not conflict with filebeat and vmdb2"

echo "--- another Python version"
# The programs run the python3 in /usr/bin, so only the version of that one matters.
# apt sets its own PATH, so this check does what dpkg -i does.
postinst=/var/lib/dpkg/info/phenix.postinst
printf '#!/bin/sh\necho 3.99\n' > /usr/local/bin/python3
chmod 755 /usr/local/bin/python3
[ -z "$("$postinst" configure 2>&1)" ] || fail "postinst reads the version of a python3 that the programs do not run"
python=$(readlink /usr/bin/python3)
mv /usr/local/bin/python3 /usr/bin/python3
"$postinst" configure 2>&1 | grep '^phenix: warning.* 3\.99' > /dev/null \
    || fail "postinst fails, or gives no warning, for another Python version"
ln -sf "$python" /usr/bin/python3

echo "--- programs"
phenix version
glow --version
filebeat version
vmdb2 --version
for prefix in phenix-app- phenix-scheduler- phenix-scorch-component- phenix-scorch-validate; do
    compgen -c "$prefix" > /dev/null || fail "the package has no ${prefix}* program"
done
for file in fish/vendor_completions.d/phenix.fish zsh/vendor-completions/_phenix man/man1/vmdb2.1.gz; do
    [ -s "/usr/share/$file" ] || fail "the package has no /usr/share/$file"
done

# phenix finds the user apps and schedulers on PATH. No grep -q: it stops
# early, and pipefail then reports the program that still writes to the pipe.
phenix experiment apps 2> /dev/null | grep -w scale > /dev/null || fail "phenix does not list the scale app"
phenix experiment schedulers 2> /dev/null | grep '^single-node' > /dev/null || fail "phenix does not list the single-node scheduler"

echo "--- Python programs"
# A run name other than __main__ does all the imports of a program and does not start it.
# The false modules stand for older packages of the distribution, which must not win.
grep -lI '^#!.*python' /usr/local/bin/phenix-* > /tmp/programs
echo /opt/phenix/python/phenix_apps/apps/scorch/kafka/kafka_listener.py >> /tmp/programs
echo 'raise ImportError("this is the package of the distribution")' \
    | tee "$packages/kafka.py" > "$packages/pydantic.py"
xargs -P "$(nproc)" -n 1 python3 -c 'import runpy, sys; runpy.run_path(sys.argv[1], run_name="check")' \
    < /tmp/programs || fail "not all Python programs load"
rm "$packages"/{kafka,pydantic}.py
echo "$(wc -l < /tmp/programs) Python programs load"

# A custom user app has no path to the packages of phenix in its code
python3 -c 'import minimega; from phenix_apps.apps import AppBase' || fail "a custom app cannot import the phenix packages"
python3 -c 'import sys; exit(sys.path.index("/opt/phenix/python") < sys.path.index("/usr/lib/python3/dist-packages"))' \
    || fail "a custom app finds the phenix packages before those of the distribution"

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
for path in /etc/filebeat /opt/phenix /opt/vmdb2 "$packages/phenix_apps" /usr/share/doc/phenix /usr/share/filebeat; do
    if [ -e "$path" ]; then
        left="$left $path"
    fi
done
[ -z "$left" ] || fail "left after the purge: $left"
[ -d /usr/local/bin ] || fail "the purge removed /usr/local/bin"

echo "--- upgrade"
# From a package that gives its files to the user who built it. Before the upgrade,
# root replaces phenix, a user enables a Filebeat module, and an admin sets an owner.
old=/tmp/old
mkdir -p "$old/DEBIAN" "$old/opt/vmdb2" "$old/usr/local/bin" "$old$packages/phenix_apps/apps"
printf 'Package: phenix\nVersion: 0\nArchitecture: all\nMaintainer: test <test@example.com>\nDescription: test\n' > "$old/DEBIAN/control"
touch "$old/usr/local/bin/phenix" "$old$packages/minimega.py" "$old$packages/phenix_apps/apps/scale.py"
dpkg-deb --fsys-tarfile "$1" | tar -x -C "$old" ./etc/filebeat
chown -R 1001:1001 "$old"
{ dpkg-deb --build "$old" /tmp/old.deb && dpkg -i /tmp/old.deb; } > /tmp/old.log 2>&1 \
    || { cat /tmp/old.log; fail "dpkg cannot install the old package"; }
add_byte_code
install /bin/true /usr/local/bin/phenix
mv /etc/filebeat/modules.d/system.yml.disabled /etc/filebeat/modules.d/system.yml
touch /etc/filebeat/admin.yml
chown 1002 /etc/filebeat/admin.yml
dpkg -i "$1" < /dev/null > /tmp/upgrade.log 2>&1 || { cat /tmp/upgrade.log; fail "dpkg cannot upgrade an old package"; }
[ "$(stat -c %u /etc/filebeat/admin.yml)" = 1002 ] || fail "the upgrade changed an owner that an admin set"
rm /etc/filebeat/admin.yml
check_byte_code upgrade
check_owner upgrade

echo "--- owner that an admin sets"
# An admin can own any path of a correct package, also the one that shows who built an old package.
chown -R 1001 /etc/filebeat /opt/vmdb2
{ dpkg -i "$1" && dpkg -r phenix && dpkg -i "$1"; } < /dev/null > /tmp/again.log 2>&1 \
    || { cat /tmp/again.log; fail "dpkg cannot install the package again"; }
changed=$(find /etc/filebeat ! -uid 1001)
[ -z "$changed" ] || fail "a new installation changed the owner of: $changed"

echo "--- upgrade after a downgrade"
# /opt/vmdb2 stays with root, so only phenix shows who built the old package.
{ dpkg -i /tmp/old.deb && dpkg -i "$1"; } < /dev/null > /tmp/downgrade.log 2>&1 \
    || { cat /tmp/downgrade.log; fail "dpkg cannot upgrade after a downgrade"; }
check_owner "upgrade that follows a downgrade"

echo "--- file of a user"
# In a directory that the removal of an old package leaves: the file stays, and root gets the directory.
install -D /dev/null "$packages/phenix_apps/apps/custom.py"
chown -R 1001 "$packages/phenix_apps"
chown 0 "$packages/phenix_apps/apps/custom.py"
/var/lib/dpkg/info/phenix.preinst install
check_owner "installation next to a file of a user"
[ -e "$packages/phenix_apps/apps/custom.py" ] || fail "preinst deletes a file of a user"

echo "The package installs, runs, purges, and upgrades"
