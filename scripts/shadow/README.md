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

**4. Cơ sở dữ liệu là bản sao, không mang khoá nhà cung cấp.** `up.sh` chụp bằng
`scripts/sqlq --backup`, chỉ mở tệp thật để đọc. `config.py` xoá TRONG BẢN SAO mọi
nguồn tự thêm cùng khoá của nó, bot Telegram, đường hầm và đường dẫn `config.yaml`
đặt tay; key của khách ở lại vì `shadowcheck` cần nó. `shadowcheck` từ chối chạy nếu đường dẫn trỏ vào
`/root/cliproxyapi`.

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

**Bảng trên là lịch sử, không phải hiện trạng.** Cả hai bản vá đã bỏ ngày
2026-09-18: máy chủ chạy bản NGUYÊN GỐC, và plugin tự ghép mã từ chối theo key
và model trong bộ nhớ của nó. Đo lại cùng ngày trên máy chủ không vá:
`provider_not_allowed`, đúng như cột dưới. Lý do bỏ ghi ở `cpa/ban-va-da-bo/`.

## Cái bẫy đã sập

`pkill -f` với mẫu khớp cả dòng lệnh `ssh` của chính mình sẽ giết luôn phiên
đang chạy, và tiến trình bóng cũ sống sót giữ cổng, làm tiến trình mới chết
lặng lẽ. Khi ấy phép kiểm đang chạy trên **binary cũ** mà vẫn xanh. `up.sh`
in ra dòng phiên bản của binary thật sự đang chạy, và phải đọc nó.

## Cái bẫy thứ hai: `pkill` theo mẫu

Bản đầu của `down.sh` dùng `pkill -f "$ROOT/config.yaml"` trên máy đang phục vụ
thật. Một mẫu chuỗi không biết tiến trình nào là bản bóng và tiến trình nào là
dịch vụ thật, nên nó là phép giết mù trên đúng cái máy không được phép giết mù.

Đã có lúc bản ghi này quy cho lệnh ấy một lần `cliproxyapi.service` dừng 9 phút
39 giây lúc 18:39 ngày 2026-09-15. **Kết luận đó sai**, xem mục dưới. Cái bẫy
vẫn là bẫy thật và vẫn phải bỏ, nhưng nó chưa từng gây mất dịch vụ.

Cách sửa:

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

## Lần dừng dịch vụ lúc 18:39 KHÔNG do bản bóng

Nguyên nhân là một phiên khác đang phát hành plugin kiro. Bằng chứng, đo lại
ngày 2026-09-15:

| Mốc | Dấu vết |
|---|---|
| 18:30:00 | `kiro-ha.so.bak-pre0.9.2b-20260915T183000`, phiên kia sao lưu bản cũ |
| 18:37:57 | `kiro-ha.so`, `kiro-ha.h`, `kiro-ha.so.sha256` cùng được ghi mới |
| 18:39:16 | `Stopping cliproxyapi.service`, bốn plugin được gỡ theo thứ tự thường |
| 18:48:55 | `Started`, nạp `kiro-ha.so` và ghi `plugin_name=Kiro version=0.9.2` |

Tức dịch vụ dừng để nạp file `.so` vừa ghi hai phút trước đó, rồi lên lại cùng
với nó. Lệnh `kill` của bản bóng chỉ **trùng thời điểm**. Hai cgroup cũng đã đo
và khác nhau hoàn toàn, nên lệnh ấy không thể chạm tới unit thật:

```
bản bóng: /user.slice/user-0.slice/session-c21634.scope
bản thật: /user.slice/user-0.slice/user@0.service/app.slice/cliproxyapi.service
```

Bài học không phải về `pkill`, mà về cách quy nguyên nhân: máy này có nhiều
phiên cùng làm việc, nên một sự kiện trùng giây với lệnh của mình chưa phải là
hậu quả của lệnh đó. Phải đọc dấu vết của lệnh mình chạy, không suy từ thứ tự
thời gian.

## Hạn sống

Bản bóng tự dừng sau 30 phút (`SHADOW_TTL` giây để đổi), để một bản bị bỏ quên
không chạy suốt nhiều giờ nữa.
