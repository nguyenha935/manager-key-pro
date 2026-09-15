#!/usr/bin/env bash
# Build binary CLIProxyAPI đã vá.
#
# Cờ build soi gương đúng .github/workflows/release.yaml của upstream. Hai
# điều bắt buộc giữ:
#
# -s -w, vì bản chính thức bị lược ký hiệu. Thiếu nó binary phình thêm 20MB
# mà không đổi hành vi, và mọi phép so kích thước với bản cũ thành vô nghĩa.
#
# main.Version PHẢI đúng số của tag, KHÔNG gắn thêm dấu gì. Nó chảy thẳng ra
# ngoài: User-Agent gửi nhà cung cấp và tiêu đề X-Msh-Version của Kimi. Dấu
# riêng của bản vá đặt ở main.Commit, chỗ chỉ hiện trong một tiêu đề của cổng
# quản trị.
set -euo pipefail

SRC="${CPA_SRC:-/root/dev/cliproxyapi-src}"
OUT="$(cd "$(dirname "$0")" && pwd)/dist"
export PATH=/usr/local/go/bin:$PATH

cd "$SRC"

# Bản vá phải thật sự có mặt. Build một cây chưa vá rồi deploy nó là cách
# lặng lẽ nhất để mất hook mà không ai biết.
if ! [ -d sdk/api/modelvisibility ]; then
    echo "Cây nguồn chưa áp bản vá: thiếu sdk/api/modelvisibility. Chạy ./apply.sh trước." >&2
    exit 1
fi

TAG="$(git describe --tags --abbrev=0)"
VERSION="${TAG#v}"
COMMIT="$(git rev-parse --short HEAD)+modelvisibility"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

mkdir -p "$OUT"
BIN="$OUT/cli-proxy-api"

echo "== vet"
go vet ./sdk/api/modelvisibility/ ./internal/pluginhost/

echo "== build $VERSION ($COMMIT)"
go build -trimpath \
    -ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildDate=$BUILD_DATE" \
    -o "$BIN" ./cmd/server

ls -la "$BIN"
sha256sum "$BIN"
