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

function displayStrings(src) {
  const out = [];
  const push = (kind, text) => { if (text && text.trim()) out.push({kind, text: text.trim()}); };
  let m;
  const title = /title="([^"]{2,})"/g;
  while ((m = title.exec(src))) push('title', m[1]);
  const node = />([^<>{}\n]{4,})</g;
  while ((m = node.exec(src))) push('text', m[1]);
  for (const key of ['label', 'short', 'why', 'desc', 'note', 'placeholder']) {
    const re = new RegExp(key + "\\s*:\\s*'((?:[^'\\\\]|\\\\.){2,})'", 'g');
    while ((m = re.exec(src))) push(key, m[1]);
  }
  for (const cls of ['page-desc', 'section-desc', 'note', 'tbl-empty']) {
    const re = new RegExp('class="' + cls + '"[^>]*>([^<]{2,})<', 'g');
    while ((m = re.exec(src))) push(cls, m[1]);
  }
  return out;
}

const VN = /[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđ]/i;

const failures = [];
let checked = 0;

for (const [tag, path] of PAGES) {
  const src = fs.readFileSync(path, 'utf8');
  for (const {kind, text} of displayStrings(src)) {
    if (!VN.test(text)) continue;   // chuỗi không có chữ Việt: không phải câu hiển thị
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
console.log('glossary: ok (' + checked + ' câu hiển thị, ' + RETIRED.length + ' tên đã bỏ, 4 trần độ dài)');
