// Run with node extension_refused_link_test.cjs from this folder. No browser or account needed.
// Checks the extension side of a link Sail refuses: a 404 on the state route stops the handoff poll
// instead of asking the same wrong token every 1.5 seconds, and a request that works resumes it.
const fs = require('fs'), vm = require('vm'), assert = require('assert'), crypto = require('crypto');
const TOKEN = 'a'.repeat(48), STALE = 'http://127.0.0.1:47720/' + 'b'.repeat(48) + '/';
const GOOD = 'http://127.0.0.1:47720/' + TOKEN + '/';

function load(data, fetchImpl) {
  const requests = [];
  let reply = fetchImpl;
  const ctx = {
    console, URL, URLSearchParams, AbortSignal, TextEncoder, TextDecoder, crypto: crypto.webcrypto,
    setTimeout, clearTimeout, setInterval: () => 0, clearInterval: () => {}, importScripts: () => {},
    self: {addEventListener() {}},
    fetch: async (url, o) => { requests.push(url); return reply(url, o); },
    st: t => t,
    SailLocale: {language: 'en', log() {}, report() {}, message: t => t, errorText: e => e, load: async () => {}},
    chrome: {
      storage: {
        local: {
          async get(k) {
            if (typeof k === 'string') return {[k]: data[k]};
            const out = {};
            for (const key of [].concat(k)) out[key] = data[key];
            return out;
          },
          async set(o) { Object.assign(data, o); }
        },
        onChanged: {addListener() {}}
      },
      downloads: {onDeterminingFilename: {}, search: (o, cb) => cb([])},
      alarms: {create() {}, onAlarm: {addListener() {}}},
      action: {setIcon: async () => {}, setBadgeText: async () => {}, setBadgeBackgroundColor: async () => {}},
      runtime: {id: 'test', getURL: p => 'chrome-extension://test/' + p, getManifest: () => ({version: 'test'}), onMessage: {addListener() {}}, lastError: null},
      tabs: {create: async () => {}}
    }
  };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync('extension/background.js', 'utf8'), ctx);
  return {ctx, data, requests, setReply: fn => { reply = fn; }};
}
const refused = () => ({ok: false, status: 404, text: async () => '404 page not found'});
const accepted = () => ({ok: true, status: 200, json: async () => ({state: {Jobs: []}}), text: async () => ''});

(async () => {
  // A handoff record left over from an install whose token is gone.
  const f = load({handoffs: {job1: {phase: 'attention', base: STALE, jobID: '1', requestID: 'link-abc12345'}}}, refused);
  await vm.runInContext('check()', f.ctx); // the worker asks once when it starts
  const afterFirst = f.requests.length;
  assert.ok(afterFirst >= 1, 'the first poll asks the saved link');
  for (let i = 0; i < 4; i++) await vm.runInContext('check()', f.ctx);
  assert.equal(f.requests.length, afterFirst, 'a link Sail refused with 404 must not be asked again on every poll');
  assert.ok(f.requests.every(u => u.startsWith(STALE)), 'no other address is guessed');

  // The token really is wrong: nothing else is tried, so a wrong token can never be talked into working.
  assert.ok(!f.requests.some(u => u.includes(TOKEN)), 'a refused token must not be replaced by another');

  // A request that works again clears the refusal, and the poll resumes.
  f.data.connection = GOOD;
  f.setReply(accepted);
  await vm.runInContext('probeConnection()', f.ctx);
  const afterProbe = f.requests.length;
  f.setReply(refused);
  await vm.runInContext('check()', f.ctx);
  assert.equal(f.requests.length, afterProbe + 1, 'the poll resumes after a request succeeds');
  assert.ok(f.requests[afterProbe].startsWith(STALE), 'the record keeps its own saved link');
  console.log('extension refused-link checks passed');
})().catch(e => { console.error(e); process.exit(1); });
