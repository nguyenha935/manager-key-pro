# Nhật ký thay đổi

## 1.8.0

### Thêm

- **Combo**: một tên gọi trỏ tới nhiều model xếp thứ tự. Model đầu lỗi hay hết lượt thì chuyển sang model kế, model vừa
  lỗi được cooldown. Chọn theo thứ tự hoặc chia lượt theo tỷ trọng, và combo chứa được combo khác. Danh sách chỉ có tên
  model phẳng: nguồn nào phục vụ là việc của CPA.
- Tab Combo ở trang Bảng giá nói từng model đang chạy hay đang cooldown, số lượt được và hỏng trong 7 ngày, và lỗi gần nhất.
- **Nhập combo từ plugin Model Router**, có xem trước. Combo nhập vào ở trạng thái tắt; bật cái nào thì MKP phục vụ cái
  ấy, tắt đi thì Model Router nhận lại ngay. MKP không ghi vào cấu hình của CPA.

### Đổi

- Giới hạn của key và gói (nhà cung cấp, credential, trần trên nguồn) áp cho cả lượt gọi combo của MKP. Model bị chặn thì
  chuyển sang model kế, không tính là lỗi của model.
- Combo của MKP không còn hiện là «miễn phí, chưa có giá»: tiền tính theo model đã phục vụ.
- MKP chạy cùng plugin Model Router đọc được cả nhóm lồng nhau, nên combo chỉ gồm nhóm cũng được giữ chỗ như mọi combo.

### Sửa

- Lượt gọi bị cổng chọn credential từ chối nhiều lần không còn làm lượt gọi khác đang chạy của cùng key mang nhầm mã lỗi.

## 1.7.0

**Đọc trước khi cập nhật.** Bản này tự xoá chi tiết lượt gọi cũ hơn 90 ngày. Muốn giữ mãi thì vào Hệ thống · Cài đặt,
đặt «Giữ lịch sử» là 0 trong vòng 30 phút sau khi cập nhật, trước lượt xoá đầu tiên.

### Thêm

- **Hạn giữ lịch sử lượt gọi**, mặc định 90 ngày, bằng mốc dài nhất của màn thống kê. Quá hạn thì dòng log, từng lần gọi
  nhà cung cấp, dòng trừ tiền và sổ hạn mức của lượt ấy tự xoá, nên tệp dữ liệu không to mãi. Số dư ví, hạn mức đã dùng,
  các tổng từ trước tới nay và phần đã dùng dưới trần trọn đời không đổi. Đặt 0 là giữ mãi, ngắn nhất là 30 ngày.
- Có trần tính trên kỳ dài hơn hạn giữ thì lịch sử được giữ đủ kỳ ấy.

## 1.6.0

### Thêm

- **Tiếng Trung giản thể và phồn thể** cho trang quản trị, trang người dùng, câu lỗi, tin của bot Telegram và nhật ký.
  Có thêm trang giới thiệu tiếng Trung.
- **Trang người dùng theo ngôn ngữ máy của khách.** Bật tắt ở Hệ thống · Cài đặt; bản cài mới bật sẵn, hệ đang chạy
  giữ như cũ. Khách tự chọn trên trang thì lựa chọn ấy luôn thắng.

### Đổi

- **Trang quản trị theo ngôn ngữ đang chọn trong CPA** và đổi theo ngay, không cần tải lại. Nút EN / VI riêng của MKP
  trên trang này đã bỏ. CPA để một thứ tiếng MKP không có thì trang hiện tiếng Anh.
- **Nhật ký MKP ghi vào CPA theo ngôn ngữ mặc định của hệ**, trước đây luôn là tiếng Việt. Bản cài mới lấy ngôn ngữ
  mặc định từ panel CPA ở lần đầu mở trang quản trị.
- Trang người dùng đổi ngôn ngữ bằng ô chọn bốn thứ tiếng thay cho nút EN / VI.

## 1.5.0

### Thêm

- **Tiếng Anh cho cả hai trang.** Nút EN / VI ở góc phải thanh trên cùng đổi thứ tiếng của người đang
  xem. Thứ tiếng mặc định của trang người dùng, của câu lỗi trả cho trình khách và của tin bot Telegram
  chọn ở Hệ thống · Cài đặt (`ui_language`). Hệ đang chạy giữ tiếng Việt, bản cài mới dùng tiếng Anh.
- **Gói cho Windows ARM64.**
- **Hỏi lại trước khi mua gói**, nói rõ số tiền trừ và số dư còn lại.
- Tài liệu cài đặt và trang giới thiệu bản tiếng Anh.
- Biểu tượng trên tab trình duyệt cho trang quản trị và trang người dùng.

### Đổi

- **Trang quản trị là tệp tĩnh.** Đường `/v0/resource/plugins/manager-key-pro/` không còn mang trạng thái
  nào của hệ; ảnh nền tải lên chỉ đọc được bằng khoá quản trị.
- Chu kỳ tròn ngày đọc là ngày ("mỗi 7 ngày" thay cho "168 giờ"). Thẻ key ghi tốc độ của gói đang phục vụ
  khi key không đặt tốc độ riêng.
- Khung trang quản trị rộng hơn; thanh trên cùng không còn chồng chữ ở màn 1280 điểm; bảng rộng hơn khung
  có thanh cuộn luôn hiện và cột nút bấm đứng yên.

### Sửa

- **Chế độ log "Chỉ khi lỗi" nay ghi đúng nội dung lượt lỗi.** Trước đây nó không ghi gì.
- Biểu đồ cột kéo cao theo khung, nên trang rộng không còn khoảng trống dưới biểu đồ.
- Số tiền âm viết là −$5, không phải $-5. Tên model trong chú giải biểu đồ giữ nguyên chữ thường.
- Dòng "Host CPA báo" của lượt không có số đối chiếu không còn hiện "Lệch null%".
- Hộp xoá người dùng nói đúng thứ sẽ mất và thứ còn giữ.
- **Danh mục tài khoản đọc đúng thư mục CPA khai (`auth-dir`).** Trước đây MKP đoán theo chỗ đặt
  `config.yaml`, nên có thể bỏ sót thư mục khai riêng, hoặc liệt kê tài khoản của một CPA khác nằm cạnh.
- **Logo trong panel CPA nhìn rõ ở cả nền sáng lẫn nền tối.** Trước đây nó theo giao diện của hệ điều
  hành, nên panel để tối trên máy để sáng thì logo chìm vào nền.

## 1.4.0

### Thêm

- **Request dài tính theo bậc giá nhà cung cấp niêm yết.** Nhiều model có một bộ giá khác cho
  request có tổng token vào (kể cả phần đọc và ghi cache) vượt một ngưỡng, và nhà cung cấp tính CẢ
  request theo bộ giá ấy. MKP nay đọc bậc giá từ models.dev và LiteLLM, tính tiền theo bậc, và ghi
  bậc đã áp vào dòng chốt. Bảng giá, hộp đặt giá và chi tiết request nói rõ ngưỡng và giá. Giá vào
  hoặc giá ra người vận hành đặt là một giá cho mọi độ dài, thay luôn các bậc. Bảng mới
  `pricing_base_tiers`, không nâng bậc lược đồ.
- **Gỡ Telegram khỏi tài khoản.** Người dùng gỡ ở trang Tài khoản khi tài khoản có mật khẩu; người
  vận hành gỡ ở hộp quản lý người dùng. Cả hai đều ghi sổ thao tác. Gỡ xong thì các phiên khác
  phải đăng nhập lại. Đường mới: `POST /me/telegram/unlink` ở cổng người dùng và `POST
  /users/telegram/unlink` ở cổng quản trị.
- **`scripts/verify-prod` kiểm đơn đã trả mà key không có gói đã mua.**
- **Lưu nguồn xong thì kiểm từng khoá với nhà cung cấp.** Sau khi lưu một nguồn
  API bổ sung, trang hỏi nhà cung cấp bằng TỪNG khoá riêng đang bật, qua đường
  liệt kê model (không tốn lượt gọi model), mỗi khoá ở đúng địa chỉ của nó.
  Khoá bị từ chối hay không hỏi được hiện trong một hộp riêng: số hàng, tên
  khoá, câu trả lời của nhà cung cấp. Trước đây trang chỉ báo "Đã sửa nguồn".
  Đường mới: `POST /<embeddings|rerank|live|systemone>/sources/check`
  (`{"id": ...}`). Nhà không có đường liệt kê (Voyage trả 404) ghi là "không
  kiểm được".

### Đã bỏ

- **Năm đường quản trị không trang nào gọi**: `/logs/inflight`, `/logs/orphans`, `/logs/divergences`,
  `/keys/packages/options`, `/pricing/base`. Không mất dữ liệu.
- **Mười ba khoá trong khối cấu hình plugin của CPA**: `log_mode`, `portal_path`,
  `portal_public_url`, `portal_base_url`, `tunnel_mode`, `tunnel_binary`,
  `registration_open`, `require_approval`, `min_password_len`, `login_lock_after`,
  `session_ttl_days`, `telegram_bot_token`, `telegram_webhook_secret`. Plugin chưa
  bao giờ đọc chúng, và một giá trị sai ở `tunnel_mode` làm plugin không khởi động.
  Cài đặt thật nằm ở trang quản trị. `config.yaml` còn mang các khoá này vẫn chạy.
- **`scripts/cutover-db` và `mkpctl import-legacy`**, đường chuyển từ bản trước khi
  viết lại. Chạy nhầm trên một bản cài hiện tại là dịch vụ dừng với dữ liệu trống.

### Sửa lỗi

- **Model họ Gemini nghĩ dài mà trả lời ngắn không còn bị tính phần suy luận hai lần.** Lượt ấy nay
  tính đúng số token nhà cung cấp khai, và log hiện đúng số ấy thay vì số ước lượng.
