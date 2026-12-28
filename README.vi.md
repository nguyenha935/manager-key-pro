<p align="center"><img src="internal/brand/assets/logo.svg" width="96" alt="Logo Manager Key Pro"></p>

<h1 align="center">Manager Key Pro</h1>

<h3 align="center">Bán API từ chính CLIProxyAPI của bạn</h3>

<p align="center">Khách tự đăng ký, mua gói bằng ví và nhận key ngay.<br>
Bạn đặt hạn mức, đặt giá, và thấy từng lượt gọi tốn bao nhiêu.</p>

<p align="center"><a href="#cài-đặt"><b>Cài trong 3 bước</b></a> · <a href="docs/CAI-DAT.md">Hướng dẫn đầy đủ</a> · <a href="https://github.com/nguyenha935/manager-key-pro/releases">Bản phát hành</a> · <a href="README.md">English</a> · <a href="README.zh-CN.md">简体中文</a></p>

![Tạo gói, mua gói với tư cách khách, rồi mở nhật ký](docs/images/demo.gif)

[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA) đã gom mọi tài khoản nhà cung cấp của bạn về một API. Thứ nó chưa có là khách hàng. Manager Key Pro (MKP) là plugin thêm phần đó: tài khoản, ví, gói bán, key, tính tiền, và một trang web để khách tự lo việc của mình.

| Chưa có MKP | Có MKP |
|---|---|
| Phát từng key qua tin nhắn | Khách mua gói là có key ngay |
| Không biết ai đã dùng gì | Mỗi lượt gọi ghi rõ key, model, tài khoản nguồn, token và số tiền |
| Một người dùng mạnh làm cạn tài khoản của mọi người | Hạn mức mỗi 5 giờ, mỗi tuần hay chu kỳ bất kỳ, và trần cho từng tài khoản |
| Ghi tay ai đã trả tiền | Có ví, đơn hàng và sổ cái xem được từng dòng |
| Giá đoán chừng | Bảng giá công khai tự cập nhật, bạn cộng lãi lên trên |
| Chỉ có model chat | Thêm Embeddings, Rerank, Gemini Live và Decision trên cùng một key |

**Dành cho** người mở API cho khách hoặc bạn bè dùng, trưởng nhóm muốn chia ngân sách cho từng người, và lập trình viên cần key có hạn mức cho ứng dụng của mình.

**Chạy nhẹ.** Một tệp plugin và một tệp dữ liệu SQLite, không cần máy chủ cơ sở dữ liệu hay dịch vụ web riêng. Có bản cho Linux, macOS và Windows, trên amd64 và arm64. Key đang khai trong CPA vẫn chạy như trước.

## Trang riêng cho khách

Khách tự đăng ký, mua gói, nhận key và theo dõi mức dùng mà không cần nhắn bạn.

| | |
|---|---|
| ![Trang tổng quan của khách](docs/images/vi/portal-home.jpg) | ![Cửa hàng gói](docs/images/vi/portal-shop.jpg) |

- **Mua xong là có key.** Trừ ví, tạo key và ghi đơn cùng xong hoặc cùng không.
- **Đăng nhập bằng mật khẩu hoặc Telegram.** Với Telegram, bạn chỉ điền tên bot và token.
- **Ví trả trước hoặc trả sau.** Khách tin cậy được dùng âm tới hạn mức nợ bạn đặt.
- **Thưởng giới thiệu.** Cố định hoặc theo phần trăm nhiều tầng, cộng khi người được mời nạp tiền.
- **Khách tự quản key.** Đổi chuỗi mới khi lộ, giới hạn theo IP, sao chép lại bất cứ lúc nào.
- **Kiểm tra key không cần tài khoản.** Dán key vào là thấy hạn mức còn lại, biểu đồ và nhật ký.

## Gói bán theo cách bạn muốn

Đo bằng tiền, token hoặc số lượt gọi. Đặt lại sau mỗi 5 giờ, mỗi tuần hay bất kỳ bao nhiêu giờ, và ghép nhiều giới hạn trong một gói.

![Một key mang hai gói, mỗi gói nhiều giới hạn](docs/images/vi/key-quota.jpg)

