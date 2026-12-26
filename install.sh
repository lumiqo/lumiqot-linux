#!/usr/bin/env bash
# Install (or update) Lumiqot directly on a dedicated Ubuntu 24.04 machine.
# Run `./install.sh --help` for usage. Needs only bash and coreutils to start.
set -euo pipefail
shopt -s inherit_errexit 2>/dev/null || true

LOG_FILE=/var/log/lumiqot-install.log
MARKER=/etc/lumiqo/install-source
MANAGER_ROOT=/opt/lumiqo/manager
MIN_FREE_GIB=15
# apt packages of other Docker distributions that conflict with Docker CE.
CONFLICTING_PACKAGES=(docker.io docker-doc docker-compose docker-compose-v2 podman-docker containerd runc docker-desktop)

usage() {
    cat <<'HELP'
Usage: sudo ./install.sh --bundle DIR [options]

Install Lumiqot on a dedicated Ubuntu 24.04 machine (bare metal or VM), or
update an existing installation to a newer bundle. The command can be run
again after a failure and continues where it stopped.

Source (exactly one):
  --bundle DIR          Development bundle built by build-bundle
  --source release      Install the published release (not supported yet)

Options:
  --check               Run the checks only, change nothing
  --yes                 Do not ask for confirmation
  --authorized-key FILE Add the public keys in FILE to the lumiqo user's SSH
                        authorized_keys (existing keys are kept). Without it,
                        the invoking sudo user's authorized_keys can be used
                        after confirmation (automatically with --yes).
  --help                Show this help

This machine becomes dedicated to Lumiqot: a `lumiqo` user with passwordless
sudo is created, and Docker Engine and other tools are installed. Nothing new
listens on the network except SSH (only when SSH access is set up here);
Gateway listens on the loopback interface by default.
HELP
}

say() { printf '%s\n' "$*"; }
note() { printf '==> %s\n' "$*"; }
fail() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }

