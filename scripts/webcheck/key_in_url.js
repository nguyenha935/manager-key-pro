// Cổng tĩnh: không trang nào được dựng URL mang chuỗi key khách.
'use strict';
const fs = require('fs');

const PAGES = [
  ['quản trị', 'internal/web/admin.html'],
  ['người dùng', 'internal/portal/portal.html'],
];

// Bắt cả hai khuôn: chuỗi ghép tay ('?key=' + ...) và chuỗi mẫu.
const RE = /['"`][^'"`\n]{0,40}[?&]key=/g;

const loi = [];
for (const [ten, p] of PAGES) {
  const src = fs.readFileSync(p, 'utf8');
  let m;
  while ((m = RE.exec(src))) {
    const dong = src.slice(0, m.index).split('\n').length;
    loi.push('  - [' + ten + '] dòng ' + dong + ': ' + m[0].trim());
  }
}
if (loi.length) {
  console.error('chuỗi key đặt vào URL: ' + loi.length + ' chỗ');
  for (const l of loi) console.error(l);
  console.error('\nĐưa key vào header Authorization: Bearer; keyFromRequest đã đọc nó.');
  process.exit(1);
}
console.log('   sạch (chuỗi key đi trong header Authorization)');
