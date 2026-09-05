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
  'API key · Tài khoản', 'Biến động', 'Chi phí', 'Chi tiết', 'Chu kỳ', 'Credential',
  'Endpoint · Nhà cung cấp', 'Ghi chú', 'Giá', 'Giới thiệu', 'Gói', 'Gói đang dùng',
  'Hành động', 'Hạn mức', 'Hệ số', 'IP', 'Key', 'Kênh', 'Kênh · Vai trò', 'Kết quả',
  'Loại đơn', 'Lý do', 'Lượt gọi', 'Lượt gọi upstream (thành công / lỗi)', 'Lượt thứ',
  'Lần gọi cuối', 'Lỗi', 'Model', 'Mã lỗi', 'Nguồn giá', 'Ngày tạo',
  'Người mua', 'Người nhận', 'Người thực hiện', 'Nhà cung cấp', 'Phạm vi', 'Số dư sau',
  'Số dư ví', 'Số lượt thưởng', 'Thời hạn', 'Thời điểm', 'Thứ tự', 'Token ra', 'Token vào',
  'Token vào / ra', 'Trạng thái', 'Tầng giới thiệu sâu nhất', 'Tổng thưởng', 'Tỷ lệ dùng',
  'Tỷ trọng', 'Thiết bị', 'Phiên', 'Username', 'Đại lượng đo', 'Đọc cache', 'Đối tượng',
  'Độ trễ', 'Ưu tiên',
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
//  'Thiết bị' — quy tắc 3, có giới hạn cần nói rõ: ô chứa chuỗi User-Agent, đó là
//     bằng chứng DUY NHẤT về thiết bị mà một phiên có. Không đặt 'Trình duyệt' vì
//     một phiên có thể mở từ CLI chứ không phải trình duyệt.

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
];

const PAGES = [
  ['trang admin', 'internal/plugin/web/index.html'],
  ['trang user', 'internal/portal/web_index.html'],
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
  const heads = html.match(/<th[^>]*>[^<]+<\/th>/g) || [];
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
