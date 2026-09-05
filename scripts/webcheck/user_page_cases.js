// Fixtures + assertions for the /user page. Runs as a second script in the harness's
// global scope so it can see the page's top-level `let` state.

const line = (over) => Object.assign({
  id: 'kp1', unit: 'token', unit_label: 'token', period_hours: 5, period_label: '5 giờ',
  total_amount: 1000, used_amount: 400, remaining: 600, unlimited: false,
  used_percent: 40, blocking: false, status: 'active', status_label: 'Đang dùng',
  status_tone: 'success',
}, over);
const plan = (over) => Object.assign({
  group_id: 'g1', label: 'Gói A', mode: 'rolling', mode_label: 'Hồi theo thời gian',
  priority: 10, position: 1, state: 'Đang dùng', tone: 'success', lines: [line({})],
}, over);
const fixKey = (over) => Object.assign({
  id: 'k1', prefix: 'mkp_ab', masked: 'mkp_ab••••1234', name: 'Máy ở nhà',
  status: 'active', state: 'Đang dùng', state_tone: 'success', expires_at: 0, rpm: 0,
  allowed_models: ['claude-sonnet-5'], serving_plan: 'g1',
  plans: [plan({}), plan({group_id: 'g2', label: 'Gói B', position: 2, state: 'Dự bị', tone: 'warn'}),
    plan({group_id: 'g3', label: 'Gói C', position: 3, state: 'Hết hạn mức', tone: 'danger',
      blocked_by: 'token / 5 giờ', reopens_at: Date.now() + 3600e3,
      lines: [line({blocking: true, used_amount: 1000, used_percent: 100,
        status_label: 'Hết hạn mức', status_tone: 'danger', reopens_at: Date.now() + 3600e3}),
        line({id: 'kp2', unit: 'request', unit_label: 'request', total_amount: null,
          unlimited: true, period_hours: 0, period_label: 'trọn đời'})]})],
  overflow_to_wallet: false, created_at: Date.now(), last_used_at: Date.now(),
}, over);
const fixLogs = {logs: [{created_at: Date.now(), model: 'claude-sonnet-5', provider: 'claude',
  outcome: 'succeeded', http_status: 200, input_tokens: 120, output_tokens: 340,
  cost: 12345, latency_ms: 890, key_id: 'k1', key_masked: 'mkp_ab••••1234'}], total: 1, page: 1};

const checks = [];
function check(name, fn){
  const html = fn();
  if (typeof html !== 'string' || !html.length) throw new Error(name + ': empty render');
  if (html.includes('undefined')) throw new Error(name + ': renders the string "undefined"');
  if (html.includes('NaN')) throw new Error(name + ': renders NaN');
  checks.push(name + ' (' + html.length + ' chars)');
}

// Tier 1, both states: the paste box, and a key someone pasted.
probeData = null;
check('tier1 empty', tier1);
probeKey = 'mkp_secret'; probeData = {key: fixKey({}), logs: fixLogs};
check('tier1 with key', tier1);
if (tier1().includes('mkp_secret')) throw new Error('tier1 leaks the pasted key into the DOM');
if (!tier1().includes('Dự bị')) throw new Error('tier1 does not show a standby plan');

// Tier 2.
me = {username: 'ha', balance: 5000000};
dashboard = {me: me, keys: [fixKey({}), fixKey({id: 'k2', name: '', plans: []})],
  stats: {per_model: [{ref: 'claude-sonnet-5', requests: 10, cost: 100, tokens: 500, errors: 1}],
    buckets: [{executions: 3}, {executions: 7}], per_key: []}, logs: fixLogs};
check('tier2', tier2);
if (!tier2().includes('openKey(')) throw new Error('tier2 key card does not open tier 3');
dashboard = null;
check('tier2 loading', tier2);

// Tier 3.
view = {tier: 3, keyId: 'k1', panel: 'overview'};
keyDetail = fixKey({}); keyDetail.logs = fixLogs;
check('tier3', tier3);
if (!tier3().includes('movePlan(')) throw new Error('tier3 offers no plan reordering');
if (!tier3().includes('Log của key này')) throw new Error('tier3 does not carry the key log');
keyDetail = null;
check('tier3 loading', tier3);

