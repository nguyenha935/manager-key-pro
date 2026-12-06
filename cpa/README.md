# CLIProxyAPI: build và deploy, KHÔNG bản vá nào

Máy chủ đang chạy là **bản nguyên gốc của upstream** (hiện `v8.1.2`, kiểm bằng `/usr/local/bin/update-cpa --check`), không một dòng vá. Kiểm bằng một lệnh:

```bash
strings /root/cliproxyapi/cli-proxy-api | grep -c modelvisibility   # phải là 0
```

## Luật: mọi tính năng phải tự chạy được trong plugin

Bản vá vào mã nguồn máy chủ là lựa chọn CUỐI, không phải lựa chọn đầu. Mỗi bản
vá phải rebase sau mỗi bản mới của upstream, và không ai bảo đảm nó được merge.

Hai bản vá từng chạy ở đây, và cả hai đã BỎ ngày 2026-09-18, vì đo ra rằng
plugin tự làm được bằng những hook máy chủ ĐÃ CÓ. Chi tiết ở `ban-va-da-bo/`.

**Trước khi nghĩ tới bản vá, phải trả lời được ba câu, bằng số đo:**

1. Hook nào máy chủ đã có mà chưa thử? Máy chủ có 13 hook; `AGENTS.md` của nó
   và `sdk/pluginapi/types.go` liệt kê đủ.
2. Hook ấy mang thiếu gì? Đọc đúng KHUÔN DỮ LIỆU của hook ấy, không suy từ
   hook khác: máy chủ đặt tên khác nhau cho cùng một thứ ở hai hook. Số đo
   2026-09-18: hook request dùng `Headers`, hook response dùng
   `RequestHeaders`, và plugin đọc trượt suốt một thời gian vì dùng chung một
   khuôn.
3. Phần thiếu ấy có lưu lượng thật không? Đếm trên nhật ký trước khi vá.

## Dùng

```bash
cd /root/dev/cpa
./build.sh          # build từ /root/dev/cliproxyapi-src, cây phải SẠCH
./deploy.sh         # sao lưu, thay nguyên tử, khởi động lại, kiểm sống
./rollback.sh /root/cliproxyapi/backups/<bản>
```

## Lên bản mới của upstream

Không còn bản vá nên không còn gì phải rebase:

```bash
cd /root/dev/cliproxyapi-src
git fetch origin && git checkout v7.4.0
cd /root/dev/cpa && ./build.sh && ./deploy.sh
```

Sau deploy, đo lại phép lọc danh sách model, vì nó dựa vào HÌNH DẠNG thân trả
lời của máy chủ và hình dạng ấy đổi theo bản:

```bash
cd /root/dev/worktrees/mkp-v1
scripts/shadow/up.sh && go run -buildvcs=false ./cmd/shadowcheck; scripts/shadow/down.sh
```

## Luật đóng góp của upstream, đọc TRƯỚC khi mở PR

Đọc `AGENTS.md` ở gốc kho upstream và `.github/workflows/`. Hai PR đầu từ đây
mở khi chưa đọc, và nhắm sai base ngay từ đầu.

| Luật | Ai thi hành | Hậu quả khi sai |
|---|---|---|
| PR phải nhắm nhánh `dev`, KHÔNG phải `main` | `auto-retarget-main-pr-to-dev.yml` | Bot tự đổi base và bình luận, PR trông như của người không đọc luật |
| Không đụng `internal/translator/**` | `pr-path-guard.yml` | CI đỏ. Cần đổi thì mở issue, không mở PR |
| Không sửa `AGENTS.md` | `agents-md-guard.yml` | **PR bị tự ĐÓNG** |
| Giữ thay đổi nhỏ và đơn giản (KISS) | người bảo trì | PR to không ai xem |
| Chú thích chỉ tiếng Anh | người bảo trì | |
| `internal/runtime/executor/` chỉ chứa executor và unit test; helper để dưới `helps/` | người bảo trì | |
| Không `log.Fatal`; dùng logrus; không để lộ bí mật trong log | người bảo trì | |
| Biến bị che thì thêm hậu tố theo hàm (`errStart := ...`) | người bảo trì | |
| Không đặt timeout sau khi đã nối được upstream | người bảo trì | |
| Không `time.Sleep` theo giờ thật trong test TTL hay thứ tự | người bảo trì | |

### CI CỦA HỌ CHỈ BUILD, KHÔNG CHẠY TEST

`pr-test-build.yml` chạy đúng `go build -o test-output ./cmd/server`. Không có
`go test` ở đâu cả, dù `AGENTS.md` đòi `go test ./...`. Nghĩa là **dấu xanh
trên PR không nói gì về test**, và phải tự chạy rồi ghi kết quả vào thân PR.

Số đo 2026-09-18: gói `internal/runtime/executor` **flaky trên chính `dev`
nguyên bản**, không cần bản vá nào: chạy 3 lần thì 1 lần đỏ, mỗi lần đỏ một
test khác, đều là test websocket theo thời gian. Thấy nó đỏ thì chạy lại trên
`dev` trắng trước đã.

### Cái bẫy gofmt: chú thích chèn giữa nhóm hằng số

`gofmt` căn lề dấu `=` theo TỪNG khối liền nhau, và một dòng chú thích CẮT khối
ấy làm hai. Chèn chú thích vào giữa nhóm là làm cả nhóm bị căn lại, nên những
hằng số không liên quan hiện ra trong diff thành xoá rồi thêm. Đã xảy ra thật ở
PR #5929. Đặt hằng số mới kèm chú thích xuống CUỐI nhóm.

Đo cho chắc một lần đổi chỗ như vậy không đổi bản đang chạy: build hai bản với
cùng `BuildDate` và thêm `-buildid=`, rồi so sha256. Thiếu `-buildid=` thì sha
luôn khác, vì Go suy build id từ chính byte của mã nguồn.

## Tệp

| Tệp | Vai trò |
|---|---|
| `build.sh` | Build binary vào `dist/` từ cây nguồn SẠCH |
| `deploy.sh` | Sao lưu binary đang chạy, thay nguyên tử, khởi động lại, kiểm sống |
| `rollback.sh` | Trả lại binary đã sao lưu |
| `ban-va-da-bo/` | Hai bản vá đã bỏ, giữ làm lịch sử. KHÔNG áp lại |

`dist/` không vào kho mã.
