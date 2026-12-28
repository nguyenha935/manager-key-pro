# Cài đặt và công bố

Tài liệu này dành cho người vận hành cài Manager Key Pro (MKP) vào một máy chủ
CLIProxyAPI (CPA). Nó trả lời ba câu: MKP lấy cấu hình của CPA ở đâu, tệp dữ
liệu nằm ở đâu, và làm sao cho khách vào được API lẫn trang người dùng.

Mọi điều dưới đây cũng hiện trong trang quản trị, ở **Hệ thống · Đường dẫn** và
**Hệ thống · Trang người dùng**. Trang quản trị dựng mẫu cấu hình bằng số thật
của máy đang chạy, nên ưu tiên đọc ở đó.

## 1. Cài plugin

Cần CLIProxyAPI 8.1.2 trở lên, **bản có plugin**: tệp tải về không mang đuôi `_no-plugin`. Có gói
cho Linux (amd64, arm64), macOS (arm64, amd64) và Windows (amd64, arm64).

### Bước 1: khoá của CPA

Trong `config.yaml` của CPA, đặt khoá quản trị và ít nhất một khoá client. Hai mục này đã có sẵn
trong tệp mẫu của CPA, nên **sửa tại chỗ**, đừng thêm mục thứ hai:

```yaml
management:
  secret-key: "<khoá quản trị>"   # chuỗi dài tự đặt
  allow-remote: false             # true khi cần mở trang quản trị từ máy khác
access:
  api-keys:
    - "<khoá riêng của CPA>"      # openssl rand -hex 32
```

- Tệp khuôn cũ (trước CPA 8) gọi hai mục này là `remote-management.secret-key` và `api-keys` ở gốc
  tệp. Tệp có cả hai khuôn thì CPA lấy khuôn mới, kể cả khi giá trị ở đó trống.
- Để trống `secret-key` thì CPA tắt mọi đường quản trị và trang quản trị của MKP không
  nạp được gì.
- MKP dùng khoá đầu tiên trong `api-keys` để đọc danh sách model của CPA; không có khoá
  nào thì danh sách ấy trống. **Đừng đưa khoá này cho khách**: lượt gọi bằng nó không
  tính tiền cho ai. Tệp mẫu của CPA có sẵn các khoá `your-api-key-…` mà ai cũng biết,
  phải thay hết.

### Bước 2: khoá mã hoá

MKP mã hoá các key đã tạo bằng một khoá riêng. Tạo **một lần** bằng `openssl rand -hex 32`, cất một
bản ở nơi khác máy chủ, cùng chỗ với bản sao lưu: mất nó là không đọc lại được các key đã tạo. Đưa nó
cho CPA qua biến môi trường:

- **systemd**: `systemctl edit <dịch vụ CPA>` rồi thêm

  ```ini
  [Service]
  Environment=MKP_ENCRYPTION_KEY=<64 ký tự hex>
  ```

- **Docker Compose**: thêm `MKP_ENCRYPTION_KEY=<64 ký tự hex>` vào tệp `.env`, và ở dịch vụ CPA

  ```yaml
  environment:
    - MKP_ENCRYPTION_KEY=${MKP_ENCRYPTION_KEY}
  ```

- **Chạy tay**: `export MKP_ENCRYPTION_KEY=…` ở đúng cửa sổ sẽ chạy CPA.

Thiếu khoá thì plugin vẫn chạy, nhưng tạo key, đổi chuỗi key và lộ lại key đều bị từ chối, và trang
quản trị nói rõ biến nào đang rỗng.

### Bước 3: khai plugin

CPA chạy trực tiếp trên máy:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    manager-key-pro:
      enabled: true
      encryption_key: env:MKP_ENCRYPTION_KEY
      portal_listen: 127.0.0.1:8788            # trang người dùng, mặc định; xem mục 3
```

CPA chạy bằng Docker thì hai dòng cuối khác đi, và phải khai **ngay từ đầu**: tệp dữ liệu nằm ngoài
volume là mất hết khách, ví và key khi dựng lại container.

```yaml
      portal_listen: ":8788"                   # công bố bằng -p 127.0.0.1:8788:8788
      db_path: /CLIProxyAPI/plugins/mkp.db     # một thư mục đã gắn volume
```

Khi CPA chạy trực tiếp trên máy, hai khoá đường dẫn `db_path` và `cpa_config_path` **để trống** là
đúng: MKP tự tìm (mục 2).

### Bước 4: đặt thư viện

Chọn một cách:

- **Từ kho plugin của CPA**: khởi động lại CPA, mở trang quản lý CPA, vào kho plugin, chọn Manager
  Key Pro và bấm cài.
- **Bằng tay**: tải gói đúng hệ điều hành và kiến trúc ở
  [trang phát hành](https://github.com/nguyenha935/manager-key-pro/releases) cùng tệp `.sha256` của
  nó, rồi

  ```bash
  sha256sum -c manager-key-pro_*_linux_amd64.zip.sha256
  unzip manager-key-pro_*_linux_amd64.zip manager-key-pro.so -d plugins/linux/amd64/
  ```

  và khởi động lại CPA. macOS dùng `.dylib` trong `plugins/darwin/<kiến trúc>/`, Windows dùng `.dll`
  trong `plugins/windows/<kiến trúc>/`. Kiến trúc là `amd64` hoặc `arm64`.

Plugin đã nạp thì trang quản trị nằm ở mục **Manager Key Pro** trong menu của trang quản
lý CPA (`http://<máy chủ>:8317/management.html`).

Lúc mới cài, đăng ký đang đóng. Muốn khách tự tạo tài khoản thì bật **Cho phép đăng ký tài khoản mới** ở
**Hệ thống · Cài đặt**; không thì tạo từng người ở **Người dùng**.

Hai trang có tiếng Việt, tiếng Anh, tiếng Trung giản thể và phồn thể.

