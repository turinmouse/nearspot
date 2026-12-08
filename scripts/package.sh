#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
version=$(sed -n 's/^version=//p' module/module.prop)
mkdir -p build dist
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=$version" -o build/nearspotd-arm64 ./cmd/nearspotd
rm -rf build/stage
mkdir -p build/stage/bin/arm64
cp -R module/. build/stage/
cp build/nearspotd-arm64 build/stage/bin/arm64/nearspotd
if ./scripts/build-bridge.sh; then cp build/bridge.jar build/stage/
elif [ "${ALLOW_MISSING_BRIDGE:-0}" = 1 ]; then echo 'WARNING: INCOMPLETE MODULE, bridge.jar omitted' >&2
else exit 1
fi
out="$PWD/dist/nearspot-$version.zip"
rm -f "$out"
(cd build/stage && zip -qr "$out" .)
unzip -l "$out"
if command -v sha256sum >/dev/null; then sha256sum "$out"; else shasum -a 256 "$out"; fi
