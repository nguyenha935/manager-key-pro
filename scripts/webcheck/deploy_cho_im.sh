#!/usr/bin/env bash
# Cổng tĩnh: deploy không cắt lượt của khách, trên một cây giả.
#
# Kịch bản deploy, phép chờ và phép kiểm tiến trình là bản THẬT, chép sang cây
# giả. Giả là bản dựng, systemctl, curl, và một lớp mỏng quanh sqlq cho thời gian
# trôi: mỗi lần kịch bản hỏi số lượt đang chạy là một nhịp. systemctl giả ghi lại
# lúc bị gọi khởi động lại thì còn mấy lượt đang chạy và tệp nào đang ở chỗ.
set -euo pipefail
cd "$(dirname "$0")/../.."

d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
cay="$d/cay"
so="$d/plugins"
cpa="$d/cpa"
mkdir -p "$cay" "$so" "$cpa" "$d/bin" "$d/proc/4242"

cp -R scripts cpa "$cay"
mv "$cay/scripts/sqlq" "$d/sqlq-that"
# cpa/deploy.sh ghim đường dẫn của máy thật, nên bản chép trỏ sang thư mục giả.
sed -e "s#/root/cliproxyapi#$cpa#g" -e "s#/proc/#$d/proc/#g" cpa/deploy.sh > "$cay/cpa/deploy.sh"
mkdir -p "$cay/cpa/dist"
printf 'cpa-moi' > "$cay/cpa/dist/cli-proxy-api"
chmod +x "$cay/cpa/dist/cli-proxy-api"

# ghi <câu SQL>: sửa tệp dữ liệu giả.
cat > "$d/bin/ghi" <<'GIA'
#!/usr/bin/env python3
import os, sqlite3, sys
db = sqlite3.connect(os.environ["MKP_DB"])
db.executescript(sys.argv[1])
db.close()
GIA
cat > "$cay/scripts/sqlq" <<'GIA'
#!/usr/bin/env bash
case "${2:-}" in *"finalized_at IS NULL"*)
	echo "$(cat "$GIA/plugins/manager-key-pro.so") $(cat "$GIA/cpa/cli-proxy-api")" >> "$GIA/luc-cho"
	if [ "$(wc -l < "$GIA/luc-cho" | tr -d ' ')" = "$KHACH_XONG" ]; then
		ghi "UPDATE requests SET finalized_at = started_at"
	fi ;;
esac
exec "$GIA/sqlq-that" "$@"
GIA
# Bản dựng để lại đúng ba tệp mà go build và build-plugin thật để lại.
cat > "$cay/scripts/build-plugin" <<'GIA'
#!/usr/bin/env bash
printf 'moi' > "$1"
printf 'moi' > "${1%.*}.h"
[ "$KHACH_TOI" = 0 ] || ghi "INSERT INTO requests VALUES ($(date +%s) * 1000, NULL)"
[ "$DUNG_HONG" = 0 ] || exit 1
printf '{"commit_short": "moi"}\n' > "$1.manifest.json"
GIA
cat > "$d/bin/systemctl" <<'GIA'
#!/usr/bin/env bash
case "$*" in
*" restart "*)
	so="$GIA/plugins/manager-key-pro.so"
	chay=$("$GIA/sqlq-that" "$MKP_DB" "SELECT COUNT(*) FROM requests WHERE finalized_at IS NULL")
	echo "$chay lượt, $(cat "$so"), $(cat "$GIA/cpa/cli-proxy-api")" >> "$GIA/khoi-dong"
	echo "7f00-7f01 r-xp 00000000 fd:00 1 /tmp/cliproxy-plugin-manager-key-pro-$(sha256sum "$so" | cut -c1-32).so" > "$MAPS"
	[ "$KET_BAN_CU" = 1 ] || cp "$GIA/cpa/cli-proxy-api" "$GIA/proc/4242/exe" ;;
*ActiveState*) echo active ;;
*MainPID*) echo 4242 ;;
esac
GIA
# Lệnh dừng tới đúng lúc bản mới vừa vào chỗ, trước khi dịch vụ khởi động lại.
cat > "$d/bin/mv" <<'GIA'
#!/usr/bin/env bash
/bin/mv "$@"
[ "$NGAT" = 0 ] || case "${!#}" in "$LIVE" | "$GIA/cpa/cli-proxy-api") kill -TERM "$PPID" ;; esac
GIA
printf '#!/bin/sh\nprintf 200\n' > "$d/bin/curl"
printf '#!/bin/sh\n' > "$d/bin/journalctl"
chmod +x "$d/bin/"* "$cay/scripts/sqlq" "$cay/scripts/build-plugin"

# Kho git thật, để --ref dựng từ một cây làm việc phụ đúng như trên máy chủ.
git init -q "$cay"
git -C "$cay" add -A
git -C "$cay" -c user.name=thu -c user.email=thu@example.invalid -c commit.gpgsign=false \
	commit -qm "cây giả" --no-verify

export PATH="$d/bin:$PATH" GIA="$d" LIVE="$so/manager-key-pro.so" MAPS="$d/maps" MKP_DB="$d/mkp.db"
export SAN=1 NHIP=1 HET=20 TRAN=900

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

