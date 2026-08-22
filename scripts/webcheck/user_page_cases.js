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

console.log(checks.join('\n'));
console.log('\nOK: ' + checks.length + ' checks');
