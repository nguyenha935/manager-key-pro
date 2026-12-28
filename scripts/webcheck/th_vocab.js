// TỪ VỰNG TIÊU ĐỀ BẢNG — DANH SÁCH ĐÓNG, dùng chung cho CẢ HAI trang.
//
// Mọi <th> trong trang admin và trang user phải là một tên trong VOCAB. Tên lạ
// là ĐỎ.
//
// VÌ SAO PHẢI LÀ DANH SÁCH CHO PHÉP, KHÔNG PHẢI DANH SÁCH CẤM:
//
// Bản trước cấm 12 nhãn viết tắt đã sửa ('Khi', 'NCC', 'Req', 'In/Out',
// 'Latency', 'Quota', 'Mã GT', 'Ai', 'Tầng sâu nhất', 'Thành / Lỗi',
// 'Gần nhất', 'Tạo lúc'). Nó chặn đúng 12 chuỗi đó và KHÔNG chặn cái thứ 13.
// Đo trên chính hai file này: 17 bảng mọc ra 57 tên khác nhau, trong đó
//
//   - 4 tiêu đề gọi tên thứ KHÔNG nằm trong ô: 'Giá admin' đứng trên một cái
//     nút, 'Nguồn' đứng trên vai trò user, 'Số dư' đứng trên balance_after ở
//     CẢ hai trang;
//   - 5 chỗ là câu cắt cụt chứ không phải danh từ: 'Giá đến từ', 'Lượng đã
//     dùng', 'Gọi gần nhất', '% tổng';
//   - cùng một khái niệm mang hai tên: 'Thời gian' ×4 cạnh 'Thời điểm'.
//
// Không nhãn nào trong số đó nằm trong danh sách cấm, nên cổng cũ xanh suốt.
//
// VÌ SAO KIỂM TĨNH, KHÔNG QUA HARNESS RENDER: đây là phép kiểm trên VĂN BẢN của
// trang, không cần chạy hàm nào. Đặt ở đây thì một danh sách phủ được cả hai
// trang — trước đó phép kiểm chỉ chạm trang admin, nên 'Số dư' sai ở trang user
// không ai thấy.
//
// BỐN QUY TẮC đặt tên, để thêm tên mới có căn cứ chứ không tuỳ ý:
//
//  1. Tiêu đề là DANH TỪ hoặc ngữ danh từ — không bao giờ là câu hay động từ.
//     'Giá đến từ' → 'Nguồn giá'.
//  2. Một khái niệm một tên. Hai CÂU HỎI khác nhau thì được khác tên:
//     'Username' (danh tính) và 'Người mua' (vai trò trong đơn) là hợp lệ;
//     'Thời gian' cạnh 'Thời điểm' cho cùng một mốc thời gian thì không.
//  3. Tiêu đề nói đúng thứ TRONG Ô. Cột chứa nút tên là 'Hành động', không phải
//     tên của dữ liệu mà nút đó sửa.
//  4. Thuật ngữ kỹ thuật giữ tiếng Anh khi tiếng Việt không có từ dùng thật:
//     Model, Credential, Key, Token. Không dịch nửa vời.
//
// Ô hai dữ kiện được đặt tên bằng dấu '·' cho CẢ HAI ('Kênh · Vai trò'), chứ
// không lấy một nửa làm tên rồi bỏ nửa kia.
//
// 'Kết quả' và 'Trạng thái' cùng tồn tại CÓ CHỦ ĐÍCH: 'Kết quả' là kết cục của
// một SỰ KIỆN đã xong (request, attempt), 'Trạng thái' là tình trạng hiện thời
// của một THỰC THỂ (key, user, credential, đơn). Đừng gộp.
//
// Thêm bảng mới mà cần tên mới: thêm vào VOCAB và nói được nó theo quy tắc nào.
// Đừng nới cổng bằng cách bỏ tên ra khỏi phép kiểm.
'use strict';
const fs = require('fs');

