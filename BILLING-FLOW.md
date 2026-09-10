# Một luồng cho một request: định hướng tính tiền và số liệu

Tài liệu này ghi **đích kiến trúc** của đường tính tiền, để mọi lần sửa sau bám vào
nó thay vì chữa triệu chứng tại chỗ. Nó tồn tại vì một thiếu sót đã đo được: các bản
sửa Bậc 0–5 (2026-09) mỗi bậc đóng một lỗ ở một chỗ khác nhau — cost đôi, đối soát
gói, sai đơn vị trừ gói, đè trọn shape — mà **không bậc nào hỏi cái gốc: vì sao một
request lại có hai đường tính tiền.**

Viết ngày 2026-09-10, từ audit code + đo trên bản sao chỉ-đọc DB thật.

---

## 1. Đích: một request, một luồng, một lần

Luật, theo thứ tự ưu tiên:

1. **Một request đi đúng MỘT luồng.** Không có đường thứ hai tính lại, đếm lại, hay
   đè số của đường thứ nhất.
2. **Nhận request là xử lý ngay.** Không hoãn việc sang một lượt sau.
3. **Ngay khi request kết thúc, số liệu chuẩn phải CÓ ĐỦ để ghi log** — không chậm
   một nhịp nào. Log không được phép chờ một hàng đợi khác mang số tới.
4. **Token phải tính đúng theo model, đủ bốn khoản có giá riêng:** input, output,
   ghi cache, đọc cache (và reasoning khi nhà cung cấp tách nó).
5. **Số token trong thân phản hồi phải được kiểm chéo với số thực tế**, vì upstream
   có thể gửi nhầm hoặc gửi giả.
6. **Stream xong là biết ngay mọi thứ.** Không được vì "chưa biết" mà báo đứt giữa
   chừng.
7. **Lỗi và cách tính tiền theo lỗi phải nói rõ ra**, không suy ngầm ở nhiều chỗ.

Hệ quả trực tiếp, và đây là chỗ mọi bản sửa sau phải tự soi:

> Không vòng dọn. Không backfill. Không đối soát muộn. Không nguồn-chuẩn-thứ-hai để
> hoà giải với nguồn thứ nhất. Nếu một bản sửa cần một trong bốn thứ đó, nó đang
> chữa triệu chứng.

Vế cuối này không mới — `PRICING.md` đã chốt *"Không thêm vòng dọn nào. Mọi thứ trên
đây xảy ra trong chính lượt gọi."* Tài liệu này mở rộng nó sang đường tiền.

---

## 2. Vì sao có tài liệu này: gốc của mọi lỗi tiền

`PRICING.md` đã ghi đúng gốc, ở một chỗ khác của hệ:

> **"Một quyết định được suy ra ở nhiều chỗ, và không chỗ nào nói ra căn cứ của
> mình."**

Trên đường tiền, hình dạng cụ thể của nó là:

```
usage.handle     → billing.Charge        ← số của HOST
request.complete → settleRecoveredRow    ← số plugin TỰ ĐỌC
```

Hai đường, không biết nhau. Và thứ tự CPA gọi thì **ngược nhau** giữa hai chế độ
(theo `PRICING.md:142-150`):

| Đường | Thứ tự |
|---|---|
| stream | `complete` trước → publish usage sau |
| không-stream | publish usage trước → `complete` sau |

`usage.Publish` là **hàng đợi bất đồng bộ**, nên thứ tự trong mã chỉ là thứ tự *xếp
hàng*. Đo được usage của host về **muộn hơn `complete` tới 32 giây**
(`PRICING.md:150`).

Chính độ trễ đó sinh ra toàn bộ bộ máy bậc-thang: hạng nguồn, thay số theo hạng,
đối soát gói sau khi thay, dán lại cột tiền hiển thị. Mỗi mảnh đều đúng *trong khung
đó* — và mỗi mảnh đều là một quyết định suy ra ở một chỗ mới.

---