- **Trang quản trị** theo ngôn ngữ đang chọn trong panel CPA và đổi theo ngay. CPA để một thứ tiếng MKP không có thì
  trang hiện tiếng Anh.
- **Trang người dùng** có ô chọn ngôn ngữ ở góc phải thanh trên cùng. Khách chưa chọn thì trang theo ngôn ngữ máy của
  khách khi bật **Trang người dùng theo ngôn ngữ máy của khách** ở **Hệ thống · Cài đặt** (bản cài mới bật sẵn), còn
  tắt thì dùng ngôn ngữ mặc định.
- **Ngôn ngữ mặc định** ở **Hệ thống · Cài đặt** cũng là thứ tiếng của câu lỗi trả cho trình khách, tin của bot
  Telegram và các dòng MKP ghi vào nhật ký CPA. Bản cài mới lấy thứ tiếng của panel CPA ở lần đầu mở trang quản trị.

## 2. Đường dẫn

### config.yaml của CPA

MKP đọc tệp này để lấy danh mục credential, bảng giá theo nhà cung cấp, combo
của plugin Model Router và cổng API của CPA. MKP không bao giờ ghi vào nó. Nó tìm
theo thứ tự:

1. Đường dẫn nhập tay ở **Hệ thống · Đường dẫn** (có hiệu lực ngay, không cần
   khởi động lại).
2. `cpa_config_path` trong cấu hình plugin.
3. Tự tìm, theo **đúng quy tắc CPA dùng để chọn tệp của nó**. MKP chạy trong
   tiến trình CPA nên đọc được chính dòng lệnh, biến môi trường và thư mục làm
   việc của CPA:
   - chế độ lưu trữ Postgres, object hoặc git (biến `PGSTORE_DSN`,
     `OBJECTSTORE_ENDPOINT`, `GITSTORE_GIT_URL`): tệp ở
     `<thư mục store>/config/config.yaml`;
   - cờ `-config <đường dẫn>` (cả `--config`, `-config=`, `--config=`);
   - còn lại: `config.yaml` trong thư mục làm việc của CPA.

Một ứng viên chỉ được nhận khi tệp đọc được và khai cổng của CPA (`port` hoặc
`server.port`). Không tìm thấy thì mọi trang quản trị hiện một băng cảnh báo có
ô nhập, nút **Kiểm tra** và nút **Lưu**.

Cách tự tìm tệp khi băng cảnh báo hiện:

| CPA chạy bằng | config.yaml ở đâu |
|---|---|
| systemd | `systemctl cat <dịch vụ>`: `<WorkingDirectory>/config.yaml`, trừ khi `ExecStart` có `-config` |
| Docker chính thức | trong container `/CLIProxyAPI/config.yaml`; ở máy chủ là tệp gắn vào (`CLI_PROXY_CONFIG_PATH`, mặc định `./config.yaml`) |
| Chạy tay | thư mục đứng khi chạy lệnh, hoặc đường dẫn sau `-config` |
| Không rõ | `ps aux \| grep -i cli-proxy` xem cờ, rồi `readlink /proc/<PID>/cwd` |

### Tệp dữ liệu

Tệp dữ liệu mở **trước** mọi cài đặt trong trang quản trị, nên chỗ của nó chỉ
đặt được bằng `db_path` (đổi xong phải khởi động lại CPA).

- Khai `db_path`: dùng đúng đường đó, tự tạo thư mục cha. Hỏng thì plugin báo
  lỗi chứ không lặng lẽ dùng một tệp khác, để dữ liệu không bị tách làm hai.
- Để trống: `mkp.db` cạnh `config.yaml` của CPA. Đã có tệp ở đó thì luôn dùng
  nó. Chỉ khi chưa có tệp và thư mục không ghi được, MKP mới dùng thư mục cấu
  hình của người dùng hệ thống (`~/.config/manager-key-pro/mkp.db`) và cảnh báo.
- **Docker**: nếu tệp dữ liệu không nằm trên volume nào, trang quản trị cảnh
  báo, vì dựng lại container là mất dữ liệu. Đặt `db_path` vào thư mục đã gắn
  volume, ví dụ `/CLIProxyAPI/plugins/mkp.db`.

## 3. Công bố cho khách

Khách cần **hai** địa chỉ:

- **API** do CPA phục vụ (mặc định cổng 8317): khách điền `https://<tên miền>/v1`
  làm base URL trong client, kèm key do MKP cấp. Khoá phải nằm trong tiêu đề
  (`Authorization: Bearer`, `x-api-key` hoặc `x-goog-api-key`); khoá trên địa chỉ
  (`?key=`) bị từ chối, trừ Gemini Live.
- **Trang người dùng** do MKP phục vụ (`portal_listen`, mặc định `127.0.0.1:8788`,
  đường dẫn `/user`): xem key, hạn mức, log, mua gói.

Mặc định cổng trang người dùng chỉ nghe trên chính máy, vì nó là HTTP trần và
nhận mật khẩu. **CPA chạy trong Docker** thì phải khai `portal_listen: ":8788"`,
nếu không cổng ấy chỉ nghe bên trong container; hãy giới hạn ở phía Docker bằng
`-p 127.0.0.1:8788:8788`.

Cách gọn nhất là **một tên miền chia theo đường dẫn**: `/user`, `/v1/embeddings`,
`/v1/rerank`, `/v2/rerank`, `/v1/systemone` và đường Gemini Live `/ws/google.ai.generativelanguage…` về trang
người dùng, mọi đường khác về CPA. Trang quản trị hiện **Địa chỉ API cho khách**
và mẫu cấu hình đã điền sẵn số của máy.

`/v1/embeddings`, `/v1/rerank`, `/v2/rerank`, `/v1/systemone` và Gemini Live đi về
cổng trang người dùng vì CPA không có bốn đường ấy; MKP tự phục vụ chúng, xem mục 5, 6 và 7.

