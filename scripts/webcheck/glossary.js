// Cổng từ vựng cho CHỮ HIỂN THỊ của cả hai trang. Bản chốt tên nằm ở
// scripts/webcheck/GLOSSARY.md; file này chỉ là phép kiểm của bản đó.
//
// Hai thứ nó bắt:
//   1. Một tên đã bỏ quay lại chữ hiển thị (NCC, provider, upstream-chỉ-chủ-thể,
//      attempt, nguội/nghỉ, audit, allowlist). Thuật ngữ kỹ thuật giữ tiếng Anh
//      theo ý người vận hành: cooldown, rate limit, retry, usage, stream,
//      endpoint, OAuth.
//   2. Một câu vượt trần độ dài của chỗ nó đứng.
//
// Vì sao là phép kiểm TĨNH trên văn bản, không render: cùng lý do như th_vocab.js —
// các câu này nằm rải trong hàng chục hàm render khác nhau, nhiều câu chỉ hiện ở
// nhánh lỗi mà fixture không dựng tới. Quét một lượt trên file là cách duy nhất
// phủ hết. Đổi lại nó không thấy chuỗi dựng lúc chạy, nên phần nối chuỗi JS
// (có esc( hoặc ' +) được bỏ khỏi phép đo độ dài chứ không khỏi phép đo từ vựng.
//
// KHÔNG áp cho tên biến, khoá JSON, cột SQL hay comment nguồn: ở đó `provider`,
// `upstream_account`, `attempt`, `usage` là tên thật của thứ đang được nói tới.
// Vì thế bộ trích dưới đây chỉ lấy title=", text node, và các khoá hiển thị
// label/short/why/desc/note/placeholder.
'use strict';
const fs = require('fs');

const PAGES = [
  ['quản trị', 'internal/web/admin.html'],
  ['người dùng', 'internal/portal/portal.html'],
  // Lớp dùng chung cũng mang chữ hiển thị: bảng nhãn của các khoá máy và bảng
  // dịch nguồn token đều ở đây, và cả hai trang vẽ chúng ra.
  ['dùng chung', 'internal/webshared/shared.js'],
];

// Tên đã bỏ → tên dùng. Khớp theo biên chữ, không phân biệt hoa thường.
const RETIRED = [
  ['NCC',        'nhà cung cấp'],
  ['provider',   'nhà cung cấp'],
  ['attempt',    'lượt gọi'],
  ['nguội',      'cooldown'],
  ['nghỉ',       'cooldown'],
  ['allowlist',  'danh sách cho phép'],
  ['audit',      'sổ thao tác'],
];

// `upstream` được giữ DUY NHẤT trong cụm chỉ hướng đi ra ngoài. Mọi lần dùng
// khác là đang gọi nhà cung cấp bằng tên thứ hai.
const UPSTREAM_OK = /lượt gọi upstream/i;

const CAPS = {title: 160, why: 180, short: 15, 'page-desc': 200, 'section-desc': 200};

// `nguồn` là từ HAI NGHĨA, nên nó bị chặn theo PHẠM VI chứ không theo mặt chữ:
//   - trong label/short nó luôn là nhà cung cấp (đo được: 10/10 chỗ), nên cấm;
//   - trong why nó là nguồn THÔNG TIN ("không nguồn nào nói được vì sao"), giữ.
// Cổng tĩnh không phân biệt được nghĩa, nhưng phân biệt được chỗ đứng.
const VENDOR_ONLY_KEYS = new Set(['label', 'short']);

