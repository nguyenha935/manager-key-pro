// Nạp TRỌN trang người dùng vào một trình duyệt giả, cho các phép kiểm đi qua
// nhiều hàm: đăng nhập, nạp lại trang, vẽ Bảng điều khiển. Trình duyệt giả chỉ
// giữ chữ gán vào innerHTML, không dựng cây phần tử.
//
// mayChu(phuongThuc, URL, than) trả [mã, thân]. moTab trả một tab: chay(mã) chạy
// trong trang đang mở, nghi() chờ mọi việc xong, o(id) là phần tử, baoLoi là các
// thông báo đỏ, soLanNap đếm số lần trang được nạp.
'use strict';
const fs = require('fs');
const vm = require('vm');

const TRANG = 'internal/portal/portal.html';
const NGUON = fs.readFileSync(TRANG, 'utf8').match(/<script>([\s\S]*?)<\/script>/)[1]
  .replace('/*__SHARED__*/', () => fs.readFileSync('internal/webshared/shared.js', 'utf8'));

module.exports = function moTab(mayChu, hash = '') {
  const tab = { soLanNap: 0, baoLoi: [] };
  let ctx, phanTu, nghe;
  const moPhanTu = () => ({ innerHTML: '', value: '', style: {}, dataset: {}, remove() {}, focus() {},
    addEventListener() {}, appendChild() {}, setAttribute() {}, removeAttribute() {} });
  tab.o = id => phanTu[id] || (phanTu[id] = moPhanTu());
  const location = {
    search: '',
    get hash() { return hash; },
    set hash(v) {
      const moi = '#' + String(v).replace(/^#/, '');
      if (moi === hash) return;
      hash = moi;
      setImmediate(nghe);
    },
    reload: () => setImmediate(nap),
  };
  function nap() {
    tab.soLanNap++;
    phanTu = {};
    nghe = () => {};
    tab.o('toasts').appendChild = el => { if (/\bbad\b/.test(el.className)) tab.baoLoi.push(el.innerHTML.replace(/<[^>]*>/g, ' ')); };
    const document = { cookie: '', hidden: false, body: moPhanTu(), documentElement: moPhanTu(),
      addEventListener() {}, removeEventListener() {}, querySelectorAll: () => [], createElement: moPhanTu,
      getElementById: tab.o, querySelector: s => s[0] === '#' ? tab.o(s.slice(1)) : null };
    ctx = vm.createContext({
      addEventListener: (ten, f) => { if (ten === 'hashchange') nghe = f; }, scrollTo() {},
      matchMedia: () => ({ matches: false, addEventListener() {} }),
      document, location, URLSearchParams, setInterval: () => 0, clearInterval() {}, setTimeout: () => 0,
      history: { replaceState: (a, b, url) => { hash = url; } }, localStorage: { getItem: () => null, setItem() {} },
      fetch: async (duong, o) => {
        const [status, than] = mayChu(o.method || 'GET', new URL(duong, 'http://trang.test'), o.body && JSON.parse(o.body));
        return { ok: status < 400, status, json: async () => than };
      },
    });
    ctx.window = ctx;
    vm.runInContext(NGUON.replace('"__MKP_BASE__"', '""'), ctx, { filename: TRANG });
  }
  tab.chay = ma => vm.runInContext(ma, ctx);
  tab.nghi = async () => { for (let i = 0; i < 50; i++) await new Promise(r => setImmediate(r)); };
  nap();
  return tab;
};
