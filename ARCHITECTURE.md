# Manager Key Pro — kiến trúc bản v1

Tài liệu này nói bản v1 hoạt động thế nào và VÌ SAO nó như vậy. Phần "vì sao"
quan trọng hơn phần "thế nào": gần như mọi quyết định ở đây là câu trả lời cho
một lỗi đã đo được trên hệ thật, và không có phần đó thì lần sửa sau sẽ gỡ mất
chính thứ đang giữ hệ đứng vững.

## Một câu tóm tắt

Một request đi qua ĐÚNG MỘT luồng. Nó được nhận ở cổng vào, chạy, rồi chốt ở
đúng một hàm. Không có vòng kiểm tra thứ hai, không có bước tính lại, không có
ai đi sửa con số đã chốt.

## Vấn đề của bản trước, bằng số

Đo trực tiếp trên dữ liệu thật, 1.720 request của một ngày:

| Hiện tượng | Số đo |
|---|---|
| Request chốt tiền muộn hơn 5 giây sau khi đã hiện trên log | 952 |
| Chậm nhất | 5 phút |
| Request bị ghi đè số liệu sau khi người vận hành đã nhìn thấy | 1.004 |
| Dòng "thành công" vẫn mang kèm một mã lỗi | 55% |
| Số cách đếm lỗi cho cùng một khoảng thời gian | 4 (77 / 1.167 / 1.248 / 0) |
| Phần giữ chỗ bị hoàn rồi phải trừ lại | 766 / 1.802 |
| Request lệch giữa log tổng và chuỗi lượt gọi | 241 / 1.786 |
| Credential không có model nào | 147 / 161 |
| Tuyến giao diện gọi mà máy chủ không đăng ký | 4 |

Gốc chung của mọi con số trên là một: bảng log gánh ba vai cùng lúc (trạng thái,
bản chụp nội dung, sổ cộng dồn tiền), và nhiều đường cùng có quyền ghi vào nó.

## Bốn vai của một request, bốn bảng

| Bảng | Vai | Ghi được bởi |
|---|---|---|
| `requests` | trạng thái vòng đời | cổng vào, rồi hàm chốt |
| `request_bodies` | bản chụp nội dung, có hạn xoá | cổng vào, rồi hàm chốt |
| `settlements` | chốt tiền, CHỈ THÊM DÒNG | duy nhất gói `money` |
| `attempts` | bằng chứng từng lượt gọi | đường bản ghi mức dùng |

`finalized_at IS NULL` là cách DUY NHẤT nói "đang chạy". Không giá trị nào khác
mang nghĩa đó.

Khung nhìn `request_view` là bề mặt đọc DUY NHẤT của mọi màn hình hiển thị số
liệu request. Tiền chỉ có một nguồn, và khung nhìn đó là chỗ duy nhất cộng nó.

## Chốt tiền: một hàm, một cửa

Ba đường có quyền chốt một request:

1. **khung kết thúc của luồng** — hook đồng bộ, chạy TRƯỚC khi máy chủ ghi khung
   cuối cho trình khách. Khi người dùng nhận được chữ cuối thì tiền đã chốt xong.
2. **thân phản hồi đầy đủ** — đường không phải luồng.
3. **lượt kết thúc máy chủ báo** — lưới đỡ cho định dạng khung chưa nhận ra được.

Đường nào tới trước thì chốt. Phép chống ghi hai lần nằm ở đúng một chỗ: khoá
chính của `settlements` gồm cả `attempt_key`, và chỉ luồng nào CHÈN được dòng
mới có quyền đụng vào tiền. Hai luồng kia thấy xung đột và lui. Không có khoá
nào khác, không có cờ nào khác.

Một phép kiểm đi khắp cây mã và khẳng định chỉ gói `money` chứa câu lệnh chèn
vào `settlements`. Đó là canh kiến trúc chứ không canh hành vi: một câu lệnh
chèn mọc ở gói khác sẽ vô hiệu hoá phép chặn mà không phép kiểm hành vi nào bắt
được, vì mỗi đường chạy riêng thì đều đúng.