// Chuỗi nối lúc chạy: độ dài thật không đọc được từ văn bản nguồn.
const BUILT_AT_RUNTIME = /esc\(|'\s*\+|\+\s*'/;

/* mangCanBang trả đoạn từ dấu [ ở vị trí i tới dấu ] khớp với nó, ĐẾM ngoặc
 * thật. Mảng tuỳ chọn là mảng của mảng, nên một phép khớp lười dừng ở dấu ]
 * đầu tiên và trả về đoạn thiếu ngoặc đóng: đo được bộ trích im lặng bỏ hết
 * nhãn của seg( vì đúng lý do đó. */
function mangCanBang(src, i) {
  if (src[i] !== '[') return '';
  let sau = 0;
  for (let j = i; j < src.length && j < i + 4000; j++) {
    if (src[j] === '[') sau++;
    else if (src[j] === ']') {
      sau--;
      if (sau === 0) return src.slice(i, j + 1);
    }
  }
  return src.slice(i, i + 4000);
}

function displayStrings(src) {
  const out = [];
  const push = (kind, text, at) => { if (text && text.trim()) out.push({kind, text: text.trim(), at: at || 0}); };
  let m;
  const title = /title="([^"]{2,})"/g;
  while ((m = title.exec(src))) push('title', m[1], m.index);
  const node = />([^<>{}\n]{4,})</g;
  while ((m = node.exec(src))) push('text', m[1], m.index);
  for (const key of ['label', 'short', 'why', 'desc', 'note', 'placeholder']) {
    const re = new RegExp(key + "\\s*:\\s*'((?:[^'\\\\]|\\\\.){2,})'", 'g');
    while ((m = re.exec(src))) push(key, m[1], m.index);
  }
  for (const cls of ['page-desc', 'section-desc', 'note', 'tbl-empty']) {
    const re = new RegExp('class="' + cls + '"[^>]*>([^<]{2,})<', 'g');
    while ((m = re.exec(src))) push(cls, m[1], m.index);
  }
  /* NHÃN CỦA Ô CHỌN. Chỉ lấy mảng đứng làm đối số thứ hai của sel(, vì ở đó
   * thứ tự chắc chắn là [giá trị, nhãn]. Các mảng hai phần tử khác trong mã
   * là [nhãn, sắc thái] - ngược thứ tự - nên quét bừa mọi mảng sẽ báo oan. */
  const goi = /\b(?:sel|seg|pageTabs)\(\s*(?:'[^']*'\s*,\s*)?\[/g;
  while ((m = goi.exec(src))) {
    const than = mangCanBang(src, goi.lastIndex - 1);
    const cap = /\[\s*'([^']*)'\s*,\s*'([^']{1,60})'\s*\]/g;
    let o;
    while ((o = cap.exec(than))) push('sel-option', o[2], m.index);
  }
  /* MẢNG HẰNG SỐ [khoá máy, nhãn]. Sau khi bốn danh sách tuỳ chọn được gộp
   * về hằng số, chúng không còn nằm trong lời gọi sel( nên bộ trích trên không
   * thấy. Nhận ra chúng bằng dấu hiệu chắc chắn: phần tử ĐẦU của mọi cặp là
   * khoá máy - chỉ chữ thường, số, gạch nối, gạch dưới, không dấu, không
   * khoảng trắng. Bảng [nhãn, sắc thái] có chữ Việt và khoảng trắng ở phần tử
   * đầu nên không lọt vào đây. */
  const hang = /\b(?:const|var|let)\s+[A-Z][A-Z_0-9]*\s*=\s*\[([\s\S]{0,1500}?)\]\s*;/g;
  while ((m = hang.exec(src))) {
    const cap = /\[\s*'([^']*)'\s*,\s*'([^']{1,60})'\s*\]/g;
    const cặp = [];
    let o;
    while ((o = cap.exec(m[1]))) cặp.push([o[1], o[2]]);
    if (!cặp.length) continue;
    if (!cặp.every(([k]) => /^[a-z0-9_-]+$/.test(k))) continue;
    for (const [, nhãn] of cặp) push('sel-option', nhãn, m.index);
  }
  return out;
}

const VN = /[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđ]/i;

/* LUẬT VIẾT HOA CHỮ ĐẦU.
 *
 * Chỉ áp cho những loại chuỗi là TRỌN một câu hiển thị. Text node thì không:
 * một text node có thể là phần giữa câu, đứng sau một thẻ inline
 * ("<b>5</b> còn lại"), nên chữ thường ở đó là đúng.
 *
 * Phép kiểm này KHÔNG bỏ qua chuỗi không có dấu tiếng Việt. Chính phép bỏ qua
 * ấy - dòng `if (!VN.test(text)) continue` của bản trước - là lý do luật này
 * chưa bao giờ được áp: "credit", "token", "normal", "error_only", "user",
 * "admin", "round-robin" đều lọt qua vì không có chữ Việt nào trong đó. Đo
 * được 28 nhãn ô chọn viết thường chữ đầu trong khi gate báo xanh.
 */
