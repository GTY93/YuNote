#!/usr/bin/env bash
# Local build: compile the Vue frontend, embed it into the Go binary.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT/web"
if [ ! -d node_modules ]; then
  npm ci --no-audit --no-fund
fi
npm run build
rm -rf "$ROOT/server/web/dist"
mkdir -p "$ROOT/server/web/dist"
cp -r "$ROOT/web/dist/." "$ROOT/server/web/dist/"
cd "$ROOT/server"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$ROOT/bin/yunote" .
echo "built $ROOT/bin/yunote"
