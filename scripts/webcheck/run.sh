#!/usr/bin/env bash
# Kiểm hai trang nhúng sẵn mà không cần cơ sở dữ liệu hay máy chủ đang chạy.
#
# Hai trang không có bước dựng và không có bộ chạy kiểm thử: mỗi trang là một
# tệp HTML với mã kịch bản nằm trong, nhúng thẳng vào thư viện. Đó là chủ ý (một
# tệp để phục vụ, không phải cài gì), nhưng nó có nghĩa là một lỗi cú pháp chỉ
# lộ ra khi có người mở trang. Kịch bản này dựng bản ĐÃ THAY của từng trang rồi
# bắt trình thông dịch đọc nó.
#
# Dựng bản đã thay chứ không đọc tệp gốc là điểm mấu chốt: chỗ dành sẵn cho bảng
# dịch mã lỗi và cho lớp hàm dùng chung được thay lúc phục vụ, và đã có một lần
# phép thay hụt một cặp ngoặc làm cả tệp hỏng cú pháp ở dòng đầu trong khi tệp
# gốc vẫn hợp lệ.
set -euo pipefail

cd "$(dirname "$0")/../.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

render() {
	python3 - "$1" "$2" <<'PY'
import io, re, sys

page, dest = sys.argv[1], sys.argv[2]
html = io.open(page, encoding='utf-8').read()

# Bảng dịch thật nằm ở tầng Go. Ở đây chỉ cần một đối tượng rỗng: phép kiểm này
# hỏi về CÚ PHÁP, còn nội dung bảng dịch do phép kiểm Go canh.
shared = io.open('internal/webshared/shared.js', encoding='utf-8').read()
html = html.replace('/*__SHARED__*/', shared)
html = html.replace('/*__ERRCODES__*/{}', '{}')

blocks = re.findall(r'<script>(.*?)</script>', html, re.S)
if not blocks:
    raise SystemExit('không có khối script nào trong ' + page)
io.open(dest, 'w', encoding='utf-8').write('\n;\n'.join(blocks))
PY
}

say() { printf '\n== %s\n' "$1"; }

say "dựng bản đã thay và kiểm cú pháp"
render internal/web/admin.html "$out/admin.js"
node --check "$out/admin.js"
echo "   trang quản trị: $(wc -l < "$out/admin.js") dòng, cú pháp hợp lệ"

if [ -f internal/portal/portal.html ]; then
	render internal/portal/portal.html "$out/portal.js"
	node --check "$out/portal.js"
	echo "   trang người dùng: $(wc -l < "$out/portal.js") dòng, cú pháp hợp lệ"
