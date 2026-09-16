// Soi giao diện quản trị và cổng người dùng trên bản sao dữ liệu.
import { chromium } from '/opt/sshdeck/source/node_modules/playwright/index.mjs';

const ADMIN = 'http://127.0.0.1:18317/plugins/manager-key-pro/';
const PORTAL = 'http://127.0.0.1:18788/';
const OUT = '/tmp/mkpdev-shots';

const loi = [];
const ok = (dieu, that, ghi = '') => {
  console.log(`${that ? 'OK  ' : 'SAI '} ${dieu}${ghi ? '  ' + ghi : ''}`);
  if (!that) loi.push(dieu);
};

const b = await chromium.launch();
const page = await b.newPage({ viewport: { width: 1600, height: 1100 } });
const conLoi = [];
page.on('console', m => { if (m.type() === 'error') conLoi.push(m.text()); });
page.on('pageerror', e => conLoi.push('pageerror: ' + e.message));

// mkpdev không tự kiểm khoá quản trị (trên bản thật máy chủ CPA làm việc đó),
// nên trang chỉ cần thấy một khoá khác rỗng trong lưu trữ là vào thẳng.
await page.goto(ADMIN);
await page.evaluate(() => sessionStorage.setItem('mkp_key', 'mkpdev'));
await page.goto(ADMIN, { waitUntil: 'networkidle' });
await page.waitForTimeout(3000);

// ---------------------------------------------- trang log quản trị
await page.evaluate(() => navigate('logs'));
await page.waitForTimeout(3000);
await page.screenshot({ path: `${OUT}/01-log-quan-tri.png`, fullPage: false });

const cotLog = await page.$$eval('table th', ths => ths.map(t => t.innerText.trim()));
console.log('cột bảng log:', JSON.stringify(cotLog));

const oTong = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')];
  const i = ths.findIndex(t => /tổng token/i.test(t.innerText));
  if (i < 0) return null;
  const rows = [...document.querySelectorAll('table tbody tr')];
  // Lấy hàng CÓ đệm: chỉ hàng ấy mới bày ra được cả ba khoản.
  const tr = rows.find(r => /đệm|đọc|ghi/.test(r.children[i]?.innerText || '')) || rows[0];
  if (!tr) return null;
  const td = tr.children[i];
  return td ? { text: td.innerText, soDong: td.innerText.split('\n').filter(Boolean).length } : null;
});
ok('cột Tổng Token có mặt', oTong !== null);
if (oTong) {
  console.log('    nội dung:', JSON.stringify(oTong.text));
  ok('cột Tổng Token bố cục hai hàng', oTong.soDong >= 2, `(${oTong.soDong} hàng)`);
  const duoi = oTong.text.split('\n')[1] || '';
  ok('hàng dưới có vào và ra', /\bv\b/.test(duoi) && /\br\b/.test(duoi), JSON.stringify(duoi));
  ok('hàng dưới có phần đệm khi lượt có đệm', /đệm|đọc|ghi/.test(duoi));
}

const oVao = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')];
  const i = ths.findIndex(t => /^vào$/i.test(t.innerText.trim()));
  if (i < 0) return null;
  const tr = [...document.querySelectorAll('table tbody tr')].find(r => /đệm/.test(r.children[i]?.innerText || ''));
  return tr ? tr.children[i].innerText : (document.querySelector('table tbody tr')?.children[i]?.innerText ?? null);
});
console.log('    cột Vào:', JSON.stringify(oVao));
ok('cột Vào nói rõ phần đệm', oVao !== null && /đệm/.test(oVao));

// ---------------------------------------------- modal chi tiết log
await page.evaluate(() => document.querySelector('table tbody tr')?.click());
await page.waitForTimeout(2500);
await page.screenshot({ path: `${OUT}/02-modal-chi-tiet.png` });
const modal = await page.evaluate(() => document.body.innerText);
ok('modal có bảng ba nguồn so chéo', /Ba nguồn so chéo/i.test(modal));
ok('modal nói rõ không chia được ra đệm', /KHÔNG chia được ra đệm/i.test(modal));
await page.keyboard.press('Escape');
await page.waitForTimeout(800);

// ---------------------------------------------- bảng giá
await page.evaluate(() => navigate('pricing'));
await page.waitForTimeout(3000);
await page.screenshot({ path: `${OUT}/03-bang-gia.png` });
const gia = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')];
  const i = ths.findIndex(t => /hold/i.test(t.innerText));
  if (i < 0) return null;
  const rows = [...document.querySelectorAll('table tbody tr')].slice(0, 4);
  return { tieuDe: ths[i].innerText.trim(), o: rows.map(r => r.children[i]?.innerText ?? '') };
});
ok('bảng giá có cột hệ số hold', gia !== null);
if (gia) {
  console.log('    tiêu đề:', JSON.stringify(gia.tieuDe), 'ô:', JSON.stringify(gia.o));
  ok('cột hold hiện hệ số hiệu lực hai phần', gia.o.some(v => v.split('\n').filter(Boolean).length >= 2));
}
const badge = await page.evaluate(() => {
  const t = document.body.innerText;
  return { benThuBa: /bên thứ ba/i.test(t), nguon: (t.match(/models\.dev|litellm|openrouter/g) || []).slice(0, 3) };
});
ok('bảng giá hiện nguồn giá công khai', badge.nguon.length > 0, JSON.stringify(badge.nguon));
console.log('    có nhãn bên thứ ba:', badge.benThuBa);

