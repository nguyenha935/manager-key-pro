// Cổng hành vi: một khoá quản trị đã bị từ chối không bao giờ được gửi lần thứ hai.
//
// CPA đếm mỗi lời gọi mang khoá sai; lần thứ năm thì khoá địa chỉ 30 phút và từ chối cả
// khoá đúng bằng 403 (đo trên 8.1.2). Bản trước 2026-12-22 gửi khoá đã nhớ cho cả loạt
// lời gọi lúc mở trang, rồi thử lại nó ở mọi nhịp quét, nên đổi khoá quản trị xong là
// trang tự khoá địa chỉ của người vận hành trong một giây. Cổng này chạy THẬT mã trang
// trước một máy chủ giả đếm như CPA.
'use strict';
const { dungTrang, cpa, traLoi, nghi } = require('./trang_gia.js');

const loi = [];
const can = (dieu, that, ghi) => { if (!that) loi.push(dieu + (ghi === undefined ? '' : ': ' + JSON.stringify(ghi))); };

/* mayChu đếm như AuthenticateManagementKey: đang bị khoá thì 403 trước khi so khoá, đủ
 * năm lần sai thì khoá, đúng thì xoá số đếm. Không mang khoá cũng là một lần sai. */
function mayChu(dung) {
  const m = { dung, sai: [], goi: 0, dem: 0, khoaToi: '', chuaDoc: 0 };
  m.fetch = async (url, o) => {
    m.goi++;
    await nghi(2);
    if (m.khoaToi) return traLoi(403, JSON.stringify({ error: 'IP banned due to too many failed attempts. Try again in ' + m.khoaToi }));
    const k = String((o.headers || {}).Authorization || '').replace(/^Bearer ?/, '');
    if (k !== m.dung) {
      m.sai.push(k);
      if (++m.dem >= 5) m.khoaToi = '30m0s';
      return traLoi(401, JSON.stringify({ error: 'invalid management key' }));
    }
    m.dem = 0;
    m.chuaDoc++;
    const r = traLoi(200, cpa({})), doc = r.text;
    r.text = () => { m.chuaDoc--; return doc(); };
    return r;
  };
  return m;
}
const vaoDuoc = t => /class="nav-tabs"/.test(t.tim('root').innerHTML);

(async () => {
  // 1. Khoá cũ nằm ở cả chỗ nhớ của trang lẫn kho của panel, rồi panel có khoá mới.
  let m = mayChu('moi');
  const kho = { 'mkp.key': JSON.stringify('cu'), managementKey: 'cu' }, khoPhien = {};
  let t = dungTrang({ fetch: m.fetch, kho, khoPhien });
  await nghi(250);
  can('mở trang với khoá cũ chỉ gửi nó một lần', m.sai.length === 1 && !m.khoaToi, { sai: m.sai.length, biKhoa: !!m.khoaToi });
  can('bị từ chối thì trang vẫn quét chứ không vào', !vaoDuoc(t));
  can('trang quên khoá hỏng ở chỗ nhớ của mình', kho['mkp.key'] === undefined, kho['mkp.key']);
  // 2. Tải lại trang: kho của panel vẫn còn khoá cũ.
  t = dungTrang({ fetch: m.fetch, kho, khoPhien });
  await nghi(120);
  can('tải lại trang không gửi lại khoá đã bị từ chối', m.sai.length === 1, m.sai.length);
  // 3. Dán lại đúng khoá ấy bằng tay.
  t.chay('showGate()'); t.tim('gate-key').value = 'cu';
  await t.chay('useGateKey()');
  can('dán lại khoá đã bị từ chối cũng không gửi', m.sai.length === 1, m.sai.length);
  can('có nói vì sao không gửi', t.ghi.some(h => h.includes('đã bị máy chủ từ chối')));
  t.chay('timKhoa()');
  kho.managementKey = 'moi';
  await nghi(120);
  can('panel có khoá mới thì tự vào và nhớ lại', vaoDuoc(t) && kho['mkp.key'] === JSON.stringify('moi') && m.sai.length === 1, { vao: vaoDuoc(t), nho: kho['mkp.key'], sai: m.sai.length });

  // Trình duyệt giữ đường nối của một câu trả lời không ai đọc; sáu câu là cả trang đứng.
  can('mọi câu trả lời đều được đọc hết', m.chuaDoc === 0, m.chuaDoc);

  // 4. Đổi khoá trong lúc trang đang mở: quay lại thẻ rồi mở một trang gửi tám lời gọi.
  m.dung = 'moi-hon';
  (t.nghe.visibilitychange || []).forEach(f => f());
  await t.chay(`navigate('key', 'k_1')`);
  await nghi(60);
  can('khoá đổi giữa chừng chỉ tốn một lần sai', m.sai.length === 2 && !m.khoaToi, { sai: m.sai, biKhoa: !!m.khoaToi });
  kho.managementKey = 'moi-hon';
  await nghi(120);
  can('rồi tự vào bằng khoá mới', vaoDuoc(t));
  t.chay(`khoaBiTuChoi('moi', 401)`);
  can('câu trả lời muộn của khoá cũ không xoá khoá mới', kho['mkp.key'] === JSON.stringify('moi-hon') && vaoDuoc(t), kho['mkp.key']);

  // 5. Địa chỉ đang bị CPA khoá: dừng hẳn, giữ khoá đúng, nói còn bao lâu.
  m = mayChu('dung'); m.khoaToi = '29m40s';
  const kho5 = { 'mkp.key': JSON.stringify('dung') };
  t = dungTrang({ fetch: m.fetch, kho: kho5 });
  await nghi(120);
  can('bị khoá địa chỉ thì hỏi một lần rồi dừng', m.goi === 1, m.goi);
  can('khoá đúng không bị quên', kho5['mkp.key'] === JSON.stringify('dung'), kho5['mkp.key']);
  const o = t.tim('gate-mo');
  can('nói thời gian còn lại bằng lời thường', !!o && /^Mở lại sau 29 phút (40|39) giây\.$/.test(o.textContent), o && o.textContent);
  m.khoaToi = '';
  t.chay('timKhoa()');
  await nghi(60);
  can('hết hạn khoá, bấm Thử lại là vào', vaoDuoc(t));

  // 6. 403 vì lý do khác thì nói lời của CPA, không đếm giờ.
  t = dungTrang({ fetch: async () => traLoi(403, '{"error":"remote management disabled"}'), kho: { 'mkp.key': JSON.stringify('dung') } });
  await nghi(60);
  can('403 khác hiện nguyên lời CPA', /remote management disabled/.test(t.tim('root').innerHTML) && !t.tim('gate-mo'));

  if (loi.length) { console.error('khoá quản trị bị từ chối vẫn được gửi lại:\n  ' + loi.join('\n  ')); process.exit(1); }
  console.log('   khoá bị từ chối chỉ gửi một lần, qua cả tải lại trang; 403 thì dừng và nói còn bao lâu');
  process.exit(0);
})().catch(e => { console.error('khoá quản trị: ' + e.message + (loi.length ? '\n  ' + loi.join('\n  ') : '')); process.exit(1); });
