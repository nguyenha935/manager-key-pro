// Cổng tĩnh: ô Gói của đơn hàng ở trang quản trị và cổng người dùng.
//
// Đơn chụp tên gói lúc mua, và gói có thể đã đổi tên hay bị xoá. Ngày
// 2026-10-19 xoá một gói làm cả danh sách đơn hàng hỏng, rồi sau bản vá đầu
// đơn ấy chỉ còn ghi được "Gói đã xoá". Chạy chính shared.js trong node, không
// chép lại hàm.
'use strict';
const fs = require('fs');
const vm = require('vm');

const ctx = { window: { addEventListener() {} }, document: { addEventListener() {} }, console };
vm.runInNewContext(fs.readFileSync('internal/webshared/shared.js', 'utf8'), ctx);
const { oGoiCuaDon } = ctx.window.Shared;

const CA = [
  [{ package_id: 'pkg_1', package_name: 'Pro tháng' }, 'Pro tháng'],
  [{ package_id: null, package_name: 'Pro tháng' }, 'Pro tháng <span class="muted">· đã xoá</span>'],
  [{ package_id: null, package_name: '' }, '<span class="muted">Gói đã xoá</span>'],
  [{ package_id: 'pkg_2', package_name: '' }, 'pkg_2'],
  [{ package_id: 'pkg_3', package_name: '<b>x</b>' }, '&lt;b&gt;x&lt;/b&gt;'],
  [{ package_id: null, package_name: '<b>x</b>' }, '&lt;b&gt;x&lt;/b&gt; <span class="muted">· đã xoá</span>'],
];
const loi = [];
for (const [don, muon] of CA) {
  const co = oGoiCuaDon(don);
  if (co !== muon) loi.push(`${JSON.stringify(don)} → ${JSON.stringify(co)}, muốn ${JSON.stringify(muon)}`);
}
if (loi.length) {
  console.error('ô Gói của đơn hàng sai:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log(`   ${CA.length} ca đúng, tên gói thoát ký tự`);