- **Lệnh gọi hàm khách đã nhận thì được tính** khi nhà cung cấp chưa khai số token: câu trả lời
  khuôn Gemini chỉ gồm lệnh gọi hàm mà đứt giữa chừng, và Gemini Live đóng ngay sau khi model gọi
  công cụ. Trước đây các lượt ấy miễn phí hoặc gần như miễn phí.
- **Model chỉ có giá ở bản có hậu tố (như `-thinking`) được tự map về giá của bản ấy**, thay vì phục
  vụ miễn phí. Vẫn sửa hay bỏ được ở trang Bảng giá.
- **Xoá người dùng khi họ còn request chạy bằng ví không còn làm request ấy kẹt.** Nó được chốt, và
  chi phí hiện là không thu được.
- **Tạo gói hỏng giữa chừng không để lại gói dở trên quầy.** Khai sai thông số, thiếu tên hay không có
  dòng hạn mức nào thì `POST /packages` và `/packages/update` trả 400 kèm lý do.
- **Ô để trống ở trang quản trị không tự thành 0.** Giá gói, thời hạn, rate limit, hạn mức nợ và
  ngưỡng thưởng giới thiệu để trống thì trang hỏi lại; hộp giá báo ô nào gõ sai thay vì lặng lẽ bỏ giá đang lưu.
  Không đọc được giá thì hộp giá không mở. Lưu giới hạn khác của key không dời hạn key tới 23:59.
- **Sổ thao tác nói đã đổi gì**: giá "vào $5 → $6", trạng thái cũ và mới, model hay IP nào vừa thêm
  hay bỏ khỏi key, hạn mức nào của gói đã đổi. Lần nạp hay tạo key nằm trong lịch sử của chính key đó.
  Ô tìm soát toàn bộ sổ, có tổng số dòng và nút chuyển trang; trước đây chỉ 300 dòng mới nhất. Đổi
  trạng thái một key đã xoá thì báo không tìm thấy thay vì báo thành công. Sổ cái ví, đơn hàng và lịch sử key nói rõ khi chỉ hiện các dòng mới nhất.
- **Log: lọc "Đang chạy" rồi đổi sang kết quả khác không còn ra danh sách trống.** Ô tích "Chỉ request
  chưa chốt" được bỏ vì ô Kết quả đã có mục ấy.
- **Trang Hệ thống hiện đúng số mặc định máy chủ đang dùng.** Trên bản cài mới, trang từng hiện phiên
  30 ngày, giữ log 24 giờ và cho khách thấy cột Nhà cung cấp, rồi lưu các số sai ấy thành cài đặt.
- **Tab Cài đặt có nút "Tắt tuyến"** cho đường bot tự nạp ví. Trước đây trang ghi để trống là tắt, mà
  lưu ô trống vẫn giữ bí mật cũ.
- **Key đã thu hồi có nút Bật lại; chặn hay lưu trữ tài khoản phải xác nhận.** Menu không mời chặn tài
  khoản `system`, và khách tự đăng ký không lấy được tên ấy.
- **Hộp nạp ví nói rõ thưởng giới thiệu không tự thu lại** khi trừ tiền nạp nhầm, và có ô Loại để
  ghi lần thu thưởng về là điều chỉnh. Số "User nạp" ở Tổng quan trừ các khoản nạp nhầm đã thu lại, tính
  riêng từng người, nên có thể thấp hơn trước. Hộp xoá key hiện đúng phần còn lại.
- **Đặt tỷ giá bằng tay không còn hiện lỗi của lần tự lấy trước đó.** Lưu giá cho model có nhiều nhãn
  trong tên, như "X (Preview) (Free)", không còn báo lỗi sau khi giá đã được lưu.
- **Biểu đồ chia cột theo ngày trên máy người xem.** Biểu đồ 7 và 30 ngày của khách, và khối Hạn mức
  đã dùng 30, 60, 90 ngày, từng cắt ngày theo giờ khác. Ngày không có lượt nào vẫn có chỗ trên biểu đồ.
- **Trang khách: nút "Tải thêm key" tải thêm key thật**, đăng xuất hỏng thì báo lỗi, đăng nhập luôn vào
  trang sạch, trang hỏng vì máy chủ bận thì có nút thử lại, và bấm Sau liền tay ở log dừng ở trang cuối.
- **Tổng ở trang thống kê cộng đủ mọi nhóm** khi có hơn 200 nhóm; bảng vẫn hiện 200 nhóm đầu.
- **Câu trả lời Embeddings chỉ mang các trường của khuôn OpenAI**, không lộ nhà cung cấp phía sau và giá
  gốc khi nguồn là một cổng trung gian.
- **Request Decision có ảnh và Embeddings có mảng token được thử nguồn khác** khi nguồn đầu không nhận.
  `assets` rỗng không bị coi là gửi ảnh. Nguồn Decision mượn khoá hiện đúng đường đang dùng.
- **Một khách mở Gemini Live bằng setup quá lớn không còn làm mọi khách mất Live một phút.**
- **Mốc làm mới hạn mức viết là 0, 1.5 hay 6m0s được đọc đúng**, nên một tài khoản không bị coi là cạn
  suốt một ngày.
- **Bản sao lưu đứt giữa chừng không để lại tệp lớn**: lần sau tự dọn.
- **Lượt đếm token không treo ở "đang chạy"** khi máy chủ không báo kết thúc: một giờ sau plugin tự đóng.
- **`scripts/deploy-when-idle` dựng xong rồi mới chờ máy im**, và chỉ thay tệp ngay trước lúc khởi động
  lại. Hết giờ chờ hay dựng hỏng thì bản cũ vẫn chạy. `cpa/deploy.sh` cũng chờ như vậy.
- **`scripts/verify-prod` không báo đỏ khi hạ số suất hay số lượt mỗi người** của gói đang bán; đơn bán
  quá sau lần sửa ấy vẫn báo đỏ.
- **Bản bóng (`scripts/shadow`) dừng được thật và không mang khoá.** Nó tự dừng khi hết hạn, mất an toàn
  hay không lên nổi; bản chép không có khoá nhà cung cấp, bot Telegram hay đường hầm của bản thật.
- **Gói phát hành kèm đủ giấy phép của Lucide và xxhash**, và phát hành lại một tag bằng tay thì kiểm
  đúng mã của tag ấy. Hướng dẫn cài và lùi bản nói đủ cả trường hợp cài từ kho plugin của CPA.
- **Phần ghi đệm được tính đúng giá ở mọi định dạng.** Khi máy chủ dịch câu trả lời sang định dạng
  của khách, nhiều cặp định dạng làm mất phần ghi đệm, và phần ấy bị thu theo giá vào thường. Nay
  bản ghi của máy chủ quyết định phần vào thường, đọc đệm và ghi đệm khi nó ghép chắc chắn về đúng
  request. Lượt đã tính đúng thì không đổi. Khách dùng định dạng Gemini với model Claude cũng thôi
  bị thu giá đầy cho phần đọc từ đệm. Model không có phí ghi đệm riêng thì phần ghi tính như token
  vào, không còn là 0 đồng.
- **Luồng đứt sau khi khách đã nhận chữ thì vẫn tính phần đã nhận.** Trước đây lượt ấy được miễn
  phí chỉ vì máy chủ báo mã 500 hay 502. Nhà cung cấp làm đứt mà không khai token vào thì chỉ tính
  phần chữ đã trả, không tính chiều vào bằng số đoán. Lượt hỏng trước khi có chữ nào vẫn miễn phí.
  Trên log, lượt này hiện là "Stream canceled".
- **Luồng định dạng Gemini không còn chốt quá sớm.** Với nguồn không phải Gemini, khung đầu tiên
  có thể đã báo dừng, và lượt ấy từng được chốt trước khi có câu trả lời.
- **Ảnh gửi từ PHP, Swift, .NET hay Gson không còn bị đếm như chữ.** Các thư viện ấy viết một số
  ký tự của ảnh theo cách khác, và một ảnh từng bị tính gấp hơn trăm lần.
- **Ảnh do công cụ của Codex tạo trong lúc chat được tính tiền** theo giá của model ảnh, thành một
  dòng chốt riêng "Công cụ tạo ảnh" trong chi tiết request. Model ảnh chưa có giá thì vẫn miễn phí
  và hiện ở danh sách chưa có giá.
- **Gói hoặc ví đã nhận request thì trả mọi khoản của request ấy.** Khoản tới muộn từng bị trừ vào
  một gói khác, có khi là gói không cho phép model đó.
- **Đặt riêng một ô giá hay hệ số hold không còn làm model thành miễn phí.** Trước đây, làm vậy
  với model đi qua tên gọi khác thì tên gọi khác bị xoá, tức mất nơi cấp giá, và trang báo lỗi sau
  khi đã ghi. Nay tên gọi khác chỉ được bỏ khi model có đủ giá riêng. Lần lưu nào không ra được
  giá thì không ghi gì và nói lý do.
- **Ô giá đã gõ thì có hiệu lực, ô để trống thì theo nơi đang cấp giá.** Trước đây gõ một chiều
  giá, hoặc đặt giá cache và hệ số hold cho tên có hậu tố (`…-high`, `…-thinking`), thì trang báo
  đã lưu mà vẫn thu giá cũ. Giá cache suy từ giá vào nay đổi theo giá vào vừa gõ.
- **Cột Nguồn giá và cột Hold nói đúng giá đang thu.** Hàng admin chỉ sửa vài ô, chưa đủ ô, hoặc
  đang bị tên gọi khác che đều hiện rõ, thay vì luôn ghi "admin đặt".
- **GLM, Kimi, Qwen tính theo giá niêm yết của chính nhà phát hành**, không theo trung vị của các
  nhà bán lại. Giá quốc tế đứng trước giá nội địa. Giá trong gói thuê bao (coding plan, token
  plan) không được coi là giá niêm yết.
