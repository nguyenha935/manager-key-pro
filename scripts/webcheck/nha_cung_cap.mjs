// Ô "Nhà cung cấp" và cây mượn khoá của bốn form nguồn API bổ sung.
//
// Chạy sau uicheck.mjs (scripts/uicheck), trên mkpdev đang chạy. Cảnh này trỏ
// mkpdev vào tệp config mẫu của RIÊNG nó: nhóm gemini để trống base-url (như
// nhóm "AI Studio" của bản thật, đo 2026-12-07) và một nhóm
// openai-compatibility trỏ 127.0.0.1:9. Khoá đều là chữ giả. Không lưu nguồn
// nào: chỉ mở form, chọn, đọc lại DOM.
//
// Hỏi đúng những điều đã hỏng trên bản dedc094:
//  - chọn một nhà có sẵn thì Base URL và giao thức được điền (trước: không gì);
//  - cây mượn khoá chỉ cho một nhóm, và nhóm hiện địa chỉ thật của nó;
//  - để trống Base URL mà mượn khoá thì trang nói địa chỉ sẽ gọi;
//  - tab Rerank không mời mượn khoá Gemini chính chủ.
import { chromium } from '/opt/sshdeck/source/node_modules/playwright/index.mjs';
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';

const ADMIN = 'http://127.0.0.1:18317/plugins/manager-key-pro/';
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
  diaChi: (g.querySelector('.tree-p small') || {}).textContent || '',
})), pfx);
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
ok('tab Rerank không mời mượn khoá Gemini chính chủ, vẫn có nhóm OpenAI-compatible',
  !rrNhom.some(g => g.ten === 'gemini') && rrNhom.some(g => g.ten === 'openai-compatible-thu'), JSON.stringify(rrNhom));
await page.selectOption('#rrp-prov', 'cohere');
let f = await docForm('rrp');
ok('Rerank chọn Cohere thì Base URL và giao thức được điền', f.base === 'https://api.cohere.com' && f.dialect === 'cohere', JSON.stringify(f));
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
await page.selectOption('#so-prov', 'scaledown');
f = await docForm('so');
ok('Decision chọn ScaleDown thì Base URL là địa chỉ ScaleDown và gợi ý theo khoá tắt', f.base === 'https://api.scaledown.ai' && f.goiY === '', JSON.stringify(f));
// Cloudflare: chỉ hỏi Account ID (như 9router, LiteLLM, new-api, one-api),
// Base URL tự dựng và khoá không cho sửa tay.
const ACCT = '0123456789abcdef0123456789abcdef';
const docTk = pfx => page.evaluate(p => ({
  hang: (document.getElementById(p + '-acctrow') || {}).style?.display !== 'none',
  base: document.getElementById(p + '-base').value,
  khoa: document.getElementById(p + '-base').readOnly,
  loi: (document.getElementById(p + '-acctmsg') || {}).textContent || '',
}), pfx);
await page.selectOption('#so-prov', 'cloudflare');
let tk = await docTk('so');
ok('Decision chọn Cloudflare thì hiện ô Account ID, Base URL khoá và còn trống', tk.hang && tk.khoa && tk.base === '' && /Account ID/.test(tk.loi), JSON.stringify(tk));
await page.fill('#so-acct', 'abc');
tk = await docTk('so');
ok('Account ID sai thì báo, không dựng địa chỉ', tk.base === '' && /32 ký tự/.test(tk.loi), JSON.stringify(tk));
await page.fill('#so-acct', ACCT);
tk = await docTk('so');
ok('Account ID đúng thì địa chỉ Decision là .../accounts/<id>/ai',
  tk.base === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT + '/ai', JSON.stringify(tk));
await page.selectOption('#so-prov', 'typesafe');
tk = await docTk('so');
ok('đổi sang nhà khác thì ô Account ID ẩn, Base URL mở lại', !tk.hang && !tk.khoa && tk.base === 'https://api.typesafe.ai', JSON.stringify(tk));
await page.evaluate(() => closeDialog());

// Embeddings: chọn Gemini thì giao thức gemini; mượn Gemini để trống địa chỉ cũng vậy.
await moForm('embeddings', 'embProviderForm');
await page.selectOption('#emp-prov', 'voyage');
f = await docForm('emp');
ok('Embeddings chọn Voyage thì địa chỉ Voyage, giao thức OpenAI', f.base === 'https://api.voyageai.com/v1' && f.dialect === 'openai', JSON.stringify(f));
await page.selectOption('#emp-prov', 'cloudflare');
await page.fill('#emp-acct', ACCT);
f = await docForm('emp');
ok('Embeddings chọn Cloudflare thì gốc .../ai/v1, giao thức OpenAI',
  f.base === 'https://api.cloudflare.com/client/v4/accounts/' + ACCT + '/ai/v1' && f.dialect === 'openai', JSON.stringify(f));
await page.selectOption('#emp-prov', '');
await tick('emp', 'gemini');
f = await docForm('emp');
ok('Embeddings mượn Gemini, để trống Base URL thì giao thức chuyển sang gemini', f.base === '' && f.dialect === 'gemini', JSON.stringify(f));
await page.evaluate(() => closeDialog());

// Live: chỉ Gemini là nhà có sẵn.
await moForm('live', 'liveProviderForm');
const lv = await page.evaluate(() => [...document.querySelectorAll('#lvp-prov option')].map(o => o.value));
ok('Live chỉ có Gemini và "Khác"', JSON.stringify(lv) === '["","gemini"]', JSON.stringify(lv));
await page.evaluate(() => closeDialog());
await page.screenshot({ path: '/tmp/mkpdev-shots/nha-cung-cap.png' });

// Trả mkpdev về đường dẫn trước cảnh này.
await page.evaluate(async p => { await apiPost('/setup/cpa-config', { path: p }); }, truoc);
await browser.close();
if (loi.length) {
  console.log(`\n${loi.length} phép kiểm SAI`);
  process.exit(1);
}
console.log('\nmọi phép kiểm ô nhà cung cấp đều đạt');