// The shell at every tier, signed in and out.
keyDetail = fixKey({});
[1, 2, 3].forEach(t => {
  view = {tier: t, keyId: 'k1', panel: 'overview'};
  me = {username: 'ha', balance: 0};
  check('shell tier' + t + ' signed in', () => shell(crumbs()));
  me = null;
  check('shell tier' + t + ' guest', () => shell(crumbs()));
});

// Navigation must never leave /user: every URL the page can build keeps the path.
me = {username: 'ha'};
[{tier: 1}, {tier: 2}, {tier: 3, keyId: 'k1'}].forEach(s => {
  const url = urlFor(s);
  if (!url.startsWith('/user')) throw new Error('urlFor(' + JSON.stringify(s) + ') = ' + url);
  checks.push('urlFor tier' + s.tier + ' = ' + url);
});

// The blocked plan must name the line that stopped it, and its unlimited sibling must
// not render a meter that reads as full.
const drained = planCard(fixKey({}).plans[2], 2, 3, true);
if (!drained.includes('đang chặn')) throw new Error('a blocked line is not marked blocking');
if (!drained.includes('không giới hạn')) throw new Error('an unlimited line lost its label');

// Full render at every tier: catches anything reached only through render().
[1, 2, 3].forEach(t => {
  view = {tier: t, keyId: 'k1', panel: 'overview'};
  render();
  checks.push('render tier' + t);
});


// Every API call must carry the prefix the page was served from. The first deploy
// behind a proxy rule for ^/user showed the cost of absolute paths: '/me/keys'
// left the prefix, reached the host's other backend, and answered 404, so the
// page rendered and nothing inside it worked.
if (apiURL('/me/keys') !== '/user/me/keys') {
  throw new Error("apiURL('/me/keys') = " + apiURL('/me/keys') + ', want /user/me/keys');
}
if (apiURL('/v1/key/check?key=x') !== '/user/v1/key/check?key=x') {
  throw new Error('apiURL lost the query: ' + apiURL('/v1/key/check?key=x'));
}
checks.push('api calls carry the mount prefix');

// A root install has nothing to prepend and must not build '//me/keys'.
{
  const saved = BASE_PATH;
  try {
    BASE_PATH = '/';
    if (apiURL('/me/keys') !== '/me/keys') {
      throw new Error("root install: apiURL('/me/keys') = " + apiURL('/me/keys'));
    }
    checks.push('root install calls stay unprefixed');
  } finally {
    BASE_PATH = saved;
  }
}


// A lifetime line has no period to repeat. "mỗi trọn đời" was rendering on every
// lifetime plan, glueing a rolling-line prefix onto a label that already said the
// budget never renews.
{
  const k = fixKey({});
  const lifetime = {unit_label: 'credit', period_label: 'trọn đời', period_hours: 0,
    unlimited: true, status_label: 'Đang dùng', status_tone: 'success', blocking: false};
  const rolling = Object.assign({}, lifetime, {period_label: '5 giờ', period_hours: 5});
  if (qlineRow(lifetime).includes('mỗi trọn đời')) throw new Error('lifetime line still says "mỗi trọn đời"');
  if (!qlineRow(lifetime).includes('trọn đời')) throw new Error('lifetime line lost its label');
  if (!qlineRow(rolling).includes('mỗi 5 giờ')) throw new Error('rolling line lost its "mỗi" prefix');
  checks.push('lifetime line reads "trọn đời", rolling keeps "mỗi"');
}

// The paste-key box is the one screen whose whole job is "paste your key", so its
// placeholder must show the format this plugin actually issues: sk- + base32.
{
  probeData = null;
  const html = tier1();
  if (html.includes('mkp_')) throw new Error('probe box still advertises the mkp_ prefix');
  if (!html.includes('placeholder="sk-')) throw new Error('probe box does not show the sk- format');
  checks.push('paste-key box shows the sk- format');
}

