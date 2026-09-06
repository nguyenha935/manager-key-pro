# Pipeline giá: một đường cho mọi nhà cung cấp

Tài liệu này ghi lại kết quả audit ngày 2026-09-06 và hình dạng cuối của pipeline
giá. Nó tồn tại vì bốn lỗi dưới đây đều có cùng một gốc: **một quyết định được suy
ra ở nhiều chỗ, và không chỗ nào nói ra căn cứ của mình.**

## Đường đi của một request

```
request đến
  → intercept_before
  → pricing.Resolve(model)            ← CHỖ DUY NHẤT quyết định giá
      1. hàng admin (bảng `pricing`)                 origin "admin"
      2. builtin theo TẦNG, tên chính xác            origin "default:tier"
      3. pricing_base, nhà phát hành thắng bán lại   origin "base:<source>"
      4. rút gọn tên (namespace, hậu tố tầng) rồi lặp lại 1-3
      5. builtin theo họ model                       origin "default"
      6. ErrUnpriced                                 → chặn ở cổng
  → PlaceHold  → SelectQuota  → cho đi / từ chối
```

`pricing_base` được nạp bởi `pricing.SyncSources` từ ba nguồn ngoài
(`models.dev`, `litellm`, `openrouter`), chạy trong janitor mỗi 24 giờ.

## Bốn lỗi đã sửa

### 1. Một hàng lỗi làm rơi cả nguồn

`normalizeSourceRows` trả `error` ngay khi gặp một hàng thiếu giá hoặc sai tên, và
`SyncSources` coi đó là lỗi TOÀN NGUỒN: giữ ảnh cũ, không nhận hàng nào.

Hậu quả đo được: cả ba nguồn đứng ở trạng thái `error` với ảnh cũ ngày 03/09, nên
`gpt-6-astra` — model vừa được công bố — không có giá và bị chặn ở cổng nhận. 26/26
request tới nó đều bị từ chối.

Sửa: `normalizeSourceRowsPartial` tách **lỗi từng hàng** khỏi **lỗi payload**. Hàng
lỗi bị loại và đếm vào `rejected`; các hàng còn lại vẫn được hợp nhất. Sau khi sửa:
models.dev 2.526 hàng hợp lệ / 268 loại, litellm 2.648 / 163, openrouter 404 / 27 —
cả ba `ok`.

Ba cửa giữ ảnh cũ vẫn còn, vì chúng bảo vệ thứ khác:

| Tình huống | Hành động |
|---|---|
| payload không đọc được / rỗng | giữ ảnh cũ |
| mọi hàng đều lỗi | giữ ảnh cũ |
| số hàng tụt dưới nửa lần trước | giữ ảnh cũ (`degraded`) |
| một số hàng lỗi | **loại hàng đó, nhận phần còn lại** |

### 2. Mã "chưa có giá" bị đọc thành "hết hạn mức"

`ClassifyError` với `outcome = "rejected"` trả `quota_exhausted` ở nhánh **mặc
định** khi không phép đoán theo câu chữ nào nhận ra mã. `model_unpriced` không có
nhánh nào, nên nó rơi vào đó.

Response gốc trả đúng `model_unpriced`; DB thì ghi `quota_exhausted`. Hai mã dẫn tới
hai việc khác nhau hoàn toàn — hết hạn mức thì admin nạp gói, chưa có giá thì admin
thêm giá hoặc đợi sync — nên trộn chúng là dẫn admin đi sai đường.

Sửa:

- `logging.CodeModelUnpriced` là mã chính thức.
- `classifyPluginReject` đọc **mã do chính plugin viết ra TRƯỚC** mọi phép đoán theo
  câu chữ. `terminateJSON` đặt mã vào `error.type`, nên với hàng `rejected` cái mã đó
  là sự thật, không phải manh mối.
- Mã thuộc nhóm `policy`, không phải `upstream`: đây là quyết định của chính hệ này,
  và chưa có lượt gọi upstream nào.
- UI có nhãn riêng "Model chưa có giá".

### 3. Câu từ chối không nói ra tên đã tra