# chay <mã thoát phải có> <lệnh>...: dựng lại hiện trường (bản cũ đang chạy, khách
# gọi lần cuối từ 100 giây trước) rồi chạy lệnh. Các biến KHACH_TOI (có khách gọi
# tới trong lúc dựng), KHACH_XONG (lượt đang chạy xong ở nhịp thứ mấy, 0 là không
# bao giờ), DUNG_HONG và KET_BAN_CU (tiến trình không nhận bản CPA mới) đặt trước
# lệnh gọi.
chay() {
	local muon=$1 ma=0
	shift
	rm -f "$so"/* "$cpa"/cli-proxy-api* "$d/luc-cho" "$d/khoi-dong" "$MKP_DB"
	rm -rf "$cpa/backups"
	printf 'cu' > "$LIVE"
	printf '{"commit_short": "cu"}\n' > "$LIVE.manifest.json"
	printf 'cu-hon' > "$LIVE.prev"
	printf 'cpa-cu' > "$cpa/cli-proxy-api"
	cp "$cpa/cli-proxy-api" "$d/proc/4242/exe"
	: > "$d/luc-cho"
	: > "$d/khoi-dong"
	ghi "CREATE TABLE requests (started_at INTEGER, finalized_at INTEGER);
		INSERT INTO requests SELECT ($(date +%s) - g) * 1000, $DANG_CHAY FROM (
		  SELECT 100 AS g UNION SELECT 102 UNION SELECT 104 UNION SELECT 106)"
	(cd "$cay" && "$@") > "$d/ra" 2>&1 || ma=$?
	canh "$ten: mã thoát" "$ma" "$muon"
	[ "$ma" = "$muon" ] || sed 's/^/      /' "$d/ra" >&2
	# Không tệp tạm nào ở lại cạnh plugin hay cạnh CPA, dù xong hay dừng giữa chừng.
	canh "$ten: tệp tạm còn lại" "$(cd "$so" && ls | grep -v -E '^manager-key-pro\.so(\.manifest\.json)?(\.prev)?$' || true)" ""
	canh "$ten: tệp tạm của CPA còn lại" "$(cd "$cpa" && ls | grep -v -E '^(cli-proxy-api|backups)$' || true)" ""
	canh "$ten: cây làm việc phụ còn lại" "$(git -C "$cay" worktree list | wc -l | tr -d ' ')" 1
	canh "$ten: tệp sống lúc đang chờ" "$(sort -u "$d/luc-cho")" "${LUC_CHO-cu cpa-cu}"
}
export KHACH_TOI=0 KHACH_XONG=0 DUNG_HONG=0 KET_BAN_CU=0 NGAT=0
DANG_CHAY=1

ten="máy im sẵn"
chay 0 scripts/deploy-when-idle --ref HEAD
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" "0 lượt, moi, cpa-cu"
canh "$ten: bản lùi" "$(cat "$LIVE.prev")" cu
canh "$ten: ngưỡng tính từ p95" "$(grep -c 'ngưỡng im lặng 2s (p95 đo được 2s' "$d/ra")" 1

ten="khách gọi tới trong lúc dựng"
KHACH_TOI=1 KHACH_XONG=2 TRAN=1 chay 0 scripts/deploy-when-idle
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" "0 lượt, moi, cpa-cu"

ten="khách không dứt tới hết giờ chờ"
KHACH_TOI=1 HET=1 chay 2 scripts/deploy-when-idle --ref HEAD
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" ""
canh "$ten: tệp sống" "$(cat "$LIVE") $(grep -c cu "$LIVE.manifest.json")" "cu 1"
canh "$ten: bản lùi" "$(cat "$LIVE.prev")" cu-hon

ten="dựng hỏng"
LUC_CHO='' DUNG_HONG=1 chay 1 scripts/deploy-when-idle --ref HEAD
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" ""
canh "$ten: tệp sống" "$(cat "$LIVE") $(grep -c cu "$LIVE.manifest.json")" "cu 1"
canh "$ten: bản lùi" "$(cat "$LIVE.prev")" cu-hon

ten="bị dừng giữa lúc thay tệp và khởi động lại"
NGAT=1 chay 0 scripts/deploy-when-idle --ref HEAD
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" "0 lượt, moi, cpa-cu"

ten="tham số gõ sai"
LUC_CHO='' chay 1 scripts/deploy-when-idle --ref=HEAD
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" ""
canh "$ten: tệp sống" "$(cat "$LIVE")" cu

# Đang có sự cố thì gọi thẳng deploy-plugin: nó không chờ ai.
ten="deploy-plugin gọi thẳng"
DANG_CHAY=NULL LUC_CHO='' chay 0 scripts/deploy-plugin
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" "4 lượt, moi, cpa-cu"

ten="thay CPA khi khách đang gọi"
DANG_CHAY=NULL KHACH_XONG=2 chay 0 cpa/deploy.sh
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" "0 lượt, cu, cpa-moi"
canh "$ten: bản sao lưu" "$(cat "$cpa"/backups/*/cli-proxy-api)" cpa-cu

ten="bị dừng giữa lúc thay CPA và khởi động lại"
DANG_CHAY=NULL KHACH_XONG=2 NGAT=1 chay 0 cpa/deploy.sh
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" "0 lượt, cu, cpa-moi"

ten="thay CPA mà khách không dứt"
DANG_CHAY=NULL HET=1 chay 2 cpa/deploy.sh
canh "$ten: lúc khởi động lại" "$(cat "$d/khoi-dong")" ""
canh "$ten: tệp chạy" "$(cat "$cpa/cli-proxy-api")" cpa-cu

ten="tiến trình vẫn chạy bản CPA cũ"
KET_BAN_CU=1 chay 1 cpa/deploy.sh

if [ "$loi" != 0 ]; then
	echo "deploy sai" >&2
	exit 1
fi
echo "   $n phép canh đúng: máy im sẵn, khách gọi tới lúc dựng, hết giờ chờ, dựng hỏng, bị dừng giữa chừng, tham số sai, gọi thẳng, thay CPA"