`finalized_at` đặt ĐÚNG BẰNG `settled_at`. Hai mốc lệch nhau dù một mili giây là
dấu hiệu tiền chốt ở một nhịp khác với lúc log hiện.

## Kết quả: đúng ba giá trị

`outcome` là `ok` (Thành công), `failed` (Thất bại) hoặc `canceled` (Stream
canceled: luồng đã có đầu ra rồi đứt trước khung usage cuối). Mã lỗi đi kèm mọi
kết quả không phải `ok`, và `canceled` luôn mang mã `interrupted_after_output`.
Mỗi mã có đúng MỘT nơi sinh ra nó, và mọi màn hình đọc thẳng cột đã lưu chứ
không tự suy.

Luật xuyên suốt: **đã trả đầu ra cho người dùng thì chuyện gì xảy ra sau đó cũng
không xoá được việc đã phục vụ.** Người dùng nhận được chữ, nhà cung cấp đã tính
tiền, nên hệ này cũng phải tính. Stream canceled là kết quả DUY NHẤT không thành
công mà vẫn trừ tiền. Hai ngoại lệ không thu: trình khách nhận mã lỗi (HTTP từ
400), và luồng bị cắt vì chính tiến trình đang tắt; cả hai là Thất bại.

Bảng dịch mã lỗi sinh từ gói `outcome` và được nhúng vào cả trang quản trị lẫn
trang người dùng lúc phục vụ. Một bảng, không sao chép.

## Token: một chỗ quyết định

`tokens.Reconcile` là chỗ DUY NHẤT quyết định số token của một lượt. Nó:

- gom lời khai qua nhiều khung, lấy giá trị lớn nhất theo từng trường;
- **kiểm chéo chiều vào** bằng độ dài thân request, thứ plugin tự đo và nhà cung
  cấp không chạm được. Ngưỡng 40 byte một token, chọn từ số đo: nhóm khai thật
  nằm trong 0,33 tới 5,31; nhóm khai gian nằm từ 87 tới 25.315;
- **kiểm chéo chiều ra** bằng số ký tự đã phục vụ, đếm ngay khi khung đi qua;
- ước lượng khi nhà cung cấp im lặng, và nói rõ là ước lượng.

Quy ước bộ nhớ đệm đọc từ TÊN TRƯỜNG trong chính khung, không tra bảng theo tên
nhà cung cấp: khung tới plugin đã được máy chủ dịch sang định dạng trình khách,
và phép dịch ĐỔI quy ước.

Kết quả là `Shape` với năm khoản KHÔNG chồng lấn. Nhờ vậy tầng tính giá chỉ còn
một phép nhân thẳng, không còn nhánh rẽ nào về bộ nhớ đệm.

## Hạn mức: phép VÀ trong nhóm, dự phòng giữa các nhóm

Các dòng cùng `group_id` hợp thành một gói: request chỉ đi qua khi MỌI dòng áp
cho nó còn chỗ, và mỗi dòng bị trừ theo ĐƠN VỊ RIÊNG của nó. Giữa các nhóm là dự
phòng có thứ tự; key chỉ bị chặn khi mọi nhóm cạn.

**Còn hạn mức thì cho chạy.** Cổng nhận không giữ trước gì: nhóm đầu tiên mà mọi
dòng áp cho lượt còn `đã dùng < trần` nhận lượt. Lúc chốt, mọi dòng áp cho lượt
của đúng nhóm ấy nhận phần dùng thật, kể cả khi vượt trần (lý do sổ `usage`);
phần vượt nằm ngay trên dòng và lượt kế bị chặn. Không tràn sang nhóm khác. Ví
vẫn giữ trước, vì ví trả trước không xuống âm được.