**Trang quản trị của CPA không được ra Internet.** Proxy hay tunnel chạy cùng máy thì CPA thấy mọi
lượt gọi đến từ `127.0.0.1`, nên `allow-remote: false` không chặn được người ngoài; ai gõ sai khoá
vài lần còn khoá luôn trang quản trị 30 phút. Các mẫu dưới đây trả 404 cho những đường ấy. Mở trang
quản trị từ xa bằng `ssh -L 8317:127.0.0.1:8317 <máy chủ>` rồi vào
`http://127.0.0.1:8317/management.html`.

### Cloudflare Tunnel có tên (khuyên dùng)

Không cần mở cổng nào. Cần tên miền đã đưa vào Cloudflare.

```bash
cloudflared tunnel login
cloudflared tunnel create cpa
cloudflared tunnel route dns cpa api.example.com
```

`/etc/cloudflared/config.yml` — dòng có `path` phải đứng **trước** dòng chỉ có
hostname:

```yaml
tunnel: <MÃ TUNNEL>
credentials-file: /root/.cloudflared/<MÃ TUNNEL>.json
ingress:
  - hostname: api.example.com
    path: ^/(management\.html|v0/management|v8/management|v0/resource)(/|$)
    service: http_status:404
  - hostname: api.example.com
    path: ^/user(/|$)
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^/v1/embeddings$
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^/v[12]/rerank$
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^/v1/systemone$
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^(/v1(alpha|beta))?/ws/google\.ai\.generativelanguage\.
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    service: http://127.0.0.1:8317
  - service: http_status:404
```

Có tệp ấy rồi mới cài dịch vụ, vì lệnh cài đọc nó:

```bash
sudo cloudflared service install
sudo systemctl restart cloudflared
```

### Tên miền trỏ thẳng IP (Caddy hoặc nginx)

Tạo bản ghi DNS A trỏ về IP máy chủ, chỉ mở cổng 80 và 443. Không mở thẳng 8317
hay 8788. Các mẫu dưới đây gọi CPA bằng HTTP trên chính máy; CPA tự bật HTTPS
(`server.tls.enable`, khuôn cũ là `tls.enable`) thì đổi `http://127.0.0.1:8317` thành `https://` và cho proxy bỏ
qua tên trong chứng chỉ. CPA chỉ nghe ở một địa chỉ riêng (`server.host`, khuôn cũ là `host`) thì thay
`127.0.0.1:8317` bằng địa chỉ ấy; mẫu trong trang quản trị đã điền sẵn.

```caddyfile
api.example.com {
	@admin path /management.html /v0/management* /v8/management* /v0/resource*
	handle @admin {
		respond 404
	}
	@portal path /user /user/* /v1/embeddings /v1/rerank /v2/rerank /v1/systemone /ws/google.ai.generativelanguage.* /v1alpha/ws/* /v1beta/ws/*
	handle @portal {
		reverse_proxy 127.0.0.1:8788
	}
	handle {
		reverse_proxy 127.0.0.1:8317 {
			flush_interval -1
		}
	}
}
```

Với nginx, ba dòng là bắt buộc: `proxy_buffering off` để câu trả lời stream không
bị giữ lại, `client_max_body_size 64m` để request trên 1 MB (ngữ cảnh dài, ảnh)
không bị trả 413, và `Upgrade`/`Connection` ở khối của Gemini Live để nâng cấp
WebSocket. Mẫu đầy đủ có trong trang quản trị; nạp mẫu xong thì chạy
`sudo certbot --nginx -d api.example.com` để có HTTPS.

### Sau khi có tên miền

1. Giữ `portal_listen` ở mặc định `127.0.0.1:8788` để cổng trang người dùng không
   lộ ra ngoài. Đang khai khác thì sửa rồi khởi động lại CPA. **CPA chạy trong
   Docker thì khác**: giữ `portal_listen: ":8788"` và chặn từ ngoài bằng
   `-p 127.0.0.1:8788:8788`, vì `127.0.0.1` ở đây là bên trong container và cổng
   đã công bố không tới được trang.
2. **Hệ thống · Trang người dùng**: chọn **Tên miền tuỳ chỉnh**, điền
   `https://api.example.com`, bấm Lưu.
3. **Hệ thống · Cài đặt**: khai *Tiêu đề mang IP thật* — `Cf-Connecting-Ip` với
   Cloudflare, `X-Forwarded-For` với Caddy, `X-Real-Ip` với nginx. Thiếu nó thì
   danh sách IP của key chặn sạch và giới hạn đăng nhập đếm sai người.

### Đường hầm nhanh (chỉ để thử)

Ở **Hệ thống · Trang người dùng**, chọn **Đường hầm nhanh** để plugin tự chạy
`cloudflared` và lấy một địa chỉ `trycloudflare.com`. Ba giới hạn:

- `cloudflared` phải **có sẵn** trên máy chạy CPA (trong container nếu CPA chạy
  bằng Docker); plugin không tự tải. Trang quản trị nói máy đã có hay chưa.
- Địa chỉ **đổi** mỗi lần bật lại, nên link đã gửi khách sẽ hỏng.
- Nó **chỉ công bố trang người dùng**, `/v1/embeddings`, `/v1/rerank`, `/v2/rerank`,
  `/v1/systemone` và Gemini Live, không công bố API chat.

### Chỉ trong mạng nội bộ

Khai `portal_listen: ":8788"` trong cấu hình plugin, vì mặc định cổng này chỉ nghe
trên chính máy. Khách cùng mạng gọi `http://<IP máy chủ>:8317/v1`. Embeddings
khi đó ở `http://<IP máy chủ>:8788/v1/embeddings`, Rerank ở
`http://<IP máy chủ>:8788/v1/rerank` (hoặc `/v2/rerank`), Decision ở
`http://<IP máy chủ>:8788/v1/systemone`, Gemini Live ở
`ws://<IP máy chủ>:8788/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent`.

### Dung lượng dữ liệu

