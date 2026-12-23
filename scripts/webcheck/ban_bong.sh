#!/usr/bin/env bash
# Cổng tĩnh: scripts/shadow dựng, canh và dừng bản bóng, trên một cây giả.
#
# up.sh, down.sh, config.py và sqlq là bản THẬT, chép sang cây giả. Giả là binary
# CPA, tệp dữ liệu và cấu hình "thật", /proc, setsid, ss, curl, và mô-đun yaml (máy
# chạy cổng này có thể không cài nó; JSON là một phần của YAML).
set -euo pipefail
cd "$(dirname "$0")/../.."

# Binary giả và đồng hồ canh giờ tự thoát khi thư mục này mất, nên không tiến trình
# nào sống sót qua cổng này.
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
cay="$d/cay"
mkdir -p "$cay" "$d/bin" "$d/py" "$d/proc" "$d/plugins"
cp -R scripts "$cay"
sed "s#/proc/#$d/proc/#g" scripts/shadow/down.sh > "$cay/scripts/shadow/down.sh"
printf 'mkp' > "$d/plugins/manager-key-pro.so"

cat > "$d/py/yaml.py" <<'GIA'
import json
safe_load = json.loads
def safe_dump(o, **_): return json.dumps(o, indent=1)
GIA
cat > "$d/that.yaml" <<'GIA'
{"port": 8317, "claude-api-key": ["bi-mat"], "api-keys": {"codex": ["bi-mat"]},
 "plugins": {"configs": {"manager-key-pro": {"encryption_key": "khoa", "cpa_config_path": "bi-mat"}, "khac": {"enabled": true}}}}
GIA
# Tệp dữ liệu "thật" mang đúng lược đồ thật, mọi bảng có cột bí mật được gieo một
# hàng, và để nguyên phần WAL chưa nhập như khi CPA đang chạy.
cat > "$d/gieo.py" <<'GIA'
import os, sqlite3, sys
db = sqlite3.connect(sys.argv[1], isolation_level=None)
db.execute("PRAGMA journal_mode = wal")
db.execute("PRAGMA wal_autocheckpoint = 0")
db.executescript(open(sys.argv[2], encoding="utf-8").read())
db.execute("PRAGMA foreign_keys = off")
for (bang,) in db.execute("SELECT name FROM sqlite_master WHERE type = 'table'").fetchall():
    cot = [c for c in db.execute("SELECT name, pk, \"notnull\", dflt_value FROM pragma_table_info(?)", (bang,))]
    if bang == "extra_source_key_bases" or {"key_cipher", "headers"} & {c[0] for c in cot}:
        ten = [c[0] for c in cot if c[1] or (c[2] and c[3] is None) or c[0] in ("key_cipher", "headers")]
        db.execute("INSERT INTO %s (%s) VALUES (%s)" % (bang, ",".join(ten), ",".join("?" * len(ten))), ["bi-mat"] * len(ten))
for khoa in ("telegram_bot_token", "telegram_webhook_secret", "tunnel_mode", "cpa_config_path"):
    db.execute("INSERT INTO settings VALUES (?, 'bi-mat')", (khoa,))