**Phạm vi model của dòng** (`scope_models`, rỗng là mọi model): dòng chỉ áp cho
lượt gọi model trong danh sách, khớp bằng tên khách gọi hoặc tên đã giải như gate
model của gói. Nhờ vậy một gói khai được "100M token tổng, trong đó 20M cho
opus". Nhóm không có dòng nào áp cho model của lượt thì không phục vụ lượt ấy.

**RPM của gói** (`pkg_rpm`) đếm theo nhóm gói, không theo key: hết lượt trong
phút trượt thì nhóm bị bỏ qua như mọi phép chặn khác của gói.

**Nguồn**: mục `"<ncc>"` (cả nhà cung cấp) hoặc `"<ncc>:<mã credential>"`, cùng
khuôn danh sách nhà cung cấp của key. Ba lớp tách nhau, như LiteLLM và APIM:

1. *Quyền lợi của khách* nằm trên gói của key. **Nguồn được dùng** (`pkg_refs`,
   chép từ `packages.allowed_refs`) là phép CẤM: lượt của grant chỉ chạy trên các
   nguồn ấy. **Phạm vi nguồn của dòng** (`scope_refs`) là phép ĐẾM: dòng chỉ tính
   khi lượt chạy trên nguồn của nó, và không cấm nguồn khác. Cổng gói dựng tập
   credential lượt được chạy (bỏ nguồn của dòng nguồn đã đầy; nhóm không có dòng
   chung thì chỉ giữ nguồn của dòng nguồn còn chỗ) và đưa nó sang cổng chọn
   credential qua vé phạm vi. Lúc chốt, dòng nguồn chỉ được cộng khi khớp
   credential thật đã chạy.
2. *Sức chứa của nguồn* nằm trên chính nguồn: **trần trên nguồn** (`source_caps`)
   tính chung mọi lượt qua MKP, không phân biệt key hay gói, cộng lại từ sổ chốt
   trong cửa sổ trượt (không lưu bộ đếm). Chạm trần thì nguồn bị loại ở cổng chọn
   credential, cho mọi lượt kể cả lượt trả bằng ví.
3. *Định tuyến* để CPA tự chọn trong tập đã cắt.

Gán credential cho key (`key_account_bindings`) và gán credential cho gói
(`package_credentials`, kèm trần riêng của gói) là hai tính năng có trước, giữ
nguyên và chạy cùng mô hình nguồn: cổng gói lấy credential đã gán còn sống và
còn chỗ trước, rồi mới áp nguồn được dùng, dòng nguồn và trần trên nguồn trong
phần còn lại.

`total_amount` NULL là không giới hạn; 0 là chặn hẳn. Hai chuyện khác nhau.

Mọi thay đổi `used_amount` đi qua một hàm và để lại một dòng `quota_ledger`.
Đối xứng với ví: mọi chuyển động số dư đi qua `AdjustBalance` và để lại một dòng
`credit_ledger`. Hai bất biến được canh tự động: số dư bằng tổng sổ cái, hạn mức
đã dùng bằng tổng sổ hạn mức.

## Giá: không đoán

Thứ tự tra: tên gọi khác người vận hành khai, rồi bảng giá người vận hành đặt,
rồi giá đã đồng bộ từ nguồn công khai. Mỗi bậc thử tên chính xác TRƯỚC rồi mới
tới các tên đã nới.

**Không có phép đoán theo họ model.** Bản trước có 51 mẫu khớp theo họ ship cứng
trong mã, và đó là lý do một model mới đắt gấp đôi vẫn lặng lẽ tính theo giá
model cũ cùng họ, mà người vận hành không bao giờ thấy nó ở màn hình "chưa có
giá". Giờ một tên chưa ai niêm yết thì bị TỪ CHỐI và ghi vào bảng chưa có giá.

Tên chính xác luôn thắng tên đã cắt hậu tố. Để tên đã cắt thắng là thu thiếu
đúng bằng bội số giữa hai tầng phục vụ; đã đo một trường hợp lệch 6,4 lần.