- **Nhiều gói trên một key.** Gói đầu cạn thì gói sau tiếp. Khách mua thêm mà không phải đổi key.
- **Giới hạn riêng từng nhóm model.** Ví dụ 8 triệu token mỗi 5 giờ cho hai model, phần còn lại tính bằng tiền.
- **Điều kiện bán.** Số suất, số lần mua mỗi khách, ngày ngừng bán, gói dùng thử miễn phí.
- **Trần cho tài khoản nguồn của bạn.** Theo từng tài khoản, từng gói, từng key, hoặc một trần chung.
- **Hết gói thì trừ ví.** Bật cho key nào thì key ấy chạy tiếp bằng số dư.

## Tiền nào cũng tra lại được

Token vào, đọc cache, ghi cache và token ra có đơn giá riêng. Mở một lượt gọi là thấy vì sao nó tốn chừng đó.

![Một lượt gọi: ba nguồn token, các lần thử và dòng chốt tiền](docs/images/vi/request.jpg)

- **Ba nguồn số đặt cạnh nhau:** số nhà cung cấp khai, số CPA ghi và số plugin tự đếm. Chỗ nào ước lượng đều ghi rõ.
- **Bảng giá tự cập nhật** từ LiteLLM, models.dev và OpenRouter, có cả bậc giá cho request dài. Bạn đè giá từng model khi cần.
- **Đặt lãi bằng hệ số:** theo nhà cung cấp, theo tài khoản nguồn, hoặc giảm riêng cho một key.
- **Lượt gọi lỗi:** chưa trả gì thì không thu. Đứt giữa chừng thì chỉ thu phần đã trả hoặc đã xử lý.

## Một tên gọi, nhiều model dự phòng

Đặt một tên như `tro-ly`, xếp các model theo thứ tự. Model đầu lỗi hay hết lượt thì khách vẫn được trả lời bằng model kế, không phải đổi gì ở phía họ.

- **Chỉ có tên model.** Nguồn nào phục vụ là việc của CPA, như khi gọi thẳng.
- **Theo thứ tự hoặc chia lượt.** Chia theo tỷ trọng, và combo chứa được combo khác.
- **Thấy ngay model hỏng.** Tab Combo hiện số lượt được, lượt hỏng, cooldown và lỗi gần nhất của từng model.
- **Tiền theo model đã trả lời.** Lần thử hỏng không thu.
- **Nhập từ plugin Model Router** bằng một nút.

## Bốn loại API mà CPA chưa có

Dùng chung key, gói và ví với các lượt chat.

| API | Đường gọi | Dùng với |
|---|---|---|
| Embeddings | `/v1/embeddings` | Thư viện OpenAI; nguồn khuôn OpenAI, Gemini và Voyage, có ảnh và video với model hỗ trợ |
| Rerank | `/v1/rerank`, `/v2/rerank` | Thư viện Cohere, Jina và Voyage, trả đúng khuôn của từng hãng |
| Gemini Live | WebSocket | Thư viện google-genai; tính tiền theo từng lượt hỏi đáp |
| Decision | `/v1/systemone` | SDK TypeSafe, chỉ đổi địa chỉ và key |

Chat vẫn đi qua CPA: khuôn OpenAI Chat, Responses, Claude và Gemini đều được tính tiền.

## Trang quản trị

Mở ngay trong CPA và theo ngôn ngữ đang chọn ở đó: tiếng Việt, Anh, Trung giản thể hoặc phồn thể. Có nền sáng và tối, dùng được trên máy tính lẫn điện thoại.

| | |
|---|---|
| ![Lượng dùng 30 ngày theo model](docs/images/vi/usage.jpg) | ![Danh sách key](docs/images/vi/keys.jpg) |
| ![Tạo gói](docs/images/vi/plan-form.jpg) | ![Nhật ký](docs/images/vi/logs.jpg) |
| ![Hệ số giá](docs/images/vi/multipliers.jpg) | ![Nguồn Rerank](docs/images/vi/rerank.jpg) |
| ![Nền tối](docs/images/vi/dark.jpg) | ![Sổ thao tác](docs/images/vi/audit.jpg) |

## Một lượt gọi đi như thế nào

