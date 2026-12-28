// Cổng hành vi: tab Combo gửi đúng điều đang hiện; mọi thao tác chạy từ chính onclick trang vẽ ra.
'use strict';
const { dungTrang, cpa, traLoi, nghi, soiHTML, DAU } = require('./trang_gia.js');

const loi = [];
const la = (dieu, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) loi.push(`${dieu}: ${JSON.stringify(got)}, muốn ${JSON.stringify(want)}`); };
const goMa = s => s.replace(/&(amp|lt|gt|quot|#34|#39);/g, (_, k) => ({ amp: '&', lt: '<', gt: '>', quot: '"', '#34': '"', '#39': "'" }[k]));

/* Số giả có hạt giống cố định: một lượt đỏ chạy lại vẫn đỏ đúng chỗ ấy. */
let hat = 20261228;
const ngau = n => { hat = Math.imul(hat ^ (hat >>> 15), 1 | hat); hat ^= hat + Math.imul(hat ^ (hat >>> 7), 61 | hat); return ((hat ^ (hat >>> 14)) >>> 0) % n; };

const dich = (model, o) => ({ kind: 'model', model, weight: 1, cooling_seconds: 0, ok: 0, failed: 0, skipped: 0, last_error_at: 0, last_status: 0, last_error: '', missing: false, ...o });
const TEN = ['m-a', 'm-b', 'm-c', 'm-d', 'M-Hoa', 'm "nháy" \'đơn\'', 'm<b>&x', 'm\\"+x+"', 'm' + DAU];
const CHA = { id: 'combo_cha', alias: 'cha', strategy: 'priority', cooldown_seconds: 60, enabled: true, description: '', parents: null, shadowed: false, targets: [dich('m-a'), { ...dich('con' + DAU), kind: 'combo' }] };
const CON = { id: 'combo_con', alias: 'con' + DAU, strategy: 'round-robin', cooldown_seconds: 45, enabled: false, description: 'ghi chú' + DAU, parents: ['cha'], shadowed: true,
  targets: [dich('m-b', { weight: 3 }), dich('m-c', { weight: 2, ok: 0, failed: 4, last_status: 404, last_error_at: 1, last_error: 'hết' + DAU })] };
const NHAP = { found: true, active: true, notes: ['chung' + DAU], combos: [
  { alias: 'nhap-1' + DAU, strategy: 'priority', cooldown_seconds: 60, exists: false, notes: ['bỏ' + DAU], targets: [dich('m-a')] },
  { alias: 'nhap-2', strategy: 'round-robin', cooldown_seconds: 60, exists: false, notes: [], targets: [dich('m-b')] },
  { alias: 'cha', strategy: 'priority', cooldown_seconds: 60, exists: true, notes: [], targets: [dich('m-a')] }] };
const TRA = {
  '/combos': { combos: [CHA, CON], days: 7 },
  '/cpa/models': { models: TEN.map(Model => ({ Model, OwnedBy: 'x', Kind: '' })).concat([{ Model: 'cha', Kind: 'combo' }, { Model: 'con' + DAU, Kind: 'combo' }, { Model: 'ngoai', Kind: 'combo' }, { Model: 'chi-plugin', Kind: 'plugin' }]) },
  '/combos/usage': { alias: 'con' + DAU, parents: ['cha' + DAU], keys: 0, packages: 0, key_packages: 0 },
  '/combos/import': NHAP,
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
  const hienRa = () => [...bang().matchAll(/<span class="mono" style="[^"]*">([^<]*)<\/span>/g)].map(m => goMa(m[1]));
  const nut = (h, ham) => [...h.matchAll(/onclick="([^"]*)"/g)].map(m => m[1]).filter(m => m.startsWith(ham + '('));
  const oTyTrong = () => [...bang().matchAll(/oninput="(datTyTrongCombo[^"]*)"/g)].map(m => m[1]);
  const luu = async (o = {}) => { dat({ 'cb-ten': 'ten-thu', 'cb-cd': '60', 'cb-note': '', ...o }); return (await lam('await luuCombo()')).gui; };
  const nhipLive = async () => { for (const n of t.nhip.filter(n => n.ms === 5000)) await n.f(); };

  await lam(`priceTab = 'combo'; await navigate('pricing')`);
  la('trang mở được', /id="combo-trang"/.test(t.ghi.join('')), true);

  /* ===== Gửi đi đúng thứ tự đang hiện, sau MỌI chuỗi lên, xuống, bỏ, thêm ===== */
  const TRUONG = ['alias', 'cooldown_seconds', 'description', 'enabled', 'strategy', 'targets'];
  let daSoi = 0;
  for (let luot = 0; luot < 40; luot++) {
    const chia = luot % 2 === 1;
    await lam(`await moCombo('')`);
    let mau = [];
    if (chia) await lam(`datCachCombo('round-robin')`);
    for (let b = 0; b < 14; b++) {
      const n = mau.length, viec = n ? ngau(6) : 0, i = n ? ngau(n) : 0;
      const doi = d => nut(bang(), 'doiChoCombo').find(m => m === `doiChoCombo(${i},${d})`);
      if (viec <= 1) {
        const co = nut(them(), 'themCombo');
        if (!co.length) continue;
        const ma = co[ngau(co.length)];
        await bam(ma);
        mau.push({ model: JSON.parse(goMa(ma).replace(/^themCombo\((.*)\)$/, '$1')), weight: 1 });
      } else if (viec === 2 || viec === 3) {
        const d = viec === 2 ? -1 : 1, ma = doi(d);
        la('có nút đổi chỗ khi và chỉ khi còn chỗ để đổi', !!ma, !!mau[i + d]);
        if (ma) { await bam(ma); [mau[i], mau[i + d]] = [mau[i + d], mau[i]]; }
      } else if (viec === 4) {
        await bam(nut(bang(), 'boDichCombo')[i]); mau.splice(i, 1);
      } else if (chia) {
        const v = 1 + ngau(9); await bam(oTyTrong()[i], { value: String(v) }); mau[i].weight = v;
      } else await nhipLive();
    }
    if (!mau.length) continue;
    la('bảng trong hộp hiện đúng thứ tự', hienRa(), mau.map(x => x.model));
    const g = await luu();
    la('lệnh lưu', g.map(x => x[0]), ['/combos']);
    if (!g.length) continue;
    la('gửi đúng thứ tự và tỷ trọng đang hiện, không trường nào khác', g[0][1].targets, mau);
    daSoi++;
    la('combo gửi đúng các trường này, không có trường nguồn', Object.keys(g[0][1]).sort(), TRUONG);
  }

  la('số chuỗi thao tác đã soi đủ nhiều để không xanh rỗng', daSoi > 30, true);

  /* ===== Tỷ trọng chỉ có nghĩa khi chia lượt ===== */
  for (const xau of ['', '0', '-3', '1000001']) {
    await lam(`await moCombo('combo_con')`);
    await bam(oTyTrong()[1], { value: xau });
    la(`chia lượt, tỷ trọng "${xau}": số lệnh`, (await luu()).length, 0);
    await lam(`datCachCombo('priority')`);
    la('theo thứ tự thì không có ô tỷ trọng', oTyTrong(), []);
    la(`theo thứ tự, tỷ trọng cũ "${xau}" không chặn cũng không gửi đi`, (await luu())[0]?.[1].targets, [{ model: 'm-b', weight: 1 }, { model: 'm-c', weight: 1 }]);
  }

  /* ===== Ô cooldown, tên và danh sách rỗng ===== */
  for (const xau of ['', '0', '-1', '86401']) {
    await lam(`await moCombo('combo_con')`);
    la(`cooldown "${xau}": số lệnh`, (await luu({ 'cb-cd': xau })).length, 0);
  }
  for (const [ten, ma, o] of [['không tên', `themCombo('m-a')`, { 'cb-ten': ' ' }], ['không model', '', {}]]) {
    await lam(`await moCombo(''); ${ma}`);
    la(`combo ${ten}: số lệnh`, (await luu(o)).length, 0);
  }

  /* ===== Mỗi lần mở là một nháp mới ===== */
  const docHop = () => ({ ten: t.tim('cb-ten').value, cd: t.tim('cb-cd').value, note: t.tim('cb-note').value, dich: hienRa(), tim: t.tim('cb-tim').value });
  const MOI = { ten: '', cd: '60', note: '', dich: [], tim: '' }, SUA = { ten: CON.alias, cd: '45', note: CON.description, dich: ['m-b', 'm-c'], tim: '' };
  for (const [truoc, mo, muon] of [['combo_con', '', MOI], ['', 'combo_con', SUA], ['combo_con', 'combo_con', SUA], ['', '', MOI]]) {
    await lam(`await moCombo('${truoc}'); themCombo('m-d'); themCombo('tu-go'); datCachCombo('round-robin'); timCombo('m-a')`);
    await lam(`await moCombo('${mo}')`);
    la(`nháp của "${truoc}" không lọt sang hộp "${mo}"`, docHop(), muon);
    la(`hộp "${mo}" hiện đủ danh sách, không còn chữ lọc cũ`, nut(them(), 'themCombo').length > 3, true);
  }
  const g = await (async () => { await lam(`await moCombo('combo_con')`); return luu({ 'cb-ten': CON.alias, 'cb-cd': '45', 'cb-note': CON.description }); })();
  la('mở ra lưu lại thì không đổi gì', g[0]?.[1], { id: 'combo_con', alias: CON.alias, strategy: 'round-robin', cooldown_seconds: 45, enabled: false, description: CON.description, targets: [{ model: 'm-b', weight: 3 }, { model: 'm-c', weight: 2 }] });
  cham.push(40, 5);
  const hai = await lam(`await Promise.all([moCombo('combo_cha'), moCombo('combo_con')])`);
  la('bấm Sửa hai combo liền tay: chỉ mở hộp bấm sau', [hai.ve.split('id="cb-ten"').length - 1, t.tim('cb-ten').value], [1, CON.alias]);

  /* ===== Danh sách để thêm ===== */
  await lam(`await moCombo('combo_con')`);
  const moi = nut(them(), 'themCombo').map(m => JSON.parse(goMa(m).slice(10, -1)));
  la('không mời model đã thêm, chính nó, model chỉ plugin có, combo chưa nhập', ['m-b', 'm-c', CON.alias, 'chi-plugin', 'ngoai'].filter(x => moi.includes(x)), []);
  la('mời mọi model và combo còn lại', moi.sort(), TEN.filter(x => x !== 'm-b' && x !== 'm-c').concat('cha').sort());
  await lam(`themCombo(' M-HOA '); themCombo('m-hoa'); themCombo('la "tu go" <x>'); themCombo('  ')`);
  la('gõ tay: khớp danh sách thì lấy tên của danh sách, không thêm trùng, tên lạ giữ nguyên', hienRa(), ['m-b', 'm-c', 'M-Hoa', 'la "tu go" <x>']);

  /* ===== Bảng: model chỉ lỗi hoặc đã gỡ luôn bị nêu, model khác thì không ===== */
  for (const ok of [0, 5]) for (const failed of [0, 7]) for (const missing of [false, true]) for (const cooling_seconds of [0, 42]) {
    const h = t.chay(`(d => dichCombo(d, 0, {enabled: true, strategy: 'priority'}))(${JSON.stringify(dich('m-a', { ok, failed, missing, cooling_seconds, last_status: failed ? 418 : 0, last_error: failed ? 'câu lỗi' : '', last_error_at: failed ? 1 : 0 }))})`);
    const chiLoi = failed > 0 && ok === 0, ca = JSON.stringify({ ok, failed, missing, cooling_seconds });
    la(ca + ' tô đỏ', h.includes('class="hong"'), missing || chiLoi);
    la(ca + ' hiện mã và câu lỗi ngay trong hàng', /class="cb-loi"[^>]*><b>418<\/b>.*câu lỗi/.test(h), chiLoi);
    la(ca + ' nhãn', [/không còn phục vụ/.test(h), /Chỉ lỗi/.test(h), /Cooldown còn 42 giây/.test(h), /Đang chạy/.test(h)], [missing, chiLoi, cooling_seconds > 0, !missing && !chiLoi && !cooling_seconds]);
  }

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

  /* ===== Bật tắt, xoá, nhập ===== */
  const trang = (await lam(`priceTab = 'combo'; await navigate('pricing')`)).ve;
  const batTat = [...trang.matchAll(/onchange="(batCombo[^"]*)"/g)].map(m => m[1]);
  const o = { checked: true };
  la('bật combo', (await bam(batTat[1], o)).gui, [['/combos/enabled', { id: 'combo_con', enabled: true }]]);
  hong.add('/combos/enabled');
  await bam(batTat[1], o);
  la('bật hỏng thì công tắc về chỗ cũ', o.checked, false);
  hong.clear();
  const giu = await lam(`await xoaCombo('combo_con')`);
  la('combo đang nằm trong combo khác: nêu tên, không có nút xoá', [giu.ve.includes('cha&amp;'), /callFn\(/.test(giu.ve), giu.gui], [true, false, []]);
  Object.assign(TRA['/combos/usage'], { parents: null, keys: 2, packages: 0, key_packages: 1 });
  const hoi = await lam(`await xoaCombo('combo_con')`);
  la('xoá combo: hỏi trước, nêu chỗ đang dùng', [hoi.gui, /2 key, 1 gói đã gắn vào key/.test(hoi.ve)], [[], true]);
  la('xoá combo: gửi sau khi xác nhận', (await lam(`callFn('${/callFn\('(cb\d+)'\)/.exec(hoi.ve)[1]}')`)).gui, [['/combos/delete', { id: 'combo_con' }]]);

  const tick = h => [...h.matchAll(/<input type="checkbox"( disabled| checked) onchange="(chonNhapCombo[^"]*)"/g)];
  const bangNhap = tick((await lam('await nhapCombo()')).ve);
  la('nhập: combo đã có thì khoá, còn lại chọn sẵn', bangNhap.map(m => m[1].trim()), ['checked', 'checked', 'disabled']);
  await bam(bangNhap[1][2], { checked: false });
  la('nhập đúng các combo còn tick', (await lam('await luuNhapCombo()')).gui, [['/combos/import', { aliases: [NHAP.combos[0].alias] }]]);
  await lam('await nhapCombo()');
  await bam(bangNhap[0][2], { checked: false }); await bam(bangNhap[1][2], { checked: false });
  la('không tick gì thì không gửi', (await lam('await luuNhapCombo()')).gui, []);
  for (const [found, cau] of [[false, 'không có plugin model-router'], [true, 'chưa khai combo nào']]) {
    TRA['/combos/import'] = { found, active: false, combos: [], notes: [] };
    la('không có gì để nhập thì nói ra', (await lam('await nhapCombo()')).ve.includes(cau), true);
  }

  /* ===== Tên lạ không thoát ra HTML hay onclick ở bất cứ chỗ nào đã vẽ ===== */
  la('chuỗi dữ liệu thoát ra ngoài', [...new Set(t.ghi.flatMap(soiHTML))].slice(0, 5), []);

  if (loi.length) { console.error('tab Combo sai:\n  ' + [...new Set(loi)].slice(0, 30).join('\n  ')); process.exit(1); }
  console.log('   gửi đúng thứ tự đang hiện sau 40 chuỗi thao tác ngẫu nhiên; tỷ trọng chỉ gửi khi chia lượt; không trường nguồn nào; mỗi lần mở là nháp mới; model chỉ lỗi hay đã gỡ luôn bị nêu; combo không bị gọi là miễn phí ở nơi khác; tên lạ không thoát ra HTML');
  process.exit(0);
})().catch(e => { console.error('tab Combo sai: ' + (e.stack || e.message) + (loi.length ? '\n  ' + loi.join('\n  ') : '')); process.exit(1); });
