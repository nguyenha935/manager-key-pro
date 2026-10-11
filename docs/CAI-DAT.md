# Cài đặt và công bố

Tài liệu này dành cho người vận hành cài Manager Key Pro (MKP) vào một máy chủ
CLIProxyAPI (CPA). Nó trả lời ba câu: MKP lấy cấu hình của CPA ở đâu, tệp dữ
liệu nằm ở đâu, và làm sao cho khách vào được API lẫn trang người dùng.

Mọi điều dưới đây cũng hiện trong trang quản trị, ở **Hệ thống · Đường dẫn** và
**Hệ thống · Trang người dùng**. Trang quản trị dựng mẫu cấu hình bằng số thật
của máy đang chạy, nên ưu tiên đọc ở đó.

## 1. Khai plugin trong CPA

Đặt tệp thư viện vào thư mục plugin của CPA theo hệ điều hành và kiến trúc, ví
dụ `plugins/linux/amd64/manager-key-pro.so`, rồi khai trong `config.yaml` của
CPA:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    manager-key-pro:
      enabled: true
      encryption_key: env:MKP_ENCRYPTION_KEY   # 64 ký tự hex, đặt trước khi dùng thật
      portal_listen: 127.0.0.1:8788            # trang người dùng; xem mục 3
```

Hai khoá đường dẫn `db_path` và `cpa_config_path` **để trống** là đúng cho
mọi cách cài chuẩn: MKP tự tìm (mục 2).

## 2. Đường dẫn

### config.yaml của CPA

MKP đọc tệp này để lấy danh mục credential, bảng giá theo nhà cung cấp, combo
của model-router và cổng API của CPA. Nó tìm theo thứ tự:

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
  làm base URL trong client, kèm key do MKP cấp.
- **Trang người dùng** do MKP phục vụ (`portal_listen`, mặc định 8788, đường dẫn
  `/user`): xem key, hạn mức, log, mua gói.

Cách gọn nhất là **một tên miền chia theo đường dẫn**: `/user` về trang người
dùng, mọi đường khác về CPA. Trang quản trị hiện **Địa chỉ API cho khách** và
mẫu cấu hình đã điền sẵn số của máy.

### Cloudflare Tunnel có tên (khuyên dùng)

Không cần mở cổng nào. Cần tên miền đã đưa vào Cloudflare.

```bash
cloudflared tunnel login
cloudflared tunnel create cpa
cloudflared tunnel route dns cpa api.example.com
sudo cloudflared service install
```

`/etc/cloudflared/config.yml` — dòng có `path` phải đứng **trước** dòng chỉ có
hostname:

```yaml
tunnel: <MÃ TUNNEL>
credentials-file: /root/.cloudflared/<MÃ TUNNEL>.json
ingress:
  - hostname: api.example.com
    path: ^/user(/|$)
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    service: http://127.0.0.1:8317
  - service: http_status:404
```

### Tên miền trỏ thẳng IP (Caddy hoặc nginx)

Tạo bản ghi DNS A trỏ về IP máy chủ, chỉ mở cổng 80 và 443. Không mở thẳng 8317
hay 8788.

```caddyfile
api.example.com {
	@portal path /user /user/*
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

Với nginx, `proxy_buffering off` là bắt buộc để câu trả lời stream không bị giữ
lại; mẫu đầy đủ có trong trang quản trị.

### Sau khi có tên miền

1. Đặt `portal_listen: 127.0.0.1:8788` để cổng trang người dùng không lộ ra
   ngoài, rồi khởi động lại CPA.
2. **Hệ thống · Trang người dùng**: chọn **Tên miền tuỳ chỉnh**, điền
   `https://api.example.com`, bấm Lưu.
3. **Hệ thống · Cài đặt**: khai *Tiêu đề mang IP thật* — `Cf-Connecting-Ip` với
   Cloudflare, `X-Forwarded-For` với Caddy, `X-Real-Ip` với nginx. Thiếu nó thì
   danh sách IP của key chặn sạch và giới hạn đăng nhập đếm sai người.

### Đường hầm nhanh (chỉ để thử)

`tunnel_mode: quick` cho plugin tự chạy `cloudflared` và lấy một địa chỉ
`trycloudflare.com`. Ba giới hạn:

- `cloudflared` phải **có sẵn** trên máy chạy CPA (trong container nếu CPA chạy
  bằng Docker); plugin không tự tải. Trang quản trị nói máy đã có hay chưa.
- Địa chỉ **đổi** mỗi lần bật lại, nên link đã gửi khách sẽ hỏng.
- Nó **chỉ công bố trang người dùng**, không công bố API.

### Chỉ trong mạng nội bộ

`tunnel_mode: off`. Khách cùng mạng gọi `http://<IP máy chủ>:8317/v1`; trang
người dùng cần `portal_listen` nghe ngoài 127.0.0.1, ví dụ `:8788`.
