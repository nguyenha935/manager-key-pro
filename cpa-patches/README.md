# Bản vá CLIProxyAPI cho Manager Key Pro

Hai bản vá độc lập, không đụng chung tệp nào, áp được riêng lẻ. Plugin cần cả
hai.

| Bản vá | Cho việc gì |
|---|---|
| `0001-model-visibility-hook.patch` | Lọc danh sách model theo người gọi |
| `0002-plugin-request-id-to-scheduler.patch` | Đưa mã request tới hook chọn credential |

---

## 0001: hook lọc danh sách model theo người gọi

## Vấn đề bản vá này giải

Máy chủ phục vụ `/v1/models` và `/v1beta/models` từ một danh mục toàn cục
khoá theo kiểu handler. Phép tra không nhận người gọi, không nhận ngữ cảnh
request, và kết quả được đệm theo kiểu handler, nên mọi người gọi nhận cùng
một danh mục bất kể họ trình key nào.

Một plugin cổng hạn chế key được GỌI model nào vì thế không hạn chế được key
đó NHÌN THẤY model nào. Trình khách chọn model từ danh sách liệt kê (Cline,
Roo, Cherry Studio) bày ra mọi model rồi hỏng ở phần lớn lựa chọn. Bản thân
danh sách cũng là một lần rò rỉ.

Không hook nào sẵn có nói được chuyện này: `model.register`, `model.static`
và `model.for_auth` chỉ THÊM model lúc đăng ký xác thực và không thấy người
gọi; hai hook chặn response chỉ chạy trên đường thực thi.

## Bản vá làm gì

Thêm gói `sdk/api/modelvisibility` và hook ABI `model.visible`. Ba handler
liệt kê model lọc danh sách qua bộ lọc đã cài trước khi trả về. Không plugin
nào khai năng lực thì bộ lọc là hàm đồng nhất, tức máy chủ hành xử y như cũ.

Mọi đường hỏng đều giữ nguyên danh sách đầy đủ: không có bộ lọc, bộ lọc trả
nil, bộ lọc panic, plugin trả lỗi. Một cổng liệt kê model không được rỗng đi
vì plugin trục trặc.

---

## 0002: đưa mã request tới hook chọn credential

Hook `scheduler.pick` không mang mã request nào, nên một lần từ chối của plugin
ở đó không nối được về hàng request mà chính plugin vừa mở ở
`request.intercept_before`. Hàng ấy chốt bằng mã suy từ lượt kết thúc của máy
chủ, tức `upstream_rejected`, tức đổ lỗi cho nhà cung cấp về một lần chặn của
chính plugin.

Số đo trên bản chạy thật trước bản vá: 0 hàng mang `provider_not_allowed` hay
`binding_unavailable` trong toàn bộ lịch sử, trong khi có 111 hàng
`upstream_rejected` không phân biệt được cái nào thật ra là plugin chặn.

Bản vá không thêm đường truyền nào. Map metadata giao cho bộ theo dõi vòng đời
CHÍNH LÀ map trở thành `Options.Metadata` của lượt thực thi, và
`Options.Metadata` được sao sang `SchedulerOptions.Metadata`. Ghi một khoá vào
map đó là đủ: hai tệp, một hằng số và một khối bốn dòng.

Máy chủ chưa vá không đặt khoá này, và plugin lùi về nhãn cũ chứ không hỏng.

---

## Tệp

| Tệp | Vai trò |
|---|---|
| `0001-model-visibility-hook.patch` | Lọc danh sách model theo người gọi |
| `0002-plugin-request-id-to-scheduler.patch` | Mã request tới hook chọn credential |
| `apply.sh` | Đưa cây nguồn về tag rồi áp bản vá |
| `build.sh` | Build binary đã vá vào `dist/` |
| `deploy.sh` | Sao lưu binary đang chạy, thay nguyên tử, khởi động lại, kiểm tra sống |
| `rollback.sh` | Trả lại binary đã sao lưu |

## Dùng

```bash
cd /root/dev/cpa-patches
./apply.sh          # áp lên /root/dev/cliproxyapi-src, mặc định tag v7.2.151
./build.sh
./deploy.sh
```

## Lên bản mới của upstream

```bash
./apply.sh v7.2.160     # git checkout tag mới rồi áp bản vá
```

Bản vá xung đột thì `apply.sh` dừng và để lại `.rej`. Sửa tay, rồi sinh lại
bản vá:

```bash
cd /root/dev/cliproxyapi-src
git add -N sdk/api/modelvisibility internal/pluginhost/adapters_modelvisibility.go
git diff > /root/dev/cpa-patches/0001-model-visibility-hook.patch
git reset
```

## Gửi ngược lên upstream

Cả hai bản vá cố ý viết theo lối của upstream: gói mới nằm dưới `sdk/api/`,
hook khai cùng chỗ với các hook khác, cờ năng lực cùng khuôn, hằng số metadata
cùng tệp với các hằng sẵn có, và không đổi hành vi khi không plugin nào dùng.
Mỗi bản đứng riêng được thành một pull request.

## Cái bẫy đã sập một lần: gắn nhầm chỗ đăng ký

Bản vá đầu tiên gắn `RegisterModelVisibility()` vào `internal/pluginhost/host.go`
cạnh hai lời gọi `RegisterFrontendAuthProviders()` ở đó. Cả hai chỗ ấy đều là
đường **gỡ** plugin. Ba đường **nạp** thật nằm ở `sdk/cliproxy/`:

| Tệp | Khi nào chạy |
|---|---|
| `sdk/cliproxy/builder.go` | Khởi động |
| `sdk/cliproxy/service_plugins.go` | Nạp lại plugin |
| `sdk/cliproxy/service_lifecycle.go` | Vòng đời dịch vụ |

Hệ quả: máy chủ build sạch, chạy sạch, không một dòng lỗi, và không lọc gì cả.
Vì vậy `RegisterModelVisibility` in ra một dòng khi cài được bộ lọc. Sau mỗi
lần rebase, kiểm bằng dòng đó trước khi kiểm bằng dữ liệu:

```bash
journalctl --user -u cliproxyapi --since '2 min ago' --no-pager \
    | grep 'model visibility filter installed'
```

Khi rebase lên bản mới, đếm lại số chỗ gọi và đối chiếu:

```bash
cd /root/dev/cliproxyapi-src
grep -rn 'RegisterFrontendAuthProviders()' --include='*.go' . | grep -v _test.go
```

Mỗi chỗ trong danh sách đó phải có đúng một lời gọi `RegisterModelVisibility()`
ngay dưới.

## Kiểm chứng trên dữ liệu thật

Cách đo đã dùng: lộ lại một key có danh sách cho phép, gọi `/v1/models` và
`/v1beta/models` bằng chính chuỗi key đó, đếm số model trả về, rồi so với một
key không giới hạn. Chuỗi key không bao giờ được in ra.

Số đo ngày 2026-09-15: key không giới hạn thấy 36 model ở cả hai cổng; key khai
5 model thấy 4 ở cả hai cổng. Bốn chứ không phải năm là đúng: `minimax-m3` nằm
trong danh sách cho phép nhưng máy chủ hiện không phục vụ nó, và bộ lọc chỉ thu
hẹp chứ không thêm vào.

## Nơi thư mục này sống

Bản gốc nằm trong kho mã plugin tại `cpa-patches/`. Bản làm việc trên máy chủ ở
`/root/dev/cpa-patches`. `dist/` không vào kho mã.
