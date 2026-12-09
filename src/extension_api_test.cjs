// Run with node extension_api_test.cjs from this folder. No browser or account needed.
// Checks what the background worker does when a request is refused because the saved link is not the current one:
// it must look for Sail again and retry, and a refused reply must not count as a live connection.
const fs = require('fs'), vm = require('vm'), assert = require('assert'), crypto = require('crypto');
const TOKEN = 'a'.repeat(48);
const fp = t => crypto.createHash('sha256').update('sail-link-v1:' + t).digest('hex').slice(0, 32);
const OLD = 'http://127.0.0.1:47720/' + TOKEN + '/';

function build(servers, startLink) {
  const data = {connection: startLink}, logs = [], requests = [];
  // Anything the worker touches that this test does not care about becomes a chainable no-op.
  const auto = () => new Proxy(function () {}, {
    get(t, p) { if (p === 'then') return undefined; if (p === Symbol.toPrimitive) return () => ''; return auto(); },
    apply() { return auto(); }
  });
  const real = {
    storage: {
      local: {async get(k) { return {[k]: data[k]}; }, async set(o) { Object.assign(data, o); }},
      onChanged: {addListener() {}}
    },
    action: {setIcon() { return Promise.resolve(); }, setBadgeText() { return Promise.resolve(); }, setBadgeBackgroundColor() { return Promise.resolve(); }},
    alarms: {create() {}, onAlarm: {addListener() {}}},
    runtime: {id: 'test', getManifest() { return {version: 'test'}; }, onMessage: {addListener() {}}},
    contextMenus: {create() {}, onClicked: {addListener() {}}}
  };
  for (const k of ['runtime', 'alarms', 'action', 'contextMenus']) real[k] = new Proxy(real[k], {get(t, p) { return p in t ? t[p] : auto(); }});
  const chrome = new Proxy(real, {get(t, p) { return p in t ? t[p] : auto(); }});
  const ctx = {
    chrome, self: {addEventListener() {}}, console, URL, AbortSignal, TextEncoder, TextDecoder, crypto: crypto.webcrypto, setTimeout, clearTimeout,
    setInterval() { return 0; }, clearInterval() {},
    SailLocale: {log(where, what) { logs.push(where + ': ' + what); }, report() {}, message: v => String(v), errorText: v => String(v), load() { return Promise.resolve(); }, sync() { return Promise.resolve(); }, names: {}, entryCount: n => String(n), translateStatic() {}},
    fetch: async (url, o) => {
      requests.push(url);
      const u = new URL(url), s = servers[u.port];
      if (!s) throw Error('connection refused');
      if (u.pathname === '/sail-hello') return {ok: true, status: 200, json: async () => ({app: 'sail', fp: fp(s.token)})};
      const base = '/' + s.token + '/';
      if (u.pathname.startsWith(base)) {
        if (u.pathname === base + 'state') return {ok: true, status: 200, json: async () => ({desktop: true, torrentCapture: true})};
        return {ok: true, status: 200, json: async () => ({ok: true})};
      }
      return {ok: false, status: 404, text: async () => 'not this link'};
    }
  };
  vm.createContext(ctx);
  ctx.importScripts = (...files) => { for (const f of files.flat()) vm.runInContext(fs.readFileSync('extension/' + f, 'utf8'), ctx, {filename: f}); };
  vm.runInContext(fs.readFileSync('extension/background.js', 'utf8'), ctx, {filename: 'background.js'});
  return {ctx, data, logs, requests};
}

(async () => {
  // The port in the saved link answers, but it does not know the token any more (Sail moved, and the old port now
  // belongs to something else). The request must be retried on the port where Sail answers.
  let f = build({47720: {token: 'b'.repeat(48)}, 47731: {token: TOKEN}}, OLD);
  const info = await vm.runInContext("api(" + JSON.stringify(OLD) + ",'state')", f.ctx);
  assert.equal(info.desktop, true, 'the retry did not reach Sail');
  assert.ok(f.requests.some(u => u.startsWith('http://127.0.0.1:47731/')), 'no request on the port where Sail answers');
  assert.equal(f.data.connection, 'http://127.0.0.1:47731/' + TOKEN + '/', 'the saved link was not rewritten');

  // A magnet hand-off is a POST on the torrents path. The same refused link must be rediscovered there too, which is
  // the case he hit after the app hung: the click was swallowed because nothing retried on the new port.
  f = build({47720: {token: 'b'.repeat(48)}, 47733: {token: TOKEN}}, OLD);
  const sent = await vm.runInContext("api(" + JSON.stringify(OLD) + ",'torrents',{Action:'handoff',Magnet:'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567'})", f.ctx);
  assert.equal(sent.ok, true, 'the magnet hand-off was not retried on the port where Sail answers');
  assert.ok(f.requests.some(u => u.startsWith('http://127.0.0.1:47733/')), 'no magnet request on the port where Sail answers');
  assert.equal(f.data.connection, 'http://127.0.0.1:47733/' + TOKEN + '/', 'the saved link was not rewritten after a refused magnet');

  // Nothing answers at all: the request fails, the link is left alone, and the worker never claims a connection.
  f = build({}, OLD);
  let failed = false;
  try { await vm.runInContext("api(" + JSON.stringify(OLD) + ",'state')", f.ctx); } catch { failed = true; }
  assert.ok(failed, 'a request with no Sail must fail');
  assert.equal(f.data.connection, OLD, 'the saved link must not change when nothing answers');
  assert.ok(!f.logs.some(l => l === 'connection: connected to Sail'), 'a refused request was counted as a live connection');

  console.log('extension connection checks passed');
})().catch(e => { console.error(e); process.exit(1); });
