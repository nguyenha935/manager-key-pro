// Fixtures + assertions for the admin panel. Runs as a second script in the harness's
// global scope so it can see the panel's own top-level declarations.

const checks = [];
const toasts = [];
// The panel reports validation failures through toast(). Capturing them is how the
// builder's rejections get asserted rather than silently swallowed.
toast = (msg, isErr) => { toasts.push({msg: String(msg), isErr: !!isErr}); };

/* Bảng tra credential dùng chung cho MỌI trang: đuôi api-key (2 ký tự cuối) +
 * endpoint. KHÔNG có bí danh — hiển thị duy nhất sk******<đuôi> và base-url. */
const CRED_ID = 'claude:apikey:a56771e1761a';
const CRED_TAIL = 'FA';
const CRED_BASE = 'api.apiforcode.com';
global.fetch = ((orig) => (url) => {
  const path = String(url);
  if (path.includes('/upstream/keys')) {
    return Promise.resolve({ok: true, json: () => Promise.resolve({
      credentials: [{id: CRED_ID, tail: CRED_TAIL,
                     provider: 'claude', base_url: 'https://api.apiforcode.com'}],
    })});
  }
  if (path.includes('/upstream/labels')) {
    // Endpoint bí danh đã bị xoá — nếu còn ai gọi là bug.
    return Promise.reject(new Error('labels endpoint vẫn còn được gọi'));
  }
  return orig(url);
})(global.fetch);

/* auditTables đếm <th> của thead so với <td> của từng hàng tbody trên HTML ĐÃ
 * RENDER. Lệch số ô = tiêu đề đứng trên dữ liệu của cột khác — đúng lỗi "header
 * và title các cột đều lệch vị trí". Đây là khóa hồi quy cho MỌI bảng, không
 * phải riêng bảng log: cùng một lỗi đã xuất hiện ở bảng Credential CPA (7 tiêu
 * đề / 5 ô), bảng attempt trong modal (8 tiêu đề / 9 ô) và bảng log trang key
 * (7 tiêu đề / 8 ô). */
function auditTables(html){
  const out = [];
  html.split(/<table/i).slice(1).forEach((chunk, idx) => {
    const body = chunk.split(/<\/table>/i)[0];
    const theadM = body.match(/<thead>([\s\S]*?)<\/thead>/i);
    if (!theadM) return;
    const nTh = (theadM[1].match(/<th[\s>]/gi) || []).length;
    if (!nTh) return;
    const tbodyM = body.match(/<tbody[^>]*>([\s\S]*?)<\/tbody>/i);
    const tbody = tbodyM ? tbodyM[1] : '';
    const rowCounts = new Set();
    const colspans = new Set();
    tbody.split(/<tr[^>]*>/i).slice(1).forEach(tr => {
      const cell = tr.split(/<\/tr>/i)[0];
      const cs = cell.match(/colspan="?(\d+)/i);
      if (cs) { colspans.add(Number(cs[1])); return; }
      const n = (cell.match(/<td[\s>]/gi) || []).length;
      if (n) rowCounts.add(n);
    });
    const tds = [...rowCounts];
    const bad = tds.some(n => n !== nTh) || [...colspans].some(n => n !== nTh);
    if (bad) out.push('bảng#' + idx + ' th=' + nTh + ' td=[' + tds.join(',')
      + '] colspan=[' + [...colspans].join(',') + ']');
  });
  return out;
}
function assertTablesAligned(name, html){
  const bad = auditTables(html);
  if (bad.length) throw new Error(name + ': tiêu đề lệch cột — ' + bad.join('; '));
}

function expect(name, html, want, reject){
  if (typeof html !== 'string' || !html.length) throw new Error(name + ': empty render');
  for (const needle of want || []) {
    if (!html.includes(needle)) throw new Error(name + ': missing ' + JSON.stringify(needle) + '\n' + html);
  }
  for (const bad of (reject || []).concat(['undefined', 'NaN'])) {
    if (html.includes(bad)) throw new Error(name + ': contains ' + JSON.stringify(bad) + '\n' + html);
  }
  checks.push(name + ' (' + html.length + ' chars)');
}

/* ===== The user-page / tunnel block ===== */
const portalCases = [
  {name: 'portal: configured address', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://api.example.com/user', source: 'configured', tunnel_mode: 'named',
    settings: {portal_path: '/user', portal_public_url: 'https://api.example.com', tunnel_mode: 'named'},
    tunnel: {running: false, url: '', error: ''}},
    want: ['api.example.com/user', 'domain admin đặt', 'Copy link']},
  {name: 'portal: quick tunnel running', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://x-y-z.trycloudflare.com/user', source: 'tunnel', tunnel_mode: 'quick',
    settings: {portal_path: '/user', portal_public_url: '', tunnel_mode: 'quick'},
    tunnel: {running: true, url: 'https://x-y-z.trycloudflare.com', error: ''}},
    want: ['x-y-z.trycloudflare.com', 'tunnel free đang chạy', 'Tắt tunnel']},
  {name: 'portal: nothing configured warns', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'http://localhost:8788/user', source: 'listen', tunnel_mode: 'off',
    settings: {portal_path: '/user', portal_public_url: '', tunnel_mode: 'off'},
    tunnel: {running: false, url: '', error: ''}},
    want: ['badge-warn', 'địa chỉ cổng plugin']},
  {name: 'portal: quick selected but tunnel down', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'http://localhost:8788/user', source: 'listen', tunnel_mode: 'quick',
    settings: {portal_path: '/user', portal_public_url: '', tunnel_mode: 'quick'},
    tunnel: {running: false, url: '', error: 'exec: "cloudflared": not found'}},
    want: ['not found'], reject: []},
  {name: 'portal: switched off', status: {enabled: false, listen: '', path: '', public_url: '',
    source: 'listen', tunnel_mode: 'off', tunnel: {running: false, url: '', error: ''}},
    want: ['portal_listen'], reject: []},
  // Lỗi thật đã gặp: config.yaml còn portal_public_url nhưng admin chọn native.
  // Link trên cùng phải là địa chỉ cổng plugin, KHÔNG được là domain kia.
  {name: 'portal: native chosen while a domain is still declared',
    status: {enabled: true, listen: '127.0.0.1:8788', path: '/user',
      public_url: 'http://localhost:8788/user', source: 'listen', tunnel_mode: 'off',
      declared_url: 'https://api.nguyenthanhha.com',
      native_url: 'http://localhost:8788/user',
      settings: {portal_path: '/user', portal_public_url: '', tunnel_mode: 'off'},
      tunnel: {running: false, url: '', error: ''}},
    want: ['localhost:8788/user', 'địa chỉ cổng plugin'],
    reject: ['>https://api.nguyenthanhha.com/user<']},
];

/* ===== Plan chain fixtures ===== */
const fixLine = (over) => Object.assign({
  id: 'kp1', unit: 'token', unit_label: 'token', period_hours: 5, period_label: '5 giờ',
  total_amount: 1000, used_amount: 400, remaining: 600, unlimited: false, used_percent: 40,
  blocking: false, status: 'active', status_label: 'Đang dùng', status_tone: 'success',
  cycle_start: 1, cycle_end: 2,
}, over);
const fixPlan = (over) => Object.assign({
  group_id: 'g1', label: 'Gói A', mode: 'rolling', mode_label: 'Hồi theo thời gian',
  priority: 10, position: 1, state: 'Đang dùng', tone: 'success', lines: [fixLine({})],
}, over);

const fixPlans = [
  fixPlan({}),
  fixPlan({group_id: 'g2', label: 'Gói B', position: 2, state: 'Dự bị', tone: 'warn'}),
  fixPlan({group_id: 'g3', label: 'Gói C', position: 3, state: 'Hết hạn mức', tone: 'danger',
    blocked_by: 'token / 5 giờ', reopens_at: 1800000000000,
    lines: [
      fixLine({blocking: true, used_amount: 1000, used_percent: 100,
        status_label: 'Hết hạn mức', status_tone: 'danger'}),
      fixLine({id: 'kp2', unit: 'request', unit_label: 'request', total_amount: null,
        unlimited: true, period_hours: 0, period_label: 'trọn đời'}),
    ]}),
];

