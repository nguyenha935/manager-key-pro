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

/* HAI PHÉP KIỂM VỀ ĐỆM PHẢI TÌM ĐÚNG MỘT LƯỢT CÓ ĐỆM.
 *
 * Bản trước lấy dòng log ĐẦU TIÊN rồi đòi dòng ấy phải có đệm, nên chúng xanh
 * hay đỏ tuỳ dòng đầu của lần chạy đó, không tuỳ mã. Chúng đã đỏ đúng như vậy
 * ngay lần chạy sau khi có dữ liệu mới, trong khi màn hình không đổi gì. Một
 * phép kiểm nói dối theo cả hai chiều thì nó không canh được gì. */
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
  // Mũi tên xuống là token vào, mũi tên lên là token ra, dấu gạch chéo ở giữa.
  ok('hàng dưới có mũi tên vào ra và dấu gạch chéo',
     duoi.includes('↓') && duoi.includes('↑') && duoi.includes('/'),
     JSON.stringify(duoi));
  ok('hàng dưới ngắn, không bị đẩy dài ra', duoi.length <= 34,
     JSON.stringify(duoi) + ' dài ' + duoi.length);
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
      return { co: o.innerText.split('\n')[1] || o.innerText, title: (o.querySelector('.tok-br')||{}).title || '' };
    }
  }
  return { khong: 'không lượt nào trong trang này có đệm đọc lại' };
});
if (oDem.khong) {
  console.log('    trong trang này không có lượt nào có đệm:', oDem.khong);
} else {
  console.log('    lượt có đệm:', JSON.stringify(oDem.co), '· title:', JSON.stringify(oDem.title));
  ok('phần đệm của một lượt thật nằm trong ngoặc với mũi tên vòng',
     /\(.*↻.*\)/.test(oDem.co), JSON.stringify(oDem.co));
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
  return {
    khongDem:  g({uncached_input: 45262, output_tokens: 44}),
    coDocLai:  g({uncached_input: 45262, output_tokens: 44, cache_read: 65536}),
    coCaHai:   g({uncached_input: 45262, output_tokens: 44, cache_read: 12000, cache_write: 65536}),
    coSuyLuan: g({uncached_input: 100, output_tokens: 40, reasoning_tokens: 2}),
  };
});
const chuTran = html => html.replace(/<[^>]+>/g, '');
console.log('    vẽ thử:', JSON.stringify(Object.fromEntries(
  Object.entries(veThu).map(([k, v]) => [k, chuTran(v)]))));

ok('không có đệm thì không có ngoặc nào',
   !/[()]/.test(chuTran(veThu.khongDem)), chuTran(veThu.khongDem));
ok('có đệm đọc lại thì hiện mũi tên vòng trong ngoặc',
   /\(↻65\.536\)/.test(chuTran(veThu.coDocLai)), chuTran(veThu.coDocLai));
ok('có cả đệm ghi thì tách riêng bằng dấu cộng',
   /\(↻12\.000 \+65\.536\)/.test(chuTran(veThu.coCaHai)), chuTran(veThu.coCaHai));
ok('token suy luận cộng vào chiều ra',
   /↑42\b/.test(chuTran(veThu.coSuyLuan)), chuTran(veThu.coSuyLuan));
ok('mọi hình dạng đều có chữ giải thích trong title',
   Object.values(veThu).every(v => /title="Vào [^"]*Ra /.test(v)),
   JSON.stringify(veThu.coCaHai));
/* Và không hình dạng nào được dài tới mức bị .two small cắt mất chữ: lớp ấy có
 * max-width 200px với text-overflow ellipsis, tức đúng cái Cậu đã thấy bị cắt. */
ok('không hình dạng nào dài quá trần bị cắt',
   Object.values(veThu).every(v => chuTran(v).length <= 34),
   JSON.stringify(Object.values(veThu).map(v => chuTran(v).length)));

