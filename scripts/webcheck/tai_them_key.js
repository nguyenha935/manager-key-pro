// Cổng hành vi: nút Tải thêm key thật sự thêm key, và mất đi khi đã tải hết.
//
// Trang từng gắn trang kế vào danh sách rồi vẽ lại, mà lần vẽ lại đọc lại trang
// đầu: người có hơn 50 key bấm bao nhiêu lần cũng chỉ thấy 50 key đầu. Máy chủ
// giả trả tối đa 200 key mỗi lượt, đúng trần của tuyến /me/keys.
'use strict';
const moTab = require('./trang_khach.js');

async function bamToiHet(tong) {
  const kho = Array.from({ length: tong }, (_, i) => ({ id: 'k_' + (i + 1), created_at: tong - i, name: 'key ' + (i + 1) }));
  let luotDocKey = 0;
  const tab = moTab((_, u) => {
    if (u.pathname === '/me') return [200, { user: { username: 'khach' } }];
    if (u.pathname !== '/me/keys') return [200, {}];
    luotDocKey++;
    const q = u.searchParams, sau = kho.findIndex(k => k.id === q.get('cursor_id')) + 1;
    const cuoi = sau + Math.min(Number(q.get('limit')) || 50, 200);
    return [200, { keys: kho.slice(sau, cuoi), next_cursor: cuoi < tong ? { created_at: kho[cuoi - 1].created_at, id: kho[cuoi - 1].id } : undefined }];
  });
  const thay = [];
  for (let lan = 0; lan < 10; lan++) {
    await tab.nghi();
    const trang = tab.o('page').innerHTML;
    const ma = [...trang.matchAll(/go\('key','(k_\d+)'\)/g)].map(m => m[1]);
    if (new Set(ma).size !== ma.length) throw new Error(`${tong} key: có key hiện hai lần`);
    thay.push(ma.length);
    if (!trang.includes('loadMoreKeys()')) break;
    await tab.chay('loadMoreKeys()');
  }
  return { thay: thay.join(' '), luotDocKey };
}

(async () => {
  for (const [tong, muon] of [[270, '50 100 150 200 250 270'], [50, '50'], [0, '0']]) {
    const { thay, luotDocKey } = await bamToiHet(tong);
    if (thay !== muon) throw new Error(`${tong} key, bấm Tải thêm key tới hết: thấy ${thay}\n  muốn: ${muon}`);
    if (tong <= 50 && luotDocKey !== 1) throw new Error(`${tong} key mà đọc danh sách ${luotDocKey} lượt, muốn 1`);
  }
  console.log('   270 key: mỗi lần bấm thêm 50, không trùng, hết key thì hết nút');
})().catch(e => { console.error('   ' + e.message); process.exit(1); });
