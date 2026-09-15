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

## Cái bẫy thứ hai, và nó đã làm ngừng phục vụ

Bản đầu của `down.sh` dùng `pkill -f "$ROOT/config.yaml"` trên máy đang phục vụ
thật. Ngày 2026-09-15 lệnh ấy làm `cliproxyapi.service` **dừng hẳn**: ngừng
phục vụ 9 phút 39 giây, có lượt 502 tới khách qua cloudflared. Dữ liệu nguyên
vẹn và mọi bất biến giữ, nhưng đó là một lần mất dịch vụ thật.

Nguyên nhân chính xác **chưa xác định được**. Đã loại hai giả thuyết: `Linger`
bật nên không phải do phiên ssh cuối thoát, và unit có `Restart=always` mà
không tự khởi động lại nên systemd dừng có chủ đích. Nhật ký chỉ ghi
`Stopping cliproxyapi.service` đúng giây lệnh chạy.

Cách sửa vì thế **không dựa vào việc hiểu nguyên nhân**:

- `up.sh` ghi PID vào `$ROOT/shadow.pid`.
- `down.sh` dừng bằng CHÍNH pid đó, và trước khi giết thì kiểm ba điều: tiến
  trình còn sống, dòng lệnh của nó thật sự trỏ vào cấu hình bản bóng, và
  **cgroup của nó không phải cgroup của `cliproxyapi.service`**. Không thoả một
  điều nào thì dừng và báo, không giết.
- Không bao giờ dùng `pkill` hay `kill` theo mẫu trên máy này nữa.

Đã thử vế từ chối: đặt pid thành 1 thì `down.sh` trả mã 1 và in
`pid 1 không chạy cấu hình bản bóng, KHÔNG giết`.

## Luật thứ năm: chỉ nghe loopback

`config.py` đặt `host: 127.0.0.1`, và `up.sh` kiểm lại bằng `ss` sau khi chạy
chứ không tin vào cấu hình, vì tên khoá bind có thể đổi giữa các bản máy chủ.
Nghe ngoài loopback thì `up.sh` tự gọi `down.sh` và thoát.

Không có phép này, một bản bóng đã mở cổng `*:18319` ra mọi interface suốt sáu
tiếng.

## Hạn sống

Bản bóng tự dừng sau 30 phút (`SHADOW_TTL` giây để đổi), để một bản bị bỏ quên
không chạy suốt nhiều giờ nữa.

## Điều tra nguyên nhân: ba giả thuyết đã loại, vẫn chưa kết luận

Đo ngày 2026-09-15, cgroup của hai tiến trình:

```
bản bóng: /user.slice/user-0.slice/session-c21634.scope
bản thật: /user.slice/user-0.slice/user@0.service/app.slice/cliproxyapi.service
```

Đã loại ba giả thuyết:

| Giả thuyết | Vì sao loại |
|---|---|
| Phiên ssh cuối thoát nên systemd dọn user manager | `loginctl show-user root -p Linger` trả `Linger=yes` |
| Tiến trình chết và systemd không khởi động lại | Unit có `Restart=always`, mà nó không tự khởi động lại |
| Bản bóng nằm trong cgroup của dịch vụ thật | Hai cgroup khác nhau hoàn toàn, đo ở trên |

Nhật ký chỉ ghi `Stopping cliproxyapi.service` đúng giây lệnh `kill` chạy, tức
systemd dừng **có chủ đích**, không phải tiến trình chết. Chưa dựng lại được
hiện tượng, nên nguyên nhân **vẫn chưa xác định**.

Vì vậy cách phòng không dựa vào việc hiểu nguyên nhân: `down.sh` dừng bằng PID
đã ghi và kiểm ba điều trước khi giết. Ai điều tra tiếp thì dựng một user unit
THỬ, không thử trên `cliproxyapi`.
