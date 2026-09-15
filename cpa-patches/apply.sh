#!/usr/bin/env bash
# Đưa cây nguồn về một tag rồi áp bản vá lọc danh sách model.
#
# Không tự ý bỏ qua thay đổi đang có: cây bẩn thì dừng, vì ghi đè công việc
# dở dang của người khác là mất dữ liệu không lấy lại được.
set -euo pipefail

SRC="${CPA_SRC:-/root/dev/cliproxyapi-src}"
TAG="${1:-v7.2.151}"
PATCH="$(cd "$(dirname "$0")" && pwd)/0001-model-visibility-hook.patch"

cd "$SRC"

if [ -n "$(git status --porcelain)" ]; then
    echo "Cây nguồn đang có thay đổi chưa cất. Cất hoặc bỏ trước đã:" >&2
    git status --short >&2
    exit 1
fi

echo "== đưa về $TAG"
git checkout -q "$TAG"

echo "== áp bản vá"
git apply --3way "$PATCH"

echo "== đã áp, thay đổi hiện có:"
git status --short
