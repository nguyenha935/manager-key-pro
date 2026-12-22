// Cổng tĩnh: lệnh ĐÃ XONG thì trang báo xong, kể cả khi lượt nạp lại hồ sơ hỏng.
//
// Trang từng nạp lại GET /me trong cùng khối try với lệnh mua. Máy chủ bận trả
// 503 cho lượt nạp ấy là trang báo "Không thực hiện được" và giấu key vừa mua,
// nên khách bấm Mua lần nữa và mất tiền lần nữa. Chạy chính các hàm của trang.
'use strict';
const fs = require('fs');
const vm = require('vm');

const TRANG = 'internal/portal/portal.html';
const nguon = fs.readFileSync(TRANG, 'utf8');
/* cat lấy một hàm cấp cao: từ dòng khai tới dấu ngoặc đóng ở cột không. */
const cat = ten => {
  const i = nguon.indexOf('async function ' + ten + '(');
  if (i < 0) throw new Error(TRANG + ': không thấy hàm ' + ten);
  return nguon.slice(i, nguon.indexOf('\n}', i) + 2);
};
const HAM = ['veLaiSauMua', 'buyTopup', 'buyNew', 'tgGuiMa'].map(cat).join('\n');

const loiBan = () => Object.assign(new Error('hệ đang bận, thử lại sau ít giây'), { status: 503, body: {} });

async function chay(goi, { lenhHong, veDau } = {}) {
  const ghi = [];
  const ctx = vm.createContext({
    me: null, currentKey: 'k_1', LUOT_CU: 'LUOT_CU', _tgVe: { nonce: 'v', mode: 'login' }, _tgDangGui: false,
    location: { hash: '#shop' }, val: id => id === 'tg-ma' ? '123456' : 'pkg_1',
    document: { getElementById: () => null },
    post: async p => {
      ghi.push('lệnh ' + p);
      if (lenhHong) throw loiBan();
      return { plaintext: 'sk-thu', key: { id: 'k_2' }, user: { id: 'u_1' } };
    },
    get: async () => { if (veDau) ctx.location.hash = veDau; throw loiBan(); },
    showDialog: () => ghi.push('hiện key'), ok: t => ghi.push('xong: ' + t), bad: t => ghi.push('sai: ' + t),
    fail: () => ghi.push('báo lỗi'), route: () => ghi.push('vẽ lại'), go: v => ghi.push('tới ' + v), vao: () => ghi.push('vào trang'),
    tgTrangThai: () => ghi.push('báo lỗi'), esc: String, jsArg: JSON.stringify, btn: () => '',
  });
  vm.runInContext(HAM, ctx);
  await vm.runInContext(goi, ctx);
  return ghi.join(' | ');
}

(async () => {
  for (const [goi, tuy, muon] of [
    ["buyNew('pkg_1')", {}, 'lệnh /me/orders | hiện key | vẽ lại'],
    ['buyTopup()', {}, 'lệnh /me/orders | xong: Đã thêm gói vào key | vẽ lại'],
    ['tgGuiMa()', {}, 'lệnh /auth/telegram/confirm | vào trang'],
    // Người dùng đã sang trang khác trong lúc chờ thì không vẽ đè trang ấy.
    ["buyNew('pkg_1')", { veDau: '#key:k_2' }, 'lệnh /me/orders | hiện key'],
    // Còn chính lệnh mua hỏng thì phải báo, và không hiện key nào.
    ["buyNew('pkg_1')", { lenhHong: true }, 'lệnh /me/orders | báo lỗi'],
    ['buyTopup()', { lenhHong: true }, 'lệnh /me/orders | báo lỗi'],
  ]) {
    const kq = await chay(goi, tuy);
    if (kq !== muon) throw new Error(`${goi} ${JSON.stringify(tuy)}: ${kq}\n  muốn: ${muon}`);
  }
  console.log('   lệnh xong thì báo xong, dù lượt nạp lại hồ sơ hỏng');
})().catch(e => { console.error(e.message); process.exit(1); });
