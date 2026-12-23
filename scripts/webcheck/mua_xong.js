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
  const i = Math.max(nguon.indexOf('\nasync function ' + ten + '('), nguon.indexOf('\nfunction ' + ten + '('));
  if (i < 0) throw new Error(TRANG + ': không thấy hàm ' + ten);
  const dong = nguon.indexOf('\n', i + 1);
  return nguon.slice(dong - 1, dong) === '}' ? nguon.slice(i, dong) : nguon.slice(i, nguon.indexOf('\n}', i) + 2);
};
const HAM = ['veLaiSauMua', 'hoiMua', 'buyTopup', 'muaThem', 'buyNew', 'muaMoi', 'tgGuiMa'].map(cat).join('\n');

const loiBan = () => Object.assign(new Error('hệ đang bận, thử lại sau ít giây'), { status: 503, body: {} });

async function chay(goi, { lenhHong, veDau } = {}) {
  const ghi = [];
  const ctx = vm.createContext({
    me: { balance: 30000000 }, _quay: [{ id: 'pkg_1', name: 'Gói 1', price_credit: 20000000 }], money: n => '$' + n / 1e6,
    confirmDialog: (t, chu, nut) => ghi.push('hỏi: ' + t + ' / ' + nut + ' / ' + chu),
    currentKey: 'k_1', LUOT_CU: 'LUOT_CU', _tgVe: { nonce: 'v', mode: 'login' }, _tgDangGui: false,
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
  const hoi = 'hỏi: Mua gói Gói 1 / Mua, trừ $20 / Trừ $20 từ ví ngay khi mua. Số dư còn $10.';
  for (const [goi, tuy, muon] of [
    // Bấm mua chỉ mở hộp hỏi lại: chưa lệnh nào được gửi, ví chưa bị trừ.
    ["buyNew('pkg_1')", {}, hoi],
    ['buyTopup()', {}, hoi],
    ["muaMoi('pkg_1')", {}, 'lệnh /me/orders | hiện key | vẽ lại'],
    ["muaThem('pkg_1')", {}, 'lệnh /me/orders | xong: Đã thêm gói vào key | vẽ lại'],
    ['tgGuiMa()', {}, 'lệnh /auth/telegram/confirm | vào trang'],
    // Người dùng đã sang trang khác trong lúc chờ thì không vẽ đè trang ấy.
    ["muaMoi('pkg_1')", { veDau: '#key:k_2' }, 'lệnh /me/orders | hiện key'],
    // Còn chính lệnh mua hỏng thì phải báo, và không hiện key nào.
    ["muaMoi('pkg_1')", { lenhHong: true }, 'lệnh /me/orders | báo lỗi'],
    ["muaThem('pkg_1')", { lenhHong: true }, 'lệnh /me/orders | báo lỗi'],
  ]) {
    const kq = await chay(goi, tuy);
    if (kq !== muon) throw new Error(`${goi} ${JSON.stringify(tuy)}: ${kq}\n  muốn: ${muon}`);
  }
  console.log('   lệnh xong thì báo xong, dù lượt nạp lại hồ sơ hỏng');
})().catch(e => { console.error(e.message); process.exit(1); });
