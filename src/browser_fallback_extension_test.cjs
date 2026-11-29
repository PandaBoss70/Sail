// Run with node browser_fallback_extension_test.cjs from this folder. No browser or account needed.
// Checks the extension side of the redirect and fallback handling for a browser handoff.
const fs = require('fs'), vm = require('vm'), assert = require('assert');
function build(jobs, cookies) {
  const data = {capture: true, connection: 'http://127.0.0.1/app/', handoffs: {}, directHandoffs: {}};
  const calls = [], requests = [];
  const cur = {id: 7, url: 'https://github.test/o/r/releases/download/v1/a.zip', finalUrl: 'https://objects.test/signed?sig=1', filename: 'a.zip', mime: 'application/zip', totalBytes: 10, paused: true, state: 'in_progress'};
  const chrome = {
    runtime: {lastError: null, id: 'x', getManifest: () => ({version: 'test'}), onMessage: {addListener() {}}, onInstalled: {addListener() {}}, onStartup: {addListener() {}}},
    storage: {onChanged: {addListener() {}}, local: {async get(k) { if (typeof k === 'string') return {[k]: structuredClone(data[k])}; return Object.fromEntries(k.map(x => [x, structuredClone(data[x])])); }, async set(v) { Object.assign(data, structuredClone(v)); }}},
    action: {async setIcon() {}, async setTitle() {}, async setBadgeText() {}, async setBadgeBackgroundColor() {}},
    cookies: {async getAll(d) { return cookies[new URL(d.url).host] || []; }},
    downloads: {onCreated: {addListener() {}}, pause(id, cb) { calls.push(['pause', id]); cb(); }, search(q, cb) { cb([structuredClone(cur)]); }, resume(id, cb) { calls.push(['resume', id]); cb(); }, cancel(id, cb) { calls.push(['cancel', id]); cb(); }, erase(q, cb) { cb && cb(); }, download(q, cb) { calls.push(['download', q]); cb && cb(8); }},
    alarms: {create() {}, onAlarm: {addListener() {}}}
  };
  const ctx = {
    self: {addEventListener() {}}, chrome, console, URL, Date, AbortSignal, setInterval() {}, setTimeout, importScripts() {},
    SailLocale: {log() {}, report() {}, message: x => x},
    st: (k, a = {}) => k.replace(/\{(v\d+)\}/g, (_, n) => a[n] ?? ''),
    fetch: async (url, o) => {
      const body = o && o.body ? JSON.parse(o.body) : null; requests.push({url, body});
      if (url.endsWith('prepare')) return {ok: true, json: async () => ({id: 'job7'})};
      return {ok: true, json: async () => ({state: {Jobs: jobs.list}})};
    }
  };
  vm.createContext(ctx);
  for (const f of ['extension/host-match.js', 'extension/file-types.js']) vm.runInContext(fs.readFileSync(f, 'utf8'), ctx);
  return {ctx, data, calls, requests};
}
(async () => {
  const cookies = {'github.test': [{name: 'user_session', value: 'abc'}], 'objects.test': []};
  const jobs = {list: []};
  const f = build(jobs, cookies);
  vm.runInContext(fs.readFileSync('extension/background.js', 'utf8'), f.ctx);
  await vm.runInContext('chain', f.ctx);
  await vm.runInContext("start({id:7,url:'https://github.test/o/r/releases/download/v1/a.zip',finalUrl:'https://objects.test/signed?sig=1'})", f.ctx);
  const p = f.requests.find(r => r.url.endsWith('prepare')).body;
  assert.equal(p.URL, 'https://objects.test/signed?sig=1');
  assert.equal(p.OriginalURL, 'https://github.test/o/r/releases/download/v1/a.zip');
  assert.equal(p.OriginalCookies, 'user_session=abc', 'cookies of the original address are handed over');
  assert.ok(!p.BrowserCookies, 'no cookies of another host go with the final address');
  const dh = Object.values(f.data.directHandoffs)[0];
  assert.equal(dh.original, p.OriginalURL);
  // Sail handed the file back on its own: the browser restarts from the original address, with its own message.
  jobs.list = [{ID: 'job7', RequestID: dh.requestID, Status: 'canceled', Decision: 'browser', Running: false, AutoBrowserFallback: true}];
  await vm.runInContext('checkDirectHandoffs()', f.ctx);
  const dl = f.calls.filter(c => c[0] === 'download');
  assert.equal(dl.length, 1);
  assert.equal(dl[0][1].url, 'https://github.test/o/r/releases/download/v1/a.zip');
  assert.equal(Object.keys(f.data.directHandoffs).length, 0, 'handed back once');
  await vm.runInContext('checkDirectHandoffs()', f.ctx);
  assert.equal(f.calls.filter(c => c[0] === 'download').length, 1, 'no second restart');
  // A link sent for review carries the site's sign-in cookies for that exact address, never another host's.
  const lc = {'private.test': [{name: 'sess', value: 's1', sameSite: 'lax'}, {name: 'strictone', value: 'x', sameSite: 'strict'}], 'objects.test': [{name: 'other', value: 'o'}]};
  const g = build({list: []}, lc);
  vm.runInContext(fs.readFileSync('extension/background.js', 'utf8'), g.ctx);
  await vm.runInContext('chain', g.ctx);
  const cfg = {connection: 'http://127.0.0.1/app/'};
  await vm.runInContext("submitDirectIntent({connection:'http://127.0.0.1/app/'}, new URL('https://private.test/a/file.zip'), '', 'link-abcdefgh-1', 'https://other.test/page', false)", g.ctx);
  let lp = g.requests.find(r => r.url.endsWith('prepare')).body;
  assert.equal(lp.BrowserCookies, 'sess=s1', 'strict cookie left out for a page on another site, and no other host cookies');
  assert.ok(!lp.OriginalCookies);
  await vm.runInContext("submitDirectIntent({connection:'http://127.0.0.1/app/'}, new URL('https://private.test/b/file.zip'), '', 'link-abcdefgh-2', 'https://private.test/page', false)", g.ctx);
  lp = g.requests.filter(r => r.url.endsWith('prepare'))[1].body;
  assert.equal(lp.BrowserCookies, 'sess=s1; strictone=x', 'strict cookie kept for a link on its own site');
  await vm.runInContext("submitDirectIntent({connection:'http://127.0.0.1/app/'}, new URL('http://plain.test/c.zip'), '', 'link-abcdefgh-3', '', false)", g.ctx);
  lp = g.requests.filter(r => r.url.endsWith('prepare'))[2].body;
  assert.ok(!lp.BrowserCookies, 'no cookies over plain http');
  console.log('ok');
})().catch(e => { console.error(e); process.exit(1); });