1. **Key.** Kiểm trạng thái, hạn dùng, IP và model được phép.
2. **Gói.** Lấy gói đầu tiên còn hạn mức, hết gói thì tới ví nếu key cho phép.
3. **Tài khoản nguồn.** Chọn trong số key và gói được dùng, còn dưới trần.
4. **Nhà cung cấp.** CPA gọi và trả lời khách.
5. **Chốt tiền.** Thu một lần và ghi sổ cái.

MKP dùng giao diện plugin của CPA, không vá CPA.

## Bảo mật và vận hành

- Chuỗi key và khoá nguồn mã hoá AES-256-GCM. Mật khẩu băm argon2id.
- Mặc định không lưu hội thoại. Bật ghi nội dung thì tự xoá sau thời hạn bạn đặt.
- Tab Trang người dùng điền sẵn mẫu Cloudflare Tunnel, Caddy và nginx cho máy của bạn, đã chặn đường quản trị của CPA.
- Chi tiết lượt gọi tự xoá sau 90 ngày để tệp dữ liệu không to mãi; số dư, hạn mức và các tổng giữ nguyên. Đổi được trong Cài đặt.
- Sao lưu bằng một nút, chạy được khi hệ đang phục vụ. Plugin cũng tự chụp một bản trước mỗi lần nâng dữ liệu.
- Mọi thay đổi về giá, gói, key và ví được ghi vào sổ thao tác.

## Cài đặt

Cần CPA 8.1.2 trở lên, bản có hỗ trợ plugin.

1. Trong trang quản lý CPA, mở kho plugin và cài **Manager Key Pro**. Hoặc tải gói cho hệ của bạn ở [trang phát hành](https://github.com/nguyenha935/manager-key-pro/releases).
2. Tạo khoá mã hoá, điền vào cấu hình plugin ở `encryption_key`, rồi khởi động lại CPA. Cất một bản: mất khoá này thì không đọc lại được các key đã lưu.

   ```bash
   openssl rand -hex 32
   ```
3. Mở **Manager Key Pro** trong menu của CPA và tạo gói đầu tiên. Bật đăng ký ở **Hệ thống · Cài đặt**, hoặc tự tạo người dùng, rồi đưa địa chỉ trang khách cho khách.

Bản đầy đủ có Docker, tên miền, cập nhật và bốn API bổ sung: [docs/CAI-DAT.md](docs/CAI-DAT.md).

## Nên biết trước

- Chưa có cổng thanh toán dựng sẵn. Bạn nạp ví bằng tay, hoặc nối bot hay cổng thanh toán của bạn qua webhook.
- Model chưa có giá thì được phục vụ miễn phí. Trang Bảng giá liệt kê các model này để bạn đặt giá.
- Lượt cuối có thể vượt hạn mức một ít: gói còn chỗ thì lượt ấy chạy trọn, lượt sau mới bị chặn.
- Bốn API bổ sung chạy ở cổng trang khách. Muốn chung tên miền với CPA thì chia theo đường dẫn như mẫu. Chúng cần khoá API, không dùng được tài khoản OAuth.
- MKP chạy trên một máy. Nhiều máy chủ không dùng chung được một tệp dữ liệu.

## Phát triển

Cách chạy thử, dựng và phát hành: [docs/PHAT-TRIEN.md](docs/PHAT-TRIEN.md). Kiến trúc: [ARCHITECTURE.md](ARCHITECTURE.md). Báo lỗ hổng bảo mật theo [SECURITY.md](SECURITY.md).

Ảnh chụp từ plugin thật với khách hàng và số liệu giả.

## Tác giả

**Nguyen Thanh Ha** ([@nguyenha935](https://github.com/nguyenha935)) xây dựng và duy trì. Thấy MKP có ích thì tặng một sao để người dùng CPA khác tìm được nó. Câu hỏi và góp ý xin gửi ở [Issues](https://github.com/nguyenha935/manager-key-pro/issues).

Phát hành theo giấy phép [MIT](LICENSE). Phần định tuyến combo chép có sửa từ [cpa-plugin-model-router](https://github.com/markhuangai/cpa-plugin-model-router), giấy phép [MIT](internal/combo/LICENSE-model-router.txt).
