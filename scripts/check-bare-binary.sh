#!/bin/sh
set -eu

# Linux-only release validation. Docker provides the Go-less/libc-controlled
# runtime; the host is only used to build the artifacts.
if ! command -v docker >/dev/null 2>&1; then
	echo "docker is required for bare binary checks" >&2
	exit 1
fi

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

cd "$root"
mkdir -p "$tmp/artifacts" "$tmp/work"
chmod 777 "$tmp/work"

go build -trimpath -ldflags "-X main.version=bare-check" -o "$tmp/artifacts/zuru-release" ./cmd/zuru
CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=bare-check" -o "$tmp/artifacts/zuru-static" ./cmd/zuru

link_mode() {
	if ldd "$1" 2>&1 | grep -q "not a dynamic executable"; then
		echo static
	else
		echo dynamic
	fi
}

release_mode=$(link_mode "$tmp/artifacts/zuru-release")
static_mode=$(link_mode "$tmp/artifacts/zuru-static")
echo "release artifact link mode: $release_mode"
echo "static candidate link mode: $static_mode"
if [ "$static_mode" != static ]; then
	echo "CGO_ENABLED=0 artifact is not statically linked" >&2
	exit 1
fi

cp "$tmp/artifacts/zuru-static" "$tmp/work/zuru"
chmod 755 "$tmp/work/zuru"

bare() {
	docker run --rm \
		--user "$(id -u):$(id -g)" \
		-e HOME=/work \
		-v "$tmp/work:/work" \
		-w /work \
		alpine:3.21 "$@"
}

# Go is absent in this image. These surfaces do not need source interpretation.
bare ./zuru version >/dev/null
bare ./zuru init >/dev/null
bare ./zuru list >/dev/null

# Host-bound-only tasks are the current bare-binary runtime boundary.
cat >"$tmp/work/Taskfile.go" <<'EOF'
//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs a host-bound command task.
func Default() error {
	return task.Sh("printf bare-ok")
}
EOF
bare ./zuru run >"$tmp/host-only.jsonl"
grep '"type":"run.end"' "$tmp/host-only.jsonl" | grep -q '"status":"ok"'
grep -q 'bare-ok' "$tmp/host-only.jsonl"

# A source-only stdlib import remains outside that boundary without a readable
# GOROOT. The failure must stay explicit rather than becoming a generic trap.
cat >"$tmp/work/Taskfile.go" <<'EOF'
//go:build task

package main

import (
	"io/fs"

	"github.com/podhmo/zuru/task"
)

// Default uses a source-only stdlib package.
func Default() error {
	task.Log("valid", fs.ValidPath("x/y"))
	return nil
}
EOF
if bare ./zuru run >"$tmp/source-only.jsonl" 2>&1; then
	echo "source-only stdlib task unexpectedly succeeded without Go toolchain" >&2
	exit 1
fi
grep -q 'GOROOT could not be determined' "$tmp/source-only.jsonl"
grep -q 'executable file not found' "$tmp/source-only.jsonl"

echo "bare binary checks passed"