SOURCE=
BUNDLE=
CHECK=false
ASSUME_YES=false
AUTHORIZED_KEY_FILE=
while (( $# )); do
    case $1 in
        --help|-h) usage; exit 0 ;;
        --bundle) (( $# >= 2 )) || fail '--bundle needs a directory.'; BUNDLE=$2; SOURCE=bundle; shift 2 ;;
        --source)
            (( $# >= 2 )) || fail '--source needs a value.'
            case $2 in release|bundle) ;; *) fail "Unknown source: $2 (bundle or release)" ;; esac
            [[ -z $SOURCE || $SOURCE == "$2" ]] || fail 'Give exactly one source.'
            SOURCE=$2; shift 2 ;;
        --check) CHECK=true; shift ;;
        --yes|-y) ASSUME_YES=true; shift ;;
        --authorized-key) (( $# >= 2 )) || fail '--authorized-key needs a file.'; AUTHORIZED_KEY_FILE=$2; shift 2 ;;
        *) usage >&2; exit 2 ;;
    esac
done
[[ -n $SOURCE ]] || { usage >&2; exit 2; }
[[ $SOURCE != bundle || -n $BUNDLE ]] || fail '--source bundle needs --bundle DIR.'

# ---------------------------------------------------------------- sources
# A source provides: source_<name>_verify (read-only, reports problems with
# `problem`), source_<name>_prepare (sets MANAGER_BIN, PACKAGE_VERSION,
# MANAGER_VERSION, ARCHIVE and ARCHIVE_SHA256) and INSTALL_UPDATER.
# Only the development bundle is supported so far.

INSTALL_UPDATER=false
PROBLEMS=()
problem() { PROBLEMS+=("$*"); }

# Read KEY from a KEY=VALUE file without executing it.
env_value() { sed -n "s/^$2=//p" "$1" | head -n1; }

source_bundle_verify() {
    local dir=$BUNDLE
    if [[ ! -d $dir ]]; then problem "Bundle directory not found: $dir"; return; fi
    BUNDLE=$(realpath -- "$dir")
    local sums=$BUNDLE/SHA256SUMS
    if [[ ! -f $sums ]]; then problem "Not a bundle (no SHA256SUMS): $BUNDLE"; return; fi
    if [[ ! -f $BUNDLE/bundle.env ]]; then problem "Not a bundle (no bundle.env): $BUNDLE"; return; fi
    local out
    # install.sh itself may legitimately be a different copy (e.g. run from the repository).
    if ! out=$(cd -- "$BUNDLE" && grep -v '  install\.sh$' SHA256SUMS | sha256sum --check --strict 2>&1); then
        problem "Bundle files do not match SHA256SUMS:"$'\n'"$(printf '%s\n' "$out" | grep -v ': OK$' | sed 's/^/      /')"
        return
    fi
    if ! grep -q '  install\.sh$' "$sums"; then
        problem 'install.sh is not listed in the bundle SHA256SUMS.'
    elif [[ $(sha256sum < "${BASH_SOURCE[0]}") != "$(grep '  install\.sh$' "$sums" | cut -d' ' -f1)  -" ]]; then
        WARNINGS+=("This install.sh differs from the one in the bundle.")
    fi
    [[ $(env_value "$BUNDLE/bundle.env" BUNDLE_FORMAT) == 1 ]] || { problem 'Unsupported bundle format.'; return; }
    PACKAGE_VERSION=$(env_value "$BUNDLE/bundle.env" VERSION)
    MANAGER_VERSION=$(env_value "$BUNDLE/bundle.env" MANAGER_VERSION)
    local pattern='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
    [[ $PACKAGE_VERSION =~ $pattern && $MANAGER_VERSION =~ $pattern ]] || { problem 'bundle.env has an invalid version.'; return; }
    ARCHIVE=$BUNDLE/lumiqot-linux-$PACKAGE_VERSION-linux-$ARCH.tar.gz
    MANAGER_BIN=$BUNDLE/manager/lumiqo-manager-linux-$ARCH
    local file
    for file in "$ARCHIVE" "$MANAGER_BIN"; do
        [[ -f $file ]] || problem "The bundle has no ${file#"$BUNDLE"/} for $ARCH."
        grep -qF "  ${file#"$BUNDLE"/}" "$sums" || problem "${file#"$BUNDLE"/} is not listed in SHA256SUMS."
    done
}
source_bundle_prepare() {
    ARCHIVE_SHA256=$(sha256sum < "$ARCHIVE"); ARCHIVE_SHA256=${ARCHIVE_SHA256%% *}
    MANAGER_SHA256=$(sha256sum < "$MANAGER_BIN"); MANAGER_SHA256=${MANAGER_SHA256%% *}
}

source_release_verify() { problem 'Installing from a release is not supported yet. Use --bundle DIR.'; }
source_release_prepare() { fail 'Installing from a release is not supported yet.'; }

# ---------------------------------------------------------------- checks
WARNINGS=()
PASSED=()
ARCH=
PACKAGE_VERSION= MANAGER_VERSION= ARCHIVE= MANAGER_BIN= ARCHIVE_SHA256= MANAGER_SHA256=
KEY_FILE=            # file whose public keys go to lumiqo, resolved by resolve_authorized_keys
KEY_NEEDS_CONFIRM=false

os_value() { (. /etc/os-release 2>/dev/null && printf '%s' "${!1:-}"); }

package_installed() { dpkg-query -W -f='${db:Status-Status}' "$1" 2>/dev/null | grep -qx installed; }

host_reachable() {
    local host=$1
    timeout 10 bash -c 'exec 3<>"/dev/tcp/$1/443"' _ "$host" 2>/dev/null
}

apt_mirror_hosts() {
    local f
    for f in /etc/apt/sources.list.d/ubuntu.sources /etc/apt/sources.list; do
        [[ -f $f ]] || continue
        grep -hoE '(https?)://[^/ ]+' "$f" | head -n1 | sed -E 's#https?://##; s#:.*##'
    done | head -n1
}

free_gib() { df --output=avail -B1G -- "$1" 2>/dev/null | tail -n1 | tr -d ' '; }

run_checks() {
    local item
    if (( EUID == 0 )); then PASSED+=('running as root'); else problem 'Run as root (sudo ./install.sh ...).'; fi

    local marker
    for marker in /etc/lumiqo/winapp-managed /etc/lumiqo/desktop-managed; do
        if [[ -e $marker ]]; then
            problem "This is a managed WSL/Lima environment ($marker). Use the Lumiqot Desktop installer; install.sh refuses to run here."
        fi
    done
    if grep -qiE 'microsoft|wsl' /proc/sys/kernel/osrelease 2>/dev/null; then
        problem 'WSL is not supported by install.sh. Use the Lumiqot Desktop installer.'
    fi

    local id version_id
    id=$(os_value ID); version_id=$(os_value VERSION_ID)
    if [[ $id == ubuntu && $version_id == 24.04 ]]; then
        PASSED+=("Ubuntu $version_id")
    else
        problem "Ubuntu 24.04 is required (found: ${id:-unknown} ${version_id:-unknown})."
    fi

    if [[ $(cat /proc/1/comm 2>/dev/null) == systemd ]]; then PASSED+=('systemd is PID 1'); else problem 'systemd must be the init system (PID 1).'; fi

    case $(dpkg --print-architecture 2>/dev/null || uname -m) in
        amd64|x86_64) ARCH=amd64 ;;
        arm64|aarch64) ARCH=arm64 ;;
        *) problem "Unsupported architecture: $(uname -m) (amd64 or arm64)." ;;
    esac
    [[ -z $ARCH ]] || PASSED+=("architecture $ARCH")

    local dir free ok=true
    for dir in / /opt /var /home; do
        [[ -d $dir ]] || continue
        free=$(free_gib "$dir")
        if [[ $free =~ ^[0-9]+$ ]] && (( free < MIN_FREE_GIB )); then
            problem "Not enough free space on $dir: ${free} GiB available, ${MIN_FREE_GIB} GiB needed."
            ok=false
        fi
    done
    ! $ok || PASSED+=("free space (at least $MIN_FREE_GIB GiB)")

    local hosts=(github.com raw.githubusercontent.com registry.npmjs.org download.docker.com nodejs.org) mirror
    mirror=$(apt_mirror_hosts || true)
    [[ -z $mirror ]] || hosts=("$mirror" "${hosts[@]}")
    ok=true
    for item in "${hosts[@]}"; do
        if ! host_reachable "$item"; then
            problem "Cannot reach $item:443 (outbound network access is required)."
            ok=false
        fi
    done
    ! $ok || PASSED+=('outbound network access')

    local conflicts=() pkg
    for pkg in "${CONFLICTING_PACKAGES[@]}"; do
        if package_installed "$pkg"; then conflicts+=("apt package $pkg"); fi
    done
    if command -v snap >/dev/null 2>&1 && snap list docker >/dev/null 2>&1; then conflicts+=('Snap package docker'); fi
    [[ ! -d /opt/docker-desktop ]] || conflicts+=('Docker Desktop (/opt/docker-desktop)')
    if (( ${#conflicts[@]} )); then
        for item in "${conflicts[@]}"; do
            problem "Conflicting Docker installation: $item. Remove it first (for example: sudo apt-get remove docker.io), since Lumiqot manages Docker Engine itself."
        done
    else
        PASSED+=('no conflicting Docker')
    fi

    # Read-only verification of the source and of the SSH key file.
    local before=${#PROBLEMS[@]}
    "source_${SOURCE}_verify"
    (( ${#PROBLEMS[@]} > before )) || PASSED+=("source verified ($SOURCE, SHA-256)")
    resolve_authorized_keys
}

# Decide which file's keys are installed for lumiqo (read-only).
resolve_authorized_keys() {
    local line count=0 home
    if [[ -n $AUTHORIZED_KEY_FILE ]]; then
        if [[ ! -f $AUTHORIZED_KEY_FILE || ! -r $AUTHORIZED_KEY_FILE ]]; then
            problem "Cannot read the authorized key file: $AUTHORIZED_KEY_FILE"; return
        fi
        KEY_FILE=$(realpath -- "$AUTHORIZED_KEY_FILE")
    elif [[ -n ${SUDO_USER:-} && $SUDO_USER != root ]]; then
        home=$(getent passwd "$SUDO_USER" | cut -d: -f6 || true)
        if [[ -n $home && -s $home/.ssh/authorized_keys ]]; then
            KEY_FILE=$home/.ssh/authorized_keys
            KEY_NEEDS_CONFIRM=true
        fi
    fi
    [[ -n $KEY_FILE ]] || return 0
    if grep -q 'PRIVATE KEY' "$KEY_FILE"; then
        problem "$KEY_FILE contains a private key. Pass a public key file (authorized_keys format)."; return
    fi
    while IFS= read -r line || [[ -n $line ]]; do
        [[ -z $line || $line == \#* ]] && continue
        if [[ $line =~ (^|[[:space:]])(ssh-(rsa|ed25519|dss)|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com)[[:space:]]+[A-Za-z0-9+/]+=*([[:space:]]|$) ]]; then
            count=$((count + 1))
        else
            problem "$KEY_FILE has a line that is not a public key: ${line:0:20}..."; return
        fi
    done < "$KEY_FILE"
    (( count > 0 )) || { problem "$KEY_FILE contains no public key."; KEY_FILE=; }
}

report_checks() {
    local item
    for item in "${PASSED[@]}"; do say "  ok    $item"; done
    for item in "${WARNINGS[@]}"; do say "  warn  $item"; done
    for item in "${PROBLEMS[@]}"; do say "  FAIL  $item"; done
}

# Everything here is read-only. Initialise ARCH first (the bundle files depend on it).
note 'Checking this machine'
run_checks
report_checks
if (( ${#PROBLEMS[@]} )); then
    say
    say "${#PROBLEMS[@]} problem(s) found. Nothing was changed."
    exit 1
fi
if $CHECK; then
    say
    say 'All checks passed. Nothing was changed (--check).'
    exit 0
fi

# ---------------------------------------------------------------- confirmation
confirm() {
    local prompt=$1 answer
    $ASSUME_YES && return 0
    if [[ -t 0 ]]; then
        read -r -p "$prompt [y/N] " answer
    elif [[ -r /dev/tty ]] && { : < /dev/tty; } 2>/dev/null; then
        read -r -p "$prompt [y/N] " answer < /dev/tty
    else
        fail 'No terminal to ask for confirmation. Re-run with --yes.'
    fi
    [[ $answer == y || $answer == Y || $answer == yes ]]
}

installed_note=
if [[ -e $MANAGER_ROOT/current ]]; then installed_note=' An existing installation will be updated.'; fi
cat <<EOF

Lumiqot ${PACKAGE_VERSION} ($SOURCE) will be installed on this machine ($(hostname)).$installed_note
  - This machine should be dedicated to Lumiqot.
  - A user "lumiqo" with passwordless sudo (full root access) is created.
  - Docker Engine, the Lumiqot services and their tools are installed.
  - No new network port is opened by Lumiqot; Gateway listens on loopback only.
EOF
confirm 'Continue?' || fail 'Cancelled. Nothing was changed.'

USE_KEY=false
if [[ -n $KEY_FILE ]]; then
    if $KEY_NEEDS_CONFIRM; then
        if confirm "Allow SSH login to lumiqo with the keys in $KEY_FILE (user ${SUDO_USER})?"; then USE_KEY=true; fi
    else
        USE_KEY=true
    fi
fi

# ---------------------------------------------------------------- install
mkdir -p "$(dirname -- "$LOG_FILE")"
touch "$LOG_FILE"; chmod 0600 "$LOG_FILE"
exec > >(tee -a "$LOG_FILE") 2>&1
note "Log: $LOG_FILE ($(date -u +%FT%TZ))"

export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a
"source_${SOURCE}_prepare"

note 'Installing base packages'
apt-get update
apt-get install -y ca-certificates curl sudo

note 'Creating the lumiqo user'
if ! id lumiqo >/dev/null 2>&1; then
    useradd --create-home --user-group --shell /bin/bash lumiqo
fi
install -d -m 0755 /etc/lumiqo
rule=$(mktemp /etc/sudoers.d/.lumiqot.XXXXXX)
printf '%s\n' 'lumiqo ALL=(ALL:ALL) NOPASSWD: ALL' > "$rule"
chmod 0440 "$rule"
visudo -cf "$rule" >/dev/null
mv -f "$rule" /etc/sudoers.d/99-lumiqot-lumiqo

if $USE_KEY; then
    note 'Setting up SSH access for lumiqo'
    if ! package_installed openssh-server; then apt-get install -y openssh-server; fi
    systemctl enable --now ssh.service 2>/dev/null || systemctl enable --now ssh.socket
    home=$(getent passwd lumiqo | cut -d: -f6)
    install -d -m 0700 -o lumiqo -g lumiqo "$home/.ssh"
    auth=$home/.ssh/authorized_keys
    [[ -e $auth ]] || install -m 0600 -o lumiqo -g lumiqo /dev/null "$auth"
    added=0
    while IFS= read -r line || [[ -n $line ]]; do
        [[ -z $line || $line == \#* ]] && continue
        if ! grep -qxF -- "$line" "$auth"; then
            printf '%s\n' "$line" >> "$auth"
            added=$((added + 1))
        fi
    done < "$KEY_FILE"
    chown lumiqo:lumiqo "$auth"; chmod 0600 "$auth"
    say "Added $added key(s) to $auth (existing keys are kept)."
fi

note 'Installing the Manager'
install -d -m 0755 "$MANAGER_ROOT" "$MANAGER_ROOT/versions/$MANAGER_VERSION"
# Serialize with any other Manager run on this machine.
exec 9>"$MANAGER_ROOT/.update.lock"
flock -n 9 || fail 'Another Manager update is running.'
candidate=$(mktemp "$MANAGER_ROOT/versions/$MANAGER_VERSION/.lumiqo-manager.XXXXXX")
trap 'rm -f -- "$candidate"' EXIT
install -o root -g root -m 0755 -- "$MANAGER_BIN" "$candidate"
printf '%s  %s\n' "$MANAGER_SHA256" "$candidate" | sha256sum --check --quiet
mv -fT -- "$candidate" "$MANAGER_ROOT/versions/$MANAGER_VERSION/lumiqo-manager"
if [[ $(readlink "$MANAGER_ROOT/current" 2>/dev/null || true) != "versions/$MANAGER_VERSION" ]]; then
    ln -sfn "versions/$MANAGER_VERSION" "$MANAGER_ROOT/current.new"
    mv -fT -- "$MANAGER_ROOT/current.new" "$MANAGER_ROOT/current"
fi
manager=$MANAGER_ROOT/current/lumiqo-manager
"$manager" version

note 'Preparing the environment (Docker, Git, tools); this takes a while'
"$manager" reconcile --apply --environment-only </dev/null

lumiqo_run() {
    local uid
    uid=$(id -u lumiqo)
    runuser -u lumiqo -- env HOME=/home/lumiqo \
        PATH=/home/lumiqo/.local/bin:/usr/local/bin:/usr/bin:/bin \
        XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$@"
}

install_package() {
    local out
    if out=$("$manager" install --archive-version "$PACKAGE_VERSION" --archive-sha256 "$ARCHIVE_SHA256" lumiqot-linux < "$ARCHIVE" 2>&1); then
        printf '%s\n' "$out"
        return 0
    fi
    printf '%s\n' "$out" >&2
    # After an interrupted transaction the first attempt restores the old package.
    if [[ $out == *"recovered an interrupted package transaction; retry the local install"* ]]; then
        note 'Recovered an interrupted installation; retrying'
        "$manager" install --archive-version "$PACKAGE_VERSION" --archive-sha256 "$ARCHIVE_SHA256" lumiqot-linux < "$ARCHIVE"
        return
    fi
    return 1
}

wanted="$PACKAGE_VERSION $ARCHIVE_SHA256"
if [[ -f $MARKER && $(cat "$MARKER") == "$wanted" ]] && lumiqo_run /usr/local/bin/lumiqot lifecycle status --json >/dev/null 2>&1; then
    note "Lumiqot $PACKAGE_VERSION from this bundle is already installed; skipping the package"
else
    note 'Installing the Lumiqot package'
    install_package
    printf '%s\n' "$wanted" > "$MARKER.new"
    mv -f -- "$MARKER.new" "$MARKER"
fi

note 'Initializing Gateway (loopback only)'
uid=$(id -u lumiqo)
for _ in $(seq 1 60); do
    [[ -S /run/user/$uid/bus ]] && break
    sleep 1
done
lumiqo_run sh -ec 'cd "$HOME" && /usr/local/bin/lumiqot gateway init --bundled-routes'

# A bundle never installs the Updater: it would replace this build with a release.
if $INSTALL_UPDATER; then fail 'Updater installation is not supported yet.'; fi
if systemctl list-unit-files lumiqo-updater.timer >/dev/null 2>&1 &&
   systemctl is-enabled --quiet lumiqo-updater.timer 2>/dev/null; then
    say 'Warning: lumiqo-updater.timer is enabled and may replace this build with a release.'
    say '         Disable it with: sudo systemctl disable --now lumiqo-updater.timer'
fi

note 'Checking the result'
"$manager" doctor --json
lumiqo_run /usr/local/bin/lumiqot lifecycle status --json

say
say 'Listening sockets (not loopback or container-bridge only):'
bridges=$(ip -o -4 addr show 2>/dev/null | awk '$2 ~ /^(docker|br-|veth)/ { sub(/\/.*/, "", $4); print $4 }' | paste -sd'|')
ss -H -tuln | awk -v bridges="$bridges" '
    { a = $5; sub(/%[^:]*/, "", a); host = a; sub(/:[^:]*$/, "", host); gsub(/[\[\]]/, "", host) }
    host ~ /^127\./ || host == "::1" || host ~ /^::ffff:127\./ { next }
    bridges != "" && host ~ ("^(" bridges ")$") { next }
    { print "  " $1 " " $5 }' | sort -u

host=$(hostname)
# Web Studio runs without Gateway and is reached through an SSH port forward.
studio_access=$(lumiqo_run /usr/local/bin/lumiqot studio --host "$host" 2>/dev/null || true)
echo
echo "Lumiqot ${PACKAGE_VERSION} is installed."
if [[ -n $studio_access ]]; then
    printf '\n%s\n' "$studio_access"
fi
cat <<EOF

Next steps:
  - Open a shell as the service user:  sudo -iu lumiqo   (or: ssh lumiqo@${host})
  - Check the services:                lumiqot lifecycle status
  - Show the Web Studio instructions:  lumiqot studio
  - Check the environment:             sudo $MANAGER_ROOT/current/lumiqo-manager doctor
  - Sign in to your tools (as lumiqo): $MANAGER_ROOT/current/lumiqo-manager auth
  - Run this installer again to update to a newer bundle.
Log: $LOG_FILE
EOF
