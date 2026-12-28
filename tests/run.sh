#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# Для go test с явным списком файлов они должны быть в одной папке.
cp src/manga.go src/manga_image.go tests/manga_test.go "$work/"
go test "$work/manga.go" "$work/manga_image.go" "$work/manga_test.go"
for tool in conv video_extractor; do
    go vet "src/$tool.go" src/batch.go
    go build -o "$work/$tool" "src/$tool.go" src/batch.go
done
python3 tests/media_test.py "$work"
