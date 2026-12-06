const fs = require('fs'), vm = require('vm'), assert = require('assert');
const listeners = {};
let scrolled = 0, styleText = '';
const doc = {
  head: { appendChild(n) { styleText = n.textContent; } },
  createElement() { return {}; },
  addEventListener(t, f) { (listeners[t] = listeners[t] || []).push(f); },
  querySelector() { return null; }, scrollingElement: { scrollTop: 5 }, documentElement: { scrollTop: 5 }, body: { scrollTop: 5 },
};
let tabCalls = [];
const calls = [];
const ctx = {
  document: doc, console, setInterval(f) { ctx.tick = f; }, requestAnimationFrame(f) { f(); },
  currentTabId: 'downloads', state: { state: { Jobs: [] } },
  sailTaskbar(s, p) { calls.push([s, p]); },
};
ctx.window = ctx; ctx.scrollTo = () => { scrolled++; };
ctx.addEventListener = (t, f) => { (listeners['w:' + t] = listeners['w:' + t] || []).push(f); };
ctx.tab = function (id) { tabCalls.push(id); ctx.currentTabId = id; };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync('native_feel_ui.js', 'utf8'), ctx);
// text selection is off outside fields
assert(/user-select:none/.test(styleText) && /input,textarea/.test(styleText));
// switching tab scrolls to the top, staying on the same tab does not
ctx.tab('queues'); assert.deepEqual(tabCalls, ['queues']); assert(scrolled >= 1); assert.equal(doc.body.scrollTop, 0);
const n = scrolled; ctx.tab('queues'); assert.equal(scrolled, n);
// browser keys are blocked
function key(k, o) { let stopped = false; const e = Object.assign({ key: k, preventDefault() { stopped = true; }, stopPropagation() {} }, o); listeners.keydown.forEach(f => f(e)); return stopped; }
assert(key('F5')); assert(key('r', { ctrlKey: true })); assert(key('+', { ctrlKey: true })); assert(key('0', { ctrlKey: true }));
assert(!key('c', { ctrlKey: true })); assert(!key('v', { ctrlKey: true })); assert(!key('f', { ctrlKey: true })); assert(!key('a'));
// right click: blocked outside fields, kept in fields
function ctxMenu(target) { let stopped = false; listeners.contextmenu.forEach(f => f({ target, defaultPrevented: false, preventDefault() { stopped = true; } })); return stopped; }
assert(ctxMenu({ closest: () => null })); assert(!ctxMenu({ closest: () => ({ tagName: 'INPUT', type: 'text' }) }));
// drop never navigates
let dropped = false; listeners.drop.forEach(f => f({ defaultPrevented: false, preventDefault() { dropped = true; } })); assert(dropped);
// taskbar progress
const P = ctx.sailTaskbarProgress;
assert.deepEqual(P([]), { state: 'none', percent: 0 });
assert.deepEqual(P([{ Status: 'downloading', Total: 200, Done: 50 }, { Status: 'downloading', Total: 200, Done: 150 }, { Status: 'paused', Total: 9, Done: 9 }]), { state: 'normal', percent: 50 });
assert.deepEqual(P([{ Status: 'downloading', Total: 0, Done: 5 }]), { state: 'indeterminate', percent: 0 });
ctx.state = { state: { Jobs: [{ Status: 'downloading', Total: 100, Done: 40 }] } }; ctx.tick(); ctx.tick();
assert.deepEqual(calls, [['normal', 40]]);
console.log('PASS native feel');
