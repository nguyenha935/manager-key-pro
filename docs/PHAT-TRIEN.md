# Phát triển

Kiến trúc và lý do đằng sau từng quyết định nằm ở [ARCHITECTURE.md](../ARCHITECTURE.md). Đọc tệp đó
trước khi sửa bất cứ thứ gì trên đường tiền.

## Chạy thử

```bash
go test -buildvcs=false ./...
bash scripts/webcheck/run.sh     # cú pháp và từ vựng của hai trang nhúng sẵn
scripts/uicheck                  # trình duyệt thật vẽ hai trang, trên bản sao
```

Cờ `-buildvcs=false` là bắt buộc trong cây làm việc phụ của git; thiếu nó thì
trình dựng hỏng vì một lý do không liên quan tới mã.

`webcheck` và `uicheck` hỏi hai chuyện khác nhau và không thay được nhau.
`webcheck` chỉ đọc mã kịch bản, không bao giờ vẽ trang ra, nên nó không thấy
được bố cục. `uicheck` dựng `cmd/mkpdev` trên một bản sao dữ liệu, chỉ nghe
loopback, rồi cho trình duyệt thật đi hết các trang ở cả màn rộng và màn 430px; biến môi
trường `PLAYWRIGHT_ROOT` phải trỏ tới thư mục có `node_modules/playwright`.
Ba lỗi tràn ngang trên điện thoại đã lọt qua `webcheck` và chỉ bị `uicheck` bắt.

## Dựng và triển khai

```bash
scripts/deploy-when-idle [--ref TAG]  # dựng, chờ máy im, đổi tên vào chỗ, khởi động lại
scripts/rollback-plugin --prev        # lùi một bước
scripts/verify-prod                   # hỏi các bất biến trên tệp dữ liệu thật, rồi in số đo
```

Các kịch bản này viết cho máy chạy CPA bằng `systemd --user` ở `/root/cliproxyapi`; máy
khác thì đặt `LIVE`, `SERVICE`, `DB`. Cài thường thì theo
[docs/CAI-DAT.md](CAI-DAT.md), không cần chúng.

Đang có sự cố thì gọi thẳng `scripts/deploy-plugin`: nó làm y như vậy mà không chờ, nên cắt
mọi lượt khách đang chạy.

Không bao giờ chép đè thư viện đang chạy. Đã đo năm lần máy chủ chết vì đúng
việc đó.

## Phát hành

Đẩy tag `v<Version>` (khớp hằng số `Version` trong `internal/config/fields.go`)
thì workflow `build-release` kiểm, dựng cho sáu nền tảng và phát hành. Đóng gói
nằm ở một kịch bản chạy tay được:

```bash
scripts/dong-goi linux amd64 dist   # ra dist/manager-key-pro_<phiên bản>_linux_amd64.zip
```

Tên tệp và bố cục bên trong là khuôn trình cài plugin của CPA đòi; đừng đổi.

## Bốn thứ tiếng

Mã nguồn chỉ viết tiếng Việt. Mỗi thứ tiếng khác dựng từ chính mã ấy cộng một tệp từ điển trong
`internal/ngonngu`: `en.json`, `zh-CN.json`, `zh-TW.json`. Mỗi tệp có bốn phần:

- `cau`: bản dịch của từng câu nguyên vẹn, của hai trang, câu lỗi và dòng nhật ký. Câu Go giữ các ký hiệu `%s`,
  `%d`, `%w`; đổi trật tự thì đánh số `%[2]s`.
- `trang`: chữ không dấu chỉ có nghĩa trong hai trang ("Ra", "Theo"). Khoá có khoảng trắng ở đầu hay cuối (`" key"`)
  chỉ khớp mảnh có đúng khoảng trắng ấy, nên không đụng tới chuỗi `'key'` mà mã dùng làm mã hiệu.
- `noi`: chữ nối trong câu máy chủ ghép lúc chạy.
- `doan`: đoạn JavaScript viết lại khi trật tự từ hay số ít, số nhiều không ghép được từ từng mảnh.

Thêm hoặc sửa một câu thì chạy `go test ./internal/ngonngu`: nó chỉ ra câu nào thiếu bản dịch ở thứ tiếng nào và
đoạn viết lại nào không còn chỗ thay. `scripts/uicheck` mở từng màn ở mọi thứ tiếng để đo bố cục.

## Lược đồ dữ liệu

Bậc lược đồ nằm ở `SchemaVersion` trong `internal/store/db.go`. Mở một tệp bậc thấp
hơn thì plugin tự nâng lên, sau khi chụp nguyên vẹn tệp cũ sang `mkp.db.truoc-v<bậc>`;
tệp bậc cao hơn thì từ chối mở. Cách lùi bản ở
[docs/CAI-DAT.md](CAI-DAT.md#cập-nhật-và-lùi-bản).

## Công cụ dòng lệnh

```bash
go build -o bin/mkpctl ./cmd/mkpctl

bin/mkpctl init-admin    --db <tệp> --username <tên> --password <mật khẩu>
bin/mkpctl create-user   --db <tệp> --username <tên> --password <mật khẩu>
bin/mkpctl create-key    --db <tệp> --secret-env <TÊN BIẾN> --user <mã>
```

Khoá mã hoá chỉ nhận qua biến môi trường, không nhận trên dòng lệnh: dòng lệnh
đi vào lịch sử shell. Trang quản trị vào bằng khoá quản trị của CPA; `init-admin` chỉ tạo
một tài khoản trang người dùng mang nhãn admin, cài thường không cần chạy.

Dựng lại `mkpctl` sau mỗi lần cập nhật plugin. Nó chỉ làm việc với tệp dữ liệu đúng
bậc lược đồ của mình: lệch bậc thì dừng và không đổi gì, còn việc nâng bậc là của
plugin. `mkpctl` dựng từ bản 1.3.0 trở về trước chưa có phép chặn này, đừng chạy nó
trên tệp đang dùng. Chỉ `init-admin` tạo tệp mới.
