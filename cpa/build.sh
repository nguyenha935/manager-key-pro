#!/usr/bin/env bash
# Build binary CLIProxyAPI, bản NGUYÊN GỐC của upstream.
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

SRC="${CPA_SRC:?đặt CPA_SRC trỏ tới cây nguồn CLIProxyAPI}"
OUT="$(cd "$(dirname "$0")" && pwd)/dist"
export PATH=/usr/local/go/bin:$PATH

cd "$SRC"

# CÂY NGUỒN PHẢI SẠCH, và phép canh này đảo chiều so với bản trước.
#
# Bản trước đòi bản vá phải có mặt. Không còn bản vá nào, nên điều phải canh
# giờ là điều ngược lại: không một thay đổi nào trong cây. Cây bẩn nghĩa là có
# ai đang sửa dở, và build nó rồi deploy là đưa lên máy chủ một thứ không ai
# đọc. Muốn build một cây có thay đổi thì nói rõ bằng CPA_CHO_CAY_BAN=1.
if [ -n "$(git status --porcelain)" ] && [ "${CPA_CHO_CAY_BAN:-}" != "1" ]; then
    echo "Cây nguồn đang có thay đổi chưa cất. Máy chủ phải chạy bản nguyên gốc:" >&2
    git status --short >&2
    echo "Cố ý build cây này thì đặt CPA_CHO_CAY_BAN=1." >&2
    exit 1
fi

TAG="$(git describe --tags --abbrev=0)"
VERSION="${TAG#v}"
COMMIT="$(git rev-parse --short HEAD)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

mkdir -p "$OUT"
BIN="$OUT/cli-proxy-api"


echo "== build $VERSION ($COMMIT)"
go build -trimpath \
    -ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildDate=$BUILD_DATE" \
    -o "$BIN" ./cmd/server

ls -la "$BIN"
sha256sum "$BIN"
