# Từ vựng chữ hiển thị

Một khái niệm — một tên. Đây là bản chốt cho **chữ người dùng đọc** trên
`internal/web/admin.html`, `internal/portal/portal.html` và `internal/webshared/shared.js`:
`page-desc`, `section-desc`, `note`, `tbl-empty`, `title=`, và bộ
`ERROR_CODES` (`label` / `short` / `why`).

Cổng `scripts/webcheck/glossary.js` bắt đỏ khi một tên đã bỏ quay lại chữ
hiển thị, hoặc khi một câu vượt trần độ dài.

Tài liệu này KHÔNG áp cho tên biến, khoá JSON, cột SQL hay comment nguồn.
Ở đó `provider`, `upstream_account`, `attempt`, `usage` là tên thật của thứ
đang được nói tới và phải giữ nguyên.

## Phạm vi đã áp

Trang admin 34 chỗ, trang người dùng 8 chỗ, cộng 3 câu rút xuống dưới trần và
một chú giải được tách ra đặt đúng chỗ của nó (dòng "phiên này" trước đây được
giải thích trong chú giải của cột bên trên).

## Vì sao cần bản này

Đo trên 719 câu hiển thị có dấu tiếng Việt (2026-09-05): 232 câu (32%) có
lẫn tiếng Anh. Phần lớn là từ mượn hợp lệ. Nhưng có 6 khái niệm hiện ra
dưới **nhiều tên cùng lúc trên cùng một trang**:

```
nhà cung cấp=33 | upstream=17 | provider=5 | NCC=2
thử lại=12      | retry=3
lượt gọi=11     | attempt=2
nghỉ=3          | cooldown=2 | nguội=2
audit=6         | ghi log=2
allowlist=2     | danh sách cho phép=2
```

Bằng chứng rõ nhất nằm trong một mục duy nhất của `ERROR_CODES`:
`upstream_failing` có `label: 'Upstream đang lỗi'` nhưng
`why: 'Nhà cung cấp đang lỗi và yêu cầu thử lại.'` — cùng một chủ thể,
hai cái tên, cách nhau 40 ký tự.

## Hai khái niệm KHÔNG được gộp

`provider` và `upstream_account` là hai cột khác nhau và hai phạm vi hệ số
khác nhau (`MultiplierScopeProvider` vs `MultiplierScopeUpstream` trong
`pricing.EffectiveMultiplier`). Gộp tên của chúng là gây bug tính tiền,
không phải dọn chữ.

| Khái niệm | Cột / phạm vi | Tên hiển thị |
|---|---|---|
| Họ nhà cung cấp (claude, kiro, openai-compatibility…) | `provider`, `MultiplierScopeProvider` | **nhà cung cấp** |
| Một tài khoản cụ thể của CPA | `upstream_account`, `MultiplierScopeUpstream` | **credential** |

## Bảng tên

| Đã bỏ | Dùng | Ghi chú |
|---|---|---|
| `NCC`, `Provider`, `provider` | nhà cung cấp | viết tắt không được dùng trong chữ hiển thị |
| `Upstream`, `upstream` (khi chỉ chủ thể) | nhà cung cấp | xem ngoại lệ dưới |
| `attempt`, `Attempt` | lượt gọi | một `request` gồm nhiều `lượt gọi` |
| `nguội`, `nghỉ` | cooldown | thuật ngữ kỹ thuật giữ tiếng Anh (2026-09-14) |
| `audit` (danh từ) | sổ thao tác | động từ: "ghi vào sổ thao tác" |
| `allowlist` | danh sách cho phép | |
| `Nguồn` (chỉ nhà cung cấp) | nhà cung cấp | chỉ trong `label`/`short` — xem dưới |

### Thuật ngữ giữ tiếng Anh

Người vận hành chốt ngày 2026-09-14: `cooldown`, `rate limit`, `retry`,
`usage`, `stream`, `endpoint`, `OAuth` giữ nguyên tiếng Anh trên mọi màn hình,
vì bản dịch không có từ dùng thật và làm người đọc phải dịch ngược. Cổng không
còn chặn `retry` và `cooldown`; nó chặn `nguội` và `nghỉ` để hai bản dịch cũ
không quay lại.

### `thử lại` và `gọi lại` KHÔNG phải một

Hai việc khác nhau, và cả hai đều đúng ở chỗ của nó:

- **`thử lại`** là lời nhắc **người đọc**: "Nhà cung cấp báo đang bận — thử lại
  sau ít phút." Chủ ngữ là người dùng.
- **`gọi lại`** là **lượt hệ thống tự gọi lại** bằng credential khác:
  "một lượt gọi lại đã phục vụ thành công". Chủ ngữ là plugin.

Trước bản này `retry_succeeded` lẫn cả hai trong một mục — `label` nói "sau thử
lại" (như thể người dùng phải làm gì) trong khi `why` nói đúng rằng hệ thống tự
làm. Đã sửa `label` về "sau khi gọi lại" ở cả hai trang.

Cổng không phân biệt được hai nghĩa này; nó chỉ chặn chữ `retry` tiếng Anh.
Người sửa sau phải tự đọc chủ ngữ.

### `nguồn` là từ hai nghĩa

Đo được 10/10 lần `nguồn` xuất hiện trong `label`/`short` là đang gọi **nhà cung
cấp** bằng tên thứ hai — trang người dùng có `upstream_failing` với
`label: 'Nhà cung cấp đang lỗi'` nhưng `short: 'Nguồn đang lỗi'`. Còn trong
`why` thì `nguồn` nghĩa là **nguồn thông tin**: "không nguồn nào nói được vì
sao". Đó là nghĩa khác và được giữ.

Vì thế cổng chặn `nguồn` theo **chỗ đứng** (`label`, `short`) chứ không theo mặt
chữ. Cổng tĩnh không phân biệt được nghĩa của từ, nhưng phân biệt được vị trí.

### Ngoại lệ duy nhất của `upstream`

Giữ `upstream` khi nó chỉ **hướng đi ra ngoài**, không chỉ chủ thể:
`lượt gọi upstream`. Đó là tên cột đã chốt ở `th_vocab.js` và nó phân biệt
"gọi ra khỏi host" với "bị chặn trong plugin" — nghĩa mà "nhà cung cấp"
không diễn được.

## Từ mượn giữ nguyên

`key`, `token`, `model`, `request`, `credential`, `credit`, `client`,
`host`, `plugin`, `log`, `gateway`, `endpoint`, `stream`, `OAuth`,
`api-key`, `IP`, `HTTP`, `USD`, `CPA`. Đây là từ người vận hành dùng khi nói về
hệ thống; dịch chúng làm chữ khó đọc hơn, không dễ hơn.

## Trần độ dài

| Chỗ | Trần | Lý do |
|---|---|---|
| `title=` | 160 | chú giải nổi; trung vị đang là 47 |
| `ERROR_CODES.why` | 180 | một đoạn giải thích trong bảng chi tiết |
| `page-desc`, `section-desc` | 200 | câu dẫn đầu trang/khối |
| `ERROR_CODES.short` | 15 | nhãn trong ô hẹp của bảng log; trần này do `admin_page_cases.js` chốt trước, không nới |

Trần là trần cho **chữ hiển thị**, không phải trần cho dữ kiện. Chi tiết
dài hơn thì chuyển vào comment nguồn — nơi người vận hành không phải đọc
nhưng người sửa code thì cần.

`short` nói **trạng thái**, không nhắc lại chủ thể: cột đã cho biết đây là
lỗi của lượt gọi nào, nên `Đang lỗi` đủ và `Upstream lỗi` là thừa.