- **Hệ số giá đặt cho tên cũ của nguồn tự thêm lại được nhân.** Sau khi nâng cấp từ bản cũ, hệ số
  đặt cho `mkp-embed`, `mkp-rerank`, `mkp-live`, `mkp-systemone` thôi có tác dụng trong khi trang
  vẫn báo đang áp.
- **Mua gói hỏng giữa chừng không còn làm khách mất tiền.** Trừ ví, sinh key, ghi đơn và gắn gói
  nay nằm trong một giao dịch: hoặc xong hết, hoặc không gì đổi. Trước đây ví bị trừ trước rồi mới
  giao hàng, và nếu cả bước giao lẫn bước hoàn tiền cùng hỏng thì tiền mất mà không có gói.
- **Không bán gói vào key đã hết hạn hay bị khoá.** Trước đây tiền vẫn bị trừ trong khi key vẫn bị
  từ chối. Nay trang key nói lý do thay cho nút mua.
- **Mua xong thì trang báo xong, dù máy chủ bận ngay sau đó.** Trước đây trang có thể báo "Không
  thực hiện được" và giấu key vừa mua, nên khách bấm mua lần nữa. Bước nhập mã Telegram có cùng
  lỗi, cũng đã sửa.
- **Xoá gói không cắt phần khách còn dùng được.** Một dòng hạn mức đã tắt bằng tay từng làm cả gói
  trên key đó bị xoá ngay, dù dòng khác còn đang phục vụ.
- **Gói đã xoá không còn nằm mãi ở "đang chờ xoá".** Phần đã cạn, đã hết hạn hay đã gỡ mất ngay
  như hộp xoá nói. Gói kẹt từ trước tự được dọn sau khi plugin khởi động.
- **Câu trả lời khi mua gói không còn mang mã credential**, thứ có thể chứa email của tài khoản
  gốc.
- **Một khách mở quá nhiều trang cùng lúc không làm mọi trang khác báo "hệ đang bận".** Mỗi tài
  khoản có một lượt đọc chạy cùng lúc, lượt thừa chờ sau lượt của chính họ. Khoá tài khoản, đăng
  xuất mọi thiết bị và tắt key luôn chạy ngay.
- **Gắn hay đổi Telegram phải nhập mật khẩu hiện tại.** Trước đây ai mượn được phiên đang mở là
  gắn được Telegram của mình và vẫn vào được sau khi mật khẩu đã đổi. Tài khoản chưa có mật khẩu
  thì đặt mật khẩu trước. Chỗ đổi mật khẩu ở cả hai trang nhắc rằng Telegram đang gắn vẫn đăng
  nhập được.
- **Đường nối chết tới nhà cung cấp không còn làm mọi lượt treo.** Embeddings, Rerank, Decision và
  Gemini Live phát hiện đường nối HTTP/2 chết sau tối đa 8 giây rồi sang khoá khác bằng đường nối
  mới. Trước đây mọi khoá đi chung đường ấy nên lượt nào cũng treo tới khi khách bỏ đi. Câu trả
  lời chậm mà nhà cung cấp còn sống thì không bị cắt.
- **Khoá không theo lệnh chuyển hướng sang máy khác.** Nhà cung cấp chuyển sang máy khác, hay từ
  http sang https, thì lượt gọi dừng với lỗi nói rõ lý do; Base URL cần sửa thành địa chỉ mới.
- **Khởi động và nạp lại cấu hình không còn làm nghẽn cơ sở dữ liệu.** CPA nạp lại năm lần liền
  thì các lượt làm tươi gộp lại và chạy lần lượt; phép đo tỷ lệ token chỉ chạy lúc mở plugin và
  mỗi sáu giờ.
- **Chốt một request không chậm dần theo số lượt gọi cũ** của cùng key và credential.
- **Lượt làm tươi danh mục không còn đọc cả bảng log trong lúc giữ khoá ghi.** Phép sửa nhãn cũ
  chạy một lần rồi thôi.
- **Một request của khách không còn làm mọi khách mất khoá hay mất model.** Request trỏ tới tệp mà
  nhà cung cấp không mở được thì không khoá nào nghỉ, và khách được nhắc kiểm địa chỉ tệp. Khoá
  cuối cùng còn chạy gặp 403 chỉ nghỉ nửa phút, không phải mười phút.
- **Ba khoá chết đứng đầu nguồn không còn tắt model.** Lượt gọi thử đi tiếp tới khoá còn sống, ở
  cả Embeddings, Rerank, Decision và Gemini Live.
- **Một khoá không được mở model chỉ bị xếp sau.** Model Embeddings hay Rerank chỉ bị ghi là hỏng
  khi mọi khoá đang bật cùng trả 404, và model đã hỏng tự được gọi thử lại mỗi ngày một lần.
- **Request bị nhà cung cấp chê thì khách nhận đúng câu 400 ấy**, kể cả khi plugin còn đang dò
  giao thức, và model vẫn phục vụ khách khác.
- **`config.yaml` sai một dòng không còn dừng Embeddings, Rerank và Gemini Live.** Plugin phục vụ
  khách bằng bản đọc được gần nhất.
- **Hạn mức nhà cung cấp được đọc lại giữa kỳ.** Credential đang được dùng có bể ngắn hạn: nửa giờ
  một lần; còn lại: sáu giờ. Trước đây số của Kiro, Antigravity, Claude và Kimi đứng yên tới kỳ
  sau, nên trần phần trăm không bao giờ chạm.
- **Trần gán trên key đếm cả lượt chạy bằng khoá mượn** của nguồn riêng. Key đã dùng quá trần sẽ
  bị chặn ngay sau khi cập nhật.
- **Lưu một form ở trang quản trị không còn làm hỏng tên và địa chỉ có ký tự đặc biệt.** CPA mã
  hoá `&`, `<`, `>`, `"`, `'` trong mọi câu trả lời, và trang gửi trả nguyên chuỗi đã mã: "Tom &
  Jerry" thành "Tom &amp;amp; Jerry" sau mỗi lần Lưu, địa chỉ và mật khẩu proxy của nguồn API bổ
  sung thì hỏng hẳn. Nay trang gỡ lớp mã ấy một lần lúc đọc câu trả lời. Trang Bảng giá nhờ vậy
  cũng đọc được lần đồng bộ cuối và kết quả từng nguồn.
- **Đổi khoá quản trị của CPA không còn làm trang tự khoá địa chỉ của người vận hành.** CPA khoá
  địa chỉ 30 phút sau năm lần gửi khoá sai, còn trang thì gửi khoá cũ cho cả loạt lời gọi rồi thử
  lại mãi. Nay khoá đã bị từ chối không được gửi lại, kể cả sau khi tải lại trang. Khi CPA đang
  khoá địa chỉ thì trang dừng và nói còn bao lâu.
- **Trần "trọn đời" của key trên một credential giữ nguyên là trọn đời.** Trước đây nó lặng lẽ
  thành trần mỗi 24 giờ. Trần đã lưu thành 24 giờ thì phải đặt lại.
- **Thêm trần cho một nguồn đã có trần thì mở trần ấy ra sửa**, không lặng lẽ thay nó. `POST
  /source-caps` trả 409 trong trường hợp này; muốn thay thì gửi kèm `replace: true`.
- **Bật Cloudflare Quick Tunnel hỏng thì cách công bố đang dùng còn nguyên.** Trước đây trang báo
  lỗi nhưng địa chỉ công khai, link giới thiệu và webhook Telegram đã trỏ về cổng nội bộ.
- **`mkpctl` không bao giờ nâng hay sửa lược đồ của tệp dữ liệu đang dùng**, kể cả với
  `--dry-run`. Lệch bậc thì nó dừng, nói rõ và không đổi gì. Chỉ `init-admin` tạo tệp mới. Dựng
  lại `mkpctl` sau mỗi lần cập nhật plugin.
- **Tệp dữ liệu của bản mới hơn bị từ chối trước mọi câu lệnh ghi**, và mở tệp không còn làm lượt
  đọc log của tiến trình khác hỏng trong chốc lát.
- **`scripts/verify-prod` xanh với gói có nhiều dòng token**, và báo đỏ khi một lượt đã phục vụ mà
  gói không bị trừ đủ.
- **Đường hầm nhanh không giữ CPA lúc khởi động.** Trước đây CPA chờ `cloudflared` tới 25 giây rồi mới
  mở cổng API, và địa chỉ tới sau đó bị bỏ. Nay API mở ngay, địa chỉ có lúc nào thì hiện lúc ấy. Đổi
  cách công bố thì webhook của bot Telegram trỏ lại ngay, không đợi lượt soát sau năm phút.
  `cloudflared` chết thì trang nói đã dừng và có nút bật lại, thay vì báo "đang khởi động" mãi.
- **CPA chỉ nghe ở một địa chỉ riêng (`server.host`) vẫn đọc được danh sách model**, và mẫu cấu hình trên
  trang quản trị điền đúng địa chỉ ấy. Trang người dùng nằm ở gốc (`/`) thì hướng dẫn nói đúng như vậy.
- **Mẫu công bố chặn trang quản trị của CPA** (`/management.html`, `/v0/management`, `/v8/management`,
  `/v0/resource`) ở cả Cloudflare Tunnel, Caddy và nginx. CPA thấy lượt qua proxy cùng máy là lượt từ
  chính máy, nên `allow-remote: false` không chặn được người ngoài. Đã dựng theo mẫu cũ thì thêm khối
  đầu tiên của mẫu mới.
- **Hướng dẫn cài viết theo khuôn cấu hình của CPA 8**, có cách đặt khoá mã hoá cho systemd và Docker,
  chỗ tải gói và dòng khai kho plugin. Khoá mã hoá khai bằng `env:` mà biến rỗng thì lỗi gọi đúng tên
  biến.
- **Hướng dẫn công bố nói riêng cho CPA chạy trong Docker**: giữ `portal_listen: ":8788"` và chặn
  từ ngoài bằng `-p 127.0.0.1:8788:8788`.
