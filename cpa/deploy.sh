#!/usr/bin/env bash
# Thay binary CLIProxyAPI đang chạy bằng bản đã vá.
#
# Thứ tự cố ý: sao lưu trước, chép sang cùng phân vùng, đổi tên NGUYÊN TỬ,
# rồi mới khởi động lại. Chép đè lên tệp đang chạy là cách làm hỏng một
# tiến trình đang sống.
#
# cliproxyapi là unit NGƯỜI DÙNG, không phải unit hệ thống: mọi lệnh
# systemctl ở đây phải có --user, đúng như scripts/deploy-plugin của plugin.
# Thiếu nó lệnh báo "Unit not found" SAU KHI binary đã bị thay, tức đĩa mang
# bản mới còn tiến trình vẫn là bản cũ.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
NEW="$HERE/dist/cli-proxy-api"
LIVE="/root/cliproxyapi/cli-proxy-api"
UNIT="cliproxyapi"
# Cổng người dùng của plugin, KHÔNG phải cổng của máy chủ: máy chủ không có
# tuyến /health (nó trả 404). Kiểm ở đây mạnh hơn, vì nó chỉ trả lời khi cả
# máy chủ lẫn plugin đã lên.
HEALTH="${CPA_HEALTH:-http://127.0.0.1:8788/health}"
STAMP="$(date +%Y%m%d-%H%M%S)"
BACKUP="/root/cliproxyapi/backups/cpa-modelvisibility-$STAMP"

[ -x "$NEW" ] || { echo "Chưa có binary ở $NEW. Chạy ./build.sh trước." >&2; exit 1; }

# Kiểm unit TRƯỚC khi đụng vào binary: thà dừng lúc chưa thay còn hơn dừng
# lúc đã thay xong.
systemctl --user cat "$UNIT" >/dev/null 2>&1 || {
    echo "Không thấy unit người dùng $UNIT." >&2; exit 1; }

echo "== sao lưu binary đang chạy vào $BACKUP"
mkdir -p "$BACKUP"
cp -p "$LIVE" "$BACKUP/cli-proxy-api"
sha256sum "$BACKUP/cli-proxy-api" > "$BACKUP/sha256.txt"

echo "== đặt binary mới cạnh chỗ cũ rồi đổi tên nguyên tử"
cp "$NEW" "$LIVE.new-$STAMP"
chmod 755 "$LIVE.new-$STAMP"
mv -f "$LIVE.new-$STAMP" "$LIVE"

echo "== khởi động lại"
systemctl --user restart "$UNIT"

echo "== chờ dịch vụ trả lời (tối đa 30s)"
for i in $(seq 1 30); do
    sleep 1
    if curl -fsS -o /dev/null -m 3 "$HEALTH" 2>/dev/null; then
        echo "   khoẻ sau ${i}s"
        break
    fi
    if [ "$i" -eq 30 ]; then
        echo "   KHÔNG khoẻ sau 30s. Nhật ký:" >&2
        journalctl --user -u "$UNIT" -n 40 --no-pager >&2
        echo "   Lùi bằng: $HERE/rollback.sh $BACKUP" >&2
        exit 1
    fi
done

# Tiến trình phải chạy ĐÚNG tệp mới, không phải inode cũ đã bị xoá.
PID="$(systemctl --user show "$UNIT" -p MainPID --value)"
DELETED="$(grep -c '(deleted)' "/proc/$PID/maps" 2>/dev/null || true)"
echo "== pid $PID, số ánh xạ đã bị xoá: ${DELETED:-0}"

echo "== xong, bản sao lưu ở $BACKUP"
journalctl --user -u "$UNIT" -n 12 --no-pager | tail -12
