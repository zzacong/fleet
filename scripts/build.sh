#!/usr/bin/env bash
# Build bin/fleet with the version stamped from git (override with VERSION=…).
# The stamp lands in internal/buildinfo.Version via ldflags — the same knob
# npm/build.mjs and GoReleaser set for release builds.
set -euo pipefail

cd "$(dirname "$0")/.."

version="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"

go build -trimpath \
  -ldflags "-X github.com/zzacong/fleet/internal/buildinfo.Version=${version}" \
  -o bin/fleet ./cmd/fleet
