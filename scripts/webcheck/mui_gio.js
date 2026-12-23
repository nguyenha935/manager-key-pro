// Cổng hành vi: mọi câu hỏi biểu đồ gửi kèm múi giờ của trình duyệt.
//
// Máy chủ chia cột một ngày theo tham số tz. Thiếu nó thì cột cắt theo giờ UTC,
// tức 7 giờ sáng ở Việt Nam, trong khi trang ghi nhãn theo ngày của máy người xem.
// Chạy chính các hàm của hai trang và soi đường dẫn chúng gọi.
'use strict';
process.env.TZ = 'Asia/Ho_Chi_Minh';
const fs = require('fs');
const vm = require('vm');

const doc = tep => ({ tep, nguon: fs.readFileSync(tep, 'utf8') });
const admin = doc('internal/web/admin.html'), portal = doc('internal/portal/portal.html');
/* cat lấy một khai báo cấp cao: hàm tới dấu ngoặc đóng ở cột không, hằng tới hết dòng. */
const cat = ({ tep, nguon }, dau) => {
  const i = nguon.indexOf('\n' + dau);
  if (i < 0) throw new Error(tep + ': không thấy ' + dau);
  return nguon.slice(i, dau.startsWith('const') ? nguon.indexOf('\n', i + 1) : nguon.indexOf('\n}', i) + 2);
};

(async () => {
  const goi = [];
  // Mọi câu trả lời rỗng: phép kiểm chỉ soi đường dẫn, không soi trang vẽ gì.
  const hoi = async p => { goi.push(p); return {}; };
  const ctx = vm.createContext({
    URLSearchParams, ua: { range: '30d', group: 'model', metric: 'token', keyId: '' },
    dungKhoang: '30d', dungDaiLuong: 'token', dungNguon: null, statRange: '30d',
    get: hoi, api: hoi, taiKey: async () => {}, homeLogQuery: () => '',
    val: () => 'sk-thu', $: () => ({}), document: { getElementById: () => ({}) }, dungLuot: () => () => false,
  });
  vm.runInContext([
    cat(admin, 'function uaQuery('), cat(portal, 'const muiGio ='), cat(portal, 'const dungQuery ='),
    cat(portal, 'async function renderHome('), cat(portal, 'async function doCheck('),
  ].join('\n'), ctx);
  goi.push(vm.runInContext('uaQuery()', ctx), vm.runInContext("dungQuery('k_1')", ctx));
  // Dữ liệu rỗng nên hai hàm vẽ dừng giữa chừng, SAU khi đã gửi câu hỏi.
  await vm.runInContext('renderHome()', ctx).catch(() => {});
  await vm.runInContext('doCheck()', ctx).catch(() => {});
  await vm.runInContext('dungNguon()', ctx);

  for (const duong of ['/usage/analytics', '/me/usage', '/me/stats', '/v1/key/check', '/v1/key/usage']) {
    const cau = goi.filter(p => p.split('?')[0] === duong);
    if (!cau.length) throw new Error('không thấy trang gọi ' + duong);
    for (const p of cau) {
      const tz = new URLSearchParams(p.split('?')[1]).get('tz');
      if (tz !== '-420') throw new Error(`${p}: tz = ${tz}, muốn -420 (giờ Việt Nam)`);
    }
  }
  console.log('   năm câu hỏi biểu đồ đều gửi kèm múi giờ người xem');
})().catch(e => { console.error('   ' + e.message); process.exit(1); });