Ba phạm vi hệ số giá NHÂN CHỒNG chứ không cái nào thay cái nào. Hệ số nhà cung
cấp là giá vốn, hệ số key là hợp đồng với khách; chọn một cái thắng sẽ để khách
được giảm giá đồng thời thoát luôn phần cộng giá vốn.

**Mỗi request chỉ tính một lần, và mọi gói trừ theo đúng lần tính đó.**
`money.chargeOf` ra ba con số cho mỗi dòng chốt: tiền (giá × hệ số), token của
gói (tổng token × cùng hệ số) và lượt của gói (1 cho dòng tính tiền đầu tiên
của request, 0 cho mọi dòng sau). Gói credit trừ tiền, gói token trừ token đã
nhân, gói lượt trừ đúng một lượt vì nó không dính tới giá. Hai con số sau được
ghi vào `settlements.billed_tokens` và `billed_requests`, và trần credential
của gói lẫn trần gán trên key đọc lại chính hai cột ấy, không tự cộng token thô.

**Credential đang có trên CPA có đúng một định nghĩa**, `catalog.LiveSQL`
(`status <> 'gone'`). Lượt quét danh mục không xoá hàng mà đánh dấu `gone`, nên
mọi danh sách chọn, mọi phép kiểm lúc gán, ghim hay bán gói, và cổng gói lúc
nhận request đều lọc bằng câu ấy.

## Việc một lần lúc khởi động

**Đóng request còn treo** — chạy ĐÚNG MỘT LẦN, chỉ đụng những hàng mà tiến
trình cũ chết giữa chừng để lại. Đây là một việc, không phải một vòng.

**Kiểm khoá mã hoá bằng chính dữ liệu** — `keys.KiemKhoa` giải một hàng key rồi
băm lại bản rõ và so với `key_hash`. Đây là phép duy nhất bắt được cả ba ca
khoá không dùng được: rỗng, rác, và ĐÚNG 32 byte mà sai giá trị. `ParseSecret`
chỉ kiểm độ dài nên không thấy ca thứ ba, và ca thứ ba đã xảy ra thật ngày
2026-09-19. Khoá hỏng KHÔNG chặn khởi động (xem ghi chú trong `core/app.go`);
trạng thái đi ra `/health` thành `secret_fault`, và ô tình trạng của trang quản
trị - có mặt ở mọi trang - chuyển đỏ theo nó.

## Vòng nền: bốn ticker định kỳ

1. **`refreshLoop`** — `internal/core/app.go`, nhịp `refreshInterval` = 6 giờ.
   Mỗi lượt: đồng bộ giá, làm tươi tỷ giá, đo lại tỷ lệ ký tự trên token, và
   dọn phiên đã hết hạn.
2. **`quotaLoop`** — `internal/core/app.go`, nhịp `quotaInterval` = 5 phút, có
   trần `quotaPerTick` lần dò thật mỗi lượt. Vòng riêng vì cửa sổ hạn mức ngắn
   nhất đã gặp thật ngắn hơn hẳn sáu giờ.
3. **`staleLoop`** — `internal/core/app.go`, nhịp 5 phút, tự chốt các lượt
   chat im lặng quá `StaleAfter` (1 giờ) theo số liệu đã gom.
4. **`modelSourceLoop`** — `internal/core/app.go`, nhịp 1 phút, xả bản đồ nguồn
   của từng model xuống `model_sources` ngoài đường nóng.

Mọi vòng chỉ được khởi chạy một lần qua `sync.Once` (`mởVòngĐịnhKỳ`). Bản trước có hai vòng quét chạy suốt vòng đời tiến
trình, một trong hai nằm trên đường đọc màn hình tổng quan và chạy ba giây một
lần.

Dọn bản chụp nội dung quá hạn KHÔNG có vòng riêng: nó được rải đều theo lưu
lượng, tối đa 50 hàng mỗi lần chốt.


## Hợp đồng với máy chủ

