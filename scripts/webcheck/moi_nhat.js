// Cổng tĩnh: bộ đếm lượt moiNhat của shared.js.
//
// Bộ nạp chờ API rồi mới ghi, nên lượt cũ có thể về sau lượt mới (đổi khoảng
// thời gian, đổi tab, lật trang). Hai trang hỏi bộ đếm này trước khi ghi; sai ở
// đây là mọi chỗ ấy cùng vẽ đè dữ liệu cũ. Chạy chính shared.js trong node,
// không chép lại hàm.
'use strict';
const fs = require('fs');
const vm = require('vm');

const ctx = { window: { addEventListener() {} }, document: { addEventListener() {} }, console };
vm.runInNewContext(fs.readFileSync('internal/webshared/shared.js', 'utf8'), ctx);
const { moiNhat } = ctx.window.Shared;

const loi = [];
const can = (dieu, that) => { if (!that) loi.push(dieu); };

const a = moiNhat(), b = moiNhat();
const theoDau = a.theo();
can('đi theo lượt khi chưa mở lượt nào thì vẫn là mới nhất', theoDau());
const a1 = a();
can('mở lượt thì lượt đi theo trước đó hết hiệu lực', !theoDau());
can('lượt vừa mở là mới nhất', a1());
const theo1 = a.theo();
can('đi theo lượt không mở lượt mới', a1() && theo1());
const a2 = a();
can('mở lượt mới thì lượt mở trước đó hết hiệu lực', !a1() && a2());
can('mở lượt mới thì lượt đi theo trước đó hết hiệu lực', !theo1());
can('hai bộ đếm không đụng nhau', b()() && a2());

if (loi.length) {
  console.error('bộ đếm lượt moiNhat sai:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log('   7 ca đúng: lượt mở sau thay lượt trước, lượt đi theo không mở lượt mới');
