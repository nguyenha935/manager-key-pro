// Cổng hành vi: tên nhà cung cấp không mượn nhãn của một credential.
//
// Ngày 2026-12-18 ô Credential của trang log ghi cùng một email dưới mọi
// credential codex: providerLabel không thấy tên trong bảng tên máy chủ khai
// thì lấy nhãn của credential ĐẦU TIÊN cùng nhà (email OAuth, key đã che) làm
// tên nhà cung cấp. Cổng này chạy THẬT hai hàm cắt ra từ trang.
'use strict';
const fs = require('fs');
const vm = require('vm');

const admin = fs.readFileSync('internal/web/admin.html', 'utf8');
const loi = [];

function catHam(src, ten) {
  const dong = src.split('\n');
  const i = dong.findIndex(d => new RegExp('^function ' + ten + '\\(').test(d));
  if (i < 0) return '';
  let j = i;
  while (j < dong.length && !dong[j].startsWith('}')) j++;
  return dong.slice(i, j + 1).join('\n');
}

const nguon = [];
for (const t of ['ownProviderFamily', 'providerLabel']) {
  const h = catHam(admin, t);
  if (!h) loi.push('không thấy hàm ' + t + ' trong trang');
  nguon.push(h);
}
const OWN = /const OWN_PROV_KIND = .*;/.exec(admin);
if (!OWN) loi.push('không thấy OWN_PROV_KIND trong trang');

const ctx = {
  _cpaAuths: [
    { id: 'codex-1', provider: 'codex', label: 'a@example.com' },
    { id: 'codex-2', provider: 'codex', label: 'b@example.com' },
    { id: 'claude-1', provider: 'claude', label: 'sk******10' },
    { id: 'kiro-1', provider: 'kiro', label: 'Kiro Free · Builder ID · 22222222' },
  ],
  _cpaProviderLabels: { 'mkp-rerank-c6c6c6c6c6c6': 'Cohere' },
};
if (!loi.length) {
  vm.runInNewContext((OWN ? OWN[0] : '') + '\n' + nguon.join('\n') + '\nthis.providerLabel = providerLabel;', ctx);
  const pl = ctx.providerLabel;
  const can = (dieu, got, want) => { if (got !== want) loi.push(dieu + ': ra ' + JSON.stringify(got) + ', mong ' + JSON.stringify(want)); };
  can('codex không mang email của credential đầu', pl('codex', '', true), 'codex');
  can('claude không mang key đã che', pl('claude', '', true), 'claude');
  can('kiro không mang nhãn credential', pl('kiro', '', true), 'kiro');
  can('tên máy chủ khai vẫn được dùng', pl('mkp-rerank-c6c6c6c6c6c6', '', true), 'Cohere (Rerank)');
  can('gợi ý vẫn đứng trước', pl('codex', 'Codex', false), 'Codex');
  can('nguồn riêng chưa có tên hiện loại và đuôi mã', pl('mkp-embed-d7d7d7d7d7d7', '', true), 'Embeddings (d7d7d7)');
}

if (loi.length) {
  console.error('tên nhà cung cấp sai:\n  ' + loi.join('\n  '));
  process.exit(1);
}
console.log('   6 ca đúng: tên nhà cung cấp chỉ lấy từ gợi ý hoặc bảng tên máy chủ khai');