Chi tiết từng lượt gọi giữ 90 ngày rồi tự xoá; số dư, hạn mức đã dùng và các tổng từ trước tới nay giữ nguyên. Đổi ở
**Hệ thống · Cài đặt · Giữ lịch sử**: ngắn nhất 30 ngày, 0 là giữ mãi. Lượt xoá chạy mỗi 30 phút, lượt đầu tiên sau khi
CPA khởi động 30 phút.

Tệp `mkp.db` không tự nhỏ lại sau khi xoá: chỗ trống được dùng lại cho dữ liệu mới, nên tệp dừng ở một cỡ. Bản sao lưu
thì chỉ mang phần dữ liệu còn lại.

### Cập nhật và lùi bản

**Trước khi cập nhật**, tạo một bản sao lưu ở **Hệ thống · Sao lưu** và cất ở máy
khác.

Cập nhật từ kho plugin của CPA (dòng `store-sources` ở mục 1) không cần khởi động lại CPA: bản cũ tự nhả cổng trang
người dùng và tệp dữ liệu cho bản mới. Những request đang chạy đúng lúc ấy vẫn trả
lời xong nhưng không tính tiền, và khách gọi trong khoảng một giây giữa hai bản nhận
401 (đang có kết nối dài ở trang người dùng thì tới năm giây). **Riêng lần cập nhật từ bản 1.3.0 trở về trước thì phải khởi động lại CPA ngay
sau đó**: các bản ấy chưa biết nhường chỗ, nên trang người dùng vẫn chạy mã cũ.

**Lùi về bản cũ** cần để ý tệp dữ liệu, vì bản cũ không mở được tệp mà bản mới đã
nâng bậc. Trước mỗi lần nâng, plugin chụp nguyên vẹn tệp cũ sang
`mkp.db.truoc-v<bậc cũ>` cạnh tệp dữ liệu và ghi đường dẫn vào nhật ký của CPA. Đã có
bản chụp cùng bậc thì bản ấy đổi tên thành `….cu`. Ổ đĩa không đủ chỗ thì nhật ký nói
rõ là không chụp được. Để lùi:

1. Dừng CPA. Trong thư mục plugin, xoá mọi tệp `manager-key-pro*.so` (macOS là `.dylib`,
   Windows là `.dll`) rồi đặt thư viện của bản cũ vào với tên `manager-key-pro.so`. Đã
   từng cài hay cập nhật từ kho plugin của CPA thì xoá thêm khối `store:` dưới
   `plugins.configs.manager-key-pro` trong `config.yaml`. Kho đặt số phiên bản vào tên tệp
   và ghim số ấy trong khối này: còn tệp mới thì CPA vẫn nạp bản mới và xoá tệp cũ, còn
   khối ghim thì CPA không nạp bản nào.
2. Cất `mkp.db` đi, xoá `mkp.db-wal` và `mkp.db-shm`, rồi đổi tên
   `mkp.db.truoc-v<bậc cũ>` thành `mkp.db`.
3. Khởi động CPA. Mọi thứ ghi sau lần nâng bậc nằm lại trong tệp vừa cất.
4. Mở trang quản trị, xem số phiên bản ở **Tổng quan** đúng là bản cũ rồi mới cho khách
   dùng lại.

Bản mới không nâng bậc thì bỏ bước 2. Chạy ổn rồi thì xoá được tệp
`truoc-v…`.

## 4. Combo

Combo là một tên gọi trỏ tới nhiều model. Khách gọi tên ấy như gọi một model; model đầu lỗi hay hết lượt thì MKP chuyển
sang model kế, và cho model vừa lỗi cooldown.

Mở **Bảng giá · Combo**, bấm **Tạo combo**, đặt tên rồi xếp các model theo thứ tự muốn dùng. Combo gọi được ngay sau khi lưu.

- **Chuyển sang model kế** khi model trước trả 401, 402, 403, 404, 408, 429, mọi mã từ 500, mất kết nối, hoặc không còn
  nguồn nào. Yêu cầu sai (400, 409, 413, 422) thì trả lỗi ngay, vì model nào cũng sẽ trả như vậy.
- **Khách đã nhận chữ thì không chuyển nữa**: luồng đứt giữa chừng kết thúc bằng lỗi.
- **Mọi model đều hỏng** thì khách nhận 503; mọi model đang cooldown thì nhận 429.
- **Tiền** tính theo model đã trả lời, một lần cho mỗi lượt gọi.
- **Danh sách model cho phép** của key và gói xét tên combo. Cho phép `combo-a` là đủ, không cần thêm từng model bên trong.
- **Giới hạn nhà cung cấp và credential** của key, của gói vẫn áp cho từng model bên trong.
- Trong danh sách model của Codex, Claude Code và Gemini, combo mới hiện sau lần CPA nạp lại cấu hình kế tiếp.

### Chuyển từ plugin Model Router

1. Ở tab Combo, bấm **Nhập từ Model Router**, xem trước rồi chọn combo cần nhập. Chúng được tạo ở trạng thái tắt, nên
   Model Router vẫn đang phục vụ.
2. Bật từng combo. MKP nhận tên ấy ngay; tắt đi thì Model Router nhận lại ngay.
3. Đủ rồi thì tắt plugin Model Router trong CPA vào lúc không có lượt gọi nào: CPA cắt những lượt nó đang chạy dở.

Muốn lùi về bản MKP không có combo thì bật lại Model Router trước, rồi mới lùi.

## 5. Embeddings

CPA không có đường `/v1/embeddings` (đã đọc tới bản 8.0.29). MKP phục vụ nó
trên cổng trang người dùng, bằng **chính credential khai trong `config.yaml`
của CPA**, và tính tiền bằng đúng key, gói, giá và hệ số như mọi request.

**Thêm một model embedding** là khai nó trong khối credential của CPA, như mọi
model khác:

```yaml
gemini-api-key:
  - api-key: AIza...
    models:
      - name: gemini-embedding-2      # tên gửi nhà cung cấp
        alias: gemini-embedding-2     # tên khách gọi; bỏ trống thì khách gọi bằng name
openai-compatibility:
  - name: jina
    base-url: https://api.jina.ai/v1
    api-key-entries:
      - api-key: jina_...
    models:
      - name: jina-embeddings-v3
```

`alias` là tên khách gọi, không phải tên hiển thị; tên hiển thị khai ở
`display-name`. Một alias có dấu cách buộc khách gửi đúng chuỗi ấy.

Mỗi lần danh mục được làm tươi, MKP quét lại `config.yaml`, nhận ra model
embedding (theo tên, theo loại model litellm khai, hoặc người vận hành đánh dấu
tay ở trang **API bổ sung**, tab *Embeddings*) và gọi thử một câu ngắn. Model dùng được ngay khi lần
gọi thử trả vector. Model hỏng vì khoá được thử lại từ nửa giờ sau, hỏng vì lý do
khác thì mỗi ngày một lần.

| Khối credential | Giao thức MKP gọi |
|---|---|
| `gemini-api-key`, `interactions-api-key` | Gemini `batchEmbedContents` (tối đa 100 câu một lần, MKP tự chia lô) |
| `openai-compatibility`, `codex-api-key`, `xai-api-key` | OpenAI `/embeddings`, chuyển tiếp nguyên thân |
| `claude-api-key` | OpenAI `/embeddings` trên base-url của khối; chỉ dùng được khi cổng ấy có đường này |
| `vertex-api-key` | chưa hỗ trợ |
| credential OAuth (tệp xác thực) | không có: các nhà cung cấp ấy không có API embeddings |

Khách gọi theo khuôn OpenAI:

```bash
curl https://api.example.com/v1/embeddings \
  -H "Authorization: Bearer <key do MKP cấp>" \
  -H "Content-Type: application/json" \
  -d '{"model": "gemini-embedding-2", "input": ["xin chào", "tạm biệt"]}'
```

**Nguồn riêng của MKP.** Nhà cung cấp không có trong CPA thì thêm thẳng ở trang
**API bổ sung**, tab *Embeddings*, mục *Nguồn riêng của MKP*: tên gọi, giao thức (OpenAI `/embeddings`
hoặc Gemini), base URL, khoá, proxy và bảng model như CPA: mỗi hàng một tên gửi
nhà cung cấp và một bí danh tùy chọn là tên khách gọi. Khoá được mã hoá bằng
`encryption_key` của plugin, không bao giờ hiện lại, và `mkpctl rotate-secret`
mã lại cả khoá này. Mỗi nguồn là một credential của nhà cung cấp `mkp-embed`
trong danh mục, nên gán credential cho key, ghim vào gói, hệ số giá và log đều
dùng được với nó. Nguồn riêng vẫn chạy khi MKP không tìm thấy `config.yaml` của
CPA, hoặc khi tệp ấy đang sai; khoá đã đọc từ `config.yaml` trước đó cũng vẫn chạy.

`dimensions` và `encoding_format: base64` dùng được với mọi giao thức. Nhà cung
cấp nào không khai số token (đường tương thích OpenAI của Google là một ví dụ đã
đo) thì MKP ước lượng từ độ dài yêu cầu, và dòng chốt ghi rõ là ước lượng.

## 6. Gemini Live

CPA không có đường WebSocket `BidiGenerateContent` của Gemini Live (đã đọc tới
bản 8.0.58): khách gọi tới nhận 404. MKP phục vụ nó trên cổng trang người dùng,
bằng **chính các khối `gemini-api-key` trong `config.yaml` của CPA**, đúng đường
của Google:

```
wss://api.example.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent
```

MKP nhận cả dạng `v1alpha` và dạng có tiền tố phiên bản (`/v1beta/ws/…`) mà thư
viện Gemini dựng khi base URL kết bằng `/v1beta`. Thư viện Gemini nào cũng dùng
được: đổi base URL sang tên miền của mình và dùng key do MKP cấp, gửi bằng tiêu
đề `x-goog-api-key` hoặc tham số `?key=`. Token tạm thời (`access_token`) chưa hỗ
trợ.

```python
from google import genai

client = genai.Client(api_key="<key do MKP cấp>",
                      http_options={"base_url": "https://api.example.com"})
config = {"response_modalities": ["AUDIO"], "output_audio_transcription": {}}
async with client.aio.live.connect(model="gemini-3.8-live", config=config) as session:
    ...
```

**Thêm một model Live** là khai nó trong khối `gemini-api-key`, như mọi model:

```yaml
gemini-api-key:
  - api-key: AIza...
    models:
      - name: gemini-3.8-live
        alias: Gemini 3.8 Live
```

Khách gọi được bằng cả alias lẫn tên của Google (`gemini-3.8-live`); MKP quy về
alias, vì danh sách model của CPA chỉ có alias. Credential OAuth và khối Vertex
không có đường này. Model Live chỉ trả âm thanh: xin `TEXT` thì Google đóng phiên
với mã 1007; muốn có chữ thì bật `output_audio_transcription`.

**Tính tiền theo lượt.** Mỗi lượt hỏi đáp của một phiên là một request: lượt đầu
qua cổng nhận ngay khi khách gửi `setup` (trước khi MKP nối tới Google), mỗi lượt
sau qua cổng nhận khi khách gửi nội dung đầu tiên của lượt, và chốt bằng
`usageMetadata` Google khai khi lượt xong. Hết hạn mức hay số dư thì phiên đóng
với mã 1008 trước khi nội dung ấy tới Google; một phiên dài tiêu vượt nhiều nhất
một lượt. Google tính lại cả ngữ cảnh của phiên ở mỗi lượt, nên lượt sau thường
nhiều token vào hơn lượt trước. Gói lượt trừ một lượt cho mỗi lượt hỏi đáp.

