// Cổng hành vi: trần đặt trong trang tới máy chủ đúng như đã đặt.
//
//  - Trần "trọn đời" của key trên một credential là chu kỳ 0 giờ. Bản trước viết
//    `Number(x)||24`, nên 5 đô cho cả đời key gửi đi thành 5 đô mỗi ngày.
//  - Thêm trần cho một nguồn đã có trần thì mở trần đang có ra sửa. Bản trước gửi
//    thẳng, và máy chủ thay trần tiền đang canh tài khoản bằng trần mới.
'use strict';
const { dungTrang, cpa, traLoi, nghi } = require('./trang_gia.js');

const loi = [];
const la = (dieu, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) loi.push(`${dieu}: ${JSON.stringify(got)}, muốn ${JSON.stringify(want)}`); };
const gui = [];
const key = { id: 'k_1', user_id: 'u_1', bindings: [
  { account_ref: 'codex:a', enabled: true, cap_kind: 'manual', cap_dimension: 'credit', cap_amount: 5000000, cap_window_hours: 0 },
  { account_ref: 'codex:b', enabled: true, cap_kind: 'manual', cap_dimension: 'token', cap_amount: 7, cap_window_hours: 5 },
  { account_ref: 'codex:c', enabled: true, cap_kind: 'none' }] };
const TRA = {
  '/keys/state': key,
  '/cpa/auths': { auths: [{ id: 'a', provider: 'codex' }, { id: 'b', provider: 'kiro' }], providers: [] },
  '/pricing/effective': { rows: [], hold_default: 1 },
  '/source-caps': { caps: [{ ref: 'codex', dimension: 'credit', amount: 5000000, window_hours: 24, used: 0 }] },
};
const fetch = async (url, o = {}) => {
  const duong = url.replace(/^.*manager-key-pro/, '').replace(/\?.*/, '');
  if (o.method === 'POST') gui.push([duong, JSON.parse(o.body)]);
  return traLoi(200, cpa(TRA[duong] || {}));
};
(async () => {
  const t = dungTrang({ fetch, khoPhien: { mkp_key: 'k' } });
  await nghi(60);
  await t.chay(`(async () => { keyTab = 'nguon'; await navigate('key', 'k_1'); await saveBoundCredentials('k_1'); })()`);
  const gan = (gui.find(g => g[0] === '/keys/bindings') || [])[1];
  la('chu kỳ gửi đi của ba credential', gan && gan.bindings.map(b => b.cap_window_hours), [0, 5, 24]);

  await t.chay(`(async () => { priceTab = 'cred'; await navigate('pricing'); })()`);
  const caps = () => gui.filter(g => g[0] === '/source-caps').map(g => g[1]);
  t.chay(`editSourceCap('')`);
  t.tim('sc-ref').value = 'codex';
  t.chay(`scNguonDoi()`);
  const hop = t.ghi.filter(h => h.includes('id="sc-ref"')).pop();
  la('chọn nguồn đã có trần ở hộp Thêm thì mở hộp Sửa', [/Sửa trần trên nguồn/.test(hop), / id="sc-amt"[^>]*value="5"/.test(hop), /saveSourceCap\(true\)/.test(hop)], [true, true, true]);

  t.chay(`closeAllDialogs(); editSourceCap('')`);
  t.tim('sc-ref').value = 'kiro'; t.tim('sc-dim').value = 'request'; t.tim('sc-amt').value = '1000'; t.tim('sc-win').value = '1';
  t.chay(`scNguonDoi()`);
  await t.chay(`saveSourceCap(false)`);
  la('thêm trần cho nguồn chưa có', caps(), [{ ref: 'kiro', dimension: 'request', amount: 1000, window_hours: 1, replace: false }]);

  if (loi.length) { console.error('trần không được lưu đúng:\n  ' + loi.join('\n  ')); process.exit(1); }
  console.log('   trần trọn đời gửi đi là 0 giờ, thêm trên nguồn đã có trần thì chuyển sang sửa');
  process.exit(0);
})().catch(e => { console.error('trần không được lưu đúng: ' + e.message + (loi.length ? '\n  ' + loi.join('\n  ') : '')); process.exit(1); });