// The owner must be able to copy the key itself, not the mask: nobody can call the
// API with a string full of asterisks. And "Bỏ gói" only appears while another
// plan remains — removing the last one would block every request, and the server
// refuses it, so the button must not offer it.
{
  const k = fixKey({});
  const many = planCard(k.plans[0], 0, 3, true, k.id);
  const only = planCard(k.plans[0], 0, 1, true, k.id);
  const guest = planCard(k.plans[0], 0, 3, false, k.id);
  if (!many.includes('removePlan')) throw new Error('no remove button with several plans');
  if (only.includes('removePlan')) throw new Error('remove offered on a key with one plan');
  if (guest.includes('removePlan')) throw new Error('remove offered to someone who only pasted the key');
  checks.push('Bỏ gói: owner with 2+ plans only');

  view = {tier: 3, keyId: k.id, panel: 'overview'};
  keyDetail = k;
  const t3 = tier3();
  if (t3.includes('Copy mask')) throw new Error('T3 still copies the unusable mask');
  if (!t3.includes('revealMyKey')) throw new Error('T3 has no button to copy the real key');
  checks.push('T3 copies the real key, not the mask');
}


// Model & provider are one restriction seen from two sides; a long list collapses
// instead of running down the page, and a provider restriction says what it means
// in plain words.
{
  const short = modelChips(['a', 'b']);
  if (!short.includes('chip')) throw new Error('short model list lost its chips');
  const manyModels = Array.from({length: 30}, (_, i) => 'm' + i);
  const long = modelChips(manyModels);
  if (!long.includes('<details')) throw new Error('long model list did not collapse');
  if (!long.includes('30 model')) throw new Error('collapse summary lacks the count');
  checks.push('model list collapses with a count');

  const noProv = providerLine([]);
  if (!noProv.includes('Không giới hạn')) throw new Error('empty providers should say unrestricted');
  const provs = providerLine(['anthropic']);
  if (!provs.includes('CHỈ')) throw new Error('provider restriction must say it restricts');
  checks.push('provider line states the restriction plainly');
}

// Trang user cũng phải nói VÌ SAO lượt gọi không thành. Trước đây chỉ có badge
// "failed" + số HTTP, nên user không biết vì hết hạn mức, model đang nghỉ, hay
// nhà cung cấp lỗi — ba việc cần ba hành động khác nhau từ phía họ.
{
  const rowOf = (over) => Object.assign({
    id: 1, created_at: 1787000000000, model: 'claude-opus-5', provider: 'claude',
    outcome: 'failed', http_status: 0, input_tokens: 0, output_tokens: 0,
    cost: 0, latency_ms: 120, error_code: '',
  }, over);

  const ok = logResultCell(rowOf({outcome: 'succeeded', input_tokens: 100, output_tokens: 20}));
  if (!ok.includes('thành công')) throw new Error('lượt thành công mất nhãn');

  const quota = logResultCell(rowOf({error_code: 'quota_exhausted', http_status: 402}));
  if (!quota.includes('Hết hạn mức')) throw new Error('không dịch mã quota_exhausted');
  if (!quota.includes('Mua thêm gói')) throw new Error('không nói user nên làm gì');

  const cooldown = logResultCell(rowOf({error_code: 'model_cooldown', http_status: 500}));
  if (!cooldown.includes('Đang nghỉ')) throw new Error('không dịch mã model_cooldown');
  if (cooldown === quota) throw new Error('hai nguyên nhân khác nhau ra cùng một ô');

  // Client ngắt giữa đường nhưng token đã dùng: phải nói rõ vẫn bị tính.
  const canceled = logResultCell(rowOf({
    outcome: 'canceled', error_code: 'client_canceled',
    input_tokens: 5000, output_tokens: 100,
  }));
  if (!canceled.includes('Bị ngắt')) throw new Error('không dịch mã client_canceled');
  if (!canceled.includes('vẫn được tính')) throw new Error('không nói token đã dùng vẫn bị tính');

  // 0 token: không được hiện là thành công.
  const zero = logResultCell(rowOf({outcome: 'succeeded', error_code: 'no_tokens'}));
  if (zero.includes('thành công')) throw new Error('0 token vẫn báo thành công ở trang user');

  for (const cell of [ok, quota, cooldown, canceled, zero]) {
    if (/undefined|NaN/.test(cell)) throw new Error('ô kết quả render undefined/NaN: ' + cell);
    if (cell.includes('{"error"')) throw new Error('trang user in JSON thô của upstream');
  }
  checks.push('trang user nói rõ nguyên nhân từng lượt gọi, không in JSON thô');

  // Ô kết quả phải là MỘT badge: bản cũ xếp bốn khối dọc nên hàng cao gấp bốn mà
  // chữ vẫn ngắt giữa từ. Mọi câu giải thích chuyển vào tooltip.
  for (const cell of [quota, cooldown, canceled, zero]) {
    if ((cell.match(/<div/g) || []).length > 0) throw new Error('ô kết quả còn khối xếp dọc: ' + cell);
    if (!cell.includes('title=')) throw new Error('ô kết quả mất câu giải thích ở tooltip: ' + cell);
  }
  // Nhãn ô bảng phải ngắn thật — nhãn 20 ký tự ("Bị ngắt giữa đường",
  // "Nhà cung cấp không được phép") là thứ làm hàng xuống dòng.
  for (const code of Object.keys(USER_ERROR_CODES)) {
    const meta = USER_ERROR_CODES[code];
    const short = meta.short || meta.label;
    if (short.length > 16) throw new Error('nhãn ô bảng của ' + code + ' quá dài (' + short.length + '): ' + short);
    if (!meta.why) throw new Error('mã ' + code + ' mất câu giải thích đầy đủ');
  }
  checks.push('nhãn ô kết quả ≤ 16 ký tự, giải thích đầy đủ ở tooltip (' + Object.keys(USER_ERROR_CODES).length + ' mã)');
}

