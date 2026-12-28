// Soi các bản dịch bằng trình duyệt thật: chữ mỗi tiếng dài ngắn khác nhau nên bố cục phải đo
// riêng từng tiếng; trang quản trị phải theo ngôn ngữ đang chọn trong CPA, trang người dùng
// theo lựa chọn hay theo máy của khách.
import { createRequire } from 'node:module';
const { chromium } = createRequire(process.env.PLAYWRIGHT_ROOT + '/')('playwright');
const GOC = 'http://127.0.0.1:18317/plugins/manager-key-pro/', PORTAL = 'http://127.0.0.1:18788/';
const NGU = { en: ['index.html', 'Overview', 'en-US'], 'zh-CN': ['zh-CN.html', '概览', 'zh-CN'], 'zh-TW': ['zh-TW.html', '總覽', 'zh-HK'] };
// Tên Telegram mà mkpdev đặt cho tài khoản thử: chữ của khách, không phải câu của trang.
const KHACH_THU = ['Người Thử'];
const sai = [];
const ok = (dieu, that, ghi = '') => { console.log((that ? '  ok   ' : '  SAI  ') + dieu + (that ? '' : ' ' + ghi)); if (!that) sai.push(dieu); };
const b = await chromium.launch(process.env.PW_CHANNEL ? { channel: process.env.PW_CHANNEL } : {});
const loi = [];
const moCua = async (rong, locale) => {
  const c = await b.newContext({ viewport: { width: rong, height: 900 }, locale });
  await c.addInitScript(() => { try { sessionStorage.setItem('mkp_key', 'mkpdev'); } catch (e) {} });
  return c;
};
const moTrang = async c => { const p = await c.newPage(); p.on('pageerror', e => loi.push(e.message)); return p; };
const chonOCPA = (p, ngu) => p.evaluate(n => localStorage.setItem('cli-proxy-language', JSON.stringify({ state: { language: n }, version: 0 })), ngu);
// Tràn ngang cả trang, hai phần của thanh điều hướng đè nhau, và chữ tiếng Việt của mã nguồn còn
// sót. Dữ liệu người dùng gõ có thể là tiếng Việt nên chỉ soi nhãn: tiêu đề, đầu bảng, nút, ô nhập.
const soi = (p, tuDo) => p.evaluate(tuDo => {
  const o = s => document.querySelector(s)?.getBoundingClientRect();
  const tab = [...document.querySelectorAll('.nav-tab')].pop()?.getBoundingClientRect(), dai = o('.nav-tabs'), phai = o('.nav-phai') || o('.nav-health');
  const nhan = [...document.querySelectorAll('h1,h2,th,label,button,.nav-tab,.sub,.help,[placeholder]')].filter(e => !e.closest('select.ngu,.keycard,.shopcard'))
    .map(e => (e.textContent || '') + ' ' + (e.placeholder || '')).filter(t => /[ăâđêôơưạảấầẩẫậắằẳẵặẹẻẽếềểễệỉịọỏốồổỗộớờởỡợụủứừửữựỳỵỷỹ]/i.test(t) && !tuDo.some(x => t.includes(x)));
  const d = { tran: document.documentElement.scrollWidth - innerWidth,
    de: innerWidth > 900 && tab && phai ? Math.round(Math.min(tab.right, dai.right) - phai.left) : 0,
    khuat: innerWidth >= 1280 && tab ? Math.round(tab.right - dai.right) : 0, viet: nhan.slice(0, 3) };
  return d.tran > 1 || d.de > 0 || d.khuat > 1 || d.viet.length ? d : null;
}, tuDo);