(async () => {
  for (const tc of portalCases) {
    currentStatus = tc.status;
    expect(tc.name, await sysPortalPanel(), tc.want, tc.reject);
  }

  // The chain must read as an order with one plan paying and the rest behind it, and the
  // drained plan must name the line that stopped it.
  const chain = packageGroupCards(fixPlans, 'k1');
  expect('plan chain', chain, [
    '1/3', '2/3', '3/3',
    'Đang dùng', 'Dự bị', 'Hết hạn mức',
    'movePlanAdmin', 'đang chặn', 'không giới hạn', 'Bị chặn ở mốc',
  ]);
  if (!chain.includes('Chưa dùng đến')) {
    throw new Error('a standby plan is not explained as standby');
  }
  // A single-plan key has no order to change, so the arrows must not be offered.
  if (packageGroupCards([fixPlan({})], 'k1').includes('movePlanAdmin')) {
    throw new Error('reorder arrows shown for a single plan');
  }
  checks.push('single plan hides reorder');

  // The catalog list must show every line of a multi-line plan; showing only the legacy
  // columns is what made a three-line plan look like a one-line plan.
  expect('catalog cell, multi-line', planQuotaCell({quota_mode: 'rolling', windows: [
    {window_hours: 5, dimension: 'token', total_amount: 1000000},
    {window_hours: 24, dimension: 'request', total_amount: 200},
  ]}), ['Hồi theo thời gian', '2 dòng', 'token', 'request']);
  expect('catalog cell, unlimited line', planQuotaCell({quota_mode: 'lifetime', windows: [
    {window_hours: 0, dimension: 'credit', total_amount: null},
  ]}), ['Trọn đời', 'không giới hạn']);
  expect('catalog cell, legacy plan', planQuotaCell({plan_type: 'windowed', window_hours: 5,
    quota_kind: 'token', quota_amount: 500, windows: []}), ['Hồi theo thời gian', 'token']);

  /* ===== The quota builder: render, then read back ===== */
  expect('builder markup', quotaBuilder('t', 'rolling', null),
    ['t-mode', 't-rows', 'qbAddRow', 'cạn trước']);

  // qbInit needs the rows container and the mode select to exist, which the real page
  // gets from showModal writing the builder's markup into the DOM.
  const rows = makeEl('tbody', 't-rows');
  const mode = makeEl('select', 't-mode');
  mode.value = 'rolling';
  document.body.appendChild(rows);

  await qbInit('t', [
    {dimension: 'token', total_amount: 1000000, window_hours: 5},
    {dimension: 'request', total_amount: 200, window_hours: 168},
  ]);
  if (rows.children.length !== 2) throw new Error('qbInit built ' + rows.children.length + ' rows, want 2');
  checks.push('builder seeds existing lines');

  // Reading back is the step that decides what gets enforced, so it is asserted rather
  // than assumed: what went in must come out.
  const read = qbRead('t');
  if (!read) throw new Error('qbRead rejected a valid two-line plan: ' + JSON.stringify(toasts));
  if (read.mode !== 'rolling') throw new Error('mode = ' + read.mode);
  if (read.lines.length !== 2) throw new Error('read ' + read.lines.length + ' lines, want 2');
  if (read.lines[0].dimension !== 'token' || read.lines[0].total_amount !== 1000000
      || read.lines[0].period_hours !== 5) {
    throw new Error('first line came back wrong: ' + JSON.stringify(read.lines[0]));
  }
  if (read.lines[1].period_hours !== 168) {
    throw new Error('second line lost its period: ' + JSON.stringify(read.lines[1]));
  }
  checks.push('builder reads back both lines');

  // A blank amount is unlimited, not zero. Zero is the "block everything" convention, so
  // confusing the two would turn an unlimited line into one that denies every request.
  rows.children[0].querySelector('.t-amt').value = '';
  const unlimited = qbRead('t');
  if (!unlimited.lines[0].unlimited || unlimited.lines[0].total_amount !== null) {
    throw new Error('a blank amount did not read as unlimited: ' + JSON.stringify(unlimited.lines[0]));
  }
  checks.push('blank amount is unlimited, not zero');

  // Two lines of the same unit over the same period are one limit written twice; the
  // store keeps one, so the form must refuse instead of silently dropping the other.
  rows.children[1].querySelector('.t-dim').value = 'token';
  rows.children[1].querySelector('.t-period').value = '5';
  toasts.length = 0;
  if (qbRead('t') !== null) throw new Error('duplicate unit+period was accepted');
  if (!toasts.some(t => t.isErr && t.msg.includes('Trùng'))) {
    throw new Error('duplicate was rejected without saying why: ' + JSON.stringify(toasts));
  }
  checks.push('duplicate unit+period refused');

  // A rolling line with no period can never renew, and the store rejects it, so the form
  // must not send it.
  rows.children[1].querySelector('.t-dim').value = 'request';
  rows.children[1].querySelector('.t-period').value = 'custom';
  rows.children[1].querySelector('.t-period-custom').value = '';
  toasts.length = 0;
  if (qbRead('t') !== null) throw new Error('a rolling line with no period was accepted');
  checks.push('rolling line needs a period');

  // A lifetime plan has no periods at all, so a blank period must not block the read —
  // and no period may survive into the payload.
  mode.value = 'lifetime';
  const lifetime = qbRead('t');
  if (!lifetime) throw new Error('lifetime plan rejected over a missing period: ' + JSON.stringify(toasts));
  if (lifetime.lines.some(l => l.period_hours !== 0)) {
    throw new Error('a lifetime line kept a period: ' + JSON.stringify(lifetime.lines));
  }
  checks.push('lifetime lines carry no period');

  /* ===== Đơn vị của chiều credit =====
   *
   * DB trừ gói chiều credit bằng micro-credit (unitSpendFor → costMicro, cùng thang
   * ví: 1 cr = 1.000.000). Form thì nhận số trần và gửi nguyên, mà cột đơn vị chỉ
   * ghi "Credit" — mọi ô micro khác trong trang đều ghi rõ "(micro)". Hệ quả đo được
   * trên DB thật 2026-09-05: gói gán "3000 credit" thành 0,003 cr và chết ở request
   * đầu tiên, trong khi trang vẫn hiện "3000 credit".
   *
   * Hai nửa của quy đổi phải khớp nhau, nên cả hai đều bị khoá ở đây. */
  rows.children[0].querySelector('.t-dim').value = 'credit';
  rows.children[0].querySelector('.t-amt').value = '3000';
  const credRead = qbRead('t');
  if (!credRead) throw new Error('qbRead từ chối dòng credit hợp lệ: ' + JSON.stringify(toasts));
  if (credRead.lines[0].total_amount !== 3000000000) {
    throw new Error('3000 cr phải gửi đi 3.000.000.000 micro, nhận '
      + credRead.lines[0].total_amount);
  }
  // Số thập phân và dấu phẩy kiểu Việt đều phải đi được: nửa credit là số thật.
  rows.children[0].querySelector('.t-amt').value = '0,5';
  if (qbRead('t').lines[0].total_amount !== 500000) {
    throw new Error('0,5 cr phải gửi đi 500.000 micro');
  }
  // Token vẫn là số đếm trần, không được nhân theo.
  rows.children[0].querySelector('.t-dim').value = 'token';
  rows.children[0].querySelector('.t-amt').value = '1000';
  if (qbRead('t').lines[0].total_amount !== 1000) {
    throw new Error('dòng token bị quy đổi như credit');
  }
  checks.push('form credit: gõ cr, gửi micro-credit; token/request giữ số đếm');

  // Nửa còn lại: mở gói cũ ra sửa phải thấy lại đúng con số đã gõ, không phải micro.
  await qbInit('t', [{dimension: 'credit', total_amount: 3000000000, window_hours: 0}]);
  const seeded = rows.children[0].querySelector('.t-amt').value;
  if (String(seeded) !== '3000') {
    throw new Error('mở lại dòng credit hiện ' + JSON.stringify(seeded) + ', muốn "3000"');
  }
  checks.push('mở lại dòng credit hiện số cr, không phải micro');

  // Và chỗ hiển thị: một dòng credit không được in số micro trần kèm chữ "credit".
  const credCard = packageGroupCards([fixPlan({
    mode: 'lifetime', mode_label: 'Trọn đời',
    lines: [fixLine({unit: 'credit', unit_label: 'credit', period_hours: 0,
      period_label: 'trọn đời', total_amount: 3000000000, used_amount: 820000000,
      remaining: 2180000000, used_percent: 27})],
  })], 'k1');
  if (!credCard.includes('cr')) throw new Error('dòng credit không hiện đơn vị cr');
  if (credCard.includes('3.000.000.000')) {
    throw new Error('dòng credit in số micro trần: người đọc hiểu là 3 tỉ credit');
  }
  if (!credCard.includes('3.000,00')) throw new Error('dòng credit không hiện 3.000,00 cr');
  checks.push('hiển thị dòng credit theo cr, không phải micro trần');

  // Dựng lại hai hàng: các case dưới đây bắt đầu từ một builder có đúng hai dòng.
  await qbInit('t', [
    {dimension: 'token', total_amount: 1000000, window_hours: 0},
    {dimension: 'request', total_amount: 200, window_hours: 0},
  ]);

  // The last row cannot be removed: a plan with no lines enforces nothing while looking
  // configured.
  qbRemoveRow(rows.children[1].id, 't');
  toasts.length = 0;
  qbRemoveRow(rows.children[0].id, 't');
  if (rows.children.length !== 1) throw new Error('the last quota row was removable');
  if (!toasts.some(t => t.isErr)) throw new Error('removing the last row failed silently');
  checks.push('last quota row is protected');


// The redesigned portal panel: link đang dùng ở trên cùng (copy được), ba hàng
// radio cho named/quick/off, ô domain chỉ hiện khi chọn named. savePortalSettings
// phải gửi đúng key mà PUT /settings whitelist chấp nhận — key đổi tên ở đây sẽ
// bị server bỏ im lặng.
{
  global.currentStatus = {
    enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://api.example.com/user', source: 'configured',
    tunnel_mode: 'named', tunnel: {running: false},
    settings: {portal_path: '/user', portal_public_url: 'https://api.example.com', tunnel_mode: 'named'},
  };
  const html = await sysPortalPanel();
  if (!html.includes('api.example.com')) throw new Error('active link missing');
  if (!html.includes('Copy link')) throw new Error('copy button missing');
  for (const v of ['named', 'quick', 'off']) {
    if (!html.includes('value="' + v + '"')) throw new Error('radio row missing: ' + v);
  }
  if (!html.includes("checked")) throw new Error('no radio preselected');

  // Stub one layer down (fetch — apiPost is a page-scope const), plant the
  // fields the way a real render would register them, then save in "quick"
  // mode: payload phải là tunnel_mode=quick và KHÔNG mang portal_public_url.
  const posts = [];
  const savedFetch = global.fetch;
  global.fetch = (url, opts) => {
    if (String(url).endsWith('/settings')) {
      posts.push([String(url), JSON.parse((opts && opts.body) || '{}')]);
      return Promise.resolve({ok: true, json: () => Promise.resolve({})});
    }
    return savedFetch(url, opts);
  };
  const savedQ = document.querySelector;
  const fields = {
    'pt-url': {value: 'https://x.example.com'},
    'pt-path': {value: '/khach-hang'},
  };
  document.querySelector = (sel) => {
    if (typeof sel === 'string' && sel.startsWith('#') && fields[sel.slice(1)]) return fields[sel.slice(1)];
    if (String(sel).includes('pt-mode')) return {value: 'quick'};
    return savedQ.call(document, sel);
  };
  try {
    await savePortalSettings();
  } finally { global.fetch = savedFetch; document.querySelector = savedQ; }
  if (posts.length < 1) throw new Error('savePortalSettings posted nothing');
  const [path, body] = posts[0];
  if (!path.endsWith('/settings')) throw new Error('posted to ' + path);
  if (body.tunnel_mode !== 'quick') throw new Error('tunnel_mode not saved: ' + JSON.stringify(body));
  // quick phải XOÁ domain cũ (chuỗi rỗng) chứ không giữ lại đè lên link tunnel.
  if (body.portal_public_url !== '') throw new Error('quick mode must clear portal_public_url: ' + JSON.stringify(body));
  // portal_path phải được gửi kèm — từng bị bỏ rơi khiến "cài đặt /user" mất
  // khỏi panel và không bao giờ lưu.
  if (body.portal_path !== '/khach-hang') throw new Error('portal_path not saved: ' + JSON.stringify(body));
  checks.push('portal panel renders radios and saves mode + path');
}


/* ===== Trang chi tiết một key ===== */
const keyPageState = {
  id: 'key_x1', prefix: 'sk-abc', masked: 'sk-abc…wxyz', name: 'Key chính',
  user_id: 'u1', status: 'active', state: 'Đang dùng', state_tone: 'success',
  plans: fixPlans,
  created_at: 1, last_used_at: 2,
  // /keys/state trả store.LogView — snake_case, ĐÚNG hình dạng logRow đọc. Fixture
  // này từng viết PascalCase vì endpoint trả store.RequestLog trần, và trang phải
  // dịch 16 field bằng tay; `billed` là field khối dịch đó gọi sai tên nên nhãn
  // "chưa thu được" chưa bao giờ hiện.
  logs: [{id: 7, request_id: 'req_1', created_at: 3, model: 'claude-fable-5',
    input_tokens: 100, output_tokens: 50, cost: 12345, latency_ms: 812,
    outcome: 'succeeded', billed: false}],
  quota_history: [{action: 'package_removed', actor: 'admin', created_at: 4}],
  audit: [{action: 'key.create', actor: 'admin', detail: '{}', created_at: 5}],
};

{
  _usersCache = [{id: 'u1', username: 'ha'}];
  const savedGet = global.fetch;
  // renderKeyPage reads /keys/state through apiGet -> fetch.
  global.fetch = (url) => {
    const path = String(url);
    if (path.includes('/keys/state')) {
      return Promise.resolve({ok: true, json: () => Promise.resolve(keyPageState)});
    }
    if (path.endsWith('/keys') || path.endsWith('/users') || path.endsWith('/packages')) {
      // renderKeys fans out to three lists; only the key list matters here.
      if (path.endsWith('/keys')) {
        // A row must exist, or "does the row link to the page" asserts nothing.
        // /keys trả keyview.Key: có state/state_tone/plans/serving_plan. Fixture cũ
        // chỉ có status + overflow_to_wallet, đúng hình dạng 19-cột-thô mà endpoint
        // trả trước đây, nên không case nào phát hiện được bảng không hiện hạn mức.
        return Promise.resolve({ok: true, json: () => Promise.resolve({keys: [{
          id: keyPageState.id, masked: keyPageState.masked, prefix: keyPageState.prefix,
          name: keyPageState.name, user_id: 'u1', status: 'active',
          state: 'Đang dùng', state_tone: 'success', expires_at: -1,
          overflow_to_wallet: false, serving_plan: 'g1', plans: fixPlans,
        }]})});
      }
      const what = path.endsWith('/users') ? 'users' : 'packages';
      return Promise.resolve({ok: true, json: () => Promise.resolve({[what]: []})});
    }
    return savedGet(url);
  };
  try {
    currentKeyID = keyPageState.id;
    const html = await renderKeyPage();
    for (const needle of ['Các gói hạn mức của key', 'Request của key này', 'claude-fable-5', 'Lịch sử hạn mức',
                          'Audit', 'package_removed', 'Mọi key']) {
      if (!html.includes(needle)) throw new Error('key page missing ' + JSON.stringify(needle));
    }
    if (!html.includes('logDetailFull')) throw new Error('key page log rows lost their drill-down');
    // Bảng log của trang key bỏ cột "Key" (đang ở trang của chính key đó) —
    // tiêu đề và hàng phải cùng đếm 7 ô, không phải 7 tiêu đề / 8 ô.
    assertTablesAligned('trang key', html);
    checks.push('key page renders chain + log + history + audit; mọi bảng thẳng cột ('
      + html.length + ' chars)');

    /* Khối đầu trang phải là ĐÚNG HAI dòng: danh tính, rồi ngữ cảnh + hành động.
     *
     * Phép kiểm là cấu trúc, không phải chữ: giữa hai thứ phải cùng một dòng thì
     * KHÔNG được có thẻ div nào đóng lại. Bản trước xếp dọc "Chủ · tạo" rồi mới tới
     * hàng nút, nên riêng phần nói key này là key nào đã ăn hết chiều cao màn hình
     * trước khi tới hạn mức — thứ người mở trang cần đọc trước nhất. */
    const idSeg = html.slice(html.indexOf('page-title'), html.indexOf(keyPageState.masked));
    if (idSeg.includes('</div>')) {
      throw new Error('tên key và key rút gọn bị tách khỏi cùng một dòng');
    }
    const metaSeg = html.slice(html.indexOf('Chủ:'), html.indexOf('copyKeyNow('));
    if (metaSeg.includes('</div>')) {
      throw new Error('chủ/ngày tạo và hàng nút lại tách thành hai dòng');
    }
    if (!html.includes('justify-content:space-between')) {
      throw new Error('hàng thứ hai không đẩy nút sang phải, chữ và nút dán vào nhau');
    }
    checks.push('đầu trang key đúng hai dòng: danh tính; chủ/ngày + nút cùng hàng');

    /* Nút trạng thái: tắt một key phải làm được mà không xoá nó.
     *
     * Trước đây trang key chỉ có "Xoá key này" nên dừng một key đang bị lạm dụng
     * là xoá vĩnh viễn — mất gói, mất liên kết đơn hàng. Ba trạng thái, ba bộ nút
     * khác nhau, và key đã thu hồi KHÔNG được có đường bật lại. */
    if (!html.includes('Tạm tắt') || !html.includes('Thu hồi')) {
      throw new Error('key đang hoạt động thiếu nút tạm tắt/thu hồi');
    }
    if (html.includes('Bật lại')) throw new Error('key đang hoạt động lại hiện nút Bật lại');
    keyPageState.status = 'disabled';
    const offHtml = await renderKeyPage();
    if (!offHtml.includes('Bật lại')) throw new Error('key đã tắt thiếu nút Bật lại');
    if (offHtml.includes('Tạm tắt')) throw new Error('key đã tắt vẫn hiện nút Tạm tắt');
    keyPageState.status = 'banned';
    const goneHtml = await renderKeyPage();
    for (const dead of ['Bật lại', 'Tạm tắt']) {
      if (goneHtml.includes(dead)) throw new Error('key đã thu hồi vẫn có đường "' + dead + '"');
    }
    if (!goneHtml.includes('Xoá key này')) throw new Error('key đã thu hồi mất luôn nút xoá');
    keyPageState.status = 'active';
    checks.push('nút trạng thái key: tắt/bật/thu hồi đúng theo trạng thái, thu hồi một chiều');

    /* saveKeyDetail gửi đúng cái admin gõ — và KHÔNG gửi cái admin không gõ.
     *
     * Ba lỗi cùng nằm ở một hàm: ô ngày trống gửi 0 (handler đọc là "để nguyên")
     * nên không có cách nào bỏ hạn dùng; `parseInt(rpm)||60` biến ô trống VÀ số 0
     * thành 60, một giới hạn admin chưa từng gõ; còn tên rỗng thì handler bỏ qua
     * êm rồi trả 200 nên màn hình báo đã lưu trong khi không có gì đổi. */
    {
      const posts = [];
      const savedFetch2 = global.fetch;
      global.fetch = (url, opts) => {
        if (String(url).includes('/keys/update')) {
          posts.push(JSON.parse((opts && opts.body) || '{}'));
          return Promise.resolve({ok: true, json: () => Promise.resolve({})});
        }
        return Promise.resolve({ok: true, json: () => Promise.resolve({})});
      };
      // navigate() vẽ lại cả trang vào DOM thật; ở đây chỉ cần hàm lưu chạy xong.
      const savedNav2 = global.navigate;
      global.navigate = () => {};
      const savedQ2 = document.querySelector;
      const fields = {
        'kd-name': {value: 'Key chính'}, 'kd-user': {value: 'u1'},
        'kd-ips': {value: ''}, 'kd-rpm': {value: '0'}, 'kd-expires': {value: ''},
        'kd-log': {value: ''}, 'kd-overflow': {checked: false},
      };
      document.querySelector = (sel) => {
        if (typeof sel === 'string' && sel.startsWith('#') && fields[sel.slice(1)]) return fields[sel.slice(1)];
        return savedQ2.call(document, sel);
      };
      try {
        await saveKeyDetail(keyPageState.id);
        if (posts.length !== 1) throw new Error('saveKeyDetail không gửi gì');
        if (posts[0].expires_at !== -1) {
          throw new Error('ô ngày trống phải gửi -1 (bỏ hạn dùng), nhận ' + posts[0].expires_at);
        }
        if (posts[0].rpm !== 0) throw new Error('RPM 0 bị đổi thành ' + posts[0].rpm);

        fields['kd-rpm'].value = '';
        await saveKeyDetail(keyPageState.id);
        if (posts.length !== 1) throw new Error('RPM trống vẫn được gửi lên: ' + JSON.stringify(posts[1]));

        fields['kd-rpm'].value = '60';
        fields['kd-name'].value = '   ';
        await saveKeyDetail(keyPageState.id);
        if (posts.length !== 1) throw new Error('tên rỗng vẫn được gửi lên: ' + JSON.stringify(posts[1]));

        fields['kd-name'].value = 'Key chính';
        fields['kd-expires'].value = '2026-12-31';
        await saveKeyDetail(keyPageState.id);
        if (posts.length !== 2) throw new Error('có ngày mà không gửi được');
        if (posts[1].expires_at <= 0) throw new Error('ngày cụ thể phải là mốc dương: ' + posts[1].expires_at);
      } finally {
        global.fetch = savedFetch2; document.querySelector = savedQ2; global.navigate = savedNav2;
      }
      checks.push('saveKeyDetail: ngày trống = bỏ hạn dùng (-1), RPM 0 giữ nguyên, RPM/tên rỗng bị chặn');
    }

    // The Keys list must send the operator to the PAGE, not a modal.
    currentPage = 'keys';
    const keysHtml = await renderKeys();
    if (!keysHtml.includes('openKeyPage')) throw new Error('keys rows still open a modal');
    checks.push('keys rows open the per-key page');

    // Nút Copy ở bảng key phải copy THẲNG vào clipboard. Bản trước gọi
    // revealKeyInto để mở thêm một hàng hiện lại key rồi bắt bấm Copy lần hai —
    // một bước không ai yêu cầu, và bốn hàm phục vụ nó (một hàm trỏ vào id không
    // tồn tại, một hàm không ai gọi) đã bị xoá cùng.
    if (!keysHtml.includes('copyKeyNow(')) throw new Error('nút Copy ở bảng key không copy thẳng');
    for (const dead of ['revealKeyInto(', 'kl-reveal-', 'hideRevealedInto(', 'revealBoxHTML(']) {
      if (PAGE_MARKUP.includes(dead)) throw new Error('còn sót đường mở khối reveal: ' + dead);
    }
    checks.push('bảng key: Copy đi thẳng clipboard, không mở thêm hàng hiện key');

    // Bảng key phải hiện GÓI và LƯỢNG ĐÃ DÙNG bằng số thật từ keyview, không phải
    // cột quota đóng băng. "Tràn sang ví" không còn chiếm một cột riêng.
    for (const needle of ['Gói đang dùng', 'Hạn mức', 'Gói A', 'gói 1/3', '400 / 1.000', '(40%)']) {
      if (!keysHtml.includes(needle)) throw new Error('bảng key thiếu ' + JSON.stringify(needle));
    }
    if (keysHtml.includes('<th>Tràn sang ví</th>')) throw new Error('Tràn sang ví vẫn chiếm một cột riêng');
    // Tiêu đề cột KHÔNG được là "Hạn mức đang chặn": keyListUsageCell rơi về dòng
    // dùng nhiều nhất khi không dòng nào chặn, nên tên ấy đứng trên một con số
    // không chặn gì — sai đúng vào lúc mọi thứ đang ổn.
    if (keysHtml.includes('Hạn mức đang chặn')) throw new Error('tiêu đề nói "đang chặn" cho cả hàng không bị chặn');
    assertTablesAligned('bảng key', keysHtml);
    checks.push('bảng key hiện gói đang phục vụ + lượng đã dùng có thật, thẳng cột');

    // Chủ key phải hiện, và một key KHÔNG gán user không được làm trắng trang.
    //
    // Lỗi thật đã gặp: /keys đổi sang keyview.Key — struct đó cố tình KHÔNG có
    // user_id, vì chính nó là thứ trang kiểm tra key công khai trả cho người lạ —
    // nên uName(k.user_id) chạy .slice trên undefined và cả trang key trắng bóc
    // với "Cannot read properties of undefined (reading 'slice')".
    // Fixture /users trả rỗng, nên ô chủ key rơi về 12 ký tự đầu của id — vẫn
    // phải hiện MỘT cái gì nhận diện được chủ, không được là undefined.
    if (!keysHtml.includes('u1')) throw new Error('bảng key không hiện chủ key');
    const savedFetch2 = global.fetch;
    global.fetch = (url) => {
      const path = String(url);
      if (path.endsWith('/keys')) {
        // Key hệ thống: không user_id, không plans — hai thứ vắng cùng lúc.
        return Promise.resolve({ok: true, json: () => Promise.resolve({keys: [{
          id: 'k_sys', masked: 'sk***9', prefix: 'sk', name: 'Key hệ thống',
          state: 'Chưa có gói', state_tone: 'warn', expires_at: -1,
        }]})});
      }
      const what = path.endsWith('/users') ? 'users' : 'packages';
      return Promise.resolve({ok: true, json: () => Promise.resolve({[what]: []})});
    };
    let sysHtml = '';
    try { sysHtml = await renderKeys(); } finally { global.fetch = savedFetch2; }
    if (!sysHtml.includes('không gán user')) throw new Error('key không gán user không được nói rõ');
    if (!sysHtml.includes('chưa có gói')) throw new Error('key không có gói phải nói rõ là chưa có gói');
    checks.push('key không gán user / chưa có gói vẫn render, không làm trắng trang');

    // Địa chỉ trang người dùng phải TƯƠI, cả ở nút Copy và ở dòng chữ dưới đầu
    // trang Key. Lỗi thật: fillPortalURL là chỗ DUY NHẤT đọc cache
    // (loadPortalStatus không force), nên sau khi đổi địa chỉ ở tab Hệ thống thì
    // dòng chữ hiện link CŨ trong khi nút Copy ngay trên đưa link MỚI.
    const savedFetch3 = global.fetch;
    let portalHits = 0;
    global.fetch = (url) => {
      const path = String(url);
      if (path.includes('/portal/status')) {
        portalHits += 1;
        // Lần đọc thứ hai trả địa chỉ ĐÃ ĐỔI: chỉ bản đọc tươi mới thấy nó.
        const publicURL = portalHits === 1 ? 'https://cu.example.com/user' : 'https://moi.example.com/user';
        return Promise.resolve({ok: true, json: () => Promise.resolve(
          {enabled: true, public_url: publicURL, tunnel: {running: false, url: ''}})});
      }
      return Promise.resolve({ok: true, json: () => Promise.resolve({})});
    };
    const slot = new El('span');
    slot.id = 'key-portal-url';
    byID['key-portal-url'] = slot;
    try {
      await fillPortalURL();                       // lần 1: nạp cache
      await fillPortalURL();                       // lần 2: phải đọc lại, không dùng cache
    } finally { global.fetch = savedFetch3; delete byID['key-portal-url']; }
    if (portalHits < 2) throw new Error('fillPortalURL dùng lại cache, không đọc lại địa chỉ (' + portalHits + ' lượt gọi)');
    if (!String(slot.textContent).includes('moi.example.com')) {
      throw new Error('dòng địa chỉ trang người dùng còn hiện link cũ: ' + slot.textContent);
    }
    checks.push('địa chỉ trang người dùng đọc tươi, không đứng ở link cũ sau khi đổi cài đặt');

    // Modal gia hạn không được còn ô ghi vào cột đóng băng keys.quota_amount.
    const savedModal = global.showModal;
    let renewHTML = '';
    global.showModal = (html) => { renewHTML = html; };
    try {
      await renewKey(keyPageState.id);
    } finally { global.showModal = savedModal; }
    if (!renewHTML.includes('rk-pkg')) throw new Error('modal gia hạn không cho chọn gói');
    if (renewHTML.includes('rk-quota')) throw new Error('modal gia hạn vẫn có ô quota tự do (ghi vào cột đóng băng)');
    checks.push('modal gia hạn nạp theo gói, không còn ô quota tự do');
  } finally { global.fetch = savedGet; }
}

// Trang tổng quan: render thật với fixture. Đây là bài học từ lỗi
// "usageAnalyticsSection is not defined" — trang này trước đây không nằm trong
// harness, nên một hàm thiếu chỉ vỡ trên máy người dùng.
{
  const savedFetch = global.fetch;
  const answer = (path) => {
    if (path.endsWith('/stats')) return {
      total_cost_micro: 5000000, total_requests: 20, active_keys: 4, total_users: 3,
      pending_users: 1, revenue_micro: 9000000, paid_orders: 2, total_tokens: 123456,
      // total_requests (20) giờ là request ĐÃ PHỤC VỤ; billed_requests là số thu
      // được. Chênh lệch 20 - 14 = 6 phải hiện ra ở khối "Cần xử lý".
      billed_requests: 14, failed_requests: 2, last_request_at: 1787000000000,
      cached_tokens: 11928660, cost_quota_micro: 3000000, cost_wallet_micro: 1000000,
      cost_unbilled_micro: 600000,
    };
    if (path.includes('/usage/analytics')) return {
      range: '1d', range_label: '1 ngày', metric: 'token', group: 'model',
      group_label: 'Model', from: 1, to: 2, bucket_ms: 3600000,
      ranges: [{key: '1h', label: '1 giờ'}, {key: '1d', label: '1 ngày'}],
      buckets: [{start: 1787000000000, requests: 3, tokens: 900, credit: 120, input_tokens: 600, output_tokens: 300, failed: 0}],
      rows: [{key: 'claude-fable-5', label: 'claude-fable-5', sub: 'claude', requests: 3,
              tokens: 900, input_tokens: 600, output_tokens: 300, credit: 120, failed: 0, last_used: 1787000000000}],
      totals: {requests: 3, tokens: 900, input_tokens: 600, output_tokens: 300, credit: 120, failed: 0, groups: 1},
      live: {now: 1787000000000, slots: [0, 1, 2], slot_ms: 3000, minute_total: 3,
             providers: [{provider: 'claude', requests: 3, failed: 0, last_used: 1787000000000}],
             inflight: 1, last_request: 1787000000000},
      recent: [{model: 'claude-fable-5', input_tokens: 600, output_tokens: 300, cost: 120,
                status: 'ok', billed: 1, created_at: 1787000000000}],
    };
    if (path.endsWith('/usage')) return {usage: []};
    if (path.endsWith('/keys')) return {keys: [{id: 'k1', masked: 'sk***1234', prefix: 'sk', name: 'A',
      user_id: 'u1', status: 'active', expires_at: -1, overflow_to_wallet: false}]};
    if (path.includes('/pricing/unpriced')) return {models: [], count: 0};
    return {};
  };
  global.fetch = (url) => {
    const path = String(url);
    const body = answer(path);
    return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
  };
  try {
    const html = await renderDashboard();
    for (const needle of ['token thành công', 'ua-host', 'rr-tbody', 'Request gần nhất',
                          'Hạn mức đã dùng']) {
      if (!html.includes(needle)) throw new Error('dashboard missing ' + JSON.stringify(needle));
    }
    if (html.includes('Tổng nạp ví')) throw new Error('hero still shows Tổng nạp ví');
    checks.push('dashboard renders hero + usage analytics shell + realtime table (' + html.length + ' chars)');

    // Mỗi con số nói ĐÚNG MỘT LẦN. Bản cũ lặp total_requests ba lần và cặp
    // nạp/trừ bốn lần, nên đọc xong không biết chúng là một chuyện hay ba chuyện.
    const countOf = (needle) => html.split(needle).length - 1;
    // '10' là total_requests trong fixture: chỉ được xuất hiện ở dòng meta bên
    // trái (kèm 'req thành công') và trong hint của ô "Đã thu được".
    if (countOf('req thành công') !== 1) throw new Error('số request phục vụ hiện nhiều lần');
    // Dòng meta phải nói CÙNG MỘT ĐƠN VỊ ĐO ở cả hai số: 'req' cho cả thành công
    // và lỗi. Bản trước ghép 'request có token' với 'lượt lỗi' — hai đơn vị, và
    // số lỗi lấy từ usage_records nên nó đếm LƯỢT GỌI (4061) chứ không đếm
    // request (1859).
    if (html.includes('lượt lỗi')) throw new Error('dòng meta vẫn dùng đơn vị "lượt" cho số lỗi');
    // Cặp nạp/trừ chỉ nằm ở hero-split, không lặp ở meta hay KPI.
    if (countOf('9,00 cr') > 2) throw new Error('số đã nạp lặp quá nhiều: ' + countOf('9,00 cr'));

    if (html.includes('Cần xử lý')) throw new Error('khối "Cần xử lý" thừa vẫn còn');

    // Ô "Request lỗ" đã thay bằng "Token qua cache" — con số CẦN nhìn hằng ngày.
    // Số tiền lỗ KHÔNG mất: nó nằm ở thanh tỉ lệ của hero ("Chưa thu").
    if (html.includes('>Request lỗ<')) throw new Error('ô Request lỗ còn sót');
    if (!html.includes('Token từ cache')) throw new Error('không có ô Token từ cache');
    if (!html.includes('11.928.660')) throw new Error('ô Token qua cache thiếu giá trị từ fixture');
    // Số lỗ vẫn phải thấy ở hero: nhãn Chưa thu + số tiền.
    if (!html.includes('Chưa thu')) throw new Error('hero mất phần Chưa thu (số lỗ)');
    if (!html.includes('0,60 cr')) throw new Error('số tiền chưa thu không hiện ở hero');
    checks.push('ô KPI là Token từ cache; số lỗ nằm ở hero');

    // Khối phân tích: vẽ được từ payload thật của /usage/analytics.
    const uaHtml = uaBody(answer('/usage/analytics'));
    for (const needle of ['claude-fable-5', 'req/phút', 'đang xử lý', 'Theo model', '1 ngày']) {
      if (!uaHtml.includes(needle)) throw new Error('uaBody missing ' + JSON.stringify(needle));
    }
    if (/undefined|NaN/.test(uaHtml)) throw new Error('uaBody rendered undefined/NaN');
    checks.push('uaBody renders buckets + rows + live from the real payload shape');
  } finally { global.fetch = savedFetch; }
}

// Trang người dùng có TAB RIÊNG; tab Backup chèn lại sysPortalPanel là lỗi trùng
// lặp đã từng xảy ra — khoá lại ở đây.
{
  global.currentStatus = {
    enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://api.example.com/user', source: 'configured',
    tunnel_mode: 'named', tunnel: {running: false},
    settings: {portal_path: '/user', portal_public_url: 'https://api.example.com', tunnel_mode: 'named'},
  };
  // sysBackup đọc GET /settings; harness chưa stub route này.
  const savedFetch2 = global.fetch;
  global.fetch = (url) => {
    if (String(url).endsWith('/settings')) {
      return Promise.resolve({ok: true, json: () => Promise.resolve({
        settings: {vnd_per_usd: '25000', fx_mode: 'manual',
                   referral_mode: 'percent', referral_tiers: '[10,3,1]',
                   referral_fixed_credit: '1000000', referral_qualify_recharge: '10000000'},
      })});
    }
    return savedFetch2(url);
  };
  try {
    const html = await sysBackup();
    if (html.includes('Link trang người dùng đang hoạt động')) throw new Error('Backup tab renders the user-page panel again');
    checks.push('backup tab no longer duplicates the user-page settings');
  } finally { global.fetch = savedFetch2; }
}

// Các lỗi đã từng lọt qua và Cậu phải tự phát hiện — khoá lại bằng assertion.
{
  // 1. segHTML: key phải là 'range'/'group', không phải '-range'/'-group'.
  const segRange = segHTML('seg-range', 'range', [{v: '1h', l: '1 giờ'}], '1h');
  if (!segRange.includes('uaSet("range"')) throw new Error('segHTML sinh key sai: ' + segRange);
  const segGroup = segHTML('seg-group', 'group', [{v: 'model', l: 'Model'}], 'model');
  if (!segGroup.includes('uaSet("group"')) throw new Error('segHTML group key sai: ' + segGroup);
  checks.push('segHTML phát ra đúng khoá range/group');

  // 2. metricValue phải là SỐ (để tính), metricText mới là chữ đã định dạng.
  const d = {requests: 1500, tokens: 2500, credit: 12345678};
  if (typeof metricValue(d, 'request') !== 'number') throw new Error('metricValue không trả số');
  if (metricValue(d, 'request') !== 1500) throw new Error('metricValue sai: ' + metricValue(d, 'request'));
  if (!metricText(d, 'credit').includes('cr')) throw new Error('credit phải hiện đơn vị credit: ' + metricText(d, 'credit'));
  checks.push('metricValue trả số, metricText trả chữ có đơn vị');

  // 3. Biểu đồ phải scale theo cột cao nhất — lỗi cũ: '1.500' thành 1,5.
  const chart = uaBody({
    range: '1d', range_label: '1 ngày', metric: 'request', group: 'model', group_label: 'Model',
    bucket_ms: 3600000, ranges: [{key: '1d', label: '1 ngày'}],
    buckets: [
      {start: 1787000000000, requests: 1500, tokens: 0, credit: 0, input_tokens: 0, output_tokens: 0, failed: 0},
      {start: 1787003600000, requests: 200, tokens: 0, credit: 0, input_tokens: 0, output_tokens: 0, failed: 0},
    ],
    rows: [], totals: {requests: 1700, tokens: 0, credit: 0, input_tokens: 0, output_tokens: 0, failed: 0, groups: 0},
    live: {slots: [1, 2], slot_ms: 3000, minute_total: 3, providers: [], inflight: 0, last_request: 0},
  });
  // Cột 1500 là cao nhất → 100%; cột 200 phải thấp hơn hẳn.
  if (!chart.includes('height:100%')) throw new Error('cột cao nhất không đạt 100%: chart scale sai');
  checks.push('biểu đồ scale theo giá trị số, không theo chuỗi đã format');

  // 4. Enum outcome khớp DB: succeeded/failed/rejected.
  if (!logOutcomeBadge({outcome: 'succeeded'}).includes('Thành công')) throw new Error('succeeded không ra Thành công');
  if (!logOutcomeBadge({outcome: 'rejected', error_code: 'quota'}).includes('Bị từ chối')) throw new Error('rejected không ra Bị từ chối');
  checks.push('badge kết quả khớp enum thật của request_logs');
}

/* ===== TRANG BẢNG GIÁ =====
 * Vòng trước Cậu bắt được 4 lỗi cùng lúc trên trang này: model thật không hiện
 * giá nào, hàng config-* thừa vẫn nằm trong bảng CPA, chọn phạm vi "key" không
 * hiện ô key, và form giá đè không ai hiểu. Cả bốn khoá lại ở đây.
 */
{
  const effPayload = {
    rows: [
      // Model host phục vụ thật, giá đến từ nguồn sync — PHẢI hiện ra số.
      {model: 'claude-fable-5', provider: 'claude', owned_by: 'anthropic',
       input_per_mtok: 10000000, output_per_mtok: 50000000, cache_read_per_mtok: 1000000,
       hold_multiplier: 1.5, origin: 'base:models.dev', admin_set: false, served: true},
      // Model admin tự đặt giá.
      {model: 'claude-opus-5', provider: 'claude', owned_by: 'anthropic',
       input_per_mtok: 15000000, output_per_mtok: 75000000, cache_read_per_mtok: 2000000,
       hold_multiplier: 1.5, origin: 'admin', admin_set: true, served: true},
      // Model host phục vụ mà KHÔNG nguồn nào có giá → phải cảnh báo tính 0.
      {model: 'gemini-3-pro-preview', provider: 'antigravity', owned_by: 'google',
       input_per_mtok: 0, output_per_mtok: 0, cache_read_per_mtok: 0,
       hold_multiplier: 0, origin: 'unpriced', admin_set: false, served: true},
    ],
    served_count: 3, unpriced_count: 1, host_reachable: true, host_error: '',
    last_sync: 1787000000000,
  };
  const savedFetch3 = global.fetch;
  global.fetch = (url) => {
    const path = String(url);
    let body = {};
    if (path.includes('/pricing/effective')) body = effPayload;
    else if (path.endsWith('/fx')) body = {vnd_per_usd: '25000', fx_mode: 'manual'};
    else if (path.includes('/pricing/multipliers')) body = {multipliers: [
      {scope: 'provider', scope_id: 'claude', multiplier: 1.5, note: 'nhà đắt'},
      {scope: 'upstream', scope_id: 'claude:apikey:fd74e9378020', multiplier: 2, note: 'credential đắt'},
      // Hàng scope 'key' của bản cũ: trang này không đặt được nữa, nhưng phải
      // hiện ra để admin bỏ được chứ không biến mất im lặng.
      {scope: 'key', scope_id: 'k1', multiplier: 0.8, note: 'khách thân'},
    ]};
    else if (path.includes('/cpa/auths')) body = {
      auths: [
        {id: 'claude:apikey:fd74e9378020', provider: 'claude', status: 'active',
         base_url: 'https://kiro.pix4k.com', email: '', success: 12, failed: 1},
        // Hai hàng rác thời cũ: KHÔNG được xuất hiện trong bảng.
        {id: 'config-claude-0', provider: 'claude', status: 'stale', base_url: '', success: 0, failed: 0},
        {id: 'config-claude-1', provider: 'claude', status: 'stale', base_url: '', success: 0, failed: 0},
      ],
      providers: [{provider: 'claude', accounts: 1, ready: 1, models: []}],
      host_reachable: true, host_error: '',
    };
    else if (path.endsWith('/keys')) body = {keys: [
      {id: 'k1', masked: 'sk***1234', prefix: 'sk', name: 'Key của Cậu'},
    ]};
    return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
  };
  try {
    const html = await renderPricing();

    // 1. Model thật phải hiện GIÁ, không phải bảng trống.
    for (const needle of ['claude-fable-5', 'claude-opus-5', 'USD cho 1 triệu token',
                          'nguồn models.dev', 'admin tự đặt']) {
      if (!html.includes(needle)) throw new Error('bảng giá thiếu ' + JSON.stringify(needle));
    }
    // 10.000.000 micro = 10 $/1M — số phải quy đổi, không in micro thô.
    if (!html.includes('10,00')) throw new Error('giá không quy đổi ra USD: thiếu 10,00');
    // Micro thô chỉ được phép nằm trong payload JSON của nút "Sửa giá" (modal
    // cần con số gốc); ô giá mà admin ĐỌC thì phải là USD.
    if (/>\s*10000000\s*</.test(html) || html.includes('>10.000.000<')) {
      throw new Error('ô giá còn in micro thô thay vì USD');
    }

    // 2. Model chưa có giá phải nói thẳng là đang bị tính 0.
    if (!html.includes('chưa có giá')) throw new Error('không cảnh báo model chưa có giá');

    // 3. Hàng config-* stale KHÔNG được xuất hiện ở bất cứ đâu.
    if (html.includes('config-claude-0') || html.includes('config-claude-1')) {
      throw new Error('bảng CPA vẫn hiện hàng config-* thừa');
    }
    if (!html.includes('claude:apikey:fd74e9378020')) throw new Error('thiếu credential thật');

    // 4. Hệ số áp cho NGUỒN CUNG: nhà cung cấp, hoặc credential CPA cụ thể.
    //    Không phải key của user — đó là hợp đồng khách hàng, thuộc trang Key.
    for (const needle of ['id="pm-upstream-row"', 'id="pm-upstream"', 'pmScopeChanged()',
                          'Một credential CPA cụ thể']) {
      if (!html.includes(needle)) throw new Error('thiếu ' + JSON.stringify(needle));
    }
    if (html.includes('id="pm-key"')) throw new Error('trang bảng giá vẫn cho chọn key của user');
    // Hàng hệ số theo credential phải hiện nhãn có base_url, không phải id trần.
    if (!html.includes('kiro.pix4k.com')) throw new Error('hàng hệ số credential không hiện base_url');
    // Bố cục: hàng tiêu đề phải dùng .head-row, không đè flex lên .section-head
    // (lớp đó là cột — đè vào là ra "căn giữa lung tung").
    if (!html.includes('class="head-row"')) throw new Error('không dùng .head-row cho hàng tiêu đề');
    if (/section-head" style="display:flex/.test(html)) {
      throw new Error('vẫn đè display:flex lên .section-head');
    }
    if (/undefined|NaN/.test(html)) throw new Error('bảng giá render undefined/NaN');
    // Bảng "Credential CPA" từng khai 7 tiêu đề mà hàng chỉ vẽ 5 ô — cột "Tên
    // gọi" không có ô nào nên nút đặt tên không bao giờ hiện ra được.
    assertTablesAligned('bảng giá', html);
    checks.push('bảng giá hiện giá hiệu lực từng model, lọc hàng config-*, mọi bảng thẳng cột ('
      + html.length + ' chars)');
  } finally { global.fetch = savedFetch3; }

  // pmScopeChanged phải thực sự đổi display — lỗi cũ là $('pm-target-row')
  // THIẾU '#' nên querySelector đi tìm THẺ và ném lỗi giữa handler.
  //
  // $ là `const` trong panel nên không đè được bằng global.$; phải dựng element
  // thật để document.querySelector('#id') tìm ra — đúng đường mà trình duyệt đi.
  {
    const scope = makeEl('select', 'pm-scope');
    const provRow = makeEl('div', 'pm-target-row');
    const upRow = makeEl('div', 'pm-upstream-row');
    upRow.style.display = 'none';

    scope.value = 'upstream';
    pmScopeChanged();
    if (provRow.style.display !== 'none') throw new Error('chọn credential mà ô nhà cung cấp vẫn hiện');
    if (upRow.style.display !== '') throw new Error('chọn credential mà ô credential vẫn bị ẩn');

    scope.value = 'provider';
    pmScopeChanged();
    if (provRow.style.display !== '') throw new Error('quay lại nhà cung cấp mà ô vẫn ẩn');
    if (upRow.style.display !== 'none') throw new Error('quay lại nhà cung cấp mà ô credential vẫn hiện');
    checks.push('pmScopeChanged bật đúng ô credential CPA / nhà cung cấp');
  }

  // Form giá admin: nhập USD, gửi micro. Lỗi cũ là hỏi thẳng micro-credit
  // (mặc định 3000000) nên không ai hiểu đang nhập đơn vị gì.
  {
    const inUsd = makeEl('input', 'pr-in');
    inUsd.value = '2.5';
    makeEl('input', 'pr-out').value = '';
    if (priceUsdToMicro('pr-in') !== 2500000) {
      throw new Error('2.5 USD phải ra 2.500.000 micro, ra ' + priceUsdToMicro('pr-in'));
    }
    if (priceUsdToMicro('pr-out') !== 0) throw new Error('ô trống phải ra 0');

    // Modal của model đã có giá admin phải có đường BỎ giá.
    const opened = [];
    const savedModal = global.showModal;
    global.showModal = (html) => { opened.push(html); };
    try {
      editPrice({model: 'claude-opus-5', input_per_mtok: 15000000, output_per_mtok: 75000000,
                 origin: 'admin', admin_set: true, hold_multiplier: 1.5});
      const m = opened[0] || '';
      if (!m.includes('delPrice(')) throw new Error('model có giá admin mà không có nút bỏ giá');
      // Giá phải hiện lại bằng USD (15), không phải micro (15000000).
      if (!m.includes('value="15"')) throw new Error('form không đổ lại giá bằng USD: ' + m);
      if (m.includes('value="15000000"')) throw new Error('form vẫn đổ micro thô');
      if (!m.includes('USD cho 1 triệu token')) throw new Error('form không nói rõ đơn vị');
      opened.length = 0;
      editPrice({});
      if ((opened[0] || '').includes('delPrice(')) throw new Error('model mới không được có nút bỏ giá');
      if (/undefined|NaN/.test(opened[0] || '')) throw new Error('form giá render undefined/NaN');
    } finally { global.showModal = savedModal; }
    checks.push('form giá admin nhập USD, đổ lại USD, có đường bỏ giá');
  }
}

/* ===== TRANG TỔNG QUAN: KHOẢNG RỖNG PHẢI NÓI THẬT =====
 * Cậu báo trang tổng quan trắng trơn dù hệ thống đã tính 8 request. Dữ liệu vẫn
 * còn — nó nằm ngoài mốc 1 ngày mặc định. Bảng chỉ ghi "Chưa có dùng nào trong
 * khoảng này" nên trông y như hỏng.
 */
{
  const emptyInRange = {
    range: '1d', range_label: '1 ngày', metric: 'token', group: 'model', group_label: 'Model',
    bucket_ms: 3600000, ranges: [{key: '1d', label: '1 ngày'}, {key: '30d', label: '30 ngày'}],
    buckets: [{start: 1787500000000, requests: 0, tokens: 0, credit: 0,
               input_tokens: 0, output_tokens: 0, failed: 0}],
    rows: [],
    totals: {requests: 0, tokens: 0, input_tokens: 0, output_tokens: 0, credit: 0, failed: 0, groups: 0},
    live: {slots: [0], slot_ms: 3000, minute_total: 0, providers: [], inflight: 0, last_request: 0},
    // Có 20 bản ghi, mới nhất là ba ngày trước.
    all_time: 20, latest_at: 1787256306510,
  };
  const html = uaBody(emptyInRange);
  if (!html.includes('20 request đã ghi nhận')) {
    throw new Error('khoảng rỗng không nói là có dữ liệu ngoài khoảng: ' + html.slice(0, 400));
  }
  if (!html.includes('chọn mốc rộng hơn')) throw new Error('không chỉ đường cho người xem');
  if (html.includes('Chưa có request nào.')) {
    throw new Error('có dữ liệu mà lại báo chưa có request nào');
  }
  if (/undefined|NaN/.test(html)) throw new Error('uaEmptyText render undefined/NaN');

  // DB trắng thật thì phải nói đúng là chưa có gì.
  const trulyEmpty = Object.assign({}, emptyInRange, {all_time: 0, latest_at: 0});
  if (!uaBody(trulyEmpty).includes('Chưa có request nào.')) {
    throw new Error('DB trắng mà không báo chưa có request nào');
  }
  checks.push('khoảng rỗng phân biệt "chưa có gì" với "có nhưng ngoài mốc"');

  // ua.range khởi tạo là '' để server tự chọn mốc hẹp nhất còn dữ liệu.
  if (ua.range !== '') throw new Error('ua.range phải rỗng lúc đầu, đang là ' + JSON.stringify(ua.range));
  checks.push('mốc mặc định để server tự chọn theo dữ liệu thật');
}

/* ===== MÃ LỖI PHẢI NÓI ĐÚNG NGUYÊN NHÂN =====
 * Cậu chỉ ra: mã lỗi báo chưa đúng, 0/0 token vẫn tính là thành công, và chỗ nào
 * có chi tiết thì in text thô. Cả ba khoá lại ở đây.
 */
{
  // Mỗi mã lỗi phải ra một nhãn RIÊNG — không được gộp về "lỗi upstream".
  const codes = ['model_cooldown', 'auth_unavailable', 'upstream_credit',
                 'upstream_model_rejected', 'host_model_disabled',
                 'upstream_overloaded', 'connection_broken',
                 'retry_succeeded', 'upstream_failing', 'client_canceled',
                 'quota_exhausted', 'no_tokens'];
  /* KHÔNG PHÁN quá câu gốc của upstream (Cậu bắt: "ngừng model"/"model đã
   * đóng" chưa bao giờ là thông báo chuẩn):
   * - upstream_model_rejected chỉ được nói "từ chối", phải nêu khả năng quá
   *   tải tạm thời và trỏ tới câu gốc trong chi tiết.
   * - retry_succeeded phải nói RÕ request ĐÃ phục vụ thành công. */
  {
    const why = errorCodeWhy('upstream_model_rejected', '');
    if (!why.includes('từ chối')) throw new Error('nhãn không nói upstream từ chối: ' + why);
    // Chỉ cấm dạng KHẲNG ĐỊNH ("đã ngừng", "model đã đóng"), không cấm việc
    // LIỆT KÊ khả năng ("có thể là ngừng phục vụ hoặc quá tải").
    if (/đã ngừng|đã đóng|đã bị tắt/.test(why)) {
      throw new Error('nhãn vẫn khẳng định nguyên nhân sâu hơn câu gốc: ' + why);
    }
    if (!why.includes('quá tải')) throw new Error('nhãn phải nêu khả năng quá tải tạm thời');
    const whyRetry = errorCodeWhy('retry_succeeded', '');
    if (!whyRetry.includes('phục vụ thành công')) {
      throw new Error('retry_succeeded không nói rõ đã phục vụ: ' + whyRetry);
    }
  }
  const labels = new Set();
  for (const code of codes) {
    const label = errorCodeLabel(code);
    if (!label || label === code) throw new Error('mã ' + code + ' chưa có nhãn tiếng Việt');
    if (labels.has(label)) throw new Error('hai mã khác nhau dùng cùng nhãn: ' + label);
    labels.add(label);
    if (!errorCodeWhy(code, '')) throw new Error('mã ' + code + ' không có câu giải thích');
  }
  checks.push('mỗi mã lỗi có nhãn và giải thích riêng (' + codes.length + ' mã)');

  // 0 token KHÔNG được hiện "Thành công" — lỗi Cậu bắt được. Ô của BẢNG là
  // logResultCell (một badge); logOutcomeBadge chỉ dùng ở modal, chỗ có cột riêng.
  const zero = logResultCell({outcome: 'succeeded', error_code: 'no_tokens'});
  if (zero.includes('Thành công')) throw new Error('0/0 token vẫn báo Thành công');
  if (!zero.includes('Không token')) throw new Error('không nói rõ là không có token: ' + zero);
  // Thành công thật thì vẫn phải là Thành công.
  if (!logResultCell({outcome: 'succeeded'}).includes('Thành công')) {
    throw new Error('lượt thành công thật bị đổi nhãn');
  }
  checks.push('0 token không còn được tính là thành công');

  // Ô của hai lỗi khác nhau phải khác nhau, và mang tooltip giải thích.
  const cooldown = logResultCell({outcome: 'failed', error_code: 'model_cooldown',
    error_message: 'All credentials for model claude-opus-5 are cooling down'});
  const credit = logResultCell({outcome: 'failed', error_code: 'upstream_credit',
    error_message: 'API key credit exhausted'});
  if (cooldown === credit) throw new Error('hai lỗi khác nhau ra badge giống nhau');
  if (!cooldown.includes('title=')) throw new Error('badge không có tooltip giải thích');
  // Client ngắt không được hiện như lỗi upstream.
  const canceled = logResultCell({outcome: 'canceled', error_code: 'client_canceled'});
  if (canceled.includes('Thất bại')) throw new Error('client ngắt bị hiện là Thất bại');
  checks.push('badge phân biệt được từng nguyên nhân, client ngắt không phải lỗi');

  // errorCell không được in JSON thô.
  const cell = errorCell('model_cooldown',
    'All credentials for model claude-opus-5 are cooling down (mở lại sau 2s)', 500);
  if (cell.includes('{"error"')) throw new Error('errorCell in JSON thô');
  if (!cell.includes('Đang nghỉ')) throw new Error('errorCell thiếu nhãn tiếng Việt');
  if (!cell.includes('500')) throw new Error('errorCell mất HTTP status');
  if (/undefined|NaN/.test(cell)) throw new Error('errorCell render undefined/NaN');
  // Ô bảng phải là MỘT dòng: bản cũ in ba <div> xếp dọc nên mỗi hàng log cao gấp
  // ba mà chữ vẫn bị cắt. Câu giải thích đầy đủ chuyển vào tooltip.
  if ((cell.match(/<div/g) || []).length > 0) throw new Error('ô mã lỗi còn khối xếp dọc: ' + cell);
  if (!cell.includes('title=')) throw new Error('ô mã lỗi mất câu giải thích ở tooltip');
  if (!cell.includes('cooling down')) throw new Error('tooltip mất thân lỗi gốc');
  checks.push('ô mã lỗi một dòng, nhãn ngắn, giải thích đầy đủ ở tooltip');

  // Nhãn ngắn dùng cho ô bảng phải NGẮN THẬT — nhãn 20+ ký tự là thứ làm hàng
  // xuống dòng ("Nhà cung cấp hết credit", "Không còn credential").
  for (const code of Object.keys(ERROR_CODES)) {
    const short = errorCodeShort(code);
    if (!short) throw new Error('mã ' + code + ' không có nhãn ngắn');
    if (short.length > 15) throw new Error('nhãn ô bảng của ' + code + ' quá dài (' + short.length + '): ' + short);
    if (!errorCodeWhy(code, '')) throw new Error('mã ' + code + ' mất câu giải thích đầy đủ');
  }
  checks.push('mọi nhãn ô bảng ≤ 15 ký tự, câu đầy đủ vẫn còn (' + Object.keys(ERROR_CODES).length + ' mã)');

  // Badge kết quả không được nối lý do vào: cột "Mã lỗi" ngay bên cạnh đã nói.
  const failBadge = logOutcomeBadge({outcome: 'failed', error_code: 'upstream_credit'});
  if (failBadge.includes('·')) throw new Error('badge còn nối lý do làm nó dài ra: ' + failBadge);
  if (!failBadge.includes('title=')) throw new Error('badge mất tooltip giải thích');
  checks.push('badge kết quả gọn một từ, lý do nằm ở cột mã lỗi');
}

/* ===== "CHƯA THU ĐƯỢC" LÀ MỘT Ô, MỘT CÂU =====
 * Bản trước là một khối thông báo nhiều đoạn văn, lặp lại hàng ô ngay dưới. Giờ
 * gói thành một câu trong ô KPI: nguyên nhân lớn nhất + lần cuối + có phải dữ
 * liệu cũ hay không.
 */
{
  const now = Date.now();
  const recent = now - 60 * 1000;
  const old = now - 30 * 3600 * 1000;

  // Nguyên nhân còn đang xảy ra: nói nguyên nhân, KHÔNG gắn nhãn đã ngừng.
  const fresh = unbilledHint({no_reservation: {count: 3, latest_at: recent}}, 3);
  if (!fresh.includes('không có hold')) throw new Error('không nêu nguyên nhân: ' + fresh);
  if (fresh.includes('đã ngừng xảy ra')) throw new Error('nguyên nhân vừa xảy ra bị gọi là đã ngừng');
  if (!fresh.includes('lần cuối')) throw new Error('không nói lần cuối xảy ra khi nào');

  // Nguyên nhân đã dừng: phải nói rõ là đã ngừng, nếu không cùng con số hiện
  // mãi và trông như lỗi chưa ai chạm tới — đúng chỗ Cậu hỏi lại.
  const stale = unbilledHint({
    client_canceled: {count: 6, latest_at: old},
    hold_released: {count: 33, latest_at: old},
  }, 39);
  if (!stale.startsWith('đã ngừng')) throw new Error('không đánh dấu đã ngừng: ' + stale);
  // Nguyên nhân LỚN NHẤT được nêu, không phải cái đầu tiên trong object.
  if (!stale.includes('hạn mức đã hoàn')) throw new Error('không nêu nguyên nhân lớn nhất: ' + stale);

  // Không lệch thì không sinh câu hint nào — nhãn ô đã nói "mọi lượt thu được".
  if (unbilledHint({}, 0) !== '') throw new Error('không lệch mà vẫn sinh câu hint');
  // Lệch mà chưa quy được nguyên nhân: vẫn phải nói ra, đừng để trống.
  if (!unbilledHint({}, 5).includes('chưa rõ nguyên nhân')) throw new Error('chưa quy được mà không nói');
  // Dạng số trần (server cũ hơn panel).
  if (unbilledHint({quota_exhausted: 4}, 4).includes('undefined')) {
    throw new Error('không đọc được dạng số trần');
  }
  for (const t of [fresh, stale]) {
    if (/undefined|NaN/.test(t)) throw new Error('câu chưa-thu render undefined/NaN: ' + t);
  }
  checks.push('câu "chưa thu được" nêu nguyên nhân lớn nhất, lần cuối, đánh dấu dữ liệu cũ');
}

/* ===== LOG LÀ TRANG RIÊNG TRÊN HEADER =====
 * Log là thứ admin mở nhiều nhất khi có sự cố, mà trước đây nằm sau hai lần bấm
 * (Hệ thống → tab Log).
 */
{
  // Có mục trên header, ngang hàng với Tổng quan / Keys.
  if (!PAGES.logs) throw new Error('không có mục Log trên header');
  if (!ICONS.logs) throw new Error('mục Log không có icon');

  const savedFetch5 = global.fetch;
  global.fetch = (url) => {
    const path = String(url);
    let body = {};
    if (path.includes('/logs?')) body = {
      logs: [{
        id: 7, request_id: 'req-1', key_id: 'k1', key_name: 'Gio 5h Test', key_masked: 'sk***1234',
        mode: 'standard', model: 'claude-opus-5', input_tokens: 2, output_tokens: 20,
        cache_creation_tokens: 561602,
        cost: 5000, outcome: 'failed', error_code: 'model_cooldown',
        error_message: 'All credentials are cooling down', upstream_status: 500,
        upstream_account: 'claude:apikey:fd74e9378020', base_url: 'https://kiro.pix4k.com',
        credential_tail: '14',
        billed: false, created_at: 1787000000000,
      }],
      total: 1, page: 1, page_size: 50,
      global_mode: 'standard', full_retention_hours: 24,
    };
    return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
  };
  try {
    const html = await renderLogs();
    // Là một TRANG đầy đủ: có tiêu đề trang riêng, không phải một tab.
    for (const needle of ['page-title', 'Log request', 'lf-code', 'lf-unbilled',
                          'Mã lỗi', '>Credential</']) {
      if (!html.includes(needle)) throw new Error('trang Log thiếu ' + JSON.stringify(needle));
    }
    // Dòng log phải mang credential (key + endpoint) + mã lỗi đã dịch.
    if (!html.includes('kiro.pix4k.com')) throw new Error('không hiện endpoint');
    // Credential hiện dạng KEY THẬT sk******<2 ký tự cuối> — băm id CPA tự
    // sinh KHÔNG được xuất hiện (fixture có credential_tail: '14').
    if (!html.includes('sk******14')) throw new Error('không hiện key sk******14');
    if (/claude:apikey:/.test(html)) throw new Error('băm id CPA vẫn hiển thị');
    // Bộ lọc "Trạng thái thu tiền" vẫn nằm trên trang Log.
    if (!html.includes('lf-unbilled')) throw new Error('mất bộ lọc chưa-thu-tiền trên trang Log');
    // Ô In / Out hiện TỔNG VÀO gồm cache (fixture có 561.602 token cache,
    // input chưa-cache chỉ 2 — đúng trường hợp Cậu bắt "chỉ hiện số 2").
    // input chưa-cache = 2, cache tạo mới = 561.602 → In phải hiện 561.604
    // kèm ghi chú phần cache; nếu vẫn hiện "2" là hàm tổng gãy.
    if (!html.includes('561.604 / ')) throw new Error('cột In không cộng cache tokens: '
      + html.slice(html.indexOf('In / Out'), html.indexOf('In / Out') + 600));
    // Ghi chú cache phải TÁCH đọc-lại khỏi tạo-mới: hai nửa có tác dụng giá ngược
    // nhau (cache-read rẻ hơn input, cache-creation đắt hơn — pricing.resolve),
    // nên một số gộp không trả lời được "rẻ đi hay đắt lên". Fixture chỉ có
    // tạo-mới, nên ghi chú phải nói đúng "tạo mới" và KHÔNG được nói "đọc lại".
    if (!html.includes('trong đó cache: 561.602 tạo mới')) {
      throw new Error('ghi chú cache không tách được loại: ' + html.slice(html.indexOf('561.604'), html.indexOf('561.604') + 260));
    }
    if (html.includes('đọc lại')) throw new Error('gán sai loại cache: fixture không có cache đọc lại');
    // Và nó phải nói rõ đây là TẬP CON của cột vào, không phải phần cộng thêm.
    if (!html.includes('nằm TRONG số token vào')) throw new Error('ghi chú cache không nói rõ là tập con');

  /* Ô Credential = HAI DÒNG HIỆN: key thật sk******<2 ký tự cuối> + endpoint.
   * Khóa hồi quy cho lỗi "khối Credential trôi lên trên bảng": hàng log phải
   * bọc ô trong <td>, không thì trình duyệt foster-parent div ra ngoài bảng. */
  {
    const savedT = global.fetch;
    global.fetch = () => Promise.resolve({ok: true, json: () => Promise.resolve({logs: [{
      id: 9, request_id: 'req-tail', key_id: 'k1', key_name: 'Gio 5h Test', key_masked: 'sk***1234',
      mode: 'standard', model: 'claude-fable-5', input_tokens: 1, output_tokens: 1,
      cost: 100, outcome: 'succeeded', created_at: 1787000000000, billed: true,
      upstream_account: 'claude:apikey:47615d85c637', base_url: 'https://gorouter.app',
      credential_tail: 'N1',
    }], total: 1, page: 1, page_size: 50})});
    try {
      const html3 = await sysLogs();
      if (!html3.includes('>sk******N1<')) throw new Error('ô credential không hiện key sk******N1');
      if (!html3.includes('>gorouter.app<')) throw new Error('ô credential không hiện endpoint');
      if (!html3.includes('<td><div class="acct-cell">')) {
        throw new Error('ô Credential không nằm trong <td> — sẽ trôi ra ngoài bảng');
      }
      checks.push('ô Credential = sk******N1 + gorouter.app hai dòng hiện, nằm trong <td>');
    } finally { global.fetch = savedT; }
  }

  /* Credential KHÔNG còn trong config (không đuôi, không endpoint): nói thẳng
   * "không còn trong config" — tuyệt đối không bịa băm id CPA ra hiển thị. */
  {
    const savedT2 = global.fetch;
    global.fetch = () => Promise.resolve({ok: true, json: () => Promise.resolve({logs: [{
      id: 10, request_id: 'req-gone', key_id: 'k1', key_name: 'Gio 5h Test', key_masked: 'sk***1234',
      mode: 'standard', model: 'claude-fable-5', input_tokens: 1, output_tokens: 1,
      cost: 100, outcome: 'succeeded', created_at: 1787000000000, billed: true,
      upstream_account: 'claude:apikey:deadbeefcafe', base_url: '', credential_tail: '',
    }], total: 1, page: 1, page_size: 50})});
    try {
      const html4 = await sysLogs();
      if (!html4.includes('không còn trong config')) throw new Error('credential đã mất phải nói rõ');
      if (/claude:apikey:[^"<]*/.test(html4.replace(/title="[^"]*"/g, ''))) {
        throw new Error('băm id CPA vẫn hiển thị');
      }
      checks.push('credential rời config: "không còn trong config", không bịa băm id');
    } finally { global.fetch = savedT2; }
  }
    // Cột Key hiện TÊN THẬT admin đã đặt (không phải id hệ thống tự sinh),
    // mask chỉ là dòng phụ nhỏ bên dưới.
    if (!html.includes('Gio 5h Test')) throw new Error('cột Key không hiện tên key thật');
    if (!html.includes('sk***1234')) throw new Error('mất mask của key');
    if (!html.includes('Đang nghỉ')) throw new Error('không dịch mã lỗi');
    if (!html.includes('chưa thu được')) throw new Error('không đánh dấu lượt chưa thu tiền');
    if (/undefined|NaN/.test(html)) throw new Error('trang Log render undefined/NaN');
    checks.push('Log là trang riêng, đủ cột credential/base URL/mã lỗi (' + html.length + ' chars)');
  } finally { global.fetch = savedFetch5; }

  // Trang Hệ thống KHÔNG còn tab Log — hai đường tới cùng một chỗ là chỗ để lệch.
  const savedStatus = global.currentStatus;
  global.currentStatus = {
    enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://api.example.com/user', source: 'configured', tunnel_mode: 'named',
    settings: {portal_path: '/user', portal_public_url: 'https://api.example.com', tunnel_mode: 'named'},
    tunnel: {running: false},
  };
  const savedFetch6 = global.fetch;
  global.fetch = () => Promise.resolve({ok: true, json: () => Promise.resolve(global.currentStatus)});
  try {
    const sys = await renderSystem();
    if (/onclick="sysTab='logs'/.test(sys)) throw new Error('trang Hệ thống vẫn còn tab Log');
    checks.push('trang Hệ thống không còn tab Log trùng lặp');
  } finally { global.fetch = savedFetch6; global.currentStatus = savedStatus; }
}

/* ===== NÚT ĐẾM LƯỢT GỌI MỞ MODAL; BẢNG GỌN =====
 * CPA đổi credential khi một lượt gọi lỗi — việc đúng của router. Bảng log chỉ
 * đánh dấu request nào bị retry bằng nút đếm lượt; bấm là mở modal chi tiết với
 * đầy đủ chuỗi: mỗi lượt một dòng, credential của chính nó, mũi tên nối đến lượt
 * thành công. Cột Mode bỏ (mode vẫn xem được trong modal); Mã lỗi gộp vào ô
 * Kết quả để tiết kiệm diện tích.
 */
{
  const savedFetchC = global.fetch;
  global.fetch = (url) => {
    const path = String(url);
    if (path.includes('/logs/attempts')) return Promise.resolve({ok: true, json: () => Promise.resolve({chains: {
      'req-multi': [
        {AttemptNo: 1, UpstreamAccount: 'claude:apikey:abb721f2740e', Outcome: 'failed',
         ErrorCode: 'upstream_failing', ErrorType: 'upstream', ErrorMessage: 'server busy',
         HTTPStatus: 502, DurationMs: 940, TotalTokens: 0, Cost: 0},
        {AttemptNo: 2, UpstreamAccount: 'claude:apikey:ea2322723ffa', Outcome: 'succeeded',
         ErrorCode: '', ErrorType: '', ErrorMessage: '', HTTPStatus: 200,
         DurationMs: 32100, TotalTokens: 336343, Cost: 1692535, IsFinal: true},
      ],
      'req-single': [
        {AttemptNo: 1, UpstreamAccount: 'claude:apikey:fd74e9378020', Outcome: 'succeeded',
         HTTPStatus: 200, DurationMs: 1200, TotalTokens: 55, Cost: 900},
      ],
    }})});
    if (path.includes('/logs?')) return Promise.resolve({ok: true, json: () => Promise.resolve({logs: [
        {id: 1, request_id: 'req-multi', key_id: 'k1', key_name: 'Gio 5h Test', key_masked: 'sk***1234', mode: 'standard',
         model: 'claude-fable-5', input_tokens: 300, output_tokens: 800, cost: 1692535,
         outcome: 'succeeded', created_at: 1787000000000, billed: true},
        {id: 2, request_id: 'req-single', key_id: 'k1', key_name: 'Gio 5h Test', key_masked: 'sk***1234', mode: 'standard',
         model: 'claude-fable-5', input_tokens: 20, output_tokens: 35, cost: 900,
         outcome: 'succeeded', created_at: 1787000000001, billed: true},
      ], total: 2, page: 1, page_size: 50, global_mode: 'standard', full_retention_hours: 24})});
    return Promise.resolve({ok: true, json: () => Promise.resolve({})});
  };
  try {
    const html = await sysLogs();
    // Nút đếm lượt nằm trong ô Kết quả và MỞ MODAL chi tiết (bảng phải gọn,
    // không còn hàng con ẩn).
    if (!html.includes("logDetailFull('req-multi',0)")) throw new Error('nút đếm lượt không mở modal');
    if (!html.includes('2 lượt gọi')) throw new Error('không có nút đếm lượt');
    if (html.includes('chain-row')) throw new Error('bảng còn hàng con ẩn — chuỗi phải nằm trong modal');
    // Cột Mode đã bỏ; Kết quả + Mã lỗi đã gộp thành một cột.
    if (html.includes('<th>Mode</th>')) throw new Error('cột Mode vẫn còn trong bảng log');
    if (html.includes('>Mã lỗi</th>')) throw new Error('cột Mã lỗi chưa gộp vào Kết quả');
    if (!html.includes('>Kết quả</th>')) throw new Error('mất cột Kết quả');
    if (/undefined|NaN/.test(html)) throw new Error('trang Log render undefined/NaN');
    checks.push('chuỗi retry nhóm dưới dòng request, che credential, nối mũi tên từng lượt');
  } finally { global.fetch = savedFetchC; }
}

/* Endpoint batch phải được gọi đúng một lần với cả trang, và dòng nào không có
 * chuỗi (request_id trống, hoặc chỉ một lượt) vẫn render bình thường. */
{
  const savedFetchB = global.fetch;
  let askedIDs = '', callCount = 0;
  global.fetch = (url) => {
    const path = String(url);
    if (path.includes('/logs/attempts')) {
      askedIDs = path; callCount++;
      return Promise.resolve({ok: true, json: () => Promise.resolve({chains: {r1: [{AttemptNo: 1, Outcome: 'failed'}]}})});
    }
    if (path.includes('/logs?')) return Promise.resolve({ok: true, json: () => Promise.resolve({logs: [
      {id: 1, request_id: 'r1', mode: 'standard', outcome: 'failed', created_at: 1787000000000},
      {id: 2, request_id: '', mode: 'standard', outcome: 'succeeded', created_at: 1787000000000},
    ], total: 2, page: 1, page_size: 50})});
    return Promise.resolve({ok: true, json: () => Promise.resolve({})});
  };
  try {
    const html = await sysLogs();
    if (!askedIDs.includes('request_ids=r1')) throw new Error('batch không gửi đúng danh sách request_id: ' + askedIDs);
    if (callCount !== 1) throw new Error('phải gọi chuỗi một lần cho cả trang, gọi ' + callCount + ' lần');
    if (html.includes('chain-row')) throw new Error('request một lượt không được sinh hàng con');
    if (/undefined|NaN/.test(html)) throw new Error('trang render undefined/NaN khi thiếu chain');
    checks.push('lấy chuỗi cả trang bằng một truy vấn request_ids, dòng một lượt không sinh hàng con');
  } finally { global.fetch = savedFetchB; }
}

/* ===== HỆ SỐ THEO KEY NẰM Ở TRANG KEY =====
 * Trang bảng giá nói "hệ số ưu đãi theo key đặt ở trang Quản lý Key", nên chỗ đó
 * phải thực sự có — nếu không thì scope 'key' thành đường chết: tính tiền vẫn
 * dùng nó mà admin không có cửa nào đặt.
 */
{
  const savedFetch4 = global.fetch;
  const keyState = {
    id: 'k1', name: 'Key của Cậu', masked: 'sk***1234', prefix: 'sk', user_id: 'u1',
    status: 'active', state: 'Đang dùng', state_tone: 'success',
    expires_at: -1, rpm: 60, overflow_to_wallet: false,
    allowed_models: [], allowed_providers: [], ip_allowlist: [],
    created_at: 1787000000000, plans: [], bindings: [], quota_history: [], audit: [],
  };
  global.currentKeyID = 'k1';
  global.fetch = (url) => {
    const path = String(url);
    let body = {};
    if (path.includes('/keys/state')) body = keyState;
    else if (path.includes('/pricing/multipliers')) body = {multipliers: [
      {scope: 'key', scope_id: 'k1', multiplier: 0.8, note: 'khách thân'},
    ]};
    else if (path.includes('/cpa/auths')) body = {auths: [], providers: [], host_reachable: true};
    else if (path.includes('/cpa/models')) body = {models: [], served_count: 0, host_reachable: true};
    else if (path.endsWith('/users')) body = {users: [{id: 'u1', username: 'cau'}]};
    else if (path.includes('/logs')) body = {logs: [], total: 0};
    return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
  };
  try {
    const html = await renderKeyPage();
    for (const needle of ['Hệ số giá riêng cho key này', 'id="kd-mult"',
                          'saveKeyMultiplier(', 'value="0.8"']) {
      if (!html.includes(needle)) throw new Error('trang key thiếu ' + JSON.stringify(needle));
    }
    // Key đã có hệ số thì phải có đường bỏ.
    if (!html.includes("deleteMultiplier('key'")) throw new Error('không có đường bỏ hệ số của key');
    if (/undefined|NaN/.test(html)) throw new Error('khối hệ số render undefined/NaN');
    checks.push('trang key đặt được hệ số giá riêng của key');
  } finally { global.fetch = savedFetch4; }
}

  /* ===== MỌI NƠI HIỆN CREDENTIAL = KEY + ENDPOINT, KHÔNG GÌ KHÁC =========
   * Cậu chốt: credential chỉ được gọi bằng API key (sk******<2 ký tự cuối>)
   * và endpoint admin tự add vào config.yaml. KHÔNG bí danh do plugin bịa,
   * KHÔNG băm id CPA tự sinh, KHÔNG bắt rê chuột mới thấy (mobile không có). */
  {
    await loadCredKeys(true);
    if (keyFormOf(CRED_TAIL) !== 'sk******FA') {
      throw new Error('keyFormOf sai: ' + keyFormOf(CRED_TAIL));
    }

    /* Ô credential HAI DÒNG, CẢ HAI ĐỀU HIỆN: dòng key đậm, dòng endpoint. */
    const blockHTML = credCellHTML(CRED_ID, '', 'https://api.apiforcode.com');
    if (!blockHTML.includes('>sk******FA<')) {
      throw new Error('dòng key không hiện: ' + blockHTML);
    }
    if (!blockHTML.includes('>' + CRED_BASE + '<')) {
      throw new Error('dòng endpoint không hiện: ' + blockHTML);
    }

    // Trang Log: hàng log KHÔNG join kịp đuôi vẫn phải tra được bảng tra.
    const savedLogs = global.fetch;
    global.fetch = (url) => {
      if (String(url).includes('/upstream/keys')) {
        return Promise.resolve({ok: true, json: () => Promise.resolve({
          credentials: [{id: CRED_ID, tail: CRED_TAIL, provider: 'claude',
                         base_url: 'https://api.apiforcode.com'}],
        })});
      }
      return Promise.resolve({ok: true, json: () => Promise.resolve({logs: [{
        id: 10, request_id: 'req-fa', key_id: 'k1', key_name: 'Gio 5h Test',
        key_masked: 'sk***1234', mode: 'standard', model: 'claude-fable-5',
        input_tokens: 1, output_tokens: 1, cost: 100, outcome: 'succeeded',
        created_at: 1787000000000, billed: true,
        upstream_account: CRED_ID, base_url: '', credential_tail: '',
      }], total: 1, page: 1, page_size: 50, global_mode: 'standard'})});
    };
    try {
      const h = await sysLogs();
      if (!h.includes('>sk******FA<')) throw new Error('trang Log không hiện key sk******FA');
      if (!h.includes('>' + CRED_BASE + '<')) throw new Error('trang Log không hiện endpoint');
      // KHÔNG còn bí danh nào xuất hiện.
      if (h.includes('Apiforcode')) throw new Error('bí danh Apiforcode vẫn xuất hiện');
      // KHÔNG còn băm id CPA hiển thị (chỉ cho phép trong value của input ẩn).
      if (/claude:apikey:/.test(h.replace(/value="claude:apikey:[^"]*"/g, '')
          .replace(/editCredLabel|\('claude:apikey/g, ''))) {
        throw new Error('băm id CPA vẫn hiển thị trên trang Log');
      }
      assertTablesAligned('trang Log', h);
      checks.push('trang Log: credential = sk******FA + endpoint, hai dòng đều hiện');
    } finally { global.fetch = savedLogs; }

    // Modal lượt gọi: attempt mang đuôi từ server.
    const savedAtt = global.fetch;
    let modalHTML = '';
    const overlays = [];
    const savedAppend = global.document.body.appendChild;
    global.document.body.appendChild = (ov) => { overlays.push(ov); };
    // MỘT lối viết: snake_case. Fixture này từng là PascalCase vì /logs/attempts trả
    // struct không có json tag, nên modal phải mang helper đọc cả hai lối viết —
    // và một tên Pascal viết sai biến thành ô trống im lặng.
    global.fetch = () => Promise.resolve({ok: true, json: () => Promise.resolve({
      log: {id: 11, request_id: 'req-att', key_masked: 'sk***1234',
        model: 'claude-fable-5', input_tokens: 5, output_tokens: 5,
        cost: 100, outcome: 'succeeded', billed: true, upstream_account: CRED_ID},
      attempts: [{attempt_no: 1, outcome: 'succeeded', upstream_account: CRED_ID,
        model: 'claude-fable-5', input_tokens: 5, output_tokens: 5, cost: 100,
        duration_ms: 900, credential_tail: 'FA',
        base_url: 'https://api.apiforcode.com'}],
      trace_group: [], attempts_are_partial: false,
    })});
    try {
      await logDetailFull('req-att', 0);
      modalHTML = overlays.length ? overlays[overlays.length-1].innerHTML : '';
      if (!modalHTML.includes('sk******FA')) throw new Error('modal mất sk******FA');
      if (!modalHTML.includes('api.apiforcode.com')) throw new Error('modal mất endpoint');
      if (modalHTML.includes('Apiforcode')) throw new Error('modal vẫn có bí danh');
      assertTablesAligned('modal lượt gọi', modalHTML);
      checks.push('modal lượt gọi: credential = sk******FA + endpoint');
    } finally { global.fetch = savedAtt; global.document.body.appendChild = savedAppend; }

    // Bảng giá: bảng credential chỉ còn API key + Endpoint, không cột Tên gọi.
    const savedP = global.fetch;
    global.fetch = (url) => {
      const path = String(url);
      let body = {};
      if (path.includes('/pricing/effective')) body = {rows: []};
      else if (path.endsWith('/fx')) body = {vnd_per_usd: '25000', fx_mode: 'manual'};
      else if (path.includes('/pricing/multipliers')) body = {multipliers: []};
      else if (path.includes('/cpa/auths')) body = {auths: [
        {id: CRED_ID, provider: 'claude', status: 'active', tail: CRED_TAIL,
         base_url: 'https://api.apiforcode.com', email: '', success: 3, failed: 0},
      ], providers: [], host_reachable: true};
      else return Promise.reject(new Error('unexpected ' + path));
      return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
    };
    try {
      const hp = await renderPricing();
      // Ô credential bảng giá: api-key credential = KEY đậm rồi ĐÓNG ô ngay,
      // không cho nội dung nào chen vào trong cùng ô.
      const keyCellM = hp.match(/<div class="acct-cell"><span class="mono" style="font-weight:600">sk\*\*\*\*\*\*FA<\/span><\/div><\/td>/);
      if (!keyCellM) {
        throw new Error('ô key bảng giá sai cấu trúc: '
          + (hp.match(/font-weight:600">[\s\S]{0,160}/) || ['?'])[0]);
      }
      // Dòng phụ endpoint nằm ở CỘT RIÊNG (cột "Endpoint · Nhà cung cấp").
      if (!hp.includes('>api.apiforcode.com</td>')) throw new Error('bảng giá không hiện endpoint');
      if (hp.includes('Tên gọi')) throw new Error('cột bí danh vẫn còn');
      if (hp.includes('Apiforcode')) throw new Error('bí danh vẫn xuất hiện ở bảng giá');
      assertTablesAligned('bảng giá credential', hp);
      checks.push('bảng giá: credential api-key = sk******FA + endpoint cột riêng');
    } finally { global.fetch = savedP; }

    // Credential OAuth KHÔNG có api-key — nhận diện là EMAIL tài khoản, dòng
    // phụ = provider. Không bao giờ "không đọc được key" cho OAuth.
    {
      const savedO = global.fetch;
      global.fetch = (url) => {
        const path = String(url);
        let body = {};
        if (path.includes('/pricing/effective')) body = {rows: []};
        else if (path.endsWith('/fx')) body = {vnd_per_usd: '25000', fx_mode: 'manual'};
        else if (path.includes('/pricing/multipliers')) body = {multipliers: []};
        else if (path.includes('/cpa/auths')) body = {auths: [
          {id: 'antigravity-thanhnhan727b@gmail.com.json', provider: 'antigravity',
           status: 'active', account_type: 'oauth',
           email: 'thanhnhan727b@gmail.com', base_url: '', success: 2, failed: 0},
        ], providers: [], host_reachable: true};
        else return Promise.reject(new Error('unexpected ' + path));
        return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
      };
      try {
        const ho = await renderPricing();
        for (const needle of ['>thanhnhan727b@gmail.com<', '>antigravity</td>',
                              'API key · Tài khoản']) {
          if (!ho.includes(needle)) {
            throw new Error('OAuth thiếu ' + JSON.stringify(needle)
              + ': ' + (ho.match(/thanhnhan727b[\s\S]{0,120}/) || ['(không thấy email)'])[0]);
          }
        }
        if (ho.includes('không đọc được key')) {
          throw new Error('OAuth bị gắn nhãn "không đọc được key"');
        }
        assertTablesAligned('bảng giá OAuth', ho);
        checks.push('bảng giá: credential OAuth = email tài khoản + provider');
      } finally { global.fetch = savedO; }
    }

    // Phân tích nhóm "Key nhà cung cấp": server trả key + endpoint.
    const savedUa = global.fetch;
    global.fetch = () => Promise.resolve({ok: true, json: () => Promise.resolve({
      metric: 'token', range: '24h', range_label: '24 giờ',
      totals: {tokens: 12}, rows: [
        {key: CRED_ID, label: 'sk******FA', sub: 'api.apiforcode.com · claude',
         tokens: 10, requests: 2, failed: 0, last_used: 1787000000000},
        {key: 'antigravity-thanhnhan727b@gmail.com.json',
         label: 'thanhnhan727b@gmail.com', sub: 'antigravity',
         tokens: 2, requests: 1, failed: 0, last_used: 1787000000000},
      ],
      buckets: [], live: {}, providers: [], group_label: 'Key nhà cung cấp',
      ranges: [], group: 'provider_key',
    })});
    try {
      const uaRowsData = {
        metric: 'token', range: '24h', range_label: '24 giờ',
        totals: {tokens: 12}, rows: [
          {key: CRED_ID, label: 'sk******FA', sub: 'api.apiforcode.com · claude',
           tokens: 10, requests: 2, failed: 0, last_used: 1787000000000},
          // OAuth: nhận diện là EMAIL tài khoản; phụ = provider.
          {key: 'antigravity-thanhnhan727b@gmail.com.json',
           label: 'thanhnhan727b@gmail.com', sub: 'antigravity',
           tokens: 2, requests: 1, failed: 0, last_used: 1787000000000},
        ],
        buckets: [], live: {}, providers: [], group_label: 'Key nhà cung cấp',
        ranges: [], group: 'provider_key',
      };
      const ha = await uaBody(uaRowsData);
      if (!ha.includes('sk******FA')) throw new Error('phân tích không hiện key');
      if (!ha.includes('thanhnhan727b@gmail.com')) throw new Error('phân tích không hiện email OAuth');
      if (ha.includes('Apiforcode')) throw new Error('phân tích vẫn có bí danh');
      if (ha.includes('claude:apikey:') || ha.includes('.json<')) {
        throw new Error('phân tích vẫn in định danh hệ thống');
      }
      assertTablesAligned('phân tích', ha);
      checks.push('phân tích "Key nhà cung cấp": api-key = sk******FA · endpoint, OAuth = email · provider');
    } finally { global.fetch = savedUa; }
  }

  /* ===== Q46/Q51: ô Kết quả của BẢNG là MỘT badge, không bao giờ hai ======
   *
   * Chuẩn Cậu đặt: thành công thì KHÔNG mã lỗi và KHÔNG mã HTTP (200 thì khỏi
   * nói); thất bại thì hiện MÃ, không hiện thêm chữ "Thất bại". Chỉ modal chi
   * tiết — chỗ duy nhất có hai cột riêng — mới hiện đủ cả hai.
   *
   * badgeSaysItAll đã bỏ: nó là danh sách mã mà badge "đã nói trọn", và danh
   * sách đó không bao giờ đủ (thiếu upstream_failing, upstream_gateway_error,
   * model_cooldown…) nên đúng những hàng thường gặp nhất hiện hai lần cùng một
   * chuyện. Ô một badge thì không còn gì phải đoán. */
  {
    // 1. THÀNH CÔNG: một badge, không mã, không HTTP.
    const okCell = logResultCell({outcome: 'succeeded', upstream_status: 200});
    if ((okCell.match(/<span class="badge/g) || []).length !== 1) {
      throw new Error('ô thành công nhiều hơn một badge: ' + okCell);
    }
    if (/200/.test(okCell)) throw new Error('thành công vẫn in HTTP 200: ' + okCell);
    if (/http-chip/.test(okCell)) throw new Error('thành công vẫn mang ô HTTP: ' + okCell);

    // 2. THẤT BẠI: badge mang TÊN NGUYÊN NHÂN, không kèm chữ "Thất bại".
    const failCell = logResultCell({outcome: 'failed', error_code: 'upstream_gateway_error',
      error_message: 'pix4k.com | 502: Bad gateway', upstream_status: 502});
    if (failCell.includes('Thất bại')) {
      throw new Error('ô lỗi vẫn in thêm chữ "Thất bại" cạnh mã: ' + failCell);
    }
    if (!failCell.includes('Gateway lỗi')) {
      throw new Error('ô lỗi không nói tên nguyên nhân: ' + failCell);
    }
    if ((failCell.match(/<span class="badge/g) || []).length !== 1) {
      throw new Error('ô lỗi nhiều hơn một badge: ' + failCell);
    }
    // Mã HTTP lỗi vẫn phải còn — nó là con số admin cần.
    if (!failCell.includes('502')) throw new Error('mất mã HTTP 502: ' + failCell);
    if (!failCell.includes('title=')) throw new Error('ô lỗi mất câu giải thích ở tooltip');

    // 3. Client ngắt: MỘT badge, mang cả nhãn đọc được lẫn MÃ tra cứu được.
    //
    // Vòng trước ô này cố tình bỏ mã kỹ thuật, và đó là sai: mã mới là thứ tra
    // được và lọc được (bộ lọc error_code của trang Log nhận đúng chuỗi này), nên
    // bỏ nó đi là "log mất mã lỗi". Quy tắc đúng: THÀNH CÔNG không mã, THẤT
    // BẠI/NGẮT hiện mã — và không kèm thêm chữ chung như "Thất bại".
    const cxCell = logResultCell({outcome: 'canceled', error_code: 'client_canceled',
      error_message: 'context canceled'});
    if ((cxCell.match(/<span class="badge/g) || []).length !== 1) {
      throw new Error('ô client ngắt nhiều hơn một badge: ' + cxCell);
    }
    if (!cxCell.includes('client_canceled')) {
      throw new Error('ô mất MÃ lỗi (thứ tra cứu/lọc được): ' + cxCell);
    }
    if (!cxCell.includes('Ngắt sớm')) throw new Error('ô không nói ngắt sớm: ' + cxCell);
    if (cxCell.includes('>Thất bại<')) {
      throw new Error('ô vừa hiện mã vừa hiện chữ chung "Thất bại": ' + cxCell);
    }

    // 4. badgeSaysItAll phải KHÔNG còn tồn tại: nó là cơ chế đoán đã bỏ.
    if (typeof badgeSaysItAll !== 'undefined') {
      throw new Error('badgeSaysItAll vẫn còn — ô Kết quả lại in hai thứ');
    }
    checks.push('ô Kết quả bảng log: một badge — thành công không HTTP, thất bại '
      + 'chỉ mã, không chữ "Thất bại"');
  }
  {
    // Trang tổng quan: hai ô KPI vô nghĩa đã thay bằng chỉ số vận hành.
    const savedD = global.fetch;
    global.fetch = (url) => {
      const path = String(url);
      let body = {};
      if (path.endsWith('/stats')) body = {
        total_cost_micro: 1000000, total_requests: 10, billed_requests: 9,
        failed_requests: 1, active_keys: 2, total_users: 3, pending_users: 0,
        revenue_micro: 0, paid_orders: 0, total_tokens: 100,
        cost_quota_micro: 900000, cost_wallet_micro: 0, cost_unbilled_micro: 100000,
        cached_tokens: 50, unbilled_reasons: {},
        upstream_ready: 2, upstream_total: 4,
        // 2/4 sẵn sàng: hai cái kia là MỘT bị tắt và MỘT lỗi. Ô KPI phải nói
        // đúng hai trạng thái đó, không được suy ra "lỗi hoặc đang nguội".
        upstream_by_status: {disabled: 1, error: 1},
        // total_keys đếm CẢ BẢNG; /keys chặn ở 100 hàng nên độ dài danh sách
        // không dùng làm mẫu số được. Ở đây 5 key, 2 đang hoạt động.
        total_keys: 5,
      };
      else if (path.endsWith('/usage')) body = {rows: []};
      else if (path.endsWith('/keys')) body = {keys: []};
      else if (path.includes('/usage/analytics')) body = {metric: 'token', rows: [], buckets: [],
        live: {}, providers: [], ranges: [], group: 'model', totals: {}, range_label: '', group_label: ''};
      else if (path.includes('/pricing/unpriced')) {
        throw new Error('trang tổng quan vẫn gọi /pricing/unpriced đã bỏ');
      }
      return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
    };
    try {
      const hd = await renderDashboard();
      for (const needle of ['Credential sẵn sàng', '2 / 4', 'Chưa thu']) {
        if (!hd.includes(needle)) throw new Error('trang tổng quan thiếu ' + JSON.stringify(needle));
      }
      // Chú thích ô KPI phải ĐỌC dữ liệu, không phát một câu dựng sẵn. Kiểm ở
      // đây (không chỉ ở hàm rời) vì chính phần NỐI VÀO là chỗ từng sai.
      if (!hd.includes('1 đã tắt') || !hd.includes('1 lỗi')) {
        throw new Error('ô Credential không nói trạng thái thật của phần chưa sẵn sàng');
      }
      if (/lỗi hoặc đang nguội/.test(hd)) throw new Error('vẫn phát câu bịa ra cooldown');
      // Mẫu số là tổng key từ server, không phải độ dài danh sách đã chặn ở 100.
      if (!hd.includes('2 / 5 key đang hoạt động')) {
        throw new Error('dòng số key không dùng tổng thật từ /stats');
      }
      for (const gone of ['User chờ duyệt', 'Model tính giá 0']) {
        if (hd.includes(gone)) throw new Error('ô KPI vô nghĩa vẫn còn: ' + gone);
      }
      checks.push('trang tổng quan: ô Credential sẵn sàng + Chưa thu thay hai ô cũ');
    } finally { global.fetch = savedD; }
  }

  /* ===== Lượt ĐẾM TOKEN có badge riêng, ở CẢ HAI chỗ nói kết quả =========== */
  {
    // /v1/messages/count_tokens không gọi model nào nên không sinh token. Trước khi
    // có làn riêng, 80/86 hàng như vậy hiện badge đỏ "upstream không trả lời" — log
    // đầy dòng đỏ giả. Nó cũng không phải "Thành công": không có lượt phục vụ nào.
    const row = {outcome: 'counted'};
    for (const [name, fn] of [['logOutcomeBadge', logOutcomeBadge], ['logResultCell', logResultCell]]) {
      const out = fn(row);
      if (!out.includes('Đếm token')) throw new Error(name + ' thiếu nhãn "Đếm token": ' + out);
      if (out.includes('counted')) throw new Error(name + ' in enum thô: ' + out);
      if (out.includes('Thất bại')) throw new Error(name + ' vẫn gọi lượt đếm là thất bại: ' + out);
      if (out.includes('Thành công')) throw new Error(name + ' gọi lượt đếm là thành công: ' + out);
    }
    checks.push('lượt đếm token có badge riêng, không đỏ và cũng không xanh');

    // Và nó phải LỌC ĐƯỢC: một kết quả có thật trong cột outcome mà không có trong
    // bộ lọc là hàng hiện lẫn trong bảng, không tách ra được, cũng không xem riêng được.
    if (!/opt\('counted',/.test(PAGE_MARKUP || '')) {
      throw new Error('bộ lọc Kết quả thiếu lựa chọn "Đếm token" (counted)');
    }
    checks.push('bộ lọc Kết quả có lựa chọn Đếm token');
  }

  /* ===== Q47: modal lượt gọi không nói sai trạng thái; mô tả không bị cắt === */
  {
    // Lượt bị bỏ giữa đường (CPA chuyển credential) KHÔNG được in "abandoned"
    // thô, cũng không được gọi là "Đang chạy".
    const ab = logOutcomeBadge({outcome: 'abandoned'});
    if (ab.includes('abandoned')) throw new Error('badge in enum thô: ' + ab);
    if (ab.includes('Đang chạy')) throw new Error('lượt bị bỏ vẫn báo đang chạy: ' + ab);
    if (!ab.includes('Bỏ giữa đường')) throw new Error('thiếu nhãn "Bỏ giữa đường": ' + ab);

    // Lượt treo in_flight của một request ĐÃ kết thúc: không còn "Đang chạy".
    const done = logOutcomeBadge({outcome: 'in_flight', parent_finished: true});
    if (done.includes('Đang chạy')) {
      throw new Error('request đã kết thúc mà lượt vẫn báo đang chạy: ' + done);
    }
    // Request CHƯA kết thúc thì "Đang chạy" là đúng.
    const live = logOutcomeBadge({outcome: 'in_flight'});
    if (!live.includes('Đang chạy')) throw new Error('lượt đang chạy thật phải nói đang chạy');
    checks.push('modal lượt gọi: bỏ giữa đường / hết hạn không còn báo "Đang chạy"');
  }
  {
    // Mô tả KHÔNG bị trần cứng 64ch nữa; trần chỉ áp trong .head-row / .hero.
    const css = PAGE_CSS || '';
    if (/\.section-desc\{[^}]*max-width:64ch/.test(css)) {
      throw new Error('.section-desc còn trần 64ch — câu bị cắt ở trang một cột');
    }
    if (/\.page-desc\{[^}]*max-width:64ch/.test(css)) {
      throw new Error('.page-desc còn trần 64ch');
    }
    if (!css.includes('.head-row .section-desc')) {
      throw new Error('thiếu trần dòng cho mô tả nằm cạnh hàng công cụ');
    }
    checks.push('mô tả chỉ bị giới hạn dòng khi nằm cạnh hàng công cụ');
  }

  /* ===== Q48: client ngắt SAU khi đã phục vụ không được đọc như mất trắng == */
  {
    // Ngắt khi CHƯA có gì: nhãn nói rõ "sớm", tone trung tính.
    const early = logResultCell({outcome: 'canceled', error_code: 'client_canceled'});
    if (!early.includes('Ngắt sớm')) {
      throw new Error('ngắt-khi-chưa-có-gì phải nói rõ là sớm: ' + early);
    }
    if (/badge-error/.test(early)) throw new Error('client ngắt bị tô như lỗi: ' + early);
    // Ngắt SAU khi đã nhận kết quả: ClassifyFinal cho outcome 'succeeded' (token
    // đã sinh, tiền đã thu), nên ô phải đọc ra là ĐÃ PHỤC VỤ — badge XANH.
    const served = logResultCell({outcome: 'succeeded',
      error_code: 'client_canceled_after_serve'});
    if (!served.includes('Đã phục vụ')) {
      throw new Error('ngắt-sau-khi-phục-vụ phải nói đã phục vụ: ' + served);
    }
    if (!served.includes('badge-success')) {
      throw new Error('lượt đã phục vụ không được tô xanh: ' + served);
    }
    if (served.includes('ngắt')) {
      throw new Error('badge vẫn đọc như mất trắng: ' + served);
    }
    if ((served.match(/<span class="badge/g) || []).length !== 1) {
      throw new Error('ô nhiều hơn một badge: ' + served);
    }
    // Câu giải thích phải nêu token/tiền đã ghi.
    const why = errorCodeWhy('client_canceled_after_serve', '');
    if (!/token/.test(why) || !/không phải lỗi/.test(why)) {
      throw new Error('câu giải thích chưa nói rõ đã phục vụ: ' + why);
    }
    checks.push('client ngắt: phân biệt ngắt sớm (mất trắng) và ngắt sau khi đã phục vụ');
  }

  /* ===== Q49: bảng "Request mới nhất" trên Tổng quan phải GỘP theo request == */
  {
    // Fixture: hai request. Một cái fallback 3 lượt, 2 lượt sinh token (đúng
    // hình dạng đã đo trên production: lượt 1 OK 198k token, lượt 2 lỗi 500,
    // lượt 3 OK 409k token). Một cái mọi lượt đều lỗi upstream.
    const rows = [
      {id: 24781, request_id: 'req-multi', model: 'claude-opus-5',
       input_tokens: 300000, output_tokens: 308000, cost: 3040000,
       outcome: 'succeeded', created_at: 1787000000000, upstream_status: 0,
       error_code: '', error_message: '',
       attempt_count: 3, attempts_served: 2, quota_charged: 3040000},
      {id: 24780, request_id: 'req-allfail', model: 'claude-fable-5',
       input_tokens: 0, output_tokens: 0, cost: 0,
       outcome: 'failed', created_at: 1787000000000, upstream_status: 502,
       error_code: 'upstream_gateway_error',
       error_message: 'pix4k.com | 502: Bad gateway',
       attempt_count: 2, attempts_served: 0, quota_charged: 0},
    ];
    const tbody = makeEl('tbody', 'rr-tbody');
    renderRecentRows(rows);
    const html = tbody.innerHTML;

    // 1. MỘT hàng cho MỘT request — không phải một hàng cho mỗi lượt gọi.
    const trCount = (html.match(/<tr/g) || []).length;
    if (trCount !== 2) {
      throw new Error('bảng Tổng quan vẽ ' + trCount + ' hàng cho 2 request '
        + '(phải gộp theo request, không phải theo lượt gọi)');
    }
    // 2. Dùng CHUẨN CHUNG với trang Log: ô Kết quả vẽ bằng CHÍNH logResultCell,
    //    không phải chuỗi 'ok' tự vẽ.
    if (html.includes('>ok<')) {
      throw new Error('vẫn dùng nhãn "ok" tự vẽ thay vì chuẩn chung');
    }
    if (!html.includes('Thành công')) {
      throw new Error('request đã phục vụ không hiện badge Thành công của chuẩn chung');
    }
    if (/http-chip">200/.test(html)) {
      throw new Error('hàng thành công vẫn in HTTP 200 cạnh badge xanh');
    }
    // 3. Request lỗi nói ĐÚNG TÊN nguyên nhân, KHÔNG kèm chữ "Thất bại" — chuẩn
    //    Cậu đặt: thất bại thì hiện mã, chữ "Thất bại" là thừa.
    if (!html.includes('Gateway lỗi')) {
      throw new Error('request lỗi không nói tên nguyên nhân upstream');
    }
    if (html.includes('Thất bại')) {
      throw new Error('ô lỗi vẫn in thêm chữ "Thất bại" cạnh mã');
    }
    if (!html.includes('502')) {
      throw new Error('mất mã HTTP 502 của upstream trên bảng Tổng quan');
    }
    // 4. Nhiều lượt ⇒ có nút mở modal chuỗi lượt gọi, y hệt trang Log.
    if (!html.includes('3 lượt gọi')) {
      throw new Error('request fallback 3 lượt không hiện nút "3 lượt gọi"');
    }
    if (!html.includes('2 lượt sinh token')) {
      throw new Error('không nói rõ có 2 lượt sinh token — đúng chỗ Cậu bắt '
        + '"1 req tính tiền 2 lần"');
    }
    // 5. Bấm hàng mở ĐÚNG modal của trang Log.
    if (!html.includes('logDetailFull(')) {
      throw new Error('hàng không mở logDetailFull — Tổng quan lại thành trang rời');
    }
    if (!html.includes("logDetailFull('req-multi',24781)")) {
      throw new Error('modal không nhận đúng request_id + log id');
    }
    // 6. Request một lượt KHÔNG được có nút chuỗi (một lượt là nhiễu).
    const single = [{id: 1, request_id: 'req-one', model: 'm', input_tokens: 5,
      output_tokens: 5, cost: 10, outcome: 'succeeded', created_at: 1787000000000,
      upstream_status: 0, error_code: '', error_message: '',
      attempt_count: 1, attempts_served: 1, quota_charged: 10}];
    renderRecentRows(single);
    if (tbody.innerHTML.includes('lượt gọi')) {
      throw new Error('request một lượt vẫn hiện nút chuỗi lượt gọi');
    }
    if (/undefined|NaN/.test(tbody.innerHTML)) {
      throw new Error('renderRecentRows in undefined/NaN');
    }
    checks.push('Tổng quan: một hàng một request, chuẩn chung với trang Log, '
      + 'bấm mở chuỗi lượt gọi');
  }

  /* ===== Q51: "chưa thu được" ở ĐÚNG Ô, đọc ĐÚNG NGUỒN ==================
   *
   * Ba lỗi Cậu bắt, khoá cả ba:
   *   - câu đó từng nằm DƯỚI TÊN MODEL, chỗ không ai hiểu nó nói về cái gì;
   *   - nó đọc quota_charged, thứ chỉ đếm phần tiêu VƯỢT hold, nên 1908/1926
   *     request đã thu tiền đúng vẫn bị dán nhãn;
   *   - ô Kết quả của bảng Tổng quan không có lớp nào xếp dọc, nên badge + nút
   *     "N lượt gọi" nối thành một hàng chữ dính sát nhau.
   */
  {
    const tbody = makeEl('tbody', 'rr-tbody');
    // Đã phục vụ VÀ đã thu: không câu nào cả, dù quota_charged = 0 (bình thường —
    // tiền nằm trong hold, quota_charged chỉ đếm phần VƯỢT hold).
    renderRecentRows([{id: 1, request_id: 'r-ok', model: 'claude-opus-5',
      input_tokens: 500, output_tokens: 200, cost: 900, outcome: 'succeeded',
      created_at: 1787000000000, billed: true, quota_charged: 0,
      attempt_count: 1, attempts_served: 1}]);
    if (tbody.innerHTML.includes('chưa thu được')) {
      throw new Error('hàng ĐÃ THU vẫn bị dán "chưa thu được" (đang đọc quota_charged?)');
    }
    // Đã phục vụ mà CHƯA thu: câu hiện, và hiện ở Ô CHI PHÍ — cạnh con số tiền.
    renderRecentRows([{id: 2, request_id: 'r-unb', model: 'claude-opus-5',
      input_tokens: 500, output_tokens: 200, cost: 900, outcome: 'succeeded',
      created_at: 1787000000000, billed: false, quota_charged: 0,
      attempt_count: 1, attempts_served: 1}]);
    const unb = tbody.innerHTML;
    if (!unb.includes('chưa thu được')) {
      throw new Error('hàng chưa thu được không có nhãn nào');
    }
    // Ô model KHÔNG được chứa câu đó nữa: cắt từ đầu <td> model tới hết ô đó.
    const modelCell = (unb.match(/<td style="max-width:150px">[\s\S]*?<\/td>/) || [''])[0];
    if (modelCell.includes('chưa thu được')) {
      throw new Error('"chưa thu được" vẫn nằm dưới tên model: ' + modelCell);
    }
    // Nó phải nằm trong ô CHI PHÍ (ô có fmtMicro — chuỗi " cr").
    const costCell = (unb.match(/<td class="mono" style="white-space:nowrap;text-align:right">[\s\S]*?<\/td>/) || [''])[0];
    if (!costCell.includes('chưa thu được')) {
      throw new Error('"chưa thu được" không nằm cạnh con số tiền: ' + costCell);
    }
    // 0 token thì KHÔNG có gì để thu — đừng nói "chưa thu được".
    renderRecentRows([{id: 3, request_id: 'r-zero', model: 'm',
      input_tokens: 0, output_tokens: 0, cost: 0, outcome: 'failed',
      created_at: 1787000000000, billed: false, error_code: 'upstream_failing',
      attempt_count: 1, attempts_served: 0}]);
    if (tbody.innerHTML.includes('chưa thu được')) {
      throw new Error('hàng 0 token bị dán "chưa thu được" — không có gì để thu');
    }
    checks.push('"chưa thu được" nằm ở ô Chi phí, đọc cờ billed, không dán lên '
      + 'hàng đã thu hay hàng 0 token');
  }
  {
    // Ô Kết quả phải có lớp XẾP DỌC ở CẢ HAI bảng. Không có nó thì badge, mã lỗi
    // và nút "N lượt gọi" nối thành một hàng chữ dính sát nhau — lỗi Cậu bắt ở
    // bảng Tổng quan.
    const css = PAGE_CSS || '';
    if (!/\.result-cell\{[^}]*flex-direction:column/.test(css)) {
      throw new Error('.result-cell không xếp dọc — các phần sẽ dính vào nhau');
    }
    if (!/\.result-cell\{[^}]*gap:/.test(css)) {
      throw new Error('.result-cell không có khoảng cách giữa các phần');
    }
    const tbody = makeEl('tbody', 'rr-tbody');
    renderRecentRows([{id: 4, request_id: 'r-multi', model: 'm',
      input_tokens: 1, output_tokens: 1, cost: 5, outcome: 'succeeded',
      created_at: 1787000000000, billed: true,
      attempt_count: 3, attempts_served: 2}]);
    if (!tbody.innerHTML.includes('<div class="result-cell">')) {
      throw new Error('ô Kết quả của bảng Tổng quan không có khối xếp dọc');
    }
    const rowHTML = logRow({id: 5, request_id: 'r-log', created_at: 1787000000000,
      model: 'm', input_tokens: 1, output_tokens: 1, cost: 5, outcome: 'failed',
      error_code: 'upstream_failing', upstream_status: 500, billed: false},
      [{attempt_no: 1}, {attempt_no: 2}], {});
    if (!rowHTML.includes('<div class="result-cell">')) {
      throw new Error('ô Kết quả của bảng Log không có khối xếp dọc');
    }
    checks.push('ô Kết quả xếp dọc ở cả bảng Log và bảng Tổng quan');
  }

  // ===== Q52: token vào cứu được, entity của host, model có bậc lùi =====
  {
    // Cột "In" phải CỘNG recovered_input_tokens. Không cộng thì 330 hàng đã cứu
    // được vẫn hiện "0" đúng như trước khi sửa — tức phép cứu vô hình.
    if (totalInTokens({input_tokens: 0, cache_read_tokens: 0,
        cache_creation_tokens: 0, recovered_input_tokens: 197692}) !== 197692) {
      throw new Error('cột In không cộng token vào cứu được');
    }
    // QUY ƯỚC CACHE ĐỌC TỪ total_tokens, không từ độ lớn con số.
    //
    // Hai hàng dưới đây là hai HÌNH DẠNG khác nhau, và không phép so số nào
    // phân biệt đúng cả hai: đo trên DB thật 2026-09-01, 2.281/2.307 hàng
    // claude:apikey có input > cache CHỈ VÌ prompt lớn hơn phần cache, nên phép
    // so `input < cache` kết luận sai "đã gồm" và bỏ mất 254.371.691 token; 14
    // hàng CÙNG nhà cung cấp có input=2 / cache=748.437 lại kết luận ngược.
    //
    // Hình dạng Anthropic Messages: cache TÁCH RỜI, CPA cho total = 10+900+90.
    if (totalInTokens({input_tokens: 10, cache_read_tokens: 900,
        cache_creation_tokens: 90, recovered_input_tokens: 0,
        total_tokens: 1000, output_tokens: 0}) !== 1000) {
      throw new Error('cột In tính sai khi cache tách rời input');
    }
    // Hình dạng OpenAI: cache là TẬP CON của input, CPA cho total = input. Hàng
    // 59568 đo được input 1.198.022 với cache_read 1.197.991 phải hiện
    // 1.198.022, không phải 2.396.013.
    if (totalInTokens({input_tokens: 1198022, cache_read_tokens: 1197991,
        cache_creation_tokens: 0, recovered_input_tokens: 0,
        total_tokens: 1198022, output_tokens: 0}) !== 1198022) {
      throw new Error('cột In gấp đôi khi cache đã gồm trong input');
    }
    // Không có total_tokens: cộng trơn. Bỏ cache là chắc chắn mất token của
    // khách; cộng chỉ sai khi cache là tập con — chọn phía không làm mất số.
    if (totalInTokens({input_tokens: 10, cache_read_tokens: 900,
        cache_creation_tokens: 90, recovered_input_tokens: 0}) !== 1000) {
      throw new Error('không có total_tokens thì cột In phải cộng trơn');
    }
    const row = logRow({id: 9, request_id: 'r-rec', created_at: 1787000000000,
      model: 'm', input_tokens: 0, output_tokens: 838, recovered_input_tokens: 265678,
      cost: 5, outcome: 'succeeded', billed: true}, [], {});
    if (!row.includes('265.678')) throw new Error('hàng log không hiện token vào đã cứu');
    if (/>0 \/ 838</.test(row)) throw new Error('hàng log vẫn báo 0 / 838');
    checks.push('token vào cứu được vào đúng cột In (bảng Log + hàm tổng)');

    // Host escape mọi chuỗi trong JSON quản trị (htmlsanitize.JSONBodyIfLikely),
    // nên chuỗi tới trang này mang &#34; &#39;. Phải gỡ ĐÚNG MỘT LỚP.
    if (unescapeFromHost('{&#34;a&#34;:1}') !== '{"a":1}') {
      throw new Error('không gỡ được &#34; của host');
    }
    if (unescapeFromHost('provider&#39;s policy') !== "provider's policy") {
      throw new Error('không gỡ được &#39; của host');
    }
    // &amp; gỡ CUỐI: '&amp;lt;' ban đầu là '&lt;', không được thành '<'.
    if (unescapeFromHost('&amp;lt;') !== '&lt;') {
      throw new Error('gỡ &amp; sai thứ tự, tạo ký tự chưa từng có trong dữ liệu gốc');
    }
    // escFromHost gỡ rồi escape LẠI: ký tự hiện đúng mà không mở đường cho HTML lạ.
    if (escFromHost('&#34;x&#34;') !== '&quot;x&quot;') {
      throw new Error('escFromHost không escape lại sau khi gỡ');
    }
    if (escFromHost('&lt;script&gt;') !== '&lt;script&gt;') {
      throw new Error('escFromHost để lọt thẻ script');
    }
    checks.push('gỡ đúng một lớp entity do host escape, rồi escape lại cho HTML');

    // Nội dung request/phản hồi phải đọc được: JSON in đẹp, SSE in đẹp từng khung.
    const pretty = prettyBody('{&#34;messages&#34;:[{&#34;content&#34;:&#34;hi&#34;}]}');
    if (!pretty.includes('\n') || !pretty.includes('"messages"')) {
      throw new Error('prettyBody không in đẹp JSON đã bị host escape: ' + pretty);
    }
    if (pretty.includes('&#34;')) throw new Error('prettyBody còn để lại entity thô');
    const sse = prettyBody('data: {&#34;type&#34;:&#34;message_start&#34;}\ndata: [DONE]');
    if (!sse.includes('"type"')) throw new Error('prettyBody không xử lý khung SSE: ' + sse);
    // Không parse được thì trả nguyên văn, KHÔNG mất dữ liệu.
    if (prettyBody('khong phai json') !== 'khong phai json') {
      throw new Error('prettyBody làm mất nội dung không phải JSON');
    }
    if (prettyBody('') !== '—') throw new Error('prettyBody rỗng phải trả dấu gạch');
    checks.push('nội dung request/phản hồi được in đẹp và gỡ entity trước khi hiện');

    // errorCodeWhy: câu của hệ thống và câu GỐC của upstream phải phân biệt được.
    const why = errorCodeWhy('upstream_other', 'The request was rejected by policy.');
    if (!why.includes('Upstream báo:')) {
      throw new Error('không gắn nhãn nguồn cho câu gốc của upstream: ' + why);
    }
    // Không có câu gốc thì không sinh nhãn rỗng.
    if (errorCodeWhy('upstream_other', '').includes('Upstream báo:')) {
      throw new Error('gắn nhãn "Upstream báo" khi không có câu gốc nào');
    }
    // Trùng nhau thì nói một lần, không in hai lần cùng một câu.
    const meta = ERROR_CODES.upstream_other;
    if (errorCodeWhy('upstream_other', meta.why) !== meta.why) {
      throw new Error('in hai lần cùng một câu khi tóm tắt trùng giải thích');
    }
    checks.push('câu gốc upstream là trích dẫn có nhãn, không lẫn vào câu của hệ thống');

    // THÀNH CÔNG vẫn không mã, không HTTP — quy tắc cũ không được nới ra khi
    // thêm mã cho hàng lỗi.
    const okCell = logResultCell({outcome: 'succeeded', upstream_status: 200});
    if (okCell.includes('code-chip') || okCell.includes('200')) {
      throw new Error('hàng thành công vẫn in mã/HTTP: ' + okCell);
    }
    // Hàng lỗi: có nhãn, có mã, có HTTP, và vẫn chỉ MỘT badge.
    const errCell = logResultCell({outcome: 'failed', error_code: 'upstream_failing',
      error_message: 'boom', upstream_status: 500});
    for (const needle of ['Đang lỗi', 'upstream_failing', '500']) {
      if (!errCell.includes(needle)) {
        throw new Error('ô lỗi thiếu ' + JSON.stringify(needle) + ': ' + errCell);
      }
    }
    if ((errCell.match(/<span class="badge/g) || []).length !== 1) {
      throw new Error('ô lỗi nhiều hơn một badge: ' + errCell);
    }
    checks.push('thành công không mã; lỗi mang đủ nhãn + mã + HTTP trong một badge');

    // Model chưa xác nhận phải NÓI RÕ, không im lặng hiện như model đã phục vụ.
    const unconfirmed = logRow({id: 11, request_id: 'r-unconf', created_at: 1787000000000,
      model: 'claude-opus-5', model_confirmed: false, input_tokens: 0, output_tokens: 0,
      cost: 0, outcome: 'failed', error_code: 'auth_unavailable'}, [], {});
    if (!unconfirmed.includes('claude-opus-5')) {
      throw new Error('hàng không có model_served vẫn để trống cột Model');
    }
    if (!unconfirmed.includes('được yêu cầu')) {
      throw new Error('không phân biệt model đã phục vụ với model được yêu cầu');
    }
    const confirmed = logRow({id: 12, request_id: 'r-conf', created_at: 1787000000000,
      model: 'claude-opus-5', model_confirmed: true, input_tokens: 1, output_tokens: 1,
      cost: 1, outcome: 'succeeded', billed: true}, [], {});
    if (confirmed.includes('được yêu cầu')) {
      throw new Error('model đã phục vụ bị gắn nhãn "được yêu cầu": ' + confirmed);
    }
    checks.push('model được yêu cầu hiện ngay và tự khai là chưa xác nhận');

    // Bảng Tổng quan cũng phải cộng token cứu được: cùng một request không được
    // hiện 0 ở trang này và 265.678 ở trang Log.
    const tb = makeEl('tbody', 'rr-tbody');
    renderRecentRows([{id: 7, request_id: 'r-rec2', model: 'm',
      input_tokens: 0, output_tokens: 838, recovered_input_tokens: 265678,
      cost: 9, outcome: 'succeeded', created_at: 1787000000000, billed: true,
      attempt_count: 1, attempts_served: 1}]);
    if (!tb.innerHTML.includes('265.7k')) {
      throw new Error('bảng Tổng quan không cộng token vào cứu được: ' + tb.innerHTML);
    }
    // Và nó phải được coi là ĐÃ PHỤC VỤ (chấm xanh), không phải thất bại.
    if (tb.innerHTML.includes('viz-failure')) {
      throw new Error('hàng đã phục vụ bằng token cứu được bị chấm như thất bại');
    }
    checks.push('bảng Tổng quan: token cứu được vào cột In và chấm đúng màu đã phục vụ');
  }

  {
    // Lượt 'abandoned' KHÔNG có error_code (đo trên DB thật: 2034/2038 hàng),
    // nên ô Mã của chuỗi attempt từng trả về "—" trên đúng loại lượt hay gặp
    // nhất — người đọc thấy "bỏ giữa chừng" mà không có lý do nào.
    const ab = errorCell('', '', 0, 'abandoned');
    if (ab.includes('>—<')) {
      throw new Error('lượt bị bỏ vẫn để ô mã trống: ' + ab);
    }
    if (!ab.includes('không có mã')) {
      throw new Error('lượt bị bỏ không nói rõ vì sao không có mã: ' + ab);
    }
    if (!ab.includes('credential khác')) {
      throw new Error('tooltip lượt bị bỏ không giải thích nguyên nhân thật: ' + ab);
    }
    // Nhưng kết quả KHÁC mà cũng rỗng thì vẫn phải là "—": không được bịa lý do
    // "bị bỏ" cho một lượt chưa biết gì.
    const unknown = errorCell('', '', 0, 'in_flight');
    if (unknown.includes('không có mã')) {
      throw new Error('lượt in_flight bị gán lý do của lượt bị bỏ: ' + unknown);
    }
    checks.push('lượt bị bỏ giữa đường nói rõ vì sao không có mã lỗi');
  }

  {
    // Cache ĐÃ GỒM trong input (host khai in 251.921 với cache_read 251.496 +
    // cache_creation 423, tức input >= cache): cột In là 251.921, KHÔNG cộng
    // thêm cache. Bản trước cộng ba khoản ra 503.840 — gấp đôi phần cache.
    // recovered_input_tokens bị BỎ QUA khi host đã khai (phần cứu chỉ dùng khi
    // host im lặng) — nên có mặt nó cũng không được cộng vào.
    const merged = totalInTokens({input_tokens: 251921, cache_read_tokens: 251496,
      cache_creation_tokens: 423, recovered_input_tokens: 168229, output_tokens: 1567,
      total_tokens: 253488});
    if (merged !== 251921) {
      throw new Error('cột In cộng thêm cache/phần cứu khi cache đã gồm trong input: ' + merged);
    }
    // Host không khai gì thì PHẢI dùng phần cứu được, nếu không hàng đã cứu hiện 0.
    const onlyRecovered = totalInTokens({input_tokens: 0, cache_read_tokens: 0,
      cache_creation_tokens: 0, recovered_input_tokens: 265678, output_tokens: 838});
    if (onlyRecovered !== 265678) {
      throw new Error('bỏ mất token vào đã cứu khi host không khai: ' + onlyRecovered);
    }
    checks.push('token vào: cache đã gồm không tính hai lần, không khai thì dùng phần cứu');
  // HÀNG ĐÃ CỨU: vòng cứu điền CẢ cache_read/cache_creation từ thân phản hồi, nên
  // hàng đó có input=0 mà cache>0. Nếu phép cache chạy trước phép "dùng phần cứu"
  // thì cột In trả về CACHE thay vì số cứu được — đo trên bản sao DB thật
  // 2026-08-31: 13 hàng, lệch 14.067 token. Hàng 57736 là ví dụ: cứu 71.593,
  // cache_read 71.591.
  if (totalInTokens({input_tokens: 0, cache_read_tokens: 71591, cache_creation_tokens: 0,
      recovered_input_tokens: 71593}) !== 71593) {
    throw new Error('cột In của hàng đã cứu trả về cache thay vì số cứu được: '
      + totalInTokens({input_tokens: 0, cache_read_tokens: 71591, recovered_input_tokens: 71593}));
  }
  // Và khi host ĐÃ khai thì số của host vẫn thắng, kể cả lúc hàng còn cột cứu.
  if (totalInTokens({input_tokens: 251921, cache_read_tokens: 251496,
      recovered_input_tokens: 168229, total_tokens: 253488,
      output_tokens: 1567}) !== 251921) {
    throw new Error('host đã khai mà cột In vẫn dùng phần cứu');
  }
  checks.push('hàng đã cứu: cột In dùng số cứu được (đã gộp cache), không trả về cache');

  }

  {
    // Token RA cứu được: modal phải ghi chú nguồn, giống dòng token vào. Không
    // có dòng này thì admin không phân biệt được "838 do host khai" với "838
    // plugin đọc lại từ thân" — hai con số khác nhau về nghĩa khi đối chiếu
    // tiền. output_tokens của hàng ĐÃ gồm phần cứu (SaveRecoveredOutput ghi cả
    // hai cột), nên dòng chú thích là cách duy nhất nói lên nguồn.
    const withOut = logDetailTokenNotes({output_tokens: 838, recovered_output_tokens: 838,
      input_tokens: 251921, recovered_input_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0});
    if (!withOut.includes('đọc lại từ phản hồi')) {
      throw new Error('modal không ghi chú nguồn token ra cứu được');
    }
    const withoutOut = logDetailTokenNotes({output_tokens: 838, recovered_output_tokens: 0,
      input_tokens: 251921, recovered_input_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0});
    if (withoutOut.includes('ra: 838')) {
      throw new Error('modal ghi chú token ra khi không có phần cứu');
    }
    checks.push('modal ghi chú nguồn token ra cứu được');

    // SỐ TỰ ĐẾM PHẢI NÓI LÀ SỐ TỰ ĐẾM. Cả hai nguồn nằm trong cùng cột
    // recovered_*, nên nếu câu chú thích không đọc usage_source thì một con số
    // chia-4 hiện lên y như số upstream đo — đúng lỗi cột usage_source ra đời để
    // đóng (v24). Đo trên hệ thật 2026-09-01: hàng 77538 hiện "8.195 đọc lại từ
    // phản hồi" trong khi 8.195 là ước lượng, còn thân nó khai 104.324.
    const est = logDetailTokenNotes({usage_source: 'estimated', output_tokens: 36,
      recovered_output_tokens: 36, input_tokens: 0, recovered_input_tokens: 8195,
      cache_read_tokens: 0, cache_creation_tokens: 0});
    if (est.includes('đọc lại từ phản hồi')) {
      throw new Error('số plugin TỰ ĐẾM bị chú thích là "đọc lại từ phản hồi" —'
        + ' admin không phân biệt được số suy ra với số upstream đo');
    }
    if (!est.includes('tự đếm')) {
      throw new Error('số ước lượng không có nhãn nào nói nó là ước lượng');
    }
    const body = logDetailTokenNotes({usage_source: 'body', output_tokens: 1416,
      recovered_output_tokens: 1416, input_tokens: 0, recovered_input_tokens: 104324,
      cache_read_tokens: 0, cache_creation_tokens: 0});
    if (!body.includes('đọc lại từ phản hồi') || body.includes('tự đếm')) {
      throw new Error('số ĐỌC ĐƯỢC từ thân bị gọi là ước lượng');
    }
    checks.push('modal phân biệt số đọc lại từ thân với số plugin tự đếm');
  }


  /* Bảng "Credential CPA đang có": cột Thành công / Lỗi phải đọc số BỀN từ
   * request_logs, không phải số trong RAM của host.
   *
   * Host khai Success/Failed là `json:"-"` (sdk/cliproxy/auth/types.go) nên chúng
   * chỉ nằm trong bộ nhớ và về 0 mỗi lần restart CPA. Đo sau lần restart
   * 2026-09-04 02:47: 16/18 credential hiện "0 / 0" dù đã phục vụ hàng nghìn
   * lượt — số có thật mà đọc như chưa từng chạy. Fixture dưới tái hiện đúng đó. */
  {
    const savedCred = global.fetch;
    const AUTHS = [
      // vừa restart: host chưa đếm được gì, log có 2.186/163
      {id: 'openai-compatibility:gorouter:898e3be59042', provider: 'gorouter', status: 'active',
       account_type: '', tail: '7C', base_url: 'https://gorouter.app/v1',
       success: 0, failed: 0, log_success: 2186, log_failed: 163},
      // host đã đếm được trong phiên đang chạy: cả hai con số đều phải hiện
      {id: 'openai-compatibility:nexusmmo:4866f3e859f0', provider: 'nexusmmo', status: 'active',
       account_type: '', tail: 'AA', base_url: 'https://api.nexusmmo.store/v1',
       success: 546, failed: 0, log_success: 1876, log_failed: 0},
    ];
    global.fetch = (url) => {
      const p = String(url);
      const body = p.includes('/pricing/effective')
          ? {rows: [], served_count: 0, host_reachable: true, unpriced_count: 0}
        : p.includes('/pricing/multipliers') ? {multipliers: []}
        : p.includes('/cpa/auths') ? {auths: AUTHS, providers: []}
        : p.includes('/fx') ? {rate: 26000}
        : {};
      return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
    };
    try {
      const html = await renderPricing();
      const heading = html.indexOf('>Lượt gọi upstream (thành công / lỗi)</th>');
      if (heading < 0) throw new Error('mất bảng Credential CPA');
      const block = html.slice(Math.max(0, html.lastIndexOf('<table>', heading)), html.indexOf('</table>', heading));
      if (!block.includes('Lượt gọi upstream (thành công / lỗi)')) throw new Error('tiêu đề cột chưa viết đủ chữ');
      if (block.includes('>Thành / Lỗi<')) throw new Error('tiêu đề viết tắt vẫn còn');
      // Credential vừa restart: phải hiện số từ log, không phải 0 của host.
      if (!block.includes('2.186 / ')) {
        throw new Error('không dùng số bền từ log: ' + block.slice(0, 400));
      }
      if (!block.includes('163')) throw new Error('mất số lỗi từ log');
      // Số của phiên host chỉ hiện khi khác 0, và phải tự khai là số phiên.
      if (!block.includes('phiên này: 546 / 0')) {
        throw new Error('mất dòng phụ số phiên của host');
      }
      const sessionLines = (block.match(/phiên này:/g) || []).length;
      if (sessionLines !== 1) {
        throw new Error('dòng phụ in ' + sessionLines + ' lần, phải đúng 1 (credential không có số phiên thì im)');
      }
      checks.push('bảng giá: Thành công / Lỗi đọc log bền, số phiên host là dòng phụ');
    } finally { global.fetch = savedCred; }
  }

  /* Từ vựng tiêu đề bảng KHÔNG kiểm ở đây — nó là phép kiểm tĩnh trên văn bản
   * của cả HAI trang, nên nó sống ở scripts/webcheck/th_vocab.js và run.sh gọi
   * riêng. Để một bản duy nhất: danh sách nằm hai chỗ thì một chỗ sẽ lạc hậu,
   * và chỗ lạc hậu chính là chỗ không ai chạy. */

  /* ===== CÂU CHÚ THÍCH KHÔNG ĐƯỢC SUY RA ĐIỀU MÌNH KHÔNG BIẾT =====
   *
   * Hai câu dưới đây từng nói sai theo hai kiểu khác nhau, và cả hai đều là kiểu
   * lỗi mà fixture "đẹp" không bắt được — phải kiểm bằng chính dữ liệu xấu.
   */
  {
    // (1) 'có credential lỗi hoặc đang nguội' là một SUY ĐOÁN: /stats không mang
    // dữ liệu cooldown nào. Đo trên DB thật 2026-09-05: 7 'disabled', 1 'error',
    // 1 NULL — nói "lỗi hoặc đang nguội" là sai với 7 hàng trên 9.
    const note = upstreamNotReadyNote({disabled: 7, error: 1, unknown: 1});
    for (const needle of ['7 đã tắt', '1 lỗi', '1 chưa rõ trạng thái']) {
      if (!note.includes(needle)) throw new Error('chú thích credential thiếu ' + JSON.stringify(needle) + ': ' + note);
    }
    if (/nguội|nghỉ/.test(note)) throw new Error('chú thích vẫn bịa ra cooldown: ' + note);
    // Trạng thái nhiều nhất đứng trước — đó là câu trả lời cho "9 cái kia sao rồi".
    if (note.indexOf('7 đã tắt') > note.indexOf('1 lỗi')) {
      throw new Error('không xếp trạng thái phổ biến nhất lên trước: ' + note);
    }
    // Trạng thái LẠ (mã mới của CPA) phải in ra tên thật, không bị gộp vào "khác":
    // gộp là cách một trạng thái mới biến mất khỏi màn hình mà không ai biết.
    if (!upstreamNotReadyNote({quarantined: 3}).includes('quarantined')) {
      throw new Error('trạng thái lạ bị gộp mất tên');
    }
    // Không có gì để nói thì đừng dựng câu rỗng.
    if (!upstreamNotReadyNote({}).length) throw new Error('chú thích rỗng khi thiếu dữ liệu');
    if (!upstreamNotReadyNote(null).length) throw new Error('chú thích vỡ khi thiếu trường');

    // (2) Tỷ lệ chỉ có nghĩa khi hai vế KHÁC nhau. Hệ thống 2 key từng đọc thành
    // "2 key đang hoạt động trên 2 key" — lặp danh từ để nói một điều hiển nhiên.
    const all = keyCountNote(2, 2);
    if (/trên/.test(all) || (all.match(/key/g) || []).length > 1) {
      throw new Error('vẫn in tỷ lệ khi mọi key đều hoạt động: ' + all);
    }
    if (!all.includes('2 key')) throw new Error('mất số key: ' + all);
    const some = keyCountNote(2, 5);
    if (!some.includes('2 / 5')) throw new Error('mất tỷ lệ khi hai vế khác nhau: ' + some);
    const none = keyCountNote(0, 0);
  if (!none.includes('chưa có key nào')) throw new Error('hệ thống rỗng không nói rõ: ' + none);
  if (/hoạt động|\//.test(none)) throw new Error('hệ thống rỗng vẫn in tỷ lệ hoặc "hoạt động": ' + none);

    // (3) Dòng phụ "tràn sang ví" phải nói HẬU QUẢ, không gọi tên cơ chế.
    // Neo vào dạng ĐÃ RENDER (>...<) chứ không vào mặt chữ: PAGE_MARKUP gồm cả
    // comment nguồn, và comment giải thích thay đổi này có trích lại chuỗi cũ.
    if (/>\s*tràn sang ví: bật\s*</.test(PAGE_MARKUP)) {
      throw new Error('dòng phụ vẫn gọi tên cơ chế thay vì nói hậu quả');
    }
    if (!/>\s*hết gói: trừ tiếp vào ví\s*</.test(PAGE_MARKUP)) {
      throw new Error('mất dòng phụ nói hậu quả của tràn-ví');
    }
    checks.push('chú thích chỉ nói điều đọc được từ dữ liệu: trạng thái credential, số key, tràn-ví');
  }

  /* ===== TRANG NGƯỜI DÙNG: XOÁ ĐƯỢC, VÀ QUẢN ĐƯỢC =====
   *
   * Trang này trước đây không có đường xoá user ở BẤT KỲ tầng nào, và từ một hàng
   * user không tới được key, log, đơn hay phiên của user đó. Nhóm case dưới đây
   * khoá cả hai phía: cái gì phải hiện, và cái gì phải BỊ TỪ CHỐI.
   */
  {
    const savedFetch = global.fetch;
    const savedModal = global.showModal;
    const savedConfirm = global.confirm;
    const savedNavigate = global.navigate;
    // navigate() vẽ lại cả trang vào DOM thật; ở đây chỉ cần biết nó ĐƯỢC GỌI và
    // gọi sang trang nào, nên nó được ghi lại thay vì chạy.
    let navigations = [];
    global.navigate = (page) => { navigations.push(page); };

    // Bảy user, mỗi hàng khoá một tình huống khác nhau.
    const fixUsers = [
      {id: 'u_clean', username: 'alice', role: 'user', status: 'active', balance: 0,
       wallet_mode: 'prepaid', credit_limit: 0, referral_code: 'AAAA1111',
       created_at: 1756000000000, last_login_at: 0, referred_by: '', failed_logins: 0,
       locked_until: 0, referrer_name: '', referral_count: 0, key_count: 0, has_password: true},
      {id: 'u_rich', username: 'testuser', role: 'user', status: 'active', balance: 5000000,
       wallet_mode: 'postpaid', credit_limit: 1000000, referral_code: 'BBBB2222',
       created_at: 1756000001000, last_login_at: 1756900000000, referred_by: 'u_clean',
       failed_logins: 0, locked_until: 0, referrer_name: 'alice', referral_count: 2,
       key_count: 3, has_password: true},
      {id: 'u_locked', username: 'bob', role: 'user', status: 'active', balance: 0,
       wallet_mode: 'prepaid', credit_limit: 0, referral_code: 'CCCC3333',
       created_at: 1756000002000, last_login_at: 0, referred_by: '', failed_logins: 5,
       // Khoá còn hiệu lực: mốc nằm ở tương lai xa để case không phụ thuộc đồng hồ.
       locked_until: Date.now() + 9e5, referrer_name: '', referral_count: 0,
       key_count: 0, has_password: true},
      {id: 'u_arch', username: 'olduser', role: 'user', status: 'disabled', balance: 0,
       wallet_mode: 'prepaid', credit_limit: 0, referral_code: 'DDDD4444',
       created_at: 1756000003000, last_login_at: 0, referred_by: '', failed_logins: 0,
       locked_until: 0, referrer_name: '', referral_count: 0, key_count: 0, has_password: true},
      {id: 'u_tg', username: 'tguser', role: 'user', status: 'pending', balance: 0,
       wallet_mode: 'prepaid', credit_limit: 0, referral_code: 'EEEE5555',
       created_at: 1756000004000, last_login_at: 0, referred_by: '', failed_logins: 0,
       locked_until: 0, referrer_name: '', referral_count: 0, key_count: 0,
       has_password: false, telegram_id: '99887766'},
      {id: 'u_sys', username: 'system', role: 'admin', status: 'active', balance: 0,
       wallet_mode: 'prepaid', credit_limit: 0, referral_code: 'FFFF6666',
       created_at: 1756000005000, last_login_at: 0, referred_by: '', failed_logins: 0,
       locked_until: 0, referrer_name: '', referral_count: 0, key_count: 2, has_password: false},
    ];
    const fixPreflightClean = {user_id: 'u_clean', username: 'alice', protected: false,
                               blockers: [], allowed: true};
    const fixPreflightBusy = {user_id: 'u_rich', username: 'testuser', protected: false,
      blockers: [{table: 'credit_ledger', label: 'dòng sổ cái ví', count: 4},
                 {table: 'usage_records', label: 'bản ghi thu tiền', count: 8}],
      allowed: false};
    const fixPreflightSystem = {user_id: 'u_sys', username: 'system', protected: true,
      reason: 'user hệ thống giữ mọi key không có chủ, xoá nó là làm mồ côi số key đó',
      blockers: [], allowed: false};
    const fixSessions = {sessions: [
      {id: 'a1b2c3d4e5f6', ip: '203.0.113.9', user_agent: 'Mozilla/5.0 (iPhone)',
       created_at: 1756900000000, expires_at: 1757900000000}]};
    const fixUserKeys = {user_id: 'u_rich', keys: [{
      id: 'k1', masked: 'sk***77', prefix: 'sk', name: 'Key chính', user_id: 'u_rich',
      status: 'active', state: 'Đang dùng', state_tone: 'success', expires_at: -1,
      overflow_to_wallet: false, serving_plan: 'g1', plans: fixPlans}]};
    const fixUserOrders = {orders: [{id: 'o1', user_id: 'u_rich', username: 'testuser',
      package_id: 'p1', package_name: 'Gói A', key_id: 'k1', kind: 'buy',
      price_credit: 2000000, status: 'paid', created_at: 1756800000000}]};

    // requests ghi lại MỌI lần gọi mạng, nên case khẳng định được đường đi chứ
    // không chỉ khẳng định chữ trên màn hình.
    let requests = [];
    let bodies = [];
    let deleteCalls = 0;
    global.fetch = (url, opts) => {
      const path = String(url);
      const method = (opts && opts.method) || 'GET';
      requests.push(method + ' ' + path);
      if (opts && opts.body) { try { bodies.push({path, body: JSON.parse(opts.body)}); } catch(e){} }
      if (path.includes('/users/delete-preflight')) {
        const body = path.includes('u_sys') ? fixPreflightSystem
          : path.includes('u_rich') ? fixPreflightBusy : fixPreflightClean;
        return Promise.resolve({ok: true, json: () => Promise.resolve(body)});
      }
      if (path.includes('/users/sessions')) {
        return Promise.resolve({ok: true, json: () => Promise.resolve(
          method === 'DELETE' ? {removed: 1} : fixSessions)});
      }
      if (path.includes('/users/keys')) {
        return Promise.resolve({ok: true, json: () => Promise.resolve(fixUserKeys)});
      }
      if (path.includes('/users/unlock') || path.includes('/users/update')) {
        return Promise.resolve({ok: true, json: () => Promise.resolve({status: 'updated'})});
      }
      if (path.includes('/orders')) {
        return Promise.resolve({ok: true, json: () => Promise.resolve(fixUserOrders)});
      }
      if (method === 'DELETE' && path.includes('/users?')) {
        deleteCalls += 1;
        return Promise.resolve({ok: true, json: () => Promise.resolve({status: 'deleted'})});
      }
      if (path.includes('/users')) {
        return Promise.resolve({ok: true, json: () => Promise.resolve({
          users: fixUsers, total: fixUsers.length, page: 1, page_size: 200,
          admin_info: {system_username: 'system', role_grants_admin: false},
        })});
      }
      return savedFetch(url, opts);
    };

    try {
      const html = await renderUsers();

      // (1) Bảng phải THẲNG CỘT. Thêm hai cột (Key, Giới thiệu) mà quên sửa colspan
      // của hàng rỗng là đúng loại lỗi auditTables tồn tại để bắt.
      assertTablesAligned('bảng người dùng', html);

      // (2) Nút Xoá phải có — và KHÔNG có ở user hệ thống. Nút xoá cho user hệ thống
      // là đường làm mồ côi mọi key không có chủ; chặn nó ở cổng nghĩa là admin
      // không thấy nút, chứ không phải bấm rồi nhận 409.
      if (!html.includes('confirmDeleteUser(')) throw new Error('bảng người dùng không có đường xoá user');
      if (!html.includes('openUserManage(')) throw new Error('bảng người dùng không có đường quản lý user');
      const sysRow = html.split('<tr>').find(r => r.includes('>system<'));
      if (!sysRow) throw new Error('fixture user hệ thống không render');
      if (sysRow.includes('confirmDeleteUser(')) throw new Error('user hệ thống vẫn có nút xoá');

      // (3) Khoá đăng nhập phải HIỆN. locked_until nằm trong bảng users từ đầu mà
      // chưa từng ra tới cổng, nên người dùng "không vào được" trong khi trang ghi
      // "hoạt động" — không có chỗ nào nói khác đi.
      const lockRow = html.split('<tr>').find(r => r.includes('>bob<'));
      if (!/đang khoá đăng nhập/.test(lockRow)) throw new Error('user đang bị khoá không hiện gì');
      const cleanRow = html.split('<tr>').find(r => r.includes('>alice<'));
      if (/đang khoá đăng nhập/.test(cleanRow)) throw new Error('user không bị khoá vẫn hiện khoá');

      // (4) 'disabled' phải đọc được thành chữ, không rơi về nhánh in nguyên mã.
      const archRow = html.split('<tr>').find(r => r.includes('>olduser<'));
      if (!archRow.includes('đã lưu trữ')) throw new Error('trạng thái disabled không có tên tiếng Việt');
      if (/badge-warn"><i class="badge-dot"><\/i>disabled/.test(archRow)) {
        throw new Error('trạng thái disabled in nguyên mã máy');
      }

      // (5) Ô Key: có số thì bấm được, không có thì nói rõ — không in "0 key".
      if (!/3 key<\/button>/.test(html)) throw new Error('ô Key không hiện số key bấm được');
      if (!cleanRow.includes('chưa có key')) throw new Error('user không key không nói rõ');
      if (/>0 key</.test(html)) throw new Error('vẫn in "0 key" thay vì nói chưa có key nào');

      // (6) Ô Giới thiệu nói cả tuyến trên và tuyến dưới, không chỉ mã.
      const richRow = html.split('<tr>').find(r => r.includes('>testuser<'));
      if (!richRow.includes('do alice giới thiệu')) throw new Error('không hiện ai giới thiệu user này');
      if (!richRow.includes('2 người đã giới thiệu')) throw new Error('không hiện user này đã giới thiệu ai');
      checks.push('bảng người dùng: có nút xoá (trừ user hệ thống), hiện khoá đăng nhập, số key bấm được, tuyến giới thiệu');

      // (7) Modal quản lý phải có ĐỦ năm khối và nói thật về ô Vai trò.
      let opened = [];
      global.showModal = (h) => { opened.push(h); return new El('div'); };
      _usersCache = fixUsers;
      _userAdminInfo = {system_username: 'system', role_grants_admin: false};
      await openUserManage('u_rich');
      const manage = opened[0] || '';
      for (const needle of ['Thông tin', 'Cài đặt', 'Xem dữ liệu của user', 'Phiên đăng nhập', 'Hành động',
                            'Sổ cái ví', 'Key của user', 'Đơn mua gói', 'Log của user',
                            'Đăng xuất mọi thiết bị', 'Lưu trữ', 'Xoá user']) {
        if (!manage.includes(needle)) throw new Error('modal quản lý thiếu ' + JSON.stringify(needle));
      }
      // Ô Vai trò KHÔNG cấp quyền gì: IsAdmin() không được gọi ở đâu trong plugin.
      // Để trống lời giải thích là để admin tin mình vừa phong quyền cho ai.
      if (!/Quyền vào trang quản trị đến từ khoá quản trị của host/.test(manage)) {
        throw new Error('ô Vai trò không nói rõ nó không cấp quyền gì');
      }
      // 'disabled' phải có trong ô trạng thái VÀ nói hậu quả, vì nó là đường lưu trữ.
      if (!/value="disabled"/.test(manage)) throw new Error('modal không cho chọn lưu trữ');
      if (!/đã lưu trữ — chặn đăng nhập và chặn key/.test(manage)) {
        throw new Error('tuỳ chọn lưu trữ không nói nó chặn cả key');
      }

      // (8) User hệ thống: không nút xoá, không nút lưu trữ, ô tên bị khoá.
      opened = [];
      await openUserManage('u_sys');
      const sysManage = opened[0] || '';
      if (sysManage.includes('confirmDeleteUser(')) throw new Error('modal user hệ thống vẫn cho xoá');
      if (sysManage.includes('archiveUser(')) throw new Error('modal user hệ thống vẫn cho lưu trữ');
      if (!/id="us-user"[^>]*disabled/.test(sysManage)) throw new Error('ô tên user hệ thống không bị khoá');
      checks.push('modal quản lý: đủ 5 khối, nói thật ô Vai trò, cho chọn lưu trữ; user hệ thống bị khoá tên và không xoá được');

      // (9) Xoá user CÒN DỮ LIỆU: phải hiện đúng con số và mời sang lưu trữ, không
      // hiện ô gõ tên. Đây là ranh giới quan trọng nhất của cả nhóm case.
      opened = [];
      await confirmDeleteUser('u_rich', 'testuser');
      const blocked = opened[0] || '';
      if (!blocked.includes('dòng sổ cái ví')) throw new Error('không nói tên vật chặn');
      if (!blocked.includes('4')) throw new Error('không nói SỐ vật chặn');
      if (!blocked.includes('bản ghi thu tiền')) throw new Error('bỏ sót vật chặn thứ hai');
      if (!blocked.includes('archiveUser(')) throw new Error('không mời đường lưu trữ thay thế');
      if (blocked.includes('du-name')) throw new Error('user còn dữ liệu vẫn mở được ô gõ tên để xoá');

      // (10) User hệ thống: nói lý do được bảo vệ, không mở ô gõ tên.
      opened = [];
      await confirmDeleteUser('u_sys', 'system');
      const prot = opened[0] || '';
      if (!prot.includes('mồ côi')) throw new Error('không nói lý do user hệ thống được bảo vệ');
      if (prot.includes('du-name')) throw new Error('user hệ thống vẫn mở được ô gõ tên để xoá');

      // (11) User SẠCH: mở ô gõ tên, và tên gõ sai thì KHÔNG gọi DELETE.
      opened = [];
      await confirmDeleteUser('u_clean', 'alice');
      const clean = opened[0] || '';
      if (!clean.includes('du-name')) throw new Error('user sạch không mở được ô xác nhận');
      if (!clean.includes('doDeleteUser(')) throw new Error('user sạch không có nút xoá thật');
      const nameBox = new El('input');
      nameBox.id = 'du-name';
      byID['du-name'] = nameBox;
      const beforeWrong = deleteCalls;
      nameBox.value = 'alic';
      await doDeleteUser('u_clean', 'alice');
      if (deleteCalls !== beforeWrong) throw new Error('tên gõ sai vẫn gọi DELETE');
      if (!toasts.some(t => t.isErr && /không khớp/.test(t.msg))) {
        throw new Error('tên gõ sai không báo gì');
      }
      nameBox.value = 'alice';
      await doDeleteUser('u_clean', 'alice');
      if (deleteCalls !== beforeWrong + 1) throw new Error('tên gõ đúng vẫn không xoá');
      checks.push('xoá user: còn dữ liệu thì nói đủ con số + mời lưu trữ, user hệ thống được bảo vệ, user sạch phải gõ đúng tên');

      // (12) Phiên đăng nhập: GET /users/sessions phải ĐƯỢC GỌI và vẽ ra bảng.
      // Endpoint này có từ trước và chưa từng được cổng gọi — admin thu hồi phiên
      // mà không thấy mình vừa cắt bao nhiêu thiết bị, từ IP nào.
      const box = new El('div');
      box.id = 'us-sessions';
      byID['us-sessions'] = box;
      requests = [];
      await loadUserSessions('u_rich');
      if (!requests.some(r => r.startsWith('GET') && r.includes('/users/sessions'))) {
        throw new Error('không gọi danh sách phiên');
      }
      if (!box.innerHTML.includes('203.0.113.9')) throw new Error('không vẽ IP của phiên');
      if (!box.innerHTML.includes('a1b2c3d4e5f6')) throw new Error('không vẽ danh tính phiên');
      assertTablesAligned('bảng phiên', box.innerHTML);

      // (13) Key và đơn của user đi qua endpoint LỌC THEO USER, không lọc phía cổng.
      // /keys chặn 100 hàng và /orders chặn 200 hàng, nên lọc phía cổng sẽ ra bảng
      // rỗng cho user cũ — sai theo kiểu im lặng.
      opened = []; requests = [];
      await showUserKeys('u_rich', 'testuser');
      if (!requests.some(r => r.includes('/users/keys?user_id=u_rich'))) {
        throw new Error('không gọi endpoint key theo user');
      }
      if (!opened[0].includes('sk***77')) throw new Error('không hiện key của user');
      assertTablesAligned('bảng key của user', opened[0]);

      opened = []; requests = [];
      await showUserOrders('u_rich', 'testuser');
      if (!requests.some(r => r.includes('/orders?user_id=u_rich'))) {
        throw new Error('không lọc đơn theo user ở server');
      }
      if (!opened[0].includes('Gói A')) throw new Error('không hiện đơn của user');
      assertTablesAligned('bảng đơn của user', opened[0]);
      checks.push('từ một user tới được phiên, key và đơn của chính user đó, lọc ở server');

      // (13b) Mọi đường ĐI KHỎI TRANG phải đóng cả chồng modal, không chỉ modal
      // trên cùng. "Key của user" mở modal thứ hai trên modal "Quản lý"; bấm Chi
      // tiết mà chỉ closeModal() thì modal Quản lý còn nguyên và phủ lên trang key.
      opened = [];
      await showUserKeys('u_rich');
      if (/closeModal\(\);openKeyPage/.test(opened[0])) {
        throw new Error('nút Chi tiết chỉ đóng modal trên cùng, để lại modal Quản lý phủ lên trang key');
      }
      if (!/closeAllModals\(\);openKeyPage/.test(opened[0])) {
        throw new Error('nút Chi tiết không đóng chồng modal trước khi sang trang key');
      }
      for (const fn of ['function archiveUser', 'function unlockUser', 'function openUserLogs',
                        'async function doDeleteUser', 'async function saveUserSettings']) {
        const at = PAGE_MARKUP.indexOf(fn);
        if (at < 0) throw new Error('mất hàm ' + fn);
        const body = PAGE_MARKUP.slice(at, at + 700);
        if (/[^l]closeModal\(\)/.test(body)) {
          throw new Error(fn + ' navigate đi mà chỉ đóng modal trên cùng');
        }
      }
      checks.push('mọi hành động đi khỏi trang đóng cả chồng modal, không để modal cũ phủ lên trang mới');

      // (14) Log của user: server đã nhận user_id từ đầu, cổng phải GỬI nó.
      global.showModal = savedModal;
      navigations = [];
      openUserLogs('u_rich');
      if (logState.user_id !== 'u_rich') throw new Error('không đặt bộ lọc log theo user');
      if (!navigations.includes('logs')) throw new Error('không sang trang log');
      if (!logFilterQuery().includes('user_id=u_rich')) {
        throw new Error('truy vấn log không mang user_id — server nhận tham số này từ đầu');
      }
      // Ô lọc phải HIỆN RA để admin thấy và xoá được, không phải một bộ lọc tàng
      // hình: sang trang log với user_id đã đặt mà không có ô nào hiện nó thì lần
      // sau admin xem log toàn hệ thống mà vẫn đang lọc một user.
      //
      // Kiểm tĩnh trên PAGE_MARKUP chứ không render trang log: renderLogs fan-out
      // sang sysLogs và bốn endpoint khác, dựng đủ fixture cho chúng chỉ để tìm một
      // thẻ input là đổi phạm vi case này thành phạm vi khác.
      if (!PAGE_MARKUP.includes('id="lf-user"')) throw new Error('trang log không có ô lọc user hiện ra');
      if (!/'key_id','user_id'/.test(PAGE_MARKUP)) throw new Error('applyLogFilter không đọc ô lọc user');
      logState = Object.assign({}, logState, {user_id: ''});
      checks.push('log lọc được theo user, và bộ lọc đó hiện ra để xoá');

      // (15) Lưu cài đặt: user hệ thống KHÔNG được gửi username lên.
      // Host từ chối đổi tên user hệ thống, nên gửi tên lên là mất cả lần lưu —
      // admin sửa chế độ ví rồi nhận 400 vì một ô mình không sửa.
      global.showModal = (h) => { opened.push(h); return new El('div'); };
      opened = [];
      await openUserManage('u_sys');
      for (const [id, val] of [['us-user','system'],['us-role','admin'],['us-wallet','prepaid'],
                               ['us-limit','0'],['us-status','active'],['us-pass','']]) {
        const el = new El(id === 'us-limit' ? 'input' : 'input');
        el.id = id; el.value = val;
        if (id === 'us-user') el.disabled = true;
        byID[id] = el;
      }
      requests = []; bodies = [];
      await saveUserSettings('u_sys');
      const sent = bodies.filter(b => b.path.includes('/users/update'));
      if (!sent.length) throw new Error('không gửi lần lưu nào');
      if ('username' in sent[0].body) throw new Error('vẫn gửi username của user hệ thống lên');
      if (sent[0].body.wallet_mode !== 'prepaid') throw new Error('lần lưu mất mất trường khác');
      checks.push('lưu cài đặt user hệ thống không gửi username lên, nên không bị từ chối cả lần lưu');
    } finally {
      global.fetch = savedFetch;
      global.showModal = savedModal;
      global.confirm = savedConfirm;
      global.navigate = savedNavigate;
    }
  }

  console.log(checks.join('\n'));
  console.log('\nOK: ' + checks.length + ' checks');
})().catch(e => { console.error(e.stack || e.message); process.exit(1); });
