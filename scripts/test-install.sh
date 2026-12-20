#!/bin/sh
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
srv=""
trap 'kill "$srv" 2>/dev/null || true; sleep 1; rm -rf "$work" 2>/dev/null || true' EXIT INT TERM

mkdir -p "$work/srv/r/latest/download" "$work/pkg"
printf '#!/bin/sh\necho rtly fake\n' >"$work/pkg/rtly"
chmod 755 "$work/pkg/rtly"
tar -czf "$work/srv/r/latest/download/rtly_linux_amd64.tar.gz" -C "$work/pkg" rtly
(cd "$work/srv/r/latest/download" && sha256sum rtly_linux_amd64.tar.gz >checksums.txt)

port=18765
py="$(command -v python || command -v python3)"
(cd "$work/srv" && exec "$py" -I -m http.server "$port" --bind 127.0.0.1) >/dev/null 2>&1 &
srv=$!
sleep 2

export RTLY_BASE_URL="http://127.0.0.1:$port/r" RTLY_OS=linux RTLY_ARCH=x86_64

RTLY_INSTALL="$work/ok" sh "$here/install.sh"
[ "$("$work/ok/rtly")" = "rtly fake" ] || { echo "FAIL: installed binary" >&2; exit 1; }

printf '%s  rtly_linux_amd64.tar.gz\n' 0000000000000000000000000000000000000000000000000000000000000000 >"$work/srv/r/latest/download/checksums.txt"
if RTLY_INSTALL="$work/bad" sh "$here/install.sh" 2>"$work/err"; then
	echo "FAIL: bad checksum was accepted" >&2
	exit 1
fi
grep -q 'checksum mismatch' "$work/err" || { echo "FAIL: wrong error" >&2; exit 1; }
[ ! -e "$work/bad/rtly" ] || { echo "FAIL: installed after mismatch" >&2; exit 1; }
echo "install.sh tests passed"
