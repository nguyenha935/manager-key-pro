# Quy trình cập nhật CLIProxyAPI trên tiny-server

Tài liệu này là nguồn hướng dẫn trong repository `manager-key-pro`. CPA trên
`tiny-server` không được cập nhật bằng quy trình của 9router.

## Phạm vi vận hành

- Server: `tiny-server` (truy cập bằng Tailscale SSH).
- Runtime root duy nhất: `/root/cliproxyapi`.
- Binary: `/root/cliproxyapi/cli-proxy-api`.
- Config: `/root/cliproxyapi/config.yaml`.
- Service: user service `cliproxyapi.service`.
- Updater duy nhất: `/usr/local/bin/update-cpa` (không tách thành các lệnh con).

Không build CPA từ worktree của plugin. Không sửa trực tiếp binary, config hoặc
MKP plugin để vượt qua kiểm tra. Script `/opt/9router-ops/auto-update.sh` chỉ
dành cho 9router và tuyệt đối không dùng cho CPA.

## Quy trình bắt buộc

Đăng nhập và kiểm tra trước:

```bash
tailscale ssh root@tiny-server
/usr/local/bin/update-cpa --check
```

Chỉ khi `--check` thành công mới được cập nhật:

```bash
/usr/local/bin/update-cpa --update
```

`--check` là read-only. Nó phải kiểm tra tất cả các mục sau, theo đúng từng
thành phần nhưng vẫn trong **một lệnh duy nhất**:

1. Release CPA mới nhất có asset `linux_amd64` và checksum GitHub hợp lệ.
2. Binary đang chạy có version thật; `dev` là lỗi và phải dừng.
3. Config có ít nhất một native `api-keys` (khuôn cũ) hoặc `access.api-keys`
   (khuôn CPA 8), để endpoint `/v1/models` không bị `401 Missing API key`. Phép
   đếm đọc YAML bằng `python3`, nên máy phải có `python3` và PyYAML.
4. Panel Việt Hóa từ repo `nguyenha935/Cli-Proxy-API-Management-Center` có
   release `management.html`, version thật và digest hợp lệ; bản `dev` bị chặn.
5. MKP còn file đúng kiến trúc và symbol `cliproxy_plugin_init`. MKP là plugin
   độc lập: lệnh này chỉ kiểm tra tương thích, không build/ghi đè plugin.
6. Kiro plugin (`plugins/linux/amd64/kiro-ha.so`) còn đúng kiến trúc và symbol
   `cliproxy_plugin_init`; chỉ kiểm tra ABI, không tự build/thay plugin.
7. Không có bước nào dùng quy trình hoặc script của 9router.
8. `cliproxyapi.service` đang `active`.

CPA core, panel Việt Hóa và MKP là ba thành phần khác nhau. Panel Việt Hóa
không nằm trong CPA binary và MKP patch không phải CPA core patch. Lệnh thống
nhất chỉ giúp cập nhật vận hành thuận tiện; mỗi thành phần vẫn được báo riêng,
backup chung và health gate cho CPA.

Kiro là plugin độc lập thứ tư. Bản phát hành được cài từ registry cá nhân sau
khi đã test; `/usr/local/bin/update-cpa` chỉ kiểm tra file và ABI của Kiro,
không tải hoặc ghi đè plugin. Cooldown nội bộ của Kiro bảo vệ tài khoản và
không bị thay thế bởi cài đặt cooldown của CPA.

## Cập nhật và rollback

`--update` phải tải asset vào thư mục tạm, xác minh checksum và version candidate,
sau đó backup trước khi thay đổi. Backup nằm ở:

```text
/root/cliproxyapi/backups/cpa-update-<version>-<UTC timestamp>/
```

Backup gồm binary CPA, `config.yaml`, MKP plugin, `version.txt` và panel hiện tại.
Sau khi thay binary, updater restart service và kiểm tra service active cùng version
đúng release. Nếu health gate thất bại, binary cũ được khôi phục và service được
restart lại. Panel chỉ được thay sau khi asset mới đã qua kiểm tra.

Health gate panel phải tải toàn bộ `/management.html` vào file tạm rồi mới kiểm
tra tag version. Không dùng pipeline `curl | grep -q` dưới `pipefail`: khi `grep`
tìm thấy sớm và đóng pipe, `curl` có thể trả mã 23 dù panel hoàn toàn hợp lệ.

Khi CPA và panel đã mới nhất, `--update` phải kết thúc mà không thay runtime.

## Khuôn config của CPA 8

CPA 8 có khuôn `config.yaml` mới (`port` thành `server.port`, `api-keys` thành
`access.api-keys`, `claude-api-key` thành nhóm `api-keys.claude`…). Máy chủ đọc
được cả hai khuôn và KHÔNG tự viết lại tệp lúc khởi động; tệp chỉ chuyển khuôn ở
lần lưu đầu qua `/v8/management`. Panel Việt Hóa hiện chỉ gọi `/v0`. MKP đọc
tệp qua `internal/hostcfg`, nên chạy đúng ở cả hai khuôn; chỗ nào khác đọc
`config.yaml` cũng phải đi qua đó.

## Kiểm tra sau cập nhật

```bash
systemctl --user is-active cliproxyapi.service
/root/cliproxyapi/cli-proxy-api --config /nonexistent/update-cpa-config.yaml 2>&1 | head -1
curl -sS http://127.0.0.1:8317/management.html -o /tmp/management.html
```

Hỏi version bằng một tệp config KHÔNG tồn tại, như chính updater làm. Chạy binary
với `config.yaml` thật là khởi động một CPA thứ hai: nó nạp plugin (MKP mở chung
cơ sở dữ liệu, Kiro đi làm mới token) trước khi thua cổng.

Không gọi `/v0/management/*` mà thiếu khoá quản trị, kể cả để đo. Năm lần thiếu
khoá làm CPA khoá IP đó 30 phút, và mọi request qua Cloudflare tunnel đều mang
IP `127.0.0.1`, nên lệnh khoá chặn luôn panel của người vận hành.

Không ghi API key vào log hoặc tài liệu. Khi kiểm tra `/v1/models`, truyền native
key qua biến tạm và chỉ báo HTTP status cùng số model, không in giá trị key.

## Trạng thái đã xác nhận

Lần kiểm tra gần nhất (2026-09-27): CPA `8.0.2`, panel
`vi-20260925-190357-9bcc870`, Kiro `v0.9.6-a09ac6e`, MKP `ca101a8`, service
active, `config.yaml` vẫn ở khuôn cũ (sha256 trước và sau cập nhật trùng nhau).
Backup CPA/panel gần nhất:
`/root/cliproxyapi/backups/cpa-update-8.0.2-20260927-151349`.
