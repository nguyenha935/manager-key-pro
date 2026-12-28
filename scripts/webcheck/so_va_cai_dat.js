// Cổng hành vi: trang Hệ thống và trang Log nói đúng điều máy chủ đang giữ.
//
//  - Số mặc định chỉ có ở máy chủ. Trang tự chép thì bản cài mới hiện 30 ngày trong
//    khi phiên sống 14, và lần Lưu đầu tiên ghi con số chép sai xuống thật.
//  - Tuyến nạp ví tắt được từ trang. Ô bí mật để trống là giữ nguyên bí mật cũ, nên
//    tin câu "để trống là tắt" thì người cầm bí mật cũ vẫn cộng được tiền.
//  - Rút ngắn hạn giữ lịch sử là xoá dữ liệu, nên trang hỏi trước khi lưu; kéo dài hay
//    chuyển sang giữ mãi thì không hỏi.
//  - Lọc log "Đang chạy" rồi đổi sang kết quả khác thì chỉ còn kết quả mới. Hai ô cho
//    cùng một điều kiện từng bật lại nhau, nên log trống trơn như chưa có request nào.
//  - Sổ thao tác tìm và đếm trên cả sổ, không chỉ trên trang đang tải.
//  - Bấm Sau nhanh hơn trang vẽ thì dừng ở trang cuối, không ra một trang trống.
'use strict';
const fs = require('fs');
const path = require('path');
const { dungTrang, cpa, traLoi, nghi } = require('./trang_gia.js');

const loi = [];
const la = (dieu, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) loi.push(`${dieu}: ${JSON.stringify(got)}, muốn ${JSON.stringify(want)}`); };

/* Câu trả lời của một máy chủ chưa ai đặt gì: đã kèm mặc định thật. */
const caiDat = { user_log_columns: 'time,key,model,result,latency,input,output,cost', session_ttl_days: '14', min_password_len: '8',
  login_lock_after: '5', public_auth_rpm: '10', portal_path: '/user', full_log_retention_hours: '72', history_retention_days: '90' };
const TRA = {
  '/settings': () => ({ settings: caiDat }),
  '/portal/status': () => ({ listening: true, api_port: 8317, api_addr: diaChiAPI, portal: { running: true, path: duongTrang, addr: '127.0.0.1:8788', tunnel_mode: 'off', ...duongHam } }),
  '/logs': () => ({ logs: [], total: tongLog, full_retention_hours: caiDat.full_log_retention_hours }),
  '/logs/config': () => ({ global: 'normal', keys: [], modes: ['normal', 'full', 'error_only'] }),
  '/audit': () => ({ audit: [{ id: 1, actor: 'management', action: 'settings.set', detail: 'x', key_id: '', user_id: '', ip: '', created_at: 1 }], total: 251, actions: ['portal.login', 'settings.set'] }),
  '/cpa/auths': () => ({ auths: [], providers: [] }),
};
let tongLog = 0, diaChiAPI = '127.0.0.1:8317', duongTrang = '/user', duongHam = {};
const goi = [];
const fetch = async (url, o = {}) => {
  const [duong, hoi] = url.replace(/^.*manager-key-pro/, '').split('?');
  goi.push({ cach: o.method || 'GET', duong, hoi: Object.fromEntries(new URLSearchParams(hoi)), than: o.body ? JSON.parse(o.body) : null });
  return traLoi(200, cpa(TRA[duong] ? TRA[duong]() : {}));
};
const gui = duong => goi.filter(g => g.cach === 'POST' && g.duong === duong).map(g => g.than);

