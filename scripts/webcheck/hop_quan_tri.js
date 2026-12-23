// Cổng hành vi: hộp thoại và biểu mẫu của trang quản trị gửi đúng điều người vận hành
// đã gõ, và nói đúng điều máy chủ biết. Chạy chính mã của trang trên DOM giả.
'use strict';
process.env.TZ = 'Asia/Ho_Chi_Minh';
const { dungTrang, cpa, traLoi, nghi } = require('./trang_gia.js');

const loi = [];
const la = (dieu, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) loi.push(`${dieu}: ${JSON.stringify(got)}, muốn ${JSON.stringify(want)}`); };

const key = { id: 'k_1', user_id: 'u_1', name: 'Key thử', status: 'active', rpm: 60, expires_at: -1 };
const TRA = {
  '/keys/state': key,
  '/users': { users: [{ id: 'u_1', username: 'khach', status: 'active', wallet_mode: 'postpaid', credit_limit: 2500000, balance: 1000000 }] },
  '/cpa/auths': { auths: [], providers: [] },
  '/pricing/effective': { rows: [], hold_default: 1 },
  '/referral/config': { config: { referral_mode: 'percent', referral_tiers: [10], referral_fixed_credit: 0, referral_qualify_recharge: 5000000 } },
};
const gui = [];
const hong = new Set(); // đường đang trả 503
const fetch = async (url, o = {}) => {
  const duong = url.replace(/^.*manager-key-pro/, '').replace(/\?.*/, '');
  if (o.method && o.method !== 'GET') gui.push([duong, o.body && JSON.parse(o.body)]);
  if (hong.has(duong)) return traLoi(503, '{"error":"máy chủ bận"}');
  // Máy chủ cắt danh sách theo limit của lời gọi, không nêu thì 100 dòng.
  const tran = Number((/[?&]limit=(\d+)/.exec(url) || [])[1]) || 100;
  return traLoi(200, cpa(typeof TRA[duong] === 'function' ? TRA[duong](tran) : TRA[duong] || {}));
};

