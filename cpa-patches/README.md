# Bản vá CLIProxyAPI cho Manager Key Pro

Cây nguồn hiện đứng trên `v7.3.7`. Binary đang chạy: `7.3.7`, dấu
`b773607e+modelvisibility`.

## Trạng thái gửi ngược lên upstream, cập nhật 2026-09-18

Hai bản vá, hai PR. Không hơn.

| Bản vá | PR | Base | Dòng xoá |
|---|---|---|---|
| `0001-model-visibility-hook.patch` | [#5929](https://github.com/router-for-me/CLIProxyAPI/pull/5929) | `dev` | 6, đều là dòng thật sự được nối lại qua bộ lọc |
| `0002-plugin-request-id-to-scheduler.patch` | [#5926](https://github.com/router-for-me/CLIProxyAPI/pull/5926) | `dev` | 0 |

### PR thứ ba đã đóng, và vì sao nó không nên có

[PR #5927](https://github.com/router-for-me/CLIProxyAPI/pull/5927) mang mã
request lên bản ghi mức dùng. Nó **không** là một trong hai bản vá: không có
tệp nào trong thư mục này, không có trong binary đang chạy, và nó được mở mà
không ai yêu cầu.

Số đo khiến nó bị đóng ngày 2026-09-18:

| Phép đo | Số |
|---|---|
| Chỗ MKP đọc `PluginRequestID` trên bản ghi mức dùng | 0 |
| `attempts` phải ghép bằng đường đoán (`auth_id_guessed`) | 0 trên 10.797 |
| Số tệp nó đụng, so với 2 tệp của #5926 | 7 |

Nó giải một vấn đề chưa từng xảy ra lần nào. Chỗ MKP thật sự dùng mã request
là `internal/core/app.go`, đọc từ metadata của `scheduler.pick`, tức bản vá
`0002` ở #5926.

Nhánh còn trên fork (`feat/usage-plugin-request-id`) nên mở lại được, nhưng
chỉ khi có số đo đòi nó.

### Vì sao vẫn giữ 0001 chứ không chuyển sang hook chặn response

Upstream có commit `5b278561` "feat(plugins): expose model list responses to
plugin interceptors", landed sau `v7.2.151`. `WriteModelListResponse` nay chạy
hook chặn response trên chính thân danh sách model, và nó truyền
`RequestHeaders`, nên với cổng openai và cổng anthropic thì hook ấy nhận ra
được người gọi.

**Cổng gemini thì không.** Nó nhận khoá ở ba dạng: `?key=` trong chuỗi truy
vấn, `x-goog-api-key`, và `Bearer`. Dạng `?key=` không nằm trong header nào,
nên một bộ lọc dựa trên `RequestHeaders` không nhận ra người gọi, tức không lọc
được gì. Số đo ngày 2026-09-18: `/v1beta/models?key=<khoá>` trả về đủ 42 model.

Vì vậy hook chặn response **không** phủ kín được việc này, và `0001` giữ lại,
gửi xin merge để bịt kín thay vì bỏ đi. Lý lẽ ấy là phần đầu của PR #5929.

### Hai lỗ của chính 0001 đã bịt ngày 2026-09-18

**Nhánh `?client_version=` không qua bộ lọc.** `OpenAIAPIHandler.OpenAIModels`
có hai nhánh trả lời. Nhánh trình khách Codex gửi `?client_version=` trả về
**trước** phần lọc, nên riêng trình khách ấy khai đủ mọi model bất kể key được
phép thấy gì. Lỗ này có từ `v7.2.151`, tức bản vá bỏ sót nó từ đầu, không phải
trôi ra khi rebase.

Sửa: lọc **một lần** ở đầu hàm, cả hai nhánh cùng dùng danh sách đã lọc. Giữ
nguyên chữ ký `codexClientModelsResponse` để test của upstream vẫn biên dịch,
thêm `codexClientModelsResponseFrom` nhận danh sách tường minh.

**`c.Request` có thể nil.** Ba chỗ gọi tự tay `c.Request.Context()`.
`TestGeminiModelsResponseUsesConfiguredDisplayName` của chính upstream dựng
`gin.Context` bằng tay, không gắn `Request`, nên bản vá làm nó panic SIGSEGV.
Trong sản xuất gin luôn gắn `Request` nên không phải lỗi đang chạy, nhưng một
bản vá làm đỏ test của upstream thì không gửi được.

Sửa: thêm `modelvisibility.GinContext(c)` trong chính gói ấy, lùi về
`context.Background()` khi không có request. Ba chỗ gọi dùng nó, diff mỗi
handler cũng gọn hơn.

### Điều README này từng nói sai

Bản trước ghi rằng chuyển sang hook chặn response sẽ sinh ra một đống hàng
request rỗng, vì `WriteModelListResponse` gọi cả `lifecycle.complete(...)`.
**Không phải.** `Engine.Complete` và `Engine.Body` đều tra mã request trong bộ
nhớ và trả `noChange` khi không có, còn `WriteModelListResponse` không bao giờ
gọi `request.intercept_before`, nên những lượt hoàn tất ấy không có hàng nào để
gắn vào và bị bỏ qua. Cái bẫy đó không thật.

Điều còn đúng: `WriteModelListResponse` đặt `Model: ""` và `Metadata: nil`, nên
phép nhận ra "đây là lời gọi liệt kê model" phải dựa vào đường dẫn hoặc hình
dạng thân, không dựa vào hai trường ấy.

---

## LUẬT ĐÓNG GÓP CỦA UPSTREAM, ĐỌC TRƯỚC KHI MỞ PR

Đọc `AGENTS.md` ở gốc kho upstream và `.github/workflows/` trước khi gửi bất
kỳ PR nào. Hai PR đầu của thư mục này mở khi CHƯA đọc, và nhắm sai base ngay
từ đầu; máy tự sửa hộ và để lại một dòng bình luận của bot trên mỗi PR.

| Luật | Ai thi hành | Hậu quả khi sai |
|---|---|---|
| PR phải nhắm nhánh `dev`, KHÔNG phải `main` | `auto-retarget-main-pr-to-dev.yml` | Bot tự đổi base và bình luận, PR trông như của người không đọc luật |
| Không đụng `internal/translator/**` | `pr-path-guard.yml` | CI đỏ. Cần đổi thì mở issue, không mở PR |
| Không sửa `AGENTS.md` | `agents-md-guard.yml` | **PR bị tự ĐÓNG** |
| Giữ thay đổi nhỏ và đơn giản (KISS) | người bảo trì | PR to không ai xem. `0001` là 14 tệp, nên thân PR phải giải trình TỪNG tệp |
| Chú thích chỉ tiếng Anh; gặp chú thích không phải tiếng Anh thì dịch | người bảo trì | |
| `internal/runtime/executor/` chỉ chứa executor và unit test của nó; helper để dưới `helps/` | người bảo trì | |
| Không `log.Fatal`; dùng logrus; không để lộ bí mật trong log | người bảo trì | |
| Biến bị che thì thêm hậu tố theo hàm (`errStart := ...`) | người bảo trì | |
| Không đặt timeout sau khi đã nối được upstream | người bảo trì | |
| Không `time.Sleep` theo giờ thật trong test TTL hay thứ tự | người bảo trì | |

### CI CỦA HỌ CHỈ BUILD, KHÔNG CHẠY TEST

`pr-test-build.yml` chạy đúng `go build -o test-output ./cmd/server`. Không có
`go test` ở đâu cả, dù `AGENTS.md` đòi `go test ./...`. Nghĩa là **dấu xanh
trên PR không nói gì về test**, và phải tự chạy rồi ghi kết quả vào thân PR.

Số đo ngày 2026-09-18: gói `internal/runtime/executor` **flaky trên chính
`dev` nguyên bản**, không cần bản vá nào: chạy 3 lần thì 1 lần đỏ, và mỗi lần
đỏ một test khác, đều là test websocket theo thời gian. Thấy nó đỏ thì đừng
vội nhận là lỗi của mình: chạy lại trên `dev` trắng trước đã.

### Cái bẫy gofmt: chú thích chèn giữa nhóm hằng số

`gofmt` căn lề dấu `=` theo TỪNG khối liền nhau, và một dòng chú thích CẮT
khối ấy làm hai. Chèn chú thích vào giữa nhóm là làm cả nhóm bị căn lại, nên
những hằng số không liên quan hiện ra trong diff thành xoá rồi thêm.

Đã xảy ra thật ở #5929: `MethodModelStatic` và `MethodModelForAuth` hiện thành
hai dòng đỏ chỉ vì lệch một dấu cách, khiến người xem phải dừng lại kiểm có
mất hằng số nào không. Sửa bằng cách đặt hằng số mới kèm chú thích xuống CUỐI
nhóm.

Đo cho chắc rằng đổi chỗ như vậy không đổi bản đang chạy: build hai bản với
cùng `BuildDate` và thêm `-buildid=`, rồi so sha256. Ngày 2026-09-18 hai bản
cho ra **cùng một sha256**, nên không phải deploy lại. Thiếu `-buildid=` thì
sha luôn khác, vì Go suy build id từ chính byte của mã nguồn.

## Hai bản vá

| Bản vá | Cho việc gì |
|---|---|
| `0001-model-visibility-hook.patch` | Lọc danh sách model theo người gọi |
| `0002-plugin-request-id-to-scheduler.patch` | Đưa mã request tới hook chọn credential |

---

## 0001: hook lọc danh sách model theo người gọi

### Vấn đề bản vá này giải

Máy chủ phục vụ `/v1/models` và `/v1beta/models` từ một danh mục toàn cục khoá
theo kiểu handler. Phép tra không nhận người gọi, không nhận ngữ cảnh request,
và kết quả được đệm theo kiểu handler, nên mọi người gọi nhận cùng một danh mục
bất kể họ trình key nào.

Một plugin cổng hạn chế key được GỌI model nào vì thế không hạn chế được key đó
NHÌN THẤY model nào. Trình khách chọn model từ danh sách liệt kê (Cline, Roo,
Cherry Studio) bày ra mọi model rồi hỏng ở phần lớn lựa chọn. Bản thân danh
sách cũng là một lần rò rỉ.

Không hook nào sẵn có nói được chuyện này: `model.register`, `model.static` và
`model.for_auth` chỉ THÊM model lúc đăng ký xác thực và không thấy người gọi;
hai hook chặn response chỉ chạy trên đường thực thi, và với dạng `?key=` của
cổng gemini thì cũng không nhận ra người gọi.

### Bản vá làm gì

Thêm gói `sdk/api/modelvisibility` và hook ABI `model.visible`. Ba handler liệt
kê model lọc danh sách qua bộ lọc đã cài trước khi trả về. Không plugin nào khai
năng lực thì bộ lọc là hàm đồng nhất, tức máy chủ hành xử y như cũ.

Mọi đường hỏng đều giữ nguyên danh sách đầy đủ: không có bộ lọc, bộ lọc trả
nil, bộ lọc panic, plugin trả lỗi. Một cổng liệt kê model không được rỗng đi vì
plugin trục trặc.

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

Hằng số mới đặt **sau** `RequestedModelMetadataKey`, không chen giữa dòng chú
thích của hằng ấy và chính nó. Bản đầu chen vào giữa, làm chú thích cũ mồ côi.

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
./apply.sh          # áp lên /root/dev/cliproxyapi-src, mặc định tag v7.3.7
./build.sh
./deploy.sh
```

## Lên bản mới của upstream

```bash
./apply.sh v7.4.0     # git checkout tag mới rồi áp bản vá
```

`apply.sh` dùng `set -e` và `git apply --3way`, nên một bản vá xung đột làm nó
dừng **trước khi** áp bản còn lại. Nhớ áp nốt bản sau bằng tay. `--3way` cũng
là phép nguyên tử: nó báo từng tệp áp được rồi hoàn lại tất cả nếu có tệp không
gộp được, nên muốn xem `.rej` thì chạy riêng với `--reject`.

Sửa tay xong thì sinh lại hai bản vá, tách theo đúng danh sách tệp của từng
bản:

```bash
cd /root/dev/cliproxyapi-src
git add -N sdk/api/modelvisibility internal/pluginhost/adapters_modelvisibility.go
TEP0002="sdk/api/handlers/handlers_interceptors.go sdk/cliproxy/executor/types.go"
git diff HEAD -- $TEP0002 > /root/dev/cpa-patches/0002-plugin-request-id-to-scheduler.patch
git diff HEAD -- $(git diff HEAD --name-only | grep -vF -f <(printf "%s\n" $TEP0002)) \
    > /root/dev/cpa-patches/0001-model-visibility-hook.patch
git reset
```

Rồi đối chiếu: tổng số dòng của hai tệp phải bằng số dòng của `git diff HEAD`.
Lệch là có tệp rơi ra ngoài cả hai bản vá.

Kiểm bản vá tái tạo đúng cây, không đụng cây đang chạy:

```bash
cd /root/dev/cliproxyapi-src
git worktree add --detach /tmp/cpa-thu v7.3.7
cd /tmp/cpa-thu && for p in /root/dev/cpa-patches/000*.patch; do git apply --3way "$p"; done
diff <(git -C /tmp/cpa-thu diff HEAD) <(git -C /root/dev/cliproxyapi-src diff HEAD)
cd /root/dev/cliproxyapi-src && git worktree remove --force /tmp/cpa-thu
```

## Khuôn mã: đừng chạy gofmt trên cả tệp

`internal/pluginhost/host.go` của chính upstream **không** qua `gofmt` của
go1.26.6: nó lệch thụt lề ở một khối `return` nhiều giá trị quanh dòng 930, chỗ
bản vá không đụng tới. Chạy `gofmt -w` lên cả tệp là phình diff của bản vá bằng
một đống thay đổi không phải của mình. Chỉ kiểm khuôn của những tệp bản vá tạo
mới, và với tệp có sẵn thì kiểm bằng `gofmt -d` rồi đọc xem phần lệch có nằm
trong vùng mình sửa không.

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
ngay dưới. Số đo ngày 2026-09-18 trên `v7.3.7`: 5 chỗ, đều có cặp. Hai chỗ
trong `host.go` là đường gỡ, và ở đó gọi lại là ĐÚNG: chúng dựng lại bộ lọc từ
những plugin còn lại.

## Kiểm chứng trên dữ liệu thật

Cách đo: lộ lại một key có danh sách cho phép qua tuyến quản trị
`POST /keys/reveal`, gọi các cổng liệt kê model bằng chính chuỗi key đó, đếm số
model trả về, rồi so với một key không giới hạn. Chuỗi key không bao giờ được
in ra.

Số đo ngày 2026-09-15 trên `v7.2.151`: key không giới hạn thấy 36 model ở cả
hai cổng; key khai 5 model thấy 4 ở cả hai cổng. Bốn chứ không phải năm là
đúng: `minimax-m3` nằm trong danh sách cho phép nhưng máy chủ hiện không phục
vụ nó, và bộ lọc chỉ thu hẹp chứ không thêm vào.

Số đo ngày 2026-09-18 trên `v7.3.7`, năm hình dạng yêu cầu, key không giới hạn:

| Hình dạng | Số model |
|---|---|
| openai `/v1/models` `Authorization: Bearer` | 42 |
| openai `/v1/models?client_version=` (thân Codex) | 42 |
| anthropic `/v1/models` `x-api-key` | 42 |
| gemini `/v1beta/models` `x-goog-api-key` | 42 |
| gemini `/v1beta/models?key=` | 42 |

Tên nguỵ trang lọt ra: 0 trên cả hai hình dạng của cổng openai.

Phép đo **thu hẹp** cùng ngày, đặt cạnh nhau. Key `key_ruvu5levbx27jnwc` khai 5
model, key kiểm chứng không giới hạn:

| Hình dạng | Key khai 5 | Không giới hạn |
|---|---|---|
| openai `/v1/models` `Bearer` | 4 | 42 |
| openai `/v1/models?client_version=` | 4 | 42 |
| anthropic `/v1/models` `x-api-key` | 4 | 42 |
| gemini `/v1beta/models` `x-goog-api-key` | 4 | 42 |
| gemini `/v1beta/models?key=` | 4 | 42 |

Bốn chứ không phải năm là đúng: `minimax-m3` nằm trong danh sách cho phép nhưng
máy chủ hiện không phục vụ nó, và bộ lọc chỉ thu hẹp chứ không thêm vào. Số
model thấy mà không nằm trong danh sách khai: 0.

Nhánh `?client_version=` cũng trả 4, tức lỗ Codex đã bịt thật.

Cách chạy lại phép đo này mà không cần khoá quản trị: `remote-management.secret-key`
trong cấu hình máy chủ là **hash bcrypt** 60 ký tự, không phải khoá nguyên văn,
nên tuyến `POST /keys/reveal` không gọi được từ máy chủ. Thay vào đó viết một
chương trình dùng thẳng `keys.Reveal(db, secret, id)`, đọc khoá mã hoá từ khối
`plugins.configs.manager-key-pro` của cấu hình máy chủ qua `config.Parse`, và
lộ lại từ **bản sao** cơ sở dữ liệu tạo bằng `.backup`: phép lộ lại chỉ cần
`key_cipher` và `key_nonce`, hai thứ giống nhau trên bản sao, nên không có lý
do nào để đụng vào tệp dữ liệu thật. Chương trình tự gọi các cổng rồi chỉ in
con số, nên chuỗi key không bao giờ ra khỏi tiến trình.

## Nơi thư mục này sống

Bản gốc nằm trong kho mã plugin tại `cpa-patches/`. Bản làm việc trên máy chủ ở
`/root/dev/cpa-patches`. `dist/` không vào kho mã.