// Cột Vào gộp cả phần đệm nên nó phải nói ra điều đó, và lại phải tìm đúng
// một lượt có đệm mới hỏi được.
const oVao = await page.evaluate(() => {
  const ths = [...document.querySelectorAll('table th')];
  const i = ths.findIndex(t => /^vào$/i.test(t.innerText.trim()));
  if (i < 0) return null;
  const tr = [...document.querySelectorAll('table tbody tr')].find(r => /đệm/.test(r.children[i]?.innerText || ''));
  return tr ? { co: tr.children[i].innerText } : { khong: 'không lượt nào trong trang này gộp đệm vào cột Vào' };
});
if (oVao.khong) {
  console.log('    bỏ qua chốt cột Vào:', oVao.khong);
} else {
  console.log('    cột Vào:', JSON.stringify(oVao.co));
  ok('cột Vào nói rõ phần đệm', /đệm/.test(oVao.co));
}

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
  /* BỐN TRẠNG THÁI, và phép kiểm phải nhận cả bốn.
   *
   * Bản trước đòi phải thấy chữ "Chưa dò lần nào", nên nó đỏ ngay khi đường dò
   * bắt đầu chạy được và mọi credential đều đã có bản chụp. Một phép kiểm đỏ vì
   * hệ đã chạy đúng thì nó canh sai thứ. Câu hỏi đúng là: mọi ô có nói được nó
   * đang ở trạng thái nào hay không. */
  const biếtNói = v => /%/.test(v) || /Chưa dò lần nào/.test(v)
    || /không có đường dò/.test(v) || /đòi OAuth/.test(v) || /không khai/.test(v);
  const ôMùMờ = cred.o.filter(v => !biếtNói(v));
  ok('mọi ô hạn mức nói được nó đang ở trạng thái nào',
     ôMùMờ.length === 0, JSON.stringify(ôMùMờ.slice(0, 3)));
  ok('có nút Dò hạn mức cho credential dò được', cred.coNutDo);

  /* API-KEY KHÔNG ĐƯỢC MỜI BẤM MỘT ĐƯỜNG ĐÒI OAUTH.
   *
   * Cả 17 credential mang tên nhà cung cấp "claude" trên máy này đều là
   * claude:apikey trỏ vào reseller. Bản trước hỏi khả năng dò theo TÊN NHÀ
   * CUNG CẤP nên hiện nút cho cả 17 hàng, mời bấm một đường
   * /api/oauth/usage không bao giờ ra số. Chốt này hỏi theo từng credential. */
  const oauth = await page.evaluate(() => {
    const dsKhoaOAuth = typeof _quotaProbersOAuth === 'undefined' ? null : _quotaProbersOAuth;
    if (!dsKhoaOAuth || !dsKhoaOAuth.length) return { boQua: 'không có đường dò nào đòi OAuth' };
    const apikeyVuong = (_cpaAuths || []).filter(a =>
      String(a.kind || '').toLowerCase() !== 'oauth' && quotaVuongOAuth(a));
    const oauthThat = (_cpaAuths || []).filter(a => String(a.kind || '').toLowerCase() === 'oauth');
    return {
      dsKhoaOAuth,
      soApikeyVuong: apikeyVuong.length,
      apikeyNaoDoDuoc: apikeyVuong.filter(a => quotaProbeable(a)).length,
      oauthMatDuongDo: oauthThat.filter(a =>
        dsKhoaOAuth.includes(String(a.provider || '').toLowerCase()) && !quotaProbeable(a)).length,
      chuTrenO: apikeyVuong.length ? credQuotaCell(apikeyVuong[0]).replace(/<[^>]+>/g, '') : '',
    };
  });
  if (oauth.boQua) {
    console.log('    bỏ qua chốt OAuth:', oauth.boQua);
  } else {
    console.log('    đường dò đòi OAuth:', JSON.stringify(oauth.dsKhoaOAuth),
                '· api-key vướng:', oauth.soApikeyVuong, '· ô ghi:', JSON.stringify(oauth.chuTrenO));
    ok('credential api-key không được coi là dò được bằng đường OAuth',
       oauth.apikeyNaoDoDuoc === 0, 'còn ' + oauth.apikeyNaoDoDuoc + ' hàng');
    ok('credential OAuth thật vẫn dò được',
       oauth.oauthMatDuongDo === 0, 'mất đường dò ở ' + oauth.oauthMatDuongDo + ' hàng');
    if (oauth.soApikeyVuong) {
      ok('ô hạn mức nói rõ vì sao api-key không dò được',
         /OAuth/i.test(oauth.chuTrenO), JSON.stringify(oauth.chuTrenO));
    }
  }
}