- **Công tắc của khoá đầu trong một nguồn nhiều khoá chỉ tắt khoá ấy.** Trước đây nó tắt cả
  model, vì khoá đầu mang cùng mã với nguồn. Ba đường `POST /<embeddings|rerank|live>/enabled`
  nhận thêm `member: true` để nói rõ là chỉ một khoá.
- **Khoá đăng nhập ngăn được việc dò mật khẩu.** Trong lúc tài khoản bị khoá, mật khẩu
  đúng từng nhận một câu trả lời khác, nên kẻ dò biết mình đã trúng. Nay mọi lần đăng
  nhập hỏng nhận cùng một câu, có nhắc việc tạm khoá 15 phút. Người vận hành vẫn thấy và
  mở được khoá ở trang Người dùng. Một loạt lần sai cùng lúc cũng không gỡ mất khoá.
- **Kết nối chậm không làm mọi trang báo "hệ đang bận".** Chỗ của màn hình được nhả trước
  khi gửi câu trả lời.
- **Trên 500 người dùng, đổi tên key không chuyển key sang người khác.** Chủ hiện tại luôn
  có trong ô chọn, và tạo key mới vẫn mặc định cho tài khoản hệ thống.
- **CPA tự bật HTTPS thì danh sách model vẫn đọc được.**
- **Lỗi khoá không còn tắt model Embeddings và Rerank với mọi khách.** Một lượt gọi
  gặp 401, 402 hay 403 từng đánh dấu cả model là hỏng cho tới khi có người bấm "Gọi thử
  lại". Nay chỉ khoá ấy nghỉ mười phút. Model hỏng vì khoá lúc gọi thử cũng tự được
  thử lại ở lần quét sau.
- **Lưu nguồn API bổ sung thì model đang hỏng được gọi thử lại ngay**, và khoá của nó
  hết nghỉ. Đổi địa chỉ thì mọi model của nguồn dò lại giao thức.
- **Khoá Gemini sai hay hết hạn không còn bị coi là lỗi của khách.** Google báo nó bằng
  HTTP 400; nay plugin chuyển sang khoá khác. Áp dụng cho Embeddings, Rerank, Decision
  và Live.
- **Khách của Embeddings, Rerank và Live không đọc được lỗi về tài khoản gốc** (mã tổ
  chức, hạn mức, tên máy chủ). Lỗi của chính request vẫn giữ nguyên lý do, và log của
  người vận hành vẫn đủ. Câu trả lời 200 hỏng khuôn của nhà cung cấp nay tới khách bằng
  502, không phải 200.
- **Model khớp "Loại trừ model" của nguồn riêng thì không gọi được nữa.** Trước đây nó
  chỉ biến khỏi danh sách.
- **Model và khoá đã tắt ở trang API bổ sung vẫn tắt** khi khối cấu hình của CPA đổi,
  khi nguồn riêng tắt rồi bật lại, và khi nhà cung cấp bị tắt rồi bật lại trong CPA, kể cả tắt bật
  từng khoá một. Nhà cung cấp đang tắt không hiện trên trang và không cản việc gọi thử model khác.
- **Sửa một nguồn không làm mất khoá mượn đang tạm tắt.** Khoá ấy hiện "không thấy" và
  được giữ khi lưu.
- **Gọi model kèm mức suy luận, như `gpt-5.5(high)`, chạy được bằng key của plugin.**
  Giá, danh sách model của key, của gói và phạm vi hạn mức theo model gốc.
- **Mua gói không vượt được giới hạn.** Nhiều lượt mua tới cùng lúc từng cùng thấy
  "chưa mua" và cùng mua được một gói giới hạn một lượt mỗi người hay một suất. Phép
  đếm nay nằm trong chính giao dịch trừ tiền.
- **Form gói giữ "Nguồn áp dụng" của từng dòng.** Trước đây cột ấy mất lúc lưu: hạn
  mức riêng của một nhà cung cấp thành hạn mức của mọi nguồn, và sửa mỗi phần mô tả
  cũng sinh một gói mới. Gói từng khai cột này cần khai lại.
- **Bấm đúp một nút chỉ làm một lần**, ở cả hai trang. Nạp ví thêm một chốt ở máy
  chủ: khoản y hệt khoản liền trước (cùng người, số tiền, ghi chú) trong mười phút bị
  từ chối bằng 409. Cố ý nạp hai lần thì đổi ghi chú.
- **"Gia hạn" báo lỗi thì không đổi gì.** Trước đây hạn key và hạn gói đã dời rồi mới
  báo lỗi ở dòng nạp thêm, nên mỗi lần bấm lại là dời thêm một lần.
- **Key hết hạn được đặt hạn mới ở tab Giới hạn thì chạy lại ngay.** Trước đây trang
  báo đã lưu còn khách vẫn nhận 403.
- **Ảnh và tiếng được tính tiền kể cả khi nhà cung cấp không khai usage**: theo giá cố
  định mỗi lượt, hoặc theo phần vào ước lượng. Trước đây lượt ấy ghi là không có nội dung
  và miễn phí. Video chưa tính: khách hỏi lại nhiều lần cho cùng một video.
- **Ghi tiền gặp cơ sở dữ liệu bận thì được ghi lại** trong khoảng năm phút, cho cả
  Embeddings, Rerank, Decision, Live và lượt đếm token. Trước đây phần giữ chỗ treo tới lần
  khởi động sau rồi lượt ấy thành miễn phí, và lượt đếm hiện "đang chạy" tới lúc ấy.
- **Gói đã xoá trả nốt cho các lượt đang chạy trên nó.** Trước đây lượt chốt sau bị
  trừ vào ví của khách.
- **Cập nhật plugin từ kho của CPA có hiệu lực ngay, không cần khởi động lại.** Bản
  cũ nhận `plugin.quiesce` rồi nhả cổng trang người dùng, bot Telegram, đường hầm và
  tệp dữ liệu. Trước đây nó giữ mọi thứ tới khi CPA tắt, nên khách vẫn dùng mã cũ.
  Riêng lần cập nhật từ 1.3.0 trở về trước vẫn phải khởi động lại CPA.
- **Tắt plugin giữa lúc nó làm tươi danh mục không còn làm sập CPA.**
- **Chụp nguyên vẹn dữ liệu trước khi nâng lược đồ**, ở `mkp.db.truoc-v<bậc cũ>`, để
  lùi bản được.
- **Sao lưu dữ liệu lớn không đi qua bộ nhớ của CPA.** Tệp trên 100 MB nằm lại trên
  máy chủ và trang nói nó ở đâu; ổ đĩa không đủ chỗ thì từ chối.
- **Phục hồi nói đúng việc đã làm**: máy chủ mới đặt tệp cạnh dữ liệu, chưa thay gì,
  và trang hiện các bước còn lại. Nhận cả bản sao lưu của bản plugin cũ hơn.
- **Trang kiểm tra key và trang key của khách không còn lộ mã tài khoản gốc** khi gói
  ghim đúng một tài khoản. Mã ấy có thể chứa email.
- **Mẫu nginx nhận request tới 64 MB và nạp được ngay**; hướng dẫn Cloudflare Tunnel
  cài dịch vụ sau khi có tệp cấu hình.
- **Gói phát hành kèm LICENSE và giấy phép của các thư viện bên trong.**
- **Khoá chỉ gửi trên địa chỉ (`?key=`, `?auth_token=`) không còn được nhận.** Nó
  qua được bước xác thực nhưng cổng nhận không thấy, nên request được phục vụ
  không hạn mức, không log, không tính tiền. Trình khách phải gửi khoá trong tiêu
  đề `Authorization`, `x-api-key` hoặc `x-goog-api-key`; riêng Gemini Live vẫn
  nhận `?key=`.
- **Ví không đủ trả một lượt thì thu hết phần còn lại.** Trước đây cả khoản bị bỏ
  và số dư đứng yên, nên lượt sau lại qua. Phần thiếu ghi vào "không thu được". Hệ
  số hold bằng 0 cũng không còn phục vụ ví đã cạn.
- **Lượt chốt ngay sau mốc chu kỳ không bị xoá khỏi hạn mức** khi chu kỳ được đẩy.
- **Gemini Live: cúp máy trước khi nhà cung cấp khai số vẫn tính tiền**, theo số
  giây âm thanh đã phát (25 token một giây), ngữ cảnh của phiên ở lời khai gần
  nhất và phần chữ khách gửi. Ngữ cảnh đi theo handle nối lại. Âm thanh khách gửi
  trong lượt ấy không tính được, nên không thu.
- **Tên model của khách không chạy được mã trong trang quản trị.** Dữ liệu đặt vào
  `onclick` đi qua `Shared.jsArg`; webcheck canh cả hai trang. Nhãn trong ô chọn
  cũng được mã hoá.
- **Người không có key không làm cạn bộ nhớ máy chủ được nữa.** Embeddings, Rerank
  và System One kiểm key trước khi đọc thân; số lượt giải nén và băm mật khẩu cùng
  lúc có trần; đổi mật khẩu chịu trần tần suất của đăng nhập; tên model tối đa 200
  ký tự, tên key 200 ký tự, danh sách IP 200 dòng.
- **Khách đóng kết nối giữa chừng không làm credential nghỉ 30 giây với mọi khách
  khác** ở Embeddings, Rerank và System One. Lượt ấy ghi là khách huỷ.
- **Đăng nhập bằng Telegram cần gõ mã 6 số bot gửi.** Trước đây ai gửi được link
  cho người khác bấm Start là vào được tài khoản của họ. Tuyến mới:
  `POST /auth/telegram/confirm`.
