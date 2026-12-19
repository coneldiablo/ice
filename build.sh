#!/bin/sh
set -eu
cd "$(dirname "$0")"
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" docs/
cp "$(go env GOROOT)/LICENSE" docs/go-LICENSE.txt
GOOS=js GOARCH=wasm go build -mod=readonly -buildvcs=false -trimpath -ldflags="-s -w" -o docs/ice.wasm ./cmd/web