/* ---------------------------------------------- hai nút Lưu, hai phạm vi
 *
 * Đây là chốt cho lỗi nặng nhất của đợt này: hai nút Lưu trong tab Nhà cung
 * cấp của một key cùng gọi một hàm, nên bấm Lưu ở khối Danh sách cho phép gửi
 * {"bindings":[]} và XOÁ SẠCH ràng buộc credential của key. Đo được trên bản
 * sao dữ liệu thật: Cậu lưu ba lần, sổ thao tác ghi cả ba lần, bảng ràng buộc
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

/* ---------------------------------------------- một thanh, không bày chữ
 *
 * Ô hạn mức trong khối "Gán credential cố định cho key này" phải là ĐÚNG MỘT
 * thanh. Bản trước vẽ mọi bể bằng quotaCell, mỗi bể ba dòng kèm tên nguồn và
 * mốc đọc, nên một credential antigravity bốn bể thành mười hai dòng chữ trong
 * một hàng bảng.
 *
 * Và trước đó nó còn không vẽ nổi một thanh nào: renderKeyPage không nạp
 * /quota, nên _quotaRows rỗng và ô luôn rơi xuống nhánh chữ dự phòng. Chốt này
 * canh cả hai điều, vì một hàm vẽ đúng mà dữ liệu không tới thì vẫn là ô sai. */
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
  const s = document.querySelector('label.t .toggle span');
  if (s) s.click();
  await new Promise(r => setTimeout(r, 1600));
  // Ưu tiên credential NHIỀU bể nhất, vì đó là ca đã sinh ra đống chữ.
  const cre = (_cpaAuths || []).map(a => [a, quotaOf(a.id).length])
    .sort((x, y) => y[1] - x[1])[0];
  if (!cre || !cre[1]) return { boQua: 'không credential nào có bản chụp hạn mức', soBanChup };
  const o = [...document.querySelectorAll('#bd-picker input[type=checkbox]')]
    .find(i => i.value === cre[0].id || String(i.value).endsWith(cre[0].id));
  if (!o) return { boQua: 'không thấy ô tick cho ' + cre[0].id, soBanChup };
  o.click();
  const g = [...document.querySelectorAll('button')].find(e => /Gán các credential/i.test(e.innerText));
  if (g) g.click();
  await new Promise(r => setTimeout(r, 1800));
  const ths = [...document.querySelectorAll('#bd-table th')].map(x => x.innerText.trim());
  const i = ths.findIndex(x => /hạn mức còn lại/i.test(x));
  const tr = document.querySelector('#bd-table tbody tr');
  if (!tr || i < 0) return { boQua: 'không dựng được hàng gán', ths, soBanChup };
  const td = tr.children[i];
  return {
    soBanChup, soBe: cre[1],
    chu: td.innerText.trim(),
    soDong: td.innerText.split('\n').filter(Boolean).length,
    soThanh: td.querySelectorAll('.meter').length,
    title: (td.querySelector('[title]') || {}).title || '',
  };
});
if (thanhHanMuc.boQua) {
  console.log('    bỏ qua chốt thanh hạn mức:', thanhHanMuc.boQua,
              '· bản chụp tới trang key:', thanhHanMuc.soBanChup);
  ok('dữ liệu hạn mức tới được trang chi tiết key', (thanhHanMuc.soBanChup || 0) > 0,
     'renderKeyPage không nạp /quota nên ô luôn rơi xuống chữ dự phòng');
} else {
  console.log('    ô hạn mức:', JSON.stringify(thanhHanMuc.chu),
              '· bể:', thanhHanMuc.soBe, '· title:', JSON.stringify(thanhHanMuc.title));
  ok('dữ liệu hạn mức tới được trang chi tiết key', thanhHanMuc.soBanChup > 0);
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
