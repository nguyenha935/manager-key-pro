// Soi giao diện quản trị và cổng người dùng trên bản sao dữ liệu.
import { writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join as pathJoin, resolve } from 'node:path';

const { chromium } = createRequire(resolve(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright');

// Tệp trang bản tiếng Việt: mọi câu các phép kiểm dưới đây tìm đều viết bằng tiếng Việt.
const ADMIN = 'http://127.0.0.1:18317/plugins/manager-key-pro/vi.html';
const PORTAL = 'http://127.0.0.1:18788/';
const OUT = '/tmp/mkpdev-shots';

const loi = [];

/* doNav đo thanh điều hướng của cổng người dùng: hàng tab có cuộn DỌC được
 * không, tab nào nằm ngoài màn hình, và các khối có đè lên nhau không. */
const doNav = pg => pg.evaluate(() => {
  const r = e => e ? e.getBoundingClientRect() : null;
  const t = document.querySelector('.nav-tabs'), on = document.querySelector('.nav-tab.on');
  const thoat = [...document.querySelectorAll('.nav-health button')].find(b => /Thoát/.test(b.innerText));
  const rb = r(document.querySelector('.nav .brand')), rt = r(t), rh = r(document.querySelector('.nav-health'));
  const nhin = e => { const x = r(e); return !!x && x.width > 0 && x.left >= -1 && x.right <= innerWidth + 1; };
  return {
    vw: innerWidth,
    tabs: [...document.querySelectorAll('.nav-tab')].map(e => e.innerText.trim()),
    ngoaiManHinh: [...document.querySelectorAll('.nav-tab')].filter(e => !nhin(e)).map(e => e.innerText.trim()),
    cuonDoc: t ? t.scrollHeight - t.clientHeight : -1,
    tabDangChonThayDuoc: nhin(on),
    coThoat: !!thoat && thoat.offsetParent !== null && nhin(thoat),
    // Desktop một hàng: logo, tab, người dùng không được chồng nhau.
    chong: rb && rt && rh && rt.top < rb.bottom && rb.top < rt.bottom
      ? Math.max(0, rb.right - rt.left, rt.right - rh.left) : 0,
    tranTrang: document.documentElement.scrollWidth - document.documentElement.clientWidth,
  };
});
/* điềnModel điền bảng model kiểu CPA của một form như người dùng: gõ vào các
 * hàng đang có, thiếu hàng thì bấm "Thêm model". list là các cặp [tên, bí danh]. */
const điềnModel = async (pg, id, list) => {
  for (let i = 0; i < list.length; i++) {
    if (i >= await pg.locator(`#${id} .mrow:not(.mrow-head)`).count()) await pg.locator(`#${id} + div button`).click();
    const hàng = pg.locator(`#${id} .mrow:not(.mrow-head)`).nth(i);
    await hàng.locator('[data-f=name]').fill(list[i][0]);
    await hàng.locator('[data-f=alias]').fill(list[i][1] || '');
  }
};
const ok = (dieu, that, ghi = '') => {
  console.log(`${that ? 'OK  ' : 'SAI '} ${dieu}${ghi ? '  ' + ghi : ''}`);
  if (!that) loi.push(dieu);
};

/* hàngÔ đọc mọi hàng ô thống kê đang hiện và trả số ô, số cột, số dòng thật.
 * Số cột đọc từ getComputedStyle nên nó là số cột SAU khi mọi luật CSS đã
 * chồng nhau, kể cả luật màn hẹp - đúng thứ cần hỏi. */
const hàngÔ = async (pg) => pg.evaluate(() =>
  [...document.querySelectorAll('.kpi-row')].filter(r => r.offsetParent).map(r => ({
    ô: r.children.length,
    cột: getComputedStyle(r).gridTemplateColumns.split(' ').filter(Boolean).length,
    dòng: new Set([...r.children].map(c => c.offsetTop)).size,
  })));

/* soCot dựng một thẻ mang lớp rồi đọc số cột SAU khi mọi luật CSS đã chồng
 * nhau. Đây là cách duy nhất hỏi được luật của một hàng đang nằm trong modal,
 * và là cách bắt được inline style đè luật màn hẹp - media query không cộng
 * độ ưu tiên, nên .kpi-row.three ngoài media thắng .kpi-row trong media. */
const soCot = (pg, lop) => pg.evaluate(l => {
  const d = document.createElement('div');
  d.className = l;
  document.body.appendChild(d);
  const n = getComputedStyle(d).gridTemplateColumns.split(' ').filter(Boolean).length;
  d.remove();
  return n;
}, lop);

const đoCột = async (pg, rộng, muốn) => {
  for (const lop of Object.keys(muốn)) {
    const n = await soCot(pg, lop);
    ok(`${rộng}px: .${lop.split(' ').join('.')} có ${muốn[lop]} cột`,
       n === muốn[lop], `(đo ${n})`);
  }
};

/* chuRac tìm chữ rác của JavaScript trên chữ ĐÃ VẼ: NaN, undefined,
 * [object Object], Infinity. Mỗi cái là dấu của một phép tính hỏng lặng lẽ:
 * cú pháp vẫn hợp lệ, gate tĩnh vẫn xanh, chỉ người đọc thấy. */
const chuRac = async (pg) => pg.evaluate(() => {
  const rac = ['NaN', 'undefined', '[object Object]', 'Infinity'];
  const thay = [];
  const duyet = (el) => {
    for (const n of el.childNodes) {
      if (n.nodeType === 3) {
        const t = n.textContent.trim();
        for (const r of rac) {
          if (t === r || t.startsWith(r + ' ') || t.endsWith(' ' + r) || t.includes(' ' + r + ' ')) {
            thay.push({rac: r, o: (n.parentElement && n.parentElement.className) || '?', chu: t.slice(0, 60)});
            break;
          }
        }
      } else if (n.nodeType === 1 && n.offsetParent !== null) duyet(n);
    }
  };
  duyet(document.body);
  return thay;
});

/* thủPhạmTràn trả các phần tử GỐC của phần tràn ngang: phần tử vượt mép phải
 * mà cha của nó không vượt, và không nằm trong khung tự cuộn hay tự cắt (khung
 * ấy nuốt phần tràn, trang không tràn). Phép kiểm tràn chỉ nói "tràn 13px";
 * thiếu dòng này thì phải tự đi dò xem là phần tử nào. */
const thủPhạmTràn = (pg) => pg.evaluate(() => {
  const w = document.documentElement.clientWidth;
  const trongKhungCuộn = el => {
    for (let a = el.parentElement; a && a !== document.body; a = a.parentElement) {
      if (/(auto|scroll|hidden|clip)/.test(getComputedStyle(a).overflowX)) return true;
    }
    return false;
  };
  const tên = el => el.tagName.toLowerCase() + (el.id ? '#' + el.id : '')
    + (typeof el.className === 'string' && el.className.trim() ? '.' + el.className.trim().split(/\s+/).join('.') : '');
  const ra = [];
  for (const el of document.querySelectorAll('body *')) {
    const r = el.getBoundingClientRect();
    if (!r.width || r.right <= w + 1 || trongKhungCuộn(el)) continue;
    const cha = el.parentElement && el.parentElement.getBoundingClientRect();
    if (cha && cha.right > w + 1) continue;
    ra.push(tên(el) + ' phải=' + Math.round(r.right) + ' rộng=' + Math.round(r.width)
      + ' chữ=' + JSON.stringify((el.innerText || '').trim().slice(0, 40)));
  }
  return ra.slice(0, 8);
});

/* ghiChuDinh đo mọi .note đang hiện: khoảng cách tới khối hiện ngay trên và
 * ngay dưới nó trong cùng cha. Dưới 6px là dính liền, như ghi chú dưới bảng giá
 * người vận hành chụp 2026-10-04. Trả kèm số ghi chú đã đo để phép kiểm không xanh rỗng. */
const ghiChuDinh = (pg) => pg.evaluate(() => {
  const hien = e => e && e.offsetParent !== null && e.getBoundingClientRect().height > 0;
  const ke = (e, buoc) => { let x = e[buoc]; while (x && !hien(x)) x = x[buoc]; return x; };
  const notes = [...document.querySelectorAll('.note')].filter(hien);
  const dinh = [];
  for (const n of notes) {
    const r = n.getBoundingClientRect(), p = ke(n, 'previousElementSibling'), s = ke(n, 'nextElementSibling');
    const tren = p && p.getBoundingClientRect().bottom <= r.top + 1 ? r.top - p.getBoundingClientRect().bottom : null;
    const duoi = s && s.getBoundingClientRect().top >= r.bottom - 1 ? s.getBoundingClientRect().top - r.bottom : null;
    if ((tren !== null && tren < 6) || (duoi !== null && duoi < 6))
      dinh.push({ chu: n.textContent.trim().slice(0, 40), tren: tren === null ? null : Math.round(tren), duoi: duoi === null ? null : Math.round(duoi) });
  }
  return { so: notes.length, dinh };
});

/* bangPhien đo bảng phiên đăng nhập (bảng có cột "Thiết bị"): khung có cuộn
 * ngang không, ô nào vượt mép phải khung, và còn ô nào in chuỗi User-Agent thô.
 * Người vận hành báo 2026-10-05: cột cuối bị cắt khi có địa chỉ IPv6 (đo 1052px nội dung
 * trong khung 992px; ở 430px khuất 672px). */
const bangPhien = (pg, chon) => pg.evaluate(chon => {
  const tbl = [...document.querySelectorAll(chon)].find(t => [...t.querySelectorAll('th')].some(th => th.textContent.trim() === 'Thiết bị'));
  if (!tbl) return null;
  const r = tbl.getBoundingClientRect();
  const o = [...tbl.querySelectorAll('tbody td')];
  return {
    hang: tbl.querySelectorAll('tbody tr').length,
    tran: tbl.scrollWidth - tbl.clientWidth,
    vuot: o.filter(td => td.getBoundingClientRect().right > r.right + 1).length,
    tho: o.filter(td => /Mozilla\//.test(td.textContent)).length,
    // Phiên thử của mkpdev (IPv6 dài nhất, dải tài liệu): thiếu nó là phép đo
    // đang đo trên một bảng không có dữ liệu từng làm bảng tràn.
    ipDai: o.some(td => td.textContent.includes('2001:0db8:85a3:0000:0000:8a2e:0370:7334')),
  };
}, chon);
const phienGon = x => !!x && x.hang > 0 && x.ipDai && x.tran <= 0 && x.vuot === 0 && x.tho === 0;

/* TRANG LOG VẼ SAU BA LƯỢT GỌI API (logs, logs/config, cpa/auths), và trong
 * lúc chờ navigate() để khung xương thay cho cả trang. Chờ một khoảng cố định
 * thì khi máy bận phép kiểm đọc trúng khung xương: lượt 2026-10-19 báo "cột Vào
 * có mặt" SAI sau 1,5 giây chờ, và giữ cpa/auths lại 4 giây tái hiện đúng dòng
 * đó. Nên chờ chính bảng của trang Log; trả về rỗng khi bảng đã vẽ, còn quá hạn
 * thì trả về điều trang đang hiện để dòng SAI tự nói lý do. */
const choBangLog = async (pg, ms = 15000) => {
  await pg.waitForFunction(() => document.querySelector('#log-rows table thead th')
    || document.querySelector('#page-content > .note.bad'), null, { timeout: ms }).catch(() => {});
  return pg.evaluate(ms => {
    if (document.querySelector('#log-rows table thead th')) return '';
    const hong = document.querySelector('#page-content > .note.bad');
    if (hong) return 'trang báo lỗi: ' + hong.innerText.trim().slice(0, 160);
    return document.querySelector('#page-content .skel')
      ? 'sau ' + ms / 1000 + ' giây trang vẫn là khung xương' : 'trang không có bảng log';
  }, ms);
};
/* Lượt cũ mà lỗi có thể phủ chữ lỗi lên trang mới chỉ một thoáng, rồi lượt mới
 * vẽ đè: đọc trang lúc cuối thì không thấy. Đo 2026-10-19 ở cổng người dùng:
 * bỏ phép so trong nhánh lỗi của route() mà cảnh trang chủ → Mua gói vẫn xanh.
 * Nên canh suốt cảnh và trả về chữ lỗi đầu tiên hiện ra. */
const canhLoi = (pg, chon) => pg.evaluate(chon => {
  if (window.__canhLoi) window.__canhLoi.disconnect();
  window.__loiThoang = '';
  window.__canhLoi = new MutationObserver(() => {
    const n = document.querySelector(chon);
    if (n && !window.__loiThoang) window.__loiThoang = n.innerText.trim().slice(0, 160);
  });
  window.__canhLoi.observe(document.body, { childList: true, subtree: true });
}, chon);
const docLoi = pg => pg.evaluate(() => { window.__canhLoi.disconnect(); return window.__loiThoang; });
/* LƯỢT CŨ CỦA MỘT BỘ NẠP không được vẽ đè lượt mới: đổi khoảng thời gian, đổi
 * tab, lật trang nhanh tay. Giữ lời gọi của lượt đầu 3 giây, chạy lượt đầu rồi
 * ngay lượt sau, chờ trả lời của lượt sau, cắm mốc vào khung, rồi chờ lượt cũ
 * về. Trả về mốc còn không, và doc() lúc lượt sau vừa vẽ (dauVe) và lúc cuối. */
const napCu = async (pg, { giu, dau, sau, thamSo, cho, khung, doc }) => {
  await pg.route(giu, async r => { await new Promise(f => setTimeout(f, 3000)); await r.continue().catch(() => {}); });
  const traLoi = pg.waitForResponse(r => cho(new URL(r.url())), { timeout: 15000 }).catch(() => null);
  await pg.evaluate(dau, thamSo);
  await pg.evaluate(sau, thamSo);
  await traLoi;
  await pg.waitForTimeout(300);
  const dauVe = doc ? await pg.evaluate(doc) : null;
  if (khung) await pg.evaluate(k => { const m = document.createElement('i'); m.id = 'moc-nap-moi'; document.querySelector(k).appendChild(m); }, khung);
  await pg.waitForTimeout(4000);
  const cuoi = doc ? await pg.evaluate(doc) : null;
  const conMoc = khung ? await pg.evaluate(() => !!document.getElementById('moc-nap-moi')) : null;
  await pg.unroute(giu);
  return { dauVe, cuoi, conMoc };
};

const b = await chromium.launch();
// Trang quản trị theo ngôn ngữ trình duyệt khi CPA chưa chọn tiếng nào: mọi cửa sổ ở đây là máy
// tiếng Việt.
const moCua = b.newContext.bind(b);
b.newContext = o => moCua({ locale: 'vi-VN', ...o });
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
/* Đếm lượt /health của trang này từ lúc nạp xong, để chốt cuối phần quản trị
 * hỏi nhịp 30 giây của ô tình trạng còn sống không. */
const nhipSucKhoe = { tu: Date.now(), so: 0 };
page.on('request', r => { if (r.url().endsWith('/manager-key-pro/health')) nhipSucKhoe.so++; });

// ---------------------------------------------- đường dẫn config.yaml của CPA
//
// mkpdev KHÔNG chạy trong tiến trình CPA, nên bộ tự tìm không thấy tệp nào:
// đúng hình dạng một bản cài có config.yaml nằm ở chỗ lạ. Cảnh này đi trọn
// đường người vận hành đi: thấy băng, kiểm một tệp sai, lưu một tệp đúng, băng
// biến mất, và hướng dẫn tunnel dựng mẫu bằng cổng đọc từ tệp ấy.
//
// Cổng của tệp mẫu CỐ Ý khác 8317: hướng dẫn dùng 8317 khi chưa đọc được cổng,
// nên một tệp mẫu mang 8317 không phân biệt được "đọc từ tệp" với "rơi về mặc
// định".
const CPA_MAU = pathJoin(process.env.MKPDEV_ROOT || '/tmp/mkpdev-data', 'cpa-config-mau.yaml');
const CPA_MAU_NOI_DUNG = [
  'server:', '  port: 18451',
  'gemini-api-key:',
  '  - api-key: khoa-gia-1', '    base-url: http://127.0.0.1:9',
  '    models:', '      - name: gemini-embedding-2', '        alias: Gemini Embedding 2',
  '      - name: gemini-flash-lite-latest',
  '      - name: gemini-3.8-live', '        alias: Gemini 3.8 Live',
  '  - api-key: khoa-gia-2', '    base-url: http://127.0.0.1:9',
  '    models:', '      - name: gemini-embedding-2', '        alias: Gemini Embedding 2',
  'openai-compatibility:',
  '  - name: thu', '    base-url: http://127.0.0.1:9/v1',
  '    api-key-entries:', '      - api-key: khoa-gia-3',
  '    models:', '      - name: text-embedding-3-small', '      - name: gpt-chat-x',
  'vertex-api-key:',
  '  - api-key: khoa-gia-4', '    models:', '      - name: text-embedding-005',
  '',
].join('\n');
writeFileSync(CPA_MAU, CPA_MAU_NOI_DUNG, { mode: 0o600 });
await page.evaluate(() => navigate('dashboard'));
await page.waitForTimeout(2500);
const băng = await page.evaluate(() => {
  const b = document.getElementById('setup-banner');
  return { có: !!b && b.offsetParent !== null, ô: !!document.getElementById('sb-path'),
    liênKết: !!(b && [...b.querySelectorAll('a')].some(a => /Đường dẫn/.test(a.textContent))) };
});
ok('băng nhập đường dẫn hiện khi chưa tìm thấy config.yaml của CPA', băng.có && băng.ô, JSON.stringify(băng));
ok('băng chỉ tới tab Đường dẫn để biết cách tìm tệp', băng.liênKết);
await page.screenshot({ path: `${OUT}/00a-bang-duong-dan.png` });

await page.fill('#sb-path', '/etc/hostname');
await page.evaluate(() => [...document.querySelectorAll('#setup-banner button')].find(b => /Kiểm tra/.test(b.textContent)).click());
await page.waitForTimeout(1200);
const kiểmSai = await page.evaluate(() => (document.getElementById('sb-msg') || {}).textContent || '');
ok('kiểm một tệp không phải config của CPA thì nói lý do, không lưu', /Không dùng được/.test(kiểmSai), JSON.stringify(kiểmSai));

await page.fill('#sb-path', CPA_MAU);
await page.evaluate(() => [...document.querySelectorAll('#setup-banner button')].find(b => b.textContent.trim() === 'Lưu').click());
await page.waitForTimeout(3000);
const sauLưu = await page.evaluate(() => !!document.getElementById('setup-banner'));
ok('lưu tệp đúng thì băng biến mất', sauLưu === false);

await page.evaluate(() => sysTabPick('paths'));
await page.waitForTimeout(2500);
const tabĐườngDẫn = await page.evaluate(() => document.getElementById('page-content').innerText);
ok('tab Đường dẫn hiện tệp đã lưu, nguồn nhập tay và cổng đọc từ tệp',
   tabĐườngDẫn.includes(CPA_MAU) && /Nhập tay/.test(tabĐườngDẫn) && /18451/.test(tabĐườngDẫn),
   JSON.stringify(tabĐườngDẫn.slice(0, 300)));
ok('tab Đường dẫn có hướng dẫn tìm tệp cho systemd, Docker và chạy tay',
   /systemctl cat/.test(tabĐườngDẫn) && /\/CLIProxyAPI\/config\.yaml/.test(tabĐườngDẫn) && /readlink/.test(tabĐườngDẫn));
await page.screenshot({ path: `${OUT}/00b-tab-duong-dan.png`, fullPage: true });

await page.evaluate(() => sysTabPick('portal'));
await page.waitForTimeout(2500);
const hướngDẫn = await page.evaluate(() => ({
  chữ: document.getElementById('page-content').innerText,
  mẫu: typeof _guideSnips === 'object' ? _guideSnips : {},
  khối: document.querySelectorAll('details.guide').length,
}));
ok('trang người dùng có địa chỉ API cho khách', /Địa chỉ API cho khách/i.test(hướngDẫn.chữ));
ok('hướng dẫn công bố có đủ bốn cách', hướngDẫn.khối === 4, 'có ' + hướngDẫn.khối);
ok('mẫu cloudflared chia đường theo trang người dùng và dùng cổng đọc từ config.yaml',
   /path: \^\/user\(\/\|\$\)/.test(hướngDẫn.mẫu.cfYml || '') && /127\.0\.0\.1:18451/.test(hướngDẫn.mẫu.cfYml || ''),
   JSON.stringify(hướngDẫn.mẫu.cfYml || ''));
ok('mẫu Caddy và nginx dùng cổng đọc từ config.yaml',
   /18451/.test(hướngDẫn.mẫu.caddy || '') && /18451/.test(hướngDẫn.mẫu.nginx || '') && /proxy_buffering off/.test(hướngDẫn.mẫu.nginx || ''));
ok('không còn câu sai "không cần cài đặt" cho đường hầm nhanh', !/Không cần cài đặt/i.test(hướngDẫn.chữ));
ok('chữ hiển thị không gọi người vận hành bằng tên riêng của tác giả', !/\bCậu\b/.test(hướngDẫn.chữ + tabĐườngDẫn));
await page.screenshot({ path: `${OUT}/00c-huong-dan-cong-bo.png`, fullPage: true });

await page.setViewportSize({ width: 430, height: 900 });
for (const tab of ['paths', 'portal']) {
  await page.evaluate(t => sysTabPick(t), tab);
  await page.waitForTimeout(2200);
  const tran = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  ok(`màn hẹp 430px: Hệ thống · ${tab} không tràn ngang`, tran <= 2, `(tràn ${tran}px)`);
  if (tran > 2) console.log('    phần tử tràn:', JSON.stringify(await thủPhạmTràn(page), null, 1));
}
await page.setViewportSize({ width: 1600, height: 1100 });
await page.evaluate(() => sysTabPick('portal'));

// ---------------------------------------------- trang API bổ sung, tab Embeddings
//
// Tab Embeddings là tab mặc định của trang. Tệp mẫu ở trên khai thêm hai khối
// có model embedding, một khối Vertex, một model chữ và một model Live. Mọi base-url trỏ về 127.0.0.1:9, nên lượt gọi thử bị từ chối kết
// nối NGAY trên máy này: không gọi ra mạng, và đó đúng là ca "lỗi tạm thời"
// mà trang phải nói ra được.
await page.setViewportSize({ width: 1600, height: 1100 });
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const tabEmb = await page.evaluate(() => [...document.querySelectorAll('.nav-tab')].map(e => e.innerText.trim()));
ok('thanh điều hướng có tab API bổ sung, không còn tab Embedding riêng', tabEmb.includes('API bổ sung') && !tabEmb.includes('Embedding'), JSON.stringify(tabEmb));
await page.evaluate(() => embScan());
await page.waitForFunction(() => !document.getElementById('page-content').innerText.includes('Đang quét và gọi thử'),
  null, { timeout: 30000 }).catch(() => {});
await page.waitForTimeout(2500);
/* Địa chỉ muốn thấy lấy từ CHÍNH /portal/status chứ không viết cứng: bản sao
 * mang địa chỉ công khai của bản thật, nên trang đúng là trang hiện địa chỉ ấy,
 * và chỉ rơi về cổng loopback khi chưa đặt địa chỉ công khai. */
const emb = await page.evaluate(async () => {
  const st = await apiGet('/portal/status');
  const p = st.portal || {};
  return {
    chữ: document.getElementById('page-content').innerText,
    muốn: (p.public_url ? originOf(p.public_url) : 'http://' + p.addr) + '/v1/embeddings',
    hàng: [...document.querySelectorAll('tr[data-emb]')].map(r => r.dataset.emb.split('|')[1]),
  };
});
ok('tab Embeddings có địa chỉ /v1/embeddings trên cổng trang người dùng',
   emb.chữ.includes(emb.muốn) && /\/v1\/embeddings$/.test(emb.muốn), JSON.stringify({ muốn: emb.muốn }));
ok('tab Embeddings liệt kê đủ model embedding khai trong config.yaml và bỏ model chữ lẫn model Live',
   emb.hàng.filter(m => m === 'Gemini Embedding 2').length === 2 && emb.hàng.includes('text-embedding-3-small')
   && emb.hàng.includes('text-embedding-005') && !emb.hàng.includes('gpt-chat-x') && !emb.hàng.includes('Gemini 3.8 Live'),
   JSON.stringify(emb.hàng));
ok('lượt gọi thử bị từ chối kết nối thì trang nói lý do, không im lặng',
   /Chưa gọi thử/.test(emb.chữ) && /connect|refused|từ chối/i.test(emb.chữ), JSON.stringify(emb.chữ.slice(0, 1200)));
ok('khối Vertex hiện là chưa có giao thức', /Chưa có giao thức/.test(emb.chữ));
// Credential kiểu OpenAI được dò ở cả ba đường; chưa đường nào trả vector thì ô
// giao thức nói loại credential, và rê chuột thấy kết quả của từng đường.
const giaoThức = await page.evaluate(() => {
  const r = [...document.querySelectorAll('tr[data-emb]')].find(x => x.dataset.emb.endsWith('|text-embedding-3-small'));
  const o = r ? r.children[2] : null;
  const s = o ? o.querySelector('span') : null;
  return { chữ: o ? o.innerText.trim() : '', tiêuĐề: s ? s.title : '' };
});
ok('cặp kiểu OpenAI chưa gọi được kể đủ ba đường đã dò khi rê chuột',
   giaoThức.chữ === 'Tương thích OpenAI (tự dò 3 đường)'
   && ['/embeddings:', '/multimodalembeddings:', '/contextualizedembeddings:'].every(x => giaoThức.tiêuĐề.includes(x)),
   JSON.stringify(giaoThức));
await page.screenshot({ path: `${OUT}/00d-embedding.png`, fullPage: true });

// Công tắc là thứ duy nhất người vận hành đặt trên bảng này: tắt rồi tải lại
// trang thì phải còn tắt.
const hàngĐầu = await page.evaluate(() => document.querySelector('tr[data-emb]').dataset.emb);
await page.evaluate(k => {
  const r = [...document.querySelectorAll('tr[data-emb]')].find(x => x.dataset.emb === k);
  const i = r.querySelector('label.toggle input');
  if (i.checked) r.querySelector('label.toggle span').click();
}, hàngĐầu);
await page.waitForTimeout(1500);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const tắt = await page.evaluate(k => {
  const r = [...document.querySelectorAll('tr[data-emb]')].find(x => x.dataset.emb === k);
  return r ? r.querySelector('label.toggle input').checked : null;
}, hàngĐầu);
ok('tắt một cặp credential và model thì tải lại vẫn tắt', tắt === false, JSON.stringify({ hàngĐầu, tắt }));

// Đánh dấu tay: model chữ thành một hàng mới, bỏ đánh dấu thì hàng ấy mất.
await page.fill('#emb-mark', 'gpt-chat-x');
await page.evaluate(() => embMark(val('emb-mark'), true));
await page.waitForTimeout(4000);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const sauĐánhDấu = await page.evaluate(() => [...document.querySelectorAll('tr[data-emb]')].map(r => r.dataset.emb.split('|')[1]));
ok('đánh dấu tay một model thì nó thành model embedding', sauĐánhDấu.includes('gpt-chat-x'), JSON.stringify(sauĐánhDấu));
await page.evaluate(() => embMark('gpt-chat-x', false));
await page.waitForTimeout(4000);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const sauBỏ = await page.evaluate(() => [...document.querySelectorAll('tr[data-emb]')].map(r => r.dataset.emb.split('|')[1]));
ok('bỏ đánh dấu thì model ấy rời bảng', !sauBỏ.includes('gpt-chat-x'), JSON.stringify(sauBỏ));

// Nguồn riêng: thêm qua hộp thoại, khoá không bao giờ quay lại trang, sửa
// không gửi khoá thì giữ khoá, xoá thì rời bảng. base-url trỏ 127.0.0.1:9 như
// tệp mẫu, nên lượt gọi thử bị từ chối kết nối ngay trên máy này.
//
// Mọi phép đo dưới đây chỉ nhìn NGUỒN THỬ do chính cảnh này thêm: bản sao dữ
// liệu mang theo nguồn riêng của bản thật (từ 2026-10-18 có nguồn Voyage), nên
// đếm cả bảng là đo dữ liệu chứ không đo trang.
/* BẢNG MODEL KIỂU CPA CỦA NGUỒN DECISION (người vận hành yêu cầu 2026-11-24: ô chữ cũ
 * đòi cú pháp "tên = bí danh" nên không ai đặt được bí danh).
 *
 * Thêm một nguồn thử bằng bảng: hai model, một có bí danh; thêm rồi bỏ một hàng
 * thừa; lưu; mở lại thì bảng hiện đúng hai hàng như đã lưu. Đo cả màn 430px:
 * hai ô trong hàng không tràn khỏi hộp. Hàng có bí danh mà thiếu tên model do
 * test Go của máy chủ canh. Chỉ đo nguồn THỬ của chính cảnh này, rồi xoá nó. */
{
  await page.evaluate(() => apiTabPick('decide'));
  await page.waitForTimeout(2500);
  await page.evaluate(() => soSourceForm(''));
  await page.waitForTimeout(600);
  await page.fill('#so-name', 'Nguồn Decision thử');
  await page.fill('#so-base', 'http://127.0.0.1:9');
  await page.fill('#so-key', 'khoa-so-thu-1a2b');
  await điềnModel(page, 'so-models', [['jev-1.13-free', 'jev-1.13'], ['hang-thua', ''], ['jev-1.14', '']]);
  await page.locator('#so-models .mrow:not(.mrow-head)').nth(1).locator('button').click();
  const bảng = await page.evaluate(() => modelRows('so-models'));
  ok('bảng model Decision: thêm ba hàng, bỏ hàng giữa thì còn hai hàng đúng thứ tự, giữ bí danh',
     JSON.stringify(bảng) === JSON.stringify([{ name: 'jev-1.13-free', alias: 'jev-1.13' }, { name: 'jev-1.14', alias: '' }]),
     JSON.stringify(bảng));
  await page.screenshot({ path: `${OUT}/00e-bang-model-decision.png` });
  await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
  await page.waitForTimeout(2500);
  const đãLưu = await page.evaluate(async () => {
    const ov = await apiGet('/systemone');
    return (ov.sources || []).find(x => x.name === 'Nguồn Decision thử') || null;
  });
  // So theo giá trị: máy chủ xếp lại thứ tự tên trường khi mã hoá câu trả lời.
  const cặpTên = ds => JSON.stringify(ds.map(m => [m.name, m.alias]));
  ok('bảng model Decision: lưu ra đúng tên model và bí danh',
     !!đãLưu && cặpTên(đãLưu.models) === cặpTên([{ name: 'jev-1.13-free', alias: 'jev-1.13' }, { name: 'jev-1.14', alias: '' }]),
     JSON.stringify(đãLưu && đãLưu.models));
  if (đãLưu) {
    await page.evaluate(() => apiTabPick('decide'));
    await page.waitForTimeout(2500);
    await page.evaluate(id => soSourceForm(id), đãLưu.id);
    await page.waitForTimeout(600);
    const mở = await page.evaluate(() => modelRows('so-models'));
    ok('bảng model Decision: mở lại thì hiện đúng hai hàng đã lưu',
       cặpTên(mở) === cặpTên(đãLưu.models), JSON.stringify(mở));
    await page.setViewportSize({ width: 430, height: 900 });
    await page.waitForTimeout(400);
    const tràn = await page.evaluate(() => [...document.querySelectorAll('#so-models .mrow')].map(r => {
      const hộp = r.getBoundingClientRect();
      return Math.max(0, ...[...r.children].map(c => c.getBoundingClientRect().right - hộp.right));
    }));
    ok('bảng model Decision ở màn 430px: không ô nào tràn khỏi hàng', tràn.length > 0 && tràn.every(x => x <= 1), JSON.stringify(tràn));
    await page.screenshot({ path: `${OUT}/00e-bang-model-decision-430.png` });
    await page.setViewportSize({ width: 1600, height: 1100 });
    await page.evaluate(() => closeDialog());
    await page.evaluate(id => apiPost('/systemone/sources/delete', { id }), đãLưu.id);
  }
  // Trả trang API bổ sung về tab Embeddings cho các cảnh sau.
  await page.evaluate(() => apiTabPick('embeddings'));
  await page.waitForTimeout(1500);
}

const KHOA_UI = 'khoa-ui-thu-7c1d';
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
await page.evaluate(() => embProviderForm(''));
await page.waitForTimeout(600);
await page.fill('#emp-name', 'Nguồn thử');
await page.fill('#emp-base', 'http://127.0.0.1:9/v1');
await page.fill('#emp-key', KHOA_UI);
await điềnModel(page, 'emp-models', [['jina-embeddings-v3', 'emb-thu'], ['bge-m3', '']]);
await page.screenshot({ path: `${OUT}/00f-them-nguon.png` });
await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
await page.waitForTimeout(5000);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const nguồn = await page.evaluate(k => {
  const hàng = [...document.querySelectorAll('tr[data-prov]')].filter(r => /Nguồn thử/.test(r.innerText));
  const id = hàng.length ? hàng[0].dataset.prov : '';
  return {
    id,
    hàng: hàng.map(r => r.innerText),
    cặp: [...document.querySelectorAll('tr[data-emb]')].filter(r => id && r.dataset.emb.startsWith(id + '|')).map(r => r.innerText),
    lộKhoá: document.documentElement.innerHTML.includes(k),
  };
}, KHOA_UI);
ok('thêm nguồn riêng thì nó hiện trong bảng kèm bốn ký tự cuối của khoá',
   nguồn.hàng.length === 1 && /Nguồn thử/.test(nguồn.hàng[0]) && /…7c1d/.test(nguồn.hàng[0]), JSON.stringify(nguồn.hàng));
ok('model của nguồn riêng thành cặp embedding, nhận biết là nguồn riêng của MKP',
   nguồn.cặp.length === 2 && nguồn.cặp.every(t => /nguồn riêng của MKP/.test(t)) && nguồn.cặp.some(t => /emb-thu/.test(t)),
   JSON.stringify(nguồn.cặp));
ok('khoá của nguồn riêng không bao giờ quay lại trang', !nguồn.lộKhoá);

const idNguồn = nguồn.id;
await page.evaluate(id => embProviderForm(id), idNguồn);
await page.waitForTimeout(600);
const ôKhoá = await page.evaluate(() => ({ giáTrị: document.getElementById('emp-key').value, gợiÝ: document.getElementById('emp-key').placeholder }));
ok('hộp sửa không điền lại khoá, chỉ nói đang có khoá …7c1d', ôKhoá.giáTrị === '' && /…7c1d/.test(ôKhoá.gợiÝ), JSON.stringify(ôKhoá));
await page.fill('#emp-name', 'Nguồn thử đã sửa');
await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
await page.waitForTimeout(3000);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const sauSửa = await page.evaluate(id => [...document.querySelectorAll('tr[data-prov]')].filter(r => r.dataset.prov === id).map(r => r.innerText), idNguồn);
ok('sửa tên không gửi khoá thì khoá vẫn còn', sauSửa.length === 1 && /Nguồn thử đã sửa/.test(sauSửa[0]) && /…7c1d/.test(sauSửa[0]), JSON.stringify(sauSửa));

await page.setViewportSize({ width: 430, height: 900 });
await page.evaluate(id => embProviderForm(id), idNguồn);
await page.waitForTimeout(800);
const trànHộp = await page.evaluate(() => {
  const d = document.querySelector('.overlay .dialog');
  return { trang: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    hộp: d ? d.scrollWidth - d.clientWidth : -1 };
});
ok('màn hẹp 430px: hộp thoại nguồn riêng không tràn ngang', trànHộp.trang <= 2 && trànHộp.hộp >= 0 && trànHộp.hộp <= 2, JSON.stringify(trànHộp));
await page.screenshot({ path: `${OUT}/00g-sua-nguon-430.png` });
await page.evaluate(() => closeAllDialogs());
await page.setViewportSize({ width: 1600, height: 1100 });

await page.evaluate(id => embProviderDelete(id), idNguồn);
await page.waitForTimeout(600);
await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Xoá').click());
await page.waitForTimeout(4000);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const sauXoá = await page.evaluate(id => ({
  nguồn: [...document.querySelectorAll('tr[data-prov]')].filter(r => r.dataset.prov === id).length,
  cặp: [...document.querySelectorAll('tr[data-emb]')].filter(r => r.dataset.emb.startsWith(id + '|')).length,
}), idNguồn);
ok('xoá nguồn riêng thì nguồn và cặp của nó rời bảng', sauXoá.nguồn === 0 && sauXoá.cặp === 0, JSON.stringify(sauXoá));

await page.evaluate(() => sysTabPick('portal'));
await page.waitForTimeout(2500);
const mẫuEmb = await page.evaluate(() => _guideSnips);
ok('mẫu cloudflared, Caddy và nginx chuyển /v1/embeddings về cổng trang người dùng',
   /path: \^\/v1\/embeddings\$\n\s+service: http:\/\/127\.0\.0\.1:18788/.test(mẫuEmb.cfYml || '')
   && /\/v1\/embeddings/.test(mẫuEmb.caddy || '') && /location = \/v1\/embeddings \{\n\s+proxy_pass http:\/\/127\.0\.0\.1:18788/.test(mẫuEmb.nginx || ''),
   JSON.stringify(mẫuEmb.cfYml || ''));
const luậtRerank = ((mẫuEmb.cfYml || '').match(/path: (\^\/v\[12\]\/rerank\$)\n\s+service: http:\/\/127\.0\.0\.1:18788/) || [])[1] || '';
const khớpRerank = luậtRerank ? (() => { const re = new RegExp(luậtRerank); return {
  nhận: ['/v1/rerank', '/v2/rerank'].every(x => re.test(x)),
  bỏ: !re.test('/v1/chat/completions') && !re.test('/v1/embeddings') } })() : {};
ok('mẫu cloudflared, Caddy và nginx chuyển /v1/rerank và /v2/rerank về cổng trang người dùng',
   khớpRerank.nhận === true && khớpRerank.bỏ === true
   && /\/v1\/rerank \/v2\/rerank/.test(mẫuEmb.caddy || '')
   && /location ~ \^\/v\[12\]\/rerank\$ \{\n\s+proxy_pass http:\/\/127\.0\.0\.1:18788/.test(mẫuEmb.nginx || ''),
   JSON.stringify({ luậtRerank, khớpRerank }));
/* Luật Live của mẫu phải khớp ĐÚNG bốn đường cổng người dùng nhận, và không
 * khớp đường chat của CPA. Lấy biểu thức từ chính mẫu cloudflared rồi chạy nó. */
const luậtLive = ((mẫuEmb.cfYml || '').match(/path: (\^\(\/v1[^\n]*generativelanguage[^\n]*)\n\s+service: http:\/\/127\.0\.0\.1:18788/) || [])[1] || '';
const khớpLive = luậtLive ? (() => { const re = new RegExp(luậtLive); return {
  nhận: ['/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent',
         '/v1beta/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent',
         '/ws/google.ai.generativelanguage.v1alpha.GenerativeService.BidiGenerateContent'].every(x => re.test(x)),
  bỏ: !re.test('/v1/chat/completions') && !re.test('/v1beta/models/gemini-3.8-flash:generateContent') } })() : {};
ok('mẫu cloudflared chuyển đường Gemini Live về cổng trang người dùng, và chỉ đường ấy',
   khớpLive.nhận === true && khớpLive.bỏ === true, JSON.stringify({ luậtLive, khớpLive }));
ok('mẫu Caddy và nginx cũng chuyển đường Gemini Live, nginx có Upgrade',
   /\/ws\/google\.ai\.generativelanguage\.\*/.test(mẫuEmb.caddy || '') && /\/v1beta\/ws\/\*/.test(mẫuEmb.caddy || '')
   && /location ~ \^\(\/v1\(alpha\|beta\)\)\?\/ws\/google\\\.ai\\\.generativelanguage\\\. \{\n\s+proxy_pass http:\/\/127\.0\.0\.1:18788;\n\s+proxy_http_version 1\.1;[\s\S]*?proxy_set_header Upgrade/.test(mẫuEmb.nginx || ''),
   JSON.stringify({ caddy: mẫuEmb.caddy, nginx: mẫuEmb.nginx }));

await page.setViewportSize({ width: 430, height: 900 });
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const trànEmb = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
ok('màn hẹp 430px: tab Embeddings không tràn ngang', trànEmb <= 2, `(tràn ${trànEmb}px)`);
if (trànEmb > 2) console.log('    phần tử tràn:', JSON.stringify(await thủPhạmTràn(page), null, 1));
await page.screenshot({ path: `${OUT}/00e-embedding-430.png`, fullPage: true });
await page.setViewportSize({ width: 1600, height: 1100 });

// ---------------------------------------------- trang API bổ sung, tab Gemini Live
//
// mkpdev dựng đường Live chỉ để đọc: không gắn vào cổng, không Engine, nên
// không phiên nào mở được và không gì gọi ra mạng. Tab này phải cho thấy địa
// chỉ wss đúng của cổng trang người dùng và model Live khai trong tệp mẫu.
//
// mkpdev không chạy vòng làm tươi của lõi, nên trước lượt quét bảng hàng Live
// vẫn là bản chép từ dữ liệu thật chứ không phải tệp mẫu. Quét như tab
// Embeddings ở trên gọi embScan, rồi mới đo.
await page.evaluate(() => apiPost('/live/scan'));
await page.evaluate(() => apiTabPick('live'));
await page.waitForTimeout(2500);
const liveTab = await page.evaluate(async () => {
  const st = await apiGet('/portal/status');
  const p = st.portal || {};
  const base = p.public_url ? originOf(p.public_url) : 'http://' + p.addr;
  return {
    chữ: document.getElementById('page-content').innerText,
    muốn: base.replace(/^http/, 'ws') + '/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent',
    tabCon: [...document.querySelectorAll('.page-tab')].map(e => e.innerText.trim()),
    hàng: [...document.querySelectorAll('tr[data-live]')].map(r => ({ khoá: r.dataset.live, chữ: r.innerText })),
  };
});
ok('trang API bổ sung có bốn tab con Embeddings, Rerank, Gemini Live và Decision',
   JSON.stringify(liveTab.tabCon) === JSON.stringify(['Embeddings', 'Rerank', 'Gemini Live', 'Decision']), JSON.stringify(liveTab.tabCon));

// ---------------------------------------------- trang API bổ sung, tab Rerank
await page.evaluate(() => apiTabPick('rerank'));
await page.waitForTimeout(2500);
const rrInit = await page.evaluate(async () => {
  const st = await apiGet('/portal/status');
  const p = st.portal || {};
  const base = p.public_url ? originOf(p.public_url) : 'http://' + p.addr;
  return { chữ: document.getElementById('page-content').innerText, muốn: base + '/v1/rerank' };
});
ok('tab Rerank có địa chỉ /v1/rerank trên cổng trang người dùng', rrInit.chữ.includes(rrInit.muốn), JSON.stringify({ muốn: rrInit.muốn }));
const KHOA_RR = 'khoa-rr-ui-9a4e';
await page.evaluate(() => rrProviderForm(''));
await page.waitForTimeout(600);
await page.fill('#rrp-name', 'Nguồn Rerank thử');
await page.fill('#rrp-base', 'http://127.0.0.1:9/v1');
await page.fill('#rrp-key', KHOA_RR);
await điềnModel(page, 'rrp-models', [['rerank-v3.5', 'rr-thu']]);
await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
await page.waitForTimeout(4500);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const rrNguon = await page.evaluate(k => {
  const hàng = [...document.querySelectorAll('tr[data-rr-prov]')].filter(r => /Nguồn Rerank thử/.test(r.innerText));
  const id = hàng.length ? hàng[0].dataset.rrProv : '';
  return {
    id,
    hàng: hàng.map(r => r.innerText),
    cặp: [...document.querySelectorAll('tr[data-rerank]')].filter(r => id && r.dataset.rerank.startsWith(id + '|')).map(r => r.innerText),
    lộKhoá: document.documentElement.innerHTML.includes(k),
  };
}, KHOA_RR);
ok('tab Rerank: thêm nguồn riêng hiện kèm 4 ký tự cuối và không lộ khoá',
   rrNguon.hàng.length === 1 && /…9a4e/.test(rrNguon.hàng[0]) && !rrNguon.lộKhoá && rrNguon.cặp.length === 1,
   JSON.stringify(rrNguon));
await page.setViewportSize({ width: 430, height: 900 });
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2000);
const trànRr = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
ok('màn hẹp 430px: tab Rerank không tràn ngang', trànRr <= 2, `(tràn ${trànRr}px)`);
await page.screenshot({ path: `${OUT}/00j-rerank-430.png`, fullPage: true });
await page.setViewportSize({ width: 1600, height: 1100 });
await page.evaluate(id => rrProviderDelete(id), rrNguon.id);
await page.waitForTimeout(600);
await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Xoá').click());
await page.waitForTimeout(3500);
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2000);
const rrSauXoa = await page.evaluate(id => ({
  nguồn: [...document.querySelectorAll('tr[data-rr-prov]')].filter(r => r.dataset.rrProv === id).length,
  cặp: [...document.querySelectorAll('tr[data-rerank]')].filter(r => r.dataset.rerank.startsWith(id + '|')).length,
}), rrNguon.id);
ok('tab Rerank: xoá nguồn riêng thì nguồn và cặp rời bảng', rrSauXoa.nguồn === 0 && rrSauXoa.cặp === 0, JSON.stringify(rrSauXoa));
await page.evaluate(() => apiTabPick('live'));
await page.waitForTimeout(2000);
ok('tab Gemini Live có địa chỉ wss của cổng trang người dùng', liveTab.chữ.includes(liveTab.muốn), JSON.stringify({ muốn: liveTab.muốn }));
ok('tab Gemini Live liệt kê model Live của khối gemini-api-key trong tệp mẫu',
   liveTab.hàng.some(h => h.khoá.endsWith('|Gemini 3.8 Live') && /gửi Google: gemini-3\.8-live/.test(h.chữ))
   && !liveTab.hàng.some(h => /embedding|flash-lite/i.test(h.khoá)), JSON.stringify(liveTab.hàng));
ok('tab Gemini Live nói không có phiên nào đang mở', /Không có phiên nào đang mở/.test(liveTab.chữ));
await page.screenshot({ path: `${OUT}/00h-gemini-live.png`, fullPage: true });
await page.setViewportSize({ width: 430, height: 900 });
await page.evaluate(() => navigate('apis'));
await page.waitForTimeout(2500);
const trànLive = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
ok('màn hẹp 430px: tab Gemini Live không tràn ngang', trànLive <= 2, `(tràn ${trànLive}px)`);
if (trànLive > 2) console.log('    phần tử tràn:', JSON.stringify(await thủPhạmTràn(page), null, 1));
await page.screenshot({ path: `${OUT}/00i-gemini-live-430.png`, fullPage: true });
await page.setViewportSize({ width: 1600, height: 1100 });
// ---------------------------------------------- PR 3: Hợp nhất 4 tab API bổ sung, đa khoá, mượn cụm, gợi ý model, 5B và Audit-G2
{
  const KHOA_M1 = 'khoa-da-1-a1b2';
  const KHOA_M2 = 'khoa-da-2-c3d4';
  await page.evaluate(() => { apiTabPick('embeddings'); });
  await page.waitForTimeout(2000);
  await page.evaluate(() => embProviderForm(''));
  await page.waitForTimeout(600);
  await page.fill('#emp-name', 'Voyage Đa Khoá Thử');
  await page.fill('#emp-base', 'http://127.0.0.1:9/v1');
  await page.fill('#emp-key', KHOA_M1);
  await page.evaluate(() => keyRowAdd('emp'));
  await page.waitForTimeout(200);
  await page.evaluate(k2 => {
    const rows = document.querySelectorAll('#emp-keys .krow:not(.krow-head)');
    rows[1].querySelector('[data-kf=key]').value = k2;
    rows[1].querySelector('[data-kf=label]').value = 'Khoá phụ';
  }, KHOA_M2);
  await điềnModel(page, 'emp-models', [['voyage-3.5', '']]);
  await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
  await page.waitForTimeout(4000);
  await page.evaluate(() => navigate('apis'));
  await page.waitForTimeout(2000);

  const daKhoa = await page.evaluate(async ([k1, k2]) => {
    const ov = await apiGet('/embeddings');
    const src = (ov.providers || ov.sources || []).find(s => s.name === 'Voyage Đa Khoá Thử') || null;
    const tr = src ? document.querySelector('tr[data-prov="' + src.id + '"]') : null;
    const html = document.documentElement.innerHTML;
    return {
      id: src ? src.id : '',
      provider: src ? src.provider : '',
      keyCount: src ? (src.keys || []).length : 0,
      dong: tr ? tr.innerText : '',
      loKhoa: html.includes(k1) || html.includes(k2),
    };
  }, [KHOA_M1, KHOA_M2]);
  ok('PR3 đa khoá: nguồn Embeddings lưu 2 khoá riêng, hiện "2 khoá riêng" và không lộ khoá',
     daKhoa.id && daKhoa.keyCount === 2 && /2 khoá riêng/.test(daKhoa.dong) && !daKhoa.loKhoa,
     JSON.stringify(daKhoa));

  // Mở sửa kiểm giữ nguyên 2 dòng khoá với placeholder đuôi 4 ký tự cuối
  await page.evaluate(id => embProviderForm(id), daKhoa.id);
  await page.waitForTimeout(600);
  const suaDaKhoa = await page.evaluate(() => {
    const rows = [...document.querySelectorAll('#emp-keys .krow:not(.krow-head)')];
    return rows.map(r => {
      const inp = r.querySelector('[data-kf=key]');
      return { val: inp.value, ph: inp.placeholder, lbl: r.querySelector('[data-kf=label]').value };
    });
  });
  ok('PR3 đa khoá: mở sửa giữ nguyên 2 dòng khoá, không điền lại bản rõ',
     suaDaKhoa.length === 2 && suaDaKhoa.every(x => x.val === '') && /…a1b2/.test(suaDaKhoa[0].ph) && /…c3d4/.test(suaDaKhoa[1].ph),
     JSON.stringify(suaDaKhoa));
  await page.evaluate(() => closeAllDialogs());

  // Audit-G2: kiểm nhãn thân thiện trên /cpa/auths, Bảng giá Hệ số và Credential (giữ nguyên value gốc)
  await page.evaluate(() => { priceTab = 'heso'; navigate('pricing'); });
  await page.waitForSelector('#pm-id', { timeout: 20000 });
  const g2HeSo = await page.evaluate(async prov => {
    const cpa = await apiGet('/cpa/auths');
    const opt = [...document.querySelectorAll('#pm-id option')].find(o => o.value === prov);
    return {
      apiLabel: (cpa.provider_labels || {})[prov] || '',
      optVal: opt ? opt.value : '',
      optText: opt ? opt.textContent : '',
    };
  }, daKhoa.provider);
  ok('PR3 Audit-G2: /cpa/auths và Bảng giá Hệ số hiện tên thân thiện, giữ nguyên value kỹ thuật',
     g2HeSo.apiLabel === 'Voyage Đa Khoá Thử' && g2HeSo.optVal === daKhoa.provider && g2HeSo.optText.includes('Voyage Đa Khoá Thử') && !g2HeSo.optText.includes(daKhoa.provider),
     JSON.stringify(g2HeSo));

  await page.evaluate(() => priceTabPick('cred'));
  await page.waitForSelector('#cf-provider', { timeout: 20000 });
  const g2Cred = await page.evaluate(prov => {
    const opt = [...document.querySelectorAll('#cf-provider option')].find(o => o.value === prov);
    const body = document.getElementById('page-content').innerText;
    return { optText: opt ? opt.textContent : '', coTen: body.includes('Voyage Đa Khoá Thử') };
  }, daKhoa.provider);
  ok('PR3 Audit-G2: Bảng giá Credential hiện tên thân thiện cho nguồn MKP',
     g2Cred.optText.includes('Voyage Đa Khoá Thử') && g2Cred.coTen, JSON.stringify(g2Cred));
  await page.evaluate(() => { priceTab = 'gia'; });

  // Rerank: mượn cả cụm từ nguồn Embeddings + Lấy danh sách model (catalog_hint offline) + kiểm 430px
  await page.evaluate(() => { apiTab = 'rerank'; navigate('apis'); });
  await page.waitForTimeout(2500);
  await page.evaluate(() => rrProviderForm(''));
  await page.waitForTimeout(600);
  await page.fill('#rrp-name', 'Rerank Mượn Cụm Thử');
  await page.selectOption('#rrp-dialect', 'voyage');
  await page.fill('#rrp-base', 'http://127.0.0.1:9/v1');
  const cayMuon = await page.evaluate(prov => {
    const cb = [...document.querySelectorAll('#rrp-borrow input[data-role=bprov]')].find(i => i.value === prov);
    if (cb) { cb.checked = true; cb.dispatchEvent(new Event('change')); }
    const oauthCheckboxes = document.querySelectorAll('#rrp-borrow ~ .note input[type=checkbox]').length;
    return { thayCum: !!cb, oauthCheckboxes, refs: readBorrowRefs('rrp') };
  }, daKhoa.provider);
  ok('PR3 mượn khoá: cây mượn có cả cụm Embeddings và không có checkbox OAuth',
     cayMuon.thayCum && cayMuon.oauthCheckboxes === 0 && cayMuon.refs.includes(daKhoa.provider),
     JSON.stringify(cayMuon));

  await page.evaluate(() => xpFetchModels('rerank', 'rrp', ''));
  await page.waitForFunction(() => document.querySelectorAll('#rrp-tree input[type=checkbox]').length > 0, null, { timeout: 15000 }).catch(() => {});
  const goiYModel = await page.evaluate(() => {
    const cbs = [...document.querySelectorAll('#rrp-tree input[type=checkbox]')];
    const target = cbs.find(c => c.value === 'rerank-2.5') || cbs[0];
    if (target && !target.checked) { target.checked = true; target.dispatchEvent(new Event('change')); }
    return {
      soGoiY: cbs.length,
      chon: target ? target.value : '',
      bangModel: modelRows('rrp-models').map(m => m.name),
      coChuThichGoiY: /bảng giá nội bộ|Gợi ý bảng giá/.test((document.getElementById('rrp-list') || {}).innerText || ''),
    };
  });
  ok('PR3 lấy danh sách model: rơi về catalog_hint Voyage và tick đồng bộ vào bảng model',
     goiYModel.soGoiY > 0 && goiYModel.chon && goiYModel.bangModel.includes(goiYModel.chon) && goiYModel.coChuThichGoiY,
     JSON.stringify(goiYModel));

  await page.setViewportSize({ width: 430, height: 900 });
  await page.waitForTimeout(500);
  const tranHopRr = await page.evaluate(() => {
    const d = document.querySelector('.overlay .dialog');
    return { trang: document.documentElement.scrollWidth - document.documentElement.clientWidth, hop: d ? d.scrollWidth - d.clientWidth : -1 };
  });
  ok('PR3 màn hẹp 430px: hộp thoại đa khoá + cây mượn + cây model không tràn ngang',
     tranHopRr.trang <= 2 && tranHopRr.hop >= 0 && tranHopRr.hop <= 2, JSON.stringify(tranHopRr));
  await page.setViewportSize({ width: 1600, height: 1100 });

  await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
  await page.waitForTimeout(4000);
  await page.evaluate(() => navigate('apis'));
  await page.waitForTimeout(2000);
  const rrMuon = await page.evaluate(async prov => {
    const ov = await apiGet('/rerank');
    const src = (ov.providers || ov.sources || []).find(s => s.name === 'Rerank Mượn Cụm Thử') || null;
    const tr = src ? document.querySelector('tr[data-rr-prov="' + src.id + '"]') : null;
    return { id: src ? src.id : '', refs: src ? (src.borrow_refs || []) : [], dong: tr ? tr.innerText : '' };
  }, daKhoa.provider);
  ok('PR3 mượn khoá: nguồn Rerank lưu borrow_refs cả cụm và hiện tên nguồn được mượn',
     rrMuon.id && rrMuon.refs.includes(daKhoa.provider) && /Voyage Đa Khoá Thử/.test(rrMuon.dong),
     JSON.stringify(rrMuon));

  // Dọn 2 nguồn thử
  if (rrMuon.id) await page.evaluate(id => apiPost('/rerank/providers/delete', { id }), rrMuon.id);
  if (daKhoa.id) await page.evaluate(id => apiPost('/embeddings/providers/delete', { id }), daKhoa.id);
  await page.waitForTimeout(1500);

  // Tab Gemini Live hợp nhất: thêm & xoá nguồn riêng
  await page.evaluate(() => apiTabPick('live'));
  await page.waitForTimeout(2000);
  await page.evaluate(() => liveProviderForm(''));
  await page.waitForTimeout(500);
  await page.fill('#lvp-name', 'Live Riêng Thử');
  await page.fill('#lvp-base', 'http://127.0.0.1:9');
  await page.fill('#lvp-key', 'khoa-lv-ui-9f8e');
  await điềnModel(page, 'lvp-models', [['gemini-live-thu', '']]);
  await page.evaluate(() => [...document.querySelectorAll('.dialog-actions button')].find(b => b.textContent.trim() === 'Lưu').click());
  await page.waitForTimeout(3000);
  await page.evaluate(() => navigate('apis'));
  await page.waitForTimeout(2000);
  const lvNguon = await page.evaluate(() => {
    const tr = [...document.querySelectorAll('tr[data-lv-prov]')].find(r => /Live Riêng Thử/.test(r.innerText));
    return {
      id: tr ? tr.dataset.lvProv : '',
      dong: tr ? tr.innerText : '',
      loKhoa: document.documentElement.innerHTML.includes('khoa-lv-ui-9f8e'),
    };
  });
  ok('PR3 Gemini Live hợp nhất: thêm nguồn riêng hiện kèm …9f8e và không lộ khoá',
     lvNguon.id && /…9f8e/.test(lvNguon.dong) && !lvNguon.loKhoa, JSON.stringify(lvNguon));
  if (lvNguon.id) {
    await page.evaluate(id => apiPost('/live/providers/delete', { id }), lvNguon.id);
    await page.waitForTimeout(1500);
  }

  // Gom cụm 5B: thêm tạm khoa-gia-2b cùng chữ ký với khoa-gia-2, quét lại, bung cụm, tắt/bật khoá lẻ, kiểm 430px rồi khôi phục
  const cpaCum = CPA_MAU_NOI_DUNG.replace(
    "  - api-key: khoa-gia-2\n    base-url: http://127.0.0.1:9\n    models:\n      - name: gemini-embedding-2\n        alias: Gemini Embedding 2",
    "  - api-key: khoa-gia-2\n    base-url: http://127.0.0.1:9\n    models:\n      - name: gemini-embedding-2\n        alias: Gemini Embedding 2\n  - api-key: khoa-gia-2b\n    base-url: http://127.0.0.1:9\n    models:\n      - name: gemini-embedding-2\n        alias: Gemini Embedding 2"
  );
  writeFileSync(CPA_MAU, cpaCum, { mode: 0o600 });
  try {
    await page.evaluate(() => { apiTab = 'embeddings'; navigate('apis'); });
    await page.waitForTimeout(1500);
    await page.evaluate(() => embScan());
    await page.waitForFunction(() => !document.getElementById('page-content').innerText.includes('Đang quét và gọi thử'),
      null, { timeout: 30000 }).catch(() => {});
    await page.waitForTimeout(2500);
    await page.evaluate(() => navigate('apis'));
    await page.waitForTimeout(2000);

    const cumTruoc = await page.evaluate(() => {
      const btn = document.querySelector('button[data-cluster-btn]');
      const tr = btn ? btn.closest('tr') : null;
      return { key: btn ? btn.dataset.clusterBtn : '', dong: tr ? tr.innerText : '' };
    });
    ok('PR3 cụm 5B: hai khoá cùng chữ ký gom thành 1 hàng cụm 2/2 khoá có nút Bung khoá',
       cumTruoc.key && /2\/2 khoá/.test(cumTruoc.dong), JSON.stringify(cumTruoc));

    await page.evaluate(k => clusterToggle(k), cumTruoc.key);
    await page.waitForTimeout(300);
    const cumBung = await page.evaluate(k => {
      const subs = [...document.querySelectorAll('tr.xp-sub-row')].filter(r => r.dataset.memberOf === k);
      return {
        soCon: subs.length,
        dangHien: subs.filter(r => r.offsetParent !== null).length,
        khongGanDataEmb: subs.every(r => !r.hasAttribute('data-emb')),
      };
    }, cumTruoc.key);
    ok('PR3 cụm 5B: bấm Bung khoá hiện 2 hàng thành viên và không gắn data-emb cấp 1',
       cumBung.soCon === 2 && cumBung.dangHien === 2 && cumBung.khongGanDataEmb, JSON.stringify(cumBung));

    // Tắt 1 khoá lẻ trong cụm
    await page.evaluate(k => {
      const sub = [...document.querySelectorAll('tr.xp-sub-row')].find(r => r.dataset.memberOf === k);
      const sp = sub && sub.querySelector('label.toggle span');
      if (sp) sp.click();
    }, cumTruoc.key);
    await page.waitForFunction(k => {
      const b = [...document.querySelectorAll('button[data-cluster-btn]')].find(x => x.dataset.clusterBtn === k);
      return !!(b && b.closest('tr') && /1\/2 khoá/.test(b.closest('tr').innerText));
    }, cumTruoc.key, { timeout: 15000 }).catch(() => {});
    const sauTat = await page.evaluate(k => {
      const btn = [...document.querySelectorAll('button[data-cluster-btn]')].find(b => b.dataset.clusterBtn === k);
      const tr = btn ? btn.closest('tr') : null;
      const subs = [...document.querySelectorAll('tr.xp-sub-row')].filter(r => r.dataset.memberOf === k);
      return {
        dong: tr ? tr.innerText : '',
        vanMo: subs.length === 2 && subs.every(r => r.offsetParent !== null),
        trangThai: subs.map(r => r.querySelector('label.toggle input').checked),
      };
    }, cumTruoc.key);
    ok('PR3 cụm 5B: tắt 1 khoá lẻ cập nhật thành 1/2 khoá và giữ cụm đang bung sau reload',
       /1\/2 khoá/.test(sauTat.dong) && sauTat.vanMo && sauTat.trangThai.filter(Boolean).length === 1,
       JSON.stringify(sauTat));

    await page.setViewportSize({ width: 430, height: 900 });
    await page.waitForTimeout(500);
    const tranCum = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    ok('PR3 màn hẹp 430px: bảng Embeddings khi cụm 5B đang bung không tràn ngang', tranCum <= 2, `(tràn ${tranCum}px)`);
    await page.setViewportSize({ width: 1600, height: 1100 });

    // Bật lại khoá lẻ vừa tắt
    await page.evaluate(k => {
      const sub = [...document.querySelectorAll('tr.xp-sub-row')].find(r => r.dataset.memberOf === k && !r.querySelector('label.toggle input').checked);
      const sp = sub && sub.querySelector('label.toggle span');
      if (sp) sp.click();
    }, cumTruoc.key);
    await page.waitForFunction(k => {
      const b = [...document.querySelectorAll('button[data-cluster-btn]')].find(x => x.dataset.clusterBtn === k);
      return !!(b && b.closest('tr') && /2\/2 khoá/.test(b.closest('tr').innerText));
    }, cumTruoc.key, { timeout: 15000 }).catch(() => {});
    const sauBat = await page.evaluate(k => {
      const btn = [...document.querySelectorAll('button[data-cluster-btn]')].find(b => b.dataset.clusterBtn === k);
      const tr = btn ? btn.closest('tr') : null;
      return tr ? tr.innerText : '';
    }, cumTruoc.key);
    ok('PR3 cụm 5B: bật lại khoá lẻ khôi phục thành 2/2 khoá', /2\/2 khoá/.test(sauBat), JSON.stringify(sauBat));
  } finally {
    writeFileSync(CPA_MAU, CPA_MAU_NOI_DUNG, { mode: 0o600 });
    await page.evaluate(() => embScan());
    await page.waitForFunction(() => !document.getElementById('page-content').innerText.includes('Đang quét và gọi thử'),
      null, { timeout: 30000 }).catch(() => {});
    await page.waitForTimeout(2000);
  }
}

await page.evaluate(() => apiTabPick('embeddings'));
await page.waitForTimeout(1500);
await page.evaluate(() => sysTabPick('portal'));

// ---------------------------------------------- trang log quản trị
await page.evaluate(() => navigate('logs'));
const veBangDau = await choBangLog(page);
await page.screenshot({ path: `${OUT}/01-log-quan-tri.png`, fullPage: false });

const cotLog = await page.$$eval('#log-rows table th', ths => ths.map(t => t.innerText.trim()));
console.log('cột bảng log:', JSON.stringify(cotLog));

/* HAI PHÉP KIỂM VỀ ĐỆM PHẢI TÌM ĐÚNG MỘT LƯỢT CÓ ĐỆM.
 *
 * Bản trước lấy dòng log ĐẦU TIÊN rồi đòi dòng ấy phải có đệm, nên chúng xanh
 * hay đỏ tuỳ dòng đầu của lần chạy đó, không tuỳ mã. Chúng đã đỏ đúng như vậy
 * ngay lần chạy sau khi có dữ liệu mới, trong khi màn hình không đổi gì. Một
 * phép kiểm nói dối theo cả hai chiều thì nó không canh được gì. */
const oTong = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('#log-rows table th')];
  const i = ths.findIndex(t => /tổng token/i.test(t.innerText));
  if (i < 0) return null;
  const rows = [...document.querySelectorAll('#log-rows table tbody tr')];
  /* HÀNG PHẢI CÓ TÁCH KHOẢN, rồi mới xét tới có đệm hay không.
   *
   * Bản trước lùi về rows[0] khi không thấy hàng có đệm, và hàng mới nhất trên
   * máy thật có thể là một lượt mà nhà cung cấp khai tổng mà không tách khoản.
   * Đo 2026-09-21: hai lần chạy liền nhau đều đỏ vì hàng đầu là 195.601 kèm
   * chữ "chưa tách khoản" — giao diện vẽ đúng, phép kiểm giòn theo dữ liệu, và
   * một lần đỏ oan làm người đọc bỏ qua lần đỏ thật. */
  /* "Có tách khoản" phải là CÓ SỐ KHÁC 0, không phải chỉ có ký tự mũi tên.
   *
   * Bản vá đầu của chốt này hỏi `includes('↓')` và nó chọn ngay một lượt tổng 0
   * token: hàng ấy vẽ "↓0 / ↑0" nên vẫn đủ mũi tên và dấu gạch chéo, chốt xanh
   * trên một hàng không nói gì. Cùng lớp lỗi giòn, chỉ đổi hình dạng. Khuôn
   * đúng lấy từ chốt bảng log của trang key, nơi nó được viết đúng từ đầu. */
  const coTach = r => /↓[\d.]*[1-9]|↑[\d.]*[1-9]/.test(r.children[i]?.innerText || '');
  const coDem = r => /đệm|đọc|ghi/.test(r.children[i]?.innerText || '');
  const tr = rows.filter(coTach).find(coDem) || rows.find(coTach) || rows[0];
  if (!tr) return null;
  const td = tr.children[i];
  return td ? { text: td.innerText, soDong: td.innerText.split('\n').filter(Boolean).length,
                coTach: coTach(tr),
                soHangTach: rows.filter(coTach).length,
                soHang: rows.length } : null;
});
ok('cột Tổng Token có mặt', oTong !== null, oTong ? '' : veBangDau || 'tiêu đề ' + JSON.stringify(cotLog));
if (oTong) {
  console.log('    nội dung:', JSON.stringify(oTong.text));
  ok('cột Tổng Token bố cục hai hàng', oTong.soDong >= 2, `(${oTong.soDong} hàng)`);
  /* Dòng tách khoản tìm theo NỘI DUNG, không theo chỉ số: ô này là flex nên
   * innerText tách mỗi item thành một dòng, và số dòng đổi theo lượt ấy có đệm
   * hay không. Lấy split[1] là để gate đổi nghĩa theo dữ liệu. */
  const cacDong = oTong.text.split('\n').filter(Boolean);
  const duoi = cacDong.find(d => d.includes('↓')) || cacDong[cacDong.length - 1] || '';
  if (!oTong.coTach) {
    console.log('    bỏ qua ba chốt hàng dưới: trong ' + oTong.soHang
      + ' hàng log của bản sao không hàng nào có tách khoản');
  } else {
  // Mũi tên xuống là token vào, mũi tên lên là token ra, dấu gạch chéo ở giữa.
  ok('hàng dưới có mũi tên vào ra và dấu gạch chéo',
     duoi.includes('↓') && duoi.includes('↑') && duoi.includes('/'),
     JSON.stringify(duoi));
  ok('hàng dưới ngắn, không bị đẩy dài ra', duoi.length <= 34,
     JSON.stringify(duoi) + ' dài ' + duoi.length);
  /* PHẦN ĐỆM KHÔNG CÒN Ở HÀNG DƯỚI. Người vận hành chốt đưa nó lên dòng trên, ngay sau
   * số Tổng token, vì nó là thứ đẩy hàng dưới dài ra: đo được 29 ký tự trong
   * một ô rộng 214px. */
  ok('hàng dưới KHÔNG còn phần đệm', !duoi.includes('↻') && !duoi.includes('('),
     JSON.stringify(duoi));
  }
  const tren = cacDong[0] || '';
  console.log('    dòng trên:', JSON.stringify(tren));
}

/* LƯỢT KHÔNG TÁCH KHOẢN PHẢI NÓI LÀ KHÔNG TÁCH, KHÔNG PHẢI ↓0 / ↑0.
 *
 * Đây là ca đã có trên máy thật và chưa ai canh: nhà cung cấp khai tổng mà mọi
 * khoản bằng 0. "↓0 / ↑0" đọc ra là "không vào không ra", còn sự thật là
 * "không biết tách" — hai câu khác nhau về một lượt đã thu tiền. */
/* HỎI NGƯỢC LẠI, vì hỏi thuận thì chốt tự bỏ qua đúng lúc cần nó nhất.
 *
 * Bản đầu đi tìm một hàng "tổng > 0 mà KHÔNG có ↓". Đột biến bắt mã vẽ ↓0 / ↑0
 * cho mọi lượt, nên không hàng nào còn khớp, và chốt in một dòng bỏ qua rồi
 * ngồi im - MÙ với đúng cái nó phải bắt. Nay nó đếm VI PHẠM: lượt có tổng
 * token mà hàng dưới đọc ra ↓0 / ↑0. Không có hàng nào để đếm cũng là xanh
 * đúng nghĩa, vì câu hỏi là "không lượt nào được vẽ sai".
 *
 * TRỪ ca hợp lệ: lượt mà mọi token là đệm đọc lại thì vào 0 ra 0 là SỰ THẬT,
 * và dòng trên của nó có phần đệm. Thiếu vế này là đỏ oan cho một lượt đúng. */
const oKhongTach = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')];
  const i = ths.findIndex(t => /tổng token/i.test(t.innerText));
  if (i < 0) return { khong: 'không thấy cột Tổng token' };
  const soCua = t => Number(String(t).replace(/[^\d]/g, '') || 0);
  const viPham = [];
  const dungCach = [];
  for (const tr of document.querySelectorAll('table tbody tr')) {
    const o = tr.children[i];
    if (!o) continue;
    const dong = o.innerText.split('\n').filter(Boolean);
    const tong = soCua(dong[0]);
    if (tong <= 0) continue;
    const tren = dong[0] || '';
    const duoi = dong.slice(1).join(' ');
    const coDem = /↻|đệm|đọc lại|ghi/.test(tren);
    if (/↓0(\D|$)/.test(duoi) && /↑0(\D|$)/.test(duoi) && !coDem) {
      viPham.push(o.innerText.replace(/\n/g, ' '));
    }
    if (duoi.includes('chưa tách khoản')) {
      dungCach.push({ text: o.innerText.replace(/\n/g, ' '),
                      title: (o.querySelector('.tok-br') || {}).title || '' });
    }
  }
  return { viPham, dungCach, soHang: document.querySelectorAll('table tbody tr').length };
});
if (oKhongTach.khong) {
  console.log('    bỏ qua chốt không tách khoản:', oKhongTach.khong);
} else {
  ok('không lượt nào có tổng token mà vẽ ↓0 / ↑0',
     oKhongTach.viPham.length === 0,
     oKhongTach.viPham.length
       ? oKhongTach.viPham.length + ' lượt: ' + JSON.stringify(oKhongTach.viPham.slice(0, 2))
       : 'soi ' + oKhongTach.soHang + ' hàng');
  if (!oKhongTach.dungCach.length) {
    console.log('    bỏ qua chốt chữ giải thích: bản sao không có lượt nào khai tổng mà thiếu khoản');
  } else {
    ok('lượt thiếu khoản có chữ giải thích khi trỏ vào',
       /không tách khoản/.test(oKhongTach.dungCach[0].title),
       JSON.stringify(oKhongTach.dungCach[0].title));
  }
}

/* HỎI TRỰC TIẾP HÀM VẼ, với lượt dựng sẵn.
 *
 * Hai chốt trên đi qua dữ liệu thật, và đo được rằng chúng KHÔNG chứng minh
 * được gì: bản sao có hàng "khai tổng mà thiếu khoản" hay không là tuỳ lượt
 * gần nhất trên máy đang phục vụ, nên một lần chạy đột biến rơi vào hôm không
 * có hàng nào là xanh oan. Shared.tokenBreakdown lộ ra sẵn, nên hỏi thẳng nó
 * ba lượt phủ đúng ba ranh giới. Chốt này không đổi nghĩa theo dữ liệu.
 *
 * Ranh giới giữa hai ca đầu là chỗ dễ sai nhất: cả hai đều có vào 0 và ra 0,
 * nhưng một cái là "không biết tách" còn một cái là "biết, và đúng là 0". */
const caVeToken = await page.evaluate(() => {
  if (!window.Shared || !window.Shared.tokenBreakdown) return { khong: 'không thấy Shared.tokenBreakdown' };
  const ve = l => {
    const d = document.createElement('div');
    d.innerHTML = window.Shared.tokenBreakdown(l);
    return { chu: d.textContent, title: (d.querySelector('[title]') || {}).title || '' };
  };
  return {
    thieuKhoan: ve({ total_tokens: 195601 }),
    toanDem: ve({ total_tokens: 100, cache_read: 100 }),
    binhThuong: ve({ uncached_input: 1917, output_tokens: 510, total_tokens: 2427 }),
  };
});
if (caVeToken.khong) {
  ok('hàm vẽ hàng dưới gọi được để soi từng ca', false, caVeToken.khong);
} else {
  ok('lượt khai tổng mà thiếu khoản thì NÓI là chưa tách, không vẽ số 0',
     caVeToken.thieuKhoan.chu.includes('chưa tách khoản') && !/↓|↑/.test(caVeToken.thieuKhoan.chu),
     JSON.stringify(caVeToken.thieuKhoan.chu));
  ok('lượt thiếu khoản có chữ giải thích khi trỏ vào',
     /không tách khoản/.test(caVeToken.thieuKhoan.title), JSON.stringify(caVeToken.thieuKhoan.title));
  /* Lượt mà mọi token là đệm đọc lại thì vào 0 ra 0 là SỰ THẬT, và nó phải
   * được vẽ ra số, không được mượn câu "chưa tách khoản". */
  ok('lượt toàn đệm đọc lại thì vẽ số 0 thật, không mượn câu chưa tách',
     /↓0/.test(caVeToken.toanDem.chu) && !caVeToken.toanDem.chu.includes('chưa tách khoản'),
     JSON.stringify(caVeToken.toanDem.chu));
  ok('lượt có tách khoản thì đọc ra đúng hai con số',
     caVeToken.binhThuong.chu.includes('1.917') && caVeToken.binhThuong.chu.includes('510'),
     JSON.stringify(caVeToken.binhThuong.chu));
}

/* Phần đệm: tìm ĐÚNG một lượt có đệm rồi mới hỏi, và nói rõ khi không có lượt
 * nào để hỏi, thay vì đỏ oan hoặc xanh oan. */
const oDem = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')];
  const i = ths.findIndex(t => /tổng token/i.test(t.innerText));
  if (i < 0) return { khong: 'không thấy cột Tổng token' };
  for (const tr of document.querySelectorAll('table tbody tr')){
    const o = tr.children[i];
    if (o && o.innerText.includes('↻')) {
      const dem = o.querySelector('.tok-head .tok-br');
      const tong = o.querySelector('.tok-head b');
      const duoi = o.querySelector('.two > small');
      const cs = dem ? getComputedStyle(dem) : null;
      /* Đo vị trí vẽ THẬT. innerText tách mỗi flex item thành một dòng dù
       * chúng vẽ chung một dòng, nên nó không trả lời được câu hỏi ở đây. */
      const rd = dem ? dem.getBoundingClientRect() : null;
      const rt = tong ? tong.getBoundingClientRect() : null;
      return { co: (tong ? tong.innerText : '') + ' ' + (dem ? dem.innerText : ''),
               duoi: duoi ? duoi.innerText : '',
               title: (dem || {}).title || '',
               demTrongDongTren: !!dem,
               cungMotDong: !!(rd && rt) && rd.top < rt.bottom && rt.top < rd.bottom,
               demBenPhai: !!(rd && rt) && rd.left >= rt.right - 1,
               demLaSmall: dem ? dem.tagName === 'SMALL' : false,
               mau: cs ? cs.color : '', dam: cs ? cs.fontWeight : '' };
    }
  }
  return { khong: 'không lượt nào trong trang này có đệm đọc lại' };
});
if (oDem.khong) {
  console.log('    trong trang này không có lượt nào có đệm:', oDem.khong);
} else {
  console.log('    lượt có đệm, dòng trên:', JSON.stringify(oDem.co),
              '· dòng dưới:', JSON.stringify(oDem.duoi), '· title:', JSON.stringify(oDem.title));
  ok('phần đệm của một lượt thật nằm ở DÒNG TRÊN, trong ngoặc với mũi tên vòng',
     oDem.demTrongDongTren && /\(.*↻.*\)/.test(oDem.co), JSON.stringify(oDem.co));
  ok('số tổng và phần đệm VẼ CHUNG một dòng',
     oDem.cungMotDong, 'chồng dọc: ' + oDem.cungMotDong);
  ok('phần đệm vẽ BÊN PHẢI số tổng',
     oDem.demBenPhai, 'bên phải: ' + oDem.demBenPhai);
  /* Người vận hành chốt: giữ nguyên màu và độ dày chữ. Thứ quyết định hai điều ấy là lớp
   * `.two small`, nên phần đệm phải còn là một <small> nằm trong .two, không
   * được nhập vào <b> của số tổng. */
  ok('phần đệm giữ nguyên màu và độ dày, tức vẫn là <small> của .two',
     oDem.demLaSmall && Number(oDem.dam) <= 500,
     'thẻ ' + (oDem.demLaSmall ? 'SMALL' : 'khác') + ', màu ' + oDem.mau + ', độ dày ' + oDem.dam);
  ok('dòng dưới của lượt có đệm chỉ còn vào và ra',
     !oDem.duoi.includes('↻') && !oDem.duoi.includes('('), JSON.stringify(oDem.duoi));
}

/* VÀ CANH THẲNG HÀM VẼ, KHÔNG PHỤ THUỘC DỮ LIỆU.
 *
 * Phần đệm là phần thưa nhất trong sổ: trên toàn hệ chỉ ba lượt từng bắt được
 * đệm ghi. Một chốt chỉ hỏi được khi trang đầu tình cờ có đệm là một chốt gần
 * như luôn bỏ qua, và bốn đợt trước nó đã vừa bỏ qua vừa đỏ oan. Nên hỏi thẳng
 * hàm vẽ với những lượt dựng sẵn: nó vẫn là mã thật của trang, chạy trong
 * chính trình duyệt ấy. */
const veThu = await page.evaluate(() => {
  const g = (o) => tokenBreakdown(o);
  const d = (o) => tokenDem(o);
  return {
    khongDem:  g({uncached_input: 45262, output_tokens: 44}),
    coDocLai:  g({uncached_input: 45262, output_tokens: 44, cache_read: 65536}),
    coCaHai:   g({uncached_input: 45262, output_tokens: 44, cache_read: 12000, cache_write: 65536}),
    coSuyLuan: g({uncached_input: 100, output_tokens: 40, reasoning_tokens: 2}),
    demKhong:  d({uncached_input: 45262, output_tokens: 44}),
    demDocLai: d({uncached_input: 45262, output_tokens: 44, cache_read: 65536}),
    demCaHai:  d({uncached_input: 45262, output_tokens: 44, cache_read: 12000, cache_write: 65536}),
  };
});
const chuTran = html => html.replace(/<[^>]+>/g, '');
console.log('    vẽ thử:', JSON.stringify(Object.fromEntries(
  Object.entries(veThu).map(([k, v]) => [k, chuTran(v)]))));

ok('hàng dưới không bao giờ có ngoặc, dù lượt ấy có đệm',
   [veThu.khongDem, veThu.coDocLai, veThu.coCaHai, veThu.coSuyLuan]
     .every(v => !/[()↻]/.test(chuTran(v))),
   JSON.stringify([veThu.coDocLai, veThu.coCaHai].map(chuTran)));
ok('không có đệm thì phần đệm là chuỗi RỖNG, không phải ngoặc rỗng',
   veThu.demKhong === '', JSON.stringify(veThu.demKhong));
ok('có đệm đọc lại thì hiện mũi tên vòng trong ngoặc, số ĐÃ RÚT GỌN',
   /^\(↻66k\)$/.test(chuTran(veThu.demDocLai)), chuTran(veThu.demDocLai));
ok('có cả đệm ghi thì tách riêng bằng dấu cộng',
   /^\(↻12k \+66k\)$/.test(chuTran(veThu.demCaHai)), chuTran(veThu.demCaHai));
ok('phần đệm vẽ bằng thẻ small để giữ màu và độ dày của .two small',
   /^<small /.test(veThu.demCaHai), veThu.demCaHai.slice(0, 40));

/* LƯỢT ĐẾM TOKEN: ô Kết quả nói kết quả của phép đếm, ở cả hai trang.
 *
 * Bản trước chốt lượt đếm ngay ở cửa vào nên ô chỉ nói "Đếm token", kể cả khi
 * máy chủ trả 8.538 token hay trả lỗi. Hỏi thẳng resultCell của mỗi trang với
 * lượt dựng sẵn ở mọi nhánh (không phụ thuộc dữ liệu), rồi đối chiếu bảng log
 * thật của bản sao với chính API của nó. */
const LUOT_DEM_THU = {
  coSo: {kind: 'count', finalized_at: 1, outcome: 'ok', count_tokens: 8538},
  khongSo: {kind: 'count', finalized_at: 1, outcome: 'ok', count_tokens: null},
  loi: {kind: 'count', finalized_at: 1, outcome: 'failed', error_code: 'upstream_rejected', http_status: 400},
  huy: {kind: 'count', finalized_at: 1, outcome: 'failed', error_code: 'client_canceled', http_status: 0},
  dangDem: {kind: 'count', finalized_at: null, outcome: ''},
};
const MUON_DEM = {coSo: 'Đếm token · 8.538 token', khongSo: 'Đếm token',
  loi: 'Đếm token · lỗi 400', huy: 'Đếm token · đã huỷ', dangDem: 'Đang đếm'};
const nhanDemMuon = l => l.finalized_at == null ? 'Đang đếm'
  : l.outcome === 'ok' ? (l.count_tokens == null ? 'Đếm token' : 'Đếm token · ' + Number(l.count_tokens).toLocaleString('vi-VN') + ' token')
  : l.error_code === 'client_canceled' ? 'Đếm token · đã huỷ'
  : 'Đếm token · lỗi' + (l.http_status ? ' ' + l.http_status : '');
const veDem = pg => pg.evaluate(ca => Object.fromEntries(Object.entries(ca).map(([k, l]) => {
  const d = document.createElement('div');
  d.innerHTML = resultCell(l);
  return [k, d.textContent.trim()];
})), LUOT_DEM_THU);
const demQT = await veDem(page);
ok('trang quản trị: ô Kết quả của lượt đếm nói đúng kết quả ở mọi nhánh',
   Object.keys(MUON_DEM).every(k => demQT[k] === MUON_DEM[k]), JSON.stringify(demQT));

/* MÃ REQUEST: hiện 8 ký tự CUỐI ở cả hai trang.
 *
 * Cùng quy ước với log của CPA. Mã thử là hai UUIDv7 chung đầu, dạng của
 * trace_id từ CPA 8.0.29 (request_id của plugin vẫn là UUIDv4): hiện 8 ký tự
 * đầu thì hai mã in y hệt nhau. Hỏi thẳng hàm vẽ cột của mỗi trang, rồi đối
 * chiếu bảng log thật với chính API của nó. */
const MA_THU = ['019a1f2e-7b3c-7d4e-8f50-61a2b3c4d5e6', '019a1f2e-7b3d-7a11-9b22-0c3d4e5f6a7b'];
const veMa = pg => pg.evaluate(ma => ma.map(id => {
  const d = document.createElement('div');
  d.innerHTML = LOG_COLS.find(c => c.id === 'rid').render({request_id: id});
  return d.textContent.trim();
}), MA_THU);
const maMuon = id => '…' + id.slice(-8);
const maQT = await veMa(page);
ok('trang quản trị: cột Request ID hiện 8 ký tự cuối, hai mã chung đầu vẫn khác nhau',
   maQT[0] === maMuon(MA_THU[0]) && maQT[1] === maMuon(MA_THU[1]) && maQT[0] !== maQT[1], JSON.stringify(maQT));
/* Cột Request ID KHÔNG nằm trong bộ cột mặc định của trang Log: bật nó lên
 * cho lượt đối chiếu này rồi trả bộ cột về như cũ. */
const cotCu = await page.evaluate(() => {
  const cu = store.get('cols.log', null);
  store.set('cols.log', PRESETS.log.concat('rid'));
  return cu;
});
await page.evaluate(() => openLogs({}));
const veMaThat = await choBangLog(page);
const maThat = await page.evaluate(async () => {
  const r = await apiGet('/logs?limit=50');
  const ths = [...document.querySelectorAll('#log-rows table thead th')];
  const i = ths.findIndex(t => /^request id$/i.test(t.innerText.trim()));
  const o = [...document.querySelectorAll('#log-rows table tbody tr')].map(tr => tr.children[i] ? tr.children[i].innerText.trim() : null);
  return { ids: (r.logs || []).map(l => l.request_id), cot: i, o };
});
await page.evaluate(cu => store.set('cols.log', cu), cotCu);
const maLech = maThat.o.map((c, k) => [maMuon(maThat.ids[k] || ''), c]).filter(([m, c]) => m !== c);
ok('bảng log thật: cột Request ID của từng hàng là 8 ký tự cuối của mã trong API',
   maThat.cot >= 0 && maThat.o.length > 0 && maThat.o.length <= maThat.ids.length && maLech.length === 0,
   veMaThat || JSON.stringify(maLech.slice(0, 3)) + ' · ' + maThat.o.length + '/' + maThat.ids.length + ' hàng');

await page.evaluate(() => openLogs({kind: 'count'}));
const veDemThat = await choBangLog(page);
const demThat = await page.evaluate(async () => {
  const r = await apiGet('/logs?kind=count&limit=50');
  const ths = [...document.querySelectorAll('#log-rows table thead th')];
  const i = ths.findIndex(t => /^kết quả$/i.test(t.innerText.trim()));
  const o = [...document.querySelectorAll('#log-rows table tbody tr')].map(tr => tr.children[i] ? tr.children[i].innerText.trim() : null);
  return { api: (r.logs || []).map(l => ({finalized_at: l.finalized_at, outcome: l.outcome,
             error_code: l.error_code, http_status: l.http_status, count_tokens: l.count_tokens})),
           cot: i, o };
});
const demLech = demThat.api.map((l, k) => [nhanDemMuon(l), demThat.o[k]]).filter(([m, c]) => m !== c);
console.log('    lượt đếm trong bản sao:', demThat.api.length,
            '· có số:', demThat.api.filter(l => l.count_tokens != null).length,
            '· lỗi:', demThat.api.filter(l => l.outcome && l.outcome !== 'ok').length);
if (demThat.api.length === 0) {
  console.log('    bản sao không có lượt đếm nào, bỏ phần đối chiếu bảng thật');
} else {
  ok('bảng log thật: ô Kết quả của từng lượt đếm khớp API của nó',
     demThat.cot >= 0 && demThat.o.length === demThat.api.length && demLech.length === 0,
     veDemThat || JSON.stringify(demLech.slice(0, 3)) + ' · ' + demThat.o.length + '/' + demThat.api.length + ' hàng');
}
await page.screenshot({ path: `${OUT}/01b-log-luot-dem.png`, fullPage: false });
await page.evaluate(() => openLogs({}));
const veBangVao = await choBangLog(page);

/* PHÉP RÚT GỌN, hỏi thẳng hàm, CẢ HAI đường.
 *
 * Đường dễ hỏng nhất là đường CŨ: fmtK đang phục vụ nhãn trục biểu đồ và ô tóm
 * tắt token, nên thêm một tham số vào nó rất dễ đổi luôn những chỗ ấy. Vì vậy
 * chốt đầu tiên hỏi rằng bỏ trống tham số vẫn ra đúng con số cũ. */
const rutGon = await page.evaluate(() => {
  const mau = [999, 1500, 9999, 12000, 65536, 226816, 243328, 1234567];
  return { cu: mau.map(n => [n, fmtK(n)]), nhan: mau.map(n => [n, fmtK(n, 0)]) };
});
console.log('    fmtK cũ  :', JSON.stringify(rutGon.cu));
console.log('    fmtK nhãn:', JSON.stringify(rutGon.nhan));
const muonCu = {999: '999', 1500: '1.500', 9999: '9.999', 12000: '12k',
  65536: '65,5k', 226816: '226,8k', 243328: '243,3k', 1234567: '1,23M'};
const muonNhan = {999: '999', 1500: '1.500', 9999: '9.999', 12000: '12k',
  65536: '66k', 226816: '227k', 243328: '243k', 1234567: '1M'};
ok('bỏ trống tham số thì fmtK giữ NGUYÊN hành vi cũ',
   rutGon.cu.every(([n, v]) => v === muonCu[n]),
   JSON.stringify(rutGon.cu.filter(([n, v]) => v !== muonCu[n])));
ok('truyền 0 thì fmtK bỏ số lẻ, 243.328 thành 243k',
   rutGon.nhan.every(([n, v]) => v === muonNhan[n]),
   JSON.stringify(rutGon.nhan.filter(([n, v]) => v !== muonNhan[n])));
ok('nhãn đệm rút gọn không dài quá 6 ký tự',
   rutGon.nhan.every(([n, v]) => n < 1e4 || v.length <= 6),
   JSON.stringify(rutGon.nhan.filter(([n, v]) => n >= 1e4 && v.length > 6)));
ok('token suy luận cộng vào chiều ra',
   /↑42\b/.test(chuTran(veThu.coSuyLuan)), chuTran(veThu.coSuyLuan));
ok('mọi hàng dưới đều có chữ giải thích trong title',
   [veThu.khongDem, veThu.coDocLai, veThu.coCaHai, veThu.coSuyLuan]
     .every(v => /title="Vào [^"]*Ra /.test(v)),
   JSON.stringify(veThu.coCaHai));
ok('phần đệm cũng có chữ giải thích trong title',
   /title="Đệm dùng lại [^"]*Đệm ghi mới /.test(veThu.demCaHai),
   JSON.stringify(veThu.demCaHai));
/* Và không hình dạng nào được dài tới mức bị .two small cắt mất chữ: lớp ấy có
 * max-width 200px với text-overflow ellipsis, tức đúng cái người vận hành đã thấy bị cắt. */
ok('không hình dạng nào dài quá trần bị cắt',
   Object.values(veThu).every(v => chuTran(v).length <= 34),
   JSON.stringify(Object.values(veThu).map(v => chuTran(v).length)));
/* Và hàng dưới nay phải NGẮN HƠN HẲN, vì phần đệm đã rời khỏi nó. Trần 20 ký
 * tự: "↓45.262 / ↑44" là 13, còn bản cũ có đệm là 29. */
ok('hàng dưới ngắn hơn hẳn sau khi phần đệm rời đi',
   [veThu.khongDem, veThu.coDocLai, veThu.coCaHai, veThu.coSuyLuan]
     .every(v => chuTran(v).length <= 20),
   JSON.stringify([veThu.coDocLai, veThu.coCaHai].map(v => chuTran(v).length)));

/* CỘT VÀO phải viết phần đệm CÙNG MỘT KIỂU với cột Tổng token.
 *
 * Người vận hành chỉ ra: cột này vẫn dịch thành "gồm 6.528 đệm" trong khi cột bên cạnh đã
 * dùng dấu ↻. Hai dòng mã giống hệt nhau ở hai tệp, và lần sửa cột kia
 * không tìm chỗ nào khác cũng vẽ phần đệm. */
const oVao = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('#log-rows table thead th')];
  const i = ths.findIndex(t => t.innerText.trim().toLowerCase() === 'vào');
  if (i < 0) return { thieu: ths.map(t => t.innerText.trim()), boCot: colsFor('log') };
  const tr = [...document.querySelectorAll('#log-rows table tbody tr')]
    .find(r => (r.children[i] || {}).innerText && /↻|đệm/.test(r.children[i].innerText));
  if (!tr) return { boQua: 'không hàng nào trong trang có đệm' };
  return { chu: tr.children[i].innerText.replace(/\n/g, ' ') };
});
ok('cột Vào có mặt', !oVao.thieu, oVao.thieu
  ? veBangVao || 'tiêu đề ' + JSON.stringify(oVao.thieu) + ' · bộ cột ' + JSON.stringify(oVao.boCot) : '');
if (oVao.boQua) console.log('    bỏ qua chốt cột Vào:', oVao.boQua);
else if (oVao.chu) {
  console.log('    ô cột Vào:', JSON.stringify(oVao.chu));
  ok('cột Vào viết phần đệm bằng dấu ↻', oVao.chu.includes('↻'), JSON.stringify(oVao.chu));
  ok('cột Vào KHÔNG còn dịch phần đệm ra chữ', !/đệm/.test(oVao.chu), JSON.stringify(oVao.chu));
}

/* LƯỢT CŨ CỦA TRANG LOG KHÔNG ĐÈ BỘ LỌC MỚI. Giữ lượt /logs không lọc 3 giây,
 * mở trang Log rồi chuyển ngay sang Đếm token. Bản trước chỉ so tên trang nên
 * lượt chậm về sau đè bảng (đo 2026-10-19: bảng Đếm token hiện 50 hàng chat), và
 * lượt chậm mà lỗi thì phủ "Không tải được trang" lên bảng đang đúng. */
const giuLogChat = u => u.pathname.endsWith('/manager-key-pro/logs') && !u.searchParams.get('kind');
const luotLogCu = async traLoi => {
  await page.route(giuLogChat, async r => {
    await new Promise(f => setTimeout(f, 3000));
    await (traLoi ? r.fulfill(traLoi) : r.continue()).catch(() => {});
  });
  const conTruoc = conLoi.length;
  await canhLoi(page, '#page-content > .note.bad');
  await page.evaluate(() => { openLogs({}); openLogs({kind: 'count'}); });
  const ve = await choBangLog(page);
  await page.waitForTimeout(4000);
  // Trả lời 500 là CỐ Ý và trình duyệt ghi nó vào console: bỏ đúng những dòng
  // ấy, để phép "không có lỗi console" ở cuối vẫn bắt mọi lỗi khác.
  if (traLoi) for (let i = conLoi.length - 1; i >= conTruoc; i--) if (/status of 500/.test(conLoi[i])) conLoi.splice(i, 1);
  const kq = await page.evaluate(() => {
    const ths = [...document.querySelectorAll('#log-rows table thead th')];
    const i = ths.findIndex(t => /^kết quả$/i.test(t.innerText.trim()));
    const o = [...document.querySelectorAll('#log-rows table tbody tr')].filter(tr => !tr.querySelector('td.empty'))
      .map(tr => ((tr.children[i] || {}).innerText || '').trim());
    return { boLoc: logState.kind, cot: i, hang: o.length,
      khongPhaiDem: o.filter(t => !/^(Đếm token|Đang đếm)/.test(t)).slice(0, 3) };
  });
  await page.unroute(giuLogChat);
  return { ve, ...kq, loi: await docLoi(page) };
};
const logCu = await luotLogCu(null);
ok('lượt cũ của trang Log không đè bảng của bộ lọc mới',
   !logCu.ve && logCu.boLoc === 'count' && logCu.cot >= 0 && !logCu.loi && logCu.khongPhaiDem.length === 0, JSON.stringify(logCu));
const logCuLoi = await luotLogCu({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'lượt cũ hỏng' }) });
ok('lượt cũ hỏng không phủ thông báo lỗi lên bảng của bộ lọc mới',
   !logCuLoi.ve && logCuLoi.cot >= 0 && !logCuLoi.loi && logCuLoi.khongPhaiDem.length === 0, JSON.stringify(logCuLoi));
await page.evaluate(() => openLogs({}));
await choBangLog(page);

// ---------------------------------------------- modal chi tiết log
/* Mở chi tiết của một lượt ĐÃ CHỐT: lượt đang chạy chưa có số nào để đối chiếu,
 * nên bảng ba nguồn của nó không nói được gì và hai câu mới không có căn cứ. */
const chonChiTiet = await page.evaluate(async () => {
  const r = await apiGet('/logs?limit=200');
  const cand = (r.logs || []).filter(x => Number(x.total_tokens || 0) > 0);
  /* ƯU TIÊN dòng CÓ ghi chú trong sổ: hàng canh luật viết hoa đọc đúng những
   * đoạn ấy, và trên một dòng không ghi chú nó sẽ xanh mà không đo gì. */
  for (const l of cand.slice(0, 15)) {
    const d = await apiGet('/logs/attempts?request_id=' + encodeURIComponent(l.request_id));
    if ((d.settlements || []).some(x => x.token_note)) return {rid: l.request_id, note: true};
  }
  return {rid: cand.length ? cand[0].request_id : '', note: false};
});
const ridChiTiet = chonChiTiet.rid;
if (!chonChiTiet.note) console.log('BỎ QUA  luật viết hoa ghi chú: 15 dòng đầu không dòng nào có ghi chú trong sổ');
if (ridChiTiet) await page.evaluate(id => logDetail(id), ridChiTiet);
else await page.evaluate(() => document.querySelector('table tbody tr')?.click());
await page.waitForTimeout(2500);
await page.screenshot({ path: `${OUT}/02-modal-chi-tiet.png` });
const modal = await page.evaluate(() => document.body.innerText);
if (ridChiTiet) {
  const dauModal = await page.evaluate(() => (document.querySelector('.dialog-head h2') || {}).innerText || '');
  ok('tiêu đề modal chi tiết mang 8 ký tự cuối của mã request',
     dauModal.trim() === 'Request ' + maMuon(ridChiTiet), JSON.stringify(dauModal));
}
ok('modal có bảng ba nguồn so chéo', /Ba nguồn so chéo/i.test(modal));
/* CHỐT NÀY ĐÃ ĐỔI NGHĨA, và nó là ví dụ một phép kiểm khoá đúng cái sai.
 *
 * Bản trước đòi modal nói "KHÔNG chia được ra đệm", vì lúc ấy đường tự đếm thật
 * sự chỉ có một cục tổng. Nhưng chính điều đó là lỗ: một lời khai cộng phần đệm
 * hai lần lệch đúng bằng phần đệm ấy, nên phép so theo tổng gọi nó là "lệch
 * 50%" mà không nói được lệch ở đâu, và 5 lượt trên bản đang phục vụ tính ra
 * không đồng nào. Nay phép đếm thân chia được phần xin đệm, nên câu ấy thành
 * câu SAI và chốt phải đòi điều ngược lại. */
ok('modal KHÔNG còn nói là không chia được ra đệm', !/KHÔNG chia được ra đệm/i.test(modal));
/* ĐƯỜNG TỰ ĐẾM PHẢI HIỆN PHẦN ĐỆM, LẤY TỪ LỜI KHAI.
 *
 * Chốt này đã đổi nghĩa HAI LẦN, và cả hai lần đều vì một con số sai bị đóng
 * đinh thành kỳ vọng. Bản đầu trừ một phần đệm ĐOÁN theo vị trí điểm cắt, và
 * trên thân thật điểm cắt nằm ở 84 tới 87 phần trăm nên một lượt 1,88 triệu ký
 * tự hiện ra "vào 86 token". Bản sau bỏ hẳn phép đoán ấy và để cột đệm là một
 * dấu gạch, tức đọc ra "không có đệm" trong khi phản hồi khai rõ có.
 *
 * Bản này đúng: phần đệm không đếm được bằng ký tự nên NHẬN từ lời khai, rồi
 * TRỪ khỏi phần tươi để tổng vẫn đúng bằng tổng tự đếm mà ba khoản không chồng
 * nhau. Đo được 118 trên 118 cặp lấy từ phản hồi đều có mặt trong sổ.
 *
 * ĐO BẰNG Ô SỐ, KHÔNG BẰNG CÂU CHỮ: chốt cũ chỉ soi một câu trong phụ đề, nên
 * nó xanh dù các ô hiện số gì. */
const oDemTuDem = await page.evaluate(async () => {
  closeAllDialogs();
  const r = await apiGet('/logs?limit=200');
  const l = (r.logs || []).find(x => Number(x.cache_read || 0) > 0
    && Number(x.est_input || 0) > Number(x.cache_read || 0));
  if (!l) return {boQua: 'không dòng nào trong 200 dòng đầu có đệm đọc'};
  await logDetail(l.request_id);
  await new Promise(f => setTimeout(f, 1200));
  /* TÌM BẢNG THEO HÀNG CỦA NÓ, không theo tiêu đề cột. Bản đầu bắt bảng đầu
   * tiên có cột "Đọc cache", và đó là một bảng khác, nên nó báo không thấy
   * hàng nào trong khi bảng cần tìm vẫn ở đó. */
  const hangCua = t => [...t.querySelectorAll('tbody tr')]
    .find(tr => tr.cells[0] && tr.cells[0].innerText.includes('Plugin đếm'));
  const bang = [...document.querySelectorAll('.dialog-body table')].find(hangCua);
  if (!bang) return {boQua: 'không thấy bảng có hàng Plugin đếm'};
  const so = t => Number(String(t || '').replace(/[^0-9]/g, '') || -1);
  const tuDem = hangCua(bang);
  const khai = [...bang.querySelectorAll('tbody tr')]
    .find(tr => tr.cells[0] && tr.cells[0].innerText.includes('Nhà cung cấp khai'));
  if (!khai) return {boQua: 'không thấy hàng lời khai'};
  return {
    demKhai: so(khai.cells[2].innerText),
    demTuDem: so(tuDem.cells[2].innerText),
    vaoTuDem: so(tuDem.cells[1].innerText),
    estInput: Number(l.est_input), cacheRead: Number(l.cache_read),
    cacheWrite: Number(l.cache_write || 0),
  };
});
if (oDemTuDem.boQua) {
  console.log('BỎ QUA  ô đệm của đường tự đếm: ' + oDemTuDem.boQua);
} else {
  ok('hàng tự đếm hiện phần đệm bằng đúng con số lời khai',
     oDemTuDem.demTuDem === oDemTuDem.demKhai && oDemTuDem.demTuDem > 0,
     JSON.stringify(oDemTuDem));
  ok('cột vào của hàng tự đếm đã trừ phần đệm',
     oDemTuDem.vaoTuDem === Math.max(0,
       oDemTuDem.estInput - oDemTuDem.cacheRead - oDemTuDem.cacheWrite),
     JSON.stringify(oDemTuDem));
}
/* TRẢ MODAL VỀ ĐÚNG TRẠNG THÁI BAN ĐẦU: đúng MỘT lớp phủ, của chính lượt mà
 * các phép kiểm dưới đây đang nói tới. Bản đầu xếp thêm lớp phủ mà chỉ có một
 * lần Escape ở cuối, nên hộp thoại gói sau đó không bấm được và hai phép kiểm
 * của nó đỏ oan; bản sau đóng sạch, và các phép kiểm nhãn hàng ngay dưới mất
 * chỗ để đọc. */
await page.evaluate(id => { closeAllDialogs(); if (id) logDetail(id); }, ridChiTiet);
await page.waitForTimeout(1500);
/* TỶ LỆ NẰM TRONG NHÃN HÀNG "Plugin đếm", không thành đoạn văn dưới bảng.
 * Không có nó thì "Lệch 40%" là một lời phán không căn cứ: người đọc không
 * biết con số ước lượng chia cho bao nhiêu. */
const nhanDem = await page.evaluate(() => {
  const h = [...document.querySelectorAll('.dialog-body tr')]
    .find(r => /Plugin đếm/.test(r.innerText));
  return h ? h.innerText.replace(/\s+/g, ' ') : '';
});
ok('nhãn hàng Plugin đếm nói rõ tỷ lệ đã chia',
   /Ký tự chia/.test(nhanDem) && /[\d,]+ vào/.test(nhanDem) && /[\d,]+ ra/.test(nhanDem),
   nhanDem.slice(0, 160) || '(không thấy hàng)');
/* Và nó phải nói NGUỒN của tỷ lệ, tức bậc nào trong thang lùi. */
ok('nhãn tỷ lệ nói rõ nguồn của nó',
   /trung vị của|trung vị toàn hệ|mặc định dựng trong mã/i.test(nhanDem));
/* Và KHÔNG được quay lại dạng đoạn văn: modal này đã dài, hai đoạn ấy nói
 * đúng những điều nhãn hàng và ghi chú trong sổ đã nói. */
ok('modal không còn đoạn văn tỷ lệ và đoạn văn đệm',
   !/Plugin đếm chia theo tỷ lệ/.test(modal) && !/Thân request CÓ xin đệm/.test(modal));
/* LUẬT VIẾT HOA ĐẦU DÒNG. Chuỗi trong sổ là các mệnh đề viết thường ghép bằng
 * "; ", nên chỗ hiện nó ra phải viết hoa chữ đầu. Ghi chú nằm ở cột cuối của
 * bảng dòng chốt tiền: bản trước chỉ in ghi chú của dòng đầu thành một đoạn. */
const ghiChu = await page.evaluate(() => {
  const bang = [...document.querySelectorAll('.dialog-body table')]
    .find(t => [...t.querySelectorAll('th')].some(h => h.innerText.trim().toLowerCase() === 'ghi chú'));
  return bang ? [...bang.querySelectorAll('tbody tr')].map(r => r.cells[r.cells.length - 1].innerText.trim())
    .filter(t => t && t !== '-') : [];
});
if (chonChiTiet.note) {
  ok('ghi chú trong modal viết hoa đầu dòng',
     ghiChu.length > 0 && ghiChu.every(t => !t || t[0] === t[0].toLocaleUpperCase('vi')),
     ghiChu.map(t => t.slice(0, 60)).join(' | ') || '(dòng có ghi chú mà modal không hiện)');
}
await page.keyboard.press('Escape');
await page.waitForTimeout(800);

// ---------------------------------------------- modal: một nguồn cho tiền và kết quả
/* Người vận hành chỉ ra modal của một request thật: request "Thất bại", lượt gọi duy nhất
 * "Thành công", chi phí $0,043836 mà cột Chi phí của lượt gọi toàn $0, lý do
 * thu nằm ở dòng chốt thứ hai mà modal không hiện, và chữ "Gửi nhà cung cấp"
 * đứng trước tên model thật. Mọi phép kiểm dưới đây đọc CHỮ ĐÃ VẼ: lỗi cũ nằm
 * ở chỗ trang tự suy từ JSON, nên soi JSON không bắt được nó. */
const motNguon = await page.evaluate(async () => {
  const tim = async (q, dk) => ((await apiGet('/logs?limit=500' + q)).logs || []).find(dk);
  const ca = {
    streamCanceled: await tim('&outcome=canceled', l => Number(l.cost_micro) > 0),
    khongBanGhi: await tim('', l => l.auth_id && l.finalized_at && !Number(l.attempt_count)),
    chuoi: await tim('', l => l.model_requested && l.model_resolved && l.model_requested !== l.model_resolved),
    tenGuiDi: await tim('', l => l.sent_model && l.sent_model !== l.model_resolved),
    thanhCong: await tim('&outcome=ok', l => Number(l.cost_micro) > 0 && l.host_match === 'trace_id'),
  };
  const micro = t => { const m = String(t).match(/\$([\d.,]+)/); return m ? Math.round(Number(m[1].replace(/\./g, '').replace(',', '.')) * 1e6) : 0; };
  const doc = async l => {
    closeAllDialogs();
    await logDetail(l.request_id);
    await new Promise(f => setTimeout(f, 900));
    const body = document.querySelector('.dialog-body');
    if (!body) return {loi: 'không mở được modal'};
    const kv = ten => { const d = [...body.querySelectorAll('.kv > div')].find(x => (x.querySelector('label') || {}).textContent === ten); return d || null; };
    const bangLuot = [...body.querySelectorAll('table')].find(t => [...t.querySelectorAll('th')].some(h => /thứ tự/i.test(h.innerText)));
    const tieuDe = bangLuot ? [...bangLuot.querySelectorAll('th')].map(h => h.innerText.trim().toLowerCase()) : [];
    const iTien = tieuDe.indexOf('chi phí'), iKq = tieuDe.indexOf('kết quả');
    const hang = bangLuot ? [...bangLuot.querySelectorAll('tbody tr')].filter(r => !r.classList.contains('sub') && r.cells.length === tieuDe.length) : [];
    const host = [...body.querySelectorAll('tr')].find(r => /Host CPA báo/.test(r.innerText));
    const kqRequest = kv('Kết quả');
    return {
      rid: l.request_id.slice(-8), outcome: l.outcome, hostMatch: l.host_match,
      chiPhi: micro((kv('Chi phí') || {}).innerText || ''),
      tongLuot: hang.reduce((s, r) => s + micro(r.cells[iTien].innerText), 0), soHang: hang.length,
      kqLuot: hang.map(r => r.cells[iKq].innerText.trim()),
      coVanThu: !!kqRequest && /Vẫn thu/.test(kqRequest.innerText),
      // Ô giá trị là span ngay sau nhãn; dòng đầu của cả khối là chính nhãn.
      kqChu: kqRequest ? (kqRequest.querySelector('span') || kqRequest).innerText.split('\n')[0].trim() : '',
      khongBanGhi: /Máy chủ không gửi bản ghi cho lượt gọi này/.test(body.innerText),
      modelChuoi: !!(kv('Model') && kv('Model').querySelector('.mchain .mc-sub svg')),
      nhanHost: host ? host.cells[0].innerText.replace(/\s+/g, ' ') : '',
      chuCu: /Gửi nhà cung cấp|Đã yêu cầu|Cùng trace/.test(body.innerText),
    };
  };
  const out = {};
  for (const [k, l] of Object.entries(ca)) out[k] = l ? await doc(l) : null;
  closeAllDialogs();
  return out;
});
for (const [k, v] of Object.entries(motNguon)) {
  if (!v) { console.log(`BỎ QUA  modal ca ${k}: bản sao không có request nào như vậy`); continue; }
  console.log(`    modal ca ${k}:`, JSON.stringify(v));
  /* Số từ 1 credit trở lên hiện bốn chữ số lẻ, tức mỗi ô lệch tối đa 50 micro
   * vì làm tròn; phép so cho đúng chừng ấy chứ không hơn. */
  ok(`modal ${k}: tiền các lượt gọi cộng lại bằng chi phí request`,
     (v.soHang > 0 || v.chiPhi === 0) && Math.abs(v.chiPhi - v.tongLuot) <= 50 * (v.soHang + 1), `${v.tongLuot} so với ${v.chiPhi}`);
  ok(`modal ${k}: không còn chữ ghép thay icon và không còn Cùng trace`, !v.chuCu);
  ok(`modal ${k}: nhãn hàng Host CPA báo không còn viết cứng`,
     v.hostMatch === 'auth_id' || !/Ghép theo key \+ credential \+ thời điểm/.test(v.nhanHost), v.nhanHost);
  if (v.outcome !== 'ok') ok(`modal ${k}: request không thành công thì không lượt nào hiện Thành công`,
     !v.kqLuot.includes('Thành công'), JSON.stringify(v.kqLuot));
}
/* Ba trạng thái: luồng đã có đầu ra rồi đứt là Stream canceled, không phải
 * Thất bại, và nó vẫn thu nên lý do thu nằm ngay ô Kết quả. */
if (motNguon.streamCanceled) {
  ok('modal stream canceled: ô Kết quả hiện Stream canceled', /^Stream canceled/.test(motNguon.streamCanceled.kqChu), motNguon.streamCanceled.kqChu);
  ok('modal stream canceled mà vẫn thu nói lý do thu ngay ô Kết quả', motNguon.streamCanceled.coVanThu);
}
/* Request đã lên nhà cung cấp mà máy chủ không gửi bản ghi nào: modal vẫn hiện
 * một lượt gọi mang nhãn không có bản ghi, thay vì "Không ghi nhận lượt gọi". */
if (motNguon.khongBanGhi) ok('modal lượt gọi không có bản ghi vẫn hiện ra một hàng',
   motNguon.khongBanGhi.soHang === 1 && motNguon.khongBanGhi.khongBanGhi, JSON.stringify(motNguon.khongBanGhi));
if (motNguon.thanhCong) ok('modal request ghép theo mã gốc: nhãn host nói đúng cách ghép',
   /mã request gốc/.test(motNguon.thanhCong.nhanHost), motNguon.thanhCong.nhanHost);
for (const k of ['chuoi', 'tenGuiDi']) if (motNguon[k]) ok(`modal ca ${k}: ô Model vẽ chuỗi có icon chuyển tiếp`, motNguon[k].modelChuoi);
/* Cột Model của bảng log: cùng hàm vẽ chuỗi, không còn chữ ghép. */
await page.evaluate(() => navigate('logs'));
const veModelLog = await choBangLog(page);
const cotModelLog = await page.evaluate(() => {
  const o = [...document.querySelectorAll('#log-rows table .mchain')];
  return {so: o.length, chuCu: [...document.querySelectorAll('#log-rows table td')].some(td => /Gửi nhà cung cấp|^Yêu cầu /m.test(td.innerText))};
});
ok('bảng log vẽ cột Model bằng chuỗi model', cotModelLog.so > 0, veModelLog || JSON.stringify(cotModelLog));
ok('bảng log không còn chữ Yêu cầu và Gửi nhà cung cấp', !veModelLog && !cotModelLog.chuCu, veModelLog || JSON.stringify(cotModelLog));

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
  /* Dòng dưới phải nói con số ấy TỪ ĐÂU RA. Thiếu nó, người vận hành đổi hệ số
   * mặc định rồi nhìn một model đặt riêng thấy con số đứng yên và kết luận cài
   * đặt hỏng — đúng chỗ bản trước đã đẻ ra một hệ số thứ hai để chữa. */
  ok('cột hold nói hệ số đến từ mặc định hay model đặt riêng',
     gia.o.some(v => /theo mặc định của hệ|model đặt riêng/.test(v)),
     JSON.stringify(gia.o.slice(0, 2)));
}

/* Ô ĐẶT HỆ SỐ HOLD CHUNG PHẢI Ở ĐÂY, trang Bảng giá, cạnh đúng cột nó chi
 * phối — không phải ở trang Hệ thống như bản trước. Và trang Hệ thống KHÔNG
 * được còn ô cũ: còn cả hai là lại có hai hệ số, đúng thứ vừa bỏ đi. */
const holdMac = await page.$('#pr-holddefault');
ok('trang Bảng giá có ô hệ số hold mặc định', holdMac !== null,
   holdMac ? 'giá trị ' + JSON.stringify(await holdMac.inputValue()) : '');
const badge = await page.evaluate(() => {
  const t = document.body.innerText;
  return { benThuBa: /bên thứ ba/i.test(t), nguon: (t.match(/models\.dev|litellm|openrouter/g) || []).slice(0, 3) };
});
/* BẢNG CREDENTIAL: TIÊU ĐỀ PHẢI KHỚP Ô.
 *
 * Bảng này dựng hàng tiêu đề ở một chỗ và các ô td ở chỗ khác, nên đổi thứ tự
 * một bên mà quên bên kia là cột nào cũng sai nội dung mà không gì báo. Đã xảy
 * ra đúng như vậy: "Nguồn phát hiện" đứng trên ô hệ số và ngược lại. */
await page.evaluate(() => priceTabPick('cred'));
await page.waitForTimeout(2500);
const bangCre = await page.evaluate(() => {
  const bang = [...document.querySelectorAll('table')]
    .find(t => [...t.querySelectorAll('th')].some(h => /nguồn phát hiện/i.test(h.innerText)));
  if (!bang) return { khong: 'không thấy bảng Credential' };
  const th = [...bang.querySelectorAll('th')].map(h => h.innerText.trim());
  const hang = [...bang.querySelectorAll('tbody tr')].slice(0, 6);
  const cot = i => hang.map(r => (r.children[i] || {}).innerText || '').join(' | ');
  const iHeSo = th.findIndex(t => /^hệ số$/i.test(t));
  const iNguon = th.findIndex(t => /nguồn phát hiện/i.test(t));
  return { th, iHeSo, iNguon, soCot: th.length,
           oHeSo: iHeSo < 0 ? '' : cot(iHeSo),
           oNguon: iNguon < 0 ? '' : cot(iNguon) };
});
if (bangCre.khong) {
  ok('bảng Credential vẽ được', false, bangCre.khong);
} else {
  console.log('    tiêu đề:', JSON.stringify(bangCre.th));
  console.log('    ô Hệ số:', JSON.stringify(bangCre.oHeSo.slice(0, 90)));
  console.log('    ô Nguồn:', JSON.stringify(bangCre.oNguon.slice(0, 90)));
  /* Hệ số luôn có dấu nhân, kể cả khi chưa ai đặt: ô rỗng vẽ "1,00×". Nguồn
   * phát hiện thì không bao giờ có dấu ấy. Đó là cách phân biệt chắc chắn hai
   * cột này mà không phụ thuộc dữ liệu cụ thể. */
  ok('cột dưới tiêu đề Hệ số thật sự chứa hệ số',
     bangCre.iHeSo >= 0 && bangCre.oHeSo.includes('×'),
     JSON.stringify(bangCre.oHeSo.slice(0, 60)));
  ok('cột dưới tiêu đề Nguồn phát hiện KHÔNG chứa hệ số',
     bangCre.iNguon >= 0 && !bangCre.oNguon.includes('×'),
     JSON.stringify(bangCre.oNguon.slice(0, 60)));
  /* Cột nút đứng cuối, nên Nguồn phát hiện là cột áp chót: bảng rộng hơn khung
   * nên phần bị cắt phải rơi vào cột ít dùng nhất, không rơi vào hệ số và nút. */
  ok('Nguồn phát hiện là cột áp chót, ngay trước cột nút',
     bangCre.iNguon === bangCre.soCot - 2,
     'vị trí ' + bangCre.iNguon + ' trên ' + bangCre.soCot + ' cột');
}
/* NHÃN CREDENTIAL API-KEY LÀ KHOÁ ĐÃ CHE ĐÚNG KHUÔN PANEL CPA (sk******14).
 *
 * Bản trước nhãn rỗng và màn hình ghép "sk…" với đuôi MÃ BĂM, nên key hiện trên
 * panel là sk******14 thì ở đây là sk…a25b. Bản sao dữ liệu chưa qua lượt nhập
 * config nào của bản mới thì nhãn còn rỗng, nên vế đầu chỉ đo được sau lượt
 * nhập; vế sau (không còn chữ "sk…" nào) thì luôn phải đúng. */
// Nguồn riêng của MKP (mkp-embed:..., mkp-systemone:...) không phải credential
// của CPA: nhãn của nó là tên người vận hành đặt kèm bốn ký tự cuối của khoá,
// xem embed.ownLabel. Bộ lọc thiếu mkp-systemone từ PR #53 nên phép này đỏ
// ngay khi bản thật có nguồn Decision.
const nhãnCre = await page.evaluate(async () => {
  const auths = ((await apiGet('/cpa/auths')).auths || [])
    .filter(a => a.id.indexOf(':') >= 0 && !a.id.startsWith('mkp-embed:') && !a.id.startsWith('mkp-systemone:') && !a.id.startsWith('mkp-rerank:') && !a.id.startsWith('mkp-live:'));
  const khuôn = /^.{1,2}\*{6,8}.{1,2}$/;
  const ôBảng = document.querySelectorAll('#page-content table td');
  return {
    apiKey: auths.length,
    đúngKhuôn: auths.filter(a => khuôn.test(a.label || '')).length,
    rỗng: auths.filter(a => !a.label).length,
    chữSk: [...ôBảng].filter(td => td.innerText.includes('sk…')).length,
  };
});
ok('bảng Credential không còn chữ sk… ghép từ đuôi mã băm', nhãnCre.chữSk === 0, JSON.stringify(nhãnCre));
if (nhãnCre.rỗng === nhãnCre.apiKey) {
  console.log('BỎ QUA  nhãn khoá đã che: bản sao chưa qua lượt nhập config nào của bản mới', JSON.stringify(nhãnCre));
} else {
  ok('credential api-key mang nhãn khoá đã che đúng khuôn panel CPA',
     nhãnCre.đúngKhuôn === nhãnCre.apiKey, JSON.stringify(nhãnCre));
}

/* Ô CHỌN CREDENTIAL CỦA HỆ SỐ CHỈ CÓ CREDENTIAL ĐANG CÓ TRÊN CPA.
 *
 * Bản trước trang này nạp all=1, nên ô chọn có cả 136 credential đã gỡ, và
 * chọn sẵn hàng đầu. Đếm đối chiếu với chính API: danh sách đang có và danh
 * sách đã gỡ. */
await page.evaluate(() => priceTabPick('heso'));
await page.waitForTimeout(2500);
const oHeSo = await page.evaluate(async () => {
  const song = ((await apiGet('/cpa/auths')).auths || []).map(a => a.id);
  const daGo = ((await apiGet('/cpa/auths?status=gone')).auths || []).map(a => a.id);
  document.getElementById('pm-scope').value = 'upstream';
  await pmScopeChanged();
  const opts = [...document.querySelectorAll('#pm-id option')].map(o => o.value);
  return { song: song.length, daGo: daGo.length, chon: opts.filter(Boolean).length,
           dauTrong: opts[0] === '', lanDaGo: opts.filter(v => daGo.includes(v)).length };
});
ok('ô chọn credential của hệ số có đúng các credential đang có trên CPA',
   oHeSo.chon === oHeSo.song && oHeSo.lanDaGo === 0, JSON.stringify(oHeSo));
ok('ô chọn đối tượng của hệ số mở đầu bằng dòng trống', oHeSo.dauTrong);

await page.evaluate(() => priceTabPick('gia'));
await page.waitForTimeout(2000);

/* BẢNG GIÁ CỦA MODEL GIỮ GIÁ GỐC, KHÔNG NHÂN HỆ SỐ NÀO.
 *
 * Một model đi qua nhiều credential, nên hệ số của nhà cung cấp hay credential
 * chỉ nhân vào lượt đi qua đúng đối tượng mang nó (người vận hành chốt 2026-09-27). Bản
 * trước nhân giá model với hệ số nhà cung cấp ở cột Provider. */
const giaGoc = await page.evaluate(async () => {
  const rows = (await apiGet('/pricing/effective')).rows || [];
  return {
    hàngMangHệSố: rows.filter(r => 'applied' in r || 'provider_multiplier' in r).length,
    ôGốc: [...document.querySelectorAll('table td .muted')].filter(e => /^gốc .*×$/.test(e.innerText.trim())).length,
  };
});
const ghiChuGia = await ghiChuDinh(page);
ok('ghi chú dưới bảng giá không dính bảng', ghiChuGia.so > 0 && ghiChuGia.dinh.length === 0, JSON.stringify(ghiChuGia));
ok('bảng giá của model không nhân hệ số nhà cung cấp hay credential',
   giaGoc.hàngMangHệSố === 0 && giaGoc.ôGốc === 0, JSON.stringify(giaGoc));

ok('bảng giá hiện nguồn giá công khai', badge.nguon.length > 0, JSON.stringify(badge.nguon));
console.log('    có nhãn bên thứ ba:', badge.benThuBa);

/* ---------------------------------------------- tên gọi khác: bỏ là mất, sửa được
 *
 * Người vận hành báo 2026-10-04: bỏ một tên gọi khác thì nó không mất mà hiện thành hàng
 * "đã bỏ", và không hàng nào sửa được dù thiết kế ghi "sửa được và bỏ được".
 * Bia mộ là trí nhớ của lượt đồng bộ, không phải một tên gọi khác, nên máy chủ
 * không trả nó nữa. Chốt này hỏi cả API lẫn chữ đã vẽ, rồi đi trọn một vòng
 * sửa và bỏ bằng nút thật trên bản sao dữ liệu. Đặt cuối phần Bảng giá vì nó
 * đổi dữ liệu của bản sao. Mỗi bước chỉ chạy khi bước trước mở được hộp, để một
 * nút thiếu là một dòng SAI chứ không làm cả lượt soi dừng giữa chừng. Đọc
 * chữ bằng textContent: th viết hoa bằng CSS, innerText trả "MODEL ĐÍCH". */
const bangTenGoiKhac = () => page.evaluate(async () => {
  const t = [...document.querySelectorAll('table')].find(x => [...x.querySelectorAll('th')].some(th => th.textContent.trim() === 'Model đích'));
  const hang = t ? [...t.querySelectorAll('tbody tr')].filter(r => r.querySelector('.mono')) : [];
  return {
    api: (await apiGet('/pricing/alias')).alias || [], coBang: !!t,
    hang: hang.map(r => ({
      ten: r.children[0].textContent.trim(), dich: r.children[1].textContent.trim(), xuatXu: r.children[2].textContent.trim(),
      sua: [...r.querySelectorAll('button')].some(x => x.textContent.trim() === 'Sửa'),
      bo: !!r.querySelector('button[title="Bỏ"]'),
    })),
  };
});
const bamTrongHang = async (ten, nut) => {
  const h = await page.evaluateHandle(([a, n]) => {
    const t = [...document.querySelectorAll('table')].find(x => [...x.querySelectorAll('th')].some(th => th.textContent.trim() === 'Model đích'));
    const r = t && [...t.querySelectorAll('tbody tr')].find(x => x.children[0] && x.children[0].textContent.trim() === a);
    return r ? [...r.querySelectorAll('button')].find(x => n === 'Sửa' ? x.textContent.trim() === 'Sửa' : x.title === n) || null : null;
  }, [ten, nut]);
  const el = h.asElement();
  if (!el) return false;
  await el.click();
  await page.waitForTimeout(600);
  return true;
};
const hopTenGoiKhac = () => page.evaluate(() => {
  const e = id => document.getElementById(id);
  return { mo: !!e('al-target'), ten: e('al-alias')?.value, chiDoc: !!e('al-alias')?.readOnly, dich: e('al-target')?.value,
           ghiChu: e('al-note')?.value, loiDan: document.querySelector('.overlay .dialog .note')?.textContent || '' };
});
const luuHop = async () => {
  await page.locator('.overlay .dialog button', { hasText: 'Lưu' }).click();
  await page.waitForTimeout(2000);
};
const tg0 = await bangTenGoiKhac();
ok('bảng tên gọi khác không có hàng đã bỏ, API không trả bia mộ',
   tg0.coBang && !tg0.api.some(a => a.origin === 'blocked' || !a.target) && !tg0.hang.some(h => /đã bỏ/i.test(h.xuatXu)),
   JSON.stringify(tg0.hang.map(h => h.ten + ':' + h.xuatXu)));
ok('mỗi hàng tên gọi khác có nút Sửa và nút Bỏ',
   tg0.hang.length > 0 && tg0.hang.every(h => h.sua && h.bo), JSON.stringify(tg0.hang.filter(h => !h.sua || !h.bo).map(h => h.ten)));
const mau = tg0.api.find(a => a.origin === 'auto' && a.target) || tg0.api.find(a => a.target);
const dichCoGia = mau ? await page.evaluate(async ([a, d]) => {
  const r = ((await apiGet('/pricing/effective')).rows || [])
    .find(x => x.model && x.model !== a && x.model !== d && String(x.origin || '').indexOf('base:') === 0);
  return r ? r.model : '';
}, [mau.alias, mau.target]) : '';
if (!mau || !dichCoGia) {
  ok('bản sao có một tên gọi khác và một model có giá để thử sửa', false, JSON.stringify({ mau, dichCoGia }));
} else {
  let hop = (await bamTrongHang(mau.alias, 'Sửa')) ? await hopTenGoiKhac() : { mo: false };
  ok('hộp Sửa điền sẵn đúng hàng, tên gọi khác chỉ đọc',
     hop.mo && hop.ten === mau.alias && hop.chiDoc && hop.dich === mau.target, JSON.stringify(hop));
  ok('hộp Sửa của hàng tự map nói lưu là chuyển thành hàng người vận hành, không đổ lý do tự map vào ô Ghi chú',
     hop.mo && (mau.origin !== 'auto' || (/người vận hành/i.test(hop.loiDan) && hop.ghiChu === '')), JSON.stringify(hop));

  // Đích chưa có giá: máy chủ từ chối, hộp vẫn mở, hàng không đổi.
  if (hop.mo) {
    await page.fill('#al-target', 'khong-co-model-nay-uicheck');
    // Lời từ chối là một trả lời 400 CỐ Ý, và trình duyệt ghi nó vào console:
    // bỏ đúng những dòng 400 sinh ra trong lượt lưu này, để phép "không có lỗi
    // console" ở cuối vẫn bắt mọi lỗi khác.
    const conTruoc = conLoi.length;
    await luuHop();
    for (let i = conLoi.length - 1; i >= conTruoc; i--) if (/status of 400/.test(conLoi[i])) conLoi.splice(i, 1);
    const tuChoi = await page.evaluate(async a => ({
      hopMo: !!document.getElementById('al-target'),
      dich: ((await apiGet('/pricing/alias')).alias || []).find(x => x.alias === a)?.target,
    }), mau.alias);
    ok('model đích chưa có giá bị từ chối, hộp vẫn mở, hàng không đổi',
       tuChoi.hopMo && tuChoi.dich === mau.target, JSON.stringify(tuChoi));
    // Máy chủ lỡ nhận thì hộp đã đóng: mở lại để phần sau vẫn đo được.
    if (!tuChoi.hopMo) hop = (await bamTrongHang(mau.alias, 'Sửa')) ? await hopTenGoiKhac() : { mo: false };
  }

  // Đích mới có giá: lưu xong hàng mang đích mới và thành hàng người vận hành.
  let tg1 = null;
  if (hop.mo) {
    await page.fill('#al-target', dichCoGia);
    await page.fill('#al-note', 'uicheck sửa');
    await luuHop();
    await page.waitForTimeout(800);
    tg1 = await bangTenGoiKhac();
  }
  const a1 = tg1 && tg1.api.find(x => x.alias === mau.alias), h1 = tg1 && tg1.hang.find(x => x.ten === mau.alias);
  ok('lưu hộp Sửa đổi đích và thành hàng người vận hành, trên API lẫn trên bảng',
     !!a1 && a1.target === dichCoGia && a1.origin === 'admin' && a1.note === 'uicheck sửa'
       && !!h1 && h1.dich === dichCoGia && /người vận hành/i.test(h1.xuatXu),
     JSON.stringify({ a1, h1 }));

  // Bỏ: có hộp xác nhận, bấm Bỏ là hàng biến khỏi API và khỏi bảng.
  const truoc = (tg1 || tg0).hang.length;
  const coXacNhan = (await bamTrongHang(mau.alias, 'Bỏ'))
    && await page.locator('.overlay button.danger', { hasText: 'Bỏ' }).count() === 1;
  ok('bấm Bỏ mở hộp xác nhận', coXacNhan);
  if (coXacNhan) {
    await page.locator('.overlay button.danger', { hasText: 'Bỏ' }).click();
    await page.waitForTimeout(2500);
  }
  const tg2 = await bangTenGoiKhac();
  ok('bỏ xong tên gọi khác biến khỏi API và khỏi bảng, không còn hàng đã bỏ',
     !tg2.api.some(x => x.alias === mau.alias) && !tg2.hang.some(x => x.ten === mau.alias)
       && tg2.hang.length === truoc - 1 && !tg2.hang.some(h => /đã bỏ/i.test(h.xuatXu)),
     JSON.stringify({ truoc, sau: tg2.hang.length }));
}

/* KHÔNG canh cột hạn mức ở trang Bảng giá nữa, vì cột ấy đã bỏ.
 *
 * Nó chưa bao giờ được yêu cầu: hạn mức thuộc phần chọn credential của từng
 * key. Phần canh khả năng dò theo TỪNG credential không mất, nó chuyển xuống
 * khối gán credential bên dưới, nơi con số ấy thật sự được dùng để đặt trần. */

/* ---------------------------------------------- hai nút Lưu, hai phạm vi
 *
 * Đây là chốt cho lỗi nặng nhất của đợt này: hai nút Lưu trong tab Nhà cung
 * cấp của một key cùng gọi một hàm, nên bấm Lưu ở khối Danh sách cho phép gửi
 * {"bindings":[]} và XOÁ SẠCH ràng buộc credential của key. Đo được trên bản
 * sao dữ liệu thật: người vận hành lưu ba lần, sổ thao tác ghi cả ba lần, bảng ràng buộc
 * vẫn rỗng.
 *
 * Chốt này không hỏi "có nút không" mà hỏi "bấm vào thì gửi gì lên", vì chính
 * câu hỏi trước mới là câu hai phép kiểm cũ đã hỏi và đã bỏ lọt. */
const keyDeThu = await page.evaluate(async () => {
  const r = await apiGet('/keys');
  const ds = (r.rows || r.keys || r || []).filter(k => k && k.id);
  const coChoPhep = ds.find(k => (k.allowed_providers || []).length > 0);
  return (coChoPhep || ds[0] || {}).id || '';
});
if (!keyDeThu) {
  console.log('    bỏ qua chốt hai nút Lưu: không đọc được key nào');
} else {
  const guiLen = [];
  const bat = r => { if (r.method() === 'POST' && /keys\/(bindings|update)/.test(r.url()))
    guiLen.push({ u: r.url().split('manager-key-pro')[1], b: r.postData() }); };
  page.on('request', bat);
  await page.evaluate(id => navigate('key', id), keyDeThu);
  await page.waitForTimeout(2600);

  /* NÚT TẠO CHUỖI MỚI phải có trong menu của key.
   *
   * Menu dựng lúc bấm nên phải bấm thật; đọc mã nguồn trang không chứng minh
   * được nó tới được tay người dùng. */
  await page.evaluate(() => {
    const b = [...document.querySelectorAll('button[aria-label="more"]')].pop();
    if (b) b.click();
  });
  await page.waitForTimeout(700);
  const mucMenu = await page.evaluate(() => [...document.querySelectorAll('.menu button, .menu a')]
    .map(e => e.innerText.trim()).filter(Boolean));
  console.log('    menu của key:', JSON.stringify(mucMenu));
  ok('menu của key có mục Tạo chuỗi mới',
    mucMenu.some(t => /Tạo chuỗi mới/i.test(t)), JSON.stringify(mucMenu.length));
  await page.keyboard.press('Escape');
  await page.waitForTimeout(400);
  await page.evaluate(() => { const t = [...document.querySelectorAll('button')]
    .find(e => /Nhà cung cấp/i.test(e.innerText)); if (t) t.click(); });
  await page.waitForTimeout(2200);
  const truoc = await page.evaluate(() => ({
    bound: _bindDraft ? _bindDraft.bound : null,
    trongState: (_keyState.allowed_providers || []).length,
    tickTrongCay: document.querySelectorAll('#kb-tree input:checked').length,
  }));
  console.log('    key thử:', keyDeThu, '· nhà cung cấp trong state:', truoc.trongState,
              '· ô tick trong cây:', truoc.tickTrongCay);
  guiLen.length = 0;
  await page.evaluate(() => { const h = document.getElementById('bd-allow-head');
    const l = h ? [...h.querySelectorAll('button')].find(e => e.innerText.trim() === 'Lưu') : null;
    if (l) l.click(); });
  await page.waitForTimeout(3000);
  page.off('request', bat);
  const dungRangBuoc = guiLen.filter(x => /keys\/bindings/.test(x.u));
  ok('Lưu ở khối Danh sách cho phép KHÔNG gọi tuyến ràng buộc',
     dungRangBuoc.length === 0, JSON.stringify(dungRangBuoc));
  /* VÀ NÓ KHÔNG ĐƯỢC ĐÁNH RƠI nhà cung cấp mà cây không vẽ được ô cho.
   * Cây chỉ vẽ nhà cung cấp còn tồn tại trên CPA, nên đọc thuần các ô đã tick
   * là âm thầm xoá những nhà cung cấp đã khai mà credential đã bị gỡ. */
  const capNhat = guiLen.filter(x => /keys\/update/.test(x.u));
  if (capNhat.length) {
    let guiBaoNhieu = -1;
    try { guiBaoNhieu = (JSON.parse(capNhat[capNhat.length - 1].b).allowed_providers || []).length; } catch (e) {}
    console.log('    nhà cung cấp trong lệnh gửi:', guiBaoNhieu);
    ok('Lưu danh sách cho phép không đánh rơi nhà cung cấp cây không vẽ được',
       guiBaoNhieu >= truoc.trongState,
       'state ' + truoc.trongState + ', gửi ' + guiBaoNhieu);
  }
}

/* ---------------------------------------------- mục chết trong danh sách cho phép
 *
 * Mục đã khai mà CPA không còn credential nào cho nó. Bản trước không vẽ ô cho
 * nó nhưng vẫn lặng lẽ gửi kèm khi lưu. Bỏ hết tick thì ô đếm ghi "Không giới
 * hạn" mà danh sách lưu xuống lại chỉ gồm mục chết, và cổng chặn 403 mọi
 * request của key (đo ngày 2026-12-21).
 *
 * Chốt hỏi đúng ba điều người vận hành thấy và gửi: mục chết hiện ra, bỏ chọn
 * thì ô đếm nói thật, và lệnh gửi lên là danh sách rỗng. */
if (keyDeThu) {
  const MUC_CHET = 'uicheck-khong-con:abc.json';
  const goc = await page.evaluate(async ({ id, chet }) => {
    navigate('key', id);
    await new Promise(r => setTimeout(r, 2000));
    const ds = (_keyState.allowed_providers || []).slice();
    await apiPost('/keys/update', keyInputFrom(_keyState, { allowed_providers: ds.concat([chet]) }));
    return ds;
  }, { id: keyDeThu, chet: MUC_CHET });
  await page.evaluate(id => navigate('key', id), keyDeThu);
  await page.waitForTimeout(2600);
  await page.evaluate(() => { const t = [...document.querySelectorAll('button')]
    .find(e => /Nhà cung cấp/i.test(e.innerText)); if (t) t.click(); });
  await page.waitForTimeout(2200);
  const hien = await page.evaluate(chet => {
    const o = [...document.querySelectorAll('#kb-tree .tree-gone input')].find(i => i.value === chet);
    return { co: !!o, tick: !!(o && o.checked) };
  }, MUC_CHET);
  ok('mục chết hiện trong nhóm "không thấy trên CPA", tick sẵn', hien.co && hien.tick, JSON.stringify(hien));
  await page.screenshot({ path: `${OUT}/13-muc-chet-cho-phep.png` });

  await page.evaluate(() => { const b = [...document.querySelectorAll('#kb-tree .tree-head button')]
    .find(e => e.innerText.trim() === 'Bỏ chọn'); if (b) b.click(); });
  await page.waitForTimeout(400);
  const dem = await page.evaluate(() => (document.getElementById('kb-tree-count') || {}).textContent || '');
  ok('bỏ chọn hết thì ô đếm ghi Không giới hạn', dem === 'Không giới hạn', dem);

  const gui = [];
  const bat2 = r => { if (r.method() === 'POST' && /keys\/update/.test(r.url())) gui.push(r.postData()); };
  page.on('request', bat2);
  await page.evaluate(() => { const h = document.getElementById('bd-allow-head');
    const l = h ? [...h.querySelectorAll('button')].find(e => e.innerText.trim() === 'Lưu') : null;
    if (l) l.click(); });
  await page.waitForTimeout(3000);
  page.off('request', bat2);
  let guiDs = null;
  try { guiDs = JSON.parse(gui[gui.length - 1]).allowed_providers; } catch (e) {}
  ok('bỏ chọn hết rồi Lưu gửi danh sách rỗng, không kèm mục chết',
     Array.isArray(guiDs) && guiDs.length === 0, JSON.stringify(guiDs));

  /* Trả key về như cũ để các chốt sau đọc đúng dữ liệu. */
  await page.evaluate(async ({ id, ds }) => {
    navigate('key', id);
    await new Promise(r => setTimeout(r, 2000));
    await apiPost('/keys/update', keyInputFrom(_keyState, { allowed_providers: ds }));
  }, { id: keyDeThu, ds: goc });
  await page.waitForTimeout(800);
}

/* TÊN MODEL DO KHÁCH GÕ KHÔNG ĐƯỢC CHẠY THÀNH MÃ. Một request bị từ chối vẫn vào
 * bảng Tổng quan, và bản trước ghép tên ấy vào onclick: bấm dòng đó là chạy mã
 * của khách, cạnh khoá quản trị CPA. Dựng bằng chính hàm vẽ của trang rồi bấm. */
{
  const kq = await page.evaluate(async () => {
    const tên = 'x"+(window.__hong=1)+"' + "'+(window.__hong=1)+'" + '</td><img src=x onerror=window.__hong=1>';
    const d = document.createElement('div');
    d.innerHTML = uaRender({ group: 'model', metric: 'request', buckets: [], totals: { requests: 1 },
      rows: [{ key: tên, label: tên, requests: 1 }], providers: [{ auth_id: tên, requests: 1 }] });
    document.body.append(d);
    const gọi = [], cũ = window.openLogs;
    window.openLogs = f => gọi.push(f);
    d.querySelectorAll('tr.click').forEach(tr => tr.querySelector('td').click());
    await new Promise(r => setTimeout(r, 200));
    window.openLogs = cũ; d.remove();
    return { hong: window.__hong || 0, đúng: gọi.length === 2 && gọi[0].model === tên && gọi[1].auth_id === tên };
  });
  ok('tên model của khách không chạy thành mã trong trang quản trị, và bấm dòng vẫn lọc đúng tên', !kq.hong && kq.đúng, JSON.stringify(kq));
}

/* Hộp chọn nguồn của gói dùng cùng cây. Bản trước bấm Xong là LẶNG LẼ XOÁ mục
 * chết, vì nó đọc thuần các ô đã tick mà mục chết không có ô. */
{
  await page.evaluate(() => {
    window.__nguonRa = null;
    moChonNguonModal(['uicheck-khong-con'], ra => { window.__nguonRa = ra; });
  });
  await page.waitForTimeout(600);
  await page.evaluate(() => { const b = [...document.querySelectorAll('.dialog button')]
    .find(e => e.innerText.trim() === 'Xong'); if (b) b.click(); });
  await page.waitForTimeout(400);
  const ra = await page.evaluate(() => window.__nguonRa);
  ok('hộp chọn nguồn không lặng lẽ xoá mục không thấy trên CPA',
     Array.isArray(ra) && ra.includes('uicheck-khong-con'), JSON.stringify(ra));
}

/* ---------------------------------------------- lượt cũ của trang key
 *
 * Giữ /keys/state của key A lại 3 giây, mở A rồi mở ngay B: lượt của A về sau
 * cùng. Bản trước để nó ghi _keyState = A trong khi trang hiện B, và các nút Lưu
 * của trang key gửi keyInputFrom(_keyState, ...): ghi vào A thứ người vận hành
 * gõ cho B. */
const haiKey = await page.evaluate(async () => ((await apiGet('/keys?limit=2')).keys || []).map(k => k.id));
if (haiKey.length < 2) {
  console.log('    bỏ qua chốt lượt cũ của trang key: bản sao có dưới hai key');
} else {
  const [kA, kB] = haiKey;
  const giuA = u => u.pathname.endsWith('/keys/state') && u.searchParams.get('id') === kA;
  await page.route(giuA, async r => { await new Promise(f => setTimeout(f, 3000)); await r.continue().catch(() => {}); });
  await canhLoi(page, '#page-content > .note.bad');
  await page.evaluate(([a, b]) => { keyTab = 'tongquan'; navigate('key', a); navigate('key', b); }, [kA, kB]);
  await page.waitForFunction(id => _keyState && _keyState.id === id, kB, { timeout: 15000 }).catch(() => {});
  await page.waitForTimeout(4000);
  const sau = await page.evaluate(() => ({ state: _keyState && _keyState.id, ua: ua.keyId }));
  sau.loi = await docLoi(page);
  await page.unroute(giuA);
  ok('lượt cũ của trang key không đè trạng thái mà nút Lưu gửi đi',
     sau.state === kB && sau.ua === kB && !sau.loi, JSON.stringify({ ...sau, A: kA, B: kB }));
}

/* ---------------------------------------------- một thanh, không bày chữ
 *
 * Ô hạn mức trong khối "Gán credential cố định cho key này" phải là ĐÚNG MỘT
 * thanh. Bản trước vẽ mọi bể bằng quotaCell, mỗi bể ba dòng kèm tên nguồn và
 * mốc đọc, nên một credential antigravity bốn bể thành mười hai dòng chữ trong
 * một hàng bảng.
 *
 * Và trước đó nó còn không vẽ nổi một thanh nào: renderKeyPage không nạp
 * /quota, nên _quotaRows rỗng và ô luôn rơi xuống nhánh chữ dự phòng. Chốt này
 * canh cả hai điều, vì một hàm vẽ đúng mà dữ liệu không tới thì vẫn là ô sai.
 *
 * KEY ĐƯỢC SOI LÀ KEY MỚI NHẤT CỦA BẢN SAO, nên cảnh này phải tự dựng điều nó
 * cần chứ không được đoán dữ liệu hôm ấy. Bản trước ngầm coi key ấy chưa gán
 * gì: bấm ô gạt để bật, rồi đọc HÀNG ĐẦU của bảng. Ngày 2026-10-03 key mới
 * nhất đã gán sẵn một credential, nên cú bấm TẮT khối gán, và hàng đầu là
 * credential cũ chứ không phải cái vừa chọn. Bể duy nhất của credential cũ
 * làm mới mỗi phút nên ô nói "Hạn mức đã quá mốc làm mới", trong khi hàng của
 * credential vừa chọn vẽ đúng một thanh: ba dòng đỏ mà giao diện không hỏng. */
const thanhHanMuc = await page.evaluate(async () => {
  const r = await apiGet('/keys');
  const id = ((r.keys || [])[0] || {}).id;
  if (!id) return { boQua: 'không đọc được key nào' };
  await navigate('key', id);
  await new Promise(r => setTimeout(r, 2600));
  const t = [...document.querySelectorAll('button')].find(e => /Nhà cung cấp/i.test(e.innerText));
  if (t) t.click();
  await new Promise(r => setTimeout(r, 2000));
  // Dữ liệu hạn mức PHẢI tới được trang này.
  const soBanChup = (typeof _quotaRows === 'undefined' ? [] : _quotaRows).length;
  /* BẬT khối gán, không BẤM ô gạt. Ô ấy là công tắc hai chiều: với key đã gán
   * sẵn, một cú bấm là TẮT, và chữ đọc từ một khối đang ẩn không có dấu xuống
   * dòng nên phép đếm dòng bên dưới mù. */
  const soGanSan = _bindDraft ? _bindDraft.list.length : 0;
  const gạt = document.getElementById('bd-bound');
  if (gạt && !gạt.checked) {
    const s = document.querySelector('label.t .toggle span');
    if (s) s.click();
    await new Promise(r => setTimeout(r, 1600));
  }
  /* Ưu tiên credential NHIỀU bể nhất, vì đó là ca đã sinh ra đống chữ.
   *
   * ĐẾM BỂ SỐNG, không đếm mọi bản chụp. quotaThanhDuyNhat chỉ liệt kê bể
   * chưa quá mốc làm mới, nên đếm cả bể đã quá mốc là so một con số KHÔNG LỌC
   * với một danh sách ĐÃ LỌC: phép kiểm xanh cho tới khi có bể nào quá mốc,
   * rồi đỏ mà không có gì hỏng. Đã xảy ra thật ngày 2026-09-20: hai bể 5 giờ
   * quá mốc giữa hai lượt chạy, title còn 2 mục trong khi số bể vẫn là 4. */
  const bểSống = rows => rows.filter(
    r => !r.stale && r.used_percent !== null && r.used_percent !== undefined).length;
  const cre = (_cpaAuths || []).map(a => [a, bểSống(quotaOf(a.id))])
    .sort((x, y) => y[1] - x[1])[0];
  if (!cre || !cre[1]) return { boQua: 'không credential nào có bản chụp hạn mức', soBanChup };
  /* Đọc hàng CỦA credential vừa chọn, tìm theo credential chứ không theo vị
   * trí: key đã gán sẵn thì hàng đầu là của credential khác. Credential đã gán
   * sẵn thì không còn ô tick, vì hàng của nó đã có trong bảng.
   *
   * Từ đây trở xuống, không làm được là HỎNG chứ không phải bỏ qua: credential
   * đã có trong danh mục CPA, nên thiếu ô tick hay thiếu hàng là trang hỏng. */
  const hàngCủa = () => _bindDraft.list.findIndex(b => (authOf(b.account_ref) || {}).id === cre[0].id);
  if (hàngCủa() < 0) {
    const o = [...document.querySelectorAll('#bd-picker input[type=checkbox]')]
      .find(i => i.value === cre[0].id || String(i.value).endsWith(cre[0].id));
    if (!o) return { hỏng: 'không thấy ô tick cho credential vừa chọn', soBanChup };
    o.click();
    const g = [...document.querySelectorAll('button')].find(e => /Gán các credential/i.test(e.innerText));
    if (g) g.click();
    await new Promise(r => setTimeout(r, 1800));
  }
  const vt = hàngCủa();
  const ths = [...document.querySelectorAll('#bd-table th')].map(x => x.innerText.trim());
  const i = ths.findIndex(x => /hạn mức còn lại/i.test(x));
  const tr = document.querySelectorAll('#bd-table tbody tr')[vt];
  if (!tr || i < 0) return { hỏng: 'không dựng được hàng gán', ths, vt, soBanChup };
  const td = tr.children[i];
  return {
    soBanChup, soBe: cre[1], vt, soGanSan,
    hiện: td.getClientRects().length > 0,
    chu: td.innerText.trim(),
    soDong: td.innerText.split('\n').filter(Boolean).length,
    soThanh: td.querySelectorAll('.meter').length,
    title: (td.querySelector('[title]') || {}).title || '',
  };
});
if (thanhHanMuc.hỏng) {
  ok('gán được credential vừa chọn vào bảng của key', false, thanhHanMuc.hỏng);
} else if (thanhHanMuc.boQua) {
  console.log('    bỏ qua chốt thanh hạn mức:', thanhHanMuc.boQua,
              '· bản chụp tới trang key:', thanhHanMuc.soBanChup);
  ok('dữ liệu hạn mức tới được trang chi tiết key', (thanhHanMuc.soBanChup || 0) > 0,
     'renderKeyPage không nạp /quota nên ô luôn rơi xuống chữ dự phòng');
} else {
  console.log('    ô hạn mức:', JSON.stringify(thanhHanMuc.chu),
              '· bể:', thanhHanMuc.soBe, '· title:', JSON.stringify(thanhHanMuc.title),
              '· key gán sẵn:', thanhHanMuc.soGanSan, '· hàng đọc:', thanhHanMuc.vt + 1);
  ok('dữ liệu hạn mức tới được trang chi tiết key', thanhHanMuc.soBanChup > 0);
  ok('khối gán credential đang HIỆN lúc đo ô hạn mức', thanhHanMuc.hiện,
     'chữ của khối ẩn không có dòng nào để đếm');
  ok('ô hạn mức có ĐÚNG một thanh', thanhHanMuc.soThanh === 1,
     'có ' + thanhHanMuc.soThanh + ' thanh');
  ok('ô hạn mức chỉ một dòng chữ, không bày ra nhiều dòng', thanhHanMuc.soDong === 1,
     JSON.stringify(thanhHanMuc.chu));
  ok('ô hạn mức nói phần CÒN LẠI', /còn lại/.test(thanhHanMuc.chu),
     JSON.stringify(thanhHanMuc.chu));
  if (thanhHanMuc.soBe > 1) {
    ok('chi tiết nhiều bể nằm trong title chứ không hiện ra',
       thanhHanMuc.title.split('·').length >= thanhHanMuc.soBe,
       JSON.stringify(thanhHanMuc.title));
  }
}

/* ---------------------------------------------- tắt gán cố định lưu được
 *
 * Bản trước đặt nút Lưu của khối "Credential được gán" trong chính phần bị
 * ẩn khi tắt công tắc, nên trạng thái tắt không bao giờ lưu được. Và nếu gọi
 * được lệnh lưu thì nó gửi danh sách rỗng, tức xoá luôn credential và trần đã
 * cài. Nay tắt giữ danh sách với enabled=false.
 *
 * Cảnh này tự dựng điều nó cần trên BẢN SAO: dọn danh sách của key mới nhất,
 * gán đúng một credential đang có trong danh mục, lưu bật, rồi tắt, lưu, đọc
 * lại, bật lại, lưu, đọc lại. Không dựa vào việc key ấy hôm nay gán gì. */
const tatGan = await page.evaluate(async () => {
  const đợi = ms => new Promise(r => setTimeout(r, ms));
  const r = await apiGet('/keys');
  const id = ((r.keys || [])[0] || {}).id;
  if (!id) return { boQua: 'không đọc được key nào' };
  const tabNguồn = () => [...document.querySelectorAll('button')].find(e => /Nhà cung cấp/i.test(e.innerText));
  const mởTab = async () => {
    await navigate('key', id);
    await đợi(2600);
    const t = tabNguồn();
    if (t) t.click();
    await đợi(1800);
  };
  const gạt = () => document.getElementById('bd-bound');
  const bấmGạt = async () => { document.querySelector('label.t .toggle span').click(); await đợi(800); };
  const nútLưu = () => [...document.querySelectorAll('#bd-bound-head button')].find(b => /Lưu/.test(b.innerText));
  await mởTab();
  if (!gạt()) return { hỏng: 'không thấy công tắc gán cố định' };
  if (!gạt().checked) await bấmGạt();
  _bindDraft.list = [];
  renderBindTable();
  const o = document.querySelector('#bd-picker input[type=checkbox]');
  if (!o) return { boQua: 'danh mục bản sao không có credential nào để gán' };
  o.click();
  const g = [...document.querySelectorAll('button')].find(e => /Gán các credential/i.test(e.innerText));
  if (!g) return { hỏng: 'không thấy nút Gán các credential đã chọn' };
  g.click();
  await đợi(1200);
  if (!nútLưu()) return { hỏng: 'khối đang bật mà không thấy nút Lưu' };
  nútLưu().click();
  await đợi(2600);
  await mởTab();
  const bật = { bound: _bindDraft.bound, soHang: _bindDraft.list.length };
  await bấmGạt();
  const n = nútLưu();
  const hiệnNút = !!n && n.getClientRects().length > 0;
  if (!hiệnNút) return { bật, hiệnNút };
  n.click();
  await đợi(2600);
  await mởTab();
  const tắt = { bound: _bindDraft.bound, gạt: gạt().checked, soHang: _bindDraft.list.length, tab: (tabNguồn() || {}).innerText || '' };
  await bấmGạt();
  nútLưu().click();
  await đợi(2600);
  await mởTab();
  const bậtLại = { bound: _bindDraft.bound, gạt: gạt().checked, soHang: _bindDraft.list.length };
  return { bật, hiệnNút, tắt, bậtLại };
});
// Ảnh trạng thái tắt CHƯA lưu, để người xem thấy nút Lưu và lời nhắc.
await page.evaluate(async () => {
  document.querySelector('label.t .toggle span').click();
  await new Promise(r => setTimeout(r, 800));
  window.scrollTo(0, 0);
});
await page.screenshot({ path: `${OUT}/00h-tat-gan-co-dinh.png` });
await page.evaluate(async () => {
  document.querySelector('label.t .toggle span').click();
  await new Promise(r => setTimeout(r, 800));
});
if (tatGan.boQua) {
  console.log('    bỏ qua chốt tắt gán cố định:', tatGan.boQua);
} else if (tatGan.hỏng) {
  ok('dựng được key gán một credential trên bản sao', false, tatGan.hỏng);
} else {
  console.log('    tắt gán cố định:', JSON.stringify(tatGan));
  ok('lưu được trạng thái bật với một credential', tatGan.bật.bound && tatGan.bật.soHang === 1, JSON.stringify(tatGan.bật));
  ok('tắt công tắc thì nút Lưu của khối gán vẫn hiện', tatGan.hiệnNút);
  if (tatGan.tắt) {
    ok('lưu tắt rồi tải lại: công tắc vẫn tắt', !tatGan.tắt.bound && !tatGan.tắt.gạt, JSON.stringify(tatGan.tắt));
    ok('tắt giữ lại danh sách credential đã gán', tatGan.tắt.soHang === 1, JSON.stringify(tatGan.tắt));
    ok('tab không đếm credential đã tắt', /\b0$/.test(tatGan.tắt.tab.trim()), JSON.stringify(tatGan.tắt.tab));
    ok('bật lại dùng tiếp đúng danh sách cũ', tatGan.bậtLại.bound && tatGan.bậtLại.gạt && tatGan.bậtLại.soHang === 1, JSON.stringify(tatGan.bậtLại));
  }
}

// ------------------------------------- tầng key: trần cũng cài trong modal
//
// CHUẨN CHUNG cho hai tầng, và đây là phép kiểm giữ nó. Bản trước nhồi tới năm
// điều khiển vào ô trần của bảng này; comment của chính nó ghi hậu quả đo được:
// năm điều khiển nằm ở sáu mức dọc, ô cao 141 px. Tầng gói đi lại đúng vết ấy.
// Nay cả hai dùng một modal, nên hai bảng chỉ mang chữ.
if (!thanhHanMuc.boQua && !thanhHanMuc.hỏng) {
  const thsKey = await page.evaluate(() =>
    [...document.querySelectorAll('#bd-table th')].map(x => x.textContent.trim()));
  ok('bảng gán credential của key có cột Trần, cùng tên với bảng gói',
     thsKey.includes('Trần'), JSON.stringify(thsKey));
  ok('cột cũ "Phần key này được dùng" đã bỏ, hai tầng không còn hai tên',
     !thsKey.some(x => /Phần key này/.test(x)), JSON.stringify(thsKey));

  const ôNhậpKey = await page.evaluate(() =>
    document.querySelectorAll('#bd-table tbody input, #bd-table tbody select').length);
  ok('bảng gán credential của key không còn ô nhập nào', ôNhậpKey === 0, ôNhậpKey + ' ô nhập');

  const chồngKey = await soChongLan(page, '#bd-table');
  ok('hàng gán credential của key không có ô nào đè nhau hay lòi khỏi ô',
     chồngKey.lỗi.length === 0,
     chồngKey.sốÔ + ' ô' + (chồngKey.lỗi.length ? ' · ' + chồngKey.lỗi.join(' · ') : ''));

  /* Nút Sửa trần phải mở ĐÚNG modal dùng chung, ở chế độ key: có Kiểu trần, và
   * KHÔNG có phạm vi — phạm vi là khái niệm của gói, không của key. */
  await page.evaluate(vt => bindEditCap(vt), thanhHanMuc.vt);
  await page.waitForTimeout(700);
  const môKey = await page.evaluate(() => ({
    tầng: document.querySelectorAll('.overlay').length,
    cóKiểu: !!document.getElementById('tm-kind'),
    cóPhạmVi: !!document.getElementById('tm-scope'),
    mụcKiểu: document.getElementById('tm-kind')
      ? [...document.getElementById('tm-kind').options].map(o => o.value) : [],
  }));
  ok('nút Sửa trần của key mở modal dùng chung', môKey.tầng >= 1 && môKey.cóKiểu,
     JSON.stringify(môKey));
  ok('modal chế độ key có đủ ba kiểu trần',
     JSON.stringify(môKey.mụcKiểu) === JSON.stringify(['none', 'manual', 'quota_percent']),
     JSON.stringify(môKey.mụcKiểu));
  ok('modal chế độ key KHÔNG có phạm vi trần, vì phạm vi là của gói',
     môKey.cóPhạmVi === false);

  /* Lưu một trần tay rồi đọc lại nhãn trên hàng: bảng phải nói đúng thứ vừa
   * cài, nếu không người vận hành không có cách nào biết mình đã cài gì.
   *
   * Đặt ĐỦ mọi ô, và đặt đại lượng KHÁC đại lượng hàng đang mang. Modal mở
   * bằng giá trị cũ của hàng, nên ô nào để nguyên là phép kiểm đang đọc dữ
   * liệu của bản sao chứ không đọc modal: ngày 2026-10-03 hàng bị sửa mang sẵn
   * trần credit, nhãn ra "7000 credit" và phép kiểm đòi chữ token đỏ dù modal
   * đúng. Đổi đại lượng thì modal nào đánh rơi trường ấy lộ ra ngay. Nhãn đọc
   * sau khi bỏ nút Sửa trần nằm cùng ô, nên so được trọn câu. */
  const nhãnKey = await page.evaluate(vt => {
    const cũ = _bindDraft.list[vt].cap_dimension || 'token';
    const dim = cũ === 'request' ? 'token' : 'request';
    document.getElementById('tm-kind').value = 'manual';
    tmKindChanged();
    document.getElementById('tm-dim').value = dim;
    document.getElementById('tm-amt').value = '7000';
    document.getElementById('tm-period').value = '24';
    tmSave();
    const ths = [...document.querySelectorAll('#bd-table th')].map(x => x.textContent.trim());
    const i = ths.indexOf('Trần');
    const tr = document.querySelectorAll('#bd-table tbody tr')[vt];
    if (!tr || i < 0) return { muốn: '7000 ' + dim + ' / 1 ngày', cũ, chu: '(không đọc được)' };
    const ô = tr.children[i].cloneNode(true);
    ô.querySelectorAll('button').forEach(e => e.remove());
    return { muốn: '7000 ' + dim + ' / 1 ngày', cũ, chu: ô.textContent.replace(/\s+/g, ' ').trim() };
  }, thanhHanMuc.vt);
  await page.waitForTimeout(500);
  ok('bảng key hiện đúng trần vừa cài trong modal',
     nhãnKey.chu === nhãnKey.muốn, JSON.stringify(nhãnKey));
  await page.screenshot({ path: `${OUT}/09b-key-tran-modal.png` });
}

// ---------------------------------------------- hộp thoại gói: bảng credential
//
// Khối này soi thứ webcheck không bao giờ thấy: hộp thoại gói có vẽ được bảng
// credential ra không, và DỮ LIỆU CÓ TỚI không.
//
// Phép kiểm quan trọng nhất ở đây là "danh sách chọn có credential thật".
// Trang Gói không đi qua đường nạp của trang Key, nên nếu showPackageForm
// không tự nạp danh mục thì ô chọn sẽ rỗng và bảng vẫn trông bình thường: một
// hàm vẽ đúng mà dữ liệu không tới thì vẫn là một ô sai. Đúng lớp lỗi ấy đã
// xảy ra một lần ở khối gán credential của trang Key.
await page.evaluate(() => navigate('packages'));
await page.waitForTimeout(2500);
/* DỌN SẠCH BIẾN TOÀN CỤC TRƯỚC KHI MỞ HỘP THOẠI, nếu không phép kiểm dưới đây
 * mù.
 *
 * Đo được: bỏ hẳn đoạn nạp trong showPackageForm mà ô chọn vẫn có 78 mục, vì
 * khối soi trang Key chạy TRƯỚC và renderKeyPage ghi vào đúng những biến này.
 * Phép kiểm khi ấy canh "đã có trang nào nạp chưa", không canh "hộp thoại gói
 * có tự nạp không" - mà cái sau mới là thứ hỏng được. */
await page.evaluate(() => {
  _cpaAuths = [];
  _quotaRows = [];
  _quotaProbers = [];
  _quotaProbersOAuth = [];
});
await page.evaluate(() => showPackageForm(''));
await page.waitForTimeout(3000);

/* textContent chứ KHÔNG phải innerText: innerText áp cả text-transform của
 * CSS, nên tiêu đề bảng trả về chữ hoa và phép so tên đã chốt luôn sai. Tên
 * cần ghim là tên ĐÃ VIẾT, vì đó là tên mà scripts/webcheck soi trong từ vựng
 * đóng. */
const cotCred = await page.evaluate(() =>
  [...document.querySelectorAll('#pc-box table th')].map(t => t.textContent.trim()));
ok('bảng credential của gói có đủ 4 cột', cotCred.length === 4, JSON.stringify(cotCred));
ok('cột credential của gói đúng tên đã chốt',
   JSON.stringify(cotCred) === JSON.stringify(['Credential', 'Trần', 'Hạn mức còn lại', '']),
   JSON.stringify(cotCred));
ok('bảng credential mở ra RỖNG với gói mới',
   (await page.$$('#pc-rows tr')).length === 0);

/* Thêm credential MỞ MODAL ngay, không để lại một hàng trống: trần là bắt buộc,
 * nên một hàng chưa cài gì là một hàng không gửi đi được. */
await page.evaluate(() => pcAddRow('pc'));
await page.waitForTimeout(700);
const môĐã = await page.evaluate(() => document.querySelectorAll('.overlay').length);
ok('bấm Thêm credential mở modal cài trần', môĐã >= 2, môĐã + ' tầng hộp thoại');

const mụcCred = await page.evaluate(() => {
  const s = document.getElementById('tm-ref');
  return s ? [...s.options].map(o => o.value).filter(Boolean) : [];
});
ok('modal có mục credential thật, tức danh mục đã tới trang Gói',
   mụcCred.length > 0, mụcCred.length + ' mục');
ok('modal có cả mục cả nhà cung cấp và mục một credential',
   mụcCred.some(v => !v.includes(':')) && mụcCred.some(v => v.includes(':')),
   JSON.stringify(mụcCred.slice(0, 2)));

const ôPhạmVi = await page.evaluate(() => {
  const s = document.getElementById('tm-scope');
  return s ? {giáTrị: s.value, mục: [...s.options].map(o => o.value)} : null;
});
ok('modal của gói có đúng hai phạm vi đã chốt',
   !!ôPhạmVi && JSON.stringify(ôPhạmVi.mục) === JSON.stringify(['per_buyer', 'shared']),
   JSON.stringify(ôPhạmVi && ôPhạmVi.mục));
ok('dòng mới mặc định đếm riêng từng người mua',
   !!ôPhạmVi && ôPhạmVi.giáTrị === 'per_buyer', ôPhạmVi && ôPhạmVi.giáTrị);

/* Modal cũng phải không chồng lấn: nó là chỗ mọi ô nhập dồn về. */
const chồngModal = await page.evaluate(() => {
  const giao = (a, b) => {
    const w = Math.min(a.right, b.right) - Math.max(a.left, b.left);
    const h = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
    return w > 1 && h > 1 ? Math.round(w) + 'x' + Math.round(h) : null;
  };
  const hộp = [...document.querySelectorAll('.overlay')].pop();
  const ô = [...hộp.querySelectorAll('.dialog-body input, .dialog-body select')]
    .filter(e => e.offsetParent !== null);
  const lỗi = [];
  for (let i = 0; i < ô.length; i++)
    for (let j = i + 1; j < ô.length; j++) {
      const g = giao(ô[i].getBoundingClientRect(), ô[j].getBoundingClientRect());
      if (g) lỗi.push('đè nhau ' + g);
    }
  return {sốÔ: ô.length, lỗi};
});
ok('modal cài trần không có ô nào đè nhau',
   chồngModal.sốÔ > 0 && chồngModal.lỗi.length === 0,
   chồngModal.sốÔ + ' ô' + (chồngModal.lỗi.length ? ' · ' + chồngModal.lỗi.join(' · ') : ''));

/* TRẦN LÀ BẮT BUỘC: lưu mà bỏ trống thì modal không được đóng. */
const cònMở = await page.evaluate(() => {
  document.getElementById('tm-ref').value =
    [...document.getElementById('tm-ref').options].map(o => o.value).find(v => v.includes(':'));
  tmSave();
  return document.querySelectorAll('.overlay').length;
});
ok('bỏ trống trần thì modal không đóng', cònMở >= 2, cònMở + ' tầng hộp thoại');

const đọcRa = await page.evaluate(() => {
  document.getElementById('tm-amt').value = '5000';
  document.getElementById('tm-period').value = '24';
  document.getElementById('tm-scope').value = 'shared';
  tmSave();
  return pcRead();
});
ok('lưu modal thì bảng nhận đúng một dòng đủ trường',
   Array.isArray(đọcRa) && đọcRa.length === 1 && đọcRa[0].cap_amount === 5000
   && đọcRa[0].cap_window_hours === 24 && đọcRa[0].cap_scope === 'shared',
   JSON.stringify(đọcRa));

const nhãnHàng = await page.evaluate(() =>
  [...document.querySelectorAll('#pc-rows tr td')].map(t => t.textContent.trim()));
ok('hàng hiện nhãn trần đã cài, không hiện ô nhập',
   nhãnHàng.length === 4 && /5/.test(nhãnHàng[1]) && /Chung cả đợt/.test(nhãnHàng[1]),
   JSON.stringify(nhãnHàng[1] || ''));

/* BẢNG CHỈ MANG CHỮ, và phép đếm này phải đứng SAU khi bảng đã có hàng.
 *
 * BÀI HỌC ĐO ĐƯỢC: bản đầu đặt nó ngay sau khi mở hộp thoại, lúc bảng còn
 * rỗng, nên nó đếm 0 và luôn xanh. Đột biến nhồi lại một <select> vào ô Trần đã
 * đi qua nó không một tiếng nào — cùng lúc phép đo chồng lấn bên dưới đếm 3 ô
 * thay vì 2, tức cái <select> ấy CÓ mặt thật. Một phép kiểm đặt trước lúc có dữ
 * liệu để đo là một phép kiểm không đo gì.
 *
 * Nó giữ cho lối nhồi điều khiển vào ô bảng không quay lại: đo được lối ấy làm
 * hai <select> đè nhau 104x33 px và một cái lòi khỏi ô 129 px, trong khi mọi
 * phép đo bề rộng vẫn đạt. */
const ôTrongBảng = await page.evaluate(() =>
  document.querySelectorAll('#pc-box tbody input, #pc-box tbody select').length);
ok('bảng credential không còn ô nhập nào, mọi thứ cài trong modal', ôTrongBảng === 0,
   ôTrongBảng + ' ô nhập');

const chồngGói = await soChongLan(page, '#pc-box');
ok('hàng credential của gói không có ô nào đè nhau hay lòi khỏi ô',
   chồngGói.lỗi.length === 0,
   chồngGói.sốÔ + ' ô' + (chồngGói.lỗi.length ? ' · ' + chồngGói.lỗi.join(' · ') : ''));

/* KHÔNG CÒN Ô TEXT PHÂN CÁCH BẰNG PHẨY.
 *
 * Model cho phép và IP được phép từng là hai ô text đòi người vận hành tự gõ
 * "claude-sonnet-4, claude-opus-4". Ô ấy không biết host đang phục vụ model
 * nào, không nói được model nào đã hết giá, và một dấu phẩy gõ thiếu biến hai
 * mục thành một mục không tồn tại mà không ai báo. Tầng key đã dùng bộ chọn
 * thật từ trước; hai gate dưới đây giữ cho tầng gói không tụt lại. */
const ôPhẩy = await page.evaluate(() => ({
  models: !!document.getElementById('pk-models'),
  ips: !!document.getElementById('pk-ips'),
  nhãnModels: (document.getElementById('pk-models-nhan') || {}).textContent || '',
  nhãnIPs: (document.getElementById('pk-ips-nhan') || {}).textContent || '',
}));
ok('hộp thoại gói không còn ô text cho model và IP',
   ôPhẩy.models === false && ôPhẩy.ips === false, JSON.stringify(ôPhẩy));
ok('hai trường ấy hiện bằng CHỮ, có nhãn đọc được',
   ôPhẩy.nhãnModels.length > 0 && ôPhẩy.nhãnIPs.length > 0,
   JSON.stringify([ôPhẩy.nhãnModels, ôPhẩy.nhãnIPs]));

/* Bấm Chọn mở đúng bộ chọn model của tầng key, và nó phải có MỤC THẬT: một bộ
 * chọn rỗng là một ô text khó dùng hơn. */
await page.evaluate(() => pkChonModel());
await page.waitForTimeout(800);
const bộChọn = await page.evaluate(() => {
  const t = document.getElementById('ds-models');
  return {có: !!t, mục: t ? t.querySelectorAll('input[type=checkbox]').length : 0};
});
ok('nút Chọn mở bộ chọn model có mục thật',
   bộChọn.có && bộChọn.mục > 0, JSON.stringify(bộChọn));

/* Chọn hai model rồi Xong: nhãn phải đổi, và thân yêu cầu phải mang MẢNG. */
const sauChọn = await page.evaluate(() => {
  const ô = [...document.querySelectorAll('#ds-models input[type=checkbox]')].slice(0, 2);
  ô.forEach(x => { x.checked = true; mpChanged(x); });
  const đãTick = ô.map(x => x.value);
  dsLuuModel();
  return {đãTick, nhãn: (document.getElementById('pk-models-nhan') || {}).textContent || '',
          nháp: _pkDraft.allowed_models};
});
ok('chọn model xong thì nhãn và nháp đều đổi',
   sauChọn.nháp.length === 2 && /2 mục/.test(sauChọn.nhãn),
   JSON.stringify(sauChọn));
ok('nháp giữ MẢNG tên model, không phải một chuỗi',
   Array.isArray(sauChọn.nháp) && sauChọn.nháp.every(x => typeof x === 'string' && !x.includes(',')),
   JSON.stringify(sauChọn.nháp));

const trànGói = await page.evaluate(() => {
  const d = document.querySelector('.dialog-body');
  return d ? Math.max(0, d.scrollWidth - d.clientWidth) : -1;
});
ok('hộp thoại gói không tràn ngang', trànGói >= 0 && trànGói <= 2, '(tràn ' + trànGói + 'px)');

await page.screenshot({ path: `${OUT}/10-goi-credential.png`, fullPage: true });
const racGói = await chuRac(page);
ok('hộp thoại gói không in chữ rác của JavaScript', racGói.length === 0,
   JSON.stringify(racGói.slice(0, 4)));
await page.keyboard.press('Escape');
await page.waitForTimeout(800);

// ---------------------------------------------- vòng đời gói
//
// Soi thứ webcheck không thấy: gói đã ngừng bán có rời bảng danh mục và hiện
// ra ở bảng riêng của nó không, và hộp thoại sửa có NÓI RÕ hậu quả không.
//
// Cho một gói ngừng bán qua ĐÚNG tuyến thật (/packages/retire) chứ không ghi
// thẳng cột: kiểm một trạng thái mà không phép nào trong bản chạy tạo ra là
// kiểm một thứ không tồn tại. Bản sao dữ liệu sẽ mang thay đổi này, và nó chết
// cùng bản sao.
/* PHẠM VI MODEL PHẢI SỐNG QUA HỘP SỬA GÓI. Bản đầu của PR 3 nạp các dòng vào
 * hộp sửa mà bỏ mất phạm vi, nên mở một gói có phạm vi rồi bấm Lưu là xoá nó.
 * Tạo gói qua ĐÚNG tuyến thật trên bản sao rồi đọc lại ô trong hộp thoại. */
await page.evaluate(() => navigate('packages'));
await page.waitForTimeout(2500);
const góiPhạmVi = await page.evaluate(async () => {
  const nhà = ((await apiGet('/cpa/auths')).auths || []).map(a => a.provider).find(Boolean);
  const r = await apiPost('/packages', {name: 'uicheck phạm vi', price_credit: 0, visible: false,
    windows: [{dimension: 'token', total_amount: 1000, window_hours: 24},
              {dimension: 'token', total_amount: 100, window_hours: 24, scope_models: ['claude-opus-*']},
              {dimension: 'token', total_amount: 50, window_hours: 24, scope_refs: nhà ? [nhà] : []}].slice(0, nhà ? 3 : 2)});
  window.__nhaPhamVi = nhà || '';
  return (r.package || {}).id || '';
});
if (góiPhạmVi) {
  await page.evaluate(() => navigate('packages'));
  await page.waitForTimeout(2500);
  await page.evaluate(id => showPackageForm(id), góiPhạmVi);
  await page.waitForTimeout(1500);
  const ôPhạmVi = await page.evaluate(() => [...document.querySelectorAll('.pk-scope')].map(i => JSON.parse(i.value || '[]').join(',')).sort());
  ok('hộp sửa gói giữ phạm vi model của từng dòng',
     JSON.stringify([...new Set(ôPhạmVi)]) === JSON.stringify(['', 'claude-opus-*']), JSON.stringify(ôPhạmVi));
  /* Và sống qua LẦN LƯU. Form từng dựng lại từng dòng mà bỏ sót "Nguồn áp dụng", nên
   * hạn mức riêng của một nhà cung cấp thành hạn mức của mọi nguồn, và sửa mỗi phần mô
   * tả cũng sinh một gói mới. Gõ và bấm thật, rồi đọc lại từ máy chủ. */
  await page.fill('#pk-desc', 'đổi mỗi mô tả');
  await page.locator('#pk-luu').click();
  await page.waitForTimeout(1800);
  const sauLưu = await page.evaluate(async id => {
    const list = (await apiGet('/packages')).packages || [];
    const p = list.find(x => x.id === id) || {};
    return { nhà: window.__nhaPhamVi, moTa: p.description, nghỉ: Number(p.retired_at || 0), cùngTên: list.filter(x => x.name === 'uicheck phạm vi').length,
      nguồn: (p.windows || []).flatMap(w => w.scope_refs || []) };
  }, góiPhạmVi);
  ok('lưu gói giữ "Nguồn áp dụng" của từng dòng, và đổi mô tả không sinh gói mới',
     sauLưu.nhà && sauLưu.moTa === 'đổi mỗi mô tả' && !sauLưu.nghỉ && sauLưu.cùngTên === 1
     && JSON.stringify(sauLưu.nguồn) === JSON.stringify([sauLưu.nhà]), JSON.stringify(sauLưu));
  await page.evaluate(() => closeAllDialogs());
}

await page.evaluate(() => navigate('packages'));
await page.waitForTimeout(2500);
const góiNgừng = await page.evaluate(async () => {
  const r = await apiGet('/packages');
  const p = (r.packages || []).find(x => !Number(x.retired_at || 0));
  if (!p) return null;
  await apiPost('/packages/retire', {id: p.id});
  return {id: p.id, name: p.name};
});
if (!góiNgừng) {
  console.log('BỎ QUA  vòng đời gói: bản sao không có gói nào đang bán');
} else {
  await page.evaluate(() => navigate('packages'));
  await page.waitForTimeout(2500);

  const khối = await page.evaluate(() => {
    // sectionHead vẽ tiêu đề bằng h2 trong .section-title, KHÔNG phải h3.
    // Đọc sai thẻ là một phép kiểm luôn đỏ bất kể mã đúng hay sai.
    const heads = [...document.querySelectorAll('.section-title h2')].map(h => h.textContent.trim());
    const tables = [...document.querySelectorAll('table')].map(t => ({
      cột: [...t.querySelectorAll('th')].map(x => x.textContent.trim()),
      dòng: [...t.querySelectorAll('tbody tr')].map(r => r.innerText.replace(/\s+/g, ' ')),
    }));
    return {heads, tables};
  });
  ok('trang Gói có khối gói đã ngừng bán',
     khối.heads.some(h => /ngừng bán/i.test(h)), JSON.stringify(khối.heads));

  const bảngNgừng = khối.tables.find(t => t.cột.includes('Dòng còn phục vụ'));
  ok('bảng gói đã ngừng bán đúng tên cột đã chốt',
     !!bảngNgừng && JSON.stringify(bảngNgừng.cột) === JSON.stringify(
       ['Gói', 'Dòng còn phục vụ', 'Dòng đã xám', 'Trạng thái xoá', 'Giá', '']),
     JSON.stringify(bảngNgừng && bảngNgừng.cột));
  ok('gói vừa ngừng bán nằm trong bảng đó',
     !!bảngNgừng && bảngNgừng.dòng.some(d => d.includes(góiNgừng.name)),
     JSON.stringify(bảngNgừng && bảngNgừng.dòng.slice(0, 2)));

  const bảngBán = khối.tables.find(t => t.cột.includes('Kiểu hạn mức'));
  ok('gói đã ngừng bán KHÔNG còn trong bảng danh mục',
     !!bảngBán && !bảngBán.dòng.some(d => d.includes(góiNgừng.name)),
     JSON.stringify(bảngBán && bảngBán.cột));

  /* HỘP SỬA GÓI NÓI ĐÚNG ĐIỀU SẼ XẢY RA (người vận hành chốt 2026-10-05): chỉ đổi phần
   * trưng bày thì nút là "Lưu" và gói giữ nguyên mã; đổi nội dung thì cảnh báo
   * hiện ra và nút nói tạo gói mới. Bấm và gõ thật vào ô, không gọi hàm của
   * trang: thứ cần đo là cái người vận hành thấy khi tay chạm vào. */
  const cònBán = await page.evaluate(async () => {
    const r = await apiGet('/packages');
    const p = (r.packages || []).find(x => !Number(x.retired_at || 0));
    return p ? p.id : '';
  });
  ok('sửa gói: bản sao còn gói đang bán để soi', !!cònBán);
  if (cònBán) {
    await page.evaluate(id => showPackageForm(id), cònBán);
    await page.waitForTimeout(2500);
    const hộpNói = () => page.evaluate(() => {
      const c = document.getElementById('pk-canhbao');
      return {
        cảnh: !!c && getComputedStyle(c).display !== 'none'
          && /tạo một gói mới/i.test(c.textContent) && /ngừng bán/i.test(c.textContent),
        nút: ((document.getElementById('pk-luu') || {}).textContent || '').trim(),
      };
    });
    const đầu = await hộpNói();
    ok('sửa gói: mở ra chưa đổi gì thì nút là Lưu, không cảnh báo tạo gói mới',
       !đầu.cảnh && đầu.nút === 'Lưu', JSON.stringify(đầu));
    await page.click('label.toggle:has(#pk-visible)');
    const bậtTắt = await hộpNói();
    ok('sửa gói: bật tắt hiển thị vẫn là Lưu tại chỗ',
       !bậtTắt.cảnh && bậtTắt.nút === 'Lưu', JSON.stringify(bậtTắt));
    const giáCũ = await page.inputValue('#pk-price');
    await page.fill('#pk-price', String(Number(giáCũ || 0) + 1));
    const đổiGiá = await hộpNói();
    ok('sửa gói: đổi giá thì cảnh báo hiện và nút nói tạo gói mới',
       đổiGiá.cảnh && /tạo gói mới/i.test(đổiGiá.nút), JSON.stringify(đổiGiá));
    await page.fill('#pk-price', giáCũ);
    const vềLại = await hộpNói();
    ok('sửa gói: trả giá về như cũ thì nút về Lưu', !vềLại.cảnh && vềLại.nút === 'Lưu', JSON.stringify(vềLại));
    const tràn = await page.evaluate(() => {
      const d = document.querySelector('.dialog-body');
      return d ? Math.max(0, d.scrollWidth - d.clientWidth) : -1;
    });
    ok('hộp thoại sửa gói không tràn ngang', tràn >= 0 && tràn <= 2, '(tràn ' + tràn + 'px)');
    await page.screenshot({ path: `${OUT}/11-goi-vong-doi.png`, fullPage: true });
    const racVòngĐời = await chuRac(page);
    ok('hộp thoại sửa gói không in chữ rác của JavaScript', racVòngĐời.length === 0,
       JSON.stringify(racVòngĐời.slice(0, 4)));

    // Lưu THẬT khi chỉ đổi hiển thị: gói giữ mã, danh mục không thêm gói nào.
    const đọcGói = () => page.evaluate(async id => {
      const r = await apiGet('/packages');
      const ds = r.packages || [];
      const g = ds.find(x => x.id === id);
      return {n: ds.length, hiện: g ? g.visible : null, ngừng: g ? Number(g.retired_at || 0) : -1};
    }, cònBán);
    const trước = await đọcGói();
    await page.click('#pk-luu');
    await page.waitForTimeout(2200);
    const sau = await đọcGói();
    ok('sửa gói: lưu khi chỉ đổi hiển thị thì giữ mã gói, không sinh gói mới',
       sau.n === trước.n && sau.ngừng === 0 && sau.hiện === !trước.hiện, JSON.stringify({trước, sau}));
    // Trả hiển thị về như cũ bằng chính đường ấy, để các khối sau thấy quầy như trước.
    await page.evaluate(id => showPackageForm(id), cònBán);
    await page.waitForTimeout(2200);
    await page.click('label.toggle:has(#pk-visible)');
    await page.click('#pk-luu');
    await page.waitForTimeout(2200);
    const trảLại = await đọcGói();
    ok('sửa gói: trả hiển thị về như cũ được, vẫn không sinh gói mới',
       trảLại.n === trước.n && trảLại.hiện === trước.hiện, JSON.stringify(trảLại));
  }
}

// ---------------------------------------------- tạo key từ hộp thoại
/* TẠO KEY PHẢI ĐI HẾT ĐƯỜNG CỦA NGƯỜI BẤM: mở hộp thoại, điền, bấm nút.
 *
 * Ngày 2026-09-25 tạo key hỏng ở mọi cách chọn gói: máy chủ đòi gói đi cùng
 * POST /keys mà hộp thoại vẫn gửi gói ở lời gọi
 * thứ hai, nên lời gọi đầu luôn bị từ chối. Phép kiểm phía API xanh suốt năm
 * ngày vì không phép kiểm nào bấm hộp thoại. Chạy trên bản sao dữ liệu nên key
 * sinh ra ở đây không chạm tệp thật. */
const taoKeyTuHop = async (cách) => {
  await page.evaluate(() => navigate('keys'));
  await page.waitForTimeout(2000);
  let thân = null;
  const nghe = req => {
    if (req.method() === 'POST' && new URL(req.url()).pathname.endsWith('/keys')) thân = req.postDataJSON();
  };
  page.on('request', nghe);
  const chọn = await page.evaluate((cách) => {
    document.querySelectorAll('#toasts .toast').forEach(t => t.remove());
    showCreateKey();
    if (cách === 'gói') {
      const gói = (_pkgCache || []).find(p => !Number(p.retired_at || 0) && (p.windows || []).length);
      if (!gói) return {bỏ: 'bản sao dữ liệu không có gói nào đang bán'};
      const s = document.getElementById('ck-pkg');
      s.value = gói.id;
      s.dispatchEvent(new Event('change'));
      return {gói: gói.id};
    }
    document.querySelector('.ck-amt').value = '1000000';
    return {};
  }, cách);
  if (chọn.bỏ) {
    page.off('request', nghe);
    console.log(`BỎ QUA tạo key bằng ${cách}: ${chọn.bỏ}`);
    return null;
  }
  await page.locator('.overlay .dialog-actions .btn.primary', { hasText: 'Tạo key' }).last().click();
  await page.waitForTimeout(2500);
  page.off('request', nghe);
  const kq = await page.evaluate(() => ({
    đầu: [...document.querySelectorAll('.overlay .dialog-head h2')].map(h => h.innerText.trim()),
    lỗi: [...document.querySelectorAll('#toasts .toast.bad')].map(t => t.innerText.trim().slice(0, 140)),
  }));
  await page.evaluate(() => closeAllDialogs());
  return { ...kq, thân, gói: chọn.gói };
};
for (const cách of ['dòng hạn mức tự khai', 'gói']) {
  const kq = await taoKeyTuHop(cách);
  if (!kq) continue;
  /* Gói có sẵn chỉ gửi MÃ GÓI: máy chủ dựng lời gắn từ chính gói trong danh
   * mục. Bản trước chép các dòng ở đây và gói gắn vào mất model và rpm. */
  const gắn = kq.thân && kq.thân.attach;
  ok(`tạo key bằng ${cách}: gói đi cùng lời gọi tạo key`,
     !!gắn && (cách === 'gói'
       ? (gắn.package_id === kq.gói && !gắn.lines)
       : (gắn.lines || []).length > 0),
     JSON.stringify(gắn));
  ok(`tạo key bằng ${cách}: tạo xong và hiện chuỗi key`,
     kq.đầu.includes('Key đã tạo') && kq.lỗi.length === 0,
     JSON.stringify({đầu: kq.đầu, lỗi: kq.lỗi}));
}

/* CHỦ KEY KHÔNG CÓ TRONG 500 NGƯỜI MỚI NHẤT. Ô chọn không có chủ hiện tại thì trình
 * duyệt chọn sẵn người đầu danh sách, và lưu mỗi cái tên là chuyển key cho họ. */
{
  await page.evaluate(() => navigate('keys'));
  await page.waitForTimeout(2000);
  const chủ = await page.evaluate(async () => {
    const k = ((await apiGet('/keys')).keys || [])[0];
    if (!k) return null;
    window.__giuUser = _usersCache.slice();
    _usersCache = _usersCache.filter(u => u.id !== k.user_id);
    if (!_usersCache.length) _usersCache = [{ id: 'u_la', username: 'nguoi-la' }];
    await editKeyInfo(k.id);
    const s = document.getElementById('ki-user');
    const kq = { muốn: k.user_id, chọn: s.value, chữ: s.selectedOptions[0].textContent, đầu: s.options.length };
    closeAllDialogs(); _usersCache = window.__giuUser;
    return kq;
  });
  if (!chủ) console.log('BỎ QUA  chủ key ngoài danh sách: bản sao không có key nào');
  else ok('đổi tên key: chủ ngoài danh sách vẫn được chọn sẵn, hiện bằng tên', chủ.chọn === chủ.muốn && !!chủ.chữ && chủ.đầu > 1, JSON.stringify(chủ));
}

/* BẤM ĐÚP "NẠP" chỉ gửi một lệnh. Chặn ở mạng nên không khoản nào được ghi. */
{
  let lệnh = 0;
  await page.route('**/users/recharge', async r => {
    lệnh++;
    await new Promise(x => setTimeout(x, 700));
    await r.fulfill({ status: 200, contentType: 'application/json', body: '{"user_id":"u","balance":1000000}' });
  });
  await page.evaluate(() => rechargeUser((_usersCache[0] || {}).id || 'u'));
  await page.waitForTimeout(300);
  await page.locator('.overlay .dialog-actions .btn.primary', { hasText: 'Nạp' }).last().dblclick();
  await page.waitForTimeout(1600);
  const sau = await page.evaluate(() => ({ hộp: document.querySelectorAll('.overlay').length, xấu: document.querySelectorAll('#toasts .toast.bad').length }));
  ok('bấm đúp "Nạp" gửi đúng một lệnh, hộp đóng và không báo lỗi', lệnh === 1 && sau.hộp === 0 && sau.xấu === 0, JSON.stringify({ lệnh, ...sau }));
  await page.unroute('**/users/recharge');
}

// ---------------------------------------------- trang hệ thống
await page.evaluate(() => navigate('system'));
await page.waitForTimeout(2000);
await page.evaluate(() => sysTabPick('settings'));
await page.waitForTimeout(2500);
ok('trang Hệ thống KHÔNG còn ô hệ số hold cũ',
   (await page.$('#st-holdscale')) === null);

/* NÚT BỎ QUA CREDENTIAL ĐÃ CẠN: ba điều, và điều thứ ba dễ hỏng nhất.
 *
 * Một nút vẽ ra được mà saveSettings không gửi khoá của nó thì bật xong tải
 * lại trang là mất, và không phép kiểm cú pháp nào thấy được chuyện ấy. Vì
 * vậy phép kiểm cuối đọc chính thân yêu cầu mà trang gửi đi. */
const nutCan = await page.$('#st-skipcan');
ok('trang Hệ thống có nút bỏ qua credential đã cạn', nutCan !== null);
if (nutCan) {
  ok('nút bỏ qua credential đã cạn MẶC ĐỊNH TẮT',
     (await nutCan.isChecked()) === false);

  const thanGui = await page.evaluate(async () => {
    const that = window.fetch;
    let than = null;
    window.fetch = (url, opt) => {
      if (String(url).endsWith('/settings') && opt && opt.method === 'POST') than = opt.body;
      return Promise.reject(new Error('phep kiem chan lai, khong ghi that'));
    };
    document.getElementById('st-skipcan').checked = true;
    try { await saveSettings(); } catch (e) { /* chặn lại là có ý */ }
    window.fetch = that;
    return than;
  });
  let khoaGui = null;
  try { khoaGui = JSON.parse(thanGui || '{}').skip_exhausted_credentials; } catch (e) { /* để null */ }
  ok('bật nút rồi lưu thì trang GỬI khoá skip_exhausted_credentials',
     khoaGui === 'true', JSON.stringify(khoaGui));
}
await page.evaluate(() => navigate('system'));
await page.waitForTimeout(1500);
await page.evaluate(() => sysTabPick('settings'));
await page.waitForTimeout(2000);
await page.screenshot({ path: `${OUT}/04-he-thong.png` });

/* HAI CÀI ĐẶT MỚI PHẢI CÓ MẶT VÀ ĐI ĐƯỢC LÊN MÁY CHỦ.
 *
 * Có mặt trên màn hình là một nửa; nửa còn lại là nút Lưu có gửi chúng đi
 * không. Một ô hiện ra mà saveSettings quên đưa vào thân yêu cầu thì người vận
 * hành bấm Lưu, thấy báo thành công, và cài đặt không hề đổi - đúng loại lỗi
 * "giao diện nói dối" mà kho này đã gặp ở cột chủ key. */
const oCaiDatMoi = await page.evaluate(() => ({
  moi: !!document.querySelector('#st-invite'),
  tran: (document.querySelector('#st-authrpm') || {}).value,
}));
ok('tab Cài đặt có công tắc chỉ nhận người được mời', oCaiDatMoi.moi);
ok('tab Cài đặt có ô trần lượt xác thực', oCaiDatMoi.tran !== undefined,
  JSON.stringify(oCaiDatMoi.tran));

/* SAO LƯU VÀ PHỤC HỒI NÓI ĐÚNG VIỆC ĐÃ LÀM. Bản trước báo "Phục hồi xong" trong
 * khi máy chủ mới chỉ đặt tệp cạnh dữ liệu đang chạy, và bản sao lưu lớn đi qua bộ
 * nhớ của CPA. Hai câu trả lời của máy chủ dựng bằng route: phép soi này hỏi trang
 * nói gì, còn việc của máy chủ có phép kiểm Go. */
{
  await page.evaluate(() => { sysTab = 'backup'; return navigate('system'); });
  await page.waitForTimeout(900);
  const trảJSON = thân => route => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(thân) });
  await page.route('**/backup', trảJSON({ path: '/srv/cpa/mkp.db.backup-20260101-000000', bytes: 2001485824, message: 'Chép nó sang máy khác rồi xoá ở đây.' }));
  await page.route('**/restore', trảJSON({ path: '/srv/cpa/mkp.db.restored-1', bytes: 4096, restart_required: true, message: 'Dừng máy chủ, xoá mkp.db-wal và mkp.db-shm, đổi tên tệp trên thành mkp.db, rồi khởi động lại.' }));
  const hộp = () => page.evaluate(() => { const d = [...document.querySelectorAll('.overlay .dialog')].pop(); return d ? d.innerText.replace(/\s+/g, ' ') : ''; });
  await page.locator('#sao-luu').click();
  await page.waitForTimeout(700);
  const lớn = await hộp();
  ok('nút Tạo bản sao lưu bấm lại được sau khi xong', await page.evaluate(() => {
    const n = document.getElementById('sao-luu'); return !n.disabled && n.innerText.trim() === 'Tạo bản sao lưu'; }));
  ok('bản sao lưu lớn: hộp thoại nói tệp nằm ở đâu trên máy chủ', lớn.includes('/srv/cpa/mkp.db.backup-20260101-000000') && lớn.includes('1.909 MB') && /xoá ở đây/.test(lớn), JSON.stringify(lớn.slice(0, 220)));
  await page.screenshot({ path: `${OUT}/09-sao-luu.png` });
  await page.evaluate(() => closeDialog());
  await page.setInputFiles('#restore-file', { name: 'cu.db', mimeType: 'application/octet-stream', buffer: Buffer.from('SQLite format 3\0') });
  await page.locator('button', { hasText: 'Gửi tệp phục hồi' }).click();
  await page.waitForTimeout(400);
  await page.locator('.overlay button', { hasText: 'Gửi tệp' }).last().click();
  await page.waitForTimeout(900);
  const phục = await hộp();
  const báo = await page.evaluate(() => [...document.querySelectorAll('#toasts .toast')].map(x => x.textContent.trim()).join(' | '));
  ok('gửi tệp phục hồi: nói chưa thay dữ liệu và hiện các bước còn lại, không báo xong', /chưa thay dữ liệu/.test(phục) && phục.includes('/srv/cpa/mkp.db.restored-1') && /khởi động lại/.test(phục) && !/Phục hồi xong/.test(báo + phục), JSON.stringify({ phục: phục.slice(0, 260), báo }));
  await page.screenshot({ path: `${OUT}/09b-phuc-hoi.png` });
  await page.evaluate(() => closeDialog());
  await page.unroute('**/backup'); await page.unroute('**/restore');
  /* Trả trang về tab Cài đặt: các phép soi ngay sau đứng ở đó. */
  await page.evaluate(() => { sysTab = 'settings'; return navigate('system'); });
  await page.waitForTimeout(1200);
}

/* THẺ TELEGRAM NÓI BOT ĐÃ NỐI HAY CHƯA. Trạng thái hỏi thẳng cổng đang chạy;
 * mkpdev chạy bot giả nên là "Đã nối". Bản trước chỉ có các ô, và đủ mọi ô mà
 * không gì nhận /start. Ô bí mật đăng nhập và bước /setdomain của BotFather là
 * của đường cũ, đã bỏ. */
const theTg = await page.evaluate(() => {
  const the = [...document.querySelectorAll('.card')].find(c => ((c.querySelector('.card-head h3') || {}).textContent || '').trim() === 'Telegram');
  return the ? { noi: /Đã nối/i.test(the.textContent), oBiMat: !!the.querySelector('#st-tglogin'),
                 botFather: /setdomain|Bot domain invalid/.test(the.textContent) } : null;
});
ok('thẻ Telegram ở Cài đặt nói bot đã nối, không còn ô bí mật đăng nhập hay bước BotFather',
   !!theTg && theTg.noi && !theTg.oBiMat && !theTg.botFather, JSON.stringify(theTg));

/* BẮT Ở TẦNG MẠNG, không thay hàm trong trang.
 *
 * Bản đầu của phép kiểm này ghi đè window.apiPost và nó ĐỎ oan: apiPost khai
 * bằng const nên nó nằm trong phạm vi tệp chứ không phải thuộc tính của window,
 * và phép ghi đè tạo ra một thuộc tính khác chẳng ai gọi. Thân yêu cầu thật là
 * thứ duy nhất trả lời được câu "nút Lưu có gửi nó đi không". */
let thanLuu = null;
const batLuu = r => { if (r.method() === 'POST' && /\/settings$/.test(r.url())) {
  try { thanLuu = JSON.parse(r.postData() || '{}'); } catch (e) { thanLuu = {}; } } };
page.on('request', batLuu);
await page.evaluate(() => saveSettings());
await page.waitForTimeout(1800);
page.off('request', batLuu);
ok('nút Lưu gửi cả hai cài đặt mới lên máy chủ',
  !!thanLuu && thanLuu.registration_require_invite !== undefined
    && thanLuu.public_auth_rpm !== undefined,
  JSON.stringify(thanLuu
    ? { moi: thanLuu.registration_require_invite, tran: thanLuu.public_auth_rpm }
    : null));

/* Ô BÍ MẬT PHẢI TỰ SINH ĐƯỢC, ĐỌC ĐƯỢC, VÀ ĐI LÊN MÁY CHỦ.
 *
 * Đo trên ô bí mật NẠP VÍ: ô bí mật đăng nhập đã bỏ cùng đường đăng nhập chờ
 * bot ngoài (người vận hành chốt 2026-10-04), còn bộ Tự sinh + Sao chép vẫn là một khối
 * dùng chung nên phép đo giữ nguyên.
 *
 * Người vận hành không nên phải tự nghĩ ra một chuỗi bí mật. Ba điều dễ hỏng
 * mà không phép kiểm cú pháp nào thấy: một hàm sinh trả chuỗi CỐ ĐỊNH, một ô
 * để nguyên kiểu password nên chuỗi vừa sinh không đọc được để dán sang bot,
 * và một chuỗi sinh xong mà nút Lưu không gửi đi.
 *
 * KHÔNG in chuỗi ra log, chỉ in độ dài: đây là bản sao nhưng thói quen in bí
 * mật ra log là thói quen sẽ theo sang bản thật. */
const oBiMatDo = await page.evaluate(() => {
  const el = document.getElementById('st-tgsecret');
  if (!el) return { khong: 'không thấy ô bí mật nạp ví' };
  const hop = el.closest('.ctl') || el.parentElement;
  const nut = [...hop.querySelectorAll('button')];
  const ten = nut.map(b => b.innerText.trim());
  const nutSinh = nut.find(b => /tự sinh/i.test(b.innerText));
  if (!nutSinh) return { khong: 'không thấy nút tự sinh', ten };
  nutSinh.click();
  const lan1 = el.value, kieu1 = el.type;
  nutSinh.click();
  const lan2 = el.value;
  return { ten, kieu1, dai1: lan1.length, dai2: lan2.length,
           khac: lan1 !== lan2, cuoi: lan2 };
});
if (oBiMatDo.khong) {
  ok('ô bí mật nạp ví có nút tự sinh', false,
     oBiMatDo.khong + ' ' + JSON.stringify(oBiMatDo.ten || []));
} else {
  ok('ô bí mật nạp ví có cả nút tự sinh và nút sao chép',
     oBiMatDo.ten.some(x => /tự sinh/i.test(x)) && oBiMatDo.ten.some(x => /sao chép/i.test(x)),
     JSON.stringify(oBiMatDo.ten));
  ok('bấm Tự sinh thì ô có chuỗi đủ dài', oBiMatDo.dai1 >= 20, 'dài ' + oBiMatDo.dai1);
  /* Chuỗi vừa sinh phải ĐỌC ĐƯỢC: nó còn phải dán sang bot. Để nguyên kiểu
   * password thì người vận hành chỉ thấy một hàng dấu chấm. */
  ok('chuỗi vừa sinh hiện ra để đọc được', oBiMatDo.kieu1 === 'text', oBiMatDo.kieu1);
  /* CHỐT ĐẮT NHẤT CỦA KHỐI: một hàm trả chuỗi cố định vẫn làm mọi chốt trên
   * xanh, nên phải sinh hai lần rồi so. */
  ok('hai lần sinh ra hai chuỗi khác nhau', oBiMatDo.khac,
     'hai chuỗi dài ' + oBiMatDo.dai1 + ' và ' + oBiMatDo.dai2);

  let thanBiMat = null;
  const batBiMat = r => { if (r.method() === 'POST' && /\/settings$/.test(r.url())) {
    try { thanBiMat = JSON.parse(r.postData() || '{}'); } catch (e) { thanBiMat = {}; } } };
  page.on('request', batBiMat);
  await page.evaluate(() => saveSettings());
  await page.waitForTimeout(1800);
  page.off('request', batBiMat);
  ok('lưu xong thì trang GỬI ĐÚNG chuỗi vừa sinh lên máy chủ',
     !!thanBiMat && thanBiMat.telegram_webhook_secret === oBiMatDo.cuoi,
     'gửi ' + String((thanBiMat || {}).telegram_webhook_secret || '').length + ' ký tự');
}

/* SỔ THAO TÁC NÓI KHOÁ CÀI ĐẶT NÀO ĐÃ ĐỔI (người vận hành yêu cầu 2026-10-06).
 *
 * Bấm Lưu thật trên tab Cài đặt sau khi đổi ba ô: công tắc chỉ nhận người được
 * mời, ô bí mật nạp ví, và ô header IP mang một chuỗi dài không có chỗ ngắt.
 * Trang gửi cả lô khoá, nên dòng sổ chỉ được có đúng ba khoá ấy. Bí mật chỉ ghi
 * "(đã đổi)" và không được có trong câu trả lời /audit. Chuỗi dài phải xuống
 * dòng trong ô Chi tiết thay vì kéo bảng tràn ngang. Xong thì trả ba khoá về
 * như cũ. Bí mật cũ lúc này là chuỗi khối trên vừa tự sinh, và không bị in ra. */
{
  const cũ = await page.evaluate(async () => (await apiGet('/settings')).settings || {});
  const hiện = v => v === undefined ? '(chưa có)' : (v === '' ? '(trống)' : v);
  const mờiMới = cũ.registration_require_invite === 'true' ? 'false' : 'true';
  const bíMật = 'phepkiem-so-' + Math.random().toString(36).slice(2, 12);
  const header = 'X-Phep-Kiem-So-' + 'A'.repeat(100);
  await page.evaluate(([m, s, h]) => {
    const ô = id => document.getElementById(id) || {};
    ô('st-invite').checked = m === 'true';
    ô('st-tgsecret').value = s;
    ô('st-ipheader').value = h;
  }, [mờiMới, bíMật, header]);
  await page.evaluate(() => saveSettings());
  await page.waitForTimeout(1800);
  /* Sổ chia trang, nên dòng mang IP của bản sao không chắc nằm cùng trang với dòng vừa
   * lưu. Hai lần đăng nhập sai, IPv4 và IPv6 đi trong chính header vừa khai, đặt chúng
   * ngay cạnh nhau. */
  for (const ip of ['203.0.113.9', '2001:db8:85a3:1234:5678:8a2e:370:7334']) {
    await fetch(PORTAL + 'auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json', [header]: ip },
      body: JSON.stringify({ username: 'phep-kiem-khong-co-that', password: 'khong-dung' }) });
  }
  await page.evaluate(() => sysTabPick('audit'));
  await page.waitForTimeout(2000);
  const sổ = await page.evaluate(async s => {
    const hàng = [...document.querySelectorAll('.tbl tbody tr')]
      .find(tr => ((tr.children[2] || {}).textContent || '').trim() === 'settings.set');
    const ô = hàng ? hàng.children[4] : null;
    const khung = ô ? ô.closest('.tbl') : null;
    const thô = JSON.stringify(await apiGet('/audit?action=settings.set&limit=20'));
    /* Đo tràn HAI LẦN: một lần ẩn mọi dòng settings.set, một lần hiện. Sổ trên
     * bản sao chép từ bản thật, nên bảng có thể đã tràn vì một dòng khác; điều
     * cần chứng minh là dòng settings.set không làm bảng rộng thêm. */
    const tràn = () => khung ? khung.scrollWidth - khung.clientWidth : null;
    const dòngSổ = khung ? [...khung.querySelectorAll('tbody tr')]
      .filter(tr => ((tr.children[2] || {}).textContent || '').trim() === 'settings.set') : [];
    dòngSổ.forEach(tr => { tr.style.display = 'none'; });
    const trànKhôngSổ = tràn();
    dòngSổ.forEach(tr => { tr.style.display = ''; });
    const cột = khung ? [...khung.querySelectorAll('thead th')].map((th, i) => Math.max(0,
      ...[...khung.querySelectorAll('tbody tr')].map(tr => (tr.children[i] || {}).scrollWidth || 0))) : [];
    /* Mỗi ô IPv4 nằm trên đúng MỘT dòng: getClientRects của chữ trả một hộp cho
     * mỗi dòng nó chiếm. Ngắt được ở bất kỳ đâu mà không có bề rộng tối thiểu
     * thì bảng bóp cột IP, và cả IPv4 cũng vỡ thành nhiều dòng. */
    const ôIPv4 = khung ? [...khung.querySelectorAll('tbody tr')]
      .map(tr => tr.children[5]).filter(td => td && /^[0-9.]+$/.test(td.textContent.trim())) : [];
    const ipv4NhiềuDòng = ôIPv4.filter(td => {
      const r = document.createRange(); r.selectNodeContents(td);
      return new Set([...r.getClientRects()].map(x => Math.round(x.top))).size > 1;
    }).length;
    return { chiTiết: ô ? ô.textContent.trim() : null, tràn: tràn(), trànKhôngSổ, cột,
             ipv4: ôIPv4.length, ipv4NhiềuDòng,
             ôTràn: ô ? ô.scrollWidth - ô.clientWidth : null, lộ: thô.includes(s) };
  }, bíMật);
  const muốn = `POST /settings: registration_require_invite ${hiện(cũ.registration_require_invite)} → ${mờiMới}; `
    + `telegram_webhook_secret (đã đổi); trusted_ip_header ${hiện(cũ.trusted_ip_header)} → ${header}`;
  /* Che mọi bí mật đã biết trước khi in: lúc bản vá làm lộ giá trị, dòng sổ in
   * ra log sẽ mang chính bí mật cũ, mà trên bản sao đó có thể là bí mật thật.
   * Thay đúng chuỗi đã biết bằng độ dài của nó, không đoán theo hình dạng. */
  const che = t => [cũ.telegram_webhook_secret, cũ.telegram_bot_token, cũ.telegram_login_secret, bíMật]
    .filter(Boolean).reduce((a, v) => a.split(v).join('<bí mật ' + v.length + ' ký tự>'), t || '');
  ok('Sổ thao tác: bấm Lưu Cài đặt chỉ ghi ba khoá vừa đổi, kèm cũ → mới',
     sổ.chiTiết === muốn, JSON.stringify(che(sổ.chiTiết)));
  ok('Sổ thao tác: bí mật nạp ví chỉ ghi "(đã đổi)", không có trong câu trả lời /audit',
     sổ.chiTiết !== null && sổ.lộ === false && !sổ.chiTiết.includes(bíMật), 'lộ ' + sổ.lộ);
  ok('Sổ thao tác: chi tiết dài xuống dòng trong ô, không làm bảng rộng thêm',
     sổ.ôTràn !== null && sổ.ôTràn <= 1 && sổ.tràn <= sổ.trànKhôngSổ + 1,
     JSON.stringify({ ôTràn: sổ.ôTràn, tràn: sổ.tràn, trànKhôngSổ: sổ.trànKhôngSổ, cột: sổ.cột }));
  /* Trước khi ô IP ngắt được thì dòng IPv6 38 ký tự làm bảng tràn 47px ở màn này,
   * kể cả khi ẩn hết dòng settings.set. */
  ok('Sổ thao tác: bảng không tràn ngang ở màn 1600px, kể cả dòng IPv6',
     sổ.tràn !== null && sổ.tràn <= 1, JSON.stringify({ tràn: sổ.tràn, cột: sổ.cột }));
  ok('Sổ thao tác: mỗi địa chỉ IPv4 nằm trên một dòng',
     sổ.ipv4 > 0 && sổ.ipv4NhiềuDòng === 0, JSON.stringify({ ipv4: sổ.ipv4, nhiềuDòng: sổ.ipv4NhiềuDòng }));
  await page.screenshot({ path: `${OUT}/04b-so-thao-tac.png` });
  await page.evaluate(c => apiPost('/settings', c), {
    registration_require_invite: cũ.registration_require_invite ?? 'false',
    telegram_webhook_secret: cũ.telegram_webhook_secret ?? '',
    trusted_ip_header: cũ.trusted_ip_header ?? '' });
}

/* NHỊP CỦA Ô TÌNH TRẠNG CÒN SỐNG. renderApp đặt nhịp 30 giây rồi gọi navigate(),
 * và bản trước navigate() dọn luôn nhịp ấy trước khi nó chạy lần nào: ô tình
 * trạng đứng yên ở số đọc lúc mở trang. */
{
  const giay = (Date.now() - nhipSucKhoe.tu) / 1000;
  const muon = Math.floor(giay / 30) - 1;
  ok('ô tình trạng tự đọc lại /health mỗi 30 giây', giay >= 90 && nhipSucKhoe.so >= muon,
     `${nhipSucKhoe.so} lượt trong ${Math.round(giay)} giây, cần ít nhất ${muon}`);
}

/* Ô TÌNH TRẠNG KHI KHOÁ MÃ HOÁ KHÔNG DÙNG ĐƯỢC.
 *
 * mkpdev dựng api.App trực tiếp và không đi qua core.Boot, nên SecretFault của
 * nó luôn rỗng: không có cách nào dựng trạng thái này từ phía máy chủ mà không
 * thêm một cờ chỉ để test. Thay vào đó chặn chính lời gọi /health trong trình
 * duyệt - đúng thứ hàm renderHealth đọc.
 *
 * Chạy trên MỘT TRANG RIÊNG rồi đóng, để phép chặn không đi theo các phép kiểm
 * sau. Có cả phép đối chứng khoá lành: thiếu nó thì một ô LÚC NÀO CŨNG đỏ vẫn
 * làm phép kiểm này xanh. */
for (const [tên, lỗi, muốnĐỏ] of [
  ['khoá hỏng', 'khoá mã hoá không giải được key đã lưu', true],
  ['khoá lành', '', false],
]) {
  const pk = await b.newPage({ viewport: { width: 1600, height: 900 } });
  await pk.route('**/health', async route => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ schema_version: 12, in_flight: 0, started_at: 1,
        now: 2, secret_fault: lỗi }),
    });
  });
  await pk.goto(ADMIN);
  await pk.evaluate(() => sessionStorage.setItem('mkp_key', 'mkpdev'));
  await pk.goto(ADMIN, { waitUntil: 'networkidle' });
  await pk.waitForTimeout(2000);
  const oTT = await pk.evaluate(() => {
    const el = document.querySelector('#nav-health');
    if (!el) return null;
    return { chu: el.innerText.trim(), do: !!el.querySelector('i.bad'),
      goiY: el.title || '' };
  });
  console.log(`    ô tình trạng (${tên}):`, JSON.stringify(oTT));
  if (muốnĐỏ) {
    ok('ô tình trạng đỏ khi khoá mã hoá không dùng được',
      !!oTT && oTT.do && /[Kk]hoá mã hoá/.test(oTT.chu), JSON.stringify(oTT && oTT.chu));
    ok('ô tình trạng nói lý do cụ thể trong tooltip',
      !!oTT && oTT.goiY === lỗi, JSON.stringify(oTT && oTT.goiY));
    await pk.screenshot({ path: `${OUT}/05-khoa-ma-hoa-hong.png` });
  } else {
    ok('khoá lành thì ô tình trạng vẫn là dòng bình thường',
      !!oTT && !oTT.do && /schema v/.test(oTT.chu), JSON.stringify(oTT && oTT.chu));
  }
  await pk.close();
}

// ---------------------------------------------- cổng người dùng
const p2 = await b.newPage({ viewport: { width: 1400, height: 1000 } });
const conLoi2 = [];
p2.on('console', m => { if (m.type() === 'error') conLoi2.push(m.text()); });
p2.on('pageerror', e => conLoi2.push('pageerror: ' + e.message));
await p2.goto(PORTAL, { waitUntil: 'networkidle' });
const demND = await veDem(p2);
const maND = await veMa(p2);
ok('trang người dùng: cột Request ID hiện 8 ký tự cuối, hai mã chung đầu vẫn khác nhau',
   maND[0] === maMuon(MA_THU[0]) && maND[1] === maMuon(MA_THU[1]) && maND[0] !== maND[1], JSON.stringify(maND));
ok('trang người dùng: ô Kết quả của lượt đếm nói đúng kết quả ở mọi nhánh',
   Object.keys(MUON_DEM).every(k => demND[k] === MUON_DEM[k]), JSON.stringify(demND));
await p2.waitForTimeout(2000);
await p2.screenshot({ path: `${OUT}/05-cong-nguoi-dung.png` });
ok('cổng người dùng vẽ được', (await p2.title()).length > 0, JSON.stringify(await p2.title()));

/* ĐO CHỒNG LẤN, không đo bề rộng.
 *
 * Bài học phải viết ra: bộ kiểm trước đo bề rộng TỪNG ô (phạm vi 140px, chu kỳ
 * 104px) và độ tràn ngang của hộp thoại (0px) — cả ba đều đạt trong khi hai ô
 * đang VẼ ĐÈ LÊN NHAU trên màn hình. Bề rộng đủ không nói gì về vị trí, và
 * `.tbl` có overflow-x riêng nên một ô lòi sang cột bên không làm trang tràn.
 *
 * Hai phép đo ở đây là hai cách một hàng bảng vỡ:
 *   1. hai điều khiển trong CÙNG một hàng giao nhau;
 *   2. một điều khiển vượt ra ngoài ô chứa nó, tức nó đang nằm trên cột bên.
 */
async function soChongLan(page, chọn){
  return await page.evaluate(sel => {
    const giao = (a, b) => {
      const w = Math.min(a.right, b.right) - Math.max(a.left, b.left);
      const h = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
      return w > 1 && h > 1 ? Math.round(w) + 'x' + Math.round(h) : null;
    };
    const lỗi = [];
    let sốÔ = 0;
    for (const hàng of document.querySelectorAll(sel + ' tbody tr')) {
      const ô = [...hàng.querySelectorAll('input, select, button')]
        .filter(e => e.offsetParent !== null);
      sốÔ += ô.length;
      for (let i = 0; i < ô.length; i++) {
        for (let j = i + 1; j < ô.length; j++) {
          const g = giao(ô[i].getBoundingClientRect(), ô[j].getBoundingClientRect());
          if (g) lỗi.push('đè nhau ' + g + ': ' + ô[i].tagName + '/' + ô[j].tagName);
        }
        const td = ô[i].closest('td');
        if (!td) continue;
        const r = ô[i].getBoundingClientRect(), o = td.getBoundingClientRect();
        const lòi = Math.round(Math.max(0, r.right - o.right) + Math.max(0, o.left - r.left));
        if (lòi > 2) lỗi.push('lòi khỏi ô ' + lòi + 'px: ' + ô[i].tagName);
      }
    }
    return {sốÔ, lỗi};
  }, chọn);
}

// ---------------------------------------------- trang danh sách key: tab
/* TAB LỌC TRÊN NHỮNG GÌ ĐÃ TẢI, và con số trên tab phải nói đúng phạm vi ấy.
 *
 * Trạng thái là nhãn DẪN XUẤT do máy chủ tính, không phải một cột, nên nó không
 * lọc được bằng SQL. Tab vì thế lọc ở trình duyệt; mời người vận hành đọc con
 * số của trang đầu như con số của cả hệ là một lời nói dối, nên khi còn trang
 * thì phải có một câu nói rõ. */
await page.evaluate(() => navigate('keys'));
await page.waitForTimeout(3000);

const tabKey = await page.evaluate(() =>
  [...document.querySelectorAll('.page-tabs .page-tab')].map(b => b.textContent.trim()));
ok('trang danh sách key có tab trạng thái', tabKey.length >= 2, JSON.stringify(tabKey));
ok('tab đầu là Tất cả', tabKey.length > 0 && tabKey[0].startsWith('Tất cả'),
   JSON.stringify(tabKey[0] || ''));

/* DANH TÍNH TELEGRAM THAY CHO MÃ SỐ. Người vận hành báo 2026-10-05: trang quản lý chỉ hiện
 * mã số Telegram, khó biết ai với ai. mkpdev gắn cho user thử danh tính
 * @MKP_UI_TG (tên "Người Thử") trong bản sao. Bốn chỗ: cột chủ key, danh sách
 * người dùng, ô tìm, trang chi tiết. */
const TG_THU = process.env.MKP_UI_TG || '';
const USER_TG = process.env.MKP_UI_USER || '';
if (!USER_TG) {
  console.log('    bỏ qua phần danh tính Telegram: bản sao không có user thử');
} else if (!TG_THU) {
  /* Có user thử mà không có danh tính thử là mkpdev đã thôi cấp nó: báo SAI,
   * không lặng lẽ bỏ qua cả nhóm phép kiểm. */
  ok('mkpdev cấp danh tính Telegram thử cho user thử', false, 'MKP_UI_TG rỗng');
} else {
  const chuKey = await page.evaluate(ten => [...document.querySelectorAll('table tbody tr')]
    .map(r => r.children[1]).filter(o => o && o.textContent.includes(ten))
    .map(o => o.textContent.replace(/\s+/g, ' ').trim()).slice(0, 3), USER_TG);
  ok('trang Key: cột chủ key hiện @username Telegram',
     chuKey.length > 0 && chuKey.every(x => x.includes('@' + TG_THU)), JSON.stringify(chuKey));

  await page.evaluate(() => navigate('users'));
  await page.waitForTimeout(2500);
  const hangNguoi = await page.evaluate(ten => {
    const r = [...document.querySelectorAll('table tbody tr')].find(x => x.children[0] && x.children[0].textContent.includes(ten));
    return r ? r.children[1].textContent.replace(/\s+/g, ' ').trim() : null;
  }, USER_TG);
  ok('danh sách người dùng: cột Đăng nhập hiện @username và tên Telegram',
     !!hangNguoi && hangNguoi.includes('@' + TG_THU) && hangNguoi.includes('Người Thử'), JSON.stringify(hangNguoi));

  const timThay = await page.evaluate(async tg =>
    ((await apiGet('/users?q=' + encodeURIComponent('@' + tg))).users || []).map(u => u.username), TG_THU);
  ok('tìm người dùng theo @username Telegram', timThay.length === 1 && timThay[0] === USER_TG, JSON.stringify(timThay));

  const idThu = await page.evaluate(ten => (_usersCache.find(u => u.username === ten) || {}).id, USER_TG);
  await page.evaluate(id => openUserManage(id), idThu);
  await page.waitForTimeout(2000);
  const chiTiet = await page.evaluate(() => {
    const c = [...document.querySelectorAll('.overlay .ctl')].find(x => ((x.querySelector('label') || {}).textContent || '').trim() === 'Telegram');
    return c ? c.textContent.replace(/\s+/g, ' ').trim() : null;
  });
  ok('trang chi tiết người dùng: Telegram hiện @username, tên và ID',
     !!chiTiet && chiTiet.includes('@' + TG_THU) && chiTiet.includes('Người Thử') && /ID \d+/.test(chiTiet), JSON.stringify(chiTiet));
  await page.evaluate(() => umPick('sessions'));
  await page.waitForTimeout(1800);
  const phienRong = await bangPhien(page, '.overlay .tbl');
  ok('quản lý › Phiên: bảng nằm trọn trong hộp, tên thiết bị đọc được', phienGon(phienRong), JSON.stringify(phienRong));
  await page.setViewportSize({ width: 430, height: 900 });
  await page.waitForTimeout(800);
  const phienHep = await bangPhien(page, '.overlay .tbl');
  ok('quản lý › Phiên ở 430px: bảng nằm trọn trong hộp', phienGon(phienHep), JSON.stringify(phienHep));
  await page.setViewportSize({ width: 1600, height: 1100 });
  await page.waitForTimeout(500);
  /* Đổi tab nhanh tay: tab trước về sau thì bản trước vẽ đè lên tab đang chọn. */
  const umCu = await napCu(page, {
    giu: u => u.pathname.endsWith('/users/ledger'),
    dau: () => umPick('wallet'), sau: () => umPick('keys'),
    cho: u => u.pathname.endsWith('/users/keys'),
    khung: '#um-body', doc: () => umTab });
  ok('quản lý người dùng: đổi tab nhanh tay thì tab cũ không vẽ đè tab đang chọn',
     umCu.conMoc && umCu.cuoi === 'keys', JSON.stringify(umCu));
  await page.evaluate(() => closeDialog());
  await page.evaluate(() => navigate('keys'));
  await page.waitForTimeout(2500);
}

// ---------------------------------------------- hạn dùng gói trên trang key
/* HẠN DÙNG CỦA GÓI (người vận hành báo 2026-10-05): gói chu kỳ có thời hạn bán ra là
 * dùng mãi, thẻ gói không ghi hạn dùng, và "Dời hạn dòng này" trả "không tìm
 * thấy". Khối này đi đúng đường người vận hành: gắn một gói tự đặt, đặt lại
 * mỗi ngày, hạn 3 ngày, qua hộp Gắn thêm gói; đọc thẻ; đổi hạn bằng nút trên
 * thẻ; rồi dời thêm một ngày bằng hộp Gia hạn. Chạy trên bản sao dữ liệu. */
const keyHạn = await page.evaluate(async ten => {
  const users = (await apiGet('/users?limit=500')).users || [];
  const u = users.find(x => x.username === ten);
  if (!u) return '';
  const r = await apiGet('/keys');
  const ds = (r.rows || r.keys || r || []).filter(k => k && k.id && k.user_id === u.id);
  return (ds[0] || {}).id || '';
}, process.env.MKP_UI_USER || '');
ok('hạn dùng gói: bản sao có key của user thử để soi', !!keyHạn, 'MKP_UI_USER=' + (process.env.MKP_UI_USER || ''));
if (keyHạn) {
  /* Model của một dòng CHỌN trong modal (bộ chọn model của CPA), không gõ tay:
   * bấm Chọn ở ô Model áp dụng, gõ mẫu vào ô lọc rồi Enter, bấm Xong. */
  const chọnModelDòng = async (hàng, mẫu) => {
    await page.click(hàng + ' td:nth-child(4) button');
    await page.waitForTimeout(400);
    for (const m of mẫu) {
      await page.fill('#ds-models input[type=search]', m);
      await page.press('#ds-models input[type=search]', 'Enter');
    }
    await page.locator('button:has-text("Xong")').last().click();
    await page.waitForTimeout(300);
  };
  const trạngThái = id => page.evaluate(async id => {
    const k = await apiGet('/keys/state?id=' + encodeURIComponent(id));
    return {hạnKey: Number(k.expires_at), gói: (k.plans || []).map(p => ({
      group: p.group_id, hạn: Number(p.valid_until || 0), mode: p.mode,
      nhãn: (p.lines || []).map(l => l.period_label),
      phạmVi: (p.lines || []).map(l => (l.scope_models || []).join(','))}))};
  }, id);
  await page.evaluate(id => { keyTab = 'hanmuc'; navigate('key', id); }, keyHạn);
  await page.waitForTimeout(2600);
  /* GẮN GÓI CÓ SẴN: thân yêu cầu chỉ có key_id và package_id, và gói hiện ra
   * trên key. Máy chủ là nơi duy nhất dựng các dòng từ gói. */
  const góiCóSẵn = await page.evaluate(() => {
    const p = (_pkgCache || []).find(x => !Number(x.retired_at || 0) && (x.windows || []).length);
    return p ? p.id : '';
  });
  if (!góiCóSẵn) {
    console.log('BỎ QUA gắn gói có sẵn: bản sao dữ liệu không có gói nào đang bán');
  } else {
    let thânGắn = null;
    const ngheGắn = req => {
      if (req.method() === 'POST' && new URL(req.url()).pathname.endsWith('/keys/packages')) thânGắn = req.postDataJSON();
    };
    const trướcCóSẵn = await trạngThái(keyHạn);
    const sốDòngGói = await page.evaluate(id => ((_pkgCache || []).find(x => x.id === id) || {windows: []}).windows.length, góiCóSẵn);
    page.on('request', ngheGắn);
    await page.selectOption('#ap-pkg', góiCóSẵn);
    const hiệnRiêng = await page.evaluate(() => {
      const e = document.getElementById('ap-extra'), c = document.getElementById('ap-custom');
      return !!e && e.style.display !== 'none' && !!c && c.style.display === 'none';
    });
    ok('chọn gói có sẵn thì hiện khối giới hạn riêng cho key, ẩn khối tự đặt', hiệnRiêng);
    await page.click('#ax-box button:has-text("Thêm dòng")');
    await page.fill('#ax-rows tr:last-child .ax-amt', '20');
    if (await page.isVisible('#ax-rows tr:last-child .ax-period')) await page.selectOption('#ax-rows tr:last-child .ax-period', '24');
    await chọnModelDòng('#ax-rows tr:last-child', ['claude-opus-*']);
    await page.click('button:has-text("Gắn gói vào key")');
    await page.waitForTimeout(2600);
    page.off('request', ngheGắn);
    const sauCóSẵn = await trạngThái(keyHạn);
    ok('gắn gói có sẵn: gửi mã gói và giới hạn riêng, không gửi dòng tự chép của gói',
       !!thânGắn && Object.keys(thânGắn).sort().join(',') === 'extra_lines,key_id,package_id' && thânGắn.package_id === góiCóSẵn
       && thânGắn.extra_lines.length === 1 && JSON.stringify(thânGắn.extra_lines[0].scope_models) === '["claude-opus-*"]',
       JSON.stringify(thânGắn));
    ok('gắn gói có sẵn: key có thêm đúng một gói',
       sauCóSẵn.gói.length === trướcCóSẵn.gói.length + 1,
       JSON.stringify({trước: trướcCóSẵn.gói.length, sau: sauCóSẵn.gói.length}));
    const góiMới = sauCóSẵn.gói.find(g => !trướcCóSẵn.gói.some(x => x.group === g.group));
    ok('gói gắn kèm giới hạn riêng: đủ dòng của gói cộng đúng một dòng riêng theo model đã chọn',
       !!góiMới && góiMới.phạmVi.length === sốDòngGói + 1 && góiMới.phạmVi.filter(x => x === 'claude-opus-*').length === 1,
       JSON.stringify({sốDòngGói, góiMới}));
    if (góiMới) {
      /* THÊM GIỚI HẠN vào gói đã gắn: nút trên thẻ gói mở hộp thoại, chọn model
       * bằng bộ chọn, bấm Thêm thì gói có thêm đúng một dòng. */
      await page.evaluate(g => {
        const c = [...document.querySelectorAll('.rail-card')].find(x => x.innerHTML.includes(g));
        const b = c && [...c.querySelectorAll('button')].find(x => x.textContent.trim() === 'Thêm giới hạn');
        if (b) b.click();
      }, góiMới.group);
      await page.waitForTimeout(600);
      const cóHộp = !!(await page.$('#gx-rows .gx-amt'));
      ok('nút Thêm giới hạn trên thẻ gói mở hộp thoại có sẵn một dòng', cóHộp);
      if (cóHộp) {
        await page.fill('#gx-rows tr:last-child .gx-amt', '5');
        if (await page.isVisible('#gx-rows tr:last-child .gx-period')) await page.selectOption('#gx-rows tr:last-child .gx-period', '24');
        await chọnModelDòng('#gx-rows tr:last-child', ['claude-sonnet-*']);
        await page.locator('button:has-text("Thêm")').last().click();
        await page.waitForTimeout(2600);
        const sauThêm = (await trạngThái(keyHạn)).gói.find(g => g.group === góiMới.group);
        ok('thêm giới hạn vào gói đã gắn: gói có thêm đúng một dòng theo model đã chọn',
           !!sauThêm && sauThêm.phạmVi.length === góiMới.phạmVi.length + 1 && sauThêm.phạmVi.includes('claude-sonnet-*'),
           JSON.stringify(sauThêm));
      }
    }
    await page.evaluate(id => { keyTab = 'hanmuc'; navigate('key', id); }, keyHạn);
    await page.waitForTimeout(2600);
  }
  const trướcGắn = await trạngThái(keyHạn);
  const cóDòng = !!(await page.$('#ap-rows .ap-amt')) && !!(await page.$('#ap-days'));
  ok('khối tự đặt hạn mức có sẵn một dòng và ô hạn dùng để gõ', cóDòng);
  if (cóDòng) {
    await page.selectOption('#ap-pkg', '');
    await page.selectOption('#ap-mode', 'rolling');
    await page.fill('#ap-rows .ap-amt', '1000');
    await page.selectOption('#ap-rows .ap-period', '24');
    await page.fill('#ap-days', '3');
    await chọnModelDòng('#ap-rows tr:first-child', ['claude-opus-*', 'claude-sonnet-*']);
    await page.click('button:has-text("Gắn gói vào key")');
    await page.waitForTimeout(2600);
    const sauGắn = await trạngThái(keyHạn);
    const mới = sauGắn.gói.find(g => !trướcGắn.gói.some(x => x.group === g.group));
    ok('phạm vi model: ô Model áp dụng đi tới dòng hạn mức, đã chuẩn hoá',
       !!mới && mới.phạmVi.length === 1 && mới.phạmVi[0] === 'claude-opus-*,claude-sonnet-*',
       JSON.stringify(mới && mới.phạmVi));
    ok('hạn dùng gói: gắn gói tự đặt mỗi ngày kèm 3 ngày thì gói có hạn dùng sau 3 ngày',
       !!mới && mới.mode === 'rolling' && Math.abs(mới.hạn - (Date.now() + 3 * 86400000)) < 10 * 60 * 1000,
       JSON.stringify(mới));
    if (mới) {
      const thẻ = await page.evaluate(g => {
        const c = [...document.querySelectorAll('.rail-card')].find(x => x.innerHTML.includes(g));
        return c ? {
          hạn: (c.querySelector('.goi-han') || {}).textContent || '',
          dòng: [...c.querySelectorAll('.qline small')].map(x => x.textContent),
          nút: [...c.querySelectorAll('button')].map(x => x.textContent.trim()),
        } : null;
      }, mới.group);
      ok('thẻ gói ghi hạn dùng và số ngày còn lại',
         !!thẻ && /Hạn dùng đến/.test(thẻ.hạn) && /còn [23] ngày/.test(thẻ.hạn), JSON.stringify(thẻ));
      ok('dòng hạn mức nói nhịp đặt lại, không đọc ra như hạn dùng',
         !!thẻ && thẻ.dòng.some(x => /Hạn mức mỗi ngày/.test(x)) && !thẻ.dòng.some(x => /Hạn mức 1 ngày/.test(x)),
         JSON.stringify(thẻ && thẻ.dòng));

      await page.evaluate(g => {
        const c = [...document.querySelectorAll('.rail-card')].find(x => x.innerHTML.includes(g));
        const nút = c && c.querySelector('.qline button[aria-label="more"]');
        if (nút) nút.click();
      }, mới.group);
      await page.waitForTimeout(500);
      const menu = await page.evaluate(() => [...document.querySelectorAll('.menu button')].map(x => x.textContent.trim()));
      ok('menu dòng hạn mức không còn mục dời hạn theo dòng',
         menu.length > 0 && !menu.some(x => /Dời hạn/.test(x)), JSON.stringify(menu));
      await page.evaluate(() => closeMenus());

      // Đổi hạn dùng bằng nút trên thẻ: đúng thao tác từng trả "không tìm thấy".
      const bấmĐổi = await page.evaluate(g => {
        const c = [...document.querySelectorAll('.rail-card')].find(x => x.innerHTML.includes(g));
        const n = c && [...c.querySelectorAll('button')].find(x => x.textContent.trim() === 'Đổi hạn dùng');
        if (n) n.click();
        return !!n;
      }, mới.group);
      ok('thẻ gói có nút Đổi hạn dùng', bấmĐổi);
      if (bấmĐổi) {
        await page.waitForTimeout(700);
        const điềnSẵn = await page.inputValue('#pd-at');
        const nămNgày = await page.evaluate(() => isoLocal(Date.now() + 5 * 86400000));
        await page.fill('#pd-at', nămNgày);
        await page.click('.overlay .dialog-actions .btn.primary');
        await page.waitForTimeout(2200);
        const lỗiĐổi = await page.evaluate(() => document.querySelectorAll('#toasts .toast.bad').length);
        const sauĐổi = (await trạngThái(keyHạn)).gói.find(g => g.group === mới.group) || {};
        ok('Đổi hạn dùng chạy với gói đặt lại theo chu kỳ, không báo lỗi',
           !!điềnSẵn && lỗiĐổi === 0 && Math.abs(sauĐổi.hạn - (Date.now() + 5 * 86400000)) < 2 * 60 * 1000,
           JSON.stringify({điềnSẵn, lỗiĐổi, hạn: sauĐổi.hạn}));
      }

      // Hộp Gia hạn: dời riêng gói một ngày; hạn key đứng yên.
      const trướcGiaHạn = await trạngThái(keyHạn);
      await page.evaluate(id => renewKey(id), keyHạn);
      await page.waitForTimeout(1500);
      const ô = 'input[data-plan="' + mới.group + '"]';
      const cóÔ = await page.evaluate(sel => !!document.querySelector(sel), ô);
      ok('hộp Gia hạn có ô dời hạn cho gói có hạn dùng', cóÔ);
      if (cóÔ) {
        await page.fill(ô, '1');
        await page.click('.overlay .dialog-actions .btn.primary');
        await page.waitForTimeout(2200);
        const sauGiaHạn = await trạngThái(keyHạn);
        const g0 = trướcGiaHạn.gói.find(g => g.group === mới.group) || {};
        const g1 = sauGiaHạn.gói.find(g => g.group === mới.group) || {};
        ok('Gia hạn dời hạn dùng gói thêm đúng 1 ngày, hạn key không đổi',
           g1.hạn - g0.hạn === 86400000 && sauGiaHạn.hạnKey === trướcGiaHạn.hạnKey,
           JSON.stringify({trước: g0.hạn, sau: g1.hạn, hạnKey: [trướcGiaHạn.hạnKey, sauGiaHạn.hạnKey]}));
      }
    }
  }
  await page.evaluate(() => closeAllDialogs());
  await page.evaluate(() => navigate('keys'));
  await page.waitForTimeout(2500);
}

/* Ô chọn trạng thái CŨ phải biến mất: để cả hai lại là hai đường làm cùng một
 * việc, và chúng sẽ lệch nhau ngay lần một trong hai được sửa. */
const ôCũ = await page.evaluate(() => !!document.getElementById('kf-state'));
ok('ô chọn trạng thái cũ đã bỏ, không còn hai đường lọc', ôCũ === false);

/* Bấm một tab phải lọc THẬT, không chỉ đổi màu nút. */
const lọc = await page.evaluate(() => {
  const đếmHàng = () => document.querySelectorAll('.tbl tbody tr').length;
  const trước = đếmHàng();
  const nút = [...document.querySelectorAll('.page-tabs .page-tab')]
    .find(b => !b.textContent.trim().startsWith('Tất cả'));
  if (!nút) return null;
  const nhãn = nút.textContent.trim();
  nút.click();
  return {trước, sau: đếmHàng(), nhãn};
});
ok('bấm tab lọc thật bảng, không chỉ đổi màu nút',
   lọc !== null && lọc.sau > 0 && lọc.sau <= lọc.trước,
   lọc ? `${lọc.nhãn}: ${lọc.trước} hàng → ${lọc.sau}` : '(chỉ có một trạng thái)');

/* Nút tải thêm chỉ được hiện khi máy chủ CÒN trang. Hiện nó khi đã hết là mời
 * bấm một lượt đọc trả về rỗng. */
const tảiThêm = await page.evaluate(() => ({
  còn: !!(typeof _keysNext !== 'undefined' && _keysNext),
  nút: [...document.querySelectorAll('.pagination button')].some(b => /Tải thêm/.test(b.textContent)),
}));
ok('nút tải thêm khớp với việc máy chủ còn trang hay không',
   tảiThêm.còn === tảiThêm.nút, JSON.stringify(tảiThêm));

await page.evaluate(() => keysTabPick(''));
await page.waitForTimeout(800);

// ---------------------------------------------- hàng ô thống kê
/* Ô THỨ NĂM TRONG LƯỚI BỐN CỘT. Thiết kế là bốn ô đều nhau; thêm ô thứ năm là
 * nó rơi xuống dòng riêng, đứng một mình ở một phần tư chiều ngang. Không phép
 * kiểm nào bắt được vì nó không tràn ngang, chỉ xấu. */
await page.evaluate(() => navigate('dashboard'));
await page.waitForTimeout(3000);
const ôRộng = await hàngÔ(page);
ok('màn rộng: hàng ô thống kê không có dòng lẻ',
   ôRộng.length > 0 && ôRộng.every(x => x.ô % x.cột === 0), JSON.stringify(ôRộng));
await đoCột(page, 1600, {'kpi-row': 4, 'kpi-row three': 3, 'tb-row': 6});
/* Cỡ số của ô co theo bề rộng ô (cqi), trần 26px. Ở màn rộng nó phải đúng
 * 26px như trước: co ở đây là co nhầm cả chỗ không cần. */
const cỡSốRộng = await page.evaluate(() => [...document.querySelectorAll('.kpi-value')].map(e => getComputedStyle(e).fontSize));
ok('màn rộng: số trong ô thống kê giữ cỡ 26px',
   cỡSốRộng.length > 0 && cỡSốRộng.every(c => c === '26px'), JSON.stringify(cỡSốRộng));
/* Bảng nhà cung cấp đi cùng khoảng và cùng đại lượng với bảng chung. Bản trước
 * là "5 phút gần nhất" riêng: xem 30 ngày mà bảng này vẫn nói về 5 phút. */
const ncc = await page.evaluate(() => {
  const k = document.querySelector('#ua-providers');
  return k && { tieuDe: k.querySelector('b').innerText, ghiChu: k.querySelector('.muted').innerText,
    cot: [...k.querySelectorAll('th')].map(t => t.innerText.trim().toLowerCase()),
    khoang: (document.querySelector('.ua-totals small') || {}).innerText || '' };
});
ok('Tổng quan: bảng nhà cung cấp theo đúng khoảng và đại lượng của bảng chung',
   ncc && ncc.tieuDe === 'Nhà cung cấp' && ncc.khoang.includes(ncc.ghiChu.split(' · ')[1] || '?')
     && ncc.cot.includes('token') && ncc.cot.includes('lượt gọi'), JSON.stringify(ncc));
/* Đổi khoảng thời gian nhanh tay: lượt của khoảng trước về sau thì bản trước vẽ
 * biểu đồ cũ và kéo ua.range về lại. */
const dsKhoang = await page.evaluate(async () => ((await apiGet(uaQuery())).ranges || []).map(r => r.key));
if (dsKhoang.length < 2) {
  console.log('    bỏ qua chốt lượt cũ của biểu đồ Tổng quan: máy chủ trả dưới hai khoảng');
} else {
  const uaCu = await napCu(page, {
    giu: u => u.pathname.endsWith('/usage/analytics') && u.searchParams.get('range') === dsKhoang[0],
    dau: k => uaSet('range', k[0]), sau: k => uaSet('range', k[1]), thamSo: dsKhoang,
    cho: u => u.pathname.endsWith('/usage/analytics') && u.searchParams.get('range') === dsKhoang[1],
    doc: () => ua.range });
  ok('Tổng quan: đổi khoảng nhanh tay thì khoảng cũ không vẽ đè biểu đồ',
     uaCu.dauVe !== dsKhoang[0] && uaCu.cuoi === uaCu.dauVe, JSON.stringify({ ...uaCu, khoang: dsKhoang.slice(0, 2) }));
}

// ---------------------------------------------- vòng tỷ trọng
/* Học từ vòng "Provider model share" của Model Router. Bản trước là một vòng
 * tĩnh: trỏ vào không có gì, không thẻ nổi, không nói được hàng nào bao nhiêu
 * lượt, và không phép kiểm nào hỏi tới nó. Mỗi hàng dưới đây là một điều vòng
 * hứa. Chọn khoảng 30 ngày để có đủ hàng cho mục "Khác". */
/* Chờ ĐÚNG lượt 30 ngày chứ không chờ một khoảng cố định: trên bản sao lượt ấy
 * mất 3,6 giây (đo 2026-12-07), nên chờ 2,5 giây là trỏ vào vòng của khoảng cũ
 * và lần vẽ lại bên dưới mang dữ liệu khác về. */
await Promise.all([
  page.waitForResponse(r => r.url().includes('/usage/analytics') && new URL(r.url()).searchParams.get('range') === '30d',
    { timeout: 30000 }),
  page.evaluate(() => uaSet('range', '30d')),
]);
await page.waitForTimeout(500);
const coVong = await page.evaluate(() => !!document.querySelector('[data-donut="ua"]'));
if (!coVong) {
  console.log('\n== vòng tỷ trọng: bỏ qua, bản sao không có lượt gọi nào trong 30 ngày');
} else {
  console.log('\n== vòng tỷ trọng');
  /* diemCung đọc điểm giữa cung thứ i từ chính path đã vẽ rồi đổi sang toạ độ
   * màn hình, nên phép kiểm trỏ đúng chỗ người xem trỏ. */
  const diemCung = i => page.evaluate(i => {
    const p = document.querySelectorAll('[data-donut="ua"] .donut-hit')[i];
    const q = p.getPointAtLength(p.getTotalLength() / 2), m = p.getScreenCTM();
    return { x: q.x * m.a + q.y * m.c + m.e, y: q.x * m.b + q.y * m.d + m.f };
  }, i);
  const vong = () => page.evaluate(() => {
    const root = document.querySelector('[data-donut="ua"]');
    const tip = document.querySelector('.chart-tip');
    return {
      coSang: root.classList.contains('has-active'),
      cung: [...root.querySelectorAll('.donut-seg')].map(s => {
        const cs = getComputedStyle(s);
        return { sang: s.classList.contains('is-active'), day: cs.strokeWidth, mo: cs.opacity, loc: cs.filter, doi: cs.transform };
      }),
      muc: [...root.querySelectorAll('.donut-key')].map(k => ({ sang: k.classList.contains('is-active'), chu: k.textContent })),
      the: tip && !tip.hidden ? { ten: tip.querySelector('.chart-tip-title').textContent,
        dong: tip.querySelectorAll('.chart-tip-row').length, khung: tip.getBoundingClientRect().toJSON() } : null,
    };
  });
  const phanTram = chu => parseFloat(chu.match(/([0-9.,]+)%$/)[1].replace(',', '.'));
  // tenCua đọc tên hàng từ chữ của một mục chú giải ("Gpt-6-astra 39,0%").
  const tenCua = m => m.chu.replace(/ [0-9.,]+%$/, '').toLowerCase();
  await page.locator('[data-donut="ua"]').scrollIntoViewIfNeeded();

  const nghi = await vong();
  ok('vòng: tối đa bảy hàng cộng mục "Khác", mỗi cung một mục chú giải',
     nghi.cung.length === nghi.muc.length && nghi.cung.length >= 1 && nghi.cung.length <= 8, nghi.muc.map(m => m.chu).join(' | '));
  /* Máy chủ xếp theo lượt gọi; vòng phải xếp theo đại lượng đang xem, nếu
   * không "Khác" nuốt mất model ít lượt mà nhiều token. */
  const pt = nghi.muc.filter(m => !/^Khác /.test(m.chu)).map(m => phanTram(m.chu));
  ok('vòng: các cung đi từ lớn tới bé theo đại lượng đang xem', pt.every((v, i) => i === 0 || v <= pt[i - 1]), pt.join(' '));
  /* Chỉ đọc ô màu của BẢNG XẾP HẠNG. .ua-tables chứa cả bảng Nhà cung cấp, vốn
   * không có ô màu; bản trước lấy bảy hàng đầu của cả hai bảng, nên khi khoảng
   * đang xem có ít hơn bảy model nó đọc lan sang bảng Nhà cung cấp và chết vì
   * getComputedStyle(null) (2026-10-18, bản sao có 3 model). Chú giải là TIỀN
   * TỐ của các ô màu chứ không nhất thiết bằng số ô: shareItems bỏ hàng bằng 0
   * theo đại lượng đang xem SAU khi gán màu, và bảng xếp giảm dần nên hàng bằng
   * 0 nằm cuối (cùng ngày: 3 mục chú giải, 4 ô màu, hàng thứ tư 0 token). Chú
   * giải rỗng là đỏ chứ không xanh vì rỗng. */
  const mau = await page.evaluate(() => {
    const bangXepHang = document.querySelector('.ua-tables > div:not(#ua-providers) table');
    return {
      bang: [...(bangXepHang ? bangXepHang.querySelectorAll('tbody tr .sw') : [])].slice(0, 7).map(e => getComputedStyle(e).backgroundColor),
      muc: [...document.querySelectorAll('[data-donut="ua"] .donut-key i')].slice(0, 7).map(i => getComputedStyle(i).backgroundColor),
    };
  });
  ok('vòng: màu ở bảng xếp hạng trùng màu ở chú giải',
     mau.muc.length > 0 && mau.bang.length >= mau.muc.length && mau.muc.every((c, i) => c === mau.bang[i]), JSON.stringify(mau));
  ok('vòng: lúc nghỉ không cung nào sáng, không thẻ nổi', !nghi.coSang && !nghi.the && nghi.cung.every(c => c.mo === '1'));

  const p0 = await diemCung(0);
  await page.mouse.move(p0.x, p0.y);
  await page.waitForTimeout(300);
  const tro = await vong();
  ok('vòng: cung được trỏ dày 31px, phát sáng và nhô ra',
     tro.cung[0].sang && tro.cung[0].day === '31px' && /drop-shadow/.test(tro.cung[0].loc) && tro.cung[0].doi !== 'none', JSON.stringify(tro.cung[0]));
  ok('vòng: các cung còn lại mờ còn 0,2', tro.cung.slice(1).every(c => c.mo === '0.2'), tro.cung.map(c => c.mo).join(' '));
  ok('vòng: mục chú giải cùng hàng sáng lên, chỉ mục ấy', tro.muc[0].sang && tro.muc.slice(1).every(m => !m.sang));
  ok('vòng: thẻ nổi đủ bốn thông số và nằm trong màn hình',
     tro.the && tro.the.dong === 4 && tro.the.khung.left >= 8 && tro.the.khung.right <= 1600 - 8, JSON.stringify(tro.the));
  await page.screenshot({ path: `${OUT}/05b-vong-ty-trong.png` });

  /* Khối này vẽ lại mỗi 30 giây. Thẻ nổi giữ theo khoá của hàng nên vẽ lại
   * không làm nó tắt hay nhảy sang hàng khác. */
  await page.evaluate(() => uaLoad());
  await page.waitForTimeout(1200);
  const veLai = await vong();
  /* So theo HÀNG chứ không theo vị trí: khoảng "1 giờ" trượt theo đồng hồ trong
   * khi bản sao dữ liệu đứng yên, nên giữa hai lần vẽ thứ tự hàng có thể đổi.
   * Ngày 2026-10-18 thẻ nổi vẫn đúng gpt-6-astra sau khi vẽ lại, nhưng hàng ấy
   * không còn ở vị trí 0 và phép kiểm cũ đỏ. */
  const iSang = veLai.cung.findIndex(c => c.sang);
  ok('vòng: vẽ lại khi đang trỏ vẫn sáng đúng hàng ấy',
     veLai.cung.filter(c => c.sang).length === 1 && veLai.the && tro.the && veLai.the.ten === tro.the.ten
     && tenCua(veLai.muc[iSang]) === tro.the.ten.toLowerCase(),
     JSON.stringify({ the: veLai.the, sang: iSang >= 0 ? veLai.muc[iSang].chu : null }));

  const cuoi = veLai.muc.length - 1;
  await page.locator('[data-donut="ua"] .donut-key').nth(cuoi).hover();
  await page.waitForTimeout(300);
  const troMuc = await vong();
  ok('vòng: trỏ mục chú giải làm sáng đúng cung ấy',
     troMuc.cung[cuoi].sang && troMuc.cung.filter(c => c.sang).length === 1 && troMuc.the && tro.the && troMuc.the.ten !== tro.the.ten);

  /* Độ mờ đi qua một chuyển động, và máy bận thì nó chưa về hẳn 1 sau 300 mili
   * giây. Chờ trạng thái nghỉ tới hai giây: trang kẹt thật thì vẫn đỏ. */
  await page.mouse.move(4, 4);
  const nghiHan = v => !v.coSang && !v.the && v.cung.every(c => c.mo === '1');
  let roi = await vong();
  for (let i = 0; i < 20 && !nghiHan(roi); i++) { await page.waitForTimeout(100); roi = await vong(); }
  ok('vòng: rời đi thì về trạng thái nghỉ', nghiHan(roi), nghiHan(roi) ? '' : JSON.stringify({ coSang: roi.coSang, the: roi.the, mo: roi.cung.map(c => c.mo) }));

  // Chụp lại ngay trước khi bấm, cùng lý do với phép kiểm vẽ lại ở trên.
  const truocBam = await vong();
  if (truocBam.cung.length > 1) {
    const p1 = await diemCung(1);
    await page.mouse.click(p1.x, p1.y);
    await page.waitForTimeout(1500);
    const mo = await page.evaluate(() => [currentPage, logState.model]);
    ok('vòng: bấm một cung mở log lọc theo đúng hàng ấy',
       mo[0] === 'logs' && String(mo[1]).toLowerCase() === tenCua(truocBam.muc[1]), JSON.stringify({ mo, muon: truocBam.muc[1].chu }));
    await page.evaluate(() => navigate('dashboard'));
    await page.waitForTimeout(2500);
  }

  /* Điện thoại không có bước "di chuột qua": chạm lần đầu chỉ được hiện thẻ
   * nổi, chạm lại đúng cung ấy mới mở log. */
  const cc = await b.newContext({ viewport: { width: 430, height: 900 }, hasTouch: true });
  const pc = await cc.newPage();
  await pc.goto(ADMIN);
  await pc.evaluate(() => sessionStorage.setItem('mkp_key', 'mkpdev'));
  await pc.goto(ADMIN, { waitUntil: 'domcontentloaded' });
  await pc.waitForTimeout(2000);
  await pc.evaluate(() => navigate('dashboard'));
  await pc.waitForTimeout(2500);
  await pc.evaluate(() => uaSet('range', '30d'));
  await pc.waitForTimeout(2500);
  await pc.locator('[data-donut="ua"]').scrollIntoViewIfNeeded();
  const q0 = await pc.evaluate(() => {
    const p = document.querySelector('[data-donut="ua"] .donut-hit');
    const q = p.getPointAtLength(p.getTotalLength() / 2), m = p.getScreenCTM();
    return { x: q.x * m.a + q.y * m.c + m.e, y: q.x * m.b + q.y * m.d + m.f };
  });
  await pc.touchscreen.tap(q0.x, q0.y);
  await pc.waitForTimeout(500);
  /* Đọc cung qua biến có kiểm: chạm lần đầu mà đã rời trang thì vòng không
   * còn, và phép kiểm phải báo SAI chứ không được văng lỗi. */
  const cham1 = await pc.evaluate(() => {
    const cung = document.querySelector('[data-donut="ua"] .donut-seg');
    return [currentPage, !!document.querySelector('.chart-tip:not([hidden])'), !!cung && cung.classList.contains('is-active')];
  });
  ok('vòng, cảm ứng: chạm lần đầu chỉ hiện thẻ nổi, chưa rời trang', cham1[0] === 'dashboard' && cham1[1] && cham1[2], JSON.stringify(cham1));
  await pc.screenshot({ path: `${OUT}/05c-vong-cham.png` });
  await pc.touchscreen.tap(q0.x, q0.y);
  await pc.waitForTimeout(1500);
  const cham2 = await pc.evaluate(() => currentPage);
  ok('vòng, cảm ứng: chạm lại đúng cung ấy mới mở log', cham2 === 'logs', cham2);
  await cc.close();
}

/* ================= TAB COMBO ================= */
{
  const moCombo = async () => { await page.evaluate(() => { priceTab = 'combo'; return navigate('pricing'); }); await page.waitForSelector('#combo-trang'); };
  const hop = page.locator('.overlay .dialog').last();
  const nut = chu => hop.locator('button', { hasText: new RegExp('^' + chu + '$') });
  const dichTrongHop = () => page.evaluate(() => [...document.querySelectorAll('#cb-dich tbody tr td:nth-child(2) .mono')].map(e => e.textContent));
  const hangCua = ten => page.evaluate(t => {
    const tr = [...document.querySelectorAll('#combo-trang tbody tr')].find(r => r.querySelector('.cb-ten b')?.textContent === t);
    return tr ? { bat: tr.querySelector('.toggle input').checked, dich: [...tr.querySelectorAll('.cb-dich .ten')].map(e => e.innerText.replace(/\s+/g, ' ').trim()), chu: tr.innerText.replace(/\s+/g, ' ') } : null;
  }, ten);
  const go = async ten => { await page.fill('#cb-tim', ten); await page.press('#cb-tim', 'Enter'); };
  await page.setViewportSize({ width: 1600, height: 1100 });
  await moCombo();
  await page.locator('#combo-trang button', { hasText: 'Tạo combo' }).click();
  await page.waitForSelector('#cb-ten');
  await page.fill('#cb-ten', 'thu-combo-con');
  for (const m of ['thu-model-a', 'thu-model-b', 'thu-model-c']) await go(m);
  await hop.locator('#cb-dich tbody tr').nth(2).locator('button[aria-label=up]').click();
  ok('hộp combo: đổi chỗ thì bảng đổi theo', JSON.stringify(await dichTrongHop()) === '["thu-model-a","thu-model-c","thu-model-b"]', JSON.stringify(await dichTrongHop()));
  ok('hộp combo: theo thứ tự thì không có ô tỷ trọng', await hop.locator('#cb-dich input').count() === 0);
  await nut('Chia lượt').click();
  await hop.locator('#cb-dich input').nth(0).fill('3');
  await page.screenshot({ path: `${OUT}/00k-combo-hop.png` });
  const chonNguon = await hop.evaluate(e => e.querySelectorAll('select').length + (/nhà cung cấp|nguồn/i.test(e.innerText) ? 1 : 0));
  ok('hộp combo: không có chỗ nào chọn nhà cung cấp', chonNguon === 0);
  await nut('Lưu').click();
  await page.waitForFunction(() => !document.querySelector('.overlay'));
  const con = await hangCua('thu-combo-con');
  ok('tạo combo: bảng hiện đúng thứ tự và tỷ trọng, đang bật', !!con && con.bat && con.dich.join() === 'thu-model-a ×3,thu-model-c ×1,thu-model-b ×1', JSON.stringify(con));

  await page.locator('#combo-trang button', { hasText: 'Tạo combo' }).click();
  await page.waitForSelector('#cb-ten');
  ok('mở hộp lần nữa là hộp trống', (await dichTrongHop()).length === 0 && await page.inputValue('#cb-ten') === '');
  await page.fill('#cb-ten', 'thu-combo-cha');
  await go('thu-combo-con'); await go('thu-model-a');
  await nut('Lưu').click();
  await page.waitForFunction(() => !document.querySelector('.overlay'));
  const cha = await hangCua('thu-combo-cha');
  ok('combo con hiện nhãn Combo trong combo cha', !!cha && cha.dich[0] === 'thu-combo-con Combo', JSON.stringify(cha));
  const hangCon = page.locator('#combo-trang tbody tr', { has: page.locator('.cb-ten b', { hasText: /^thu-combo-con$/ }) });
  const hangCha = page.locator('#combo-trang tbody tr', { has: page.locator('.cb-ten b', { hasText: /^thu-combo-cha$/ }) });
  await hangCon.locator('.toggle').click();
  await page.waitForTimeout(600);
  await moCombo();
  ok('tắt combo thì tải lại trang vẫn tắt', (await hangCua('thu-combo-con'))?.bat === false);
  await hangCon.locator('button[aria-label=trash]').click();
  await page.waitForSelector('.overlay');
  ok('xoá combo đang nằm trong combo khác: nêu tên, không có nút Xoá', /thu-combo-cha/.test(await hop.innerText()) && await nut('Xoá').count() === 0);
  await nut('Đóng').click();

  /* Lượt lỗi và cooldown chỉ có khi có request thật, nên ghép chúng vào câu trả lời thật. */
  await page.route('**/manager-key-pro/combos', async r => {
    if (r.request().method() !== 'GET') return r.continue();
    const than = await (await r.fetch()).json();
    const d = (than.combos.find(c => c.alias === 'thu-combo-con') || { targets: [] }).targets;
    than.combos.find(c => c.alias === 'thu-combo-con').enabled = true;
    Object.assign(d[0] || {}, { missing: false, ok: 0, failed: 37, last_status: 404, last_error_at: Date.now() - 6e5, last_error: '{&#34;error&#34;:{&#34;message&#34;:&#34;model thu-model-a has been retired and this sentence keeps going so that it needs more than one line on a phone&#34;}}' });
    Object.assign(d[1] || {}, { missing: true });
    Object.assign(d[2] || {}, { missing: false, ok: 1284, failed: 3, cooling_seconds: 42, last_status: 429, last_error_at: Date.now(), last_error: 'rate limit' });
    await r.fulfill({ json: than });
  });
  for (const rong of [1600, 430]) {
    await page.setViewportSize({ width: rong, height: rong === 430 ? 900 : 1100 });
    await moCombo();
    await page.waitForTimeout(300);
    const chu = (await hangCua('thu-combo-con'))?.chu || '';
    ok(`${rong}px: model chỉ lỗi hiện mã lỗi, model đã gỡ và cooldown được nêu`, /Chỉ lỗi 0 được · 37 lỗi 404 · 10 phút trước/.test(chu) && /CPA không còn phục vụ/.test(chu) && /Cooldown còn 42 giây 1\.284 được · 3 lỗi/.test(chu), chu);
    const kho = await page.evaluate(() => ({
      trang: document.documentElement.scrollWidth - document.documentElement.clientWidth,
      bang: Math.max(...[...document.querySelectorAll('#combo-trang .tbl')].map(t => t.scrollWidth - t.clientWidth)),
      hong: [...document.querySelectorAll('.cb-dich li.hong')].filter(e => { const r = e.getBoundingClientRect(); return r.left < 0 || r.right > innerWidth; }).length,
    }));
    ok(`${rong}px: tab Combo không tràn ngang, dòng đỏ nằm trọn trong màn hình`, kho.trang <= 2 && kho.bang <= 1 && kho.hong === 0, JSON.stringify(kho));
    if (kho.trang > 2) console.log('    phần tử tràn:', JSON.stringify(await thủPhạmTràn(page), null, 1));
    await page.screenshot({ path: `${OUT}/00l-combo-${rong}.png`, fullPage: true });
    await hangCon.locator('button', { hasText: 'Sửa' }).click();
    await page.waitForSelector('#cb-ten');
    const tranHop = await page.evaluate(() => {
      const o = [...document.querySelectorAll('.overlay')].pop();
      return { trang: document.documentElement.scrollWidth - document.documentElement.clientWidth, hop: o.scrollWidth - o.clientWidth,
        bang: o.querySelector('.tbl').scrollWidth - o.querySelector('.tbl').clientWidth };
    });
    ok(`${rong}px: hộp combo không tràn ngang`, tranHop.trang <= 2 && tranHop.hop <= 2 && tranHop.bang <= 1, JSON.stringify(tranHop));
    ok(`${rong}px: tên combo đã tạo thì không sửa được`, await page.evaluate(() => document.getElementById('cb-ten').readOnly));
    await page.screenshot({ path: `${OUT}/00m-combo-hop-${rong}.png`, fullPage: true });
    await page.evaluate(() => closeAllDialogs());
  }
  await page.unroute('**/manager-key-pro/combos');

  /* Hộp nhập: danh sách dựng sẵn, vì config.yaml mẫu không khai model-router. */
  await page.route('**/combos/import', r => r.fulfill({ json: { found: true, active: true, notes: [], combos: [
    { alias: 'thu-nhap-a', strategy: 'priority', cooldown_seconds: 60, exists: false, notes: ['bỏ phần khoá nguồn x ở thu-model-a'], targets: [{ kind: 'model', model: 'thu-model-a', weight: 1 }, { kind: 'model', model: 'thu-model-ten-rat-dai-khong-co-cho-ngat-de-soi-tran-ngang', weight: 1 }] },
    { alias: 'thu-combo-cha', strategy: 'priority', cooldown_seconds: 60, exists: true, notes: [], targets: [{ kind: 'combo', model: 'thu-combo-con', weight: 1 }] }] } }));
  await page.evaluate(() => nhapCombo());
  await page.waitForSelector('.overlay .cb-nhap');
  const nhap = await page.evaluate(() => {
    const o = [...document.querySelectorAll('.overlay')].pop();
    return { tran: Math.max(document.documentElement.scrollWidth - document.documentElement.clientWidth, o.scrollWidth - o.clientWidth),
      o: [...o.querySelectorAll('.cb-nhap input')].map(i => [i.checked, i.disabled]), noi: /ở trạng thái TẮT/.test(o.innerText) && /không ghi vào config\.yaml/.test(o.innerText) };
  });
  ok('430px: hộp nhập không tràn, combo đã có thì khoá, nói rõ là nhập ở trạng thái tắt', nhap.tran <= 2 && nhap.noi && JSON.stringify(nhap.o) === '[[true,false],[false,true]]', JSON.stringify(nhap));
  await page.screenshot({ path: `${OUT}/00n-combo-nhap-430.png`, fullPage: true });
  await page.evaluate(() => closeAllDialogs());
  await page.unroute('**/combos/import');

  await page.setViewportSize({ width: 1600, height: 1100 });
  await page.evaluate(() => { priceTab = 'gia'; priceFilter = { q: 'thu-combo', origin: '', provider: '' }; return navigate('pricing'); });
  await page.waitForTimeout(800);
  const gia = await page.evaluate(() => [...document.querySelectorAll('.tbl')][0].innerText);
  ok('bảng giá: combo nói tính theo model đã phục vụ, không có nút Đặt giá', gia.split('Combo, tính theo model đã phục vụ').length === 3 && !/Đặt giá|miễn phí/i.test(gia), gia.slice(0, 300));
  await page.evaluate(() => { priceFilter = { q: '', origin: '', provider: '' }; });
  await moCombo();
  for (const h of [hangCha, hangCon]) {
    await h.locator('button[aria-label=trash]').click();
    await page.waitForSelector('.overlay');
    await nut('Xoá').click();
    await page.waitForTimeout(600);
  }
  ok('xoá combo cha rồi combo con: cả hai rời bảng', !(await hangCua('thu-combo-cha')) && !(await hangCua('thu-combo-con')));
  await page.evaluate(() => { priceTab = 'gia'; });
}

// ---------------------------------------------- hẹp màn hình
await page.setViewportSize({ width: 430, height: 900 });
for (const trang of ['logs', 'dashboard', 'keys', 'pricing']) {
  await page.evaluate(t => navigate(t), trang);
  await page.waitForTimeout(2500);
  const tran = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  ok(`màn hẹp 430px: trang ${trang} không tràn ngang`, tran <= 2, `(tràn ${tran}px)`);
  if (tran > 2) console.log('    phần tử tràn:', JSON.stringify(await thủPhạmTràn(page), null, 1));
  if (trang === 'dashboard') {
    const ôHẹp = await hàngÔ(page);
    ok('màn hẹp 430px: hàng ô thống kê không có dòng lẻ',
       ôHẹp.length > 0 && ôHẹp.every(x => x.ô % x.cột === 0), JSON.stringify(ôHẹp));
    /* Ba ô về MỘT cột, không phải hai: hai cột để lại một ô lẻ ở dòng dưới. */
    await đoCột(page, 430, {'kpi-row': 2, 'kpi-row three': 1, 'tb-row': 2});
    /* Con số không được tràn khỏi ô của nó. Dãy chữ số không có chỗ ngắt, nên
     * 1.055.949.115 ở cỡ cố định 26px từng làm cả trang tràn 13px. */
    const sốTràn = await page.evaluate(() => [...document.querySelectorAll('.kpi-value')]
      .filter(e => e.scrollWidth > e.clientWidth + 1).map(e => e.innerText + ' ' + e.scrollWidth + '/' + e.clientWidth));
    ok('màn hẹp 430px: số trong ô thống kê không tràn khỏi ô', sốTràn.length === 0, JSON.stringify(sốTràn));
  }
}
await page.screenshot({ path: `${OUT}/06-hep-quan-tri.png` });

/* Trang Hệ thống ở màn hẹp cần đường riêng: nó không vẽ xong bằng navigate,
 * phải chọn tab Cài đặt nữa. Vòng trên bỏ qua nó, nên khối chữ dài nào thêm
 * vào đây trước giờ không có ai canh. */
await page.evaluate(() => navigate('system'));
await page.waitForTimeout(1500);
await page.evaluate(() => sysTabPick('settings'));
await page.waitForTimeout(2000);
const tranSys = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
ok('màn hẹp 430px: trang Hệ thống không tràn ngang', tranSys <= 2, `(tràn ${tranSys}px)`);
await page.screenshot({ path: `${OUT}/07-hep-he-thong.png`, fullPage: true });
/* Hướng dẫn công bố nằm trong các khối gập, nên phải mở hết ra mới đo được: địa chỉ dài
 * không có chỗ ngắt trong một khối đang đóng từng làm trang tràn 267px. */
await page.evaluate(() => sysTabPick('portal'));
await page.waitForTimeout(2000);
const tranHD = await page.evaluate(() => {
  const g = [...document.querySelectorAll('details.guide')];
  g.forEach(d => { d.open = true; });
  return { khoi: g.length, tran: document.documentElement.scrollWidth - innerWidth };
});
ok('màn hẹp 430px: mở hết hướng dẫn công bố vẫn không tràn ngang', tranHD.khoi > 0 && tranHD.tran <= 2, JSON.stringify(tranHD));

await p2.setViewportSize({ width: 430, height: 900 });
await p2.reload({ waitUntil: 'networkidle' });
await p2.waitForTimeout(2000);
const tranP = await p2.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
ok('màn hẹp 430px: cổng người dùng không tràn ngang', tranP <= 2, `(tràn ${tranP}px)`);
await p2.screenshot({ path: `${OUT}/07-hep-cong-nguoi-dung.png` });

/* ================= TRANG KIỂM TRA KEY =================
 *
 * Audit đo được: uicheck chỉ dành 2 trên 52 phép kiểm cho cổng người dùng và
 * chạm được 1 trong 8 view, nên toàn bộ trang này không có ai gác.
 *
 * Key dùng ở đây là key THỬ tạo trong bản sao, không phải key thật. */
const KEY_THU = process.env.MKP_UI_KEY || '';
if (!KEY_THU) {
  console.log('\n== trang kiểm tra key: bỏ qua, không có MKP_UI_KEY');
} else {
  console.log('\n== trang kiểm tra key');
  await p2.setViewportSize({ width: 1280, height: 900 });
  await p2.goto(PORTAL + '#check', { waitUntil: 'networkidle' });
  await p2.waitForTimeout(1200);

  /* TRANG NÀY KHÔNG ĐƯỢC VẼ Ô ĐĂNG NHẬP. Bản trước vẽ cả một thẻ đăng nhập đầy
   * đủ cạnh ô dán key, trong khi thanh điều hướng đã có tab Đăng nhập riêng và
   * góc phải còn một nút nữa — cùng một lối vào hiện BA lần. */
  const truoc = await p2.evaluate(() => ({
    coONhapMatKhau: !!document.querySelector('#login-user, #login-pass'),
    coONhapKey: !!document.querySelector('#check-key'),
    soTab: [...document.querySelectorAll('.nav-tab')].map(e => e.innerText.trim()),
    ketQuaRong: (document.querySelector('#check-out') || {}).innerHTML === '',
  }));
  console.log('    tab:', JSON.stringify(truoc.soTab));
  ok('trang kiểm tra key KHÔNG vẽ ô đăng nhập', !truoc.coONhapMatKhau);
  ok('trang kiểm tra key có ô dán key', truoc.coONhapKey);
  ok('chưa dán key thì vùng kết quả RỖNG, không vẽ ô thống kê giả', truoc.ketQuaRong);

  await p2.fill('#check-key', KEY_THU);
  await p2.evaluate(() => doCheck());
  await p2.waitForTimeout(2500);
  /* CHÍNH TRANG NÀY in ra "NaN" hôm 2026-09-19, ngay dưới tiêu đề Hạn mức, vì
   * một chú thích nằm giữa hai dấu + biến dấu sau thành unary plus. */
  const racKT = await chuRac(p2);
  ok('trang kiểm tra key không in chữ rác của JavaScript',
     racKT.length === 0, JSON.stringify(racKT.slice(0, 4)));
  await p2.waitForTimeout(2500);

  const sau = await p2.evaluate(() => {
    const o = document.querySelector('#check-out');
    const oTong = [...o.querySelectorAll('.ua .ua-totals > div')];
    /* PHẢI LẤY DÒNG ĐÃ CHỐT, VÀ CHỌN NÓ BẰNG DẤU HIỆU KHÁC.
     *
     * Một request đang chạy thì mọi khoản token bằng 0 là đúng, nên lấy dòng
     * đầu bảng rồi đòi nó khác 0 là phép kiểm nói dối tuỳ dòng đầu của lần
     * chạy. Nhưng lọc dòng theo chính "tách khoản khác 0" thì lại luôn xanh.
     *
     * Lỗi người vận hành chỉ ra có hình dạng riêng: TỔNG ĐÚNG mà TÁCH KHOẢN BẰNG 0. Nên
     * dòng được chọn theo con số TỔNG ở dòng trên, rồi mới hỏi dòng dưới. */
    const soCua = t => Number(String(t).replace(/[^\d]/g, '') || 0);
    /* KHOANH VÙNG BẢNG LOG. Trang nay có hai bảng, và bảng theo model của khối
     * Hạn mức đã dùng CŨNG có cột "Tổng token": tìm theo tiêu đề trong cả
     * #check-out là hỏi sai bảng. */
    const ths = [...document.querySelectorAll('#ck-logs table th')];
    const iTong = ths.findIndex(t => /tổng token/i.test(t.innerText));
    const oToken = iTong < 0 ? [] : [...document.querySelectorAll('#ck-logs table tbody tr')]
      .map(r => r.children[iTong]).filter(Boolean)
      .map(td => td.innerText.split('\n').filter(Boolean))
      .filter(dong => soCua(dong[0]) > 0);
    /* Cùng lý do như chốt ở trang Log: hàng đầu có thể là lượt khai tổng mà
     * không tách khoản, và chốt dưới hỏi về ↓ / ↑. */
    const tokenCell = (oToken.find(d => d.join(' ').includes('↓')) || oToken[0] || []).join(' · ');
    return {
      coTheKey: !!o.querySelector('.keycard'),
      soOThongKe: oTong.length,
      nhanO: oTong.map(e => (e.querySelector('small') || {}).innerText || ''),
      coKhoiDung: !!o.querySelector('.ua'),
      coBangModel: !!o.querySelector('.ua table'),
      tieuDeBang: [...o.querySelectorAll('.ua table th')].map(x => x.innerText.trim()),
      /* Nhận bảng bằng mã khối và cột Credential, KHÔNG bằng tiêu đề: tiêu đề
       * từng là "Nhà cung cấp - 5 phút gần nhất" và đã đổi, nên phép kiểm dò
       * theo chữ sẽ xanh mù. */
      coBangNhaCungCap: !!o.querySelector('#ua-providers')
        || [...o.querySelectorAll('th')].some(t => /^credential$/i.test(t.innerText.trim())),
      soDaiChon: o.querySelectorAll('.ua .seg').length,
      dungLopKpiChet: !!o.querySelector('.kpi'),
      coBangLog: !!o.querySelector('table'),
      dongToken: tokenCell,
      coThanhDo: !!o.querySelector('.meter'),
      chuKhoiDung: (o.querySelector('.ua') || {}).innerText || '',
    };
  });
  console.log('    nhãn ô:', JSON.stringify(sau.nhanO));
  console.log('    khối Hạn mức đã dùng:', JSON.stringify(sau.chuKhoiDung.replace(/\n/g, ' ').slice(0, 120)));
  console.log('    một dòng log:', JSON.stringify(sau.dongToken.replace(/\n/g, ' ').slice(0, 90)));
  ok('dán key xong thì có thẻ key', sau.coTheKey);
  /* Khối Hạn mức đã dùng, CÙNG dữ liệu với trang quản trị, trừ hai thứ người vận hành
   * chốt bỏ: bảng nhà cung cấp (theo credential), và dải chọn nhóm. */
  ok('có khối Hạn mức đã dùng', sau.coKhoiDung);
  /* Sáu ô từ 2026-09-26: thêm ô Stream canceled cạnh ô Lỗi, trên cả hai
   * trang. Dải ô là flex-wrap nên ô thứ sáu tự xuống dòng ở màn hẹp. */
  ok('có ĐÚNG sáu ô tổng', sau.soOThongKe === 6, 'thấy ' + sau.soOThongKe);
  ok('có bảng theo model', sau.coBangModel);
  ok('bảng theo model có cột lượt gọi, token và chi phí',
     /* So không phân biệt hoa thường: CSS viết hoa tiêu đề bảng, nên
      * innerText trả "LƯỢT GỌI" chứ không phải chữ trong mã nguồn. */
     ['lượt gọi', 'tổng token', 'chi phí']
       .every(x => sau.tieuDeBang.some(t => t.toLowerCase() === x)),
     JSON.stringify(sau.tieuDeBang));
  ok('KHÔNG có bảng nhà cung cấp', !sau.coBangNhaCungCap);
  /* Đúng HAI dải chọn: mốc thời gian và đại lượng. Dải thứ ba là dải chọn nhóm,
   * và nó mở ra số của người khác. */
  ok('có đúng hai dải chọn, không có dải chọn nhóm', sau.soDaiChon === 2,
     'thấy ' + sau.soDaiChon);
  /* .kpi mang cursor:pointer trên một khối không bấm được, và .kpi-value 26px
   * tràn track ở 430px. Bản thiết kế cố ý KHÔNG dùng nó. */
  ok('KHÔNG hồi sinh lớp .kpi', !sau.dungLopKpiChet);
  ok('có bảng log của key', sau.coBangLog);
  /* Chốt này canh đúng lỗi người vận hành chỉ ra: bảng log phải đọc được vào và ra, không
   * phải in ra ↓0 / ↑0 dưới một con số tổng đúng. */
  if (sau.dongToken === '') {
    console.log('    bỏ qua chốt tách khoản: bản sao không có dòng log nào đã chốt');
  } else {
    ok('bảng log đọc được vào và ra, không phải ↓0 / ↑0',
       !/↓0 · |↓0 \/ ↑0/.test(sau.dongToken) && /↓[\d.]*[1-9]|↑[\d.]*[1-9]/.test(sau.dongToken),
       JSON.stringify(sau.dongToken.slice(0, 70)));
  }
  /* Khối Hạn mức đã dùng phải TỰ NÓI trạng thái của nó: có hàng thì có bảng
   * model, không hàng nào thì nói rõ là ngoài khoảng hay chưa có request nào
   * bao giờ. Một bảng trống không lời đọc ra là hỏng. */
  ok('khối Hạn mức đã dùng tự nói trạng thái của nó',
     sau.tieuDeBang.length > 0
       || /Không có request nào trong|Chưa có request nào/.test(sau.chuKhoiDung),
     JSON.stringify(sau.chuKhoiDung.replace(/\n/g, ' ').slice(0, 110)));

  /* Thanh đo hạn mức phải RỘNG THẬT ở màn hẹp. Ba giám khảo độc lập cùng tìm ra
   * lỗi cũ: planLines phát grid-template-columns nội tuyến nên luật @media
   * 760px chưa bao giờ chạy, và thanh đo teo còn 36px ở 430px. */
  await p2.setViewportSize({ width: 430, height: 900 });
  await p2.waitForTimeout(800);
  const hep = await p2.evaluate(() => {
    const m = document.querySelector('#check-out .meter');
    return {
      rongThanhDo: m ? Math.round(m.getBoundingClientRect().width) : -1,
      tran: Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth),
    };
  });
  console.log('    430px: thanh đo', hep.rongThanhDo + 'px, tràn', hep.tran + 'px');
  ok('430px: trang kiểm tra key không tràn ngang', hep.tran <= 2, '(tràn ' + hep.tran + 'px)');
  /* -1 là "không thấy thanh đo nào". Bản trước cho nó qua, nên phép kiểm
   * xanh mà không đo gì: key thử chưa có gói thì thẻ Hạn mức không được vẽ.
   * Nay mkpdev gắn gói cho key thử, nên thiếu thanh đo là một lỗi thật. */
  ok('430px: thanh đo hạn mức rộng hơn 150px',
     hep.rongThanhDo > 150, hep.rongThanhDo + 'px');
  await p2.screenshot({ path: `${OUT}/08-kiem-tra-key.png`, fullPage: true });
  await p2.setViewportSize({ width: 1280, height: 900 });

  /* Dải báo (key hết hạn, chưa gắn gói, hết chỗ) đứng ngay dưới thẻ key. Key thử
   * có gói nên trạng thái ấy không tự hiện: chèn đúng dải doCheck dựng vào đúng
   * chỗ ấy, đo, rồi gỡ. */
  const daiBao = await p2.evaluate(() => {
    const the = document.querySelector('#check-out .keycard');
    if (!the) return null;
    const d = document.createElement('div');
    d.className = 'note warn';
    d.textContent = 'Key chưa gắn gói nào.';
    the.after(d);
    const gap = Math.round(d.getBoundingClientRect().top - the.getBoundingClientRect().bottom);
    d.remove();
    return gap;
  });
  ok('dải báo ngay dưới thẻ key không dính thẻ', daiBao !== null && daiBao >= 8, '(đo ' + daiBao + 'px)');

  /* THẺ THÔNG TIN KEY trên trang kiểm tra key: người vận hành báo trang này thiếu model
   * được phép và các giới hạn của key. Khách chưa đăng nhập thì không có lời
   * mời mở trang quản lý key. */
  const tt = await p2.evaluate(() => ({
    the: !!document.querySelector('#check-out .kinfo'),
    muc: [...document.querySelectorAll('#check-out .kinfo dt')].map(e => e.innerText.trim().toLowerCase()),
    moiMo: /Đây là key của bạn/.test((document.querySelector('#check-out') || {}).innerText || ''),
  }));
  // "Hạn key", không còn "Hạn dùng": hạn dùng là của từng gói, ở thẻ gói
  // (người vận hành chốt 2026-10-05).
  ok('trang kiểm tra key có thẻ thông tin key đủ model, tốc độ, IP, nhà cung cấp, hạn key',
     tt.the && ['model được phép', 'giới hạn tốc độ', 'ip được phép', 'nhà cung cấp', 'hạn key'].every(x => tt.muc.includes(x)), JSON.stringify(tt.muc));
  ok('khách kiểm key KHÔNG được mời mở trang quản lý key', !tt.moiMo);
}

/* ===== THANH ĐIỀU HƯỚNG ĐIỆN THOẠI, CHƯA ĐĂNG NHẬP =====
 *
 * Người vận hành báo 2026-10-03: menu Kiểm tra key / Đăng nhập trên điện thoại bị cắt,
 * vuốt thì cả vùng menu trôi mọi chiều. Đo trước khi sửa ở 390px: vùng tab
 * 85px cho 199px nội dung, tab Đăng nhập nằm hẳn ngoài màn hình, hàng tab cuộn
 * dọc được 1px. */
{
  const cm = await b.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, deviceScaleFactor: 3 });
  const pm = await cm.newPage();
  await pm.goto(PORTAL, { waitUntil: 'networkidle' });
  await pm.waitForTimeout(800);
  const n = await doNav(pm);
  console.log('    390px chưa đăng nhập:', JSON.stringify(n));
  ok('390px chưa đăng nhập: mọi tab nằm trọn trong màn hình', n.tabs.length === 2 && n.ngoaiManHinh.length === 0, JSON.stringify(n.ngoaiManHinh));
  ok('390px chưa đăng nhập: hàng tab KHÔNG cuộn dọc được', n.cuonDoc === 0, n.cuonDoc + 'px');
  ok('390px chưa đăng nhập: trang không tràn ngang', n.tranTrang <= 0, n.tranTrang + 'px');
  await pm.screenshot({ path: `${OUT}/07b-nav-dien-thoai.png` });
  await cm.close();
}

/* ===== NÚT TELEGRAM: MỘT KHỐI CHO ĐĂNG NHẬP VÀ ĐĂNG KÝ =====
 *
 * Người vận hành báo 2026-10-04: bấm Start rồi mà không đăng nhập được, một lỗi chớp qua
 * không kịp đọc, trang Đăng ký không có nút như trang Đăng nhập, và có hai hệ
 * khác nhau. mkpdev chạy bot giả nên nút luôn hiện; window.open bị thay bằng
 * một cửa sổ giả để phép soi không ra mạng. */
{
  const pt = await b.newPage({ viewport: { width: 1280, height: 900 } });
  const nutTg = async (hash) => {
    await pt.goto(PORTAL + hash, { waitUntil: 'networkidle' });
    await pt.waitForTimeout(900);
    return pt.evaluate(() => ({
      nut: [...document.querySelectorAll('#page .tg-khoi button')].map(x => x.textContent.trim()),
      widget: !!document.querySelector('script[src*="telegram-widget"], iframe[src*="oauth.telegram.org"]'),
      gap: !!document.querySelector('#page details'),
    }));
  };
  const dn = await nutTg('#auth');
  const dk = await nutTg('#register');
  ok('Đăng nhập và Đăng ký: mỗi trang đúng một nút Telegram, cùng một khối',
     dn.nut.length === 1 && dk.nut.length === 1 && /Telegram/.test(dn.nut[0]) && /Telegram/.test(dk.nut[0]),
     JSON.stringify({ dn, dk }));
  ok('không còn Telegram Login Widget hay mục gấp "chưa cài Telegram"',
     !dn.widget && !dk.widget && !dn.gap && !dk.gap, JSON.stringify({ dn, dk }));

  await pt.goto(PORTAL + '#auth', { waitUntil: 'networkidle' });
  await pt.waitForTimeout(900);
  await pt.evaluate(() => {
    window.__moRa = [];
    window.open = () => ({ close() {}, location: { set href(u) { window.__moRa.push(u); } } });
  });
  /* Hai lượt hỏi đầu bị trả 429, như khi chạm trần tần suất: trang phải CHỜ
   * TIẾP. Bản trước bỏ cuộc ở lỗi đầu tiên và hiện một thông báo 5 giây, đúng
   * cái lỗi chớp qua người vận hành không kịp đọc. Máy chủ đã tách lượt hỏi khỏi xô đăng
   * nhập, nên không ép 429 thì phép soi không bao giờ đi qua nhánh này. */
  let bi429 = 0;
  await pt.route('**/auth/telegram/poll*', route => {
    if (bi429 >= 2) return route.continue();
    bi429++;
    return route.fulfill({ status: 429, contentType: 'application/json',
      body: JSON.stringify({ error: 'quá nhiều lượt từ địa chỉ này, thử lại sau một phút' }) });
  });
  if (dn.nut.length === 1) await pt.click('#page .tg-khoi button');
  /* Chờ 25 giây: bản trước còn bị chặn thật quanh giây thứ 20. */
  await pt.waitForTimeout(25000);
  const cho = await pt.evaluate(() => ({
    moRa: window.__moRa,
    trangThai: ((document.getElementById('tg-state') || {}).textContent || '').trim(),
    loi: [...document.querySelectorAll('#toasts .toast')].map(x => x.textContent.trim()),
    dangHoi: typeof _tgPoll !== 'undefined' && !!_tgPoll,
  }));
  ok('bấm nút Telegram mở đúng link t.me kèm vé',
     cho.moRa.length === 1 && /^https:\/\/t\.me\/[A-Za-z0-9_]+\?start=[0-9a-f]{32}$/.test(cho.moRa[0]), JSON.stringify(cho.moRa));
  ok('bị chặn tần suất thì trang chờ tiếp; 25 giây sau vẫn chờ Start, không thông báo lỗi nào',
     bi429 === 2 && /Đang chờ/.test(cho.trangThai) && cho.dangHoi && cho.loi.length === 0, JSON.stringify({ bi429, ...cho }));
  await pt.screenshot({ path: `${OUT}/07c-nut-telegram.png` });
  await pt.evaluate(() => { if (typeof tgDungCho === 'function') tgDungCho(); });
  await pt.close();
}

/* ===== MÃ GIỚI THIỆU BẮT BUỘC: CHẶN TRƯỚC NÚT ĐĂNG KÝ =====
 *
 * Người vận hành báo 2026-10-06: bật "chỉ nhận đăng ký qua liên kết giới thiệu" mà nút
 * Telegram vẫn đăng ký được, sinh một tài khoản chờ duyệt rồi báo lỗi. Khối này
 * TỰ BẬT cờ trên bản sao (không dựa vào cấu hình bản sao đang mang), soi trang
 * Đăng ký, rồi trả cờ về như cũ. window.open được thay như khối trên, và hai câu
 * trả lời 403 của lượt hỏi được dựng bằng route để đi đúng nhánh của trang. */
{
  const cờCũ = await page.evaluate(async () => {
    const s = (await apiGet('/settings')).settings || {};
    return {registration_open: String(s.registration_open || 'false'),
            registration_require_invite: String(s.registration_require_invite || 'false')};
  });
  const mãĐúng = await page.evaluate(async () =>
    (((await apiGet('/users?limit=500')).users || []).find(u => u.referral_code) || {}).referral_code || '');
  await page.evaluate(() => apiPost('/settings', {registration_open: 'true', registration_require_invite: 'true'}));
  const pr = await b.newPage({ viewport: { width: 1280, height: 900 } });
  pr.setDefaultTimeout(8000);
  await pr.goto(PORTAL + '#register', { waitUntil: 'networkidle' });
  await pr.waitForTimeout(900);
  const đọc = () => pr.evaluate(() => {
    const ô = document.getElementById('reg-ref');
    const khoá = id => { const n = document.getElementById(id); return n ? n.disabled : null; };
    return {
      ôĐầu: (document.querySelector('#page .card input') || {}).id || '',
      nhãn: ô ? ((ô.closest('.ctl') || {}).textContent || '').trim() : '',
      tg: khoá('tg-btn'), dk: khoá('reg-btn'),
    };
  });
  const đầu = await đọc();
  ok('chỉ nhận người có mã: ô mã giới thiệu đứng đầu thẻ Đăng ký và ghi là bắt buộc',
     đầu.ôĐầu === 'reg-ref' && /Mã giới thiệu/.test(đầu.nhãn) && !/nếu có/.test(đầu.nhãn), JSON.stringify(đầu));
  ok('chỉ nhận người có mã: nút Telegram và nút Tạo tài khoản khoá khi ô mã trống',
     đầu.tg === true && đầu.dk === true, JSON.stringify(đầu));
  await pr.fill('#reg-ref', 'MAKHONGCO');
  const cóMã = await đọc();
  ok('gõ mã thì hai nút đăng ký mở', cóMã.tg === false && cóMã.dk === false, JSON.stringify(cóMã));

  await pr.evaluate(() => {
    window.__moRa = []; window.__đóng = 0;
    window.open = () => ({ close() { window.__đóng++; }, location: { set href(u) { window.__moRa.push(u); } } });
  });
  if (cóMã.tg === false) await pr.click('#tg-btn');
  await pr.waitForTimeout(1500);
  const sai = await pr.evaluate(() => ({ moRa: window.__moRa, đóng: window.__đóng,
    trạngThái: ((document.getElementById('tg-state') || {}).textContent || '').trim() }));
  ok('mã sai: không mở Telegram, báo mã không đúng ngay dưới nút',
     sai.moRa.length === 0 && sai.đóng === 1 && /mã giới thiệu không đúng/i.test(sai.trạngThái), JSON.stringify(sai));

  ok('bản sao có một mã giới thiệu thật để soi', !!mãĐúng);
  if (mãĐúng) {
    await pr.fill('#reg-ref', mãĐúng);
    if (await pr.isEnabled('#tg-btn')) await pr.click('#tg-btn');
    await pr.waitForTimeout(1500);
    const đúng = await pr.evaluate(() => ({ moRa: window.__moRa,
      trạngThái: ((document.getElementById('tg-state') || {}).textContent || '').trim() }));
    ok('mã đúng: mở Telegram kèm vé và chờ Start',
       đúng.moRa.length === 1 && /^https:\/\/t\.me\/[A-Za-z0-9_]+\?start=[0-9a-f]{32}$/.test(đúng.moRa[0]) && /Đang chờ/.test(đúng.trạngThái),
       JSON.stringify(đúng));
    await pr.evaluate(() => tgDungCho());
  }
  await pr.fill('#reg-ref', '');
  const xoá = await đọc();
  ok('xoá mã thì hai nút khoá lại', xoá.tg === true && xoá.dk === true, JSON.stringify(xoá));

  /* Hai câu trả lời 403 của lượt hỏi: Telegram chưa có tài khoản ở trang chỉ
   * nhận người có mã thì chỉ đường sang Tạo tài khoản; đang chờ duyệt thì sang
   * trang Chờ duyệt kèm tên, không in chữ đỏ. */
  let mãGửi = '';
  const hỏiTrả = async (thân, gõ = '12a3456') => {
    /* Cùng địa chỉ thì trình duyệt không nạp lại trang, và ô mã của lượt trước
     * còn đó để bị gõ nhầm. */
    await pr.goto('about:blank');
    await pr.goto(PORTAL + '#auth', { waitUntil: 'networkidle' });
    await pr.waitForTimeout(700);
    await pr.evaluate(() => { window.open = () => ({ close() {}, location: { set href(u) {} } }); });
    await pr.unroute('**/auth/telegram/*').catch(() => {});
    await pr.route('**/auth/telegram/poll*', route => route.fulfill({ status: 200,
      contentType: 'application/json', body: JSON.stringify({ status: 'code' }) }));
    await pr.route('**/auth/telegram/confirm', route => { mãGửi = (route.request().postDataJSON() || {}).code;
      return route.fulfill({ status: thân.http || 403, contentType: 'application/json', body: JSON.stringify(thân) }); });
    await pr.click('#page .tg-khoi button');
    await pr.waitForSelector('#tg-ma', { timeout: 6000 });
    /* Gõ từng phím như người dùng: đủ sáu số là trang tự gửi. Dán thì chữ vào
     * MỘT lần, như bàn phím điện thoại dán cả tin nhắn của bot. */
    if (gõ.length > 10) { await pr.focus('#tg-ma'); await pr.keyboard.insertText(gõ); }
    else await pr.locator('#tg-ma').pressSequentially(gõ);
    await pr.waitForTimeout(700);
    return pr.evaluate(() => ({ hash: location.hash,
      trạngThái: ((document.getElementById('tg-state') || {}).innerHTML || ''),
      trang: ((document.getElementById('page') || {}).textContent || '').replace(/\s+/g, ' ').slice(0, 400) }));
  };
  const nhầm = await hỏiTrả({http: 400, error: 'mã không đúng, xem lại tin nhắn của bot', status: 'wrong_code'});
  const ôMã = await pr.evaluate(() => { const o = document.getElementById('tg-ma');
    return { có: !!o, trống: o && o.value === '', lỗi: (document.getElementById('tg-ma-loi') || {}).textContent || '' }; });
  ok('đã bấm Start: trang hỏi mã 6 số; gõ nhầm thì báo ngay tại ô và cho gõ lại',
     ôMã.có && ôMã.trống && /mã không đúng/.test(ôMã.lỗi) && /mã 6 số/.test(nhầm.trạngThái), JSON.stringify(ôMã));
  await pr.screenshot({ path: `${OUT}/07e-ma-telegram.png` });
  await pr.setViewportSize({ width: 430, height: 900 });
  await pr.waitForTimeout(300);
  const tràn = await pr.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  ok('ô nhập mã không tràn ngang trên điện thoại', tràn <= 0, String(tràn));
  await pr.screenshot({ path: `${OUT}/07f-ma-telegram-430.png` });
  await pr.setViewportSize({ width: 1280, height: 900 });
  const cầnMã = await hỏiTrả({error: 'Telegram này chưa có tài khoản, và trang chỉ nhận đăng ký bằng mã giới thiệu.', status: 'invite_required'});
  ok('Telegram chưa có tài khoản ở trang chỉ nhận người có mã: báo rõ và chỉ sang Tạo tài khoản',
     /mã giới thiệu/.test(cầnMã.trạngThái) && /authTab\('register'\)/.test(cầnMã.trạngThái) && !/class="note bad"/.test(cầnMã.trạngThái),
     JSON.stringify(cầnMã.trạngThái.slice(0, 200)));
  const chờ = await hỏiTrả({error: 'tài khoản đang chờ người vận hành duyệt', status: 'pending', username: 'nguoi_cho_duyet'},
    'Bot, [22/12/2026 10:15]\nMã của bạn: 004321\n\nNhập mã này vào trang https://vi-du.test/user bạn vừa mở. Mã có hạn 5 phút.');
  ok('dán cả tin nhắn của bot vào ô: trang tự lấy đúng mã 6 số', mãGửi === '004321', JSON.stringify(mãGửi));
  ok('đang chờ duyệt: sang trang Chờ duyệt kèm tên, không in chữ đỏ',
     /pending/.test(chờ.hash) && chờ.trang.includes('nguoi_cho_duyet'), JSON.stringify(chờ));
  await pr.screenshot({ path: `${OUT}/07d-ma-gioi-thieu.png` });
  await pr.close();
  await page.evaluate(c => apiPost('/settings', c), cờCũ);
}

// ---------------------------------------------- phần đã đăng nhập
const USER_THU = process.env.MKP_UI_USER || '';
const PASS_THU = process.env.MKP_UI_PASS || '';
if (!USER_THU || !PASS_THU) {
  console.log('\n== phần đã đăng nhập: bỏ qua, không có MKP_UI_USER/MKP_UI_PASS');
} else {
  console.log('\n== phần đã đăng nhập');
  const p3 = await b.newPage({ viewport: { width: 1400, height: 1000 } });
  p3.on('console', m => { if (m.type() === 'error') conLoi2.push('[đăng nhập] ' + m.text()); });
  p3.on('pageerror', e => conLoi2.push('[đăng nhập] pageerror: ' + e.message));
  await p3.goto(PORTAL + '#auth', { waitUntil: 'networkidle' });
  await p3.waitForTimeout(1200);
  await p3.fill('#login-user', USER_THU);
  await p3.fill('#login-pass', PASS_THU);
  /* Đăng nhập xong trang TỰ NẠP LẠI, nên lời gọi doLogin mất ngữ cảnh giữa chừng:
   * gửi nó mà không chờ nó, và chờ sự kiện load của lần nạp ấy. Không dùng
   * waitForNavigation: history.replaceState cũng tính là một lần chuyển trang nên
   * nó về trước khi trang nạp lại. */
  const napLai = p3.waitForEvent('load', { timeout: 15000 }).then(() => true, () => false);
  await p3.evaluate(() => { doLogin(); });
  const daNapLai = await napLai;
  await p3.waitForTimeout(2600);
  const vao = await p3.evaluate(() => ({
    hash: location.hash,
    ten: (document.querySelector('.nav-user, .nav-me') || {}).innerText || '',
    coBieuDo: !!document.querySelector('.chart-card'),
  }));
  console.log('    sau đăng nhập:', JSON.stringify(vao.hash), '· biểu đồ:', vao.coBieuDo);
  ok('đăng nhập bằng mật khẩu vào được Bảng điều khiển', vao.hash === '#home', JSON.stringify(vao.hash));
  ok('đăng nhập xong trang nạp lại, không giữ gì của người dùng trước', daNapLai);

  /* IP CHỌN TRONG MODAL, VÀ TÊN KEY KHÔNG ĐƯỢC MẤT.
   *
   * Khối này PHẢI nằm trong phần đã đăng nhập. Bản đầu đặt nó ở p2 — trang đó
   * chưa có phiên nào — nên lời gọi /me/keys trả "chưa đăng nhập" và cả lượt
   * chạy dừng bằng một exception, không phải một dòng đỏ.
   *
   * Tuyến /me/keys/update ghi đè cả hàng key và lấy Name từ thân yêu cầu, nên
   * một đường lưu gửi thiếu name là XOÁ TÊN key; comment tại tuyến ấy đã ghi
   * một lần cùng lớp lỗi với hai trường binding. Modal IP lưu ngay nên nó đi
   * qua đúng con đường đó. */
  const kEm = await p3.evaluate(async () => {
    const r = await get('/me/keys');
    return (r.keys || [])[0] || null;
  });
  if (!kEm) {
    console.log('    bỏ qua phép kiểm IP: người dùng thử không có key nào');
  } else {
    await p3.evaluate(id => go('key', id), kEm.id);
    await p3.waitForFunction(() => /key/.test(location.hash), null, {timeout: 10000});
    await p3.waitForTimeout(1200);
    await p3.evaluate(() => keyTabPick('caidat'));
    await p3.waitForFunction(() => !!document.getElementById('key-ips-nhan'),
      null, {timeout: 15000});

    const ôCũ = await p3.evaluate(() => ({
      ôText: !!document.getElementById('key-ips'),
      nhãn: (document.getElementById('key-ips-nhan') || {}).textContent || '',
      tên: (document.getElementById('key-name') || {}).value,
    }));
    ok('trang key của user không còn ô text IP phân cách bằng phẩy',
       ôCũ.ôText === false, JSON.stringify(ôCũ));
    ok('IP hiện bằng chữ, có nhãn đọc được', ôCũ.nhãn.length > 0, JSON.stringify(ôCũ.nhãn));

    /* Lưu rồi ĐỌC LẠI TỪ MÁY CHỦ: một lời báo "Đã lưu" trên màn hình không
     * chứng minh hàng trong bảng còn nguyên tên. */
    const tênTrước = ôCũ.tên;
    const kq = await p3.evaluate(async () => {
      suaIP();
      await new Promise(r => setTimeout(r, 400));
      document.getElementById('ip-box').value = '203.0.113.7\n192.168.1.*';
      await luuIP();
      await new Promise(r => setTimeout(r, 700));
      const r = await get('/me/keys/detail?id=' + encodeURIComponent(currentKey));
      return {tên: (r.key || {}).name, ips: (r.key || {}).ip_allowlist || []};
    });
    ok('lưu IP qua modal thì máy chủ nhận đúng hai mục',
       kq.ips.length === 2 && kq.ips.includes('203.0.113.7'), JSON.stringify(kq.ips));
    ok('lưu IP KHÔNG làm mất tên key',
       (kq.tên || '') === (tênTrước || ''),
       JSON.stringify({trước: tênTrước, sau: kq.tên}));
  }

  if (vao.hash === '#home') {
    /* CHIP TRONG TIÊU ĐỀ KHÔNG ĐƯỢC THỪA HƯỞNG CHỮ THƯA CỦA h1.
     * .masthead h1 đặt letter-spacing:-.04em, và ở cỡ chữ 40px đó là -1.6px.
     * Chip nằm trong h1 nên nó nhận nguyên con số tuyệt đối ấy trong khi chữ
     * của nó chỉ 11px: đo được dấu cách biến mất, "Đang dùng" thành "Đangdùng",
     * và chip hẹp đi 14px. */
    /* CHỌN KEY CÓ ĐỦ DÒNG LOG, không bốc keys[0].
     *
     * Khối phân trang chỉ hiện khi tổng số dòng vượt một trang, nên bốc key
     * đầu tiên là để gate xanh hay đỏ tuỳ key nào tình cờ đứng đầu. Đo được
     * ngày 2026-09-19: user thử đổi theo lưu lượng (harness lấy user có nhiều
     * dòng chốt nhất), key đầu của user mới chỉ có 15 dòng, và gate đỏ trong
     * khi mã không đổi gì. */
    const chọn = await p3.evaluate(async () => {
      const ks = (await get('/me/keys')).keys || [];
      for (const k of ks) {
        const r = await get('/me/logs?key_id=' + encodeURIComponent(k.id) + '&limit=1');
        if (Number(r.total || 0) > 50) return {id: k.id, tổng: Number(r.total)};
      }
      return {id: (ks[0] || {}).id || '', tổng: 0};
    });
    const kid = chọn.id;
    if (kid) {
      await p3.evaluate(id => go('key', id), kid);
      await p3.waitForTimeout(1800);
      /* CHỦ KEY PHẢI TỰ TẠO LẠI CHUỖI ĐƯỢC.
       *
       * Chuỗi lộ thì mỗi phút chờ người vận hành là một phút người khác gọi
       * được bằng key của họ. Kiểm cả nhãn và lời gọi gắn vào nút: một nút
       * đúng chữ mà không gọi gì là một nút chết. */
      const nútChuỗi = await p3.evaluate(() => {
        const b = [...document.querySelectorAll('button')]
          .find(e => /Tạo chuỗi mới/i.test(e.innerText));
        return b ? { chữ: b.innerText.trim(), gọi: b.getAttribute('onclick') || '' } : null;
      });
      console.log('    nút tạo chuỗi mới:', JSON.stringify(nútChuỗi));
      ok('trang key của người dùng có nút Tạo chuỗi mới', !!nútChuỗi);
      ok('nút Tạo chuỗi mới gọi đúng hàm',
        !!nútChuỗi && /regenerateOwnKey/.test(nútChuỗi.gọi),
        JSON.stringify(nútChuỗi && nútChuỗi.gọi));
      await p3.waitForTimeout(2200);
      const chip = await p3.evaluate(() => {
        const e = document.querySelector('.masthead h1 .pill');
        if (!e) return null;
        return { chu: e.innerText, ls: getComputedStyle(e).letterSpacing };
      });
      console.log('    chip trạng thái:', JSON.stringify(chip));
      ok('chip trạng thái trong tiêu đề không bị bóp chữ',
         !!chip && chip.ls === 'normal', chip ? chip.ls : 'không thấy chip');
      ok('chip trạng thái vẫn còn dấu cách trong chữ',
         !!chip && /\s/.test(chip.chu.trim()), chip ? JSON.stringify(chip.chu) : '');

      // Tab Log của key: phân trang phải thật.
      /* Chờ danh sách hiện ra chứ không chờ một khoảng cố định: trang gọi bốn đường cùng
       * lúc và máy bận thì hai giây không đủ. Trang hỏng thật thì hết mười giây vẫn đỏ. */
      await p3.evaluate(() => keyTabPick('log'));
      await p3.waitForFunction(() => document.querySelector('#key-pager') && document.querySelector('#key-rows tbody tr'), null, { timeout: 10000 }).catch(() => {});
      const kp = await p3.evaluate(() => ({
        chu: (document.getElementById('key-pager') || {}).innerText || '',
        soDong: document.querySelectorAll('#key-rows tbody tr').length,
      }));
      console.log('    phân trang tab Log:', JSON.stringify(kp.chu.replace(/\n/g, ' ')),
                  '·', kp.soDong, 'dòng · key có', chọn.tổng, 'dòng');
      if (chọn.tổng > 50) {
        ok('tab Log của key có khối phân trang', /trang 1 \//.test(kp.chu.replace(/\n/g, ' ')),
           JSON.stringify(kp.chu.replace(/\n/g, ' ')));
      } else {
        console.log('BỎ QUA  phân trang tab Log: không key nào của user thử có hơn 50 dòng');
      }
      /* CỘT MODEL CỦA CỔNG NGƯỜI DÙNG: cùng hàm vẽ chuỗi với trang quản trị,
       * nhiều nhất hai tên, không còn chữ "Yêu cầu", và tên gửi lên nhà cung
       * cấp không bao giờ tới trang này. */
      const cotModel = await p3.evaluate(() => {
        const o = [...document.querySelectorAll('#key-rows .mchain')];
        return {so: o.length, nhieuNhat: Math.max(0, ...o.map(c => c.querySelectorAll('.mc-top, .mc-sub').length)),
          chuCu: [...document.querySelectorAll('#key-rows td')].some(td => /^Yêu cầu /m.test(td.innerText))};
      });
      ok('cổng người dùng vẽ cột Model bằng chuỗi model dùng chung', cotModel.so > 0, JSON.stringify(cotModel));
      ok('chuỗi model của cổng người dùng không quá hai tên', cotModel.nhieuNhat <= 2, JSON.stringify(cotModel));
      ok('cột Model của cổng người dùng không còn chữ Yêu cầu', !cotModel.chuCu, JSON.stringify(cotModel));
    }

    await p3.evaluate(() => go('home'));
    await p3.waitForTimeout(2200);
    const doTrang = async () => p3.evaluate(() => {
      const kh = document.getElementById('home-pager');
      const rows = [...document.querySelectorAll('#home-rows tbody tr')];
      return {
        chu: kh ? kh.innerText.replace(/\n/g, ' ') : '',
        soDong: rows.length,
        // Mốc tuyệt đối (data-ts) thay cho chữ "N phút trước": chữ ấy đổi khi
        // đồng hồ qua mốc phút giữa hai lần đọc, và phép so dưới đỏ oan.
        dongDau: rows.length ? (rows[0].querySelector('[data-ts]') || {dataset: {}}).dataset.ts + '|'
          + [...rows[0].children].slice(1).map(td => td.innerText).join('\t').slice(0, 40) : '',
        truocTat: !!(kh && kh.querySelector('button[disabled]')),
      };
    });
    const t1 = await doTrang();
    await p3.evaluate(() => homeLogPage(1));
    await p3.waitForTimeout(1800);
    const t2 = await doTrang();
    console.log('    trang 1:', JSON.stringify(t1.chu), '·', t1.soDong, 'dòng');
    console.log('    trang 2:', JSON.stringify(t2.chu), '·', t2.soDong, 'dòng');
    ok('bảng log Bảng điều khiển có khối phân trang', /trang 1 \//.test(t1.chu), JSON.stringify(t1.chu));
    ok('trang 1 tắt nút Trước', t1.truocTat);
    /* Đây mới là phép kiểm thật: sang trang 2 phải ra DÒNG KHÁC. Một khối
     * phân trang vẽ đẹp mà bấm không đổi dữ liệu thì tệ hơn không có. */
    ok('sang trang 2 thì bảng đổi dòng',
       t2.soDong > 0 && t2.dongDau !== t1.dongDau,
       JSON.stringify([t1.dongDau, t2.dongDau]));
    ok('trang 2 bật lại nút Trước', !t2.truocTat);
    await p3.evaluate(() => homeLogPage(-1));
    await p3.waitForTimeout(1500);
    /* Lật trang nhanh tay: trang trước về sau thì bản trước vẽ hàng và thanh phân
     * trang của nó trong khi đang đứng ở trang kia. Không cắm mốc vào bảng: nhịp
     * live 10 giây vẽ lại bảng một cách hợp lệ và sẽ cuốn mốc đi. */
    const coTrang = await p3.evaluate(() => String(CO_TRANG));
    const trangCu = await napCu(p3, {
      giu: u => u.pathname.endsWith('/me/logs') && u.searchParams.get('offset') === coTrang,
      dau: () => homeLogPage(1), sau: () => homeLogPage(-1),
      cho: u => u.pathname.endsWith('/me/logs') && u.searchParams.get('offset') === '0',
      doc: () => ({ trang: homePage, pager: ((document.getElementById('home-pager') || {}).innerText || '').replace(/\n/g, ' '),
        dongDau: (r => r ? (r.querySelector('[data-ts]') || {dataset: {}}).dataset.ts + '|'
          + [...r.children].slice(1).map(td => td.innerText).join('\t').slice(0, 40) : '')(document.querySelector('#home-rows tbody tr')) }) });
    ok('Bảng điều khiển: lật trang nhanh tay thì trang cũ không vẽ đè trang đang đứng',
       trangCu.cuoi.trang === 1 && /trang 1 \//.test(trangCu.cuoi.pager) && trangCu.cuoi.dongDau === t1.dongDau,
       JSON.stringify(trangCu));
  }


  /* ===== LƯỢT CŨ KHÔNG ĐÈ TRANG MỚI =====
   *
   * Bản trước của route() không so gì: lượt về sau cùng thắng. Mỗi cảnh giữ một
   * lời gọi của trang đầu 3 giây, mở trang đầu rồi chuyển ngay sang trang sau,
   * cắm một mốc vào trang sau khi nó vẽ xong, rồi chờ lượt cũ về. Mốc còn tức
   * lượt cũ không vẽ đè; nhịp live còn 0 tức nó không để lại nhịp của trang cũ. */
  const luotCongCu = async (giu, dau, sau, thamSo) => {
    await p3.evaluate(() => go('wallet'));
    await p3.waitForFunction(() => location.hash === '#wallet' && !document.querySelector('#page .skel'), null, { timeout: 15000 });
    await p3.route(giu, async r => { await new Promise(f => setTimeout(f, 3000)); await r.continue().catch(() => {}); });
    await canhLoi(p3, '#page > .note.bad');
    await p3.evaluate(dau, thamSo);
    await p3.waitForFunction(() => !!document.querySelector('#page .skel'), null, { timeout: 5000 }).catch(() => {});
    await p3.evaluate(sau, thamSo);
    await p3.waitForFunction(() => !document.querySelector('#page .skel'), null, { timeout: 15000 }).catch(() => {});
    await p3.evaluate(() => { const m = document.createElement('i'); m.id = 'moc-luot-moi'; document.getElementById('page').appendChild(m); });
    await p3.waitForTimeout(4000);
    const kq = await p3.evaluate(() => ({ hash: location.hash, conMoc: !!document.getElementById('moc-luot-moi'),
      nhipLive: _liveTimers.length, khoa: currentKey, ip: _ipDraft.slice() }));
    kq.loi = await docLoi(p3);
    await p3.unroute(giu);
    return kq;
  };
  const nhaCu = await luotCongCu(u => u.pathname.endsWith('/me/logs'), () => go('home'), () => go('shop'));
  ok('cổng người dùng: lượt cũ của trang chủ không vẽ đè trang Mua gói',
     nhaCu.hash === '#shop' && nhaCu.conMoc && nhaCu.nhipLive === 0 && !nhaCu.loi, JSON.stringify(nhaCu));
  const haiKeyEm = await p3.evaluate(async () => ((await get('/me/keys')).keys || []).slice(0, 2).map(k => k.id));
  if (haiKeyEm.length < 2) {
    console.log('    bỏ qua chốt lượt cũ của trang key ở cổng: người dùng thử có dưới hai key');
  } else {
    const [kA, kB] = haiKeyEm;
    const ipB = await p3.evaluate(async id => ((await get('/me/keys/detail?id=' + encodeURIComponent(id))).key || {}).ip_allowlist || [], kB);
    const keyCu = await luotCongCu(u => u.pathname.endsWith('/me/keys/detail') && u.searchParams.get('id') === kA,
      ([a]) => go('key', a), ([, b]) => go('key', b), [kA, kB]);
    ok('cổng người dùng: lượt cũ của trang key không đè trang và danh sách IP đang sửa',
       keyCu.conMoc && !keyCu.loi && keyCu.khoa === kB && JSON.stringify(keyCu.ip) === JSON.stringify(ipB), JSON.stringify({ ...keyCu, A: kA, B: kB, ipB }));
  }

  /* ===== TRANG NGƯỜI DÙNG ĐÃ ĐĂNG NHẬP: ĐỦ THÔNG TIN KEY =====
   *
   * Người vận hành báo 2026-10-03: đăng nhập rồi thì không kiểm key được nữa; trang Key
   * thiếu biểu đồ và giới hạn; danh sách key ở trang chủ không có gói, hạn mức
   * còn lại hay giới hạn model. */
  await p3.evaluate(() => go('home'));
  await p3.waitForTimeout(2500);
  const nhaDN = await doNav(p3);
  ok('đã đăng nhập: có tab Kiểm tra key', nhaDN.tabs.includes('Kiểm tra key'), JSON.stringify(nhaDN.tabs));
  ok('đã đăng nhập, 1400px: logo, tab và người dùng không chồng nhau', nhaDN.chong <= 0, nhaDN.chong + 'px');
  const nha = await p3.evaluate(() => {
    const the = [...document.querySelectorAll('.keyitem')];
    return {
      soThe: the.length, soKey: (myKeys || []).length,
      coGoi: the.filter(e => e.querySelector('.goi')).length,
      coModel: the.filter(e => /model/i.test((e.querySelector('.gh') || {}).innerText || '')).length,
      coDongHanMuc: the.filter(e => e.querySelector('.goi .meter')).length,
      coGoiThat: (myKeys || []).filter(k => (k.plans || []).length).length,
      khoiDung: !!document.querySelector('#page .ua'),
      soBieuDoCu: document.querySelectorAll('#page .chart-card').length,
    };
  });
  console.log('    trang chủ:', JSON.stringify(nha));
  ok('trang chủ: mỗi key một thẻ, thẻ nào cũng có gói và giới hạn model',
     nha.soThe === nha.soKey && nha.soThe > 0 && nha.coGoi === nha.soThe && nha.coModel === nha.soThe, JSON.stringify(nha));
  ok('trang chủ: key có gói thì thẻ có thanh hạn mức', nha.coDongHanMuc === nha.coGoiThat, JSON.stringify(nha));
  /* Người vận hành chốt 2026-10-03: trang chủ GIỮ hai biểu đồ cũ (Token theo thời gian,
   * Request). Khối Hạn mức đã dùng chỉ ở trang kiểm tra key và trang Key. */
  ok('trang chủ: giữ hai biểu đồ cũ, không có khối Hạn mức đã dùng', nha.soBieuDoCu === 2 && !nha.khoiDung, JSON.stringify(nha));

  const kTong = await p3.evaluate(() => (myKeys[0] || {}).id || '');
  if (kTong) {
    await p3.evaluate(id => { keyTab = 'tongquan'; go('key', id); }, kTong);
    await p3.waitForFunction(() => !!document.querySelector('#key-usage'), null, {timeout: 15000});
    await p3.waitForTimeout(800);
    const tk = await p3.evaluate(() => ({
      tab: (document.querySelector('.page-tab.on') || {}).innerText || '',
      the: !!document.querySelector('#page .kinfo'),
      ip: [...document.querySelectorAll('#page .kinfo dt')].some(e => /IP/i.test(e.innerText)),
      khoiDung: !!document.querySelector('#key-usage .ua'),
      goi: document.querySelectorAll('#page .rail-card').length,
    }));
    ok('trang Key: tab đầu là Tổng quan, có thẻ thông tin key và khối Hạn mức đã dùng',
       /Tổng quan/.test(tk.tab) && tk.the && tk.ip && tk.khoiDung, JSON.stringify(tk));
    await p3.screenshot({ path: `${OUT}/09c-trang-key.png`, fullPage: true });
    /* Đổi mốc nhanh tay ở khối Hạn mức đã dùng: mốc trước về sau thì bản trước
     * vẽ đè số của mốc đang chọn. */
    const dsMoc = await p3.evaluate(async id => ((await get(dungQuery(id))).ranges || []).map(r => r.key), kTong);
    if (dsMoc.length < 2) {
      console.log('    bỏ qua chốt lượt cũ của khối Hạn mức đã dùng: máy chủ trả dưới hai mốc');
    } else {
      const dungCu = await napCu(p3, {
        giu: u => u.pathname.endsWith('/me/usage') && u.searchParams.get('range') === dsMoc[0],
        dau: m => dungDat('range', m[0]), sau: m => dungDat('range', m[1]), thamSo: dsMoc,
        cho: u => u.pathname.endsWith('/me/usage') && u.searchParams.get('range') === dsMoc[1],
        khung: '#key-usage', doc: () => dungKhoang });
      ok('trang Key: đổi mốc nhanh tay thì mốc cũ không vẽ đè khối Hạn mức đã dùng',
         dungCu.conMoc, JSON.stringify({ ...dungCu, moc: dsMoc.slice(0, 2) }));
      // Trả mốc về mặc định cho các cảnh sau.
      await p3.evaluate(() => { dungKhoang = ''; });
    }
  }

  /* Trang Key của người dùng nói đúng hai mốc: thẻ gói ghi HẠN DÙNG của gói,
   * thẻ thông tin key ghi "Hạn key". Bản trước gọi hạn key là "Hạn dùng", nên
   * key mua qua cổng ghi "không hết hạn" ngay trên một gói 3 ngày. */
  ok('trang Key của người dùng: có key đã gắn gói có hạn để soi', !!keyHạn);
  if (keyHạn) {
    await p3.evaluate(id => { keyTab = 'tongquan'; go('key', id); }, keyHạn);
    await p3.waitForFunction(() => !!document.querySelector('#key-usage'), null, {timeout: 15000});
    await p3.waitForTimeout(800);
    const hd = await p3.evaluate(() => ({
      hạn: [...document.querySelectorAll('#page .goi-han')].map(x => x.textContent),
      dt: [...document.querySelectorAll('#page .kinfo dt')].map(x => x.textContent.trim()),
    }));
    ok('trang Key của người dùng: thẻ gói ghi hạn dùng, thẻ key ghi Hạn key',
       hd.hạn.some(x => /Hạn dùng đến/.test(x)) && hd.dt.includes('Hạn key') && !hd.dt.includes('Hạn dùng'),
       JSON.stringify(hd));
  }

  /* Chủ key đăng nhập dán đúng key của mình thì được mời mở trang quản lý. */
  if (KEY_THU) {
    await p3.evaluate(() => go('check'));
    await p3.waitForTimeout(1000);
    await p3.fill('#check-key', KEY_THU);
    await p3.evaluate(() => doCheck());
    await p3.waitForFunction(() => !!document.querySelector('#check-out .keycard, #check-out .note.bad'), null, {timeout: 15000});
    const moi = await p3.evaluate(() => /Đây là key của bạn/.test((document.querySelector('#check-out') || {}).innerText || ''));
    ok('đã đăng nhập: kiểm đúng key của mình thì được mời mở trang quản lý key', moi);
  }

  /* Trang Tài khoản gắn Telegram bằng CÙNG khối nút với Đăng nhập và Đăng ký. */
  await p3.evaluate(() => go('account'));
  await p3.waitForTimeout(1800);
  const tgTk = await p3.evaluate(tg => ({
    nut: [...document.querySelectorAll('#page .tg-khoi button')].map(x => x.textContent.trim()),
    daGan: /Đã gắn với Telegram/.test((document.getElementById('page') || {}).textContent || ''),
    coTen: !!tg && ((document.getElementById('page') || {}).textContent || '').includes('@' + tg),
    widget: !!document.querySelector('script[src*="telegram-widget"]'),
  }), process.env.MKP_UI_TG || '');
  /* Đã gắn thì phải nói gắn với AI: @username, không chỉ "Đã gắn với Telegram". */
  ok('Tài khoản: gắn Telegram bằng cùng một nút; đã gắn thì hiện @username, không còn widget',
     !tgTk.widget && (tgTk.daGan ? tgTk.coTen : (tgTk.nut.length === 1 && tgTk.nut[0] === 'Gắn Telegram')), JSON.stringify(tgTk));
  const tkRong = await bangPhien(p3, '#page .tbl');
  ok('Tài khoản: bảng Phiên đăng nhập nằm trọn trong khung, tên thiết bị đọc được', phienGon(tkRong), JSON.stringify(tkRong));
  await p3.setViewportSize({ width: 430, height: 900 });
  await p3.waitForTimeout(800);
  const tkHep = await bangPhien(p3, '#page .tbl');
  ok('Tài khoản ở 430px: bảng Phiên đăng nhập nằm trọn trong khung', phienGon(tkHep), JSON.stringify(tkHep));
  await p3.setViewportSize({ width: 1400, height: 1000 });
  await p3.waitForTimeout(500);

  // Sáu view ở màn hẹp.
  await p3.setViewportSize({ width: 430, height: 900 });
  for (const v of ['home', 'check', 'shop', 'wallet', 'ref', 'account']) {
    await p3.evaluate(x => go(x), v);
    await p3.waitForTimeout(1500);
    const tran = await p3.evaluate(() =>
      Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth));
    ok('430px: view ' + v + ' không tràn ngang', tran <= 2, '(tràn ' + tran + 'px)');
    /* Hàng tab ở màn hẹp: không cuộn dọc, tab đang chọn tự kéo vào màn hình,
     * và vẫn có nút Thoát (bản trước giấu cả khối người dùng dưới 900px). */
    const nh = await doNav(p3);
    ok('430px: view ' + v + ' có nút Thoát, hàng tab không cuộn dọc, tab đang chọn nằm trong màn hình',
       nh.coThoat && nh.cuonDoc === 0 && nh.tabDangChonThayDuoc, JSON.stringify(nh));
  }
  await p3.setViewportSize({ width: 1400, height: 1000 });
  await p3.evaluate(() => go('home'));
  await p3.waitForTimeout(1800);
  await p3.screenshot({ path: `${OUT}/09-nguoi-dung-home.png`, fullPage: true });
}

// ===== CỔNG KHOÁ TỰ TÌM =====
//
// Bốn hàng này đóng đinh đúng bốn lời hứa: không bắt dán, bảng chạy thật, khoá
// sai thì nói rõ và tự tìm lại, và tìm được thì NHỚ. Chạy trên một trang riêng
// vì nó xoá sạch kho lưu trữ, và trang quản trị chính vẫn đang dùng kho ấy.
//
// KHÔNG DÙNG networkidle Ở ĐÂY. Khi chưa có khoá, trang gọi /health theo nhịp
// thử lại, nên mạng không bao giờ rỗi và page.goto hết giờ sau 30 giây. Đo
// được ngay lần chạy đầu của bốn hàng này.
{
  const pg = await b.newPage();
  await pg.goto(ADMIN);
  await pg.evaluate(() => { localStorage.clear(); sessionStorage.clear(); });
  await pg.goto(ADMIN, { waitUntil: 'domcontentloaded' });
  await pg.waitForTimeout(1200);
  ok('không có khoá thì trang tự tìm, không bắt dán',
     await pg.evaluate(() => !!document.querySelector('#gate-tim')
       && !document.querySelector('#gate-key')));
  const lau1 = await pg.evaluate(() => (document.querySelector('#gate-lau') || {}).textContent || '');
  await pg.waitForTimeout(1700);
  const lau2 = await pg.evaluate(() => (document.querySelector('#gate-lau') || {}).textContent || '');
  ok('bảng tìm khoá chạy thật, số giây tăng', lau1 !== lau2, JSON.stringify([lau1, lau2]));

  // MÁY CHỦ DEV KHÔNG TỪ CHỐI KHOÁ NÀO: đo được maKhoaSai 200 cho một khoá bịa,
  // nên không thể chờ nó từ chối. Chặn đúng tuyến API và trả đúng hai câu CPA 8.1.2
  // trả: 401 cho khoá sai, 403 khi địa chỉ đang bị khoá. Đo hành vi của trang, là thứ
  // phép kiểm này nói về. Chỉ chặn tuyến API, không chặn đường tải trang.
  const tuyenAPI = '**/v0/management/plugins/manager-key-pro/**';
  const traLoi = (status, error) => r => r.fulfill({status, contentType: 'application/json', body: JSON.stringify({error})});
  let soLanGui = 0;
  await pg.route(tuyenAPI, r => { soLanGui++; return traLoi(401, 'invalid management key')(r); });
  await pg.evaluate(() => localStorage.setItem('mkp.key', JSON.stringify('khong-phai-khoa-that')));
  await pg.goto(ADMIN, { waitUntil: 'domcontentloaded' });
  await pg.waitForTimeout(3000);
  const canhKhoaSai = await pg.evaluate(() => ({
    loi: (document.querySelector('#gate-loi') || {}).textContent || '',
    coBang: !!document.querySelector('#gate-tim'),
    conNhoKhoaHong: localStorage.getItem('mkp.key'),
  }));
  ok('khoá sai thì nói rõ máy chủ từ chối, tìm tiếp, và chỉ gửi khoá ấy một lần',
     canhKhoaSai.coBang && /từ chối/.test(canhKhoaSai.loi) && !canhKhoaSai.conNhoKhoaHong && soLanGui === 1,
     JSON.stringify({ ...canhKhoaSai, soLanGui }));
  await pg.unroute(tuyenAPI);

  soLanGui = 0;
  await pg.route(tuyenAPI, r => { soLanGui++; return traLoi(403, 'IP banned due to too many failed attempts. Try again in 29m40s')(r); });
  await pg.evaluate(() => localStorage.setItem('mkp.key', JSON.stringify('khoa-dung')));
  await pg.goto(ADMIN, { waitUntil: 'domcontentloaded' });
  await pg.waitForTimeout(2500);
  const canhBiKhoa = await pg.evaluate(() => ({
    chu: (document.querySelector('#gate-chan') || {}).innerText || '',
    conNho: localStorage.getItem('mkp.key'),
  }));
  ok('địa chỉ bị CPA khoá thì trang dừng, giữ khoá, nói còn bao lâu',
     /Mở lại sau 29 phút \d+ giây/.test(canhBiKhoa.chu) && /khoa-dung/.test(canhBiKhoa.conNho || '') && soLanGui === 1,
     JSON.stringify({ ...canhBiKhoa, soLanGui }));
  await pg.unroute(tuyenAPI);

  await pg.evaluate(() => { localStorage.clear(); sessionStorage.setItem('mkp_key', 'mkpdev'); });
  await pg.goto(ADMIN, { waitUntil: 'domcontentloaded' });
  await pg.waitForTimeout(3000);
  const daNho = await pg.evaluate(() => localStorage.getItem('mkp.key'));
  ok('tìm được khoá thì nhớ lại để lần sau vào thẳng',
     !!daNho && daNho.indexOf('mkpdev') >= 0, String(daNho));
  await pg.close();
}

/* TRANG KEY: TAB HẠN MỨC VÀ TAB TỔNG QUAN (người vận hành báo 2026-12-20).
 *
 * Bấm như người vận hành: Nạp thêm phải nâng trần, ô trống thì giữ hộp mở; mở
 * thẳng trang key vẫn phải có danh mục gói; tắt một dòng thì dòng còn trên trang
 * để bật lại. Tab Tổng quan: dải "Đang chạy" là của chính key, trục biểu đồ chia
 * đều, tiêu đề "Request gần nhất" đếm đúng số dòng đang bày. */
{
  const keyHm = await page.evaluate(async () => {
    const ds = (await apiGet('/keys?limit=100')).keys || [];
    for (const k of ds) {
      const st = await apiGet('/keys/state?id=' + encodeURIComponent(k.id));
      if ((st.plans || []).some(p => (p.lines || []).some(l => !l.unlimited && l.status === 'active')) && (st.logs || []).length) return k.id;
    }
    return '';
  });
  if (!keyHm) {
    console.log('    bỏ qua trang key: không key nào có dòng hạn mức có trần và có request');
  } else {
    /* Cuộn nút vào màn hình và chờ một nhịp RỒI mới bấm. Menu đóng khi trang
     * cuộn, và sự kiện cuộn tới ở khung hình kế: Playwright cuộn rồi bấm ngay
     * thì menu vừa mở đã bị đóng (đo 2026-12-21: không có menu, một sự kiện
     * cuộn). Người dùng thật luôn cuộn xong mới bấm được. */
    const bamMenuDong = async nut => { await nut.scrollIntoViewIfNeeded(); await page.waitForTimeout(300); await nut.click(); await page.waitForTimeout(300); };
    const moKey = async tab => { await page.evaluate(([id, t]) => { keyTab = t; navigate('key', id); }, [keyHm, tab]); await page.waitForTimeout(2600); };
    // Mở THẲNG, không qua danh sách Key: xoá danh mục các bước trước đã nạp.
    await page.evaluate(() => { _pkgCache = []; });
    await moKey('hanmuc');
    // Máy đang nặng thì trang vẽ chậm hơn nhịp chờ của moKey: đếm lúc chưa vẽ là đỏ oan.
    await page.waitForSelector('#ap-pkg', { state: 'attached', timeout: 20000 }).catch(() => {});
    const soGoi = await page.locator('#ap-pkg option').count();
    const soDanhMuc = await page.evaluate(async () => ((await apiGet('/packages')).packages || []).filter(p => !Number(p.retired_at || 0)).length);
    ok('mở thẳng trang key vẫn có danh mục gói để gắn', soGoi === soDanhMuc + 1, soGoi + ' lựa chọn / ' + soDanhMuc + ' gói');

    const dong = await page.evaluate(() => { for (const p of _keyState.plans) for (const l of p.lines) if (!l.unlimited && l.status === 'active') return l; return null; });
    const tranCua = async id => page.evaluate(async ([k, lid]) => { const st = await apiGet('/keys/state?id=' + encodeURIComponent(k)); for (const p of st.plans) for (const l of p.lines) if (l.id === lid) return l; return null; }, [keyHm, id]);
    const guiNap = [];
    const batNap = r => { if (r.method() === 'POST' && /keys\/packages\/update/.test(r.url())) guiNap.push(r.postData()); };
    page.on('request', batNap);
    await page.locator(`button[onclick^='replenishLine("${dong.id}"']`).click();
    await page.waitForTimeout(400);
    await page.locator('.overlay button', { hasText: /^Nạp$/ }).click();
    await page.waitForTimeout(600);
    const conHop = await page.locator('#rl-amt').count();
    ok('Nạp thêm để trống thì giữ hộp mở, không gửi gì', conHop === 1 && guiNap.length === 0, JSON.stringify({ conHop, guiNap }));
    await page.fill('#rl-amt', '5');
    await page.locator('.overlay button', { hasText: /^Nạp$/ }).click();
    await page.waitForTimeout(2400);
    page.off('request', batNap);
    const sauNap = await tranCua(dong.id);
    const buocNap = dong.unit === 'credit' ? 5e6 : 5;
    ok('Nạp thêm 5 nâng trần đúng 5', sauNap && sauNap.total_amount - dong.total_amount === buocNap,
       JSON.stringify({ truoc: dong.total_amount, sau: sauNap && sauNap.total_amount, gui: guiNap }));

    await moKey('hanmuc');
    await bamMenuDong(page.locator(`button[onclick^='lineMenu(this,"${dong.id}"']`));
    await page.locator('.menu button', { hasText: 'Tắt dòng này' }).click();
    await page.waitForTimeout(2600);
    const nutBat = page.locator(`button[onclick^='lineMenu(this,"${dong.id}","disabled"']`);
    const conDong = await nutBat.count();
    ok('tắt dòng xong dòng vẫn còn trên trang để bật lại', conDong === 1, String(conDong));
    if (conDong) {
      await bamMenuDong(nutBat);
      await page.locator('.menu button', { hasText: 'Bật lại dòng' }).click();
      await page.waitForTimeout(2600);
    }
    const sauBat = await tranCua(dong.id);
    ok('bật lại dòng đưa nó về đang dùng', sauBat && sauBat.status === 'active', JSON.stringify(sauBat && sauBat.status));

    await moKey('tongquan');
    await page.waitForTimeout(1500);
    const tq = await page.evaluate(async id => {
      const a = await apiGet('/usage/analytics?range=1h&group=model&metric=request&key_id=' + encodeURIComponent(id));
      const st = await apiGet('/keys/state?id=' + encodeURIComponent(id));
      const so = t => { t = t.trim(); const m = { k: 1e3, M: 1e6, B: 1e9 }[t.slice(-1)] || 1; return parseFloat((m > 1 ? t.slice(0, -1) : t).replace(/\./g, '').replace(',', '.')) * m; };
      const nhan = [...document.querySelectorAll('#ua-host svg.chart-canvas text')].map(e => so(e.textContent));
      const host = document.getElementById('key-rows');
      const head = host && host.previousElementSibling ? host.previousElementSibling.innerText : '';
      return {
        lastKey: Math.max(0, ...(st.logs || []).map(l => Number(l.started_at || 0))),
        lastLive: Number((a.live || {}).last_request || 0),
        nhan,
        dauDem: (head.match(/(\d+)\s*dòng/) || [])[1],
        hangBay: host ? host.querySelectorAll('tbody tr').length : -1,
      };
    }, keyHm);
    ok('dải Đang chạy của trang key là của chính key', tq.lastLive === tq.lastKey, JSON.stringify({ lastLive: tq.lastLive, lastKey: tq.lastKey }));
    const buocTruc = tq.nhan.slice(1).map((v, i) => tq.nhan[i] - v);
    ok('trục dọc biểu đồ chia đều, kết thúc ở 0',
       tq.nhan.length >= 2 && tq.nhan[tq.nhan.length - 1] === 0 && buocTruc.every(d => d > 0 && d === buocTruc[0]),
       JSON.stringify(tq.nhan));
    ok('tiêu đề Request gần nhất đếm đúng số dòng đang bày', Number(tq.dauDem) === tq.hangBay, JSON.stringify({ dauDem: tq.dauDem, hangBay: tq.hangBay }));
    await page.screenshot({ path: `${OUT}/12-key-tong-quan.png`, fullPage: true });
  }
}

// Cổng người dùng chưa đăng nhập trả 401 cho lời gọi phiên: đó là hành vi
// ĐÚNG, không phải lỗi, nên bỏ nó ra khỏi phép đếm.
const con2Thuc = conLoi2.filter(t => !/401|Unauthorized/i.test(t));
console.log('\nlỗi console quản trị:', conLoi.length, conLoi.slice(0, 5));
console.log('lỗi console cổng người dùng (bỏ 401 chưa đăng nhập):', con2Thuc.length, con2Thuc.slice(0, 5));
const racQT = await chuRac(page);
ok('trang quản trị không in chữ rác của JavaScript', racQT.length === 0, JSON.stringify(racQT.slice(0, 4)));
ok('không có lỗi console', conLoi.length === 0 && con2Thuc.length === 0);

await b.close();
console.log(loi.length ? `\nĐỎ: ${loi.length} phép kiểm sai: ${loi.join('; ')}` : '\nXANH: mọi phép kiểm giao diện đều đạt');
process.exit(loi.length ? 1 : 0);