const CAP_KINDS = new Set([
  'title', 'label', 'short', 'why', 'desc', 'note', 'placeholder',
  'page-desc', 'section-desc', 'tbl-empty', 'sel-option',
]);

/* Ngoại lệ ĐƯỢC KHAI TÊN và in ra mỗi lần chạy, không phải một lỗ hổng im
 * lặng. Tên riêng và mã máy không viết hoa được: tên model là tên thật của nó,
 * và một khoá máy hiện ra làm giá trị mặc định thì đổi hoa thường là đổi nghĩa. */
const CAP_OK = [
  // Tên model: phải CÓ chữ số. Bản đầu của biểu thức này không đòi chữ số nên
  // nó khớp luôn "round-robin" và tha một nhãn đang viết thường - đột biến thứ
  // ba bắt được đúng chỗ đó.
  /^[a-z][a-z0-9.]*(?:-[a-z0-9.]+)+$/,
  /^[a-z]+:/,                          // tiền tố khoá: provider:, header:
  /^v\d/,                              // số phiên bản
];

const failures = [];
let checked = 0;
let capChecked = 0;

for (const [tag, path] of PAGES) {
  const src = fs.readFileSync(path, 'utf8');
  for (const {kind, text, at} of displayStrings(src)) {
    if (CAP_KINDS.has(kind)) {
      const đầu = text[0];
      const chữ = đầu.toLocaleLowerCase('vi') !== đầu.toLocaleUpperCase('vi');
      const tênModel = /\d/.test(text) && CAP_OK[0].test(text);
      if (chữ && !tênModel && !CAP_OK.slice(1).some(r => r.test(text))) {
        capChecked++;
        if (đầu === đầu.toLocaleLowerCase('vi')) {
          const dòng = src.slice(0, at).split('\n').length;
          failures.push(`[${tag}/${kind}] dòng ${dòng}: chữ đầu phải viết hoa\n      ${text.slice(0, 130)}`);
        }
      }
    }
    if (!VN.test(text)) continue;   // các luật dưới đây chỉ nói về câu tiếng Việt
    checked++;
    for (const [bad, good] of RETIRED) {
      const re = new RegExp('(?<![A-Za-zÀ-ỹ])' + bad + '(?![A-Za-zÀ-ỹ])', 'i');
      if (re.test(text)) {
        failures.push(`[${tag}/${kind}] dùng "${bad}", phải là "${good}"\n      ${text.slice(0, 130)}`);
      }
    }
    if (/(?<![A-Za-zÀ-ỹ])upstream(?![A-Za-zÀ-ỹ])/i.test(text) && !UPSTREAM_OK.test(text)) {
      failures.push(`[${tag}/${kind}] "upstream" chỉ được dùng trong cụm "lượt gọi upstream"\n      ${text.slice(0, 130)}`);
    }
    if (VENDOR_ONLY_KEYS.has(kind) && /(?<![A-Za-zÀ-ỹ])nguồn(?![A-Za-zÀ-ỹ])/i.test(text)) {
      failures.push(`[${tag}/${kind}] "nguồn" ở đây là nhà cung cấp, phải là "nhà cung cấp"\n      ${text.slice(0, 130)}`);
    }
    const cap = CAPS[kind];
    if (cap && !BUILT_AT_RUNTIME.test(text) && text.length > cap) {
      failures.push(`[${tag}/${kind}] dài ${text.length} ký tự, trần ${cap}\n      ${text.slice(0, 130)}`);
    }
  }
}

if (failures.length) {
  console.error('glossary: ' + failures.length + ' lỗi trên ' + checked + ' câu hiển thị');
  for (const f of failures) console.error('  - ' + f);
  console.error('\nBản chốt tên: scripts/webcheck/GLOSSARY.md');
  process.exit(1);
}
console.log('glossary: ok (' + checked + ' câu tiếng Việt, ' + capChecked
  + ' câu soi viết hoa chữ đầu, ' + RETIRED.length + ' tên đã bỏ, 4 trần độ dài, '
  + CAP_OK.length + ' ngoại lệ đã khai: tên model, tiền tố khoá, số phiên bản)');
