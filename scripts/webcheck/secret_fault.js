// Cổng tĩnh: ô tình trạng phải RẼ NHÁNH theo secret_fault của /health.
//
// Khoá mã hoá không dùng được thì tạo key và lộ lại key hỏng, phần còn lại vẫn
// chạy - nên không có gì tự vỡ ra để người vận hành thấy. Ngày 2026-09-19 một
// khoá sai chạy bảy phút trong im lặng.
//
// Gate khoá theo TÊN TRƯỜNG và theo việc có rẽ nhánh, không theo câu chữ hiện
// ra: đổi lời thì không đỏ oan, mà bỏ nhánh thì đỏ. Bản đầu của gate này chỉ
// hỏi "có chuỗi secret_fault ở đâu đó trong hàm", và nó XANH khi em bỏ hẳn
// nhánh - vì một dòng gán tooltip còn sót lại vẫn mang chuỗi ấy.
'use strict';
const fs = require('fs');

const TEP = 'internal/web/admin.html';
const src = fs.readFileSync(TEP, 'utf8');

// if (...secret_fault...), ternary, && hoặc || - mọi khuôn rẽ nhánh.
const RE_NHANH = /(if\s*\(|\?|&&|\|\|)[^;{}\n]*\.secret_fault/;

const loi = [];
const m = src.match(/async function renderHealth\(\)\s*\{[\s\S]*?\n\}/);
if (!m) {
  loi.push('không tìm thấy hàm renderHealth');
} else if (!/\.secret_fault/.test(m[0])) {
  loi.push('renderHealth không đọc secret_fault: khoá hỏng sẽ không hiện ở đâu cả');
} else if (!RE_NHANH.test(m[0])) {
  loi.push('renderHealth đọc secret_fault mà không rẽ nhánh theo nó:' +
    ' ô tình trạng vẫn vẽ như bình thường khi khoá hỏng');
}

if (loi.length) {
  console.error('ô tình trạng không phơi trạng thái khoá mã hoá:');
  for (const l of loi) console.error('  - ' + l);
  process.exit(1);
}
console.log('   ô tình trạng rẽ nhánh theo secret_fault của /health');
