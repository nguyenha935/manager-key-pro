# Hai bản vá đã bỏ

Giữ làm lịch sử. **KHÔNG áp lại.** Máy chủ đang chạy bản nguyên gốc, và cả hai
việc này plugin tự làm được bằng hook máy chủ đã có.

| Tệp | Từng làm gì | Thay bằng |
|---|---|---|
| `0001-model-visibility-hook.patch` | Thêm hook `model.visible` để lọc danh sách model theo người gọi | `internal/core/danhsachmodel.go`, chạy trên hook `response.intercept_after` |
| `0002-plugin-request-id-to-scheduler.patch` | Đưa mã request tới hook chọn credential | `Engine.NoteSchedulerRefusalByKey`, ghép theo key và model trong bộ nhớ plugin |

Hai PR đã đóng: [#5929](https://github.com/router-for-me/CLIProxyAPI/pull/5929)
và [#5926](https://github.com/router-for-me/CLIProxyAPI/pull/5926).

## Vì sao bỏ, bằng số đo

Cả hai từng được biện hộ bằng những lý lẽ nghe hợp lý mà không ai đo.

**`0001` biện hộ bằng lối `?key=` của cổng gemini.** Hook chặn response của máy
chủ chỉ mang header, còn dạng `?key=` đặt khoá trong chuỗi truy vấn, nên plugin
không nhận ra người gọi trên lối ấy. Đúng về kỹ thuật. Số đo trên một tháng
nhật ký: lối ấy xuất hiện **0 lần**, trong khi `/v1/models` có 6.942 lần,
`?client_version=` có 276 lần, `/v1beta/models` có 10 lần, tất cả bằng header.

Lối ấy còn hở ở lúc GỌI: hook xác thực thấy khoá trên địa chỉ mà `request.Admit`
thì không, nên request được phục vụ không hạn mức và không log. Nay hook xác thực
đọc khoá bằng đúng hàm của cổng nhận (`request.ExtractKey`), nên khoá chỉ nằm trên
địa chỉ bị từ chối 401.

**`0002` biện hộ bằng nhãn cho lần plugin tự chặn.** Nó chạy thật từ
2026-09-15. Số đo tới 2026-09-18: qua **5.014 request**, nó sinh ra **0 hàng**
mang `provider_not_allowed` hay `binding_unavailable`. Và phép ghép theo key và
model trong bộ nhớ plugin làm đúng việc ấy mà không cần vá: `cmd/shadowcheck`
đo đầu cuối trên máy chủ nguyên gốc ra `provider_not_allowed`.

## Bài học đắt nhất

Mặc định "phải vá" là chỗ sai đầu tiên, và nó sinh ra mọi thứ sau đó: hai bản
vá, ba PR, một tháng rebase. Thứ tự đúng là đi hết các hook máy chủ đã có
trước, và mỗi bản vá phải có một số đo nói rằng nó cần.

Điều chặn đường lâu nhất không phải thiếu hook, mà là một lỗi đọc sai tên
trường: máy chủ đặt `Headers` ở hook request và `RequestHeaders` ở hook
response, plugin dùng chung một khuôn nên bản đồ tiêu đề luôn rỗng ở đường
response. Sửa một dòng khai trường là cả phương án không cần vá mở ra.

## Sinh lại nếu một ngày cần đối chiếu

```bash
cd /root/dev/cliproxyapi-src
git checkout v7.3.7
git apply --3way /root/dev/cpa/ban-va-da-bo/0001-model-visibility-hook.patch
```

Chúng viết cho `v7.3.7`. Với bản mới hơn thì phải gộp tay.