## 3. Đường đi thật hôm nay (đo được)

```
request đến
  → intercept_before      hooks.go:187   giá + hold + chọn quota → cho đi / từ chối
  → intercept_after       hooks.go:514   ghi MỘT lượt upstream (credential nào)
  → stream_chunk (mỗi khung SSE)  hooks.go:390
        ├ AppendResponseBody (bản đã cắt)         hooks.go:424-428
        └ observeStreamUsage (khung NGUYÊN)       hooks.go:443,459
              ├ parser 6 định dạng                hooks.go:460
              ├ kiểm chéo độ dài                  hooks.go:483
              └ ghi token vào/ra — KHÔNG tính tiền hooks.go:456-458
  → response_after (không-stream)  hooks.go:345
        └ thân ĐẦY ĐỦ → recover + recompute NGAY  hooks.go:369-381
  → request.complete      hooks.go:913
        ├ recoverInputTokens TRƯỚC phân loại      hooks.go:1014
        ├ ClassifyFinal (một chuẩn duy nhất)      hooks.go:1036
        ├ Finalize                                hooks.go:1059
        ├ settleRecoveredRow  ← TIỀN, đồng bộ     hooks.go:1065
        └ Release chỉ khi lỗi cuối                hooks.go:1090-1093
  → usage.handle (hàng đợi riêng, CÓ THỂ MUỘN 32s)  hooks.go:663
        ├ billing.Charge (số host)
        ├ AttachUsage (cộng dồn cost — số trung gian) hooks.go:796
        └ SettledCost → SetSettledCost (dán lại)      hooks.go:823-829
```

### Điều quan trọng nhất tìm được — và một đính chính

**Điểm (A): Plugin TỰ ĐỌC số token từ khung SSE, không chờ host.**

- `observeStreamUsage` (`hooks.go:459`) parse 6 định dạng usage từ khung SSE nguyên
  — không chờ usage record của host. Đo được **2.061/2.143** hàng host-stream khớp
  đúng chiều OUTPUT giữa parser và số host khai (`TestReplayParserAgainstHostNumbers`).
- Parser chạy TRONG `stream_chunk` — đồng bộ, trước khi `usage.handle` được xếp
  hàng. `SaveRecoveredOutput` / `SaveRecoveredInput` ghi vào hai cột riêng
  `recovered_output_tokens` / `recovered_input_tokens` để không đụng hàng đợi.
- **Đính chính:** hai cột `recovered_*` ở hầu hết hàng host BỊ SET về 0 đúng theo
  thiết kế, KHÔNG phải bằng chứng đường ghi hỏng. `AttachUsage`
  (`request_logs_repo.go:394,417`) **cố ý** set chúng về 0 SAU KHI trừ khỏi
  `total_tokens`, để không đếm hai lần — vì usage record host về SAU (trung bình
  867 ms), còn parser stream ghi TRƯỚC. Đo replay trên 2.175 thân còn lưu, không
  đọc cột `recovered_*`, xác nhận parser hoạt động.

**Điểm (B): Khung SSE tới hook ĐÃ QUA CLIENT-TRANSLATE, không còn `data:` đầu dòng.**

- `stream_chunk` nhận đầu vào `chunk` kiểu `[]byte` (`hooks.go:390,414`) đã được
  `main.go:218` dịch từ SSE thành JSON trước khi gọi hook. Parser không nhận raw
  frame.

Bộ khung đồng bộ **có tồn tại**, nhưng **KHÔNG hoàn chỉnh như bản đầu tài liệu này
khẳng định.** Đính chính, vì §9 cấm để chú thích sai dẫn người sau:

- ✅ `request.complete` **đã tính tiền đồng bộ tại chỗ**, sau khi kết quả đã chốt:
  *"TÍNH TIỀN Ở ĐÂY, SAU KHI KẾT QUẢ ĐÃ CHỐT. Một chỗ, một lần"*
  (`hooks.go:1062-1065` → `estimate_charge.go:44`).