`PlaceHold` trả `"model has no configured price"` — không có tên. Tên client gửi và
tên dùng để tra có thể khác nhau (hoa/thường, khoảng trắng, namespace nhà bán lại),
nên admin không biết phải thêm giá dưới tên nào. Giờ câu lỗi mang tên **đã chuẩn
hoá**, đúng tên mà bảng giá tra theo.

### 4. Không có manifest liên kết commit → artifact → runtime

Khi audit hỏi "binary đang chạy sinh từ commit nào", cách duy nhất để trả lời là so
checksum, so mtime, `grep` chuỗi trong file — ba phép đều là **suy luận**. Đo được
một binary runtime mang mốc 14:02 trong khi lần deploy ghi nhận là 11:12.

`scripts/build-plugin` giờ ghi manifest cạnh artifact: commit, số file dirty,
sha256 của chính diff chưa commit, lệnh build, phiên bản Go, sha256 artifact,
Build ID, ABI và schema version. Build từ working tree bẩn được cảnh báo rõ, vì
artifact đó **không tái tạo được từ commit đó một mình**.

## Một identity, mọi nhà cung cấp

`CanonicalModelName` chỉ hạ chữ và cắt khoảng trắng — **giữ nguyên** namespace và
hậu tố tầng phục vụ. `lookupNames` mới là chỗ rút gọn, theo đúng hai bước:

1. cắt từng tiền tố `/`: `deepinfra/google/gemini-3.5-flash` → `google/gemini-3.5-flash` → `gemini-3.5-flash`
2. cắt hậu tố tầng mà bảng giá nhà cung cấp không niêm yết

Tầng phục vụ **có giá riêng** được `builtinTierPatterns` bắt bằng tên chính xác ở
bậc 2, TRƯỚC khi tới bước cắt hậu tố — nên `-high`, `-max`, `-fast` không bị hạ về
giá của tên gốc (thu thiếu 2-6 lần).

Không có nhánh riêng cho nhà cung cấp nào. Test `cross_provider_test.go` phủ
Codex/OpenAI, Anthropic, Google, OpenRouter và một provider tự đặt, tất cả đi qua
cùng một đường.

## Cái KHÔNG làm, và vì sao

**Không truy thu / truy hoàn 26 hàng cũ.** Chúng vẫn mang `quota_exhausted` trong
DB. Đây là lựa chọn đã chốt: *"chỉ cần fix lỗi để không lặp lại chứ không cần xử lý
các req đã lỗi rồi."*

**Không thêm vòng dọn nào.** Mọi thứ trên đây xảy ra trong chính lượt gọi hoặc
trong lần sync 24 giờ đã có.

**Không hardcode `gpt-6-astra`.** Nó được xử lý vì pipeline chung đã đúng, không vì
có nhánh nào biết tên nó.

## Bảo chứng

Phép chứng minh bằng đột biến (`/tmp/redproof-pricing.py`): 6 đột biến, mỗi cái tắt
một vế vừa sửa. Vòng đầu **5 đỏ / 1 xanh oan** — đột biến "tên model sai làm rơi cả
nguồn" không có test nào bám, nên con thêm `TestBadModelNameRejectsOnlyThatRow`; sau
đó nó đỏ. Đó là lý do phép này tồn tại: một nhánh không ai đo là một nhánh người sau
sẽ đổi ngược lại.

---

# Thu hai lần: gốc và cách đóng

Ghi ngày 2026-09-06, sau khi đo trên hệ thật.

## Gốc

Một request có **hai** đường tính tiền, và chúng không biết nhau:

```
usage.handle     → billing.Charge         ← số của HOST
request.complete → chargeRecoveredRow     ← số plugin TỰ ĐẾM
```

Đường 2 tồn tại vì có nhà cung cấp không bao giờ gửi token, nên mọi request qua nó
miễn phí. Vế chặn của nó là *"host thu chưa? Chưa thì tôi thu."*

Thứ tự CPA gọi **ngược nhau** giữa hai đường của host:

| Đường | Thứ tự |
|---|---|
| stream (`handlers_stream.go:152`) | `complete` trước → publish usage sau |
| không-stream (`handlers_execution.go:214`) | publish usage trước → `complete` sau |