/* ===== CHUỖI THỬ TÀI KHOẢN Ở TRANG USER =====
 * User cần biết request của mình đã phải thử mấy tài khoản và vì sao từng lượt
 * trước đó lỗi — nhưng KHÔNG được thấy id tài khoản nội bộ (server chỉ trả slot).
 * Request một lượt thì không sinh hàng con.
 */
{
  const rows = [
    {request_id: 'r-multi', created_at: 1787000000000, model: 'claude-fable-5',
     outcome: 'succeeded', input_tokens: 300, output_tokens: 800, cost: 1692535, latency_ms: 33000},
    {request_id: 'r-one', created_at: 1787000000001, model: 'claude-fable-5',
     outcome: 'succeeded', input_tokens: 10, output_tokens: 20, cost: 900, latency_ms: 1200},
  ];
  const chains = {
    'r-multi': [
      {attempt_no: 1, slot: 1, outcome: 'failed', error_code: 'upstream_failing',
       http_status: 502, duration_ms: 940, total_tokens: 0, cost: 0, switched_away: true},
      {attempt_no: 2, slot: 2, outcome: 'succeeded', error_code: '', http_status: 200,
       duration_ms: 32100, total_tokens: 336343, cost: 1692535, switched_away: false},
    ],
    'r-one': [
      {attempt_no: 1, slot: 1, outcome: 'succeeded', http_status: 200, duration_ms: 1200,
       total_tokens: 30, cost: 900, switched_away: false},
    ],
  };
  const html = logTable(rows, false, chains);
  const chainRows = html.split('class="chain-row"').length - 1;
  if (chainRows !== 1) throw new Error('phải đúng 1 hàng chuỗi (chỉ request nhiều lượt), có ' + chainRows);
  if (!html.includes('Đã thử 2 tài khoản')) throw new Error('không nói đã thử mấy tài khoản');
  if (!html.includes('tài khoản 1') || !html.includes('tài khoản 2')) throw new Error('thiếu số thứ tự tài khoản');
  if (!html.includes('Nhà cung cấp đang lỗi')) throw new Error('lượt lỗi không được dịch sang câu user đọc được');
  if (!html.includes('thành công')) throw new Error('không đánh dấu lượt thành công');
  if (html.includes('apikey:')) throw new Error('phơi id tài khoản nội bộ ra trang user');
  if (/undefined|NaN/.test(html)) throw new Error('chuỗi trang user render undefined/NaN');
  checks.push('trang user hiện chuỗi thử tài khoản, che id nội bộ, một lượt không sinh hàng con');
}