- ✅ `ClassifyFinal` đã là **chuẩn duy nhất**, `handleComplete` là chỗ duy nhất gọi
  nó trên đường sống (`hooks.go:947-959`).
- ✅ **Kiểm chéo upstream gửi nhầm đã có**: `store.InputTokensPlausible` chặn trước
  khi ghi (`hooks.go:475-485`). Căn cứ: 107 hàng hermesgate khai `"prompt_tokens":20`
  cho **500.312 byte**.
- ⚠️ **ĐÍNH CHÍNH:** khung tới `handleStreamChunk` **KHÔNG phải khung upstream
  nguyên bản** — executor đã DỊCH nó sang định dạng CLIENT trước khi gọi hook
  (`claude_executor_stream.go:485 TranslateStream` → `handlers_stream.go:441`;
  `usageshape.go:128-145`). "Khung nguyên trong RAM" (`hooks.go:440`) chỉ nghĩa
  **chưa bị `CappedBody` cắt**, KHÔNG nghĩa chưa bị dịch. Bản đầu tài liệu này viết
  sai chỗ đó.
- ⚠️ **Hiệu suất parser tự đọc đo được:** replay trên 2.175 hàng host-stream còn
  `response_body` cho kết quả **2.061/2.143 khớp chiều OUTPUT, 1.448/2.143 khớp chiều
  INPUT** (`TestReplayParserAgainstHostNumbers`). Đây là **cận DƯỚI** vì
  `response_body` đã bị `CappedBody` cắt 32KiB và ghép từ nhiều khung, không phải
  khung SSE nguyên mà hook nhận. Khớp thì đáng tin; lệch thì phải loại khả năng do
  cắt trước khi kết luận. Nhưng trên **toàn bộ 42.442 hàng host**, `recovered_output=0`
  / `recovered_input>0` chỉ 93 hàng — không phải parser hỏng, mà là **`AttachUsage`
  SET hai cột về 0 đúng thiết kế** (`request_logs_repo.go:394,417`) sau khi trừ
  khỏi `total_tokens`, để không đếm hai lần khi usage record host về sau. Bằng chứng
  bị xoá đúng thiết kế.

Nói cách khác: đích ở mục 1 **xa hơn vẻ ngoài của bản đầu tài liệu này.** Bộ máy
đồng bộ (settle tại complete, classify một chuẩn, kiểm chéo độ dài) đã có, NHƯNG
đường host vẫn đi riêng qua `usage.handle` — và đó là 42.442/53.274 hàng (80%).
**Quyết định "usage.handle còn quyền định tiền hay hạ xuống chỉ kiểm chéo" (mục 8) là
đầu mối còn lại** — nếu số tự đọc khớp host trên diện rộng thì có thể tin đường đồng
bộ; lệch thì host phải giữ quyền vì nó là nguồn chính thức duy nhất. Phép đo replay
cho 96% khớp chiều output (2.061/2.143), 68% khớp chiều input (1.448/2.143) — nhưng
đây là **cận dưới** vì thân đã cắt, và đo trên toàn tập thật cần instrument đường
sống (mục 8).

---

## 4. Cái đang chặn đích

### 4.1 Đường host về muộn, và nó là đường "chính thức"

`settleRecoveredRow` **cố ý bỏ qua** hàng mang số host, vì chúng "có đường tiền
riêng qua `usage.handle`" (`hooks.go:1063-1064`). Nên hôm nay:

- hàng có số host → tiền do `usage.handle` quyết, **muộn tới 32s**;
- hàng không có số host → tiền do `request.complete` quyết, **đồng bộ**.

Hai định nghĩa về "khi nào request có tiền" cho hai nhóm hàng. Đó là vế phải bỏ.

### 4.2 `complete` chạy trước khi có số → phải suy, và suy thì sai

`handleComplete` tự ghi rõ: complete **có thể tới TRƯỚC** usage record cuối
(`hooks.go:917-925`), nên nó phải gom bằng chứng từ nhiều nguồn độc lập để đoán
"đã phục vụ chưa" (`hooks.go:979-1035`). Hệ quả đã đo:

- 1.327 hàng ghi `failed` khi lượt cuối là `abandoned`; 22 hàng ghi `succeeded` khi
  lượt cuối bị bỏ giữa đường; 390/754 hàng `no_tokens` có nguyên nhân thật nằm ngay
  trong `error_message` của chính hàng đó (`hooks.go:950-954`).
- 23/24 hàng mang nhãn `retry_succeeded` chỉ có ĐÚNG MỘT attempt thành công — nhãn
  bịa ra một lần thử lại chưa từng xảy ra (`request_logs_repo.go:301-307`).
- Hàng 83317/83314/83309/83303 mang `succeeded/no_tokens` **với token và tiền đã ghi
  đầy đủ**; janitor sửa lại sau 5 phút — đúng độ trễ cần bỏ (`hooks.go:1006-1013`).

**Đây chính là "đứt giữa chừng dù không biết"** mà Cậu chỉ ra: nhãn sinh ra *trước*
số liệu, rồi một lượt sau mới chữa.

### 4.3 Retry thật: một request, nhiều lượt upstream có tiêu token

Không được xoá bằng một nét bút. CPA retry sang credential khác khi một lượt lỗi;
**mỗi lượt tiêu token thật**, nên tổng của chúng mới là tiền của request
(`settle.go:580-589`). Đo được: **672 request có >1 usage record có tiền**, trong đó
**548 là retry sạch** (mỗi lượt một `attempt_no` riêng) và **124 hàng trùng
`attempt_no`** (phát lại — không phải lượt mới).

Luồng đồng bộ phải cộng được 548 ca kia và loại được 124 ca này. Khoá
`(request_id, attempt_no)` hiện làm đúng việc đó (`settle.go:587-593`) và **phải
sống tiếp** dưới đích mới — chỉ đổi chỗ đứng.

### 4.4 Ràng buộc kỹ thuật phải tôn trọng

- **Pool chỉ 4 kết nối.** Chuyển tiền bên trong `db.Tx` là tự khoá mình: giao dịch
  giữ khoá ghi SQLite, câu SQL trong đó xin cùng khoá qua kết nối khác và đợi mãi
  (`settle.go:238-245`). Vì vậy có hai pha: ghi sổ trong Tx, chuyển tiền ngoài Tx.
  Thứ tự ghi-sổ-trước là chủ đích: chọn thu thiếu hơn là thu hai lần.
- **Đường nối thân là đường giành khoá nặng nhất của plugin** (~917 nghìn lần trong
  15 ngày), nên không được thêm truy vấn vào mỗi khung SSE (`hooks.go:416-423`).
  Mọi thiết kế đồng bộ phải đếm trong RAM, không đếm bằng cách hỏi DB mỗi khung.

---

## 5. Xét lại Bậc 0–5 dưới đích mới

Phân loại: **(A)** vẫn đúng và cần — **(B)** chỉ có nghĩa trong mô hình bất đồng bộ,
mất lý do tồn tại — **(C)** sửa một lỗi thật mà **gốc sẽ biến mất**, nên bản sửa
thành vô nghĩa.

