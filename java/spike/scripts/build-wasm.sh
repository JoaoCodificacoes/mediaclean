#!/bin/sh
# Builds the WebAssembly reactor into the spike's resources. The output is not committed.
set -eu
root=$(cd "$(dirname "$0")/../../.." && pwd)
mkdir -p "$root/java/spike/src/main/resources" "$root/java/spike/build"
cd "$root"
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -ldflags="-s -w" \
  -o "$root/java/spike/src/main/resources/mediaclean.wasm" ./cmd/mediaclean-wasm
go build -o "$root/java/spike/build/mediaclean-native" ./cmd/mediaclean
go build -o "$root/java/spike/build/mediaclean-serve" ./cmd/mediaclean-serve
echo "built wasm, native CLI and service under java/spike"
