#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ "$#" = 0 ]; then exec make test; fi
go vet ./subs ./manga ./shot ./renamer ./mediacheck ./internal/...
work=$(mktemp -d .test.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
cp manga/*.go tests/manga_test.go "$work/"
go test "$work/manga.go" "$work/manga_image.go" "$work/manga_test.go"
python3 tests/renamer_test.py "$1"
python3 tests/mediacheck_test.py "$1"
python3 tests/media_test.py "$1"
python3 tests/terminal_test.py "$1"
if command -v fish >/dev/null; then
  for p in subs manga shot renamer mediacheck; do
    fish -N -c "source ../completions/$p.fish; complete -C '$p --dry'" | grep -q -- --dry-run
  done
fi
