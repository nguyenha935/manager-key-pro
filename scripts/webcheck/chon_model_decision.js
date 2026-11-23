// Cổng hành vi: ô Model và danh sách tick của form nguồn Decision luôn khớp.
//
// Ngày 2026-11-24 Cậu sửa chữ trong ô Model mà dòng tương ứng ở danh sách vẫn
// tick: tick chỉ chạy một chiều (danh sách → ô). Cổng này chạy THẬT ba hàm cắt
// ra từ trang (soModelLines, soSyncTicks, soPick) trên một DOM giả, và soi cả
// chỗ gắn soSyncTicks vào ô Model.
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

const nguon = ['soModelLines', 'soSyncTicks', 'soPick'].map(t => {
  const s = catHam(admin, t);
  if (!s) loi.push('không thấy hàm ' + t + ' trong trang');
  return s;
}).join('\n');

if (!/<textarea id="so-models"[^>]*oninput="soSyncTicks\(\)"/.test(admin)) {
  loi.push('ô Model (so-models) không gọi soSyncTicks khi sửa chữ');
}

const ids = ['gemini-decision-1', 'jev-1.13', 'jev-1.13-free', 'jev-1.14'];
const hop = ids.map(v => {
  const dong = { cls: new Set() };
  const cb = { value: v, checked: false, closest: () => ({ classList: { toggle: (c, on) => (on ? dong.cls.add(c) : dong.cls.delete(c)) } }) };
  cb.dong = dong;
  return cb;
});
const o = { value: '' };
const ctx = {
  document: {
    getElementById: id => (id === 'so-models' ? o : null),
    querySelectorAll: () => hop,
  },
  val: id => (id === 'so-models' ? o.value : ''),
};
vm.createContext(ctx);
if (!loi.length) vm.runInContext(nguon, ctx);

const dangTick = () => hop.filter(c => c.checked).map(c => c.value).sort().join(',');
const khopNen = () => hop.every(c => c.checked === c.dong.cls.has('on'));
function ca(ten, chu, muon) {
  o.value = chu;
  ctx.soSyncTicks();
  const co = dangTick();
  if (co !== muon) loi.push(`${ten}: tick [${co}], muốn [${muon}]`);
  if (!khopNen()) loi.push(`${ten}: nền dòng không khớp ô tick`);
}

if (!loi.length) {
  ca('hai dòng', 'jev-1.14\njev-1.13-free', 'jev-1.13-free,jev-1.14');
  ca('sửa một chữ', 'jev-1.14x\njev-1.13-free', 'jev-1.13-free');
  ca('xoá dòng', 'jev-1.13-free', 'jev-1.13-free');
  ca('dòng có tên khách gọi', 'jev-1.14 = jev', 'jev-1.14');
  ca('khoảng trắng thừa', '  jev-1.13   \n\n', 'jev-1.13');
  ca('tên gõ tay không có trong danh sách', 'model-rieng', '');
  ca('trống', '', '');

  // Tick và bỏ tick: dòng alias và dòng gõ tay được giữ.
  o.value = 'jev-1.14 = jev\nmodel-rieng';
  ctx.soSyncTicks();
  const j13 = hop.find(c => c.value === 'jev-1.13');
  j13.checked = true;
  ctx.soPick(j13);
  if (o.value !== 'jev-1.14 = jev\nmodel-rieng\njev-1.13') loi.push('tick thêm: ô thành ' + JSON.stringify(o.value));
  const j14 = hop.find(c => c.value === 'jev-1.14');
  j14.checked = false;
  ctx.soPick(j14);
  if (o.value !== 'model-rieng\njev-1.13') loi.push('bỏ tick: ô thành ' + JSON.stringify(o.value));
}

if (loi.length) {
  console.error('ô Model và danh sách tick lệch nhau:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log('   9 ca đúng: sửa chữ trong ô Model tự tick hoặc bỏ tick, tick sửa ô mà giữ alias và dòng gõ tay');
