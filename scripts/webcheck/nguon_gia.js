// Cổng tĩnh: nhãn Nguồn giá và ô Hold của Bảng giá nói đúng giá đang thu,
// và giá của request dài đọc được bằng lời.
//
// Bản trước hễ model có hàng admin là ghi "admin đặt", kể cả khi hàng ấy chỉ sửa
// một ô, chưa đủ để thành giá, hoặc đang bị tên gọi khác che. Chạy chính các hàm
// của trang trong node, không chép lại.
'use strict';
const fs = require('fs');
const vm = require('vm');

const nguon = fs.readFileSync('internal/web/admin.html', 'utf8');
const khuc = (tu, den) => {
  const i = nguon.indexOf(tu), j = nguon.indexOf(den, i);
  if (i < 0 || j < 0) throw new Error('không thấy đoạn ' + tu);
  return nguon.slice(i, j);
};
const usd = v => (v ? '$' + v / 1e6 : '-');
const chu = html => html.replace(/<[^>]+>/g, '|').replace(/\|+/g, '|').replace(/^\||\|$/g, '');
const ctx = vm.createContext({ usd, fmtInt: n => String(n), esc: s => String(s).replace(/</g, '&lt;') });
vm.runInContext('const pill = l => l; const two = (b, s) => b + "|" + s; const fmtHold = v => v + "×";'
  + khuc('const originKind', 'const usd = ') + khuc('const tierPrices', 'async function renderPricing') + khuc('function holdCell', '/* Hệ số hold mặc định')
  + ';this.f = {originKind, originPill, holdCell, tierLine};', ctx);
const { originKind, originPill, holdCell, tierLine } = ctx.f;

const CA = [
  [{ origin: 'admin', admin_set: true }, 'admin', 'admin đặt'],
  [{ origin: 'admin+base:models.dev', admin_set: true }, 'admin', 'admin + nguồn · models.dev'],
  [{ origin: 'admin+alias:gpt-x', admin_set: true }, 'admin', 'admin + tên gọi khác → gpt-x'],
  [{ origin: 'alias:gpt-x', admin_set: false }, 'alias', 'tên gọi khác → gpt-x'],
  [{ origin: 'alias:gpt-x', admin_set: true }, 'alias', 'tên gọi khác → gpt-x|Giá admin không dùng, tên gọi khác khai sau'],
  [{ origin: 'unpriced', admin_set: true }, 'unpriced', 'miễn phí, chưa có giá|Giá admin đang thiếu ô'],
  [{ origin: 'base:provider:api.x', admin_set: false }, 'base', 'bên thứ ba · api.x'],
  [{ origin: 'combo', admin_set: false }, 'combo', 'combo, tính theo model đã phục vụ'],
];
const loi = [];
const so = (ten, co, muon) => { if (co !== muon) loi.push(`${ten}: ${JSON.stringify(co)}, muốn ${JSON.stringify(muon)}`); };
for (const [r, loai, nhan] of CA) {
  so('lọc ' + JSON.stringify(r), originKind(r), loai);
  so('nhãn ' + JSON.stringify(r), chu(originPill(r)), nhan);
}
so('hold riêng', holdCell({ hold_multiplier: 0, hold_own: 0 }), '0×|model đặt riêng');
so('hold của model khác', holdCell({ hold_multiplier: 3, hold_from: 'gpt-x' }), '3×|theo gpt-x');
so('hold mặc định', holdCell({ hold_multiplier: 1 }), '1×|theo mặc định của hệ');
// Request dài: nói rõ ngưỡng, và ô bằng 0 là miễn phí chứ không phải không biết.
so('bậc giá', chu(tierLine({ above: 272000, input_per_mtok: 4e6, output_per_mtok: 15e6, cache_read_per_mtok: 2e5, cache_write_per_mtok: 0 })),
  'Request dài hơn 272000 token vào (kể cả phần cache): cả request tính $4 vào · $15 ra · $0.2 đọc cache · $0 ghi cache');
if (loi.length) {
  console.error('Bảng giá nói sai giá đang thu:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log(`   ${CA.length} xuất xứ, 3 kiểu hold và giá request dài hiện đúng`);