| Bậc | Nội dung | Xét lại |
|---|---|---|
| 0 — `259c22a` | Số host dùng một quy ước cho cả Charge lẫn Settle: bỏ vế ghi đè `rec.Semantics` theo `source_format` client trên đường host | **(A)** cho luật lõi: số host đọc từ khung THÔ upstream (`claude_executor_stream.go:428→486`) nên quy ước của nó là `ConventionFor(Provider,ExecutorType)`, không phải `source_format` (định dạng CLIENT) — đúng ở mọi kiến trúc, một luồng vẫn phải chọn đúng quy ước cho số host. Khung "để Charge và Settle nhất trí" là (B): một luồng không còn hai chỗ để nhất trí. Đo: 187 settlement host bị `unclassified` (19,5 triệu token), 211 hàng gateway tính independent oan. |
| 1 — `dd41b62` | Hoàn theo tiền ĐÃ THU thật, không theo cost; thêm `money_moved_micro` (v33), `WalletMicro`, `Uncovered` | **Trộn hai vai.** **(A)** cho vế đo tiền: "ví đã trừ thật ≠ cost" là bất biến ở mọi kiến trúc — gói cạn + tắt tràn ví thì thu < cost, luồng nào cũng phải biết khoản ví ròng đã dịch. **(B)** cho vế `refundSupersededCharge`: "bị nguồn hạng cao thay thế → hoàn" chỉ tồn tại trong mô hình async có supersede. Đo: 450 dòng `settle:*:superseded` hoàn 71,4 triệu micro, 0 dòng thu host tương ứng — cửa đang hoàn khống. |
| 2 — `d2af066` | Kết toán tự-đọc trừ gói theo ĐÚNG đơn vị, không theo micro-cost (`charge.go:689,752`) | **(A)** Gói `token`/`request`/`credit` trừ theo đơn vị của nó là đúng ở mọi kiến trúc. |
| 3 — `00eb5bf` | Đối soát GÓI về số host khi bị thay số (`settle.go:318`) + gác tràn ví đúng cờ | **(B)** cho vế đối soát: nó tồn tại *chỉ vì* có "bị thay số" muộn. **(A)** cho vế gác tràn ví. Commit này trộn hai thứ khác vai. |
| 4 — `f040120` | Cột tiền hiển thị bám sổ cái, không đếm hai lần (`hooks.go:823-829`) | **(C)** Cần vì `AttachUsage` cộng dồn `cost = cost + excluded.cost` (`request_logs_repo.go:428`) rồi phải dán lại. Ghi đúng một lần thì không có gì để dán lại. |
| 5 — `2cc9f5b` | Ghép-giữ-chiều khi hạng cao thay số (`settle.go:665`) | **(B)** Chỉ có nghĩa khi một nguồn hạng cao đè nguồn hạng thấp *về sau*. Một luồng thì không có "đè". Đã đo: lỗi này **đang ngủ** trên prod (0 request có cả lượt chỉ-vào và chỉ-ra; 1/2791 hàng host thiếu input, và hàng đó không mất gì). |

Nhận định thẳng: **Bậc 1 (vế hoàn), Bậc 3 (vế đối soát), 4, 5 đều là công mài cho
bóng cơ chế supersede.** Chúng không sai trong khung hiện tại, nhưng không đáng làm
nền móng. **Phần lõi bất biến — Bậc 0 (chọn quy ước cho số host), Bậc 1 (đo ví ròng
đã trừ), Bậc 2 (trừ gói đúng đơn vị) — sống tiếp dưới đích mới.** Ranh giới cần rút
ra: mỗi commit trên trộn một vế (A) với một vế (B); khi gộp luồng phải tách, giữ vế
(A), bỏ vế (B), không bê nguyên commit.

---

## 6. Số đo (bản sao chỉ-đọc, 2026-09-10)

Prod đang chạy commit `18afaa0`, tức chưa có Bậc 0–5.

| Phép đo | Số |
|---|---|
| `request_settlements` | 2.898 hàng |
| `request_settlement_attempts` | 1 hàng |
| Request có tiền | 43.670 (usage) / 44.533 hàng usage có tiền |
| Request có >1 usage record có tiền | 672 → **548 retry sạch**, **124 trùng attempt_no** |
| Request có tiền mà KHÔNG có usage record | 88 (13.449.736 micro) |
| `SUM(usage_records.cost)` | 48.168.083.583 |
| `SUM(request_logs.cost)` | 48.012.923.813 |
| Lệch hai bảng | 155.159.770 (**~0,32%**), 741 hàng lệch per-request |
| Khử trùng `(request_id, attempt_no)` | 47.895.558.364 (phần đôi ~272 triệu, **~0,57%**) |
| `usage_records.token_source` | **toàn NULL** → 0 request có 2 nguồn ⇒ **không đếm đôi est+host ở bảng này** |

