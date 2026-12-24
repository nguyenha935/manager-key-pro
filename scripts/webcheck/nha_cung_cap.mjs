// Ô "Nhà cung cấp" và cây mượn khoá của bốn form nguồn API bổ sung.
//
// Chạy sau uicheck.mjs (scripts/uicheck), trên mkpdev đang chạy. Cảnh này trỏ
// mkpdev vào tệp config mẫu của RIÊNG nó: nhóm gemini để trống base-url (như
// nhóm "AI Studio" của bản thật, đo 2026-12-07) và một nhóm
// openai-compatibility trỏ 127.0.0.1:9. Khoá đều là chữ giả. Không lưu nguồn
// nào: chỉ mở form, chọn, đọc lại DOM.
//
// Hỏi đúng những điều đã hỏng trên bản trước:
//  - chọn một nhà có sẵn thì Base URL và giao thức được điền (trước: không gì);
//  - cây mượn khoá chỉ cho một nhóm, và nhóm hiện địa chỉ thật của nó;
//  - để trống Base URL mà mượn khoá thì trang nói địa chỉ sẽ gọi;
//  - tab Rerank không mời mượn khoá Gemini chính chủ.
import { writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join, resolve } from 'node:path';

const { chromium } = createRequire(resolve(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright');

// Tệp trang bản tiếng Việt: mọi câu các phép kiểm dưới đây tìm đều viết bằng tiếng Việt.
const ADMIN = 'http://127.0.0.1:18317/plugins/manager-key-pro/vi.html';
const ROOT = process.env.MKPDEV_ROOT || '/tmp/mkpdev-data';
const CFG = join(ROOT, 'cpa-config-nha-cung-cap.yaml');
writeFileSync(CFG, [
  'server:', '  port: 18451',
  'gemini-api-key:',
  '  - api-key: khoa-gia-g1',
  '  - api-key: khoa-gia-g2',
  'openai-compatibility:',
  '  - name: thu', '    base-url: http://127.0.0.1:9/v1',
  '    api-key-entries:', '      - api-key: khoa-gia-3',
  '',
].join('\n'), { mode: 0o600 });

const loi = [];
const ok = (dieu, that, ghi = '') => {
  console.log(`${that ? 'OK  ' : 'SAI '} ${dieu}${ghi ? '  ' + ghi : ''}`);
  if (!that) loi.push(dieu);
};

const browser = await chromium.launch();
// Trang quản trị theo ngôn ngữ trình duyệt khi CPA chưa chọn tiếng nào: mọi cửa sổ ở đây là máy
// tiếng Việt.
const moCua = browser.newContext.bind(browser);
browser.newContext = o => moCua({ locale: 'vi-VN', ...o });
const page = await browser.newPage({ viewport: { width: 1600, height: 1100 } });
page.on('pageerror', e => ok('trang không có lỗi JS', false, e.message));
await page.goto(ADMIN);
await page.evaluate(() => sessionStorage.setItem('mkp_key', 'mkpdev'));
await page.reload();
await page.waitForTimeout(1500);
const truoc = await page.evaluate(async cfg => {
  const cu = (await apiGet('/setup/paths')).cpa_config || {};
  await apiPost('/setup/cpa-config', { path: cfg });
  return cu.source === 'manual' ? cu.path : '';
}, CFG);

const moForm = async (tab, form) => {
  await page.evaluate(t => apiTabPick(t), tab);
  await page.waitForTimeout(2000);
  await page.evaluate(f => window[f](''), form);
  await page.waitForTimeout(500);
};
const nhom = pfx => page.evaluate(p => [...document.querySelectorAll('#' + p + '-borrow .tree-group')].map(g => ({
  ten: g.querySelector('input[data-role=bprov]').value,
  nhan: (g.querySelector('.tree-p b') || {}).textContent || '',
  diaChi: (g.querySelector('.tree-p small') || {}).textContent || '',
  khoa: g.querySelector('input[data-role=bprov]').disabled,
  mo: g.classList.contains('off'),
})), pfx);
/* oNha đọc ô Nhà cung cấp: giá trị theo thứ tự, và những giá trị chọn được. */
const oNha = pfx => page.evaluate(p => {
  const o = [...document.querySelectorAll('#' + p + '-prov option')];
  return { tatCa: o.map(x => x.value), duoc: o.filter(x => !x.disabled).map(x => x.value),
    nhan: Object.fromEntries(o.map(x => [x.value, x.textContent])) };
}, pfx);
const ds = {};
/* Cloudflare: token thuộc một tài khoản nên Account ID nằm ở TỪNG hàng khoá
 * (như 9router); Base URL của nguồn là khuôn chỉ đọc. */
const ACCT = '0123456789abcdef0123456789abcdef', ACCT2 = 'fedcba9876543210fedcba9876543210';
const CF_TPL = 'https://api.cloudflare.com/client/v4/accounts/{account_id}/ai';
const docTk = pfx => page.evaluate(p => ({
  base: document.getElementById(p + '-base').value,
  khoa: document.getElementById(p + '-base').readOnly,
  loi: (document.getElementById(p + '-acctmsg') || {}).textContent || '',
  kieu: (document.getElementById(p + '-keys') || {}).dataset?.mode || '',
  cot: [...document.querySelectorAll('#' + p + '-keys .krow-head span')].map(e => e.textContent),
  khoaGui: readKeyRows(p),
}), pfx);
/* dienKhoa gõ khoá và Account ID vào hàng thứ i (thêm hàng khi thiếu). */
const dienKhoa = async (pfx, i, key, addr) => {
  if (i >= await page.locator('#' + pfx + '-keys .krow:not(.krow-head)').count()) await page.evaluate(p => keyRowAdd(p), pfx);
  const hang = page.locator('#' + pfx + '-keys .krow:not(.krow-head)').nth(i);
  await hang.locator('[data-kf=key]').fill(key);
  await hang.locator('[data-kf=addr]').fill(addr);
};
const tick = (pfx, ten) => page.evaluate(([p, t]) => {
  const cb = [...document.querySelectorAll('#' + p + '-borrow input[data-role=bprov]')].find(x => x.value === t);
  cb.checked = true;
  cb.dispatchEvent(new Event('change'));
}, [pfx, ten]);
const docForm = pfx => page.evaluate(p => ({
  base: document.getElementById(p + '-base').value,
  dialect: (document.getElementById(p + '-dialect') || {}).value || '',
  goiY: (document.getElementById(p + '-basehint') || {}).textContent || '',
  muon: readBorrowRefs(p),
}), pfx);

// Rerank: chọn Cohere thì điền địa chỉ và giao thức; cây không có Gemini.
await moForm('rerank', 'rrProviderForm');
const rrNhom = await nhom('rrp');
/* Khoá Gemini chính chủ không phục vụ Rerank: nhóm vẫn hiện (để khoá không
 * biến mất không lời giải thích) nhưng mờ, không chọn được, kèm lý do. */
const rrGem = rrNhom.find(g => g.ten === 'gemini');
const rrThu = rrNhom.find(g => g.ten === 'openai-compatible-thu');
ok('tab Rerank: nhóm Gemini hiện mờ, không chọn được, nói rõ Gemini không có Rerank; nhóm OpenAI-compatible chọn được',
  !!rrGem && rrGem.khoa && rrGem.mo && rrGem.diaChi === 'Google Gemini không có Rerank' && !!rrThu && !rrThu.khoa,
  JSON.stringify(rrNhom));
ds.rerank = await oNha('rrp');
await page.selectOption('#rrp-prov', 'cohere');
let f = await docForm('rrp');
ok('Rerank chọn Cohere thì Base URL và giao thức được điền', f.base === 'https://api.cohere.com' && f.dialect === 'cohere', JSON.stringify(f));
/* Cloudflare có reranker (@cf/baai/bge-reranker-base): Rerank chọn được, hỏi
 * Account ID, gốc ".../ai" và khuôn cloudflare. */
await page.selectOption('#rrp-prov', 'cloudflare');
await dienKhoa('rrp', 0, 'tok-a', ACCT);
f = await docForm('rrp');
let rrTk = await docTk('rrp');
ok('Rerank chọn Cloudflare: khuôn gốc .../ai, giao thức Cloudflare, Account ID ở từng khoá',
  f.base === CF_TPL && f.dialect === 'cloudflare' && rrTk.kieu === 'account'
  && rrTk.khoaGui[0].base_url === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT + '/ai', JSON.stringify({ f, rrTk }));
await page.selectOption('#rrp-prov', 'cohere');
await page.fill('#rrp-base', '');
await page.evaluate(() => baseHintUpdate('rrp'));
await tick('rrp', 'openai-compatible-thu');
f = await docForm('rrp');
ok('để trống Base URL mà mượn khoá thì trang nói địa chỉ sẽ gọi', f.goiY.includes('http://127.0.0.1:9/v1'), JSON.stringify(f));
await page.evaluate(() => closeDialog());

// Decision: nhóm Gemini hiện địa chỉ thật; chỉ một nhóm được chọn.
await moForm('decide', 'soSourceForm');
const soNhom = await nhom('so');
const gem = soNhom.find(g => g.ten === 'gemini');
ok('nhóm Gemini để trống base-url hiện địa chỉ mặc định của CPA',
  !!gem && gem.diaChi.includes('generativelanguage.googleapis.com'), JSON.stringify(soNhom));
await tick('so', 'gemini');
await tick('so', 'openai-compatible-thu');
f = await docForm('so');
ok('chọn nhóm thứ hai thì nhóm trước bị bỏ (một nguồn một nhóm)',
  JSON.stringify(f.muon) === '["openai-compatible-thu"]', JSON.stringify(f));
await tick('so', 'gemini');
f = await docForm('so');
ok('Decision mượn Gemini, để trống Base URL thì nói gọi Google',
  JSON.stringify(f.muon) === '["gemini"]' && f.goiY.includes('generativelanguage.googleapis.com'), JSON.stringify(f));
ds.systemone = await oNha('so');
await page.selectOption('#so-prov', 'scaledown');
f = await docForm('so');
ok('Decision chọn ScaleDown thì Base URL là địa chỉ ScaleDown và gợi ý theo khoá tắt', f.base === 'https://api.scaledown.ai' && f.goiY === '', JSON.stringify(f));
await page.selectOption('#so-prov', 'cloudflare');
let tk = await docTk('so');
ok('Decision chọn Cloudflare: Base URL là khuôn chỉ đọc, mỗi hàng khoá có cột Account ID',
  tk.khoa && tk.base === CF_TPL && tk.kieu === 'account' && tk.cot.includes('Account ID') && /từng hàng khoá/.test(tk.loi), JSON.stringify(tk));
await dienKhoa('so', 0, 'tok-a', ACCT);
await dienKhoa('so', 1, 'tok-b', ACCT2);
tk = await docTk('so');
ok('hai token của hai tài khoản: mỗi khoá gửi đi gốc .../accounts/<Account ID của nó>/ai',
  tk.khoaGui.length === 2 && tk.khoaGui[0].base_url === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT + '/ai'
  && tk.khoaGui[1].base_url === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT2 + '/ai', JSON.stringify(tk.khoaGui));
ok('lấy danh sách model bằng khoá vừa gõ thì hỏi đúng tài khoản của khoá ấy',
  await page.evaluate(() => fetchBase('so')) === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT + '/ai');
await page.evaluate(() => keyRowAdd('so'));
tk = await docTk('so');
ok('thêm hàng khoá không làm mất Account ID đã gõ', tk.khoaGui.length === 2 && tk.khoaGui[1].base_url.includes(ACCT2), JSON.stringify(tk.khoaGui));
await page.selectOption('#so-prov', 'foundry');
tk = await docTk('so');
ok('Foundry: khoá gắn với tài nguyên nên mỗi hàng khoá có cột Địa chỉ riêng, địa chỉ Cloudflare cũ không mang theo',
  tk.kieu === 'url' && tk.cot.includes('Địa chỉ riêng') && !tk.khoa && tk.khoaGui.every(k => k.base_url === ''), JSON.stringify(tk));
await page.selectOption('#so-prov', 'typesafe');
tk = await docTk('so');
ok('đổi sang nhà có địa chỉ chung: Base URL mở lại, khoá không mang địa chỉ riêng',
  !tk.khoa && tk.base === 'https://api.typesafe.ai' && tk.kieu === '' && tk.khoaGui.every(k => k.base_url === ''), JSON.stringify(tk));
await page.evaluate(() => closeDialog());

// Embeddings: chọn Gemini thì giao thức gemini; mượn Gemini để trống địa chỉ cũng vậy.
await moForm('embeddings', 'embProviderForm');
ds.embed = await oNha('emp');
/* Cohere có Embeddings (đường tương thích OpenAI /compatibility/v1/embeddings,
 * đo bằng khoá thật 2026-12-07): Embeddings chọn được Cohere. */
await page.selectOption('#emp-prov', 'cohere');
f = await docForm('emp');
ok('Embeddings chọn Cohere thì địa chỉ Cohere, giao thức OpenAI', f.base === 'https://api.cohere.com' && f.dialect === 'openai', JSON.stringify(f));
/* Khoá Cohere đã thêm ở tab Rerank phải dùng lại được ở Embeddings. Bản sao dữ
 * liệu thật có nguồn Rerank Cohere thì nhóm ấy phải có mặt và chọn được. */
const embNhom = await nhom('emp');
const coRr = embNhom.filter(g => /\(mkp-rerank\)/.test(g.nhan) && /api\.cohere\.com/.test(g.diaChi));
if (!coRr.length) console.log('    bỏ qua kiểm khoá Cohere dùng lại: bản sao không có nguồn Rerank Cohere');
else ok('khoá của nguồn Rerank Cohere hiện ở Embeddings và chọn được', coRr.every(g => !g.khoa && !g.mo), JSON.stringify(coRr));
await page.selectOption('#emp-prov', 'voyage');
f = await docForm('emp');
ok('Embeddings chọn Voyage thì địa chỉ Voyage, giao thức OpenAI', f.base === 'https://api.voyageai.com/v1' && f.dialect === 'openai', JSON.stringify(f));
await page.selectOption('#emp-prov', 'cloudflare');
await dienKhoa('emp', 0, 'tok-a', ACCT);
f = await docForm('emp');
const embTk = await docTk('emp');
ok('Embeddings chọn Cloudflare: khuôn gốc .../ai/v1, giao thức OpenAI, Account ID ở từng khoá',
  f.base === CF_TPL + '/v1' && f.dialect === 'openai' && embTk.kieu === 'account'
  && embTk.khoaGui[0].base_url === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT + '/ai', JSON.stringify({ f, embTk }));
await page.selectOption('#emp-prov', '');
await tick('emp', 'gemini');
f = await docForm('emp');
ok('Embeddings mượn Gemini, để trống Base URL thì giao thức chuyển sang gemini', f.base === '' && f.dialect === 'gemini', JSON.stringify(f));
await page.evaluate(() => closeDialog());

// Live: chọn được chỉ Gemini; nhà khác hiện mờ kèm lý do.
await moForm('live', 'liveProviderForm');
ds.live = await oNha('lvp');
ok('Live chọn được chỉ Gemini và "Khác", nhà khác ghi rõ không có Gemini Live',
  JSON.stringify(ds.live.duoc) === '["","gemini"]' && / — không có Gemini Live$/.test(ds.live.nhan.cohere || ''), JSON.stringify(ds.live));
/* Bốn tab cùng một danh sách nhà cung cấp, cùng thứ tự (trước 2026-12-07 tab
 * này có Cohere, tab kia có Cloudflare, tab khác không). */
const tabs = ['embed', 'rerank', 'live', 'systemone'];
ok('bốn tab cùng một danh sách nhà cung cấp theo cùng thứ tự',
  tabs.every(k => ds[k] && JSON.stringify(ds[k].tatCa) === JSON.stringify(ds.embed.tatCa)) && ds.embed.tatCa.length > 8,
  JSON.stringify(Object.fromEntries(tabs.map(k => [k, ds[k] && ds[k].tatCa]))));
ok('mỗi tab chọn được đúng nhà có loại API ấy',
  JSON.stringify(ds.embed.duoc) === '["","gemini","cohere","voyage","jina","openai","cloudflare","openai-compatible"]'
  && JSON.stringify(ds.rerank.duoc) === '["","cohere","voyage","jina","cloudflare","tei","openai-compatible"]'
  && JSON.stringify(ds.systemone.duoc) === '["","gemini","openai","typesafe","scaledown","foundry","cloudflare","openai-compatible"]',
  JSON.stringify(Object.fromEntries(tabs.map(k => [k, ds[k] && ds[k].duoc]))));
await page.evaluate(() => closeDialog());
await page.screenshot({ path: '/tmp/mkpdev-shots/nha-cung-cap.png' });

/* Hàng khoá trong cây mượn khoá là một <label> nằm trong ô .ctl, nên luật
 * nhãn ô (chữ hoa, đậm 800, 10,5px, display:block) từng áp lên cả hàng: chữ
 * to thô hơn nhóm và ô tick rớt xuống dòng riêng (đo 2026-12-08). */
await moForm('embeddings', 'embProviderForm');
const chu = await page.evaluate(() => {
  document.querySelectorAll('#emp-borrow .tree-kids').forEach(k => { k.style.display = ''; });
  const st = e => { if (!e) return null; const c = getComputedStyle(e); return { co: c.fontSize, dam: c.fontWeight, hoa: c.textTransform, kieu: c.display }; };
  return { hang: st(document.querySelector('#emp-borrow .tree-c')), ten: st(document.querySelector('#emp-borrow .tree-c .who span')),
    nhanO: st(document.querySelector('.dialog .ctl > label')) };
});
ok('hàng khoá lẻ trong cây mượn khoá: chữ thường cỡ 12,5px, xếp lưới như hàng nhóm; nhãn ô vẫn chữ hoa',
  !!chu.hang && chu.hang.hoa === 'none' && chu.hang.kieu === 'grid' && chu.ten.co === '12.5px' && Number(chu.ten.dam) < 700
  && !!chu.nhanO && chu.nhanO.hoa === 'uppercase', JSON.stringify(chu));
await page.screenshot({ path: '/tmp/mkpdev-shots/cay-muon-khoa.png' });
await page.evaluate(() => closeDialog());

/* Sau khi lưu, trang hỏi nhà cung cấp bằng từng khoá (đường /sources/check)
 * và khoá bị từ chối hiện trong một hộp riêng, không chỉ "Đã sửa nguồn".
 * Câu trả lời của máy chủ ở đây là giả (cảnh này không lưu nguồn nào). */
let hoiKiem = null;
await page.route('**/embeddings/sources/check', async r => {
  hoiKiem = r.request().postDataJSON();
  await r.fulfill({ contentType: 'application/json', body: JSON.stringify({ source_id: hoiKiem.id, keys: [
    { seq: 1, id: 'k1', label: 'a@x', key_last4: 'aaaa', state: 'ok' },
    { seq: 17, id: 'k17', label: 'n7ce', key_last4: '8343', state: 'refused', detail: 'HTTP 400: Authentication error' },
    { seq: 18, id: 'k18', label: '', key_last4: 'zzzz', state: 'error', detail: 'HTTP 500' },
  ] }) });
});
await page.evaluate(() => sourceSaved('/embeddings', 'embProviderForm', { id: 'mkp-embed:thu' }, true, 'ghi chú'));
await page.waitForTimeout(400);
const hop = await page.evaluate(() => {
  const d = [...document.querySelectorAll('.overlay')].pop();
  return d ? { tieuDe: d.querySelector('h2').textContent, phu: d.querySelector('.dialog-head p').textContent,
    hang: [...d.querySelectorAll('tbody tr')].map(r => r.innerText.replace(/\s+/g, ' ').trim()) } : null;
});
ok('lưu xong mà có khoá bị từ chối thì hộp riêng nói đúng khoá nào và nhà cung cấp trả lời gì',
  !!hoiKiem && hoiKiem.id === 'mkp-embed:thu' && !!hop && hop.tieuDe === 'Đã sửa nguồn: 2/3 khoá có vấn đề'
  && hop.hang.length === 2 && /^#17 n7ce …8343 Bị từ chối HTTP 400: Authentication error$/.test(hop.hang[0])
  && /^#18 Khoá thứ 18 …zzzz Không hỏi được HTTP 500$/.test(hop.hang[1]), JSON.stringify({ hoiKiem, hop }));
await page.screenshot({ path: '/tmp/mkpdev-shots/kiem-khoa-sau-luu.png' });
await page.evaluate(() => closeDialog());
await page.unroute('**/embeddings/sources/check');

/* KHOÁ ĐANG MƯỢN MÀ TẠM KHÔNG ĐỌC ĐƯỢC: vẫn vẽ, vẫn tick, và lưu lại không mất. Chọn
 * một khoá khác thì nó mới bị bỏ, đúng luật mỗi nguồn mượn một nhóm. */
await page.evaluate(() => {
  _embProviders = (_embProviders || []).concat({ id: 'mkp-embed:thu-mat', name: 'Nguồn mượn', dialect: 'openai', models: [{ name: 'm' }],
    priority: 0, keys: [], borrow_refs: ['openai-compatible-thu:khoa-da-tat', 'mkp-embed-nguon-da-tat'] });
});
await page.evaluate(() => embProviderForm('mkp-embed:thu-mat'));
await page.waitForTimeout(500);
const mat = await page.evaluate(() => ({ muon: readBorrowRefs('emp').sort(), dem: document.getElementById('emp-borrow-count').textContent,
  hang: [...document.querySelectorAll('#emp-borrow input[data-role=bcred]:checked')].map(i => i.closest('.tree-c').innerText.replace(/\s+/g, ' ').trim()),
  nhom: document.querySelector('#emp-borrow .tree-gone-head') ? document.querySelector('#emp-borrow .tree-gone-head').innerText.replace(/\s+/g, ' ') : '' }));
ok('khoá mượn tạm không đọc được vẫn hiện, vẫn tick và được giữ khi lưu',
  JSON.stringify(mat.muon) === JSON.stringify(['mkp-embed-nguon-da-tat', 'openai-compatible-thu:khoa-da-tat'])
  && mat.hang.length === 2 && mat.hang.every(h => /không thấy/i.test(h)) && /không thấy/i.test(mat.nhom), JSON.stringify(mat));
await page.locator('#emp-borrow').scrollIntoViewIfNeeded();
await page.screenshot({ path: '/tmp/mkpdev-shots/khoa-muon-khong-thay.png' });
await tick('emp', 'openai-compatible-thu');
ok('chọn cả một nhóm khác thì khoá không thấy được bỏ', JSON.stringify(await page.evaluate(() => readBorrowRefs('emp'))) === JSON.stringify(['openai-compatible-thu']),
  JSON.stringify(await page.evaluate(() => readBorrowRefs('emp'))));
await page.evaluate(() => closeAllDialogs());

/* CÔNG TẮC CỦA KHOÁ ĐẦU trong nguồn nhiều khoá chỉ tắt khoá ấy. Nó mang cùng mã với nguồn,
 * nên từng tắt cả model. Tạo nguồn thử, bấm công tắc thật, rồi đọc lại từ máy chủ. */
const nguonThu = await page.evaluate(async () => (await apiPost('/embeddings/providers', { name: 'uicheck hai khoá', dialect: 'openai',
  base_url: 'http://127.0.0.1:9/v1', models: [{ name: 'uicheck-khoa-dau' }], keys: [{ api_key: 'thu-a' }, { api_key: 'thu-b' }] })));
const maNguon = nguonThu.id;
const docMuc = () => page.evaluate(async id => {
  const t = ((await apiGet('/embeddings')).targets || []).find(x => x.credential_id === id);
  return t ? { bat: t.enabled, chay: t.active_members || 0, khoa: (t.members || []).map(m => m.enabled), dau: (t.members || [])[0].credential_id === id } : null;
}, maNguon);
let muc = null;
for (let i = 0; i < 40 && !muc; i++){ await page.waitForTimeout(500); muc = await docMuc(); }
await page.evaluate(() => apiTabPick('embeddings'));
await page.waitForTimeout(2500);
const gat = async viTri => {
  await page.evaluate(([id, i]) => {
    const nut = [...document.querySelectorAll('button[data-cluster-btn]')].find(b => b.dataset.clusterBtn.includes(id));
    const hang = [...document.querySelectorAll('tr.xp-sub-row')].filter(r => r.dataset.memberOf === nut.dataset.clusterBtn);
    if (hang[i].offsetParent === null) nut.click();
    hang[i].querySelector('label.toggle span').click();
  }, [maNguon, viTri]);
  await page.waitForTimeout(2500);
  return docMuc();
};
const tatDau = await gat(0), batDau = await gat(0);
ok('nguồn nhiều khoá: công tắc của khoá đầu chỉ tắt khoá ấy, bật lại thì chạy đủ',
  !!muc && muc.dau && !!tatDau && tatDau.bat && tatDau.chay === 1 && JSON.stringify(tatDau.khoa) === '[false,true]'
  && !!batDau && batDau.bat && batDau.chay === 2, JSON.stringify({ muc, tatDau, batDau }));
await page.evaluate(async id => { await apiPost('/embeddings/providers/delete', { id }); }, maNguon);

// Trả mkpdev về đường dẫn trước cảnh này.
await page.evaluate(async p => { await apiPost('/setup/cpa-config', { path: p }); }, truoc);
await browser.close();
if (loi.length) {
  console.log(`\n${loi.length} phép kiểm SAI`);
  process.exit(1);
}
console.log('\nmọi phép kiểm ô nhà cung cấp đều đạt');
