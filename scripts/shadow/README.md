# Bản bóng: kiểm đầu cuối mà không chạm bản chạy thật

## Vì sao cần

Phần lớn hành vi đắt giá của plugin chỉ xuất hiện khi có **máy chủ thật gọi
hook thật**: mã từ chối của cổng chọn credential, danh sách model lọc theo
key, thứ tự các cổng chặn, đường chốt khi máy chủ huỷ request. Phép kiểm trong
gói không dựng được chuỗi đó, và bản chạy thật không phải chỗ để thử.

Thiếu cách này thì một bản vá có thể build sạch, vet sạch, chạy sạch và **không
làm gì cả** mà không ai biết. Đã xảy ra ngày 2026-09-15: bản vá lọc danh sách
model gắn nhầm vào hai đường gỡ plugin thay vì ba đường nạp, và không một dòng
lỗi nào được in ra.

## Dùng

```bash
scripts/shadow/up.sh                  # dựng và chạy bản bóng
go run -buildvcs=false ./cmd/shadowcheck
scripts/shadow/down.sh                # dừng và xoá
```

`up.sh` tự dừng bản bóng cũ trước khi dựng bản mới.

## Bốn luật an toàn, không được phá

Một bản bóng dựng ẩu nguy hiểm hơn là không có bản bóng.

**1. Thư mục xác thực RỖNG.** Bản bóng trỏ vào thư mục xác thực thật sẽ đi làm
mới token của từng credential. Với nhà cung cấp có xoay vòng refresh token thì
bản thật **mất credential**. Đã suýt xảy ra ngày 2026-09-15: một bản bóng chạy
ba phút và gọi làm mới 66 credential. `up.sh` kiểm lại thư mục rỗng, và dừng
ngay nếu nhật ký có bất kỳ dòng làm mới credential nào.

**2. Mọi khoá khai thẳng trong cấu hình đều bị vứt.** `claude-api-key`,
`openai-compatibility`, `codex-api-key`, `gemini-api-key` và họ hàng là khoá
thật và tốn tiền thật.

**3. Credential duy nhất là một nhà cung cấp tương thích OpenAI GIẢ**, khai
model tĩnh ngay trong cấu hình nên có ứng viên cho cổng chọn credential mà
không cần một lượt gọi nào ra ngoài, và `base-url` trỏ về cổng 9 của chính máy
này, nơi không ai nghe. Kể cả khi một lượt gọi lọt qua cổng chặn thì nó cũng
không ra được Internet.

**4. Cơ sở dữ liệu là bản sao.** `shadowcheck` từ chối chạy nếu đường dẫn trỏ
vào `/root/cliproxyapi`.

## Đối chứng với máy chủ chưa vá

Đây là cách chứng minh một bản vá host thật sự tạo ra khác biệt, thay vì tin
rằng nó có:

```bash
scripts/shadow/down.sh
SHADOW_BIN=/root/cliproxyapi/backups/<bản sao lưu>/cli-proxy-api scripts/shadow/up.sh
go run -buildvcs=false ./cmd/shadowcheck
```

Số đo ngày 2026-09-15, cùng plugin, cùng cấu hình, cùng lượt gọi:

| Máy chủ | Mã ghi vào hàng request |
|---|---|
| Chưa vá (`5208aec7`) | `upstream_auth`, tức đổ lỗi cho nhà cung cấp |
| Đã vá (`5208aec7+modelvisibility`) | `provider_not_allowed`, đúng lý do thật |

## Cái bẫy đã sập

`pkill -f` với mẫu khớp cả dòng lệnh `ssh` của chính mình sẽ giết luôn phiên
đang chạy, và tiến trình bóng cũ sống sót giữ cổng, làm tiến trình mới chết
lặng lẽ. Khi ấy phép kiểm đang chạy trên **binary cũ** mà vẫn xanh. `up.sh`
in ra dòng phiên bản của binary thật sự đang chạy, và phải đọc nó.