const VOCAB = [
  // Ba tên của bảng hoa hồng trên trang người dùng. Bảng đó trả lời ba câu
  // khác nhau về cùng một dòng thưởng, nên ba tên chứ không một.
  'Người giới thiệu',      // quy tắc 3: ô chứa NGƯỜI, không phải mã
  'Tầng giới thiệu',       // quy tắc 1: 'Tầng' một mình mơ hồ
  'Số tiền nạp',           // quy tắc 3: số tiền nạp đã sinh ra khoản thưởng này
  // --- Tên thêm ở bản viết lại ---
  //
  // Bảng dịch mã lỗi và bốn khoản token là hai thứ bản trước không có màn hình
  // riêng, nên phần lớn tên dưới đây là tên của khái niệm mới chứ không phải
  // tên khác cho khái niệm cũ. Mỗi tên kèm quy tắc mà nó theo.
  //
  // Quy tắc 3, nói đúng thứ TRONG Ô, là quy tắc bị phạm nhiều nhất khi viết
  // nhanh: 'Thu từ ví' và 'Thu từ gói' là hai cột riêng vì một lượt có thể thu
  // từ cả hai nguồn, và gộp lại thành 'Đã thu' sẽ giấu mất chuyện đó.
  'Loại dòng chốt',        // quy tắc 3: ô chứa loại của DÒNG CHỐT, không phải loại request
  'Token không phân loại', // quy tắc 1 và 3: phần tổng không quy được về khoản nào
  'Nguồn số liệu',         // quy tắc 1: 'Nguồn số' là câu cắt cụt
  'Thu từ ví',             // quy tắc 3: hai nguồn thu là hai cột riêng
  'Thu từ gói',
  'Chưa thu',              // quy tắc 3: phần tiền không thu được, khác 'Chi phí'
  'Thời điểm chốt',        // quy tắc 2: cùng gốc 'Thời điểm', khác câu hỏi
  'Thời điểm gọi',
  'Thời điểm nhận',
  'Cách ghép',             // quy tắc 1: 'Ghép bằng' là ngữ động từ
  'Độ lệch',               // quy tắc 1
  'Dạng phản hồi',         // quy tắc 1: 'Dạng' một mình không nói được dạng của gì
  'Tên gọi',               // quy tắc 1: 'Tên' một mình mơ hồ với 'Username'
  'Chủ sở hữu',            // quy tắc 1 và 2: khác 'Người mua' vì khác câu hỏi
  'Giới hạn',              // quy tắc 3: ô gom các trần của key
  'Tràn sang ví',          // quy tắc 3: cờ cho phép tính tiếp vào ví
  'Vai trò',
  'Lần đăng nhập cuối',    // quy tắc 2: cùng khuôn với 'Lần gọi cuối'
  'Khoá đến',              // quy tắc 3: mốc hết khoá, không phải cờ khoá
  'Tham chiếu',            // quy tắc 4: mã giao dịch bên ngoài
  'Hiện bán',              // quy tắc 3: gói có nằm trên quầy hay không
  'Số lần chặn',           // quy tắc 1
  'Tên đã tra',            // quy tắc 3: danh sách tên hệ đã thử khi tìm giá
  'Tên gọi khác',          // quy tắc 1: thay cho 'alias'
  'Model đích',            // quy tắc 4: đích của một tên gọi khác
  'Ghi cache',             // quy tắc 2: cùng cặp với 'Đọc cache' đã có
  'Nguồn phát hiện',       // quy tắc 1: credential thấy được từ những nguồn nào
  'Người dùng',            // quy tắc 2: khác 'Username' vì đây là MÃ người dùng
  'Hold',                  // quy tắc 3: thuật ngữ chuyên môn giữ nguyên tiếng Anh, như cooldown và stream
  'Xuất xứ',               // quy tắc 1: hàng tên gọi khác do ai sinh ra, người vận hành hay lượt tự map
  'Request miễn phí',      // quy tắc 1: số request đã phục vụ không công của một model chưa có giá
  'Token miễn phí',        // quy tắc 2: cùng cặp với hàng trên, đo bằng token
  'Lần gặp cuối',          // quy tắc 2: khác 'Lần gọi cuối' vì đây là lần cổng vào GẶP tên model
  // Trang API bổ sung (Embeddings, Gemini Live): plugin tự gọi nhà cung cấp,
  // nên nó có những câu hỏi mà đường chat (máy chủ gọi) không có.
  'Giao thức',             // quy tắc 3: ô chứa giao thức plugin dùng để gọi (OpenAI /embeddings, Gemini)
  'Cách nhận biết',        // quy tắc 1: vì sao model được coi là embedding hay model Live; 'Nhận ra vì' là ngữ động từ
  'Loại khối',             // quy tắc 1 và 3: loại khối credential trong config.yaml của CPA
  'Số model',              // quy tắc 1: số model một loại khối khai
  'Số model embedding',    // quy tắc 2: cùng gốc 'Số model', khác câu hỏi
  'Số model rerank',       // quy tắc 2: cùng gốc 'Số model', khác câu hỏi
  'Endpoint',              // quy tắc 4: base URL của nguồn embedding riêng; 'endpoint' giữ tiếng Anh theo GLOSSARY
  'Cách chọn · Cooldown',  // quy tắc 1 và 3: ô mang hai dữ kiện của một combo, cách nó chọn model và số giây cooldown
  'Kết quả gọi thử',       // quy tắc 3: kết cục của lần gọi thử gần nhất một nguồn Decision (một SỰ KIỆN, nên 'Kết quả' chứ không 'Trạng thái'); cột 'Trạng thái' cạnh nó là tình trạng bật/tắt của nguồn

  'API key · Tài khoản', 'Biến động', 'Chi phí', 'Chi tiết', 'Chu kỳ', 'Credential',
  'Endpoint · Nhà cung cấp', 'Ghi chú', 'Giá', 'Giới thiệu', 'Gói', 'Gói đang dùng',
  'Hành động', 'Hạn mức',
  'Hệ số', 'IP', 'Key', 'Kênh', 'Kênh · Vai trò', 'Kết quả',
  'Loại đơn', 'Lý do', 'Lượt gọi', 'Lượt thứ',
  'Lần gọi cuối', 'Lỗi', 'Model', 'Mã lỗi', 'Nguồn giá', 'Ngày tạo',
  'Người mua', 'Người nhận', 'Người thực hiện', 'Nhà cung cấp', 'Phạm vi', 'Số dư sau',
  'Số dư ví', 'Số lượt thưởng', 'Thời hạn', 'Thời điểm', 'Thứ tự',
  'Token vào / ra', 'Trạng thái', 'Tầng giới thiệu sâu nhất', 'Tổng thưởng', 'Tỷ lệ dùng',
  'Tỷ trọng', 'Thiết bị', 'Phiên', 'Username', 'Đại lượng đo', 'Đọc cache', 'Đối tượng',
  'Độ trễ', 'Ưu tiên',
  // Bảng ba nguồn số trong modal chi tiết: ô chứa TÊN NGUỒN của con số (nhà cung
  // cấp khai, plugin đếm, máy chủ gửi) — quy tắc 3.
  'Nguồn số',
  // --- Bản v1: một bảng log 24 cột dùng chung cho mọi màn hình ---
  //
  // Tên cột ngắn vì bảng có tới 24 cột và mỗi trang bật một bộ riêng; tên dài
  // làm bảng tràn ngang trước khi hết cột. Cùng một bộ tên này hiện ở Tổng quan,
  // Log, trang key và trang người dùng, nên quy tắc 2 (một khái niệm một tên)
  // được giữ bằng chính việc dùng chung một danh sách cột.
  'User',                  // quy tắc 4: tên đăng nhập của chủ key, giữ như cột SQL user_name
  'TTFT',                  // quy tắc 4: thời gian tới khung đầu, không có từ Việt dùng thật
  'Token/s',               // quy tắc 4: tốc độ sinh chữ
  'Vào',                   // quy tắc 3: token vào của request, cạnh 'Ra' và hai cột cache
  'Ra',
  'Suy luận',              // quy tắc 3: token suy luận, nhà cung cấp khai riêng
  'Tổng token',            // quy tắc 3: tổng bốn khoản
  'Nguồn token',           // quy tắc 3: con số token đến từ đâu (nhà cung cấp khai / ước tính)
  'Lệch host',             // quy tắc 3: % lệch giữa số host báo và số nhà cung cấp khai
  'Đã thu',                // quy tắc 3: thu từ hạn mức, ví, hay chưa thu; khác 'Chi phí'
  'Stream',                // quy tắc 4
  'Stream canceled',       // quy tắc 4: một trong ba trạng thái log, luồng đã có đầu ra rồi đứt; người vận hành chốt đúng thuật ngữ này
  'Request ID',            // quy tắc 4: mã request, đọc được để tra cứu
  'Đã dùng',               // quy tắc 3: phần đã tiêu của một dòng hạn mức hay một trần
  'Nạp thêm',              // quy tắc 3: ô nhập số nạp thêm ở dialog gia hạn
  'Hạn dùng',              // quy tắc 2: mốc gói thôi phục vụ; khác 'Thời hạn' là SỐ NGÀY hiệu lực trong danh mục
  'Số ngày dời',           // quy tắc 1: ô nhập số ngày dời hạn dùng của một gói ở dialog gia hạn
  // 'Hạn mức còn lại' đứng cạnh 'Hạn mức' theo đúng quy tắc 2: hai CÂU HỎI
  // khác nhau thì được khác tên. 'Hạn mức' là phần người vận hành CẤP cho một
  // key và MKP tự đếm. 'Hạn mức còn lại' là phần NHÀ CUNG CẤP còn cho một
  // credential, và nó gồm cả phần tiêu qua đường khác mà MKP không thấy. Gộp
  // hai tên là nói rằng hai con số ấy so được với nhau, mà chúng không: một
  // cái đếm lượt của một key, cái kia đếm cả tài khoản.
  //
  // Tên cũ 'Quota nguồn (CPA đo)' nói sai hai điều: CPA không đo hạn mức ấy,
  // chính plugin này dò và lưu nó; và cột hiện phần CÒN LẠI chứ không hiện một
  // con số nguồn.
  'Hạn mức còn lại',
  // 'Trần' dùng CHUNG cho hai bảng: trần của gói trên một credential, và trần
  // của key trên một credential đã gán. Một khái niệm một tên, đúng quy tắc 2.
  //
  // Nó thay 'Phần key này được dùng' (câu cắt cụt, vi phạm quy tắc 1) và
  // 'Hạn mức · Phạm vi trần' (ô hai dữ kiện của bản nhồi điều khiển vào bảng).
  // Ô giờ chỉ chứa CHỮ mô tả trần đã cài cộng một nút Sửa, nên tên đơn là
  // đúng thứ trong ô theo quy tắc 3.
  //
  // Vì sao bỏ hẳn lối nhồi điều khiển: đo được hai <select> vẽ đè nhau
  // 104x33 px và một cái lòi khỏi ô chứa nó 129 px, trong khi mọi phép đo bề
  // rộng vẫn đạt. Bề rộng đủ không nói gì về vị trí.
  'Trần',
  'Đang bật',              // quy tắc 3: cờ bật tắt của một ràng buộc
  'Đăng nhập',             // quy tắc 3: kênh đăng nhập của user (Telegram / mật khẩu)
  'Kiểu hạn mức',          // quy tắc 1: hồi theo chu kỳ hay trọn đời
  'Dòng hạn mức',
  // Ba tên của bảng gói đã ngừng bán. 'Dòng' ở đây là dòng hạn mức của một key,
  // đúng tên mà trang Key đang dùng cho cùng thứ đó — quy tắc 2, một khái niệm
  // một tên; KHÔNG đặt thêm chữ 'Grant' dù mã nguồn gọi thế.
  //
  // Hai cột tách riêng theo quy tắc 2 vì chúng trả lời hai câu hỏi khác nhau,
  // và đó chính là hai con số quyết định hậu quả của nút xoá: dòng còn phục vụ
  // thì dùng hết mới tự mất, dòng đã xám thì mất ngay.
  'Dòng còn phục vụ',
  'Dòng đã xám',
  // quy tắc 3: ô chứa trạng thái của việc XOÁ, không phải trạng thái của gói
  'Trạng thái xoá',          // quy tắc 3: các dòng của một gói
  'Hiển thị',              // quy tắc 3: gói có hiện trên trang người dùng không
                // quy tắc 3: hệ số giữ chỗ của một model
  'Endpoint',              // quy tắc 4: base url của credential
  'Chế độ log',            // quy tắc 1: 'Chế độ' một mình mơ hồ
  'Số người đã mời',       // quy tắc 1
  'Lần thưởng cuối',       // quy tắc 2: cùng khuôn 'Lần gọi cuối'
  'Kết luận',              // quy tắc 3: kết luận so chéo của một nguồn số
  'Model áp dụng',         // quy tắc 3: ô chứa các model mà dòng hạn mức tính cho
  'Nguồn áp dụng',         // quy tắc 3: ô chứa nhà cung cấp hoặc credential mà dòng hạn mức hay trần trên nguồn tính cho
];

