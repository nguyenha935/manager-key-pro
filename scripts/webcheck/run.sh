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
shared = shared.replace('/*__ERRCODES__*/{}', '{}')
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

say "không trang nào được tải tài nguyên từ mạng"
# Trang phục vụ từ chính tiến trình plugin, và máy chủ đó không ra được internet
# trong nhiều lần cài. Một thẻ trỏ ra ngoài sẽ chỉ là một ô trống.
for page in internal/web/admin.html internal/portal/portal.html; do
	[ -f "$page" ] || continue
	if grep -nE 'src="http|href="http|@import|//cdn\.' "$page"; then
		echo "   $page tham chiếu tài nguyên ngoài" >&2
		exit 1
	fi
done
echo "   sạch"

say "từ vựng tiêu đề bảng"
node scripts/webcheck/th_vocab.js

say "từ vựng chữ hiển thị và trần độ dài"
node scripts/webcheck/glossary.js

say "xong"
