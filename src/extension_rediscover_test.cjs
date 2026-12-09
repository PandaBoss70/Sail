// Run with node extension_rediscover_test.cjs from this folder. No browser or account needed.
// Checks the extension side of finding Sail again after a port change.
const fs = require('fs'), vm = require('vm'), assert = require('assert'), crypto = require('crypto');
const TOKEN = 'a'.repeat(48);
const fp = t => crypto.createHash('sha256').update('sail-link-v1:' + t).digest('hex').slice(0, 32);
function build(servers, startLink) {
  const data = {connection: startLink}, requests = [];
  const ctx = {
    chrome: {storage: {local: {async get(k) { return {[k]: data[k]}; }, async set(o) { Object.assign(data, o); }}}},
    console, URL, AbortSignal, TextEncoder, setTimeout, crypto: crypto.webcrypto, SailLocale: {log() {}, report() {}},
    fetch: async (url, o) => {
      requests.push({url, headers: o && o.headers});
      const u = new URL(url), s = servers[u.port];
      if (!s) throw Error('connection refused');
      // A hung app accepts the connection and never answers: the request only ends when it is aborted.
      if (s.hang) return new Promise((_, reject) => setTimeout(() => reject(Object.assign(Error('aborted'), {name: 'AbortError'})), 5));
      if (u.pathname === '/sail-hello') return {ok: true, json: async () => ({app: s.app || 'sail', fp: s.fp})};
      if (u.pathname === '/' + s.token + '/state') return {ok: true, json: async () => ({})};
      return {ok: false, status: 404, json: async () => ({})};
    }
  };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync('extension/discover.js', 'utf8'), ctx);
  return {ctx, data, requests};
}
(async () => {
  // Sail moved from 47720 to 47725: the saved link is rewritten with the same token.
  let f = build({47725: {token: TOKEN, fp: fp(TOKEN)}}, 'http://127.0.0.1:47720/' + TOKEN + '/');
  let r = await vm.runInContext('sailRediscover()', f.ctx);
  assert.equal(r, 'http://127.0.0.1:47725/' + TOKEN + '/');
  assert.equal(f.data.connection, r);
  // The secret goes only to the matching port: hello probes never carry it.
  for (const q of f.requests) if (q.url.includes('/sail-hello')) assert.ok(!q.url.includes(TOKEN));
  assert.ok(f.requests.every(q => !q.url.includes(TOKEN) || q.url.startsWith('http://127.0.0.1:47725/')), 'token sent to another port');
  // Another program on a port of the block (wrong fingerprint, or not Sail) is ignored and never sees the token.
  f = build({47721: {token: 'b'.repeat(48), fp: fp('b'.repeat(48))}, 47722: {app: 'other', fp: fp(TOKEN)}}, 'http://127.0.0.1:47720/' + TOKEN + '/');
  r = await vm.runInContext('sailRediscover()', f.ctx);
  assert.equal(r, '', 'must not pair with a different Sail or another program');
  assert.equal(f.data.connection, 'http://127.0.0.1:47720/' + TOKEN + '/');
  assert.ok(f.requests.every(q => !q.url.includes(TOKEN)), 'token leaked to a port that did not match');
  // Nothing answers: unchanged, no crash.
  f = build({}, 'http://127.0.0.1:47720/' + TOKEN + '/');
  assert.equal(await vm.runInContext('sailRediscover()', f.ctx), '');
  // A saved link that is not a Sail link (wrong host, bad token) is not used for probing.
  for (const bad of ['http://example.com:47720/' + TOKEN + '/', 'http://127.0.0.1:47720/short/', 'https://127.0.0.1:47720/' + TOKEN + '/']) {
    f = build({47725: {token: TOKEN, fp: fp(TOKEN)}}, bad);
    assert.equal(await vm.runInContext('sailRediscover()', f.ctx), '');
    assert.equal(f.requests.length, 0);
  }
  // The saved port belongs to an app that hung and never answers, and Sail is running on another port of the block.
  // The probe must still find it, which is the state after a hang or a half-dead process.
  f = build({47720: {hang: true}, 47726: {token: TOKEN, fp: fp(TOKEN)}}, 'http://127.0.0.1:47720/' + TOKEN + '/');
  assert.equal(await vm.runInContext('sailRediscover()', f.ctx), 'http://127.0.0.1:47726/' + TOKEN + '/');
  assert.equal(f.data.connection, 'http://127.0.0.1:47726/' + TOKEN + '/');
  // Only ports 47720 to 47739 are asked.
  f = build({}, 'http://127.0.0.1:47720/' + TOKEN + '/');
  await vm.runInContext('sailRediscover()', f.ctx);
  const ports = f.requests.map(q => Number(new URL(q.url).port)).sort();
  assert.equal(ports[0], 47720); assert.equal(ports[ports.length - 1], 47739); assert.equal(ports.length, 20);
  console.log('extension rediscovery checks passed');
})().catch(e => { console.error(e); process.exit(1); });