(async () => {
  const t = dungTrang({ fetch, khoPhien: { mkp_key: 'k' } });
  await nghi(60);
  const trang = dau => t.ghi.filter(h => h.includes(dau)).pop() || '';
  const bamXacNhan = async () => { await t.chay(/callFn\('cb\d+'\)/.exec(trang('callFn('))[0]); await nghi(); };
  const mo = tab => t.chay(`(async () => { sysTab = '${tab}'; await navigate('system'); })()`);

  /* ---- mặc định của máy chủ ---- */
  await mo('portal');
  const cot = [...trang('id="uc-list"').matchAll(/<input type="checkbox" value="(\w+)" checked/g)].map(m => m[1]);
  la('cột khách đang thấy khi chưa ai đặt', cot.sort().join(), caiDat.user_log_columns.split(',').sort().join());
  t.tim('pt-path').value = ' ';
  await t.chay('savePortal()');
  la('đường dẫn trang để trống gửi rỗng', gui('/settings').pop().portal_path, '');

  /* ---- mẫu cấu hình trỏ về nơi CPA thật sự nghe ---- */
  const mau = () => t.chay("Object.values(_guideSnips).join('\\n').match(/[\\d.]+:8317/g).filter((x, i, a) => a.indexOf(x) === i).join()");
  la('mẫu khi CPA nghe mọi interface', mau(), '127.0.0.1:8317');
  la('khách trong mạng gọi vào', /class="url">http:\/\/&lt;IP máy chủ&gt;:8317\/v1/.test(trang('Địa chỉ API cho khách')), true);
  diaChiAPI = '192.0.2.7:8317';
  duongTrang = '';
  await mo('portal');
  la('mẫu khi CPA chỉ nghe một địa chỉ', mau(), '192.0.2.7:8317');
  la('khách trong mạng gọi đúng địa chỉ ấy', /class="url">http:\/\/192\.0\.2\.7:8317\/v1/.test(trang('Địa chỉ API cho khách')), true);
  la('trang nằm ở gốc thì hướng dẫn nói ra', /đang nằm ở gốc/.test(trang('Địa chỉ API cho khách')), true);

  for (const d of ['localhost:8317', '[::1]:8317']) {
    diaChiAPI = d;
    await mo('portal');
    la(`CPA nghe ở ${d} thì khách không nhận địa chỉ của chính máy họ`, /class="url">http:\/\/&lt;IP máy chủ&gt;:8317\/v1/.test(trang('Địa chỉ API cho khách')), true);
  }

  /* ---- trang ở gốc của một tên miền thì API không chung được tên miền ấy ---- */
  duongHam = { tunnel_mode: 'named' };
  Object.assign(caiDat, { portal_public_url: 'https://khach.example.com', portal_path: '/' });
  await mo('portal');
  la('trang ở gốc thì không đưa địa chỉ API sai', /khach\.example\.com\/v1/.test(trang('Địa chỉ API cho khách')), false);
  await mo('settings');
  la('địa chỉ nạp ví không có hai gạch chéo', [/khach\.example\.com\/webhook\/recharge/, /com\/\/webhook/].map(x => x.test(trang('/webhook/recharge'))), [true, false]);
  Object.assign(caiDat, { portal_public_url: undefined, portal_path: '/user' });

  /* ---- đường hầm đang lên, đã lên và đã chết là ba chuyện ---- */
  duongTrang = '/user';
  const ham = async h => { duongHam = { tunnel_mode: 'quick', ...h }; await mo('portal'); const x = trang('Địa chỉ API cho khách');
    return [/đang khởi động/.test(x), /portalRestartTunnel/.test(x), /tạm dùng cổng nội bộ/.test(x)]; };
  la('đường hầm đang khởi động', await ham({ tunnel_up: true, tunnel_url: '' }), [true, false, true]);
  la('đường hầm đã có địa chỉ', await ham({ tunnel_up: true, tunnel_url: 'https://x.trycloudflare.com' }), [false, true, false]);
  la('đường hầm đã chết thì bật lại được', await ham({ tunnel_up: false, tunnel_url: '', tunnel_error: 'exit status 1' }), [false, true, true]);
  duongHam = {};

  /* ---- mẫu công bố không để trang quản trị của CPA ra Internet ---- */
  diaChiAPI = '127.0.0.1:8317';
  duongTrang = '/user';
  await mo('portal');
  const mauCua = async k => t.chay(`_guideSnips.${k}`);
  for (const k of ['cfYml', 'caddy', 'nginx']) {
    const m = await mauCua(k), chan = m.search(/management\\?\.html/), api = m.lastIndexOf('127.0.0.1:8317');
    la(`mẫu ${k} chặn trang quản trị trước khi đẩy về CPA`, chan > 0 && chan < api && ['v0/management', 'v8/management', 'v0/resource'].every(d => m.includes(d)), true);
  }
  // Chú thích và chữ giữ chỗ (<MÃ TUNNEL>) dịch theo từng bản, nên chỉ so phần có tác dụng.
  const dongLenh = s => s.split('\n').map(d => d.replace(/\s*#.*$/, '').replace(/<[^>]*>/g, '<>')).filter(d => d.trim()).join('\n');
  for (const tep of ['CAI-DAT.md', 'INSTALL.md']) {
    const taiLieu = dongLenh(fs.readFileSync(path.join(__dirname, '../../docs', tep), 'utf8'));
    for (const k of ['cfYml', 'caddy']) la(`${tep} mang đúng mẫu ${k}`, taiLieu.includes(dongLenh(await mauCua(k))), true);
  }

  await mo('settings');
  const o = ['st-minpw', 'st-lock', 'st-ttl', 'st-authrpm'];
  const khoa = ['min_password_len', 'login_lock_after', 'session_ttl_days', 'public_auth_rpm'];
  const luu = async () => { await t.chay('saveSettings()'); await nghi(); const b = gui('/settings').pop(); return khoa.map(k => b[k]); };
  la('bốn ô số hiện mặc định máy chủ khai', o.map(id => t.tim(id).value), ['8', '5', '14', '10']);
  la('lưu mà không sửa gửi đúng các số ấy', await luu(), ['8', '5', '14', '10']);
  o.forEach(id => { t.tim(id).value = ''; });
  la('ô xoá trống gửi rỗng, để máy chủ dùng mặc định', await luu(), ['', '', '', '']);
  o.forEach(id => { t.tim(id).value = '0'; });
  la('số 0 chỉ có nghĩa ở trần xác thực', await luu(), ['', '', '', '0']);

  /* ---- hạn giữ lịch sử: rút ngắn là xoá dữ liệu nên phải hỏi ---- */
  const luuHan = async (dangCo, go) => {
    caiDat.history_retention_days = dangCo;
    await mo('settings');
    t.tim('st-lichsu').value = go;
    const n = gui('/settings').length;
    t.chay('saveSettings()'); await nghi();
    const guiNgay = gui('/settings').length > n;
    if (!guiNgay) await bamXacNhan();
    return [guiNgay, gui('/settings').pop().history_retention_days];
  };
  la('không đổi hạn giữ thì lưu ngay', await luuHan('90', '90'), [true, '90']);
  la('kéo dài hạn giữ thì lưu ngay', await luuHan('90', '365'), [true, '365']);
  la('chuyển sang giữ mãi thì lưu ngay', await luuHan('90', '0'), [true, '0']);
  la('số máy chủ sẽ từ chối thì gửi thẳng để nhận lý do', await luuHan('90', '9'), [true, '9']);
  la('rút ngắn hạn giữ thì hỏi trước', await luuHan('90', '30'), [false, '30']);
  la('từ giữ mãi sang có hạn thì hỏi trước', await luuHan('0', '365'), [false, '365']);
  la('xoá trống ô hạn giữ thì hỏi trước', await luuHan('365', ''), [false, '']);
  la('đang giữ mãi mà không đụng tới thì lưu ngay', await luuHan('0', '0'), [true, '0']);
  caiDat.history_retention_days = '90';
  await mo('settings');

  /* ---- tắt tuyến nạp ví ---- */
  const nutTat = () => trang('id="st-tgsecret"').includes('tatTuyenNapVi()');
  la('chưa đặt bí mật thì không có nút Tắt tuyến', nutTat(), false);
  caiDat.telegram_webhook_secret = 'bi-mat-cu';
  await mo('settings');
  la('đã đặt bí mật thì có nút Tắt tuyến', nutTat(), true);
  await t.chay('saveSettings()');
  la('lưu với ô bí mật để trống không gửi khoá ấy', 'telegram_webhook_secret' in gui('/settings').pop(), false);
  const truoc = gui('/settings').length;
  t.chay('tatTuyenNapVi()');
  la('bấm Tắt tuyến phải hỏi trước', gui('/settings').length, truoc);
  await bamXacNhan();
  la('xác nhận thì xoá bí mật', gui('/settings').slice(truoc), [{ telegram_webhook_secret: '' }]);

  /* ---- cấu hình log ---- */
  const giu = () => t.tim('lg-ttl').value;
  const luuLog = async () => { await t.chay('saveLogConfig()'); await nghi(); return gui('/settings').pop().full_log_retention_hours; };
  await t.chay(`navigate('logs')`);
  la('ô giữ nội dung hiện số máy chủ khai', giu(), '72');
  la('chỉ đổi chế độ log thì số giờ gửi lại y nguyên', await luuLog(), '72');
  t.tim('lg-ttl').value = '';
  la('ô giờ xoá trống gửi rỗng', await luuLog(), '');
  la('lưu xong vẽ lại đúng số đang dùng', giu(), '72');

  /* ---- lọc theo kết quả ---- */
  const locLog = async ketQua => {
    t.tim('lf-outcome').value = ketQua;
    t.chay('logApply()'); await nghi();
    const { outcome, running } = goi.filter(g => g.duong === '/logs').pop().hoi;
    return [outcome, running, t.tim('lf-outcome').value];
  };
  la('lọc Đang chạy', await locLog('running'), [undefined, '1', 'running']);
  la('đổi từ Đang chạy sang Thành công', await locLog('ok'), ['ok', undefined, 'ok']);
  la('bỏ lọc kết quả', await locLog(''), [undefined, undefined, '']);
  t.chay(`openLogs({running: '1'})`); await nghi();
  la('mở log với lọc đang chạy', t.tim('lf-outcome').value, 'running');

  /* ---- bấm Sau liền tay ---- */
  const bamSau = async ham => { for (let i = 0; i < 4; i++) t.chay(ham + '(1)'); await nghi(); };
  const cuoi = duong => goi.filter(g => g.duong === duong).pop().hoi.offset;
  tongLog = 120;
  t.chay(`openLogs({})`); await nghi();
  await bamSau('logPage');
  la('log có 3 trang, bấm Sau bốn lần liền', [cuoi('/logs'), /Trang \d+ \/ \d+/.exec(trang('logPage('))[0]], ['100', 'Trang 3 / 3']);
  tongLog = 0;
  t.chay(`logPage(0)`); await nghi();
  la('log vừa hết dòng thì về trang đầu', [cuoi('/logs'), /Trang \d+ \/ \d+/.exec(trang('logPage('))[0]], ['0', 'Trang 1 / 1']);

  /* ---- sổ thao tác ---- */
  const hoiSo = () => goi.filter(g => g.duong === '/audit').pop().hoi;
  const chanTrang = () => /<div class="pagination"><span>([^<]*)/.exec(trang('id="au-q"'))[1];
  const nutTrang = d => !/disabled/.test(new RegExp(`<button[^>]*auditPage\\(${d}\\)[^>]*>`).exec(trang('id="au-q"'))[0]);
  await mo('audit');
  la('mở sổ hỏi trang đầu', hoiSo(), { limit: '100', offset: '0' });
  la('ô chọn thao tác lấy danh sách của cả sổ', t.tim('au-action').options.map(x => x.value), ['', 'portal.login', 'settings.set']);
  la('chân trang nói tổng thật', chanTrang(), '251 dòng · Trang 1 / 3 · Giữ vĩnh viễn');
  la('trang đầu chỉ tới được trang sau', [nutTrang(-1), nutTrang(1)], [false, true]);
  t.chay('auditPage(1)'); await nghi();
  t.chay('auditPage(1)'); await nghi();
  la('trang ba', [hoiSo().offset, nutTrang(-1), nutTrang(1)], ['200', true, false]);
  t.chay('auditPage(-2)'); await nghi();
  await bamSau('auditPage');
  la('sổ có 3 trang, bấm Sau bốn lần liền', [hoiSo().offset, chanTrang()], ['200', '251 dòng · Trang 3 / 3 · Giữ vĩnh viễn']);
  t.tim('au-q').value = ' claude-x '; t.tim('au-action').value = 'settings.set';
  t.chay('auditApply()'); await nghi();
  la('tìm chữ do máy chủ làm, và về trang đầu', hoiSo(), { limit: '100', offset: '0', action: 'settings.set', q: 'claude-x' });

  if (loi.length) { console.error('trang Hệ thống và Log sai:\n  ' + loi.join('\n  ')); process.exit(1); }
  console.log('   số mặc định lấy từ máy chủ, tuyến nạp ví tắt được, đổi lọc kết quả ra đúng log, sổ thao tác tìm trên cả sổ, bấm Sau nhanh dừng ở trang cuối');
  process.exit(0);
})().catch(e => { console.error('trang Hệ thống và Log sai: ' + e.stack + (loi.length ? '\n  ' + loi.join('\n  ') : '')); process.exit(1); });
