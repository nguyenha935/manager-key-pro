#!/usr/bin/env bash
# Dựng một bản CPA BÓNG để kiểm đầu cuối mà không chạm bản chạy thật.
#
# VÌ SAO CẦN. Phần lớn hành vi của plugin chỉ xuất hiện khi có máy chủ thật
# gọi hook thật: mã từ chối của cổng chọn credential, danh sách model lọc theo
# key, thứ tự các cổng chặn. Phép kiểm trong gói không dựng được chuỗi đó, và
# bản chạy thật thì không phải chỗ để thử.
#
# LUẬT AN TOÀN, KHÔNG ĐƯỢC PHÁ:
#
# 1. Thư mục xác thực RỖNG. Một bản bóng trỏ vào thư mục xác thực thật sẽ đi
#    làm mới token của từng credential, và với nhà cung cấp có xoay vòng
#    refresh token thì bản thật mất credential. Đã suýt xảy ra ngày
#    2026-09-15: bản bóng chạy ba phút và gọi làm mới 66 credential.
# 2. MỌI khoá khai thẳng trong cấu hình đều bị vứt. Chúng là khoá thật và tốn
#    tiền thật.
# 3. Credential duy nhất là một nhà cung cấp tương thích OpenAI GIẢ, trỏ về
#    cổng 9 của chính máy này. Không ai nghe ở đó, nên kể cả một lượt gọi lọt
#    qua cổng chặn cũng không ra được Internet.
# 4. Cơ sở dữ liệu là BẢN SAO, và config.py gỡ khỏi bản sao mọi khoá nhà cung cấp,
#    bot Telegram và đường hầm.
set -euo pipefail
# Cấu hình và dữ liệu bóng nằm trong /tmp mà mang khoá mã hoá và key của khách: chỉ
# người chạy được đọc.
umask 077

# Lấy đường dẫn đầy đủ TRƯỚC khi đổi thư mục: sau `cd "$ROOT"` thì $0 tương đối
# không còn trỏ về đây, và mọi lần gọi down.sh để dừng khẩn đều trượt.
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="${SHADOW_ROOT:-/tmp/mkp-shadow}"
LIVE_DB="${LIVE_DB:-/root/cliproxyapi/mkp.db}"
LIVE_CFG="${LIVE_CFG:-/root/cliproxyapi/config.yaml}"
LIVE_PLUGINS="${LIVE_PLUGINS:-/root/cliproxyapi/plugins/linux/amd64}"
BIN="${SHADOW_BIN:-/root/cliproxyapi/cli-proxy-api}"
PORT="${SHADOW_PORT:-18319}"
PORTAL="${SHADOW_PORTAL:-18791}"

"$HERE/down.sh" >/dev/null 2>&1 || true
# Tới khi có đồng hồ hạn sống, hỏng ở đâu cũng phải dọn: bản sao dữ liệu còn nguyên khoá
# cho tới cuối config.py.
trap '"$HERE/down.sh" >/dev/null 2>&1' EXIT

mkdir -p "$ROOT/auth" "$ROOT/plugins/linux/amd64"
cp "$LIVE_PLUGINS/manager-key-pro.so" "$ROOT/plugins/linux/amd64/"
"$HERE/../sqlq" --backup "$LIVE_DB" "$ROOT/mkp.db"

SHADOW_ROOT="$ROOT" PORT="$PORT" PORTAL="$PORTAL" LIVE_CFG="$LIVE_CFG" \
    python3 "$HERE/config.py"

# Thư mục xác thực phải rỗng. Kiểm lại chứ không tin.
if [ "$(ls -A "$ROOT/auth" | wc -l)" -ne 0 ]; then
    echo "thư mục xác thực bóng KHÔNG rỗng, dừng" >&2
    exit 1
fi

cd "$ROOT"
setsid nohup "$BIN" -config "$ROOT/config.yaml" > "$ROOT/out.log" 2>&1 < /dev/null &
SHADOW_PID=$!
disown
# Ghi PID ra tệp. down.sh dừng bằng CHÍNH pid này, không bằng mẫu dòng lệnh:
# xem đầu down.sh để biết vì sao.
echo "$SHADOW_PID" > "$ROOT/shadow.pid"

# Hạn sống, để một bản bị bỏ quên không chạy suốt nhiều giờ. Bản ấy có thể đã
# dừng và một bản khác đã lên trước khi hết giờ, nên đồng hồ chỉ dừng đúng pid của
# mình. Nó không giữ đầu ra, kẻo lệnh gọi qua ssh treo tới hết giờ.
TTL="${SHADOW_TTL:-1800}"
( sleep "$TTL"; [ "$(cat "$ROOT/shadow.pid")" = "$SHADOW_PID" ] && "$HERE/down.sh" ) >/dev/null 2>&1 </dev/null &
disown
trap - EXIT

for i in $(seq 1 40); do
    sleep 1
    if curl -fsS -o /dev/null -m 3 "http://127.0.0.1:$PORTAL/health" 2>/dev/null; then
        echo "bản bóng khoẻ sau ${i}s: máy chủ :$PORT, cổng người dùng :$PORTAL"
        break
    fi
    if [ "$i" -eq 40 ]; then
        echo "bản bóng KHÔNG lên. Nhật ký:" >&2
        tail -30 "$ROOT/out.log" >&2
        "$HERE/down.sh"
        exit 1
    fi
done

# Phải là 0. Một dòng làm mới credential nghĩa là luật 1 đã bị phá.
REFRESH="$(grep -ci 'credential refresh' "$ROOT/out.log" || true)"
echo "số lần làm mới credential: $REFRESH (phải là 0)"
[ "$REFRESH" -eq 0 ] || { echo "PHÁ LUẬT AN TOÀN, dừng bản bóng" >&2; "$HERE/down.sh"; exit 1; }

# Cổng phải CHỈ nghe trên loopback. Kiểm bằng ss chứ không tin vào cấu hình:
# tên khoá bind có thể đổi giữa các bản máy chủ, và một bản bóng mở ra mạng thì
# nguy hiểm hơn là không có bản bóng.
if ss -lptn 2>/dev/null | grep -qE "[^0-9.]0\.0\.0\.0:$PORT|[^0-9.]\*:$PORT"; then
    echo "bản bóng đang nghe NGOÀI loopback ở cổng $PORT, dừng lại" >&2
    "$HERE/down.sh"
    exit 1
fi

echo "hạn sống: ${TTL}s"

echo "binary: $(head -1 "$ROOT/out.log")"