- **Bản phát hành cài được từ kho plugin của CPA.** Tệp nén thiếu số phiên bản
  trong tên và thư viện bên trong mang tên khác khuôn, nên trình cài của CPA từ
  chối cả hai. Giờ `scripts/dong-goi` đóng gói đúng khuôn, có đủ linux amd64 và
  arm64, macOS arm64 và Intel, Windows amd64; tag phải khớp hằng số `Version`.
- **Chưa đặt `encryption_key` mà tạo key thì được báo phải làm gì.** Trước đây
  trả 500 "secret must be 32 bytes, got 0". Giờ trả 503 kèm chỗ đặt khoá và lệnh
  tạo khoá; đặt sai khoá thì đường lộ lại key cũng nói rõ.
- **Tệp dữ liệu mới tạo chỉ chủ tệp đọc được (0600).** Trước đây quyền theo umask
  của máy, thường là 0644. Bản chụp khi sao lưu cũng vậy. Tệp đã có thì giữ
  nguyên quyền; nên tự chạy `chmod 600 mkp.db*`.
- **Cổng trang người dùng mặc định chỉ nghe `127.0.0.1:8788`.** Trước đây nghe mọi
  interface bằng HTTP trần. Bản cài không khai `portal_listen` mà đang cho khách
  vào thẳng bằng IP, hoặc chạy trong Docker, phải khai `portal_listen: ":8788"`.
- **Dựng bằng Go 1.26.12**, bản có các bản vá bảo mật của thư viện chuẩn. `go.mod`
  là nơi duy nhất khai phiên bản Go.
- **Danh sách cho phép của key: bỏ hết tick là mở cho mọi nhà cung cấp, thật.**
  Cây chọn không vẽ những mục đã khai mà CPA không còn credential nào cho nó,
  nhưng nút Lưu vẫn lặng lẽ gửi kèm chúng. Bỏ hết tick thì ô đếm ghi "Không
  giới hạn" mà danh sách lưu xuống chỉ gồm mục chết, và cổng chặn 403 "không
  credential nào được phép dùng cho key này" mọi request của key. Giờ các mục
  ấy hiện trong nhóm "Đã khai nhưng không thấy trên CPA", tick sẵn, bỏ được, và
  nút Lưu gửi đúng các ô đang tick. Hộp chọn nguồn của gói dùng cùng cây, nên
  bấm Xong không còn lặng lẽ xoá các mục ấy.

- **Trang key, tab Hạn mức: nút Nạp thêm chạy được.** Nút Nạp đóng hộp thoại
  rồi mới đọc ô số tiền, lúc ô đã bị gỡ khỏi trang, nên mọi lần bấm gửi
  `amount: null` và nhận 500 "số dịch trần phải khác 0". Giờ trang đọc ô trước,
  ô trống hay số 0 thì báo ngay và giữ hộp mở. Máy chủ trả 400 (không còn 500)
  cho số nạp bằng 0 (`plans.ErrZeroDelta`) và cho trạng thái dòng lạ.

- **Trang key, tab Hạn mức: ô Gói có sẵn luôn có danh mục.** Danh mục gói chỉ
  được nạp ở danh sách Key và trang Gói & Đơn, nên mở key từ chỗ khác (trang
  user, log, tải lại trang) thì ô ấy chỉ còn "Tự đặt hạn mức" và không gắn
  được gói nào trong danh mục. Trang key giờ tự nạp danh mục.

- **Trang key, tab Hạn mức: dòng đã tắt vẫn hiện để bật lại.** Màn hình gom
  gói bằng cùng hàm với cổng chặn, hàm này bỏ dòng đã tắt, nên bấm "Tắt dòng
  này" là dòng biến mất và không còn nút "Bật lại dòng"; tắt hết các dòng thì
  cả gói biến mất. Đường đọc giờ giữ dòng đã tắt, ghi nhãn "Đã tắt"
  (`plans.GroupsForView`), còn phép suy trạng thái gói chỉ nhìn dòng đang hiệu
  lực. Gói tắt hết dòng ghi "Đã tắt", và key chỉ còn những gói ấy ghi "Chưa có
  gói", đúng như cổng chặn thấy. Cổng chặn không đổi.

- **Trang key, tab Tổng quan: dải "Đang chạy" là của chính key.** Số req/phút,
  số đang xử lý, mốc gọi cuối và vạch nhịp nằm dưới chữ "Chỉ key này" nhưng
  đếm request của mọi key. `/usage/analytics` giờ lọc phần nhịp theo `key_id`
  và `user_id` như phần thống kê; `/usage/live` của trang Tổng quan vẫn là
  toàn hệ.

- **Biểu đồ cột: trục dọc chia đều.** Nhãn trục lấy số lớn nhất nhân 1,08 chia
  bốn rồi làm tròn từng nhãn, nên trục sáu lượt gọi ghi 6 · 5 · 3 · 2 · 0. Bước
  chia giờ là 1, 2 hay 5 nhân lũy thừa của 10 (0 · 2 · 4 · 6). Hàm vẽ trước có
  hai bản chép ở trang quản trị và cổng người dùng, giờ là một bản ở
  `shared.js`.

- **Trang key, tab Tổng quan: tiêu đề "Request gần nhất" đếm đúng.** Tiêu đề
  ghi "50 dòng" trên một bảng chỉ bày mười dòng.

- **Trang Bảng giá mở nhanh hơn: danh sách chưa có giá đếm phần không công
  bằng một câu.** `/pricing/unpriced` đếm lượt phục vụ không công bằng một
  câu cho MỖI model chưa có giá, và `settlements` không có chỉ mục theo model
  nên mỗi câu quét cả bảng. Đo 2026-12-18 trên bản sao 318.323 hàng, 15 model:
  ~1,9 giây cho mỗi lần mở trang hay đổi tab Bảng giá. Giờ một câu lọc đúng
  các model ấy rồi gộp: `Unpriced` còn ~0,38 giây. Cũng là lý do 9 phép kiểm
  của `scripts/uicheck` ở trang Bảng giá đỏ: trang vẽ xong sau 2,2–2,4 giây,
  còn phép kiểm đọc sau 2–2,5 giây.

- **Trang log: ô lọc Model khớp cả tên client gọi lẫn tên model đã phục vụ.**
  Ô lọc chỉ so `model_resolved`, nên gõ một bí danh (ví dụ `deepseek`, trỏ tới
  `deepseek-flash` và `deepseek-v4.1-flash-free`) chỉ ra các lượt chưa model nào
  phục vụ xong, tức toàn lượt hỏng: đo 2026-12-17 trên bản thật, 407 dòng khớp
  `model_resolved = deepseek` (401 hỏng) trong khi các lượt gọi bằng bí danh
  ấy. Giờ ô lọc khớp `model_requested` hoặc `model_resolved`, như bộ lọc của
  trang báo cáo.
- **Tên nhà cung cấp không còn mượn nhãn của một credential.** Nhà cung cấp
  không có tên trong bảng tên máy chủ khai (codex, devin, claude, gemini, kiro)
  thì trang lấy nhãn của credential ĐẦU TIÊN cùng nhà làm tên nhà: dòng thứ hai
  của ô Credential ở trang log ghi cùng một email dưới mọi credential codex, và
  key đã che (`sk******10`) thành tên nhà Claude. Giờ những nhà ấy hiện đúng mã
  nhà cung cấp; Kiro hiện `kiro` thay cho `Kiro Free`.

- **Model nguồn riêng của MKP hiện trở lại trên `GET /v1/models` và `GET /v1/models/{model}` (chuẩn OpenAI).**
  Trước đây hook danh sách model chỉ cắt bớt danh mục của CPA mà không hợp nhất
  model của bốn đường API bổ sung (Embeddings, Rerank, Gemini Live, Decision),
  đồng thời mã khoá mượn ảo `:bm-` lưu trong `model_sources` không có hàng
  trong `upstream_accounts` nên làm ẩn cả những model trùng CPA như
  `gemini-decision-1` sau khi chạy thật. Giờ:
  - Hợp nhất model nguồn riêng đang bật vào phản hồi OpenAI chuẩn kèm `owned_by`
    sạch (không lộ mã nội bộ `mkp-*`), giữ nguyên không chèn vào Codex CLI,
    Grok Shell, Anthropic hay `/v1beta/models`, và gắn header nội bộ
    `X-MKP-Internal-Sync` cùng kiểm tra `Kind` để `host_models` không tự mồi.
  - Giải thành viên sống từ metadata (không giải mã AES-GCM trên đường nóng),
    giữ nhánh gợi ý CPA cho model kép, đồng nhất kiểm tra trạng thái key và chủ
    key với `Authenticate`, và cập nhật lại `first_id`/`last_id` khi lọc danh
    sách Anthropic.
  - Sửa `ModelSources` và `scheduler.candidateMatches` nhận đúng mã khoá mượn
    ảo `:bm-` theo nguồn gốc (giữ cô lập khoá riêng phụ), đồng thời sửa
    `store.OwnServedModels` loại nguồn đã tắt, áp `excluded` và không rò dạng
    `<prefix>/<model>` khi target bị tắt hoặc lỗi.
- **Chặn khoá Cloudflare mà API key chính là Account ID của nó.** 2026-12-08
  một khoá như thế lưu lại nhiều lần: ô API key để trống là giữ khoá cũ, và lần
  lưu nào cũng "thành công". Giờ lưu bị từ chối, nói đúng khoá thứ mấy, cả khi
  khoá ấy là khoá cũ được giữ lại. Khoá đang tắt không chặn việc lưu.
- **Cây mượn khoá: hàng khoá lẻ không còn chữ hoa đậm to.** Hàng khoá (và danh
  sách model) là thẻ `<label>` nằm trong ô form, nên luật nhãn ô (`.ctl label`:
  chữ hoa, đậm 800, 10,5px, `display:block`) áp lên cả hàng: chữ thô hơn hàng
  nhóm và ô tick rớt xuống dòng riêng. Luật giờ chỉ áp nhãn trực tiếp của ô
  (`.ctl>label`); ô tick "Tắt" của hàng khoá và hai ô lọc ở trang Log cũng về
  đúng kiểu `.check`.
