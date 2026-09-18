#!/usr/bin/env bash
# Trả lại binary CLIProxyAPI từ một thư mục sao lưu của deploy.sh.
set -euo pipefail

BACKUP="${1:-}"
LIVE="/root/cliproxyapi/cli-proxy-api"
UNIT="cliproxyapi"
# Cổng người dùng của plugin, KHÔNG phải cổng của máy chủ: máy chủ không có
# tuyến /health (nó trả 404). Kiểm ở đây mạnh hơn, vì nó chỉ trả lời khi cả
# máy chủ lẫn plugin đã lên.
HEALTH="${CPA_HEALTH:-http://127.0.0.1:8788/health}"

if [ -z "$BACKUP" ]; then
    echo "Dùng: $0 <thư mục sao lưu>" >&2
    ls -1dt /root/cliproxyapi/backups/cpa-* 2>/dev/null | head -5 >&2
    exit 1
fi
[ -f "$BACKUP/cli-proxy-api" ] || { echo "Không thấy binary trong $BACKUP" >&2; exit 1; }

STAMP="$(date +%Y%m%d-%H%M%S)"
cp "$BACKUP/cli-proxy-api" "$LIVE.rollback-$STAMP"
chmod 755 "$LIVE.rollback-$STAMP"
mv -f "$LIVE.rollback-$STAMP" "$LIVE"

systemctl --user restart "$UNIT"
for i in $(seq 1 30); do
    sleep 1
    curl -fsS -o /dev/null -m 3 "$HEALTH" 2>/dev/null && {
        echo "== đã lùi về $BACKUP, khoẻ sau ${i}s"; exit 0; }
done
journalctl --user -u "$UNIT" -n 40 --no-pager >&2
exit 1
