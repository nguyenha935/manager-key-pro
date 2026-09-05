// Smoke harness: render every tier from fixtures in Node, so a missing function or
// a typo in a template string fails here instead of on the user's screen.
const fs = require('fs');
const vm = require('vm');

const listeners = {};
const el = () => ({
  className: '', style: {}, value: '', textContent: '', innerHTML: '',
  appendChild(){}, remove(){}, addEventListener(){}, select(){}, focus(){},
  setAttribute(){}, removeAttribute(){}, getAttribute(){ return null; },
});
global.window = {
  addEventListener(k, fn){ listeners[k] = fn; },
  matchMedia: () => ({matches: false}),
  isSecureContext: false,
};
global.document = {
  documentElement: el(),
  body: el(),
  cookie: '',
  querySelector(){ return null; },
  querySelectorAll(){ return []; },
  getElementById(){ return el(); },
  createElement(){ return el(); },
  addEventListener(k, fn){ listeners[k] = fn; },
};
global.location = {pathname: '/user', search: ''};
global.history = {pushState(){}, replaceState(){}};
global.localStorage = {getItem(){ return null; }, setItem(){}, removeItem(){}};
global.navigator = {};
global.matchMedia = () => ({matches: false});
global.setTimeout = () => 0;
global.confirm = () => false;

// No network in the harness: boot()'s /me must fail so the page settles on tier 1,
// which is also what a logged-out visitor gets.
global.fetch = () => Promise.reject(new Error('no network in harness'));

// runInThisContext, not eval or require: the page declares its state with top-level
// `let`, and a `let` inside eval() is scoped to that eval — the fixtures would then
// assign to fresh globals and every tier would render its empty state. Two scripts
// run in this context share one global lexical scope, so the fixtures reach the real
// bindings. That is also why the fixtures are a second script, not module code.
function run(path){
  vm.runInThisContext(fs.readFileSync(path, 'utf8').replace(/^'use strict';/, ''), {filename: path});
}
run(process.env.PAGE_JS);
run(require('path').join(__dirname, 'user_page_cases.js'));