fi
go run ./scripts/webcheck/bandich "$out"
for f in "$out"/*.*.js; do
	node --check "$f"
done
echo "   $(ls "$out"/*.*.js | wc -l | tr -d ' ') bản dịch của hai trang: cú pháp hợp lệ"

say "không trang nào được tải tài nguyên từ mạng"
# Trang phục vụ từ chính tiến trình plugin, và máy chủ đó không ra được internet
# trong nhiều lần cài. Một thẻ trỏ ra ngoài sẽ chỉ là một ô trống.
#
# BẮT CẢ DẠNG GÁN BẰNG JS. Bản trước chỉ tìm src=" và href=" viết trong thẻ, nên
# nó báo "sạch" trong khi trang người dùng nạp Telegram Login Widget bằng
# `s.src = 'https://telegram.org/...'`. Đó là lời gọi ra ngoài duy nhất có thật
# trong cả hai trang, và nó là thứ phép kiểm bỏ sót.
#
# NGOẠI LỆ DUY NHẤT, khai tên: thẻ <a> mở t.me. Đó là một liên kết người dùng
# BẤM để mở Telegram (danh tính Telegram ở trang quản lý), không phải tài nguyên
# trang tự tải. Ngoại lệ cũ cho script Telegram Login Widget đã bỏ cùng widget
# (2026-10-04): để lại nó là để ngỏ đúng cái lỗ phép kiểm này sinh ra để bịt.
NGOAI_LE='<a href="https://t\.me/'
# shared.css NẰM TRONG DANH SÁCH: khối CSS dùng chung đã rời khỏi hai tệp trang,
# nên quét mỗi hai tệp ấy là bỏ sót đúng chỗ một @import hay url(http...) sẽ nằm.
for page in internal/web/admin.html internal/portal/portal.html internal/webshared/shared.css; do
	[ -f "$page" ] || continue
	if grep -nE 'src="http|href="http|@import|url\(["'"'"']?(https?:)?//|//cdn\.|\.src *= *.https?:|\.src *= *..//' "$page" \
		| grep -vE "$NGOAI_LE"; then
		echo "   $page tham chiếu tài nguyên ngoài" >&2
		exit 1
	fi
done
echo "   sạch (một ngoại lệ đã khai: liên kết bấm mở t.me)"

say "không trang nào tự cộng hai khoản đệm"
# Phép cộng cache_read + cache_write là việc của tokenDem trong shared.js. Một
# trang tự cộng lại tức là nó tự vẽ phần đệm theo kiểu riêng, và đó chính là
# cách cột Vào đi sau cột Tổng token một nhịp: một bên "(↻74k)", một bên
# "gồm 73.984 đệm", trên cùng một hàng.
if grep -n "cache_read||0) + Number(l.cache_write" \
	internal/web/admin.html internal/portal/portal.html; then
	echo "   trang trên tự cộng hai khoản đệm, hãy gọi Shared.oVaoToken" >&2
	exit 1
fi
echo "   sạch (phần đệm chỉ vẽ ở shared.js)"

say "không kịch bản nào gọi CLI sqlite3"
# Kịch bản phải chạy được trên máy không có CLI sqlite3: module sqlite3 đã nằm
# sẵn trong python3 của hệ, nên mọi câu hỏi dữ liệu đi qua scripts/sqlq. Đó cũng
# là chỗ DUY NHẤT được nhắc cái tên ấy.
#
# Gate này canh một điều thực tế, không phải một chính sách: hai kịch bản gate
# phải chạy được trên máy đang phục vụ. Nếu sau này CLI ấy được cài lại có chủ
# ý thì bỏ gate này đi, đừng lách nó.
if grep -rnE '(^|[;&|({]|\$\()[[:space:]]*sqlite3[[:space:]]' scripts/ --exclude=sqlq; then
	echo "   kịch bản trên còn gọi CLI sqlite3, hãy dùng scripts/sqlq" >&2
	exit 1
fi
echo "   sạch (mọi câu hỏi dữ liệu đi qua scripts/sqlq)"

say "không trang nào đặt chuỗi key vào URL"
# Chuỗi key khách là bí mật: mỗi lần hiện nó ra, keys_me.go còn ghi một dòng
# audit_log. Đặt nó vào phần truy vấn là ghi nó vào access log của reverse
# proxy, và cổng này LUÔN đứng sau proxy. Ba tuyến /v1/key/* dùng chung
# keyFromRequest, và hàm ấy đọc được Authorization: Bearer, nên trang không có
# lý do nào dùng URL.
#
# KHÔNG nêu thanh địa chỉ, history hay Referer: trang gọi bằng fetch() nên các
# kênh đó không có thật.
node scripts/webcheck/key_in_url.js

say "ô tình trạng phơi trạng thái khoá mã hoá"
node scripts/webcheck/secret_fault.js

say "tên thiết bị của bảng phiên đăng nhập"
node scripts/webcheck/thiet_bi.js

say "ô Gói của đơn hàng"
node scripts/webcheck/don_hang_goi.js

say "bộ đếm lượt của các bộ nạp"
node scripts/webcheck/moi_nhat.js

say "hàm vẽ trang không nuốt lượt điều hướng cũ"
node scripts/webcheck/luot_dieu_huong.js

say "bấm đúp một nút ghi chỉ gửi một lệnh"
node scripts/webcheck/bam_dup.js

say "lệnh mua xong thì báo xong, dù máy chủ bận ngay sau đó"
node scripts/webcheck/mua_xong.js

say "nút Tải thêm key thêm key thật"
node scripts/webcheck/tai_them_key.js

say "bấm Sau liền tay ở log của khách"
node scripts/webcheck/trang_log_khach.js

say "biểu đồ chia cột theo múi giờ người xem"
node scripts/webcheck/mui_gio.js

say "hai người dùng thay nhau trong một tab, đăng xuất hỏng thì báo"
node scripts/webcheck/phien_khach.js

say "gắn và gỡ Telegram hỏi mật khẩu trước"
node scripts/webcheck/go_telegram.js

say "nhịp live không gửi chồng lượt"
node scripts/webcheck/nhip_live.js

say "bảng model và danh sách tick của nguồn Decision khớp nhau"
node scripts/webcheck/chon_model_decision.js

say "lớp mã HTML của CPA gỡ đúng một lần"
node scripts/webcheck/ma_hoa_cpa.js

say "khoá quản trị bị từ chối không gửi lại"
node scripts/webcheck/khoa_bi_tu_choi.js

say "trần đặt trong trang tới máy chủ đúng như đã đặt"
node scripts/webcheck/tran_luu_dung.js

say "hộp thoại quản trị gửi đúng điều đã gõ"
node scripts/webcheck/hop_quan_tri.js

say "tab Combo gửi đúng thứ tự đang hiện và nêu model chỉ lỗi"
node scripts/webcheck/hop_combo.js

say "trang Hệ thống và Log nói đúng điều máy chủ đang giữ"
node scripts/webcheck/so_va_cai_dat.js

say "dữ liệu trong onclick không chạy được mã"
node scripts/webcheck/onclick_an_toan.js

say "tên nhà cung cấp không mượn nhãn credential"
node scripts/webcheck/ten_nha_cung_cap.js

say "nhãn nguồn giá nói đúng giá đang thu"
node scripts/webcheck/nguon_gia.js

say "kiểm bản plugin đang chạy sau deploy"
bash scripts/webcheck/running_plugin.sh

say "deploy chờ máy im rồi mới khởi động lại"
bash scripts/webcheck/deploy_cho_im.sh

say "bản bóng dừng được và không mang bí mật"
bash scripts/webcheck/ban_bong.sh

say "từ vựng tiêu đề bảng"
node scripts/webcheck/th_vocab.js

say "từ vựng chữ hiển thị và trần độ dài"
node scripts/webcheck/glossary.js

say "xong"
