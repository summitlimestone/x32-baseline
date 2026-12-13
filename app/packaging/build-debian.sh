#!/bin/sh
# Builds the Linux binary inside a Debian 12 container, so it runs on the
# Debian workstation (Debian 12 or newer) no matter what this machine runs.
# Needs podman or docker. Output: build/bin/baseline-manager-debian
set -eu
cd "$(dirname "$0")/.."
ENGINE=$(command -v podman || command -v docker)
GO_VERSION=1.26.0
CACHE=${XDG_CACHE_HOME:-$HOME/.cache}/baseline-manager-build
mkdir -p build/bin "$CACHE/go-mod" "$CACHE/go-build"
"$ENGINE" run --rm \
  -v "$PWD":/src:Z -w /src \
  -v "$CACHE/go-mod":/root/go/pkg/mod:Z \
  -v "$CACHE/go-build":/root/.cache/go-build:Z \
  docker.io/library/debian:bookworm sh -euc "
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      ca-certificates curl gcc libc6-dev pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev >/dev/null
    curl -fsSL https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz | tar -C /usr/local -xz
    export PATH=/usr/local/go/bin:\$PATH GOFLAGS=-buildvcs=false
    go build -tags desktop,production,webkit2_41 -ldflags '-s -w' -o build/bin/baseline-manager-debian .
  "
echo "Built build/bin/baseline-manager-debian"