- Symbol `cliproxy_plugin_init`, `abiVersion = 1`, `schema_version = 5`. Hai hằng
  sau được kịch bản dựng đọc bằng biểu thức chính quy TRÊN VĂN BẢN của
  `internal/plugin/main.go`, nên chúng phải giữ nguyên dạng khai báo và chỉ được
  có MỘT bản.
- `plugin.reconfigure` phải trả lại trọn vẹn envelope đăng ký. Trả rỗng làm máy
  chủ bỏ toàn bộ năng lực và không hook nào được gọi nữa.
- Plugin KHÔNG nhập bộ công cụ của máy chủ; nó tự khai struct payload khớp từng
  chữ, kể cả chữ hoa.
- Máy chủ KHÔNG chuyển siêu dữ liệu của bước xác thực sang hook nhận request, nên
  cổng vào phải băm lại chuỗi khách gửi trong tiêu đề.
- Chuỗi truy vấn tới ở một TRƯỜNG RIÊNG, không nằm trong đường dẫn.
- Từ chối ở hook chọn credential phải đi bằng envelope lỗi kèm mã trạng thái. Một
  câu trả lời rỗng bị máy chủ đọc thành "plugin không xử lý" và nó tự chọn, tức
  cổng chặn thành vô hiệu.
- Callback duy nhất về máy chủ là `host.auth.list`, và nó KHÔNG mang danh sách
  model. Model lấy riêng qua cổng loopback.
- Plugin khởi động BÊN TRONG tiến trình máy chủ, TRƯỚC khi máy chủ mở cổng nghe.

## Bảng tuyến: một bảng

`api.Routes` sinh ra cả bản đăng ký lẫn bảng điều phối. Một phép kiểm so hai
chiều, và một phép kiểm khác đọc mọi đường dẫn THẲNG TỪ tệp giao diện rồi đối
chiếu. Bản trước có ba danh sách viết tay và chúng lệch nhau.

## Chuỗi key đổi được mà key thì không

`keys.Regenerate` đổi chuỗi của một key và giữ nguyên chính key đó: `key_hash`,
`key_cipher`, `key_nonce`, `prefix`, `last4` mới; `id`, `user_id`, tên, trạng
thái, mọi hạn mức, mọi ràng buộc và mọi lịch sử giữ nguyên.

Vì sao không phải là "xoá rồi tạo mới": dòng chốt tiền, hàng log, gói hạn mức
và ràng buộc credential đều trỏ về `key_id`. Tạo key mới là bỏ toàn bộ lịch sử,
còn đường "tạo mới rồi kéo dữ liệu sang" buộc phải viết lại cột `key_id` của
bảng chốt tiền - đúng điều `TestChiMotChoDuocGhiBangChotTien` cấm.

Chuỗi cũ mất hiệu lực NGAY. Mọi đường xác thực tra key theo băm ở từng request
(`keys.ByHash`), và máy chủ không đệm kết quả xác thực - đã đọc
`sdk/access/manager.go` và `internal/pluginhost/adapters_auth.go` của bản CPA
đang chạy chứ không suy ra. Hai cửa: `POST /keys/regenerate` cho người vận hành
và `POST /me/keys/regenerate` cho chính chủ key, cả hai đều ghi sổ thao tác.

## Mặt công khai: đếm lượt và ghi sổ

Các tuyến không đòi đăng nhập chia **ba nhóm đếm riêng**, mỗi nhóm một cửa sổ
một phút theo địa chỉ người gọi:

| Nhóm | Tuyến | Trần mặc định | Khoá cài đặt |
|---|---|---|---|
| `check` | `/v1/key/check`, `/v1/key/logs`, `/v1/key/usage`, `/webhook/recharge` | 30 | `public_check_rpm` |
| `auth` | `/auth/login`, `/auth/register`, `/auth/telegram/start` | 10 | `public_auth_rpm` |
| `tg-poll` | `/auth/telegram/poll` | 60 | `public_telegram_poll_rpm` |

