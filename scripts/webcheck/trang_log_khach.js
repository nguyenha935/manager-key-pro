// Cổng hành vi: bấm Sau liền mấy lần ở bảng log của khách dừng ở trang cuối.
//
// Nút lật trang còn nguyên trong lúc chờ máy chủ, nên bấm đúp từng đi quá trang cuối
// và bảng nói "Chưa có request nào" với người có hàng trăm request.
'use strict';
const moTab = require('./trang_khach.js');

const TONG = 120;
async function bamLien(mo, trang, lat, pager) {
  let cuoi = 0;
  const tab = moTab((_, u) => {
    if (u.pathname === '/me') return [200, { user: { username: 'khach' } }];
    if (u.pathname === '/me/keys') return [200, { keys: [{ id: 'k_1', name: 'key 1' }] }];
    if (u.pathname !== '/me/logs') return [200, {}];
    cuoi = Number(u.searchParams.get('offset'));
    return [200, { total: TONG, logs: [] }];
  });
  await tab.nghi();
  await tab.chay(mo);
  await tab.nghi();
  await tab.chay(`${trang} = 2; ${lat}(1); ${lat}(1); ${lat}(1)`);
  await tab.nghi();
  return cuoi + ' ' + (/trang 3 \/ 3/.test(tab.o(pager).innerHTML) ? 'trang 3 / 3' : tab.o(pager).innerHTML.replace(/<[^>]*>/g, ' '));
}

(async () => {
  for (const [ten, ...ca] of [
    ['Bảng điều khiển', "go('home')", 'homePage', 'homeLogPage', 'home-pager'],
    ['trang key', "keyTab = 'log'; go('key', 'k_1')", 'keyLogPage', 'keyLogPageGo', 'key-pager'],
  ]) {
    const co = await bamLien(...ca);
    if (co !== '100 trang 3 / 3') throw new Error(`${ten}: bấm Sau ba lần từ trang 2/3 thì tới offset ${co}\n  muốn: 100 trang 3 / 3`);
  }
  console.log('   bấm Sau liền tay ở hai bảng log của khách dừng ở trang cuối');
})().catch(e => { console.error('   ' + e.message); process.exit(1); });
