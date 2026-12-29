#!/bin/sh
# Install the Octact Linux CLI only. No daemon, PATH or firewall changes.
set -eu
export LC_ALL=C

usage() {
    cat <<'EOF'
Usage: sh install.sh [--version vX.Y.Z] [--method auto|deb|tar] [--prefix DIR] [--dry-run]
  Default: latest stable release, deb on Debian/Ubuntu with dpkg, tar elsewhere.
  --prefix DIR  Install to DIR/bin/octact (absolute path, selects tar in auto mode).
  --dry-run     Show the plan without downloading or changing files.
  -h, --help    Show this help.
EOF
}
fail() { printf 'Octact: %s\n' "$*" >&2; exit 1; }
check_version() {
    case "$1" in *[!v0-9.]*) fail 'Expected --version vX.Y.Z' ;; esac
    printf '%s\n' "$1" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' ||
        fail 'Expected --version vX.Y.Z'
}
version=
method=auto
prefix=
dry=false
while [ "$#" -gt 0 ]; do
    case "$1" in
        -h|--help) usage; exit 0 ;;
        --dry-run) dry=true ;;
        --version|--method|--prefix)
            [ "$#" -ge 2 ] && [ -n "$2" ] || fail "Missing value for $1"
            case "$1" in
                --version) check_version "$2"; version=$2 ;;
                --method) method=$2 ;;
                --prefix) case "$2" in /*) prefix=$2 ;; *) fail 'Expected an absolute prefix' ;; esac ;;
            esac
            shift ;;
        *) fail "Unknown option: $1" ;;
    esac
    shift
done

[ "$(uname -s)" = Linux ] || fail 'Linux required'
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) fail 'Expected amd64 or arm64' ;;
esac
if [ "$method" = auto ]; then
    if [ -z "$prefix" ] && [ -f /etc/debian_version ] && command -v dpkg >/dev/null; then
        method=deb
    else
        method=tar
    fi
fi
uid=$(id -u)
case "$method" in
    deb)
        [ -z "$prefix" ] || fail '--prefix requires tar'
        destination=/usr/bin/octact
        suffix=deb ;;
    tar)
        if [ -z "$prefix" ]; then
            if [ "$uid" = 0 ]; then prefix=/usr/local; else prefix="${HOME:?HOME required}/.local"; fi
        fi
        destination=$prefix/bin/octact
        suffix=tar.gz ;;
    *) fail 'Expected --method auto, deb or tar' ;;
esac
printf 'Octact CLI %s linux/%s (%s) -> %s\n' "${version:-latest}" "$arch" "$method" "$destination"
if [ "$dry" = true ]; then exit 0; fi

for tool in curl sha256sum awk mktemp; do command -v "$tool" >/dev/null || fail "$tool required"; done
if [ "$method" = tar ]; then
    command -v tar >/dev/null || fail 'tar required'
else
    command -v dpkg >/dev/null || fail 'dpkg required'
    if [ "$uid" != 0 ]; then
        command -v sudo >/dev/null || fail 'sudo required'
    fi
fi
get() { curl -q -fsSL --proto '=https' --proto-redir '=https' "$@"; }
releases=https://github.com/Rowe1104/Octact/releases
if [ -z "$version" ]; then
    url=$(get -o /dev/null -w '%{url_effective}' "$releases/latest")
    case "$url" in "$releases/tag/"*) version=${url##*/} ;; *) fail 'Unexpected release URL' ;; esac
    check_version "$version"
fi
name=Octact-cli-$version-linux-$arch.$suffix
base=$releases/download/$version
work=$(mktemp -d "${TMPDIR:-/tmp}/octact.XXXXXXXX")
stage=
cleanup() {
    if [ -n "$stage" ]; then rm -f "$stage"; fi
    rm -rf "$work"
}
trap cleanup 0
trap 'exit 1' HUP INT TERM
get -o "$work/SHA256SUMS" "$base/SHA256SUMS"
expected=$(awk -v name="$name" '
    $2 == name {
        if (++n > 1 || length($1) != 64 || $1 ~ /[^0-9a-f]/ || $0 != $1 "  " name) exit 1
        print $1
    }
    END { if (n != 1) exit 1 }
' "$work/SHA256SUMS") || fail "Missing or invalid SHA256SUMS entry for $name"
get -o "$work/$name" "$base/$name"
actual=$(sha256sum < "$work/$name")
[ "${actual%% *}" = "$expected" ] || fail "SHA-256 mismatch for $name"

if [ "$method" = deb ]; then
    if [ "$uid" = 0 ]; then dpkg -i "$work/$name"; else sudo dpkg -i "$work/$name"; fi
else
    [ ! -d "$destination" ] && [ ! -L "$destination" ] || fail "Refusing to replace $destination"
    mkdir -p "$prefix/bin"
    stage=$(mktemp "$prefix/bin/.octact.XXXXXXXX")
    tar -xOzf "$work/$name" octact > "$stage"
    [ -s "$stage" ] || fail 'Empty executable'
    chmod 755 "$stage"
    mv -f "$stage" "$destination"
    stage=
fi
printf 'Installed %s (%s)\n' "$destination" "$version"
