#!/usr/bin/env bash
# Đưa cây nguồn về một tag rồi áp bản vá lọc danh sách model.
#
# Không tự ý bỏ qua thay đổi đang có: cây bẩn thì dừng, vì ghi đè công việc
# dở dang của người khác là mất dữ liệu không lấy lại được.
set -euo pipefail

SRC="${CPA_SRC:-/root/dev/cliproxyapi-src}"
TAG="${1:-v7.2.151}"
HERE="$(cd "$(dirname "$0")" && pwd)"

cd "$SRC"

if [ -n "$(git status --porcelain)" ]; then
    echo "Cây nguồn đang có thay đổi chưa cất. Cất hoặc bỏ trước đã:" >&2
    git status --short >&2
    exit 1
fi

echo "== đưa về $TAG"
git checkout -q "$TAG"

# Áp theo thứ tự số. Hai bản vá không đụng chung tệp nào, nên dùng riêng lẻ
# được, nhưng plugin cần cả hai: bản 0001 cho danh sách model, bản 0002 cho mã
# request tới cổng chọn credential.
for patch in "$HERE"/0*.patch; do
    echo "== áp $(basename "$patch")"
    git apply --3way "$patch"
done

echo "== đã áp, thay đổi hiện có:"
git status --short