(async () => {
  const t = dungTrang({ fetch, khoPhien: { mkp_key: 'k' } });
  await nghi(60);
  /* lam chạy một đoạn mã của trang, trả các lệnh ghi đã gửi và mọi HTML vẽ ra trong lúc ấy. */
  const lam = async ma => {
    const tuGui = gui.length, tuGhi = t.ghi.length;
    await t.chay(`(async () => { ${ma} })()`);
    await nghi();
    return { gui: gui.slice(tuGui), ve: t.ghi.slice(tuGhi).join('\n') };
  };
  const dat = o => { for (const [id, v] of Object.entries(o)) t.tim(id).value = v; };
  const than = (kq, duong) => (kq.gui.find(g => g[0] === duong) || [])[1];

  /* ===== Ô số để trống không tự thành 0 ===== */
  // Bảng dòng hạn mức và credential cần DOM thật; hai phép đọc ấy không thuộc phép kiểm này.
  t.chay('qbRead = () => ({mode: "rolling", lines: [], valid_until: 0, pkg_refs: []}); pcRead = () => []');
  for (const [ten, mo, luu, duong, du, truong] of [
    ['gói', `await showPackageForm('')`, `savePackage('')`, '/packages',
      { 'pk-name': 'Gói thử', 'pk-price': '10', 'pk-days': '30', 'pk-rpm': '60' },
      { 'pk-price': ['Giá', 'price_credit'], 'pk-days': ['Thời hạn', 'duration_days'], 'pk-rpm': ['Rate limit', 'rpm'] }],
    ['giới hạn của key', `keyTab = 'gioihan'; await navigate('key', 'k_1')`, `saveKeyLimits('k_1')`, '/keys/update',
      { 'kl-rpm': '60' }, { 'kl-rpm': ['RPM', 'rpm'] }],
    ['key mới', `await showCreateKey()`, `doCreateKey()`, '/keys', { 'ck-rpm': '60', 'ck-user': 'u_1' }, { 'ck-rpm': ['Rate limit', 'rpm'] }],
    ['thưởng giới thiệu', `sysTab = 'referral'; await navigate('system')`, `saveReferral()`, '/referral/config',
      { 'rf-fixed': '1', 'rf-qualify': '5' },
      { 'rf-fixed': ['Thưởng cố định', 'referral_fixed_credit'], 'rf-qualify': ['Ngưỡng nạp', 'referral_qualify_recharge'] }],
    ['người dùng', `await openUserManage('u_1')`, `saveUserInfo('u_1')`, '/users/update',
      { 'us-limit': '2.5' }, { 'us-limit': ['Hạn mức nợ', 'credit_limit'] }],
    ['người dùng mới', `showCreateUser()`, `doCreateUser()`, '/users',
      { 'cu-user': 'khachmoi', 'cu-pass': 'mat-khau-thu', 'cu-limit': '0' }, { 'cu-limit': ['Hạn mức nợ', 'credit_limit'] }],
  ]) {
    for (const [o, [nhan, tenTruong]] of Object.entries(truong)) {
      await lam(mo);
      for (const xau of ['', '-1']) {
        dat({ ...du, [o]: xau });
        const kq = await lam(`await ${luu}`);
        la(`${ten}, ô ${nhan} là "${xau}": số lệnh đã gửi`, kq.gui.length, 0);
        la(`${ten}, ô ${nhan} là "${xau}": báo đúng tên ô`, kq.ve.includes(`Ô ${nhan} `), true);
      }
      dat({ ...du, [o]: '0' });
      la(`${ten}, gõ 0 ở ô ${nhan}`, (than(await lam(`await ${luu}`), duong) || {})[tenTruong], 0);
    }
  }

  // Hộp giá thì ô trống nghĩa là theo nguồn, nên chỉ ô có chữ mà không đọc được mới bị chặn.
  // Trình duyệt trả value rỗng cho ô số chứa chữ lạ, chỉ validity nói ra được.
  const giaCu = { 'pr-in': '5', 'pr-out': '9', 'pr-cr': '', 'pr-cw': '', 'pr-hm': '2', 'pr-pc': '' };
  for (const [o, nhan, tran] of [['pr-in', 'Token vào'], ['pr-out', 'Token ra'], ['pr-cr', 'Đọc cache'], ['pr-cw', 'Ghi cache'],
    ['pr-hm', 'Hệ số hold', '1001'], ['pr-pc', 'Giá cố định']]) {
    for (const xau of ['-1', 'chữ lạ', tran].filter(Boolean)) {
      await lam(`await editPrice('m-1')`);
      dat({ ...giaCu, [o]: xau === 'chữ lạ' ? '' : xau });
      t.tim(o).validity = { badInput: xau === 'chữ lạ' };
      const kq = await lam('await savePrice()');
      la(`hộp giá, ô ${nhan} là "${xau}": số lệnh đã gửi`, kq.gui.length, 0);
      la(`hộp giá, ô ${nhan} là "${xau}": báo đúng tên ô`, kq.ve.includes(`Ô ${nhan} `), true);
    }
  }
  await lam(`await editPrice('m-1')`);
  dat(giaCu);
  la('hộp giá đọc được thì gửi, ô trống là theo nguồn', than(await lam('await savePrice()'), '/pricing'),
    { model: 'm-1', input_per_mtok: 5000000, output_per_mtok: 9000000, reasoning_per_mtok: 9000000, cache_read_per_mtok: null, cache_write_per_mtok: null, hold_multiplier: 2 });

  /* ===== Lưu giới hạn khác không dời hạn của key ===== */
  const luc = s => new Date(s + '+07:00').getTime();
  const sang = luc('2026-12-22T10:00:00');
  for (const [ten, han, go, muon] of [
    ['không đụng ô hạn', sang, undefined, sang],
    ['đổi ngày thì hết ngày ấy', sang, '2026-12-25', luc('2026-12-25T23:59:59')],
    ['xoá trống ô hạn', sang, '', -1],
    ['key không hạn, không đụng ô hạn', -1, undefined, -1],
    ['key không hạn, đặt ngày', -1, '2026-12-25', luc('2026-12-25T23:59:59')],
  ]) {
    key.expires_at = han;
    await lam(`keyTab = 'gioihan'; await navigate('key', 'k_1')`);
    if (go !== undefined) dat({ 'kl-expires': go });
    la('hạn key gửi đi, ' + ten, than(await lam(`await saveKeyLimits('k_1')`), '/keys/update').expires_at, muon);
  }
  key.expires_at = -1;

  /* ===== Không đọc được giá thì không mở hộp giá trống ===== */
  hong.add('/pricing/effective');
  const ban = await lam(`await editPrice('m-1')`);
  la('đọc giá hỏng: mở hộp, báo lỗi', [ban.ve.includes('id="pr-in"'), ban.ve.includes('máy chủ bận')], [false, true]);
  hong.clear();
  TRA['/pricing/effective'] = { model: 'm-1', resolved: null, lookup_names: ['m-1'], admin: { model: 'm-1', hold_multiplier: 2.5 } };
  const chuaGia = await lam(`await editPrice('m-1')`);
  la('model chưa có giá: nói miễn phí, hiện hệ số hold đã lưu', [/đang được phục vụ miễn phí/.test(chuaGia.ve), t.tim('pr-hm').value], [true, '2.5']);

  /* ===== Hộp xoá key nói phần CÒN LẠI, đúng đơn vị ===== */
  key.plans = [{ label: 'Gói A', lines: [
    { unit: 'credit', unit_label: 'Credit', total_amount: 10000000, used_amount: 9000000, remaining: 1000000 },
    { unit: 'token', unit_label: 'Token', total_amount: 5000, used_amount: 1500, remaining: 3500 },
    { unit: 'request', unit_label: 'Request', used_amount: 7, remaining: null, unlimited: true }] }];
  const xoa = await lam(`await deleteKey('k_1')`);
  la('hạn mức sẽ mất khi xoá key', [...xoa.ve.matchAll(/<div class="mono"[^>]*>([^<]*)</g)].map(m => m[1]),
    ['$1 Credit còn lại', '3.500 Token còn lại', 'Không giới hạn']);
  delete key.plans;

  /* ===== Menu ⋯ chỉ mời việc làm được, và mời đủ ===== */
  const menu = async ma => [...(await lam(ma)).ve.matchAll(/<button class="[^"]*" onclick="closeMenus\(\);[^"]*">(?:<svg.*?<\/svg>)?([^<]*)</g)].map(m => m[1]);
  const nut = '{getBoundingClientRect: () => ({top: 0, bottom: 0, right: 0})}';
  for (const [status, muon] of [['active', ['Tạm tắt', 'Thu hồi']], ['disabled', ['Bật lại', 'Thu hồi']], ['banned', ['Bật lại']], ['expired', ['Thu hồi']]]) {
    la('việc đổi trạng thái cho key ' + status, (await menu(`keyMenu(${nut}, {id: 'k_1', status: '${status}'})`)).filter(x => ['Tạm tắt', 'Bật lại', 'Thu hồi'].includes(x)), muon);
  }

  /* ===== Dừng cả một tài khoản phải hỏi lại, và không mời với tài khoản hệ thống ===== */
  for (const [ten, muon] of [['system', false], ['khach', true]])
    la('menu của ' + ten + ' có nút Chặn', (await menu(`userMenu(${nut}, {id: 'u_1', username: '${ten}', status: 'active'})`)).includes('Chặn'), muon);
  for (const status of ['banned', 'disabled']) {
    const hoi = await lam(`await setUserStatus('u_1', '${status}')`);
    la(`đặt tài khoản thành ${status}: gửi trước khi xác nhận`, hoi.gui, []);
    const ma = (/callFn\('(cb\d+)'\)/.exec(hoi.ve) || [])[1];
    la(`đặt tài khoản thành ${status}: gửi sau khi xác nhận`, ma && (await lam(`callFn('${ma}')`)).gui, [['/users/status', { id: 'u_1', status }]]);
  }
  la('mở lại tài khoản thì gửi ngay', (await lam(`await setUserStatus('u_1', 'active')`)).gui, [['/users/status', { id: 'u_1', status: 'active' }]]);

  /* ===== Nạp ví: hộp người dùng đang mở thấy số dư mới, chữ gõ dở còn nguyên ===== */
  TRA['/users/recharge'] = { user_id: 'u_1', balance: 11000000 };
  const nap = async (tien, loai) => { await lam(`rechargeUser('u_1')`); dat({ 'rc-amt': tien, ...(loai && { 'rc-reason': loai }) }); return lam(`await doRecharge('u_1')`); };
  await lam(`await navigate('users')`);
  const tuDanhSach = await nap('10');
  la('nạp từ danh sách, không có hộp nào mở', [than(tuDanhSach, '/users/recharge').amount, tuDanhSach.ve.includes('Không thực hiện được')], [10000000, false]);
  await lam(`await openUserManage('u_1')`);
  let oSoDu;
  const timO = t.document.getElementById;
  t.document.getElementById = id => { const o = timO(id); if (id === 'um-balance') oSoDu = o; return o; };
  const tuHop = await nap('10');
  la('nạp từ tab Thông tin: số dư đang hiện, và tab có bị vẽ lại không', [oSoDu && oSoDu.textContent, tuHop.ve.includes('id="us-limit"')], ['$11', false]);
  la('số dư ở tab Ví sau khi nạp', /Số dư ví<\/p><b[^>]*>([^<]*)</.exec((await lam(`umPick('wallet')`)).ve)?.[1], '$11');

  /* ===== Trừ lại tiền nạp nhầm không thu lại thưởng giới thiệu, và hộp nạp nói ra ===== */
  // Tìm xong thì danh sách không có người giới thiệu: tên phải đi kèm hàng của khách.
  TRA['/users'].users.push({ id: 'u_2', username: 'duocmoi', status: 'active', balance: 0, referred_by: 'u_9', referred_by_name: 'nguoimoi' });
  const danhSach = (await lam(`await navigate('users')`)).ve;
  const hop = async id => (await lam(`rechargeUser('${id}')`)).ve;
  const canh = async id => /không thu lại thưởng đã trả/.test(await hop(id));
  la('hộp nạp nhắc thưởng: người tự đến, người được mời', [await canh('u_1'), await canh('u_2')], [false, true]);
  la('cột Giới thiệu và hộp nạp nêu tên người giới thiệu', [danhSach, await hop('u_2')].map(h => [/Do (?:<b>)?nguoimoi(?:<\/b>)? giới thiệu/.test(h), h.includes('u_9')]), [[true, false], [true, false]]);

  /* ===== Thu thưởng về là điều chỉnh: ghi thành nạp tiền thì «User nạp» tụt theo ===== */
  la('lời nhắc chỉ đúng loại phải chọn', /Điều chỉnh/.test(/<p class="note warn">(.*?)<\/p>/.exec(await hop('u_2'))[1]), true);
  const khoan = async (tien, loai) => { const kq = await nap(tien, loai); return [than(kq, '/users/recharge').reason, /<b>(Đã [^<]*)</.exec(kq.ve)?.[1]]; };
  la('loại gửi đi và câu báo: nạp, trừ, thu thưởng, cộng điều chỉnh',
    [await khoan('10'), await khoan('-10'), await khoan('-10', 'adjust'), await khoan('10', 'adjust')],
    [['recharge', 'Đã nạp ví'], ['recharge', 'Đã trừ ví'], ['adjust', 'Đã điều chỉnh ví'], ['adjust', 'Đã điều chỉnh ví']]);

  /* ===== Danh sách chạm trần của lượt đọc thì nói ra, chưa chạm thì thôi ===== */
  const hang = n => Array.from({ length: n }, (_, i) => ({ id: i, created_at: 1, delta: 1, price_credit: 1, status: 'paid' }));
  for (const [ten, tran, dung, mo] of [
    ['sổ cái ví', 200, n => { TRA['/users/ledger'] = t => ({ entries: hang(Math.min(n, t)) }); }, `await openUserManage('u_1', 'wallet')`],
    ['đơn của một người', 200, n => { TRA['/orders'] = t => ({ orders: hang(Math.min(n, t)) }); }, `await openUserManage('u_1', 'orders')`],
    ['đơn hàng', 200, n => { TRA['/orders'] = t => ({ orders: hang(Math.min(n, t)) }); }, `pkgTab = 'don'; await navigate('packages')`],
    ['sổ hạn mức của key', 100, n => { Object.assign(key, { quota_history: hang(n), audit: [], history_limit: 100 }); }, `keyTab = 'lichsu'; await navigate('key', 'k_1')`],
    ['sổ thao tác của key', 100, n => { Object.assign(key, { quota_history: [], audit: hang(n), history_limit: 100 }); }, `keyTab = 'lichsu'; await navigate('key', 'k_1')`],
  ]) {
    const dem = async n => { dung(n); return ((await lam(mo)).ve.match(new RegExp(`>${tran} dòng mới nhất<`, 'g')) || []).length; };
    la(`${ten}: số câu «dòng mới nhất» khi thiếu một dòng và khi chạm trần`, [await dem(tran - 1), await dem(tran)], [0, 1]);
  }

  if (loi.length) { console.error('hộp thoại quản trị sai:\n  ' + loi.join('\n  ')); process.exit(1); }
  console.log('   ô số để trống hay không đọc được thì hỏi lại, không tự thành 0; lưu giới hạn không dời hạn key; đọc giá hỏng thì không mở hộp trống; hộp xoá key nói phần còn lại; key đã thu hồi bật lại được; chặn tài khoản phải xác nhận; nạp xong thì hộp người dùng thấy số dư mới; hộp nạp nhắc thưởng giới thiệu, nêu đúng tên và ghi đúng loại; danh sách bị cắt thì nói ra');
  process.exit(0);
})().catch(e => { console.error('hộp thoại quản trị sai: ' + (e.stack || e.message) + (loi.length ? '\n  ' + loi.join('\n  ') : '')); process.exit(1); });