// ===== Q52: trang user nói CÙNG MỘT chuyện với trang quản trị =====
{
  // Token vào cứu được phải vào cột In. Không cộng thì request mà nhà cung cấp
  // không khai token vào sẽ hiện "0 / 838" — user đọc thành "bị tính tiền mà
  // không dùng gì".
  if (userInTokens({input_tokens: 0, recovered_input_tokens: 265678}) !== 265678) {
    throw new Error('cột In của trang user không cộng token vào cứu được');
  }
  // QUY ƯỚC CACHE: hai hàng dưới đây có cùng quan hệ độ lớn KHÁC nhau nhưng
  // không phép so số nào phân biệt được chúng đúng cả hai — đó là lý do UI thôi
  // đoán và đọc total_tokens, con số CPA tính từ THÂN GỐC nơi còn biết hình dạng.
  //
  // Hàng kiểu Anthropic Messages: cache TÁCH RỜI input, nên CPA cho
  // total = 10 + 900 + 90 = 1000 (parseClaudeUsageNode cộng cả cache).
  if (userInTokens({input_tokens: 10, cache_read_tokens: 900, cache_creation_tokens: 90,
      total_tokens: 1000, output_tokens: 0}) !== 1000) {
    throw new Error('cột In của trang user tính sai khi cache tách rời input');
  }
  // Hàng kiểu OpenAI: cache là TẬP CON của input, nên CPA cho total = input
  // (parseOpenAIStyleUsageNode lấy total thẳng từ node). Cộng thêm là gấp đôi.
  if (userInTokens({input_tokens: 1198022, cache_read_tokens: 1197991, cache_creation_tokens: 0,
      total_tokens: 1198022, output_tokens: 0}) !== 1198022) {
    throw new Error('cột In của trang user gấp đôi khi cache đã gồm trong input');
  }
  // KHÔNG có total (hàng cũ trước khi CPA gửi total, hoặc usage chưa về): cộng
  // trơn. Bỏ cache là chắc chắn MẤT token, cộng chỉ sai khi cache là tập con —
  // nên chọn phía không mất số của khách.
  if (userInTokens({input_tokens: 10, cache_read_tokens: 900, cache_creation_tokens: 90}) !== 1000) {
    throw new Error('không có total_tokens thì cột In phải cộng trơn, không bỏ cache');
  }
  // Hàng chỉ có token cứu được vẫn phải được coi là ĐÃ PHỤC VỤ.
  const recovered = logResultCell({outcome: 'succeeded', input_tokens: 0,
    output_tokens: 838, recovered_input_tokens: 265678});
  if (!recovered.includes('thành công')) {
    throw new Error('lượt chỉ có token cứu được không được coi là thành công: ' + recovered);
  }
  // Hàng lỗi mang MÃ tra cứu được, giống trang quản trị.
  const failed = logResultCell({outcome: 'failed', error_code: 'quota_exhausted',
    http_status: 402, input_tokens: 0, output_tokens: 0});
  if (!failed.includes('quota_exhausted')) {
    throw new Error('trang user mất mã lỗi: ' + failed);
  }
  // Thành công vẫn KHÔNG mã.
  const okRow = logResultCell({outcome: 'succeeded', input_tokens: 5, output_tokens: 5});
  if (/quota_exhausted|no_tokens|_/.test(okRow.replace(/class="[^"]*"/g, ''))) {
    throw new Error('hàng thành công của trang user in mã lỗi: ' + okRow);
  }
  // Hàng đã cứu có input=0 mà cache>0 (vòng cứu điền cả hai cột), nên phép "dùng
  // phần cứu" phải chạy TRƯỚC phép cache — nếu không cột In trả về cache.
  if (userInTokens({input_tokens: 0, cache_read_tokens: 71591, cache_creation_tokens: 0,
      recovered_input_tokens: 71593}) !== 71593) {
    throw new Error('cột In trang user của hàng đã cứu trả về cache thay vì số cứu được');
  }
  if (userInTokens({input_tokens: 251921, cache_read_tokens: 251496,
      recovered_input_tokens: 168229, total_tokens: 253488,
      output_tokens: 1567}) !== 251921) {
    throw new Error('host đã khai mà cột In trang user vẫn dùng phần cứu');
  }
  checks.push('trang user: token cứu được vào cột In, hàng lỗi mang mã, thành công không mã');
}

console.log(checks.join('\n'));
console.log('\nOK: ' + checks.length + ' checks');
