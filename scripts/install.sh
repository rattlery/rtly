#!/bin/sh
set -eu

base="${RTLY_BASE_URL:-https://github.com/rattlery/rtly/releases}"
version="${RTLY_VERSION:-latest}"
dest="${RTLY_INSTALL:-$HOME/.local/bin}"

die() {
	echo "rtly install: $*" >&2
	exit 1
}

os="${RTLY_OS:-$(uname -s)}"
case "$os" in
Linux | linux) os=linux ;;
Darwin | darwin) os=darwin ;;
*) die "unsupported OS $os (Windows: use install.ps1)" ;;
esac

arch="${RTLY_ARCH:-$(uname -m)}"
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "unsupported architecture $arch" ;;
esac

[ "$os-$arch" != darwin-amd64 ] || die "no build for Intel macs"

file="rtly_${os}_${arch}.tar.gz"
if [ "$version" = latest ]; then
	url="$base/latest/download"
else
	url="$base/download/v${version#v}"
fi

if command -v sha256sum >/dev/null 2>&1; then
	hash_of() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
	hash_of() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
	die "need sha256sum or shasum"
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

fetch() { curl -fsSL --proto '=https,http' -o "$2" "$1" || die "download failed: $1"; }

fetch "$url/checksums.txt" "$tmp/checksums.txt"
fetch "$url/$file" "$tmp/$file"

want="$(awk -v f="$file" '{ n = $2; sub(/^\*/, "", n) } n == f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || die "$file is not in checksums.txt"
got="$(hash_of "$tmp/$file")"
[ "$want" = "$got" ] || die "checksum mismatch for $file"

mkdir "$tmp/x"
tar -xzf "$tmp/$file" -C "$tmp/x" rtly
mkdir -p "$dest"
mv "$tmp/x/rtly" "$dest/rtly"
chmod 755 "$dest/rtly"

echo "Installed rtly to $dest/rtly"
case ":$PATH:" in
*":$dest:"*) ;;
*) echo "Add $dest to your PATH." ;;
esac
echo "Next: rtly add <package>"
echo "Building and publishing need x86-64 Linux."