// ---------------------------------------------- tab Credential, cột hạn mức
await page.evaluate(() => { priceTab = 'cred'; return navigate('pricing'); });
await page.waitForTimeout(3000);
await page.screenshot({ path: `${OUT}/08-credential-han-muc.png` });

const cred = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')].map(t => t.innerText.trim());
  const i = ths.findIndex(t => /hạn mức nhà cung cấp/i.test(t));
  if (i < 0) return { cot: null, ths };
  const rows = [...document.querySelectorAll('table tbody tr')].slice(0, 30);
  return {
    cot: ths[i],
    o: rows.map(r => (r.children[i] ? r.children[i].innerText.trim() : '')).filter(Boolean),
    coNutDo: /Dò hạn mức/i.test(document.body.innerText),
  };
});
ok('tab Credential có cột hạn mức nhà cung cấp', cred.cot !== null,
   cred.cot === null ? JSON.stringify(cred.ths) : '');

if (cred.cot !== null) {
  // BA TRẠNG THÁI PHẢI PHÂN BIỆT ĐƯỢC. Gộp chúng thành một dấu gạch ngang là
  // làm người vận hành đặt một cái trần không bao giờ chặn mà không biết.
  const mau = cred.o.join(' | ');
  console.log('    mẫu ô:', JSON.stringify(cred.o.slice(0, 3)));
  ok('ô hạn mức không bao giờ chỉ là dấu gạch ngang',
     !cred.o.some(v => v === '-' || v === ''), JSON.stringify(cred.o.filter(v => v === '-')));
  ok('phân biệt được "chưa dò" với "không có đường dò"',
     /Chưa dò lần nào/.test(mau) || /không có đường dò/.test(mau));
  ok('có nút Dò hạn mức cho credential dò được', cred.coNutDo);
}

// ---------------------------------------------- trang hệ thống
await page.evaluate(() => navigate('system'));
await page.waitForTimeout(2000);
await page.evaluate(() => sysTabPick('settings'));
await page.waitForTimeout(2500);
const heSo = await page.$('#st-holdscale');
ok('trang Hệ thống có ô hệ số hold chung', heSo !== null,
   heSo ? 'giá trị ' + JSON.stringify(await heSo.inputValue()) : '');
await page.screenshot({ path: `${OUT}/04-he-thong.png` });

// ---------------------------------------------- cổng người dùng
const p2 = await b.newPage({ viewport: { width: 1400, height: 1000 } });
const conLoi2 = [];
p2.on('console', m => { if (m.type() === 'error') conLoi2.push(m.text()); });
p2.on('pageerror', e => conLoi2.push('pageerror: ' + e.message));
await p2.goto(PORTAL, { waitUntil: 'networkidle' });
await p2.waitForTimeout(2000);
await p2.screenshot({ path: `${OUT}/05-cong-nguoi-dung.png` });
ok('cổng người dùng vẽ được', (await p2.title()).length > 0, JSON.stringify(await p2.title()));

// ---------------------------------------------- hẹp màn hình
await page.setViewportSize({ width: 430, height: 900 });
for (const trang of ['logs', 'dashboard', 'keys', 'pricing']) {
  await page.evaluate(t => navigate(t), trang);
  await page.waitForTimeout(2500);
  const tran = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  ok(`màn hẹp 430px: trang ${trang} không tràn ngang`, tran <= 2, `(tràn ${tran}px)`);
}
await page.screenshot({ path: `${OUT}/06-hep-quan-tri.png` });
await p2.setViewportSize({ width: 430, height: 900 });
await p2.reload({ waitUntil: 'networkidle' });
await p2.waitForTimeout(2000);
const tranP = await p2.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
ok('màn hẹp 430px: cổng người dùng không tràn ngang', tranP <= 2, `(tràn ${tranP}px)`);
await p2.screenshot({ path: `${OUT}/07-hep-cong-nguoi-dung.png` });

// Cổng người dùng chưa đăng nhập trả 401 cho lời gọi phiên: đó là hành vi
// ĐÚNG, không phải lỗi, nên bỏ nó ra khỏi phép đếm.
const con2Thuc = conLoi2.filter(t => !/401|Unauthorized/i.test(t));
console.log('\nlỗi console quản trị:', conLoi.length, conLoi.slice(0, 5));
console.log('lỗi console cổng người dùng (bỏ 401 chưa đăng nhập):', con2Thuc.length, con2Thuc.slice(0, 5));
ok('không có lỗi console', conLoi.length === 0 && con2Thuc.length === 0);

await b.close();
console.log(loi.length ? `\nĐỎ: ${loi.length} phép kiểm sai: ${loi.join('; ')}` : '\nXANH: mọi phép kiểm giao diện đều đạt');
process.exit(loi.length ? 1 : 0);
