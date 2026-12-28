// Cổng hành vi: trang Combo gửi đúng điều đang hiện; mọi thao tác chạy từ chính onclick trang vẽ ra.
'use strict';
const { dungTrang, cpa, traLoi, nghi, soiHTML, DAU } = require('./trang_gia.js');

const loi = [];
const la = (dieu, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) loi.push(`${dieu}: ${JSON.stringify(got)}, muốn ${JSON.stringify(want)}`); };
const goMa = s => s.replace(/&(amp|lt|gt|quot|#34|#39);/g, (_, k) => ({ amp: '&', lt: '<', gt: '>', quot: '"', '#34': '"', '#39': "'" }[k]));

/* Số giả có hạt giống cố định: một lượt đỏ chạy lại vẫn đỏ đúng chỗ ấy. */
let hat = 20261228;
const ngau = n => { hat = Math.imul(hat ^ (hat >>> 15), 1 | hat); hat ^= hat + Math.imul(hat ^ (hat >>> 7), 61 | hat); return ((hat ^ (hat >>> 14)) >>> 0) % n; };

const TEN = ['m-a', 'm-b', 'm-c', 'm-d', 'M-Hoa', 'm "nháy" \'đơn\'', 'm<b>&x', 'm\\"+x+"', 'm' + DAU];
const MOT = { id: 'combo_mot', alias: 'mot', enabled: true, models: ['m-a'], missing: [] };
const HAI = { id: 'combo_hai', alias: 'hai' + DAU, enabled: false, models: ['m-b', 'm-c(high)', 'mat' + DAU], missing: ['mat' + DAU] };
const TRA = {
  '/combos': { combos: [MOT, HAI] },
  '/cpa/models': { models: TEN.map(Model => ({ Model, OwnedBy: 'x', Kind: '' })).concat([{ Model: 'mot', Kind: 'combo' }, { Model: 'chi-plugin', Kind: 'plugin' }]) },
  '/combos/usage': { alias: 'hai' + DAU, keys: 2, packages: 0, key_packages: 1 },
  '/pricing/effective': { rows: [], hold_default: 1 },
};
const gui = [];
const hong = new Set(); // lệnh ghi đang trả 503
const cham = [];        // thời gian chờ của các lượt đọc danh sách model kế tiếp
const fetch = async (url, o = {}) => {
  const duong = url.replace(/^.*manager-key-pro/, '').replace(/\?.*/, '');
  if (o.method && o.method !== 'GET') {
    gui.push([duong, o.body && JSON.parse(o.body)]);
    return hong.has(duong) ? traLoi(503, '{"error":"máy chủ bận"}') : traLoi(200, cpa(TRA['/combos']));
  }
  if (duong === '/cpa/models' && cham.length) await nghi(cham.shift());
  return traLoi(200, cpa(TRA[duong] || {}));
};

(async () => {
  const t = dungTrang({ fetch, khoPhien: { mkp_key: 'k' } });
  await nghi(60);
  const lam = async ma => {
    const tuGui = gui.length, tuGhi = t.ghi.length;
    await t.chay(`(async () => { ${ma} })()`);
    await nghi(8);
    return { gui: gui.slice(tuGui), ve: t.ghi.slice(tuGhi).join('\n') };
  };
  /* bam chạy mã của một thuộc tính on...="" đọc từ HTML, với this là ô vừa bấm. */
  const bam = (ma, o = {}) => { t.chay('window').__o = o; return lam(`await (function(){ return ${goMa(ma)} }).call(window.__o)`); };
  const dat = o => { for (const [id, v] of Object.entries(o)) t.tim(id).value = v; };
  const bang = () => t.tim('cb-dich').innerHTML, them = () => t.tim('cb-them').innerHTML;
  const hienRa = () => [...bang().matchAll(/<span class="mono cb-m[^>]*><i>([^<]*)<\/i>/g)].map(m => goMa(m[1]));
  const nut = (h, ham, su = 'onclick') => [...h.matchAll(new RegExp(su + '="([^"]*)"', 'g'))].map(m => m[1]).filter(m => m.startsWith(ham + '('));
  const phim = (i, key) => { t.chay('window').event = { key, preventDefault() {} }; return lam(goMa(nut(bang(), 'phimCombo', 'onkeydown')[i])); };
  const luu = async (o = {}) => { dat({ 'cb-ten': 'ten-thu', ...o }); return (await lam('await luuCombo()')).gui; };

  await lam(`await navigate('combos')`);
  const trang = t.ghi.join('');
  la('trang mở được', /id="combo-trang"/.test(trang), true);
  la('mỗi combo một dòng', trang.split('class="cb-hang"').length - 1, 2);
  la('chỉ gạch đỏ model CPA không còn', [...trang.matchAll(/<span class="cb-m( mat)?"[^>]*><i>([^<]*)<\/i>/g)].map(m => [goMa(m[2]), !!m[1]]), [['m-a', false], ['m-b', false], ['m-c(high)', false], ['mat' + DAU, true]]);

  /* ===== Gửi đi đúng thứ tự đang hiện, sau MỌI chuỗi thêm, bỏ, đổi chỗ ===== */
  let daSoi = 0;
  for (let luot = 0; luot < 40; luot++) {
    await lam(`await moCombo('')`);
    const mau = [];
    for (let b = 0; b < 14; b++) {
      const n = mau.length, viec = n ? ngau(5) : 0, i = n ? ngau(n) : 0;
      if (viec <= 1) {
        const co = nut(them(), 'themCombo');
        if (!co.length) continue;
        const ma = co[ngau(co.length)];
        await bam(ma);
        mau.push(JSON.parse(goMa(ma).replace(/^themCombo\((.*)\)$/, '$1')));
      } else if (viec === 2) {
        const len = ngau(2), den = len ? i - 1 : i + 1;
        await phim(i, len ? 'ArrowUp' : 'ArrowDown');
        if (den >= 0 && den < n) [mau[i], mau[den]] = [mau[den], mau[i]];
      } else if (viec === 3) {
        const den = ngau(n);
        await lam(`doiChoCombo(${i}, ${den})`);
        mau.splice(den, 0, mau.splice(i, 1)[0]);
      } else {
        await bam(nut(bang(), 'boCombo')[i]); mau.splice(i, 1);
      }
    }
    if (!mau.length) continue;
    la('bảng trong hộp hiện đúng thứ tự', hienRa(), mau);
    const g = await luu();
    la('lệnh lưu', g, [['/combos', { alias: 'ten-thu', enabled: true, models: mau }]]);
    daSoi++;
  }
  la('số chuỗi thao tác đã soi đủ nhiều để không xanh rỗng', daSoi > 30, true);

  for (const [ten, ma, o] of [['không tên', `themCombo('m-a')`, { 'cb-ten': ' ' }], ['không model', '', {}]]) {
    await lam(`await moCombo(''); ${ma}`);
    la(`combo ${ten}: số lệnh`, (await luu(o)).length, 0);
  }

  /* ===== Mỗi lần mở là một nháp mới ===== */
  const docHop = () => ({ ten: t.tim('cb-ten').value, dich: hienRa(), tim: t.tim('cb-tim').value });
  const MOI = { ten: '', dich: [], tim: '' }, SUA = { ten: HAI.alias, dich: HAI.models, tim: '' };
  for (const [truoc, mo, muon] of [['combo_hai', '', MOI], ['', 'combo_hai', SUA], ['combo_hai', 'combo_hai', SUA], ['', '', MOI]]) {
    await lam(`await moCombo('${truoc}'); themCombo('m-d'); themCombo('tu-go'); timCombo('m-a')`);
    await lam(`await moCombo('${mo}')`);
    la(`nháp của "${truoc}" không lọt sang hộp "${mo}"`, docHop(), muon);
    la(`hộp "${mo}" hiện đủ danh sách, không còn chữ lọc cũ`, nut(them(), 'themCombo').length > 3, true);
  }
  await lam(`await moCombo('combo_hai')`);
  la('mở ra lưu lại thì không đổi gì', await luu({ 'cb-ten': HAI.alias }), [['/combos', { id: 'combo_hai', alias: HAI.alias, enabled: false, models: HAI.models }]]);
  cham.push(40, 5);
  const hai = await lam(`await Promise.all([moCombo('combo_mot'), moCombo('combo_hai')])`);
  la('bấm Sửa hai combo liền tay: chỉ mở hộp bấm sau', [hai.ve.split('id="cb-ten"').length - 1, t.tim('cb-ten').value], [1, HAI.alias]);

  /* ===== Danh sách để thêm ===== */
  await lam(`await moCombo('combo_hai')`);
  const moi = () => nut(them(), 'themCombo').map(m => JSON.parse(goMa(m).slice(10, -1)));
  la('mời mọi model chưa có, không mời combo hay model chỉ plugin có', moi().sort(), TEN.filter(x => x !== 'm-b').sort());
  const enter = async v => { await lam(`timCombo(${JSON.stringify(v)}); themDauCombo()`); return hienRa().slice(HAI.models.length); };
  la('Enter: đúng tên thì lấy tên của danh sách', await enter(' M-HOA '), ['M-Hoa']);
  la('Enter: tên đã có thì không thêm trùng', await enter('m-hoa'), ['M-Hoa']);
  la('Enter: gõ dở thì lấy dòng đầu đang hiện', await enter('-d'), ['M-Hoa', 'm-d']);
  la('Enter: tên lạ giữ nguyên', await enter('la "tu go" <x>'), ['M-Hoa', 'm-d', 'la "tu go" <x>']);
  la('Enter: ô trống thì không làm gì', await enter('  '), ['M-Hoa', 'm-d', 'la "tu go" <x>']);

  /* ===== Nơi khác nhắc tới combo: không nói miễn phí, không mời đặt giá ===== */
  for (const Kind of ['', 'combo', 'plugin']) for (const origin of ['unpriced', 'combo', 'admin']) {
    const combo = Kind === 'combo' || origin === 'combo', ca = `loại "${Kind}", giá "${origin}": `;
    const h = t.chay(`_cpaModels = [{Model: 'm-a', Kind: '${Kind}'}]; _priceRows = [{model: 'm-a', origin: '${origin}'}]; modelRow('m-a', false)`);
    la(ca + 'dòng chọn model', [/>Combo</.test(h), /miễn phí/i.test(h)], [combo, !combo && origin === 'unpriced']);
    if (Kind) continue;
    for (const admin_set of [false, true]) {
      const g = t.chay(`pricingEffTab([{model: 'm-a', origin: '${origin}', admin_set: ${admin_set}}], {rows: []}, [], [], null, [])`).split('<tbody>')[1].split('</tbody>')[0];
      la(ca + 'hàng bảng giá', [/tính theo model đã phục vụ/.test(g), /editPrice\(/.test(g), /delPrice\(/.test(g)], [combo, !combo, admin_set]);
    }
  }

  /* ===== Bật tắt, xoá ===== */
  const batTat = [...(await lam(`await navigate('combos')`)).ve.matchAll(/onchange="(batCombo[^"]*)"/g)].map(m => m[1]);
  const o = { checked: true };
  la('bật combo', (await bam(batTat[1], o)).gui, [['/combos/enabled', { id: 'combo_hai', enabled: true }]]);
  hong.add('/combos/enabled');
  await bam(batTat[1], o);
  la('bật hỏng thì công tắc về chỗ cũ', o.checked, false);
  hong.clear();
  const hoi = await lam(`await xoaCombo('combo_hai')`);
  la('xoá combo: hỏi trước, nêu chỗ đang dùng', [hoi.gui, /2 key, 1 gói đã gắn vào key/.test(hoi.ve)], [[], true]);
  la('xoá combo: gửi sau khi xác nhận', (await lam(`callFn('${/callFn\('(cb\d+)'\)/.exec(hoi.ve)[1]}')`)).gui, [['/combos/delete', { id: 'combo_hai' }]]);

  /* ===== Tên lạ không thoát ra HTML hay onclick ở bất cứ chỗ nào đã vẽ ===== */
  la('chuỗi dữ liệu thoát ra ngoài', [...new Set(t.ghi.flatMap(soiHTML))].slice(0, 5), []);

  if (loi.length) { console.error('trang Combo sai:\n  ' + [...new Set(loi)].slice(0, 30).join('\n  ')); process.exit(1); }
  console.log('   gửi đúng thứ tự đang hiện sau 40 chuỗi thao tác ngẫu nhiên; mỗi lần mở là nháp mới; model CPA không còn thì gạch đỏ; combo không bị gọi là miễn phí ở nơi khác; tên lạ không thoát ra HTML');
  process.exit(0);
})().catch(e => { console.error('trang Combo sai: ' + (e.stack || e.message) + (loi.length ? '\n  ' + loi.join('\n  ') : '')); process.exit(1); });