// Bốn tên thêm cho bảng người dùng và bảng phiên đăng nhập, kèm căn cứ:
//
//  'Giới thiệu' — quy tắc 3. Ô này giờ chứa BA dữ kiện: mã, ai giới thiệu user
//     này, và user này đã giới thiệu bao nhiêu người. 'Mã giới thiệu' chỉ đúng
//     một phần ba, nên nó chuyển xuống SYNONYMS chứ không tồn tại song song.
//  'Phiên' — quy tắc 3 + 4. Ô chứa 12 ký tự đầu của băm token, tức là DANH TÍNH
//     của phiên, cùng khuôn với cột 'Key' hiện key đã che.
//  'IP' — quy tắc 4. Không dịch: 'địa chỉ' một mình thì mơ hồ, 'địa chỉ IP' dài
//     hơn dữ liệu nó đứng trên.
//  'Thiết bị' — quy tắc 3, có giới hạn cần nói rõ: ô chứa tên đọc ra từ chuỗi
//     User-Agent (chuỗi gốc ở tooltip), bằng chứng DUY NHẤT về thiết bị mà một
//     phiên có. Không đặt 'Trình duyệt' vì một phiên có thể mở từ CLI chứ không
//     phải trình duyệt. Ô này cũng mang IP ở dòng dưới.

