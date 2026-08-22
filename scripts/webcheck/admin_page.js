// Renders the admin panel's new user-page block against each address source, so a
// broken template fails here rather than in the operator's browser.
const fs = require('fs');
const vm = require('vm');

global.window = {location: {origin: 'http://127.0.0.1:8317'}, top: null, isSecureContext: false};
global.document = {
  documentElement: {setAttribute(){}, removeAttribute(){}, getAttribute(){ return null; }},
  body: {appendChild(){}, removeChild(){}, style: {}},
  getElementById(){ return {style: {}, innerHTML: '', textContent: '', classList: {toggle(){}, add(){}, remove(){}}}; },
  createElement(){ return {style: {}, setAttribute(){}, select(){}, click(){}}; },
  querySelector(){ return null; },
  querySelectorAll(){ return []; },
  addEventListener(){},
};
global.location = {search: '', pathname: '/', origin: 'http://127.0.0.1:8317'};
global.localStorage = {getItem(){ return null; }, setItem(){}, removeItem(){}};
global.sessionStorage = {getItem(){ return null; }, setItem(){}, removeItem(){}};
global.navigator = {};
global.matchMedia = () => ({matches: false});
global.fetch = () => Promise.reject(new Error('no network in harness'));
global.setTimeout = () => 0;
global.setInterval = () => 0;

const src = fs.readFileSync(process.env.PAGE_JS, 'utf8');
vm.runInThisContext(src.replace(/^'use strict';/, ''), {filename: 'admin.js'});

const cases = [
  {name: 'configured address', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://api.example.com/user', source: 'configured', tunnel_mode: 'off',
    tunnel: {running: false, url: '', error: ''}},
    want: ['api.example.com/user', 'portal_public_url'], reject: ['undefined']},
  {name: 'quick tunnel', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'https://x-y-z.trycloudflare.com/user', source: 'tunnel', tunnel_mode: 'quick',
    tunnel: {running: true, url: 'https://x-y-z.trycloudflare.com', error: ''}},
    want: ['trycloudflare.com/user', 'đang chạy', 'ĐỔI'], reject: ['undefined']},
  {name: 'nothing configured warns', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'http://localhost:8788/user', source: 'listen', tunnel_mode: 'off',
    tunnel: {running: false, url: '', error: ''}},
    want: ['badge-warn', 'KHÔNG vào được'], reject: ['undefined']},
  {name: 'tunnel failed to start', status: {enabled: true, listen: ':8788', path: '/user',
    public_url: 'http://localhost:8788/user', source: 'listen', tunnel_mode: 'quick',
    tunnel: {running: false, url: '', error: 'exec: "cloudflared": not found'}},
    want: ['badge-error', 'cloudflared'], reject: ['undefined']},
  {name: 'portal switched off', status: {enabled: false, listen: '', path: '', public_url: '',
    source: 'listen', tunnel_mode: 'off', tunnel: {running: false, url: '', error: ''}},
    want: ['portal_listen'], reject: ['undefined', 'Copy']},
];

// apiGet is a `const` in the panel's own scope, so assigning a global cannot shadow
// it. The stub goes one level lower, at fetch, which is what apiGet calls.
let currentStatus = null;
global.fetch = (url) => {
  if (String(url).endsWith('/portal/status')) {
    return Promise.resolve({ok: true, json: () => Promise.resolve(currentStatus)});
  }
  return Promise.reject(new Error('unexpected request: ' + url));
};

(async () => {
  for (const tc of cases) {
    currentStatus = tc.status;
    const html = await sysPortalPanel();
    for (const want of tc.want) {
      if (!html.includes(want)) throw new Error(tc.name + ': missing ' + JSON.stringify(want) + '\n' + html);
    }
    for (const bad of tc.reject) {
      if (html.includes(bad)) throw new Error(tc.name + ': contains ' + JSON.stringify(bad) + '\n' + html);
    }
    console.log('ok  ' + tc.name + ' (' + html.length + ' chars)');
  }
  console.log('\nOK: ' + cases.length + ' panel states');
})().catch(e => { console.error(e.message); process.exit(1); });
