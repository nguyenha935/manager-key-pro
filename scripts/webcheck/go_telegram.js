// Cổng tĩnh: thẻ Telegram của trang Tài khoản hỏi mật khẩu trước khi gắn, đổi hay
// gỡ, và không mời gỡ khi Telegram là đường vào duy nhất. Máy chủ tự canh cả ba;
// phép này canh rằng trang gửi đúng thứ máy chủ đòi. Chạy chính các hàm của trang.
'use strict';
const fs = require('fs');
const vm = require('vm');

const TRANG = 'internal/portal/portal.html';
const nguon = fs.readFileSync(TRANG, 'utf8');
const cat = dau => {
  const i = nguon.indexOf(dau);
  if (i < 0) throw new Error(TRANG + ': không thấy ' + dau);
  return nguon.slice(i, nguon.indexOf('\n}', i) + 2);
};
const HAM = ['async function tgMoApp(', 'function theTelegram(', 'function goTelegram('].map(cat).join('\n');

const dung = (me, matKhau) => {
  const gui = [];
  const ctx = vm.createContext({
    me, gui, CFG: { telegram_enabled: true }, LUOT_CU: 'LUOT_CU', esc: String,
    val: id => id === 'tg-pw' ? matKhau : '', window: { open: () => null },
    ctl: (_, o) => o, inp: id => '[ô ' + id + ']', btn: t => '[nút ' + t + ']', tgKhoi: (_, t) => '[nút ' + t + ']',
    tgDungCho() {}, tgTrangThai() {}, tgCho() {}, ok() {}, bad() {}, fail() {}, route() {},
    confirmDialog: (a, b, c, lam) => lam(), post: async (p, b) => { gui.push([p, b]); return {}; },
  });
  vm.runInContext(HAM, ctx);
  return { gui, chay: ma => vm.runInContext(ma, ctx) };
};
const bang = (ten, co, muon) => { if (co !== muon) throw new Error(`${ten}: ${co}\n  muốn: ${muon}`); };

(async () => {
  const the = me => (dung(me, '').chay('theTelegram()').match(/\[[^\]]*\]/g) || []).join(' ');
  bang('có mật khẩu, chưa gắn', the({ has_password: true }), '[ô tg-pw] [nút Gắn Telegram]');
  bang('có mật khẩu, đã gắn', the({ has_password: true, telegram_id: 1 }), '[ô tg-pw] [nút Gắn Telegram khác] [nút Gỡ Telegram]');
  bang('không mật khẩu, đã gắn', the({ telegram_id: 1 }), '');
  for (const [ma, duong, them] of [
    ["tgMoApp('link')", '/auth/telegram/start', { mode: 'link' }],
    ['goTelegram()', '/me/telegram/unlink', {}],
  ]) {
    const trong = dung({ has_password: true, telegram_id: 1 }, '');
    await trong.chay(ma);
    bang(ma + ' khi ô mật khẩu trống', JSON.stringify(trong.gui), '[]');
    const du = dung({ has_password: true, telegram_id: 1 }, 'mk');
    await du.chay(ma);
    bang(ma, JSON.stringify(du.gui), JSON.stringify([[duong, { ...them, current_password: 'mk' }]]));
  }
  console.log('   gắn, đổi, gỡ Telegram đều gửi kèm mật khẩu hiện tại');
})().catch(e => { console.error(e.message); process.exit(1); });