db.execute("INSERT INTO settings VALUES ('portal_path', '/user')")
os._exit(0)
GIA
# noi_co <tệp.db>: các bảng còn chữ bi-mat.
cat > "$d/noi_co.py" <<'GIA'
import sqlite3, sys
db = sqlite3.connect("file:%s?mode=ro" % sys.argv[1], uri=True)
bang = [h[0] for h in db.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")]
print(" ".join(b for b in bang if any("bi-mat" in h for h in db.execute("SELECT * FROM " + b))))
GIA

cat > "$d/cli-proxy-api" <<'GIA'
#!/usr/bin/env bash
echo "CPA giả"
[ "$LI" = 0 ] || trap '' TERM
[ "$LAM_MOI" = 0 ] || echo "credential refresh"
mkdir -p "$GIA/proc/$$"
echo "$0 $*" > "$GIA/proc/$$/cmdline"
echo "0::/user.slice/ban-bong.scope" > "$GIA/proc/$$/cgroup"
echo $$ > "$GIA/pid"
while [ -d "$GIA" ]; do /bin/sleep 0.1; done
GIA
cat > "$d/bin/sleep" <<'GIA'
#!/bin/sh
# Một giây của các vòng chờ rút ngắn lại; hạn sống thì ngủ thật.
[ "$1" != 1 ] || exec /bin/sleep 0.05
i=0
while [ -d "$GIA" ] && [ $i -lt $(($1 * 10)) ]; do /bin/sleep 0.1; i=$((i + 1)); done
GIA
printf '#!/bin/sh\nexec "$@"\n' > "$d/bin/setsid"
printf '#!/bin/sh\n[ "$KHONG_LEN" = 0 ] && [ -s "$GIA/pid" ]\n' > "$d/bin/curl"
printf '#!/bin/sh\n[ "$RA_NGOAI" = 0 ] || echo "LISTEN 0 4096 0.0.0.0:18319 0.0.0.0:*"\n' > "$d/bin/ss"
chmod +x "$d/bin/"* "$d/cli-proxy-api" "$cay/scripts/shadow/down.sh"
python3 "$d/gieo.py" "$d/that.db" internal/store/schema.sql

export PATH="$d/bin:$PATH" PYTHONPATH="$d/py" GIA="$d" SHADOW_ROOT="$d/bong"
export LIVE_DB="$d/that.db" LIVE_CFG="$d/that.yaml" LIVE_PLUGINS="$d/plugins" SHADOW_BIN="$d/cli-proxy-api"
export LAM_MOI=0 KHONG_LEN=0 RA_NGOAI=0 LI=0
umask 022

loi=0
n=0
# canh <tên> <có> <muốn>
canh() {
	n=$((n + 1))
	if [ "$2" != "$3" ]; then
		printf '   SAI: %s, có [%s], muốn [%s]\n' "$1" "$2" "$3" >&2
		loi=1
	fi
}
# len <kịch bản up.sh>: dựng bản bóng. ma là mã thoát, pid là tiến trình vừa dựng.
# Đọc qua ống như khi gọi qua ssh: ai còn giữ đầu ghi thì lệnh gọi treo theo.
len() {
	rm -f "$d/pid"
	ma=0
	(cd "$cay" && "$1") 2>&1 | cat > "$d/ra.tam" || ma=$?
	pid=$(cat "$d/pid" 2>/dev/null || true)
}
song() {
	[ -n "$1" ] || { echo "chưa từng chạy"; return; }
	kill -0 "$1" 2>/dev/null && echo sống || echo chết
}
# cho_chet <pid>: chờ tối đa 5 giây.
cho_chet() {
	for _ in $(seq 50); do
		[ "$(song "$1")" = sống ] || return 0
		/bin/sleep 0.1
	done
}

# Gọi đúng như README hướng dẫn: đường dẫn tương đối từ gốc kho.
export SHADOW_TTL=600
len scripts/shadow/up.sh
canh "dựng: mã thoát" "$ma" 0
[ "$ma" = 0 ] || sed 's/^/      /' "$d/ra.tam" >&2
canh "dựng: tiến trình" "$(song "$pid")" sống
canh "dựng: bí mật của tệp thật" "$(python3 "$d/noi_co.py" "$d/that.db")" \
	"embed_providers extra_source_key_bases extra_source_keys extra_sources keys rerank_providers settings systemone_sources"
# Key của khách ở lại: shadowcheck gọi bằng nó, và chỉ tới máy chủ bóng.
canh "dựng: bí mật còn trong bản sao" "$(python3 "$d/noi_co.py" "$SHADOW_ROOT/mkp.db")" keys
canh "dựng: cài đặt khác ở lại" "$(scripts/sqlq "$SHADOW_ROOT/mkp.db" "SELECT key, value FROM settings")" "portal_path|/user"
canh "dựng: khoá thật trong cấu hình bóng" "$(grep -c bi-mat "$SHADOW_ROOT/config.yaml")" 0
canh "dựng: tệp người khác đọc được" "$(find "$SHADOW_ROOT" -perm -040 -o -perm -004)" ""

for ca in LAM_MOI RA_NGOAI KHONG_LEN; do
	export "$ca=1"
	len scripts/shadow/up.sh
	export "$ca=0"
	canh "$ca: mã thoát" "$ma" 1
	cho_chet "$pid"
	canh "$ca: tiến trình" "$(song "$pid")" chết
	canh "$ca: thư mục bản bóng" "$(ls -d "$SHADOW_ROOT" 2>/dev/null || true)" ""
done

# CPA không chịu dừng êm thì vẫn phải dừng được.
export LI=1
len scripts/shadow/up.sh
export LI=0
"$cay/scripts/shadow/down.sh" >/dev/null 2>&1 || true
cho_chet "$pid"
canh "CPA lì: tiến trình" "$(song "$pid")" chết

# Hỏng trước khi có tiến trình thì bản sao dữ liệu, lúc ấy còn nguyên khoá, không ở lại.
LIVE_CFG="$d/khong-co.yaml" len scripts/shadow/up.sh
canh "dựng hỏng: mã thoát" "$ma" 1
canh "dựng hỏng: thư mục bản bóng" "$(ls -d "$SHADOW_ROOT" 2>/dev/null || true)" ""

# Đồng hồ của bản trước không được dừng bản sau.
export SHADOW_TTL=2
len "$cay/scripts/shadow/up.sh"
canh "hai bản nối nhau: lệnh gọi trả về khi bản bóng còn sống" "$(song "$pid")" sống
export SHADOW_TTL=5
truoc=$pid
len "$cay/scripts/shadow/up.sh"
canh "hai bản nối nhau: bản trước" "$(song "$truoc")" chết
/bin/sleep 3
canh "hai bản nối nhau: bản sau qua hạn của bản trước" "$(song "$pid")" sống
cho_chet "$pid"
canh "hết hạn: tiến trình" "$(song "$pid")" chết

if [ "$loi" != 0 ]; then
	echo "bản bóng sai" >&2
	exit 1
fi
echo "   $n phép canh đúng: bản sao không mang bí mật, hạn sống, ba lần dừng vì mất an toàn, CPA lì, dựng hỏng"
