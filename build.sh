#!/usr/bin/env bash
# ====== FusionAgent one-click build (Linux/macOS) ======
set -e
ROOT="$(cd "$(dirname "$0")" && pwd)"

echo "[1/3] Download Go modules ..."
cd "$ROOT"
go mod download

echo "[2/3] Build frontend (web -> web/dist) ..."
cd "$ROOT/web"
if [ ! -d node_modules ]; then
  npm install --no-audit --no-fund
fi
npm run build

echo "[3/3] Build backend (fusionagent) ..."
cd "$ROOT"
go build -o fusionagent ./cmd/server

echo ""
echo "Build OK: fusionagent + web/dist"
echo "Run: ./fusionagent  (open http://127.0.0.1:8890)"
