// Cổng tĩnh: bấm đúp một nút ghi chỉ gửi MỘT lệnh, ở cả hai trang.
//
// Máy chủ làm đúng những gì nhận được, nên hai lệnh "Nạp" giống hệt nhau là cộng
// tiền hai lần, và hai lệnh mua là trừ ví hai lần. Chạy chính khối mã của trang.
'use strict';
const fs = require('fs');
const vm = require('vm');

const TRANG = {
  'internal/web/admin.html': { tu: 'const _dangGui', den: 'const apiGet', goi: "api('POST', '/users/recharge', {n})" },
  'internal/portal/portal.html': { tu: 'const _dangGui', den: '\n};', goi: "post('/me/orders', {n})" },
};
(async () => {
  for (const [tep, { tu, den, goi }] of Object.entries(TRANG)) {
    const nguon = fs.readFileSync(tep, 'utf8');
    const i = nguon.indexOf(tu), j = nguon.indexOf(den, i);
    if (i < 0 || j < 0) throw new Error(tep + ': không thấy khối gửi lệnh');
    let dem = 0, tha = [];
    const cham = () => { dem++; return new Promise(r => tha.push(() => r({ ok: true, status: 200, json: async () => ({}), text: async () => '{}' }))); };
    const ctx = vm.createContext({ LUOT_CU: 'LUOT_CU', _luot: 1, _luotDangVe: 0, MGMT_BASE: '', NGU: 'vi', mgmtKey: 'k',
      fetch: cham, api: cham, khoaBiTuChoi() {}, khoaConDung: async () => {}, docJSON: async r => JSON.parse(await r.text()) });
    vm.runInContext(nguon.slice(i, j) + (den === '\n};' ? den : ''), ctx);
    const bam = n => vm.runInContext(goi.replace('{n}', '{n:' + n + '}'), ctx).then(() => 'xong', e => e);
    const mot = bam(1), hai = bam(1), khac = bam(2);
    await new Promise(r => setImmediate(r));
    if (dem !== 2) throw new Error(`${tep}: bấm đúp một nút và bấm một nút khác gửi ${dem} lệnh, muốn 2`);
    tha.forEach(f => f());
    const kq = await Promise.all([mot, hai, khac]);
    if (kq.join() !== 'xong,LUOT_CU,xong') throw new Error(tep + ': kết quả ' + kq);
    const lai = bam(1); await new Promise(r => setImmediate(r)); tha.at(-1)();
    if (await lai !== 'xong' || dem !== 3) throw new Error(tep + ': lệnh trước xong rồi mà không gửi lại được');
  }
  console.log('   hai trang đều bỏ lệnh trùng đang chạy');
})().catch(e => { console.error(e.message); process.exit(1); });