Các nhóm KHÔNG dùng chung xô đếm: dùng chung thì một người dán key kiểm tra vài
chục lượt sẽ tự khoá luôn đường đăng nhập của chính mình. Lượt hỏi của nút
Telegram có nhóm riêng vì trang hỏi mỗi hai giây: chung xô với `auth` thì tới giây
thứ 20 nó bị chặn và trang thôi chờ. Tuyến `/webhook/telegram-bot` không đếm lượt:
mọi tin đến từ vài địa chỉ của Telegram, và kẻ gọi giả dừng ở phép so
`secret_token`. Trần của nhóm `auth`
thấp hơn vì mỗi lượt ở đó chạy Argon2id **m=64MiB** - không có trần thì đó là
một đường làm cạn bộ nhớ, không chỉ một đường dò mật khẩu. Đặt 0 là bỏ chặn.

`internal/portal/auth.go` ghi sổ thao tác: `portal.register`,
`portal.register.rejected`, `portal.login`, `portal.login.failed`,
`portal.login.telegram`, `portal.link.telegram`, `portal.logout`. Trước đó cả tệp không ghi một dòng
nào, nên một vòng lặp dò tên qua cửa đăng ký chạy xong mà không để lại dấu vết.
Hai dòng thất bại luôn ghi `user_id` **rỗng**: ghi mã người dùng chỉ ở nhánh tên
có thật thì chính bảng sổ thành oracle liệt kê tên.

Câu "đã tồn tại" của đường đăng ký KHÔNG che được: hệ này không có email hay
kênh nào khác để nói riêng với người đăng ký. Nút thu hẹp duy nhất là cài đặt
`registration_require_invite` (mặc định TẮT) - bật thì chỉ người mang một mã
giới thiệu hợp lệ mới tới được chỗ đó.

### Địa chỉ người gọi: chỉ tin tiêu đề đã khai

Cả hai đường - `internal/request` và `internal/portal` - đọc địa chỉ qua đúng
một cài đặt `trusted_ip_header`. Rỗng nghĩa KHÔNG tin tiêu đề nào.

Bản trước, cổng người dùng đọc `X-Forwarded-For` vô điều kiện và lấy giá trị
**ĐẦU**. Cloudflared NỐI THÊM địa chỉ thật vào SAU những gì client gửi, nên giá
trị đầu là giá trị người gọi tự đặt: trần tần suất khoá theo một chuỗi kẻ dò tự
chọn, và IP trong sổ thao tác là IP họ muốn ta ghi. Nay cả hai đường lấy giá trị
**CUỐI** trong chuỗi, tức giá trị do hop tin cậy gần nhất nối vào; tiêu đề một
giá trị như `Cf-Connecting-Ip` thì đầu và cuối là một.

Khoá cài đặt ấy khai ở HAI gói (`core.SettingTrustedIPHeader` và
`portal.SettingTrustedIPHeader`) vì `portal` nằm dưới `core` nên không import
được; `TestTenTieuDeTinCayKhaiGiongNhau` ghim hai chuỗi bằng nhau.

## Triển khai

### Cấu hình: hai khoá phải biết

`db_path` để trống nghĩa là `mkp.db` cạnh `config.yaml` của CPA; thư mục ấy không ghi
được thì dùng thư mục cấu hình của người dùng hệ thống và cảnh báo. Quy tắc nằm ở
`core/dbpath.go`. Khai một đường dẫn mà mở không được thì plugin báo lỗi, không lặng
lẽ dùng tệp khác.

Khối cấu hình của plugin chỉ có bốn khoá, xem `config.Config`: những gì phải biết
trước khi mở tệp dữ liệu. Mọi cài đặt khác nằm trong bảng `settings`.

`encryption_key` **không có giá trị dự phòng**. Bản trước rơi về một khoá 64
hex ghi cứng ngay trong `internal/config/config.go`, tức một khoá nằm trong kho
mã, và bản chạy thật dùng đúng giá trị ấy - ai có kho mã cộng một bản sao
`mkp.db` là giải được toàn bộ key khách đã lưu. Hằng số ấy đã bị xoá. Xoay khoá thì dùng `mkpctl rotate-secret`, nó giải
bằng khoá cũ rồi mã lại bằng khoá mới trong một giao dịch và kiểm lại từng hàng
trước khi commit.