`usage.Publish` lại là hàng đợi bất đồng bộ, nên thứ tự trong mã chỉ là thứ tự *xếp
hàng*. Đo được usage của host về **muộn hơn `complete` tới 32 giây**.

Khoá `charge_claims` chỉ chặn đường ước lượng **tự thu hai lần**; nó không chặn hai
đường KHÁC NHAU cùng thu, vì host cố tình không đi qua khoá (một request retry có
nhiều lượt gọi, mỗi lượt phải thu thật).

## Cách đóng

`billing.ReverseEstimatedCharge`, gọi từ `usage.handle` **sau `Charge`, trước
`AttachUsage`**. Vị trí là bắt buộc: trước `Charge` thì hàng của host chưa tồn tại;
sau `AttachUsage` thì câu đó đã cộng dồn `cost = cost + excluded.cost` nên hàng log
giữ vĩnh viễn tổng hai lần.

- Hoàn về gói theo **`charged_units`**, không theo `cost`.
- Đường ví: hoàn micro-credit + dòng sổ `reverse-estimate:<rid>`.
- Đặt `billed`, `cost`, `charged_units` của hàng `estimate:` về 0.
- Trừ lại `request_logs.cost` và `quota_charged`.
- Tất cả trong **một** `db.Tx`.

Chỉ hoàn khi host mang **token thật**. Một usage record 0-token không phải số đo, và
chính những request đó là lý do đường ước lượng tồn tại — hoàn theo nó là xoá đúng
khoản thu duy nhất đúng.

## Lỗi phụ tìm ra khi làm: `charged_units` đếm đôi

Cột này (v31) từng được tính bằng `settledUnits + tổng(out.Charged)`. Sai: mỗi lần
`settle` đẩy một entry vào `Charged` thì **cũng cộng luôn vào `Applied`** — hai số là
cùng một lần trừ.

Đo: gói `dimension='request'` phải trừ 1 đơn vị/request, nhưng 456 request ghi 2 và
16 request ghi 4. `used_amount` của gói **không** tăng theo con số đó — nên đây là
cột nói sai, không phải tiền bị lấy hai lần. Nguy hiểm vì cột này chính là căn cứ để
hoàn ngược: để nguyên thì vế hoàn trả lại gấp đôi số đã trừ.

## Ba lần test tự nói dối, và cách phát hiện

Phép chứng minh bằng đột biến bắt được cả ba:

1. **Test `charged_units` đầu tiên xanh cả khi phá lại** — cảnh của nó không có
   `out.Charged` khác rỗng. Viết lại theo cảnh chi tiêu vượt hold thì nó đỏ đúng chỗ.
2. **Test "hoàn theo đơn vị" xanh oan** — dùng gói `credit`, nơi `cost` và `units`
   tình cờ bằng nhau. Chuyển sang gói `request` mới phân biệt được.
3. **Vẫn xanh oan lần hai** — `refundSQL` dùng `MAX(used_amount - ?, 0)`, nên với gói
   mới dùng 1 đơn vị thì hoàn 1 hay hoàn 5.000 đều ra 0. Phải nâng nền lên 20 request
   thật để sàn không che sai số.

Và một chú thích của chính tài liệu này từng nói sai: bản đầu ghi tính idempotent do
điều kiện `billed = 1`. Đột biến cho thấy bỏ `billed = 1` ở **cả hai** câu SQL thì
test vẫn xanh; vế thật sự gánh việc là **đặt `cost`/`charged_units` về 0**, vì lần
hoàn sau đọc 0 và hoàn 0. Đã sửa chú thích theo đúng cái đo được — một chú thích sai
dẫn người sau đi bảo vệ vế không cần bảo vệ, rồi bỏ vế thật.

## Còn chưa giải thích

Trên cửa sổ đo từ mốc backup: gói mất **245** đơn vị trong khi có **241** request đã
thu. 4 đơn vị lệch chưa có căn cứ để kết luận — có thể là request đa-lượt, có thể là
hàng thu hai lần thật sự lấy quota. Muốn biết chắc phải chốt một mốc rồi theo dõi một
cửa sổ sạch. Không đoán.