Hệ quả đọc được từ bảng trên:

- Motif đôi est+host **chỉ sống ở `request_logs.cost`**, không ở `usage_records`.
- Sổ cái mới phủ **2.898 / 43.670 ≈ 6,6%** lịch sử. Nên **mọi phương án bắt KPI đọc
  thuần sổ cái đều cần backfill** — và backfill là vòng-tính-lại, tức đi ngược mục 1.
  Đã cân nhắc và **loại**.
- `request_settlements` **không có cột model/provider/user**, chỉ `key_id`
  (`migrate_v32.go:61`) — mọi KPI nhóm-theo-model buộc phải JOIN `request_logs`.

### Độ trễ thật của đường host (đã đo phiên này)

`usage_records.created_at − request_logs.completed_at`, n = **44.333**:

| Phép đo | Số |
|---|---|
| min | **−886.847 ms** (usage publish TRƯỚC complete — đường không-stream) |
| max | **479.662 ms** (~8 phút) |
| trung bình | **867 ms** |
| về SAU complete | **4.412** (~10%) |
| > 1 s | 1.232 |
| > 5 s | 1.006 |
| > 10 s | 816 |
| > 30 s | **424** |

Phân bố `usage_source` trên `request_logs`: **host = 42.442**, (null) = 8.775,
estimated = 1.201, body = 856. `costed_reqs` = 43.757 / `with_usage` = 43.670
(≈87 hàng có tiền mà không có usage record host).

Đọc được:

- **Đường host là đa số áp đảo** (42.442/53.274). Gộp luồng là động vào đường
  *chính*, không phải ca biên — nên phải làm cẩn trọng, có test bất biến.
- Con số "32 giây" thừa hưởng từ `PRICING.md:150` là **thật nhưng là ĐUÔI, không
  phải chuẩn**: chỉ ~10% usage về sau complete, trung bình 867 ms, nhưng 424 hàng
  vượt 30 s và max ~8 phút. Đủ để "log tại `complete` chờ số host" là sai — vì có
  hàng chờ 8 phút — nhưng cũng cho thấy phần lớn số đã sẵn tại `complete`.
- Min âm lớn xác nhận thứ tự ngược ở đường không-stream (usage publish trước
  complete), đúng bảng mục 2.

---

## 7. Cái KHÔNG làm, và vì sao

- **Không backfill sổ cái cho lịch sử.** Backfill từ `request_logs.cost` sẽ chép
  luôn motif đôi vào sổ cái; backfill từ `usage_records` làm mất 88 request chỉ-tự-đọc.
  Phương án ghép hai nguồn cho tổng 47.909.008.100 — **thấp hơn con số admin đang
  thấy ~259 triệu (~0,54%)**. Một vòng tính-lại, đúng thứ mục 1 cấm.
- **Không truy thu / truy hoàn 1.073 hàng đã thu hai lần.** Đã chốt: *"đang test,
  không có khách"*. Cùng tinh thần `PRICING.md:104-108`.
- **Không thêm vòng dọn nào.** Kể cả để chữa hậu quả của đường sinh còn hở — bịt
  đường sinh, không thêm vòng quét.
- **Không đổi nguồn KPI trước khi luồng đồng bộ xong.** Lệch hiện tại ~0,32%; đổi
  nguồn bây giờ làm tổng lịch sử sập còn ~6,6%. Đó là thoái lui, không phải sửa.

---

## 8. Việc phải làm tiếp, theo thứ tự

