#!/usr/bin/env bash
set -uo pipefail
root=$PWD
antt=$root/rattle-src/rattle/build/cargo/release/antt
echo "== programs"
find rattle-src/rattle/build -maxdepth 4 -type f -perm -u+x | head -60
find rattle-src/rattle -maxdepth 3 -iname '*fmt*' | head
for one in "" "lsp --help" "info --help" "check --help" "type --help" "nf --help" "fmt --help"; do
  echo "== antt $one"
  # shellcheck disable=SC2086
  "$antt" $one 2>&1 | head -40
done
cd core/twin || exit 1
echo "== build"
bazel build --keep_going --color=no --curses=no //... 2>&1 | tail -30
echo "== generated"
out=$(bazel info output_base 2>/dev/null)
find "$out" bazel-bin/ -name 'antt-project.json' 2>/dev/null | head
find bazel-bin/ -maxdepth 4 | head -60
echo "== actions"
bazel aquery //... 2>/dev/null | grep -A12 -i theorem | head -80
echo "== check proofs"
"$antt" check --goals proofs 2>&1 | head -40
echo "== lsp"
python3 -I "$root/rtly/.github/probe/lsp.py" "$antt" "$PWD" proofs/Lib.antt
