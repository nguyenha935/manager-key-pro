// Cổng hành vi: bảng model (mỗi hàng tên model + bí danh, kiểu CPA) và danh
// sách tick của form nguồn Decision luôn khớp nhau.
//
// Ngày 2026-11-24 người vận hành sửa chữ trong ô Model mà dòng tương ứng ở danh sách vẫn
// tick; cùng ngày người vận hành không đặt được bí danh vì ô chữ đòi cú pháp "tên = bí
// danh" không ai tìm ra, nên ô chữ được thay bằng bảng. Cổng này chạy THẬT các
// hàm cắt ra từ trang (modelRows, modelPick, soSyncTicks, modelRowsInput) trên
// một DOM giả, và soi chỗ gắn chúng vào nhau.
'use strict';
const fs = require('fs');
const vm = require('vm');

const admin = fs.readFileSync('internal/web/admin.html', 'utf8');
const loi = [];

function catHam(src, ten) {
  const dong = src.split('\n');
  const i = dong.findIndex(d => new RegExp('^(?:async )?function ' + ten + '\\(').test(d));
  if (i < 0) return '';
  let j = i;
  while (j < dong.length && !dong[j].startsWith('}')) j++;
  return dong.slice(i, j + 1).join('\n');
}

const ten = ['modelRows', 'modelPick', 'soSyncTicks', 'modelRowsInput', 'soPick', 'soSourceSave', 'embProviderSave', 'modelRowsInner'];
const ham = {};
for (const t of ten) {
  ham[t] = catHam(admin, t);
  if (!ham[t]) loi.push('không thấy hàm ' + t + ' trong trang');
}

// Chỗ gắn: ô trong hàng gọi modelRowsInput, nó gọi soSyncTicks cho bảng
// so-models; tick gọi modelPick rồi vẽ lại bảng; hai form lưu đọc từ bảng.
if (ham.modelRowsInner && !/oninput="modelRowsInput\(/.test(ham.modelRowsInner)) loi.push('ô trong hàng không gọi modelRowsInput');
if (ham.modelRowsInput && !/'so-models'\)\s*soSyncTicks\(\)/.test(ham.modelRowsInput)) loi.push('modelRowsInput không gọi soSyncTicks cho so-models');
if (ham.soPick && !/modelRowsSet\('so-models', modelPick\(modelRows\('so-models'\)/.test(ham.soPick)) loi.push('soPick không đi qua modelPick');
if (ham.soSourceSave && !/modelRows\('so-models'\)/.test(ham.soSourceSave)) loi.push('nguồn Decision không lưu từ bảng model');
if (ham.embProviderSave && !/modelRows\('emp-models'\)/.test(ham.embProviderSave)) loi.push('nguồn Embedding không lưu từ bảng model');
for (const id of ['so-models', 'emp-models']) {
  if (!new RegExp("modelRowsHTML\\('" + id + "'").test(admin)) loi.push('form không vẽ bảng ' + id);
}
if (/<textarea id="(so|emp)-models"/.test(admin)) loi.push('còn ô chữ model kiểu cũ');

// DOM giả: các hàng của bảng so-models và các ô tick của danh sách.
let hang = [];
const datHang = list => { hang = list.map(([n, a]) => ({ n: { value: n }, a: { value: a } })); };
const ids = ['gemini-decision-1', 'jev-1.13', 'jev-1.13-free', 'jev-1.14'];
const hop = ids.map(v => {
  const dong = { cls: new Set() };
  const cb = { value: v, checked: false, closest: () => ({ classList: { toggle: (c, on) => (on ? dong.cls.add(c) : dong.cls.delete(c)) } }) };
  cb.dong = dong;
  return cb;
});
const ctx = {
  document: {
    querySelectorAll: sel => {
      if (sel === '#so-models .mrow:not(.mrow-head)') {
        return hang.map(h => ({ querySelector: q => (q === '[data-f=name]' ? h.n : h.a) }));
      }
      if (sel === '#so-tree input[type=checkbox]') return hop;
      return [];
    },
  },
};
vm.createContext(ctx);
if (!loi.length) vm.runInContext(['modelRows', 'modelPick', 'soSyncTicks'].map(t => ham[t]).join('\n'), ctx);

const dangTick = () => hop.filter(c => c.checked).map(c => c.value).sort().join(',');
const khopNen = () => hop.every(c => c.checked === c.dong.cls.has('on'));
function caTick(tenCa, list, muon) {
  datHang(list);
  ctx.soSyncTicks();
  const co = dangTick();
  if (co !== muon) loi.push(`${tenCa}: tick [${co}], muốn [${muon}]`);
  if (!khopNen()) loi.push(`${tenCa}: nền dòng không khớp ô tick`);
}
const chuoi = l => JSON.stringify(l);
function caChon(tenCa, list, name, on, muon) {
  const co = ctx.modelPick(list, name, on);
  if (chuoi(co) !== chuoi(muon)) loi.push(`${tenCa}: ${chuoi(co)}, muốn ${chuoi(muon)}`);
}

if (!loi.length) {
  caTick('hai hàng', [['jev-1.14', ''], ['jev-1.13-free', '']], 'jev-1.13-free,jev-1.14');
  caTick('sửa một chữ', [['jev-1.14x', ''], ['jev-1.13-free', '']], 'jev-1.13-free');
  caTick('hàng có bí danh', [['jev-1.14', 'jev']], 'jev-1.14');
  caTick('khoảng trắng thừa', [['  jev-1.13  ', ''], ['', '']], 'jev-1.13');
  caTick('tên gõ tay không có trong danh sách', [['model-rieng', '']], '');
  caTick('trống', [['', '']], '');

  datHang([['jev-1.13-free', ' jev-1.13 '], ['', ''], ['', 'mo-coi']]);
  const doc = ctx.modelRows('so-models');
  if (chuoi(doc) !== chuoi([{ name: 'jev-1.13-free', alias: 'jev-1.13' }, { name: '', alias: 'mo-coi' }])) {
    loi.push('đọc bảng: ' + chuoi(doc) + ' (bỏ hàng trống, giữ hàng chỉ có bí danh để máy chủ báo lỗi)');
  }

  const coBiDanh = [{ name: 'jev-1.14', alias: 'jev' }, { name: 'model-rieng', alias: '' }];
  caChon('tick thêm', coBiDanh, 'jev-1.13', true, coBiDanh.concat([{ name: 'jev-1.13', alias: '' }]));
  caChon('tick lấp hàng trống', [{ name: '', alias: '' }], 'jev-1.13', true, [{ name: 'jev-1.13', alias: '' }]);
  caChon('tick lại tên đã có giữ bí danh', coBiDanh, 'jev-1.14', true, coBiDanh);
  caChon('bỏ tick', coBiDanh, 'jev-1.14', false, [{ name: 'model-rieng', alias: '' }]);
}

if (loi.length) {
  console.error('bảng model và danh sách tick lệch nhau:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log('   11 ca đúng: sửa tên trong bảng tự tick hoặc bỏ tick, tick thêm hoặc gỡ hàng mà giữ bí danh và hàng gõ tay; hai form lưu từ bảng');