// Cặp <tên cũ, tên đã chốt>. Tên cũ quay lại VOCAB là đỏ — gộp đồng nghĩa một
// lần rồi thì không để nó mọc lại dưới dạng một cột mới ở bảng khác.
const SYNONYMS = [
  ['Thời gian', 'Thời điểm'], ['Số dư', 'Số dư ví'], ['Giá đến từ', 'Nguồn giá'],
  ['Lượng đã dùng', 'Hạn mức'],
  // Cột này ở bảng người dùng từng chỉ hiện mã. Giờ nó hiện cả tuyến trên và
  // tuyến dưới, nên tên cũ gọi đúng một phần ba nội dung ô.
  ['Mã giới thiệu', 'Giới thiệu'],
  // 'Hạn mức đang chặn' là tên do CHÍNH cổng này từng chốt, và nó sai: ô đó rơi
  // về dòng dùng nhiều nhất khi không dòng nào chặn (keyListUsageCell), nên
  // tiêu đề nói "đang chặn" trên một con số không chặn — sai đúng lúc mọi thứ ổn.
  ['Hạn mức đang chặn', 'Hạn mức'],
  ['Gọi gần nhất', 'Lần gọi cuối'],
  ['% tổng', 'Tỷ trọng'], ['Request', 'Lượt gọi'], ['Đơn vị', 'Đại lượng đo'],
  ['Giá admin', 'Hành động'], ['Token vào/ra', 'Token vào / ra'],
  // Bản v1 gọi bốn khoản token bằng tên ngắn trong cùng một bảng: 'Vào', 'Ra',
  // 'Đọc cache', 'Ghi cache'. Hai tên dài chỉ còn là tên cũ.
  ['Token vào', 'Vào'], ['Token ra', 'Ra'], ['Vào / ra', 'Token vào / ra'],
  ['Chế độ', 'Chế độ log'], ['Bật', 'Đang bật'], ['Lần cuối', 'Lần thưởng cuối'], ['Đã mời', 'Số người đã mời'],
];

