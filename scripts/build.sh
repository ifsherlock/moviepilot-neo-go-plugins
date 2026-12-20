#!/usr/bin/env bash
set -euo pipefail

build_ui=true
case "${1:-}" in
  '') ;;
  --prebuilt-ui) build_ui=false ;;
  *) printf 'Usage: bash scripts/build.sh [--prebuilt-ui]
' >&2; exit 2 ;;
esac
if [[ $# -gt 1 ]]; then
  printf 'Usage: bash scripts/build.sh [--prebuilt-ui]
' >&2
  exit 2
fi

skip_process="${PLUGIN_SKIP_PROCESS:-false}"
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$root"
export GOWORK=off CGO_ENABLED=0 GO111MODULE=on

for tool in go node cp chmod patch; do
  command -v "$tool" >/dev/null || { printf 'Missing command: %s
' "$tool" >&2; exit 1; }
done
plugin_pack="${MP_PLUGIN_PACK:-mp-plugin-pack}"
command -v "$plugin_pack" >/dev/null || { printf 'Missing mp-plugin-pack: %s
' "$plugin_pack" >&2; exit 1; }
base_url="${PLUGIN_BASE_URL:-}"
[[ -n "$base_url" ]] || { printf 'Set PLUGIN_BASE_URL to this version GitHub Release URL
' >&2; exit 1; }
targets="${PLUGIN_TARGETS:-linux/amd64,linux/arm64,linux/arm/v7,darwin/arm64}"

if [[ -L .runtime ]]; then
  printf '.runtime must be a local build directory, not a symlink
' >&2
  exit 1
fi
mkdir -p .runtime
runtime="$(cd .runtime && pwd -P)"
[[ "$runtime" == "$root/.runtime" ]] || { printf 'Unexpected runtime directory
' >&2; exit 1; }

sdk_module=github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk
cp go.mod .runtime/build.mod
cp go.sum .runtime/build.sum
sdk_version="$(go mod edit -modfile=.runtime/build.mod -json | node -e '
let text = "";
process.stdin.on("data", chunk => text += chunk);
process.stdin.on("end", () => {
  const dependency = JSON.parse(text).Require?.find(item => item.Path === process.argv[1]);
  if (!dependency?.Version || !/^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+].*)?$/.test(dependency.Version)) {
    throw new Error("go.mod must pin the official plugin SDK version");
  }
  process.stdout.write(dependency.Version);
});' "$sdk_module")"
printf 'Preparing official SDK %s
' "$sdk_version"
go mod download -modfile=.runtime/build.mod -json "$sdk_module@$sdk_version" > .runtime/sdk-download.json
sdk_source="$(node -e '
const metadata = require("./.runtime/sdk-download.json");
if (metadata.Error || !metadata.Dir || !metadata.Sum) throw new Error(metadata.Error || "Incomplete SDK download");
process.stdout.write(metadata.Dir);')"
if command -v cygpath >/dev/null; then sdk_source="$(cygpath -u "$sdk_source")"; fi
if [[ -e .runtime/sdk || -L .runtime/sdk ]]; then
  [[ -d .runtime/sdk && ! -L .runtime/sdk && "$(cd .runtime/sdk && pwd -P)" == "$runtime/sdk" ]] || {
    printf 'Refusing to replace an SDK directory outside .runtime
' >&2; exit 1;
  }
  rm -rf -- "$runtime/sdk"
fi
mkdir .runtime/sdk
cp -R "$sdk_source/." .runtime/sdk/
chmod -R u+w .runtime/sdk
cp compat/sdk/storage_subtitle.go .runtime/sdk/storage_subtitle.go
for sdk_patch in compat/sdk/*.patch; do
  patch -s -p1 -d .runtime/sdk < "$sdk_patch"
done
go mod edit -modfile=.runtime/build.mod "-replace=$sdk_module=./.runtime/sdk"
go mod download -modfile=.runtime/build.mod
export GOFLAGS='-modfile=.runtime/build.mod'

go test -mod=readonly ./...
go vet -mod=readonly ./...

if [[ "$build_ui" == true ]]; then
  node web/scripts/run.mjs check
fi
ui_source=web/dist/HyruleSubtitle/ui
[[ -f "$ui_source/iframe.html" ]] || { printf 'Missing built UI entry: %s/iframe.html
' "$ui_source" >&2; exit 1; }
if [[ -e ui || -L ui ]]; then
  [[ -d ui && ! -L ui ]] || { printf 'ui must be a generated directory
' >&2; exit 1; }
  rm -rf -- "$root/ui"
fi
mkdir ui
cp -R "$ui_source/." ui/

validate_args=(plugin validate --build .)
if [[ "$skip_process" == true ]]; then
  validate_args+=(--skip-process)
fi
"$plugin_pack" "${validate_args[@]}"
"$plugin_pack" plugin pack . --out dist --targets "$targets" --registry registry.json --base-url "$base_url"
