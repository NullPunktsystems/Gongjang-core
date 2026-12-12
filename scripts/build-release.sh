#!/usr/bin/env bash
set -euo pipefail
TS="${NULLPUNKT_BUILD_TIMESTAMP:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
LDFLAGS="-s -w -X github.com/NullPunktsystems/Gongjang-core/pkg/license.BuildTimestamp=${TS}"
OUT_DIR="${1:-dist}"
mkdir -p "$OUT_DIR"
CGO_ENABLED=0 go build -ldflags "$LDFLAGS" -o "$OUT_DIR/np-keygen" ./cmd/np-keygen
CGO_ENABLED=0 go build -ldflags "$LDFLAGS" -o "$OUT_DIR/np-license-api" ./cmd/np-license-api
echo "Built np-keygen and np-license-api in $OUT_DIR (BuildTimestamp=${TS})"