**Không ca nào của khoá mã hoá làm plugin từ chối khởi động.** Ba ca - thiếu,
rác, và đúng 32 byte mà lệch với dữ liệu - đi cùng một đường: `đọcKhoáMãHoá`
trong `core/app.go` trả về câu nói lý do, nó thành `App.SecretFault`, đi ra
`/health` là `secret_fault`, và ô tình trạng trên mọi trang quản trị chuyển đỏ.
Hai tuyến cần khoá (tạo key, lộ lại key) tự báo lý do; không tuyến nào khác cần
nó.

Bản trước có một phép gác lệch: khoá **thiếu** thì `config.Parse` trả lỗi, và đo
được hậu quả của điều đó là `Register` thất bại -> plugin không bao giờ sẵn sàng
-> `Authenticate` trả `Authenticated:false` và mọi hook trả `not_ready` 503 (xem
`core/handlers.go`). Tức cái sai DỄ MẮC NHẤT - quên đặt khoá lúc cài mới - lại
lĩnh hậu quả LỚN NHẤT: ngừng phục vụ toàn phần, trong khi một khoá sai chỉ làm
hỏng hai tuyến. Nó đóng an toàn (không phục vụ miễn phí) nhưng vẫn không tương
xứng, nên đã bỏ. `encryption_key: env:TÊN` trỏ vào biến rỗng cũng từng trả lỗi ở
`Parse`, nay để lại khoá rỗng và đi cùng đường ấy.

Thứ tự xoay khoá trên bản chạy thật: sao lưu `mkp.db` và `config.yaml`, dừng
dịch vụ, `rotate-secret`, ghi khoá mới vào `config.yaml`, **đọc lại và so băm
giá trị vừa ghi**, rồi chạy lại. Bước so băm không phải thủ tục: ngày
2026-09-19 kịch bản vá ghi ra chữ rác mà vẫn báo thành công, vì nó chỉ khẳng
định thay đúng một dòng chứ không khẳng định thay bằng gì. Đường lùi là phục
hồi CẢ hai bản sao, vì bản mã trong dữ liệu đã đổi.

Dựng ra tệp tạm cùng thư mục rồi ĐỔI TÊN. Không bao giờ ghi đè tệp đang được
tiến trình ánh xạ bộ nhớ: đo được 5 lần máy chủ chết vì đúng việc đó, mỗi lần
trùng một lệnh chép đè.

Lược đồ đang theo hằng **`SchemaVersion`** trong `internal/store/db.go` (hiện
**phiên bản 22**), và mã nguồn TỪ CHỐI mở tệp mang phiên bản nó không biết đọc:
khác phiên bản thì `ErrSchemaMismatch`, không có phép đoán nào.

Các bậc nâng cấp `upgradeV1ToV2` tới `upgradeV21ToV22` nằm trong
`internal/store/upgrade.go` và chạy một chiều, chỉ bằng DDL tức thì lúc mở tệp,
đúng một lần cho mỗi bậc. Vẫn giữ chuỗi đầy đủ: một tệp dữ liệu dựng từ bản đầu phải đi hết đường ấy mới
đọc được. Bản trước bản viết lại cộng dồn 44 bậc, quá nửa chỉ để dọn hậu quả
của lỗi cũ, và một bậc phải chạy lại ở mọi lần khởi động - đó là con số cũ, và
nó không còn đúng với cây mã này.

**Lùi bản có bậc lược đồ không lùi được bằng một mình `rollback-plugin --prev`**:
bậc nâng cấp chạy ngay lúc plugin mới mở tệp và nó là một chiều, nên phải phục
hồi tệp dữ liệu đã sao lưu trước khi lùi bản `.so`.
