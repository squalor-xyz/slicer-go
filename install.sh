#!/bin/sh
# Install the slicer binary from a slicer-go GitHub Release into a user-local
# directory. No root is used or needed.
#
#   sh install.sh [--version X.Y.Z] [--dir DIR]
#
# Environment (the options win when both are given):
#   SLICER_VERSION      version to install, without the leading v (default: latest)
#   SLICER_INSTALL_DIR  target directory (default: $HOME/.local/bin)
#   SLICER_BASE_URL     directory URL that holds the archives and SHA256SUMS,
#                       replacing the GitHub Release URL (used by the tests)
#
# The archive is checked against the release's SHA256SUMS before anything is
# installed. Windows is not served by this script: unzip
# slicer_windows_amd64.zip from the release by hand.

set -eu

repo="squalor-xyz/slicer-go"
version="${SLICER_VERSION:-latest}"
dir="${SLICER_INSTALL_DIR:-}"
base="${SLICER_BASE_URL:-}"

usage() {
    sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
}

die() {
    echo "install.sh: $*" >&2
    exit 1
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version)
            [ $# -ge 2 ] || die "--version needs a value"
            version="$2"
            shift 2
            ;;
        --dir)
            [ $# -ge 2 ] || die "--dir needs a value"
            dir="$2"
            shift 2
            ;;
        -h | --help)
            usage
            exit 0
            ;;
        *)
            die "unknown argument: $1"
            ;;
    esac
done

if [ -z "$dir" ]; then
    [ -n "${HOME:-}" ] || die "HOME is not set; pass --dir"
    dir="$HOME/.local/bin"
fi
version="${version#v}"

case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die "unsupported OS $(uname -s); on Windows, unzip slicer_windows_amd64.zip from the release" ;;
esac
case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "unsupported CPU $(uname -m)" ;;
esac

if [ -z "$base" ]; then
    if [ "$version" = latest ]; then
        base="https://github.com/$repo/releases/latest/download"
    else
        base="https://github.com/$repo/releases/download/v$version"
    fi
fi

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"
if command -v sha256sum >/dev/null 2>&1; then
    sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
    sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
    die "sha256sum or shasum is required"
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

name="slicer_${os}_${arch}.tar.gz"
echo "Downloading $name from $base"
curl -fsSL -o "$tmp/$name" "$base/$name" || die "cannot download $base/$name"
curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" || die "cannot download $base/SHA256SUMS"

want="$(awk -v n="$name" '$2 == n { print $1 }' "$tmp/SHA256SUMS")"
[ -n "$want" ] || die "SHA256SUMS has no entry for $name"
got="$(sha256 "$tmp/$name")"
[ "$got" = "$want" ] || die "checksum mismatch for $name: got $got, want $want"

mkdir "$tmp/x"
tar -xzf "$tmp/$name" -C "$tmp/x" slicer
mkdir -p "$dir"
# Copy beside the target, then rename, so a running slicer is replaced whole.
cp "$tmp/x/slicer" "$dir/.slicer.new.$$"
chmod 755 "$dir/.slicer.new.$$"
mv -f "$dir/.slicer.new.$$" "$dir/slicer"

installed="$("$dir/slicer" --version)" || die "the installed $dir/slicer does not run"
echo "Installed: $installed -> $dir/slicer"
case ":${PATH:-}:" in
    *":$dir:"*) ;;
    *) echo "Note: $dir is not on your PATH." ;;
esac
