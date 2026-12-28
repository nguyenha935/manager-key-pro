// Chạy CHÍNH mã của trang quản trị trong node, không cần trình duyệt: DOM giả giữ
// các chuỗi HTML trang ghi ra và trả lại ô nhập đọc từ đúng chuỗi ấy; fetch do phép
// kiểm đưa vào. Đủ cho hai câu hỏi các cổng cần: trang GỬI gì, và trang VẼ ra chuỗi
// gì. Bố cục và chuột là việc của uicheck.mjs.
'use strict';
const fs = require('fs');
const vm = require('vm');

const goMa = s => s.replace(/&(amp|lt|gt|quot|#34|#39|#10);/g, (_, k) => ({ amp: '&', lt: '<', gt: '>', quot: '"', '#34': '"', '#39': "'", '#10': '\n' }[k]));
/* cpa mã hoá như CPA: mỗi giá trị chuỗi một lớp html.EscapeString, tên trường thì không. */
const maCPA = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&#34;').replace(/'/g, '&#39;');
const cpa = v => JSON.stringify(v, (k, x) => typeof x === 'string' ? maCPA(x) : x);
const traLoi = (status, than) => ({
  status, ok: status >= 200 && status < 300, headers: { get: () => 'application/json' },
  text: async () => than, json: async () => JSON.parse(than),
});

/* thuocTinh đọc các thuộc tính của MỘT thẻ mở. */
function thuocTinh(the) {
  const o = {};
  for (const m of the.matchAll(/\s([\w-]+)(?:="([^"]*)")?/g)) o[m[1]] = m[2] === undefined ? '' : goMa(m[2]);
  return o;
}

function dungTrang({ fetch, kho = {}, khoPhien = {} }) {
  const ghi = [];         // mọi chuỗi HTML trang đã ghi, theo thứ tự
  const goc = new Set();  // phần tử đang gắn vào trang
  const theoId = new Map();
  /* Vẽ lại một khối thì chỉ các phần tử nằm TRONG khối ấy mất, phần còn lại giữ nguyên. */
  const boCon = khoi => { for (const [id, e] of theoId) for (let c = e.cha; c; c = c.cha) if (c === khoi) { theoId.delete(id); goc.delete(e); break; } };
  class El {
    constructor() {
      this.style = {}; this.dataset = {}; this.className = ''; this.children = []; this._h = ''; this.value = ''; this.checked = false; this.options = [];
      this.validity = { badInput: false };
      this.classList = { toggle() {}, add() {}, remove() {}, contains: () => false };
      this.firstChild = null; this.lastChild = this; this.parentElement = { querySelector: () => null, appendChild() {} };
    }
    set innerHTML(h) { this._h = String(h); this.firstChild = h ? {} : null; ghi.push(this._h); boCon(this); }
    get innerHTML() { return this._h; }
    set outerHTML(h) { ghi.push(String(h)); }
    appendChild(c) { goc.add(c); if (/\sid="/.test(c._h || '')) theoId.clear(); this.children.push(c); return c; }
    insertAdjacentHTML(_, h) { ghi.push(String(h)); }
    remove() { goc.delete(this); boCon(this); }
    addEventListener() {} setAttribute() {} removeAttribute() {} focus() {} select() {} scrollIntoView() {} click() {}
    closest() { return null; } querySelector() { return null; } querySelectorAll() { return []; }
    getBoundingClientRect() { return { top: 0, bottom: 0, left: 0, right: 0 }; }
  }
  const co = { root: new El(), toasts: new El() };
  goc.add(co.root);
  const tim = id => {
    if (co[id]) return co[id];
    if (theoId.has(id)) return theoId.get(id);
    for (const e of [...goc].reverse()) {
      const m = new RegExp('<(\\w+)([^>]*\\sid="' + id.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '"[^>]*)>').exec(e._h);
      if (!m) continue;
      const el = new El(), tt = thuocTinh(m[2]);
      el.cha = e;
      el.value = tt.value || ''; el.checked = 'checked' in tt; el.type = tt.type || ''; el.id = id;
      const sau = e._h.slice(m.index + m[0].length);
      if (m[1] === 'select') {
        const chon = [...sau.slice(0, sau.indexOf('</select>')).matchAll(/<option([^>]*)>/g)].map(o => thuocTinh(o[1]));
        el.options = chon; el.value = (chon.find(o => 'selected' in o) || chon[0] || { value: '' }).value;
      }
      if (m[1] === 'textarea') el.value = goMa(sau.slice(0, sau.indexOf('</textarea>')));
      goc.add(el); theoId.set(id, el);
      return el;
    }
    return null;
  };
  const khoGia = d => ({ getItem: k => k in d ? d[k] : null, setItem: (k, v) => { d[k] = String(v); }, removeItem: k => { delete d[k]; } });
  const than = new El();
  const nghe = {};
  const document = {
    documentElement: Object.assign(new El(), { lang: 'vi' }), body: than, hidden: false,
    createElement: () => new El(), getElementById: tim,
    querySelector: q => { const m = /^#([\w-]+)$/.exec(q); return m ? tim(m[1]) : q === '.overlay' ? null : null; },
    querySelectorAll: () => [], addEventListener: (t, f) => { (nghe[t] = nghe[t] || []).push(f); }, removeEventListener() {},
  };
  const nhip = [];
  const ctx = {
    console, document, fetch, URL, URLSearchParams, TextEncoder, atob, btoa, CSS: { escape: s => s },
    localStorage: khoGia(kho), sessionStorage: khoGia(khoPhien), navigator: { userAgent: 'thu', language: 'vi' },
    location: { search: '', host: 'thu.test' }, matchMedia: () => ({ matches: false, addEventListener() {} }),
    addEventListener() {}, scrollTo() {}, innerWidth: 1600, innerHeight: 900, MutationObserver: class { observe() {} },
    setInterval: (f, ms) => { nhip.push({ f, ms }); return nhip.length; }, clearInterval: i => { if (nhip[i - 1]) nhip[i - 1].f = () => {}; },
    setTimeout: (f, ms) => setTimeout(f, Math.min(ms || 0, ctx.tranCho)), clearTimeout, tranCho: 5,
  };
  ctx.window = ctx; ctx.parent = ctx;
  vm.createContext(ctx);
  const html = fs.readFileSync('internal/web/admin.html', 'utf8')
    .replace('/*__SHARED__*/', () => fs.readFileSync('internal/webshared/shared.js', 'utf8'));
  const ma = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map(m => m[1]).join('\n;\n');
  vm.runInContext(ma, ctx, { filename: 'admin.html' });
  return { ghi, nhip, nghe, tim, kho, khoPhien, document, chay: ma => vm.runInContext(ma, ctx) };
}
const nghi = (ms = 20) => new Promise(r => setTimeout(r, ms));

/* soiHTML tìm chỗ một chuỗi dữ liệu thoát ra ngoài phần chữ của nó. DAU là chuỗi mọi
 * dữ liệu giả đều mang: còn nguyên "<hong>" trong HTML là chưa thoát, còn "&amp;amp;"
 * là thoát hai lần. Mã trong on...="" thì phải dịch được, và chỉ được dịch sau khi
 * gỡ mã thuộc tính đúng một lần như trình duyệt làm. */
const DAU = `&'"><hong>`;
function soiHTML(h) {
  const loi = [];
  const quanh = i => h.slice(Math.max(0, i - 70), i + 40).replace(/\s+/g, ' ');
  for (const m of h.matchAll(/<hong|'"&gt;|&#39;">|&amp;(?:amp|lt|gt|#39|#34|quot);/g)) loi.push((m[0].startsWith('&amp;') ? 'thoát hai lần: ' : 'chưa thoát: ') + quanh(m.index));
  for (const m of h.matchAll(/\son\w+="([^"]*)"/g)) {
    try { new vm.Script('(function(event){' + goMa(m[1]) + '\n})'); } catch (e) { loi.push('mã onclick hỏng (' + e.message + '): ' + m[1].slice(0, 120)); }
  }
  return loi;
}

module.exports = { dungTrang, cpa, maCPA, traLoi, nghi, soiHTML, DAU };
