// Cổng hành vi: lớp mã HTML của CPA được gỡ ĐÚNG MỘT LẦN, ở đúng một chỗ.
//
// CPA mã hoá HTML mọi chuỗi trong câu trả lời JSON của plugin. Bản trước 2026-12-22
// chỉ gỡ ở vài chỗ hiện ra màn hình, nên mỗi lần Lưu gửi trả chuỗi đã mã: tên key
// "Tom & Jerry" thành "Tom &amp; Jerry", rồi "Tom &amp;amp; Jerry", còn địa chỉ và
// mật khẩu proxy của một nguồn thì hỏng hẳn. Cổng này chạy THẬT mã trang trước một máy
// chủ giả mã hoá như CPA, hỏi hai câu:
//   - lưu đi lưu lại có giữ nguyên chuỗi không;
//   - gỡ mã rồi thì mọi chỗ vẽ có tự thoát không, vì từ nay CPA không thoát hộ nữa.
'use strict';
const { dungTrang, cpa, traLoi, nghi, soiHTML, DAU } = require('./trang_gia.js');

const loi = [];
const la = (dieu, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) loi.push(`${dieu}: ${JSON.stringify(got)}, muốn ${JSON.stringify(want)}`); };

const TEN = `Tom & "Jerry's" <b> &amp; &#39; &quot;`;
const NCC = 'nha' + DAU, CRED = 'cred' + DAU, MODEL = 'model' + DAU;
/* Dữ liệu giả mang DAU ở mọi chuỗi khách, nhà cung cấp hay người vận hành đặt được. */
const kho = {
  key: { id: 'k_1', user_id: 'u_1', username: 'u' + DAU, name: TEN, masked: 'sk-…' + DAU, state: 'Đang dùng', status: 'active', expires_at: -1,
    allowed_providers: [NCC], allowed_models: [MODEL], ip_allowlist: [], plans: [], logs: [], bindings: [], quota_history: [],
    audit: [{ created_at: 1, actor: 'a' + DAU, action: 'b' + DAU, detail: 'c' + DAU, ip: 'd' + DAU }] },
  nguon: { id: 'mkp-embed:1', name: TEN, dialect: 'openai', base_url: 'https://x.test/v1?a=1&b="2"', proxy_url: 'http://u:p&w@x.test', keys: [], borrow_refs: [],
    models: [{ name: 'm' + DAU, alias: 'n' + DAU }], error: 'e' + DAU },
};
const TRA = {
  'GET /health': () => ({ schema_version: 22 }),
  'GET /keys/state': () => kho.key,
  'POST /keys/update': b => { Object.assign(kho.key, b); return kho.key; },
  'GET /keys': () => ({ keys: [kho.key] }),
  'GET /users': () => ({ users: [{ id: 'u_1', username: 'u' + DAU, status: 'tt' + DAU, role: 'user', referral_code: 'r' + DAU, telegram_id: 7, telegram_name: 't' + DAU }] }),
  'GET /packages': () => ({ packages: [{ id: 'p_1', name: 'goi' + DAU, description: 'ta' + DAU, cred_dead: ['x' + DAU], credentials: [{ account_ref: NCC }],
    windows: [{ dimension: 'token', total_amount: 5, window_hours: 24, scope_models: [MODEL], scope_refs: [NCC] }] }] }),
  'GET /orders': () => ({ orders: [{ id: 'o', user_id: 'u_1', username: 'u' + DAU, package_name: 'goi' + DAU, kind: 'k', status: 's' + DAU, price_credit: 1 }] }),
  'GET /cpa/auths': () => ({ auths: [{ id: CRED, provider: NCC, label: 'nhan' + DAU, status: 'la' + DAU, status_message: 'vi' + DAU, base_url: 'https://' + DAU }],
    providers: [{ provider: NCC, accounts: 1 }], provider_labels: { [NCC]: 'Ten' + DAU } }),
  'GET /cpa/models': () => ({ models: [{ model: MODEL }] }),
  'GET /pricing/effective': () => ({ hold_default: 1, rows: [{ model: MODEL, provider: NCC, origin: 'base:provider:n' + DAU }, { model: 'x' + MODEL, origin: 'alias:' + MODEL }, { model: 'y', origin: 'la' + DAU }, { model: 'cb' + DAU, origin: 'combo', admin_set: true }],
    sync_state: JSON.stringify({ at: 1, reason: 'ld' + DAU, sources: [{ source: 'provider:n' + DAU, state: 'st' + DAU, error: 'er' + DAU }] }) }),
  'GET /pricing/alias': () => ({ alias: [{ alias: 'al' + DAU, target: MODEL, note: 'gc' + DAU }] }),
  'GET /embeddings': () => ({ marks: ['dd' + DAU], providers: [kho.nguon], scan: { error: 'quet' + DAU },
    targets: [{ credential_id: CRED, model: MODEL, label: 'nhan' + DAU, kind: 'k' + DAU, dialect: 'openai', state: 'failed', detail: 'vi' + DAU, detected_by: 'd' + DAU, is_cluster: true,
      members: [{ credential_id: CRED + '2', label: 'tv' + DAU, enabled: true }] }] }),
  'POST /embeddings/providers': b => { Object.assign(kho.nguon, { name: b.name, base_url: b.base_url, proxy_url: b.proxy_url }); return kho.nguon; },
  'GET /logs/attempts': () => ({ log: { request_id: 'rq' + DAU, key_name: 'key' + DAU, key_last4: 'a"\'<', user_name: 'u' + DAU, model_requested: MODEL, response_model: 'tk' + DAU, provider: NCC, auth_id: CRED,
    outcome: 'failed', finalized_at: 1, error_code: 'ma' + DAU, error_detail: 'ct' + DAU, client_ip: 'ip' + DAU, token_source: 'nt' + DAU },
    attempts: [{ id: 1, auth_id: CRED, model: MODEL, alias: 'al' + DAU, verdict: 'failed', failed: true, failure_body: 'th' + DAU }],
    settlements: [{ attempt_key: 'served', kind: 'loai' + DAU, token_note: 'gc' + DAU, cost_micro: 1 }],
    bodies: { request: JSON.stringify({ messages: [{ role: 'r' + DAU, content: 'hoi' + DAU }] }), response: 'tra loi' + DAU } }),
  'POST /users/update': () => { throw new Error('tên ' + TEN + ' đã có'); },
};
const fetch = async (url, o = {}) => {
  const duong = url.replace(/^.*manager-key-pro/, '').replace(/\?.*/, ''), lam = TRA[(o.method || 'GET') + ' ' + duong];
  try { return traLoi(200, cpa(lam ? lam(o.body && JSON.parse(o.body)) : {})); } catch (e) { return traLoi(400, cpa({ error: e.message })); }
};

