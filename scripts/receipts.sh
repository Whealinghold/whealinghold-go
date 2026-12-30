#!/usr/bin/env bash
# Read receipts: a random token on the last line of each doc AGENTS.md makes agents read.
#   receipts.sh regen   new random tokens in every listed doc
#   receipts.sh check   read "path: TOKEN" lines on stdin, compare with the docs
# Listed docs are the "- `doc/....md`" bullets in AGENTS.md.
# shortcut: a token can be grepped without reading the doc; it only stops guessing and stale memory.
set -euo pipefail
cd "$(dirname "$0")/.."

docs() { grep -oE '^- `doc/[^`]+\.md`' AGENTS.md | tr -d '`' | cut -c3-; }
token() { LC_ALL=C tr -dc 'A-HJ-NP-Z2-9' </dev/urandom | head -c 8; }

case "${1:-}" in
regen)
  for f in $(docs); do
    [ -f "$f" ] || { echo "missing: $f" >&2; exit 1; }
    sed -i '/^Read receipt: [A-Z0-9]*$/d' "$f"
    sed -i -e :a -e '/^\n*$/{$d;N;ba' -e '}' "$f" # drop trailing blank lines
    printf '\nRead receipt: %s\n' "$(token)" >>"$f"
  done ;;
check)
  given=$(cat)
  bad=0
  for f in $(docs); do
    want=$(tail -n1 "$f" | sed -n 's/^Read receipt: //p')
    grep -qE "^$f:? +$want\$" <<<"$given" || { echo "wrong or missing receipt: $f" >&2; bad=1; }
  done
  exit "$bad" ;;
*) echo "usage: $0 regen|check" >&2; exit 2 ;;
esac
