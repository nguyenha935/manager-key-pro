// Cổng hành vi: nhịp live của trang quản trị không gửi chồng lượt.
//
// Ngày 2026-11-13 trang Tổng quan hỏi lại cả khối thống kê ba giây một lần,
// mỗi lượt tốn ba tới năm giây, và setInterval gửi lượt mới bất kể lượt cũ.
// Hai tab mở cả ngày gửi 12.635 lượt; từ 14:08 tới 14:19 plugin nghẽn và khách
// nhận 401. Cổng này chạy THẬT hàm liveEvery cắt ra từ trang, với đồng hồ và
// document giả, rồi soi ba chỗ:
//   - nhịp không gọi lượt mới khi lượt trước chưa về, và nghỉ khi tab ẩn;
//   - nhịp của trang Tổng quan hỏi /usage/live, không hỏi lại khối thống kê;
//   - nhịp bảng log của cổng người dùng có cùng hai điều kiện chặn.
'use strict';
const fs = require('fs');
const vm = require('vm');

const admin = fs.readFileSync('internal/web/admin.html', 'utf8');
const portal = fs.readFileSync('internal/portal/portal.html', 'utf8');
const loi = [];

// Cắt thân một hàm cấp cao: từ dòng khai tới dòng "}" đầu dòng kế tiếp.
function catHam(src, ten) {
  const dong = src.split('\n');
  const i = dong.findIndex(d => new RegExp('^(?:async )?function ' + ten + '\\(').test(d));
  if (i < 0) return '';
  let j = i;
  while (j < dong.length && !dong[j].startsWith('}')) j++;
  return dong.slice(i, j + 1).join('\n');
}

async function thuLiveEvery(nguon) {
  const hen = [];
  const ctx = {
    _liveTimers: [],
    document: { hidden: false },
    setInterval: (fn) => { hen.push(fn); return hen.length; },
  };
  vm.createContext(ctx);
  vm.runInContext(nguon, ctx);
  let goi = 0;
  let traLoi;
  ctx.liveEvery(3000, () => { goi++; return new Promise(r => { traLoi = r; }); });
  const tick = hen[0];
  if (!tick) return ['liveEvery không đặt nhịp nào'];
  const kq = [];
  tick();
  tick();
  await Promise.resolve();
  if (goi !== 1) kq.push(`lượt trước chưa về mà nhịp gọi ${goi} lần, muốn 1`);
  traLoi && traLoi();
  await new Promise(r => setImmediate(r));
  tick();
  if (goi !== 2) kq.push(`lượt trước đã về mà nhịp không gọi tiếp (${goi} lần, muốn 2)`);
  traLoi && traLoi();
  await new Promise(r => setImmediate(r));
  ctx.document.hidden = true;
  tick();
  if (goi !== 2) kq.push('tab ẩn mà nhịp vẫn gọi');
  return kq;
}

(async () => {
  // Tự thử: liveEvery của bản cũ phải bị bắt, kẻo cổng mù mà vẫn xanh.
  const banCu = 'function liveEvery(ms, fn){ const id = setInterval(fn, ms); _liveTimers.push(id); return id; }';
  if ((await thuLiveEvery(banCu)).length === 0) {
    console.error('cổng tự thử hỏng: liveEvery bản cũ lọt qua');
    process.exit(1);
  }

  const live = catHam(admin, 'liveEvery');
  if (!live) loi.push('trang quản trị không còn hàm liveEvery');
  else loi.push(...(await thuLiveEvery(live)).map(m => 'liveEvery: ' + m));

  const tick = catHam(admin, 'uaTickLive');
  if (!tick.includes("'/usage/live'")) loi.push('uaTickLive không hỏi /usage/live');
  if (/uaQuery\(|usage\/analytics/.test(tick)) loi.push('uaTickLive vẫn hỏi lại cả khối thống kê');

  const rows = catHam(portal, 'liveRows');
  if (!/dangChay/.test(rows) || !/document\.hidden/.test(rows)) {
    loi.push('liveRows của cổng người dùng thiếu điều kiện chặn lượt chồng hoặc tab ẩn');
  }

  if (loi.length) {
    loi.forEach(m => console.error('   ' + m));
    process.exit(1);
  }
  console.log('   nhịp chờ lượt trước, nghỉ khi tab ẩn, Tổng quan hỏi tuyến nhịp riêng');
})();
