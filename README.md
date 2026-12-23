# Manager Key Pro

Plugin cho [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI): quản lý
key của khách, ví, gói hạn mức, và tính tiền theo token.

- **Cần**: CLIProxyAPI 8.1.2 trở lên, bản có plugin (không phải `_no-plugin`), trên Linux, macOS hoặc
  Windows.
- **Cài**: [docs/CAI-DAT.md](docs/CAI-DAT.md), từ kho plugin của CPA hoặc từ
  [trang phát hành](https://github.com/nguyenha935/manager-key-pro/releases).
- **Giấy phép**: [MIT](LICENSE).
- **Báo lỗ hổng bảo mật**: [SECURITY.md](SECURITY.md), đừng mở issue công khai.

Kiến trúc và lý do đằng sau từng quyết định nằm ở [ARCHITECTURE.md](ARCHITECTURE.md).
Đọc tệp đó trước khi sửa bất cứ thứ gì trên đường tiền.

## Làm được gì

- **Tài khoản và ví**: mật khẩu argon2id hoặc đăng nhập Telegram; ví trả trước
  hoặc trả sau; nạp qua trang quản trị hoặc webhook.
- **Key có hạn mức**: đo bằng tiền, token hoặc lượt gọi; theo chu kỳ giờ bất kỳ
  hoặc trọn đời gói; nhiều dòng hợp thành phép VÀ, nhiều nhóm là chuỗi dự phòng.
- **Tính tiền theo token**: bốn khoản có đơn giá riêng cộng phần suy luận; số nhà
  cung cấp khai được kiểm chéo với số plugin tự đo.
- **Trang quản trị và trang người dùng**: nhúng sẵn trong thư viện, không tải gì
  từ mạng.
- **Bảng giá**: đồng bộ từ ba nguồn công khai, tên gọi khác do người vận hành
  khai, hệ số giá theo nhà cung cấp, credential và key.

## Cài đặt và công bố

Khai plugin trong CPA, chỗ MKP tìm `config.yaml` của CPA và đặt tệp dữ liệu,
và cách cho khách vào được API lẫn trang người dùng (Cloudflare Tunnel, Caddy,
nginx, đường hầm nhanh): xem [docs/CAI-DAT.md](docs/CAI-DAT.md). Trang quản trị
hiện cùng hướng dẫn ở Hệ thống · Đường dẫn và Hệ thống · Trang người dùng, với
mẫu cấu hình điền sẵn số của máy đang chạy.

CPA không có đường `/v1/embeddings`, đường Rerank (`/v1/rerank`, `/v2/rerank`),
đường WebSocket Gemini Live và đường System One `/v1/systemone` (Jev và các model
quyết định); MKP tự phục vụ cả bốn bằng
credential khai trong `config.yaml` của CPA hoặc nguồn riêng của MKP, và tính tiền
như mọi request (Gemini Live tính theo từng lượt hỏi đáp). Cách khai model và các
giao thức hỗ trợ: mục 4, 5 và 6 của [docs/CAI-DAT.md](docs/CAI-DAT.md).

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
[docs/CAI-DAT.md](docs/CAI-DAT.md), không cần chúng.

Đang có sự cố thì gọi thẳng `scripts/deploy-plugin`: nó làm y như vậy mà không chờ, nên cắt
mọi lượt khách đang chạy.

Không bao giờ chép đè thư viện đang chạy. Đã đo năm lần máy chủ chết vì đúng
việc đó.

## Phát hành

Đẩy tag `v<Version>` (khớp hằng số `Version` trong `internal/config/fields.go`)
thì workflow `build-release` kiểm, dựng cho năm nền tảng và phát hành. Đóng gói
nằm ở một kịch bản chạy tay được:

```bash
scripts/dong-goi linux amd64 dist   # ra dist/manager-key-pro_<phiên bản>_linux_amd64.zip
```

Tên tệp và bố cục bên trong là khuôn trình cài plugin của CPA đòi; đừng đổi.

## Lược đồ dữ liệu

Bậc lược đồ nằm ở `SchemaVersion` trong `internal/store/db.go`. Mở một tệp bậc thấp
hơn thì plugin tự nâng lên, sau khi chụp nguyên vẹn tệp cũ sang `mkp.db.truoc-v<bậc>`;
tệp bậc cao hơn thì từ chối mở. Cách lùi bản ở
[docs/CAI-DAT.md](docs/CAI-DAT.md#cập-nhật-và-lùi-bản).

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
