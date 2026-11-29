#!/bin/sh
# 融合Agent 跨平台发布脚本（Linux / macOS）
#
# 用法：
#   ./scripts/release.sh              # 版本自动取 internal/api.Version（当前 4.1.1）
#   VERSION=2.0.1 ./scripts/release.sh
#   SKIP_WEB=1 ./scripts/release.sh
#
# 产物（dist/release/）：
#   fusionagent-<ver>-linux-amd64.tar.gz
#   fusionagent-<ver>-linux-arm64.tar.gz
#   fusionagent-<ver>-windows-amd64.zip
#   SHA256SUMS.txt / release.json
#
# 说明：SQLite 使用纯 Go 驱动（modernc.org/sqlite），CGO_ENABLED=0 即可交叉编译。

set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# 版本号默认取源码里的 internal/api.Version，避免脚本默认值与实际产品版本漂移
# （Windows 的 release.ps1 早已这么做，Linux 侧原先硬编码 —— 同一类「默认值过期」缺陷）。
# 必须在 cd "$ROOT" 之后读，否则相对路径解析不到源码。
if [ -z "${VERSION:-}" ]; then
  VERSION="$(sed -n 's/.*Version[[:space:]]*=[[:space:]]*"\([0-9][^"]*\)".*/\1/p' internal/api/server.go | head -1)"
  if [ -z "$VERSION" ]; then
    echo "无法从 internal/api/server.go 读取 Version，请用 VERSION=x.y.z 指定" >&2
    exit 1
  fi
fi

echo "== 融合Agent 发布 v$VERSION =="

if [ "${SKIP_WEB:-0}" != "1" ]; then
  echo "[1/5] 构建前端…"
  ( cd web && { [ -d node_modules ] || npm install; } && npm run build )
else
  echo "[1/5] 跳过前端构建"
fi

if [ "${SKIP_TESTS:-0}" != "1" ]; then
  echo "[2/5] 运行单元测试…"
  go test ./... -count=1
else
  echo "[2/5] 跳过测试"
fi

OUT="$ROOT/dist/release"
rm -rf "$OUT"
mkdir -p "$OUT"

COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo nogit)"
DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X fusionagent/internal/api.Version=$VERSION -X fusionagent/internal/api.Commit=$COMMIT"

echo "[3/5] 交叉编译…"
build_one() {
  OS="$1"; ARCH="$2"; EXT="$3"
  NAME="fusionagent-$VERSION-$OS-$ARCH"
  STAGE="$OUT/stage-$OS-$ARCH"
  mkdir -p "$STAGE"

  CGO_ENABLED=0 GOOS="$OS" GOARCH="$ARCH" \
    go build -trimpath -ldflags "$LDFLAGS" -o "$STAGE/fusionagent$EXT" ./cmd/server

  # 随包附带：**脱敏**配置样例（绝不能打包真实 config.json，里面含 API Key）
  cat > "$STAGE/config.json" <<'JSON'
{
  "gateway": {
    "mode": "unified",
    "default": "my-provider",
    "localUrl": "http://127.0.0.1:8890",
    "token": "fusion-local",
    "injectEnv": true,
    "providers": [
      {
        "id": "my-provider",
        "name": "我的上游（请填写）",
        "baseUrl": "https://api.example.com/v1",
        "apiKey": "",
        "models": ["your-model-name"],
        "enabled": true,
        "priority": 0,
        "custom": true,
        "protocol": "both",
        "authStyle": "auto",
        "headers": {}
      }
    ]
  },
  "agents": [],
  "tree": [],
  "shell": "",
  "listen": "127.0.0.1:8890",
  "webDist": "web-dist",
  "exportsDir": "exports",
  "dataDir": "data",
  "defaultAgentId": "fusion",
  "auth": {
    "enabled": true,
    "localBypass": false,
    "sessionHours": 72,
    "totpRequired": false,
    "issuer": "融合Agent",
    "loginPromptMigrated": true
  },
  "version": 9
}
JSON

  [ -d web/dist ] && cp -r web/dist "$STAGE/web-dist"
  [ -f "docs/部署.md" ] && cp "docs/部署.md" "$STAGE/DEPLOY.md"
  [ -f README.md ] && cp README.md "$STAGE/README.md"

  cat > "$STAGE/start.sh" <<EOF
#!/bin/sh
# 融合Agent v$VERSION ($OS-$ARCH)
cd "\$(dirname "\$0")"
exec ./fusionagent -config config.json -web web-dist "\$@"
EOF
  chmod +x "$STAGE/start.sh" "$STAGE/fusionagent$EXT" 2>/dev/null || true

  if [ "$EXT" = ".exe" ]; then
    cat > "$STAGE/start.bat" <<EOF
@echo off
REM 融合Agent v$VERSION ($OS-$ARCH)
"%~dp0fusionagent.exe" -config config.json -web web-dist
pause
EOF
    ( cd "$STAGE" && zip -qr "$OUT/$NAME.zip" . )
    echo "  ✓ $NAME.zip"
  else
    ( cd "$STAGE" && tar -czf "$OUT/$NAME.tar.gz" . )
    echo "  ✓ $NAME.tar.gz"
  fi
  rm -rf "$STAGE"
}

build_one linux amd64 ""
build_one linux arm64 ""
build_one windows amd64 ".exe"

echo "[4/5] 生成 SHA256 校验和…"
( cd "$OUT" && sha256sum * 2>/dev/null | grep -v SHA256SUMS > SHA256SUMS.txt || true )

echo "[5/5] 生成 release.json…"
cat > "$OUT/release.json" <<EOF
{
  "product": "fusionagent",
  "version": "$VERSION",
  "commit": "$COMMIT",
  "builtAt": "$DATE",
  "goVersion": "$(go version)"
}
EOF

echo "完成！产物目录：$OUT"
ls -lh "$OUT"