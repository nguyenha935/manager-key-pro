// Cổng tĩnh: hàm vẽ trang không được nuốt LUOT_CU.
//
// Mỗi lần điều hướng là một lượt. Lượt GET nào về sau khi đã có lượt mới thì ném
// LUOT_CU, để hàm vẽ cũ dừng trước mọi dòng ghi trạng thái. Ngày 2026-10-19 lượt
// cũ của trang key ghi đè _keyState (trang quản trị) và _ipDraft (cổng người
// dùng), là thứ các nút Lưu gửi đi. Một hàm vẽ nuốt LUOT_CU rồi gọi tiếp thì
// lượt GET sau của nó mang số của lượt MỚI và lọt qua, nên trong thân các hàm
// render*/sys*:
//   - mọi .catch( phải là .catch(macDinh(...)), vì macDinh ném lại LUOT_CU;
//   - khối try có await thì khối catch đi kèm phải nhắc tới LUOT_CU.
// Thân hàm cắt từ dòng khai tới dòng "}" đầu dòng kế tiếp: hai trang viết mọi
// hàm cấp cao như thế. Khối try lồng nhau không được xét riêng.
'use strict';
const fs = require('fs');

const TEP = { 'internal/web/admin.html': 10, 'internal/portal/portal.html': 6 };

const trich = (s, i) => s.slice(i, i + 60).replace(/\s+/g, ' ');

function soi(src) {
  const dong = src.split('\n');
  const ham = [];
  const loi = [];
  for (let i = 0; i < dong.length; i++) {
    const m = dong[i].match(/^(?:async )?function ((?:render|sys)\w*)\(/);
    if (!m) continue;
    // Hàm một dòng (sysTabPick) kết thúc ngay dòng khai; quét tới "}" kế tiếp
    // thì nó nuốt luôn thân hàm vẽ nằm ngay dưới.
    const dem = k => (dong[i].match(k) || []).length;
    let j = dem(/\{/g) > 0 && dem(/\{/g) === dem(/\}/g) ? i : i + 1;
    while (j > i && j < dong.length && !dong[j].startsWith('}')) j++;
    const than = dong.slice(i, j + 1).join('\n');
    ham.push(m[1]);
    for (const c of than.matchAll(/\.catch\(/g)) {
      if (!than.startsWith('.catch(macDinh(', c.index)) {
        loi.push(`${m[1]}: .catch không qua macDinh: ${trich(than, c.index)}`);
      }
    }
    for (const c of than.matchAll(/\bcatch\s*\(\w*\)\s*\{/g)) {
      const t = than.lastIndexOf('try', c.index);
      if (t < 0 || !/\bawait\b/.test(than.slice(t, c.index))) continue;
      if (!than.slice(c.index, c.index + 200).includes('LUOT_CU')) {
        loi.push(`${m[1]}: catch nuốt lỗi của một khối try có await: ${trich(than, t)}`);
      }
    }
    i = j;
  }
  return { ham, loi };
}

// Tự thử: một nguồn mang đủ hai lỗi phải bị bắt cả hai, kẻo cổng mù mà vẫn xanh.
const thu = soi([
  'async function renderThu(){',
  "  const a = await apiGet('/a').catch(() => null);",
  "  try { b = await apiGet('/b'); } catch(e){}",
  '}',
].join('\n'));
if (thu.loi.length !== 2) {
  console.error('cổng tự thử hỏng: bắt được ' + thu.loi.length + '/2 lỗi mẫu');
  process.exit(1);
}

const loi = [];
let tong = 0;
for (const [tep, toiThieu] of Object.entries(TEP)) {
  const r = soi(fs.readFileSync(tep, 'utf8'));
  if (r.ham.length < toiThieu) loi.push(`${tep}: chỉ thấy ${r.ham.length} hàm vẽ, cần ít nhất ${toiThieu}`);
  for (const l of r.loi) loi.push(`${tep}: ${l}`);
  tong += r.ham.length;
}
if (loi.length) {
  console.error('hàm vẽ trang nuốt LUOT_CU:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log(`   ${tong} hàm vẽ, không hàm nào nuốt LUOT_CU`);
