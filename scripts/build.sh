#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0
export GOWORK=off
target="${GOOS:-linux}"
plugin_flags="$(GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" go run -mod=readonly ./scripts/pluginversions)"
case "$target" in windows|linux) ;; *) echo "Target OS must be windows or linux" >&2; exit 1 ;; esac
if [ "$#" -ne 0 ]; then echo "Usage: build.sh" >&2; exit 1; fi
export GOOS="$target"
suffix=""
if [ "$target" = windows ]; then suffix=.exe; fi
if [ -L build ] || [ -L "build/$target" ] || [ -L "build/$target/plugins" ]; then
    echo "Build output must not be a link" >&2
    exit 1
fi
output_root="$(pwd -P)/build/$target"
module="$output_root/plugins/musicfs.plugin.source.localfiles.wasm"
GOOS=wasip1 GOARCH=wasm go build -mod=readonly -trimpath -ldflags="$plugin_flags" -o "$module" ./plugins/source/localfiles/cmd/musicfs-plugin-local
if command -v sha256sum >/dev/null 2>&1; then digest=$(sha256sum "$module"); else digest=$(shasum -a 256 "$module"); fi
plugin_flags="$plugin_flags -X github.com/fnMrRice/MusicFS-server/sdk/bundledplugin.LocalFilesWasmSHA256=${digest%% *}"
go build -mod=readonly -trimpath -ldflags="$plugin_flags" -o "$output_root/musicfs$suffix" ./src/app/musicfs