- **Decision: địa chỉ chính chủ gửi khoá đúng kiểu, thử đường đúng trước.**
  Nguồn Decision Gemini điền sẵn Base URL Google (gọi thử bằng khoá thật
  2026-12-08): MKP thử 9 đường sai và gửi khoá Google bằng
  `Authorization: Bearer` trước khi tới `/v1beta/decisions`, vì luật "chỉ kiểu
  khoá của nhà ấy" chỉ áp khi địa chỉ lấy từ khoá mượn. Giờ địa chỉ chính chủ
  (Gemini, Cloudflare, ScaleDown, TypeSafe, OpenAI) luôn chỉ dùng kiểu gửi khoá
  của nhà ấy, và Gemini, Cloudflare, ScaleDown thử đường của nhà mình đầu tiên.
  Địa chỉ lạ (cổng trung gian) vẫn dò đủ như trước.
- **Embeddings không còn gọi thử đường riêng của Voyage ở nhà khác.** Lượt gọi
  thử (và lượt gọi đầu của model chưa thử) dò cả `/multimodalembeddings` và
  `/contextualizedembeddings` trên mọi địa chỉ khuôn OpenAI; đo 2026-12-07 trên
  nguồn Cloudflare thật: mỗi model tốn thêm 2 lượt nhận 400 "No route for that
  URI". Giờ hai đường ấy chỉ hỏi ở Voyage và ở địa chỉ lạ (cổng phục vụ khuôn
  Voyage như MongoDB Atlas). Cloudflare `/ai/v1/embeddings` không trả `usage`
  (đo cùng ngày) nên lượt Cloudflare chốt theo ước lượng.
- **Account ID của Cloudflare đi theo từng khoá; khoá gắn với tài nguyên hay
  máy chủ riêng mang địa chỉ riêng.** Trước đây Account ID nằm ở địa chỉ chung
  của nguồn, nên một nguồn chỉ gọi được một tài khoản: token của tài khoản khác
  bị gửi sai tài khoản. Giờ:
  - Mỗi khoá có thể mang địa chỉ riêng (bảng mới `extra_source_key_bases`,
    không nâng bậc lược đồ, lùi bản không cần khôi phục tệp dữ liệu).
    Cloudflare bắt buộc Account ID ở từng khoá; Foundry, TEI, tương thích
    OpenAI và *Khác* có địa chỉ riêng tuỳ chọn.
  - Gọi, gọi thử, lấy danh sách model, cây mượn khoá đều dùng địa chỉ của từng
    khoá; khoá mượn giữ địa chỉ của chủ nó. Khoá Cloudflare của nhiều tài khoản
    trong `config.yaml` của CPA là một nhóm, mượn chung được.
  - Decision: đường gọi dò bằng một khoá được dời sang gốc của khoá khác, không
    dò lại.
  - Nguồn Cloudflare cũ ghi Account ID ở địa chỉ nguồn vẫn chạy; mở form thì
    Account ID ấy tự về từng khoá.
- **Bốn tab API bổ sung cùng một bảng nhà cung cấp, đủ loại API của từng nhà.**
  Trước đây ô Nhà cung cấp mỗi tab một danh sách (Cohere chỉ ở Rerank, Cloudflare
  thiếu ở Rerank), và cây mượn khoá ẩn hẳn nhóm khoá không hợp với tab, nên khoá
  Cohere thêm ở Rerank không thấy ở Embeddings. Giờ:
  - Cả bốn tab cùng một danh sách theo cùng thứ tự; nhà không có loại API của
    tab hiện mờ kèm lý do ("Cohere không có Gemini Live"). Nhóm khoá không dùng
    được cũng hiện mờ kèm lý do trong cây mượn khoá, xếp cuối.
  - **Cohere Embeddings**: gọi `/compatibility/v1/embeddings` khuôn OpenAI (đo
    bằng khoá thật 2026-12-07: 200, khai `prompt_tokens`, không cần
    `input_type`); danh sách model lấy ở `/v1/models?endpoint=embed` (7 model).
    Khoá của nguồn Rerank Cohere mượn lại được ở Embeddings.
  - **Cloudflare Rerank**: khuôn mới `cloudflare` gọi
    `.../ai/run/@cf/baai/bge-reranker-base` với `{query, contexts:[{text}],
    top_k}`, đọc `{result:{response:[{id, score}]}}` theo schema chính chủ;
    chốt tiền theo ước lượng vì Workers AI không khai token. Danh sách model lọc
    task "Text Classification" và tên có "rerank".
  - Khoá Cloudflare mượn từ nguồn tab khác tự đổi gốc theo loại API: trước đây
    nguồn Decision mượn khoá của nguồn Embeddings Cloudflare gọi
    `.../ai/v1/run/...` và luôn hỏng.
- **Quét lại danh mục giờ làm tươi cả Gemini Live.** Nút quét lại danh mục của
  trang quản trị, và lượt chạy ngay sau khi đổi đường dẫn `config.yaml`, làm
  tươi Embeddings và Rerank nhưng quên Live: thêm một khoá Gemini có model Live
  vào `config.yaml` rồi bấm quét lại thì tab Gemini Live vẫn đứng nguyên tới lần
  khởi động sau (hoặc tới khi bấm quét trong chính tab ấy). Hai chỗ làm tươi giờ
  gọi chung một hàm cho cả ba đường.
- **Khoá mượn gọi đúng nhà của khoá, đúng kiểu gửi khoá** (cả bốn đường API bổ
  sung). Trước đây nguồn mượn khoá chỉ lấy chuỗi khoá, còn địa chỉ và khuôn của
  khoá bị bỏ: nguồn Decision mượn khoá Gemini mà để trống Base URL bị lặng lẽ ghi
  địa chỉ TypeSafe và gửi khoá Google lên đó bằng `Authorization: Bearer` (đo
  2026-12-07 bằng máy chủ giả). Giờ:
  - Để trống Base URL mà mượn khoá thì nguồn gọi **địa chỉ của khoá mượn** (kể cả
    mặc định của CPA khi khối để trống `base-url`, ví dụ Gemini là
    `https://generativelanguage.googleapis.com`), theo **khuôn** của khoá mượn
    (Embeddings mượn khoá Gemini thì dùng khuôn `gemini`) và **chỉ kiểu gửi khoá
    của nhà ấy** (`x-goog-api-key` cho Gemini), không dò kiểu khác. Điền Base
    URL thì vẫn ghi đè như trước. Rerank không cần Base URL khi đã mượn khoá.
  - Một nguồn chỉ mượn khoá của **một** nhà cung cấp (một nhóm credential CPA
    cùng địa chỉ, hoặc một nguồn MKP); trộn bị từ chối khi lưu và khi lấy danh
    sách model.
  - Cây mượn khoá của mỗi tab bỏ các nhóm **biết chắc** không phục vụ loại API
    ấy (khoá ở địa chỉ chính chủ của Gemini không hiện ở Rerank, của Anthropic
    không hiện ở đâu); nhóm chưa biết (OpenAI-compatible, cổng trung gian) vẫn
    hiện. Mỗi nhóm hiện địa chỉ thật nó sẽ được gọi.
  - Bảng hồ sơ nhà cung cấp dùng chung (`internal/extraprov/profiles.go`) là chỗ
    duy nhất nói địa chỉ, kiểu gửi khoá và loại API của Gemini, Cohere, Voyage,
    Jina, OpenAI, TypeSafe, ScaleDown, Anthropic, xAI và các mẫu tự host.
  - Nguồn Decision không mượn khoá mà để trống địa chỉ vẫn là TypeSafe như cũ.
- **Lấy danh sách model đọc hết trang và lọc đúng loại API.** Danh sách của
  Google mặc định chỉ 50 model một trang, và mọi model Live, `gemini-embedding-2`
  và `gemini-decision-1` nằm ở trang 2 (đo 2026-12-07), nên nút "Lấy danh sách
  model" của Live, Embeddings và Decision đều thiếu model. Giờ:
  - Gemini hỏi `pageSize=1000` và theo `nextPageToken`; Cohere hỏi
    `/v1/models?endpoint=<rerank|embed>` và theo `next_page_token` (tối đa 20
    trang).
  - Model Gemini được lọc theo phương thức của loại API: `bidiGenerateContent`
    (Live), `embedContent` (Embeddings), `createDecision` (Decision); model
    không khai phương thức nào (`genie-4`) bị bỏ. Model Cohere lọc theo
    `endpoints`.
  - Đường gõ khoá tay của Decision đọc danh sách Gemini đúng khuôn (trước đây coi
    mọi model là model quyết định và hỏi `/v1/models`, nơi Google không có model
    quyết định), hỏi `/v1beta/models` trước với địa chỉ của Google.
  - Gợi ý từ bảng giá có cho Decision (model `decisions`/`evaluation`, theo nhà).
- **Ô Nhà cung cấp ở bốn form nguồn** (Embeddings, Rerank, Gemini Live, Decision):
  chọn một nhà thì điền Base URL và giao thức; cây mượn khoá chỉ cho một nhóm và
  hiện địa chỉ thật của nhóm.
- **Cloudflare Workers AI** (Decision, Embeddings) theo đúng cách 9router,
  LiteLLM, new-api và one-api làm: chỉ hỏi **API token + Account ID**, địa chỉ tự
  dựng (`.../accounts/<id>/ai` cho Decision, `.../ai/v1` cho Embeddings), Account
  ID sai hay thiếu thì từ chối lưu. Danh sách model lấy từ
  `GET .../ai/models/search` đúng như wrangler (50 mục một trang, lọc task
  "Text Embeddings"; Decision là Clef và `typesafe/jev`); không lấy được thì dùng
  danh sách có sẵn và nói rõ lý do (khoá bị từ chối kèm lời của Cloudflare).
  Rerank của Cloudflare (`{query, contexts}`) chưa có khuôn nên không khai.
