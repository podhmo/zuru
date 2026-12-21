#!/bin/sh
set -eu
out=${1:-examples/_site}
bindir=$(mktemp -d)
trap 'rm -rf "$bindir"' EXIT
go build -o "$bindir/zuru" ./cmd/zuru
go run ./internal/tool/examplesite -root . -out "$out" -zuru "$bindir/zuru"
printf 'wrote %s\n' "$out" >&2
