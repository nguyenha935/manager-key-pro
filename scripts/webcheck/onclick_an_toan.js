// Cổng an toàn: dữ liệu đi vào onclick phải qua jsArg.
//
// Audit ngày 2026-12-22: trang Tổng quan ghép tên model vào onclick bằng
// JSON.stringify trần. Tên model do khách gõ, nên một request bị từ chối cũng đủ
// để đặt mã JavaScript vào trang quản trị, nơi đang giữ khoá quản trị của CPA.
// Cổng này soi mã hai trang, rồi chạy THẬT jsArg với các chuỗi thù địch.
'use strict';
const fs = require('fs');
const vm = require('vm');

const loi = [];
const TRANG = ['internal/web/admin.html', 'internal/portal/portal.html', 'internal/webshared/shared.js'];
for (const p of TRANG) {
  fs.readFileSync(p, 'utf8').split('\n').forEach((d, i) => {
    /* Các khuôn cũ: esc() đứng giữa hai dấu nháy đơn của mã JS, và onclick mở
     * bằng dấu nháy đơn để chứa JSON trần. */
    if (d.includes("\\''+esc(") || d.includes(`'"+esc(`)) loi.push(`${p}:${i + 1} ghép esc() vào chuỗi JS, dùng jsArg()`);
    if (/onclick=\\?'/.test(d)) loi.push(`${p}:${i + 1} onclick mở bằng nháy đơn, dùng nháy kép và jsArg()`);
  });
}

const ctx = { window: {}, document: { documentElement: {}, addEventListener() {} } };
ctx.window = ctx;
ctx.addEventListener = () => {};
vm.runInNewContext(fs.readFileSync('internal/webshared/shared.js', 'utf8'), ctx);
const jsArg = ctx.Shared && ctx.Shared.jsArg;
if (!jsArg) loi.push('Shared.jsArg không có');
else {
  /* Trình duyệt gỡ mã HTML của thuộc tính MỘT lần rồi mới chạy. */
  const go = s => s.replace(/&(lt|gt|quot|#39|amp|#34);/g, (_, k) => ({ lt: '<', gt: '>', quot: '"', '#39': "'", amp: '&', '#34': '"' }[k]));
  const DOC = ['gpt-4o', 'x"+(hong=1)+"', "x'+(hong=1)+'", "x');hong=1;//", 'x");hong=1;//', '</a><img src=x onerror=hong=1>',
    'x&#34;+(hong=1)+&#34;', 'x&#39;);hong=1;//', 'x\\', 'x\\"+(hong=1)//', 'a\u2028hong=1', 'dòng\nmới', ''];
  for (const v of DOC) {
    const attr = jsArg(v);
    if (/["<>]/.test(attr)) loi.push('jsArg để lọt ký tự đóng thuộc tính: ' + JSON.stringify(v));
    const c = { hong: 0, nhan: undefined };
    c.f = x => { c.nhan = x; };
    try { vm.runInNewContext('f(' + go(attr) + ')', c); } catch (e) { loi.push('jsArg ra mã hỏng với ' + JSON.stringify(v) + ': ' + e.message); continue; }
    if (c.hong) loi.push('jsArg để chạy mã của khách: ' + JSON.stringify(v));
    if (c.nhan !== v) loi.push('jsArg đổi giá trị: ' + JSON.stringify(v) + ' thành ' + JSON.stringify(c.nhan));
  }
}
if (loi.length) {
  console.error('onclick chưa an toàn:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log('   sạch (3 tệp, 13 chuỗi thù địch)');