- **Danh sách model từng nhà đúng loại** (đo bằng khoá thật 2026-12-07): Jina bỏ
  tiền tố `jina-ai/` và tách reranker (9) với embeddings (16); OpenAI lọc
  `text-embedding-*` và `gpt-6-luna` (Decision); ScaleDown dùng `classify`,
  `classify-1` và không gửi yêu cầu; Foundry ghi rõ phải gõ tên deployment; xAI
  rời ô chọn vì chưa có gì chứng minh dùng được. Đường liệt kê bị từ chối khoá
  thì trang nói thẳng, không chỉ "HTTP 400".

## 1.3.0

Từ 1.2.0: 12 PR. Lược đồ dữ liệu 18 → 22, tự nâng bậc lúc khởi động.
Nâng bậc là một chiều: lùi về 1.2.0 thì phải phục hồi cả tệp dữ liệu đã sao lưu
trước khi nâng.

### Tính năng mới

- **Rerank**: MKP tự phục vụ `POST /v1/rerank` và
  `POST /v2/rerank` trên cổng người dùng, bằng nguồn riêng của MKP hoặc mượn
  khoá từ credential của CPA (`openai-compatibility:<tên>`, `claude` khai
  `BaseURL`) và các nguồn API bổ sung khác.
  - Hỗ trợ ba giao thức nhà cung cấp (`cohere`, `voyage`, `tei`), tự dò đa giao
    thức khi mục tiêu chưa có dấu (`StatePending`), và chuẩn hoá đường dẫn tránh
    lặp `/v1/v1/rerank` hoặc đổi Cohere `/compatibility/v1` sang `/v2/rerank`.
  - Nhận ba khuôn trình khách (`/v1/rerank`, `/v2/rerank`, Voyage SDK), tự ghép
    văn bản `document` từ bộ nhớ khi `return_documents: true` (có kiểm biên chỉ
    số), sắp kết quả giảm dần theo điểm và cắt theo `top_n`, khử cả IPv4 và IPv6
    trong chuỗi lỗi kết nối.
  - Thêm tab thứ tư "Rerank" ở trang API bổ sung, hỗ trợ xoay khoá mã hoá trong
    `mkpctl rotate-encryption-key` và bổ sung 4 bất biến vào `verify-prod` (tổng
    36 bất biến). Lược đồ 21 → 22.
- **Danh sách model của key chỉ gồm model chạy được**: `/v1/models` (và
  dạng gemini, Codex) giờ lọc cho MỌI key, không chỉ key khai danh sách model.
  Model hiện khi key được phép gọi nó, có đường trả tiền (một gói trên key phục
  vụ được nó, hoặc key bật trừ ví), và trên đường ấy còn credential phục vụ
  model đó mà key được dùng (nhà cung cấp cho phép, credential gán cho key,
  nguồn được dùng và credential gán của gói, dòng theo nguồn). Thứ tạm thời
  KHÔNG làm model biến mất: hạn mức đang hết, trần trên nguồn, credential
  cooldown hay vừa lỗi 503. Model mà mọi credential đã bị gỡ hay bị tắt thì ẩn;
  model chưa có bằng chứng nguồn nào thì giữ. Key không gói và không trừ ví, hay
  key hết hạn, thì không còn model nào.
- **Bản đồ nguồn của model** (bảng mới `model_sources`): máy chủ không cho
  plugin biết model chạy trên credential nào (`/v1/models` chỉ ghi một nhà cung
  cấp mỗi model), nên MKP gom từ tập ứng viên của mỗi lượt chọn credential và từ
  sổ request (cả bí danh lẫn tên đã giải), xả mỗi phút; lượt đầu sau khởi động
  đọc lại 30 ngày sổ.
- **Giới hạn riêng cho key khi gắn gói có sẵn**: ô "Gắn thêm gói" (và hộp
  tạo key) chọn gói có sẵn thì hiện khối "Giới hạn riêng cho key này": các dòng
  hạn mức theo model và theo nguồn thêm vào CHÍNH gói đó trên key, chạy theo
  phép VÀ với dòng của gói (vd gói 100M token, riêng opus tối đa 20M). Gói trong
  danh mục không đổi. Gói đã gắn có nút "Thêm giới hạn" trên thẻ gói (API mới
  `POST /keys/packages/lines`). Dòng riêng trùng dòng của gói, sai kiểu chu kỳ,
  hay trỏ nguồn không có thì bị từ chối 400.
- **Model và nguồn của dòng hạn mức chọn từ danh sách**: cột "Model áp
  dụng" mở bộ chọn model CPA đang phục vụ (thêm được mẫu `claude-*`), cột "Nguồn
  áp dụng" mở cây nhà cung cấp / credential và chọn được nhiều mục; thôi gõ tay.
- **Phạm vi nguồn, nguồn được dùng, trần trên nguồn**: nguồn là cả một nhà
  cung cấp hoặc đúng một credential.
  - Mỗi dòng hạn mức có cột "Nguồn áp dụng": dòng chỉ tính khi lượt chạy trên
    nguồn đó, nên khai được "100$ tổng, trong đó 20$ trên tài khoản dùng chung".
    Dòng nguồn đầy chỉ loại nguồn của nó.
  - Gói (trong danh mục và gói admin tự đặt) có "Nguồn được dùng": lượt chỉ chạy
    trên các nguồn ấy. Là nội dung gói.
  - Trang Bảng giá › Credential có khối "Trần trên nguồn": trần token, request
    hoặc credit (giá gốc, trước hệ số key) trong cửa sổ trượt, tính chung mọi
    key. Chạm trần thì nguồn bị loại khỏi danh sách chọn; mọi nguồn chạm trần
    thì từ chối `source_cap_reached`.
  - Gán credential cho key và gán credential cho gói (kèm trần riêng mỗi người
    mua / chung cả đợt bán) GIỮ NGUYÊN và chạy cùng các phép trên: lượt của gói
    chỉ đi trên giao của credential đã gán và nguồn được dùng. Lược đồ 19 → 20.
- **Phạm vi model cho dòng hạn mức và thi hành RPM của gói**:
  - Mỗi dòng hạn mức (của gói trong danh mục hoặc gói admin tự đặt trên key) có
    cột "Model áp dụng". Trống là mọi model; ghi tên hoặc mẫu (`claude-opus-*`)
    thì dòng chỉ tính cho các model đó, nên khai được "100M token tổng, trong đó
    20M cho opus". Dòng của model khác đầy không chặn lượt này; nhóm không có
    dòng nào cho model của lượt thì không phục vụ lượt ấy. Đổi phạm vi là đổi
    nội dung gói (sinh gói mới). Lược đồ 18 → 19.
  - RPM của gói được thi hành: trước đây chỉ ghi lúc bán mà không gate nào đọc.
    Giờ mỗi gói trên key đếm số lượt mỗi phút riêng; hết lượt thì rơi xuống gói
    kế, không còn gói nào thì 429 `rate_limited`.
- **Gắn gói có sẵn từ trang quản trị giống hệt khi user mua**: gắn thêm
  vào key và tạo key kèm gói giờ chỉ gửi mã gói; máy chủ dựng các dòng hạn mức,
  danh sách model, rpm và hạn dùng từ chính gói trong danh mục, bằng đúng hàm
  của đường mua (`plans.FromPackage`). Bản trước trang quản trị tự chép các dòng
  trong trình duyệt và API không nhận model hay rpm, nên gói admin gắn vào mất
  cả hai. Gói chưa khai dòng hạn mức nào thì không gắn được (400).
- **Bảng model kiểu CPA**: form nguồn Decision và nguồn Embedding nhập
  model bằng bảng, mỗi hàng một tên gửi nhà cung cấp và một bí danh tùy chọn
  (tên khách gọi), có nút thêm và bỏ hàng, thay cho ô chữ với cú pháp
  `tên = bí danh`. Hai nguồn Decision đặt cùng một bí danh thì khách gọi tên ấy
  được chia theo Ưu tiên. Máy chủ từ chối hàng có bí danh mà thiếu tên model;
  nguồn Embedding so trùng tên khách gọi không phân biệt chữ hoa, như phía phục
  vụ.

### Tính tiền và đếm token

- **Còn hạn mức thì cho chạy**: cổng nhận chỉ hỏi mọi dòng của gói còn chỗ
  (đã dùng < trần) hay không, không giữ trước theo ước tính nữa. Lượt đã nhận
  được tính trọn lúc chốt, kể cả khi vượt trần; phần vượt hiện ngay trên dòng
  ("Vượt …") và lượt kế bị chặn. Không còn tràn phần thiếu sang gói kế hay ghi
  nợ. Bản trước giữ trước một con số ước lượng lệch xa thật (tới 15$ cho một
  lượt trung bình 0,31$), nên key còn hạn mức bị từ chối oan. Ví vẫn giữ trước
  như cũ, vì ví trả trước không xuống âm được. Lượt đang chạy lúc nâng bản mang
  phần giữ chỗ kiểu cũ được hoàn đúng phần đã giữ rồi mới tính.
- **Đơn giá theo lượt gọi (`per_call_credit`) và bảng giá nguồn riêng**: thêm cột `pricing_base.per_call_credit` tính theo micro-credit mỗi lượt
  (lược đồ 20 → 21), đọc `input_cost_per_query` của LiteLLM cho model rerank và
  bỏ phép nhân thừa 1.000.000× ở giá lượt. Bảo toàn `SearchUnits` qua
  `tokens.Reconcile`, gói `request` luôn trừ 1 lượt ở `money.chargeOf`, nhận
  diện rerank trước embedding, hiển thị giá lượt trên trang quản trị theo
  `per_call_credit > 0`, và gộp các model của nguồn riêng (`OwnServedModels`)
  vào bảng giá quản trị mà không chèn vào `GET /v1/models` của CPA.