async function quanTri(ngu, rong) {
  const [tep, tongQuan, locale] = NGU[ngu], c = await moCua(rong, locale), p = await moTrang(c), xau = [];
  await p.goto(GOC + 'index.html', { waitUntil: 'networkidle' });
  ok(`${ngu} ${rong}px: CPA chưa chọn tiếng thì trang quản trị theo trình duyệt`, p.url().endsWith('/' + tep), p.url());
  for (const trang of ['dashboard', 'keys', 'users', 'packages', 'pricing', 'combo', 'apis', 'logs', 'system']) {
    await p.evaluate(t => { priceTab = t === 'combo' ? t : 'gia'; return navigate(t === 'combo' ? 'pricing' : t); }, trang);
    await p.waitForTimeout(700);
    // Số lớn như hệ chạy lâu ngày: bản sao dữ liệu nhỏ không lộ chỗ tràn.
    if (trang === 'dashboard') await p.evaluate(() => {
      document.querySelector('.hero-title').firstChild.data = '112,338,189,631 ' + document.querySelector('.hero-title').firstChild.data.replace(/^[\d.,\s]+/, '');
      document.querySelector('.hero-figure').textContent = '$112,345.6789';
    });
    const d = await soi(p, []);
    if (d) xau.push(trang + ' ' + JSON.stringify(d));
  }
  ok(`${ngu} ${rong}px: trang quản trị không tràn, không đè, không sót tiếng Việt`, !xau.length, xau.join('; '));
  if (rong === 1280) {
    ok(`${ngu}: trang tự nhận đúng thứ tiếng`, await p.evaluate(n => document.documentElement.lang === n && Shared.NGU === n, ngu) && (await p.textContent('.nav-tabs')).includes(tongQuan));
    // Đổi trong CPA ở một cửa sổ khác cùng địa chỉ: trang đang mở đổi theo, không đợi tải lại.
    const panel = await moTrang(c);
    await panel.goto(GOC + 'brand');
    await chonOCPA(panel, 'vi');
    await p.waitForURL('**/vi.html', { timeout: 5000 }).catch(() => {});
    ok(`${ngu}: đổi ngôn ngữ trong CPA thì trang quản trị đổi theo ngay`, p.url().endsWith('/vi.html'), p.url());
    await chonOCPA(panel, 'ru');
    await p.waitForURL('**/index.html', { timeout: 5000 }).catch(() => {});
    ok(`${ngu}: CPA chọn tiếng MKP không có thì dùng tiếng Anh`, p.url().endsWith('/index.html'), p.url());
  }
  await c.close();
}

async function khach(ngu, rong) {
  const c = await moCua(rong, NGU[ngu][2]), p = await moTrang(c), xau = [];
  await c.addCookies([{ name: 'mkp_ngu', value: ngu, url: PORTAL }]);
  await p.goto(PORTAL + '#auth', { waitUntil: 'networkidle' });
  if (process.env.MKP_UI_USER) {
    await p.fill('#login-user', process.env.MKP_UI_USER);
    await p.fill('#login-pass', process.env.MKP_UI_PASS);
    await p.keyboard.press('Enter');
    await p.waitForTimeout(2000);
  }
  for (const h of ['home', 'check', 'shop', 'wallet', 'ref', 'account']) {
    await p.evaluate(x => { location.hash = x; }, h);
    await p.waitForTimeout(800);
    const d = await soi(p, KHACH_THU);
    if (d) xau.push(h + ' ' + JSON.stringify(d));
  }
  ok(`${ngu} ${rong}px: trang người dùng không tràn, không đè, không sót tiếng Việt`, !xau.length, xau.join('; '));
  if (rong === 1280) {
    await p.selectOption('select.ngu', 'vi');
    await p.waitForFunction(() => document.documentElement.lang === 'vi');
    ok(`${ngu}: ô chọn đổi trang người dùng sang tiếng Việt và được nhớ`, (await c.cookies(PORTAL)).some(k => k.name === 'mkp_ngu' && k.value === 'vi'));
  }
  await c.close();
}

async function theoMay() {
  const lang = async locale => {
    const c = await moCua(1280, locale), p = await moTrang(c);
    await p.goto(PORTAL, { waitUntil: 'domcontentloaded' });
    const l = await p.evaluate(() => document.documentElement.lang);
    await c.close();
    return l;
  };
  const c = await moCua(1280, 'vi-VN'), p = await moTrang(c);
  await p.goto(GOC + 'vi.html', { waitUntil: 'networkidle' });
  const dat = v => p.evaluate(x => apiPost('/settings', { portal_language_auto: x, ui_language: 'vi' }), v);
  await dat('true');
  const bat = [await lang('en-US'), await lang('zh-CN'), await lang('zh-HK'), await lang('fr-FR')].join(' ');
  ok('bật theo máy của khách: Anh, Trung giản thể, phồn thể, còn tiếng khác theo mặc định', bat === 'en zh-CN zh-TW vi', bat);
  await dat('false');
  const tat = [await lang('en-US'), await lang('zh-CN')].join(' ');
  ok('tắt thì mọi khách chưa chọn thấy ngôn ngữ mặc định', tat === 'vi vi', tat);
  await c.close();
}

// Hai làn, không hơn: máy chủ chỉ cho vài màn hình đọc cùng lúc, mở cả loạt cửa sổ trên bản
// sao dữ liệu lớn là tự làm nghẽn rồi báo lỗi oan.
await Promise.all([
  (async () => { for (const ngu of Object.keys(NGU)) for (const r of [1280, 1440, 390]) await quanTri(ngu, r); })(),
  (async () => { for (const ngu of Object.keys(NGU)) for (const r of [1280, 390]) await khach(ngu, r); })(),
]);
await theoMay();
ok('không lỗi trang', !loi.length, JSON.stringify([...new Set(loi)].slice(0, 4)));
await b.close();
console.log(sai.length ? `\nĐỎ: ${sai.length} phép kiểm sai` : '\nXANH: mọi bản dịch đạt');
process.exit(sai.length ? 1 : 0);