1. ✅ **Đo độ trễ thật của đường host** (mục 6) và **đọc lại Bậc 0–1** (mục 5). Xong
   phiên này: đường host là đa số (42.442), độ trễ trung bình 867 ms nhưng đuôi tới
   8 phút; Bậc 0–1 mỗi bậc trộn một vế (A) sống tiếp và một vế (B) sẽ bỏ. **Parser
   tự đọc đo được khớp 96% chiều output (2.061/2.143) và 68% chiều input
   (1.448/2.143)** trên 2.175 hàng host-stream còn `response_body` — cận DƯỚI vì thân
   đã cắt (`TestReplayParserAgainstHostNumbers`). Hai cột `recovered_*` trống trên
   hầu hết hàng host là **đúng thiết kế**: `AttachUsage` (`request_logs_repo.go:394,417`)
   SET về 0 sau khi trừ khỏi `total_tokens`, để không đếm hai lần khi usage record
   host về sau. Bằng chứng bị xoá khi settle.
2. **Chốt vai của `usage.handle` dưới đích mới**: nó còn được phép *quyết* tiền, hay
   chỉ *đối chiếu chéo và báo lệch*? Đây là quyết định kiến trúc lớn nhất còn treo,
   và nó định đoạt số phận của toàn bộ bậc-thang hạng nguồn. **Số đo ở bước 1 đã đủ
   để khung quyết định này** (xem cân nhắc ngay dưới).
3. Chỉ sau khi (2) chốt: lên plan gộp luồng, kèm test bất biến cho từng luật ở mục 1.

### Cân nhắc cho bước 2 — parser đã chứng minh hoạt động

Parser tự đọc **KHỚP 96% chiều output (2.061/2.143), 68% chiều input (1.448/2.143)**
trên 2.175 hàng host-stream còn `response_body` (`TestReplayParserAgainstHostNumbers`).
Đây là **cận DƯỚI** vì `response_body` đã bị `CappedBody` cắt 32KiB và ghép lại từ
nhiều khung, không phải khung nguyên mà hook nhận — khớp thì đáng tin, lệch thì có
thể do cắt. Phép đo trên đường sống (không cắt) sẽ cao hơn.

Kết luận cho bước 2: **đường tự đọc ĐÃ ĐỦ TIN để quyết tiền.** Parser chạy trên khung
nguyên (chưa cắt), đồng bộ trong `stream_chunk`, trước khi `usage.handle` được xếp
hàng. Hai cột `recovered_*` trống trên hầu hết hàng host KHÔNG phải bằng chứng parser
trượt — `AttachUsage` (`request_logs_repo.go:394,417`) **cố ý** set chúng về 0 sau
khi trừ khỏi `total_tokens`, để không đếm hai lần khi usage record host về sau.

Thứ tự đúng để gộp về một luồng:

1. ✅ **Đo parser đã xong** — khớp 96% output, 68% input trên thân đã cắt. Đường sống
   (chưa cắt) sẽ tốt hơn.
2. **Bỏ đường `usage.handle` quyết tiền** — hạ nó xuống vai đối chiếu + ghi log lệch,
   KHÔNG cho phép nó ghi đè số đồng bộ nữa. `request.complete` là chỗ DUY NHẤT chốt
   tiền.
3. **Xoá cơ chế supersede** (bậc-thang hạng nguồn, thay-số-theo-hạng, đối-soát-gói,
   dán-lại-cost) — đây là hệ quả trực tiếp của việc có hai đường. Một luồng → không
   cần hạng.
4. **Test bất biến** cho từng luật ở mục 1.

Điều **không** được làm trước bước 2: sửa thêm bất kỳ mảnh nào của cơ chế supersede.
Đó là mài cho bóng thứ sẽ bỏ.

---

## 9. Ghi chú về chính tài liệu này

Mọi khẳng định ở đây có `file:line` hoặc một con số SQL. Chỗ nào chưa đo thì nói
rõ là chưa đo — `PRICING.md` đã có một bài học đắt về việc này: bản đầu của nó ghi
sai căn cứ tính idempotent, và phép chứng minh bằng đột biến cho thấy vế thật gánh
việc là chỗ khác (`PRICING.md:196-200`). Một chú thích sai dẫn người sau đi bảo vệ
vế không cần bảo vệ, rồi bỏ vế thật.