### Ổn định

- **API bổ sung (`Embeddings`, `Gemini Live`, `Decision`) và cổng người dùng**:
  - So khớp tên model không phân biệt chữ hoa và đồng bộ quy tắc `inTargets`
    trên cả `Embeddings` lẫn `Rerank` để khi tắt lẻ một model của nguồn riêng
    thì cổng chặn ngay (`model_not_served`), không rơi xuống ứng viên dự phòng
    hay lọt vào `OwnServedModels`.
  - `Gemini Live`: hoàn phần giữ chỗ khi `turnComplete` thiếu `usageMetadata` và
    kiểm lại phạm vi gói từ lượt thứ hai trở đi (hoàn giữ chỗ trước khi đóng mã
    `1008`).
  - `Decision`: tách phần JSON sạch cho `request_excerpt` với thân multipart và
    giữ `ImageTokens` qua `PreMeasured`.
  - Nâng thời gian chờ cho đường dài (`portal` `WriteTimeout: 120s`, gọi nhà
    cung cấp `90s`); `CloseOrphans` lúc khởi động đóng mọi request khác `count`
    (kể cả `rerank`) và hoàn phần giữ chỗ.
- **Tắt "Gán credential cố định cho key này" lưu được, và giữ danh sách**:
  tắt công tắc từng ẩn cả nút Lưu của khối "Credential được gán", nên trạng thái
  tắt không bao giờ lưu được. Nút Lưu giờ luôn hiện. Lưu ở trạng thái tắt giữ
  mọi credential đã gán kèm trần với `enabled=false` thay vì xoá sạch như mã cũ,
  nên bật lại là dùng tiếp đúng danh sách cũ. Bộ chọn credential vốn coi key
  không có ràng buộc nào đang bật là key không gán, nên định tuyến không đổi.
  `/keys/bindings` chỉ đòi credential còn trong danh mục với hàng đang bật. Số
  đếm trên tab và ở Tổng quan chỉ tính credential đang bật.
- **Sửa bộ chọn model**: gõ mẫu có `*` rồi Enter từng lỗi JavaScript và
  không thêm được gì (phép tìm mục trùng quét cả ô lọc, mà ô lọc chứa đúng chuỗi
  vừa gõ). Lỗi có ở mọi bộ chọn model, kể cả tab Giới hạn của key.
- **Dọn gói chờ xoá theo cả nhóm**: bản trước xoá từng dòng đã cạn, nên
  grant nhiều dòng mất đúng dòng đang chặn rồi phục vụ tiếp bằng các dòng còn
  lại.

### Tương thích CPA

- Đã chạy trên CPA 8.1.2.

### Lưu ý khi dùng

- **Bản phát hành này vẫn tạm chỉ có tệp cho linux/amd64.** Bước dựng chạy trên
  runner tự host (amd64, không có trình biên dịch C chéo), giống bản 1.2.0.

## 1.2.0

Từ 1.1.0: 56 PR. Lược đồ dữ liệu 12 → 18, tự nâng bậc lúc khởi động.
Nâng bậc là một chiều: lùi về 1.1.0 thì phải phục hồi cả tệp dữ liệu đã sao lưu
trước khi nâng.

### Tính năng mới

- **Embeddings**: MKP tự phục vụ `/v1/embeddings` trên cổng người
  dùng, bằng credential của CPA hoặc nguồn riêng của MKP. Có khuôn input chung,
  Gemini nhận được ảnh và tệp, giao thức dò theo từng model.
- **Gemini Live**: MKP tự phục vụ WebSocket `BidiGenerateContent`, vì CPA
  không có đường này. Mỗi lượt hỏi đáp tính là một request. Trang quản trị gộp
  hai đường vào trang "API bổ sung".
- **Decision / System One**: MKP tự phục vụ `POST /v1/systemone` cho Jev và
  các model quyết định, vì CPA không có lối gọi này. Nguồn khai ở tab "Decision"
  của trang API bổ sung, mượn khoá của một credential CPA (ví dụ khối OpenCode)
  hoặc dùng khoá riêng. Tính tiền theo token vào và ra nhà cung cấp khai.
  Form nguồn lấy được danh sách model của nhà cung cấp để tick chọn, kèm giá
  niêm yết và trạng thái giá MKP.
  Địa chỉ gốc theo chuẩn `TYPESAFE_BASE_URL` (mặc định `https://api.typesafe.ai`);
  MKP tự thử các đường gọi và đường liệt kê model đã biết rồi lưu đường chạy được
  cho từng nguồn. Đã đo danh sách thật của OpenRouter, Vercel, Venice, AI/ML
  API và OpenCode. Cổng nhận thân nén zstd/gzip, thân multipart có ảnh, trần
  32 MiB và hai tiêu đề TypeSafe-Danger-Zone như API chính chủ, trả
  `X-TypeSafe-Request-Id`. Tự dò thêm khuôn thân và tiêu đề khoá: gọi được
  Microsoft Foundry, ScaleDown, Cloudflare Workers AI (Jev và Clef), Google Gemini
  Decisions và OpenAI Decisions, plugin dịch hai chiều về khuôn System One.
- **Đăng nhập Telegram**: một nút cho đăng nhập, đăng ký và gắn
  tài khoản. Hiện @username thay cho mã số. Mã giới thiệu bắt buộc ở cả đường
  Telegram.
- **Gói gắn credential**: gói ghim được credential. Scheduler chọn
  giống máy chủ trong tập credential đã thu hẹp.

### Tính tiền và đếm token

- Một lần tính cho mọi gói: gói token trừ token × hệ số, gói lượt luôn trừ
  1. Bảng giá hiện hệ số.
- Đếm token một đường: thân request không tính tệp gửi dạng data
  URI. Embeddings chỉ đo phần chữ của input.
- Giá nền là giá của chính model: nhiều nhà cung cấp cùng tên thì lấy
  trung vị. Tự map giá xét hạng model.
- Ghi kết quả của lượt đếm token. Đơn hàng giữ tên gói lúc mua.

### Ổn định

- Hồ kết nối không còn tự khoá: các đường không xin thêm kết nối
  trong lúc đang giữ khoá ghi.
- Model của nguồn riêng không còn bị cổng nhận chặn bằng `model_not_served`. Cổng chỉ tin danh sách model của CPA, nên model của nguồn embedding
  riêng (như Voyage) chưa từng gọi được.
- Trang quản trị không chiếm hồ kết nối nữa.
  - Nhịp 3 giây của trang Tổng quan hỏi tuyến nhẹ `/usage/live`.
  - Mọi nhịp tự động chờ lượt trước rồi mới gửi tiếp, và nghỉ khi tab bị ẩn.
  - Lời gọi của màn hình giữ tối đa 2 trên 4 kết nối; quá 10 giây thì trả
    503 "bận".
- Request chat mà CPA im lặng quá 1 giờ được tự chốt theo số liệu đã gom.
  Trước đây chúng treo tới lần khởi động sau, kèm phần giữ chỗ hạn mức.
- `request_view` không còn gộp lại cả bảng `settlements` ở mỗi câu hỏi.
  Kết quả giống hệt bản cũ.
  - Hai mươi request gần nhất: 0,65 s → 1 ms.
  - Thống kê 1 ngày: 1,42 s → 0,24 s.
- `verify-prod`: phép đối chiếu sổ hạn mức không còn chạy theo bình phương số
  dòng sổ (trước quá 25 phút, nay 0,24 giây).

### Tương thích CPA

- Đọc `config.yaml` của CPA ở cả khuôn cũ lẫn khuôn CPA 8, và tự tìm tệp ấy.
- Theo thay đổi của CPA 8.0.29: mã request hiện 8 ký tự cuối, không lưu
  key gốc của CPA.
- `deploy-plugin` kiểm bản đang chạy theo bản shadow của CPA.
- Đã chạy trên CPA 8.0.42.

### Giao diện

- Trang người dùng: menu điện thoại, kiểm key khi đã đăng nhập, đủ thông tin
  key.
- Sửa nhiều lỗi nhỏ ở tên gọi khác, ghi chú, bảng phiên, hạn dùng gói và đơn
  hàng của gói đã xoá.
- Lượt điều hướng cũ không đè trang của lượt mới.

### Lưu ý khi dùng

- **Giá âm thanh của Gemini Live đang tính theo giá chữ.** Bảng giá chỉ có một
  giá vào và một giá ra cho mỗi model. litellm khai cho `gemini-3.8-live`: chữ
  0,75 / 4,5 USD mỗi triệu token, âm thanh 3 / 12 USD. Một phiên nói chuyện vì
  thế bị thu thiếu khoảng 2–4 lần. Ghi chú của mỗi dòng chốt Live có số token
  TEXT/AUDIO để đối chiếu sau.
  - Muốn thu đúng ngay bây giờ: đặt giá admin riêng cho model Live trong Bảng
    giá.
- **Bản phát hành này chỉ có tệp cho linux/amd64.**
- **CPA có thể sập vì bộ nhớ hỏng khi nạp nhiều plugin Go cùng lúc.** Từ
  2026-09-15 tới 2026-11-23, máy chủ của tác giả gặp 8 lần như vậy (một lần mỗi
  khoảng 9 ngày). Plugin chạy dạng `.so` c-shared, mỗi plugin mang một runtime
  Go riêng trong tiến trình CPA.
  - Mỗi lần hỏng một kiểu khác nhau, và hỏng ở cả runtime của CPA lẫn runtime
    của plugin khác (jshandler).
  - Chưa chứng minh được thành phần nào ghi hỏng bộ nhớ. Lớp cgo của MKP chép dữ
    liệu vào và ra, không giữ con trỏ nào qua lời gọi.
  - systemd tự khởi động lại CPA sau khoảng 10 giây. Request đang chạy lúc đó bị
    cắt và được đóng lúc khởi động với 0 đồng.
