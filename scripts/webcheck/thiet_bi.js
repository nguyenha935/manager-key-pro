// Cổng tĩnh: tên thiết bị đọc từ User-Agent ở bảng phiên đăng nhập.
//
// Bảng phiên từng in 70 ký tự đầu của chuỗi User-Agent, không phân biệt được
// máy nào với máy nào. Thứ tự dò là chỗ dễ hỏng: Edge, Opera, Samsung và Chrome
// trên iPhone đều mang chữ của trình duyệt khác, iPhone mang "Mac OS X", Android
// mang "Linux". Chạy chính shared.js trong node, không chép lại hàm.
'use strict';
const fs = require('fs');
const vm = require('vm');

const ctx = { window: { addEventListener() {} }, document: { addEventListener() {} }, console };
vm.runInNewContext(fs.readFileSync('internal/webshared/shared.js', 'utf8'), ctx);
const { thietBi, oPhienThietBi } = ctx.window.Shared;

const CA = [
  ['Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36', 'Chrome · Windows'],
  ['Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 Edg/141.0.0.0', 'Edge · Windows'],
  ['Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 OPR/124.0.0.0', 'Opera · Windows'],
  ['Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/28.0 Chrome/130.0.0.0 Mobile Safari/537.36', 'Samsung Internet · Android'],
  ['Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36', 'Chrome · Android'],
  ['Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Mobile/15E148 Safari/604.1', 'Safari · iPhone'],
  ['Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/141.0.0.0 Mobile/15E148 Safari/604.1', 'Chrome · iPhone'],
  ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Safari/605.1.15', 'Safari · macOS'],
  ['Mozilla/5.0 (X11; Linux x86_64; rv:141.0) Gecko/20100101 Firefox/141.0', 'Firefox · Linux'],
  ['curl/8.5.0', 'curl/8.5.0'],
  ['', 'Không rõ'],
];
const loi = [];
for (const [ua, muon] of CA) {
  const co = thietBi(ua);
  if (co !== muon) loi.push(JSON.stringify(ua.slice(0, 60)) + ' ra ' + JSON.stringify(co) + ', muốn ' + JSON.stringify(muon));
}
// Chuỗi User-Agent và IP do người gọi tự khai: phải thoát trước khi vào trang.
const o = oPhienThietBi('<img src=x onerror=1>', '<b>ip</b>', '');
if (/<img|<b>ip/.test(o)) loi.push('ô thiết bị không thoát User-Agent hay IP: ' + o);

if (loi.length) {
  console.error('tên thiết bị của bảng phiên đọc sai:');
  for (const l of loi) console.error('  - ' + l);
  process.exit(1);
}
console.log('   ' + CA.length + ' chuỗi User-Agent đọc đúng, ô thiết bị thoát ký tự');