(async () => {
  const t = dungTrang({ fetch, khoPhien: { mkp_key: 'k' } });
  await nghi(60);

  // Ba lần lưu liên tiếp: chuỗi máy chủ giữ phải y nguyên như lúc đầu.
  const nguonDau = [kho.nguon.name, kho.nguon.base_url, kho.nguon.proxy_url];
  for (let i = 0; i < 3; i++) {
    await t.chay(`(async () => { keyTab = 'nguon'; await navigate('key', 'k_1'); await saveAllowedProviders('k_1'); })()`);
    await nghi();
    await t.chay(`(async () => { apiTab = 'embeddings'; await navigate('apis'); embProviderForm('mkp-embed:1'); await embProviderSave('mkp-embed:1'); })()`);
    await nghi();
  }
  la('tên key sau ba lần lưu danh sách cho phép', kho.key.name, TEN);
  la('model cho phép của key sau ba lần lưu', kho.key.allowed_models, [MODEL]);
  la('tên, địa chỉ và proxy của nguồn sau ba lần lưu', [kho.nguon.name, kho.nguon.base_url, kho.nguon.proxy_url], nguonDau);
  la('câu báo lỗi của máy chủ', await t.chay(`apiPost('/users/update', {}).then(() => '', e => e.message)`), 'tên ' + TEN + ' đã có');

  // Mọi trang vẽ bằng dữ liệu thù địch: không chuỗi nào thoát ra khỏi phần chữ của nó.
  // TEN mang sẵn chữ "&amp;" nên thoát đúng cũng ra "&amp;amp;", phép soi không phân biệt
  // được với thoát hai lần: đổi sang tên khác.
  kho.key.name = 'key' + DAU; kho.nguon.name = 'nguon' + DAU; kho.nguon.base_url = 'https://x.test/' + DAU;
  const VE = {
    'danh sách key': `navigate('keys')`, 'người dùng': `navigate('users')`, 'gói': `navigate('packages')`,
    'đơn hàng': `(pkgTab = 'don', navigate('packages'))`, 'hộp xoá gói': `delPackage('p_1')`, 'hộp sửa gói': `showPackageForm('p_1')`,
    'hộp tạo key': `showCreateKey()`, 'bảng giá': `(priceTab = 'gia', navigate('pricing'))`, 'credential': `(priceTab = 'cred', navigate('pricing'))`,
    'lịch sử key': `(keyTab = 'lichsu', navigate('key', 'k_1'))`, 'giới hạn key': `(keyTab = 'gioihan', navigate('key', 'k_1'))`,
    'API bổ sung': `navigate('apis')`, 'form nguồn': `embProviderForm('mkp-embed:1')`, 'chi tiết request': `logDetail('rq')`,
  };
  for (const [ten, ma] of Object.entries(VE)) {
    const tu = t.ghi.length;
    await t.chay(`(async () => { await ${ma}; })()`);
    await nghi();
    const moi = t.ghi.slice(tu);
    if (!moi.some(h => h.includes('&lt;hong&gt;'))) loi.push(ten + ': dữ liệu thử không tới được màn hình, phép soi này đang mù');
    for (const l of new Set(moi.flatMap(soiHTML))) loi.push(ten + ': ' + l);
  }

  if (loi.length) {
    console.error('lớp mã HTML của CPA gỡ sai:\n  ' + loi.slice(0, 12).join('\n  ') + (loi.length > 12 ? `\n  … và ${loi.length - 12} chỗ nữa` : ''));
    process.exit(1);
  }
  console.log(`   lưu ba lần giữ nguyên chuỗi, ${Object.keys(VE).length} màn hình thoát đúng một lần`);
  process.exit(0);
})().catch(e => { console.error(e); process.exit(1); });
