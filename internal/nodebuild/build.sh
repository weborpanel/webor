#!/usr/bin/env bash
# Same script as weborpanel/node-action build.sh. The laptop client runs it
# inside Ubuntu 22.04 so the uploaded node_modules match the VPS glibc.
set -euo pipefail

app="${WEBOR_APP_PATH:-.}"
entry="${WEBOR_ENTRY:-server.js}"
build="${WEBOR_BUILD:-}"

die() { echo "::error::$1" >&2; exit 1; }

[[ -d "$app" ]] || die "path is not a directory: ${app}"
cd "$app"
orig=$(pwd -P)
[[ -f package.json ]] || die "package.json is required in ${app}"
[[ -f package-lock.json ]] || die "package-lock.json is required in ${app} (this action runs npm ci)"

workspace_root=""
dir=$orig
while [[ "$dir" != "/" ]]; do
  parent=$(dirname "$dir")
  if [[ -f "$parent/package.json" ]] && python3 - "$parent/package.json" <<'PY'
import json, sys
ws = json.load(open(sys.argv[1])).get("workspaces")
sys.exit(0 if ws else 1)
PY
  then
    workspace_root=$parent
    break
  fi
  dir=$parent
done

install_tree() {
  echo "::group::npm ci"
  npm ci
  echo "::endgroup::"

  run_build=""
  if [[ "$build" == "false" || "$build" == "skip" || "$build" == "none" ]]; then
    run_build=""
  elif [[ -n "$build" ]]; then
    run_build="$build"
  elif python3 - <<'PY'
import json, sys
scripts = json.load(open("package.json")).get("scripts") or {}
sys.exit(0 if scripts.get("build") else 1)
PY
  then
    run_build="build"
  fi

  if [[ -n "$run_build" ]]; then
    echo "::group::npm run ${run_build}"
    npm run "$run_build"
    echo "::endgroup::"
  fi

  echo "::group::npm prune --omit=dev"
  npm prune --omit=dev
  echo "::endgroup::"

  local_entry="${entry#./}"
  [[ -f "$local_entry" ]] || die "entry file not found after build: ${local_entry}"
  [[ -d node_modules ]] || die "node_modules is missing after npm ci"
  echo "bundle ready (entry ${local_entry})"
}

if [[ -n "$workspace_root" ]]; then
  echo "parent npm workspace ${workspace_root}; installing this app on its own"
  stage=$(mktemp -d)
  trap 'rm -rf "$stage"' EXIT
  mkdir -p "$stage/app"
  tar -C "$orig" --exclude node_modules -cf - . | tar -C "$stage/app" -xf -
  cd "$stage/app"
  install_tree
  tar -C "$stage/app" -cf - . | tar -C "$orig" -xf -
  cd "$orig"
else
  install_tree
fi
