#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
export GOWORK=off CGO_ENABLED=0 GOFLAGS=-mod=readonly

plugin=''
tag=''
prebuilt=false
while (($#)); do
  case "$1" in
    --plugin) plugin="${2:?missing plugin directory}"; shift ;;
    --tag) tag="${2:?missing tag}"; shift ;;
    --prebuilt-ui) prebuilt=true ;;
    *) echo 'Usage: bash scripts/build.sh [--plugin DIR | --tag DIR-vVERSION] [--prebuilt-ui]' >&2; exit 2 ;;
  esac
  shift
done
rows="$(go run ./scripts -plugin "$plugin" -tag "$tag")"
packer="${MP_PLUGIN_PACK:-mp-plugin-pack}"
command -v "$packer" >/dev/null || { echo "Missing packer: $packer" >&2; exit 1; }
base_url="${PLUGIN_BASE_URL:?set PLUGIN_BASE_URL to the release download URL}"
targets="${PLUGIN_TARGETS:-linux/amd64,linux/arm64,linux/arm/v7,darwin/arm64}"
[[ ! -L .runtime && ! -L dist ]] || { echo 'Build directories must not be symlinks' >&2; exit 1; }
mkdir -p .runtime dist
runtime="$(pwd -P)/.runtime"
[[ "$(realpath .runtime)" == "$runtime" ]] || { echo 'Unexpected .runtime path' >&2; exit 1; }
work="$(mktemp -d "$runtime/build.XXXXXXXX")"
cleanup() {
  local resolved
  resolved="$(realpath "$work")" || return 1
  if [[ "$resolved" != "$work" || "$(dirname "$resolved")" != "$runtime" || "$resolved" != "$runtime"/build.???????? ]]; then
    echo "Refusing to clean unexpected path: $resolved" >&2
    return 1
  fi
  rm -rf -- "$resolved"
}
trap cleanup EXIT
mkdir "$work/out"
cp "${PLUGIN_REGISTRY:-registry.json}" "$work/out/registry.json"

prepare_sdk() {
  local module=github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk source
  go mod download "$module"
  source="$(go list -m -f '{{.Dir}}' "$module")"
  if command -v cygpath >/dev/null; then source="$(cygpath -u "$source")"; fi
  cp -R "$source" "$stage/sdk"
  chmod -R u+w "$stage/sdk"
  cp "$src/compat/sdk/storage_subtitle.go.txt" "$stage/sdk/storage_subtitle.go"
  tr -d '\r' < "$src/compat/sdk/sidebar-nav.patch" | patch --batch --forward -p1 -d "$stage/sdk"
  (cd "$stage" && go mod edit "-replace=$module=./sdk")
}

while IFS=$'\t' read -r dir id version binary; do
  echo "Building $id $version ($dir)"
  src="plugins/$dir"
  stage="$work/$dir"
  dest="$stage/$src"
  mkdir -p "$dest"
  cp go.mod go.sum "$stage/"
  if [[ -d "$src/compat/sdk" ]]; then prepare_sdk; fi
  if compgen -G "$src/tests/*.test.cjs" >/dev/null; then node --test "$src"/tests/*.test.cjs; fi
  if [[ -f "$src/ui/package.json" && "$prebuilt" == false ]]; then
    npm --prefix "$src/ui" run build
  fi
  # Preserve the Go import path. Validation writes its binary only into this fresh copy.
  tar -C "$src" --exclude='./web' --exclude='./compat' --exclude=node_modules --exclude=product.md --exclude=.local -cf - . | tar -C "$dest" -xf -
  (cd "$stage" && go test -p 2 "./$src/..." && go vet "./$src/...")
  if [[ -f "$src/web/scripts/run.mjs" ]]; then
    if [[ "$prebuilt" == false ]]; then node "$src/web/scripts/run.mjs" check; fi
    ui="$src/web/dist/$id/ui"
    [[ -f "$ui/iframe.html" ]] || { echo "Missing $ui/iframe.html" >&2; exit 1; }
    cp -R "$ui" "$dest/ui"
  fi
  # Windows resolves executable suffixes even for an absolute path without .exe.
  (cd "$stage" && go build -trimpath -ldflags='-s -w' -o "$src/$binary" "./$src")
  if [[ "$(go env GOOS)" == windows && "$binary" != *.exe ]]; then
    cp "$dest/$binary" "$dest/$binary.exe"
  fi
  validate=(plugin validate)
  if [[ "${PLUGIN_SKIP_PROCESS:-false}" == true ]]; then validate+=(--skip-process); fi
  "$packer" "${validate[@]}" "$dest"
  "$packer" plugin pack --out "$work/out" --targets "$targets" --base-url "$base_url" --registry "$work/out/registry.json" "$dest"
done <<< "$rows"
mv "$work/out/"* dist/
