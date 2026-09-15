#!/usr/bin/env bash
# Dừng và xoá bản bóng.
#
# DỪNG BẰNG PID, KHÔNG BẰNG MẪU DÒNG LỆNH. Bản trước dùng `pkill -f` trên máy
# đang phục vụ thật, và ngày 2026-09-15 lệnh ấy làm cliproxyapi.service dừng
# hẳn: ngừng phục vụ 9 phút 39 giây, có lượt 502 tới khách qua cloudflared.
# Nguyên nhân chính xác chưa xác định được, nên cách sửa không dựa vào việc hiểu
# nó: không bao giờ giết theo mẫu nữa, và trước khi giết thì kiểm ba điều.
set -uo pipefail
ROOT="${SHADOW_ROOT:-/tmp/mkp-shadow}"
PIDFILE="$ROOT/shadow.pid"

if [ ! -f "$PIDFILE" ]; then
    rm -rf "$ROOT"
    echo "không có tệp pid, chỉ xoá thư mục bản bóng"
    exit 0
fi

PID="$(cat "$PIDFILE" 2>/dev/null || true)"
case "$PID" in
    ''|*[!0-9]*) echo "tệp pid không phải số, không giết gì" >&2; rm -rf "$ROOT"; exit 0 ;;
esac

# Một: tiến trình còn sống.
if ! kill -0 "$PID" 2>/dev/null; then
    rm -rf "$ROOT"
    echo "tiến trình $PID đã chết, chỉ xoá thư mục bản bóng"
    exit 0
fi

# Hai: dòng lệnh của nó thật sự trỏ vào cấu hình của bản bóng.
CMD="$(tr '\0' ' ' < "/proc/$PID/cmdline" 2>/dev/null || true)"
case "$CMD" in
    *"$ROOT/config.yaml"*) : ;;
    *) echo "pid $PID không chạy cấu hình bản bóng, KHÔNG giết. Dòng lệnh: $CMD" >&2; exit 1 ;;
esac

# Ba: nó không nằm trong cgroup của dịch vụ thật. Đây là phép canh quan trọng
# nhất, vì đúng chỗ này là nơi lần trước đã sập.
CG="$(cat "/proc/$PID/cgroup" 2>/dev/null || true)"
case "$CG" in
    *cliproxyapi.service*)
        echo "pid $PID nằm trong cgroup của dịch vụ thật, KHÔNG giết" >&2
        exit 1 ;;
esac

kill "$PID" 2>/dev/null || true
for _ in $(seq 1 10); do
    kill -0 "$PID" 2>/dev/null || break
    sleep 1
done
rm -rf "$ROOT"
echo "đã dừng pid $PID và xoá bản bóng"
