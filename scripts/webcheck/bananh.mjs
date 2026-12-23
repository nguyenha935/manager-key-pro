// Soi bản tiếng Anh bằng trình duyệt thật: chữ Anh dài ngắn khác chữ Việt nên bố cục phải đo
// riêng, và đổi ngôn ngữ phải ở nguyên chỗ sau khi tải lại.
import { createRequire } from 'node:module';
const { chromium } = createRequire(process.env.PLAYWRIGHT_ROOT + '/')('playwright');
const GOC = 'http://127.0.0.1:18317/plugins/manager-key-pro/', PORTAL = 'http://127.0.0.1:18788/';
const sai = [];
const ok = (dieu, that, ghi = '') => { console.log((that ? '  ok   ' : '  SAI  ') + dieu + (that ? '' : ' ' + ghi)); if (!that) sai.push(dieu); };
const b = await chromium.launch(process.env.PW_CHANNEL ? { channel: process.env.PW_CHANNEL } : {});
const loi = [];
const moTrang = async (rong, cao = 900) => {
  const p = await (await b.newContext({ viewport: { width: rong, height: cao }, locale: 'en-US' })).newPage();
  p.on('pageerror', e => loi.push(e.message));
  return p;
};
// Tràn ngang cả trang, và hai phần của thanh điều hướng có đè lên nhau không.
const doBoCuc = p => p.evaluate(() => {
  const o = s => document.querySelector(s)?.getBoundingClientRect();
  const tab = [...document.querySelectorAll('.nav-tab')].pop()?.getBoundingClientRect(), dai = o('.nav-tabs'), phai = o('.nav-phai') || o('.nav-health');
  return { tran: document.documentElement.scrollWidth - innerWidth,
    de: innerWidth > 900 && tab && phai ? Math.round(Math.min(tab.right, dai.right) - phai.left) : 0,
    khuat: innerWidth >= 1280 && tab ? Math.round(tab.right - dai.right) : 0 };
});
for (const rong of [1280, 1440, 390]) {
  const p = await moTrang(rong);
  await p.goto(GOC + 'index.html');
  await p.evaluate(() => { sessionStorage.setItem('mkp_key', 'mkpdev'); localStorage.setItem('mkp.ngu', 'en'); });
  await p.goto(GOC + 'index.html', { waitUntil: 'networkidle' });
  const xau = [];
  for (const trang of ['dashboard', 'keys', 'users', 'packages', 'pricing', 'apis', 'logs', 'system']) {
    await p.evaluate(t => navigate(t), trang);
    await p.waitForTimeout(700);
    // Số lớn như hệ chạy lâu ngày: bản sao dữ liệu nhỏ không lộ chỗ tràn.
    if (trang === 'dashboard') await p.evaluate(() => {
      document.querySelector('.hero-title').firstChild.data = '112,338,189,631 tokens served';
      document.querySelector('.hero-figure').textContent = '$112,345.6789';
    });
    const d = await doBoCuc(p);
    if (d.tran > 1 || d.de > 0 || d.khuat > 1) xau.push(trang + ' ' + JSON.stringify(d));
  }
  ok(`trang quản trị tiếng Anh ở ${rong}px không tràn, không đè`, !xau.length, xau.join('; '));
  if (rong === 1280) {
    ok('trang tiếng Anh tự nhận là tiếng Anh', await p.evaluate(() => document.documentElement.lang === 'en' && Shared.NGU === 'en'));
    await p.click('.nut-ngu');
    await p.waitForURL('**/vi.html');
    await p.waitForSelector('.nav-tab');
    ok('nút VI mở bản tiếng Việt', (await p.textContent('.nav-tabs')).includes('Tổng quan'));
    await p.goto(GOC + 'index.html', { waitUntil: 'networkidle' });
    ok('lựa chọn được nhớ khi mở lại địa chỉ gốc', p.url().endsWith('/vi.html'), p.url());
  }
  await p.context().close();
}
for (const rong of [1280, 390]) {
  const p = await moTrang(rong);
  await p.context().addCookies([{ name: 'mkp_ngu', value: 'en', url: PORTAL }]);
  await p.goto(PORTAL + '#auth', { waitUntil: 'networkidle' });
  if (process.env.MKP_UI_USER) {
    await p.fill('#login-user', process.env.MKP_UI_USER);
    await p.fill('#login-pass', process.env.MKP_UI_PASS);
    await p.keyboard.press('Enter');
    await p.waitForTimeout(2000);
  }
  const xau = [];
  for (const h of ['home', 'check', 'shop', 'wallet', 'ref', 'account']) {
    await p.evaluate(x => { location.hash = x; }, h);
    await p.waitForTimeout(800);
    const d = await doBoCuc(p);
    if (d.tran > 1 || d.de > 0) xau.push(h + ' ' + JSON.stringify(d));
  }
  ok(`trang người dùng tiếng Anh ở ${rong}px không tràn, không đè`, !xau.length, xau.join('; '));
  if (rong === 1280) {
    await p.click('.nut-ngu');
    await p.waitForFunction(() => document.documentElement.lang === 'vi');
    ok('nút VI đổi trang người dùng sang tiếng Việt', true);
  }
  await p.context().close();
}
ok('không lỗi trang', !loi.length, JSON.stringify([...new Set(loi)].slice(0, 4)));
await b.close();
console.log(sai.length ? `\nĐỎ: ${sai.length} phép kiểm sai` : '\nXANH: bản tiếng Anh đạt');
process.exit(sai.length ? 1 : 0);