const PAGES = [
  ['trang quản trị', 'internal/web/admin.html'],
  ['trang người dùng', 'internal/portal/portal.html'],
];

const revived = SYNONYMS.filter(([oldName]) => VOCAB.includes(oldName)).map(([o]) => o);
if (revived.length) {
  console.error('tên cũ sống lại trong VOCAB: ' + revived.join(', '));
  process.exit(1);
}

let failed = false;
const lines = [];
for (const [label, path] of PAGES) {
  const html = fs.readFileSync(path, 'utf8');
  // Tiêu đề cột tới từ HAI chỗ: thẻ th viết thẳng trong trang, và khai báo
  // cột trong mã kịch bản. Bản trước chỉ đọc thẻ th, nên khi bảng chuyển sang
  // dựng bằng mã thì phép kiểm này lặng lẽ không còn kiểm gì: nó báo không
  // tiêu đề nào ngoài từ vựng, đơn giản vì nó không thấy tiêu đề nào cả.
  const heads = (html.match(/<th[^>]*>[^<]+<\/th>/g) || [])
    .concat((html.match(/title:\s*'[^']+'/g) || [])
      .map((m) => '<th>' + m.replace(/^title:\s*'/, '').replace(/'$/, '') + '</th>'))
    // Trang người dùng dựng bảng bằng head(["...", "..."]). Đọc cả khuôn đó,
    // nếu không thì phép kiểm xanh trên một trang mà nó chưa từng nhìn vào.
    .concat((html.match(/head\(\[[^\]]*\]\)/g) || [])
      .flatMap((m) => (m.match(/"[^"]*"/g) || []))
      .map((q) => '<th>' + q.slice(1, -1) + '</th>'))
    // Bản v1 dựng mọi bảng bằng table([...tiêu đề...], hàng): tiêu đề là chuỗi
    // 'Tên' hoặc {c:'r', l:'Tên'}. Không đọc khuôn này thì cổng lại mù như trước.
    .concat((html.match(/table\(\[[^\]]*\]/g) || [])
      .flatMap((m) => (m.match(/(?:^|[\s,\[])'[^']*'(?=\s*[,\]])|l:\s*'[^']*'/g) || []))
      .map((q) => '<th>' + q.replace(/^.*?'/, '').replace(/'$/, '') + '</th>'));
  const unknown = [];
  let checked = 0;
  for (const head of heads) {
    const text = head.replace(/<th[^>]*>/, '').replace('</th>', '').trim();
    if (!text) continue;
    // Tiêu đề dựng lúc chạy (nhãn nhóm của trang phân tích) không kiểm được
    // bằng chuỗi tĩnh — nội dung của chúng do dữ liệu quyết định.
    if (text.includes('esc(') || text.includes("'+")) continue;
    checked++;
    if (!VOCAB.includes(text)) unknown.push(text);
  }
  if (unknown.length) {
    console.error(label + ': tiêu đề ngoài từ vựng đã chốt: '
      + [...new Set(unknown)].join(' | ')
      + '\n  → thêm vào VOCAB kèm lý do theo 4 quy tắc, hoặc đổi tên cho khớp');
    failed = true;
    continue;
  }
  lines.push(label + ': ' + checked + ' tiêu đề đều nằm trong từ vựng đã chốt');
}
if (failed) process.exit(1);
console.log(lines.join('\n'));
console.log('\nOK: ' + (lines.length + 1) + ' checks (' + VOCAB.length + ' tên hợp lệ)');
