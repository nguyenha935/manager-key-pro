// Renders the admin panel's own pieces against fixtures, so a broken template or a
// missing function fails here rather than in the operator's browser.
//
// Covered: the user-page/tunnel block at each address source, the plan-chain cards, and
// the quota builder — including reading lines back out of it, which is the step that
// decides what actually gets enforced.
//
// There is no jsdom on the build box, so this carries a deliberately small DOM: enough
// to resolve ids, hold children, and turn the `<select>`/`<input>` markup the builder
// writes into elements whose `.value` can be read. It parses only the tags the builder
// produces, and it is not trying to be a browser.
const fs = require('fs');
const vm = require('vm');

const byID = {};

class El {
  constructor(tag){
    this.tagName = (tag || 'div').toUpperCase();
    this.id = '';
    this.className = '';
    this.style = {};
    this.value = '';
    this.textContent = '';
    this._html = '';
    this.children = [];
    this.parentElement = null;
  }
  set innerHTML(v){
    this._html = String(v);
    this.children = [];
    for (const child of parseFields(this._html)) this.appendChild(child);
  }
  get innerHTML(){ return this._html; }
  appendChild(child){
    child.parentElement = this;
    this.children.push(child);
    if (child.id) byID[child.id] = child;
    return child;
  }
  removeChild(child){ this.children = this.children.filter(c => c !== child); }
  remove(){ if (this.parentElement) this.parentElement.removeChild(this); }
  addEventListener(){}
  setAttribute(name, value){ if (name === 'id'){ this.id = value; byID[value] = this; } }
  removeAttribute(){}
  getAttribute(){ return null; }
  select(){}
  focus(){}
  click(){}
  matches(selector){
    const wanted = selector.replace(/^\./, '');
    return String(this.className).split(/\s+/).includes(wanted);
  }
  querySelector(selector){ return this.querySelectorAll(selector)[0] || null; }
  querySelectorAll(selector){
    const out = [];
    const walk = node => {
      for (const child of node.children){
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }
}

// parseFields pulls the form fields out of a markup string. A <select>'s value is its
// selected <option>, matching how the builder reads it back.
function parseFields(html){
  const out = [];
  const attr = (tag, name) => {
    const m = tag.match(new RegExp(name + '="([^"]*)"'));
    return m ? m[1] : '';
  };
  const inputs = html.match(/<input\b[^>]*>/g) || [];
  for (const tag of inputs){
    const el = new El('input');
    el.className = attr(tag, 'class');
    el.value = attr(tag, 'value');
    if (attr(tag, 'id')) el.id = attr(tag, 'id');
    out.push(el);
  }
  const selects = html.match(/<select\b[\s\S]*?<\/select>/g) || [];
  for (const tag of selects){
    const el = new El('select');
    el.className = attr(tag, 'class');
    if (attr(tag, 'id')) el.id = attr(tag, 'id');
    const options = tag.match(/<option\b[^>]*>/g) || [];
    let value = '';
    for (let i = 0; i < options.length; i++){
      const optValue = attr(options[i], 'value');
      if (i === 0) value = optValue;
      if (/\sselected/.test(options[i])) value = optValue;
    }
    el.value = value;
    out.push(el);
  }
  return out;
}

function make(tag, id, className){
  const el = new El(tag);
  if (id){ el.id = id; byID[id] = el; }
  if (className) el.className = className;
  return el;
}

const documentBody = new El('body');
// The panel boots by rendering into #root, so that element has to exist before its
// script runs.
const rootEl = new El('div');
rootEl.id = 'root';
byID.root = rootEl;
documentBody.appendChild(rootEl);
global.window = {location: {origin: 'http://127.0.0.1:8317'}, top: null, isSecureContext: false};
global.document = {
  documentElement: new El('html'),
  body: documentBody,
  cookie: '',
  getElementById(id){ return byID[id] || null; },
  createElement(tag){ return new El(tag); },
  querySelector(selector){
    if (selector.startsWith('#')) return byID[selector.slice(1)] || null;
    return documentBody.querySelector(selector);
  },
  querySelectorAll(selector){ return documentBody.querySelectorAll(selector); },
  addEventListener(){},
};
// Case cần dựng phần tử riêng (ví dụ một ô placeholder mà render thật sẽ điền
// vào), nên El và byID mở ra cho file case thay vì mỗi case tự bịa một stub khác.
global.El = El;
global.byID = byID;
global.location = {search: '', pathname: '/', origin: 'http://127.0.0.1:8317'};
global.localStorage = {getItem(){ return null; }, setItem(){}, removeItem(){}};
global.sessionStorage = {getItem(){ return null; }, setItem(){}, removeItem(){}};
global.navigator = {};
global.matchMedia = () => ({matches: false});
global.setTimeout = () => 0;
global.setInterval = () => 0;
global.makeEl = make;

// Every request these tests can provoke, answered from a fixture. Anything else is a bug
// in the test rather than something to stub away silently.
global.currentStatus = null;
global.fetch = (url) => {
  const path = String(url);
  if (path.endsWith('/portal/status')) {
    return Promise.resolve({ok: true, json: () => Promise.resolve(global.currentStatus)});
  }
  if (path.endsWith('/keys/packages/options')) {
    return Promise.resolve({ok: true, json: () => Promise.resolve({
      window_presets: [{hours: 5, label: '5 giờ'}, {hours: 168, label: '7 ngày'}],
      dimensions: [{value: 'token', label: 'Token'}],
      modes: [{value: 'rolling', label: 'Hồi theo thời gian', needs_window: true}],
    })});
  }
  return Promise.reject(new Error('unexpected request: ' + path));
};

// PAGE_CSS: khối <style> của trang, để case kiểm được cả CSS (ví dụ trần dòng
// của mô tả) chứ không chỉ HTML do JS sinh ra.
global.PAGE_CSS = '';
// PAGE_MARKUP: toàn bộ HTML của trang, để case kiểm được cả những chuỗi KHÔNG do
// hàm render nào sinh ra tại thời điểm chạy — ví dụ tiêu đề <th> nằm trong nhiều
// hàm khác nhau, quét một lượt trên file là cách duy nhất phủ hết.
global.PAGE_MARKUP = '';
if (process.env.PAGE_HTML) {
  const html = fs.readFileSync(process.env.PAGE_HTML, 'utf8');
  const styles = html.match(/<style>[\s\S]*?<\/style>/g) || [];
  global.PAGE_CSS = styles.join('\n');
  global.PAGE_MARKUP = html;
}

const src = fs.readFileSync(process.env.PAGE_JS, 'utf8');
vm.runInThisContext(src.replace(/^'use strict';/, ''), {filename: 'admin.js'});
vm.runInThisContext(fs.readFileSync(require('path').join(__dirname, 'admin_page_cases.js'), 'utf8'),
  {filename: 'admin_cases.js'});