**Giá âm thanh.** Bảng giá có một giá vào và một giá ra cho mỗi model, nên token
âm thanh tính theo giá đó. Google tính âm thanh đắt hơn chữ (nguồn giá litellm khai
`gemini-3.8-live`: chữ 0,75 vào / 4,5 ra, âm thanh 3 vào / 12 ra USD mỗi triệu
token). Muốn thu theo âm thanh thì đặt giá riêng cho model ở **Bảng giá**. Ghi chú
của mỗi dòng chốt có số token theo phương thức (`TEXT`, `AUDIO`).

Trang **API bổ sung**, tab *Gemini Live*, hiện địa chỉ cho khách, các model Live
khai trong `config.yaml` và các phiên đang mở. Khởi động lại CPA đóng mọi phiên
với mã 1012; lượt đang dở lúc ấy không thu.
## 7. Decision (System One)

Model **quyết định** (Jev của TypeSafe AI, Gemini Decision 1, model quyết định của
Baseten, Perplexity, Microsoft…) không sinh chữ: khách gửi một trạng thái (`state`)
và các câu hỏi có kiểu (`questions`), model trả giá trị và xác suất cho từng câu.
Lối gọi này không phải chat completions và CPA không có đường nào cho nó (đã tìm
trong mã nguồn 8.1.2). MKP phục vụ `POST /v1/systemone` trên cổng trang người
dùng, theo đúng khuôn của TypeSafe ([OpenAPI chính chủ](https://api.typesafe.ai/openapi.json)):

```bash
curl https://api.example.com/v1/systemone \
  -H "Authorization: Bearer <key do MKP cấp>" \
  -H "Content-Type: application/json" \
  -d '{"model": "jev-1.13-free",
       "state": "Đơn hàng giao trễ ba ngày, khách muốn hoàn tiền ngay.",
       "questions": {
         "urgent": {"type": "noul", "instructions": "Yêu cầu này có cần xử lý gấp không?"},
         "team": {"type": "choice", "instructions": "Bộ phận nào nên nhận?",
                  "criteria": {"refund": "Hoàn tiền, đổi hàng", "shipping": "Giao hàng chậm"}},
         "frustration": {"type": "score", "instructions": "Khách bực đến mức nào?",
                         "criteria": ["Bình thường", "Bực", "Rất giận"]}}}'
```

Ba kiểu câu hỏi: `noul` (có/không, `criteria` tuỳ chọn `{"true":…, "false":…}`),
`choice` (**`criteria` là object** tên lựa chọn → mô tả, 1–255 mục) và `score`
(**`criteria` là mảng** mô tả từng mức, 1–10 mức, mức đầu là 0). Câu trả lời giữ
khuôn của nhà cung cấp (`answers` khoá theo mã câu hỏi, `usage.input_tokens`,
`usage.output_tokens`), trừ các trường của riêng nhà cung cấp bị bỏ: `usage.cost`,
`usage.cost_details`, `usage.is_byok`, `usage.opencode`, `provider`, `id`,
`provider_metadata`, `meta`.

### Thân request như SDK chính chủ

Cổng nhận đúng những gì API chính chủ của TypeSafe nhận, nên khách chỉ đổi
`TYPESAFE_BASE_URL` sang địa chỉ của plugin:

- **Thân nén:** `Content-Encoding: zstd`, `gzip` hoặc `x-gzip`, đúng một lớp, cửa sổ
  zstd tối đa 8 MiB. SDK chính chủ nén mọi thân từ 1.024 byte bằng zstd (Node có
  `zstdCompress`, Python 3.14 hoặc gói phụ `typesafe-sdk[zstd]`) và không tự lùi về
  thân không nén khi lỗi. Kiểu nén khác hoặc hai lớp trả 415, thân nén hỏng trả 400.
- **Ảnh:** thân `multipart/form-data` (phần đầu tên `request` là JSON, các phần sau
  là ảnh, asset trỏ tới bằng `part`), là cách SDK gửi mọi ảnh, hoặc `data_base64`
  trong JSON. Thân multipart đi tiếp nhà cung cấp vẫn là multipart.
- **Trần thân:** 32 MiB, áp cho cả thân nén lẫn thân đã giải, như TypeSafe.
- **Tiêu đề bật tính năng:** `TypeSafe-Danger-Zone-Images: true` (ảnh, câu hỏi
  `box`) và `TypeSafe-Danger-Zone-Long-Context: true` (ngữ cảnh 262k) được chuyển
  tiếp. SDK không tự đặt; khách thêm qua `defaultHeaders`/`headers`.
- **Mã request:** câu trả lời và câu lỗi sau cổng nhận có `X-TypeSafe-Request-Id`
  bằng mã request của MKP; SDK đọc nó vào `requestId`.

### Nguồn và tự dò đường

Nguồn khai ở trang **API bổ sung**, tab *Decision*: tên gọi, **địa chỉ gốc** (như
`TYPESAFE_BASE_URL` của SDK), danh sách model, và khoá: mượn khoá của một
credential trong `config.yaml` của CPA (đọc ở mỗi lần gọi, không lưu vào MKP;
proxy và tiêu đề của khối đi theo, trừ tiêu đề có giá trị bắt đầu bằng `$`) hoặc
khoá riêng mã hoá bằng `encryption_key` (`mkpctl rotate-secret` mã lại cả khoá
này).

Để trống địa chỉ gốc: nguồn mượn khoá thì gọi **địa chỉ của khoá mượn** (khoá
Gemini là `https://generativelanguage.googleapis.com`, đường
`/v1beta/decisions`) và chỉ gửi khoá theo kiểu của nhà ấy (`x-goog-api-key`);
nguồn dùng khoá riêng thì là `https://api.typesafe.ai`. Một nguồn chỉ mượn khoá
của một nhà cung cấp. Luật này chung cho cả bốn đường API bổ sung.

**Cloudflare Workers AI:** chọn *Cloudflare Workers AI* ở ô Nhà cung cấp. Mỗi
API token thuộc một tài khoản, nên **Account ID** (32 ký tự, ở Workers & Pages →
Account Details của tài khoản sở hữu token) điền ở **từng hàng khoá**: một nguồn
chứa được token của nhiều tài khoản, mỗi token gọi
`https://api.cloudflare.com/client/v4/accounts/<Account ID của nó>/ai`. Base URL
của nguồn là khuôn chỉ đọc. Mượn khoá Cloudflare từ `config.yaml` của CPA thì các
khối khác Account ID vẫn là một nhà cung cấp, mượn chung được; model Clef
(`@cf/cloudflare/clef`, `clef-flash`, `clef-omni`) đi `/ai/run/<model>`,
`typesafe/jev` đi `/ai/run`. Ở tab Embeddings, Cloudflare gọi
`.../ai/v1/embeddings` khuôn OpenAI. Ở tab Rerank, reranker
`@cf/baai/bge-reranker-base` đi `.../ai/run/<model>` (thân `{query, contexts}`);
Workers AI không khai số token nên lượt rerank chốt theo ước lượng. Mượn khoá
Cloudflare từ nguồn của tab khác thì MKP tự đổi gốc `.../ai` hay `.../ai/v1`
theo loại API.

**Cohere:** cùng một khoá Cohere dùng được cho cả Rerank (`/v2/rerank`) và
Embeddings (đường tương thích OpenAI `/compatibility/v1/embeddings`, Cohere khai
đủ số token). Khoá đã thêm ở nguồn Rerank mượn lại được ở tab Embeddings.

**Khoá gắn với một thứ riêng:** nhà mà khoá thuộc về một tài khoản hay máy chủ
riêng thì mỗi khoá mang địa chỉ riêng. Cloudflare: cột *Account ID* (bắt buộc).
Microsoft Foundry, TEI, tương thích OpenAI và *Khác*: cột *Địa chỉ riêng* (để
trống là Base URL của nguồn), cho một nguồn chứa khoá của nhiều tài nguyên hay
nhiều máy chủ. Nhà có địa chỉ chung (Gemini, Cohere, Voyage, Jina, OpenAI,
TypeSafe, ScaleDown) không có cột này. Lấy danh sách model bằng khoá vừa gõ thì
hỏi đúng địa chỉ của khoá ấy.

**Kiểm khoá sau khi lưu:** lưu nguồn xong, trang hỏi nhà cung cấp bằng từng khoá
riêng đang bật (đường liệt kê model, không tốn lượt gọi model). Khoá bị từ chối
hiện trong một hộp riêng kèm câu trả lời của nhà cung cấp; nút *Sửa nguồn* mở lại
form. Khoá mượn không được kiểm ở đây (chúng thuộc nguồn hay credential khác).
Cloudflare: lưu bị từ chối nếu ô API key của một khoá đang bật chính là Account
ID của khoá ấy.

**Bảng nhà cung cấp:** cả bốn tab hiện cùng một danh sách. Nhà không có loại API
của tab hiện mờ, ghi rõ lý do (ví dụ "Cohere không có Gemini Live"); nhóm khoá
không dùng được ở tab ấy cũng hiện mờ trong cây mượn khoá thay vì bị ẩn.

| Nhà | Embeddings | Rerank | Gemini Live | Decision |
|---|---|---|---|---|
| Google Gemini | có | không | có | có |
| Cohere | có | có | không | không |
| Voyage AI, Jina AI | có | có | không | không |
| OpenAI | có | không | không | có |
| Cloudflare Workers AI | có | có | không | có |
| TypeSafe, ScaleDown, Microsoft Foundry | không | không | không | có |
| TEI (tự host) | không | có | không | không |
| Tương thích OpenAI | có | có | không | có |

Người vận hành không khai đường gọi. MKP **thử lần lượt các đường đã biết và lưu
đường chạy được** cho nguồn ấy. Một đường là ba thứ: địa chỉ, khuôn thân và tiêu đề
gửi khoá. Khách luôn gọi và luôn nhận khuôn System One; plugin dịch ở hai đầu cho
nhà dùng khuôn khác.

- **Gọi:**

  | Đường | Khuôn thân | Nhà cung cấp |
  |---|---|---|
  | `<gốc>/v1/systemone` | System One | TypeSafe, OpenRouter, Vercel, Venice, DigitalOcean, Baseten, Databricks, eu/jev, Microsoft Foundry (gốc `<resource>/providers/microsoft`) |
  | `<gốc>/systemone` | System One | gốc đã kèm `/v1` |
  | `<gốc>/v1/decisions`, `<gốc>/decisions` | System One, rồi OpenAI | AI/ML API; OpenAI Decisions |
  | `<gốc>/decisions` | Google | gốc đã kèm `/v1beta` |
  | `<gốc>/v1/scaledown` | System One | ScaleDown |
  | `<gốc>/v1beta/decisions` | Google | Gemini Decisions |
  | `<gốc>/run` | Cloudflare (`{"model","input"}`) | Workers AI, model bên thứ ba (`typesafe/jev`) |
  | `<gốc>/run/<model>` | System One, tên ngắn | Workers AI, model của Cloudflare (`@cf/cloudflare/clef`) |

  Tiêu đề khoá thử theo thứ tự: `Authorization: Bearer`, `api-key` (Microsoft
  Foundry), `x-api-key` (ScaleDown), `x-goog-api-key` (Google).
- **Luật dò:** 404, 405, 400 và 422 là "không phải đường này hoặc không phải khuôn
  này", thử ứng viên kế. 401 và 403 là "không phải tiêu đề khoá này", thử tiêu đề
  kế trên cùng đường; mọi tiêu đề đều bị từ chối thì dừng vì khoá sai, trừ khi một
  đường trước đó đã nhận khoá, khi ấy dò tiếp. Câu trả lời
  có `answers` chốt đường. 402, 429, 5xx hay không kết nối được là lỗi của nguồn:
  dừng và lưu đường ở trạng thái "chưa trả answers". Lượt khách gọi thật dùng
  đường đã chốt; nguồn chưa chốt thì lượt ấy tự dò. Nút *Gọi thử* luôn dò lại từ
  đầu và kể từng lần thử (đường, khuôn, tiêu đề khoá, mã HTTP).
- **Dịch khuôn:**
  - *Cloudflare:* thân bọc `{"model","input":{state, questions, assets}}`, gỡ phong
    bì `{"result":…}` nếu có; ảnh multipart của khách đổi sang `data_base64`.
  - *Google:* `state` thành `input` (object thì thành chuỗi JSON, như tài liệu
    Google dặn), tiêu chí noul `{true,false}` thành
    `{true_description,false_description}`; usage `total_input_tokens` /
    `total_output_tokens` thành `input_tokens` / `output_tokens`.
  - *OpenAI:* câu hỏi thành mảng có `name`; noul thành `predicate` (tiêu chí
    đúng/sai ghép vào câu vì predicate không có ô tiêu chí), choice thành
    `choices[{value,description}]`, score thành `levels[{label}]`; state object
    đi bằng phần `input_json`. Câu trả lời đổi ngược lại, legend của score lấy
    từ tiêu chí của chính request. Câu `refusal` của OpenAI trả khách 422 kèm
    tên câu bị từ chối, không tính tiền.
  - Google và OpenAI không chở được ảnh (`assets`) và câu `box`: plugin bỏ qua nguồn
    ấy và thử nguồn khác. Không nguồn nào chở được thì khách nhận 400 nói rõ lý do.
- **Liệt kê model** (nút *Lấy danh sách model*): `<gốc>/v1/models`, cùng các biến
  thể `?output_modalities=decisions` và `?type=decision`, `<gốc>/models`, và các gốc
  bỏ `/v1` ở cuối hoặc bỏ đoạn `systemone`. Danh sách theo khuôn TypeSafe
  (`{"models":[{"name":…}]}`) hoặc có đánh dấu model quyết định được nhận ngay;
  danh sách không đánh dấu gì chỉ dùng khi không còn đường nào khác, và khi ấy hiện
  hết. Không lấy được thì form kể từng đường đã thử kèm mã HTTP và câu lỗi.
- Đổi địa chỉ gốc của nguồn là bỏ các đường đã lưu và dò lại.

Đã đo ngày 2026-11-24 với chính mã này (danh sách công khai, không khoá):

| Nhà cung cấp | Địa chỉ gốc | Kết quả |
|---|---|---|
| TypeSafe (chính chủ) | `https://api.typesafe.ai` | cần khoá: không khoá thì 403, báo đúng lý do; khuôn danh sách theo OpenAPI chính chủ |
| OpenRouter | `https://openrouter.ai/api` | 45 model quyết định (`?output_modalities=decisions`; danh sách mặc định 476 model không có model quyết định nào) |
| Vercel AI Gateway | `https://ai-gateway.vercel.sh/typesafe` | khuôn TypeSafe, 26 model |
| Venice | `https://api.venice.ai/api` | 2 model (`?type=decision`) |
| AI/ML API | `https://api.aimlapi.com` | 12 trên 1.529 model; gọi ở `/v1/decisions` |
| OpenCode | `https://opencode.ai/inference/systemone` | 5 trên 105 model; gọi thử `jev-1.13-free` trả `answers` |

Microsoft Foundry, ScaleDown, Cloudflare, Google và OpenAI mới kiểm bằng máy chủ giả
dựng theo ví dụ trong tài liệu chính chủ của từng nhà, chưa gọi thật (không có
khoá). Đo không khoá ngày 2026-11-24: Cloudflare trả 404 "No route for that URI"
cho đường không có và 401 cho `/ai/run`, `/ai/run/@cf/…` và `/ai/v1/…`.
Microsoft, OpenAI và ScaleDown không có danh sách đánh dấu model quyết định:
gõ tên model vào ô Model.

Dấu hiệu model quyết định đã nhận: `api.systemone` và `type: decision` (OpenCode),
`architecture.output_modalities: ["decisions"]` (OpenRouter), `type: evaluation`
(Vercel), `type: decision` (Venice), `type: internal/decisions` (AI/ML API), id bắt
đầu bằng `decision-models/` (Baseten). DigitalOcean, Databricks, Baseten và eu/jev
gọi ở `/v1/systemone` theo tài liệu của họ nhưng chưa đo được (cần khoá).

**Tính tiền** theo `usage` nhà cung cấp khai, bằng giá của model ở **Bảng giá**.
Model chưa có giá thì được phục vụ miễn phí như mọi model khác; danh sách model
trong form ghi rõ model nào "chưa có giá". Tên model của nhà cung cấp thường khác
tên trong nguồn giá litellm (`jev-1.14` của OpenCode, `typesafe/jev-1.14` của
OpenRouter, so với `typesafe/jev-1.14.0`), nên phải đặt giá hoặc tên gọi khác.

**Lỗi.** Lỗi của chính request (400, 422) trả nguyên lý do của nhà cung cấp cho
khách, đọc được cả khuôn `{"detail":…}` của TypeSafe; không thử nguồn khác. Lỗi
của nguồn (401, 402, 403, 429, 5xx) thì MKP cho nguồn ấy nghỉ và thử nguồn khác;
khách chỉ nhận mã lỗi, và mọi đường link trong câu lỗi bị gỡ trước khi ghi log.

### Chưa làm

- **Danh sách model quyết định cho khách** (`GET /v1/models` hay một base riêng
  kiểu `/typesafe/v1/models`): mỗi nhà cung cấp liệt kê một kiểu, chưa có chuẩn
  chung. Đợi chuẩn chung; khách gọi model bằng tên ở `/v1/systemone`.
