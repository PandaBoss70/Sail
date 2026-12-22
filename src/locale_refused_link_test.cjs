// Run with node locale_refused_link_test.cjs from this folder. No browser or account needed.
// The extension language sync asks Sail for state every 1.5 seconds. With a saved link from another
// Sail copy (another token on the same port) every ask is refused with 404, which filled Sail's log
// with hundreds of identical refused requests. A refused link must not be asked again until it changes.
const fs = require('fs'), vm = require('vm'), assert = require('assert');
const STALE = 'http://127.0.0.1:47720/' + 'b'.repeat(48) + '/';
const GOOD = 'http://127.0.0.1:47720/' + 'a'.repeat(48) + '/';

function load(file, data) {
  const requests = [];
  const ctx = {
    console, URL, AbortSignal, setTimeout, clearTimeout,
    setInterval: () => 0, clearInterval: () => {},
    fetch: async (url) => {
      requests.push(url);
      if (url.includes('locales/')) return {ok: true, status: 200, json: async () => ({})};
      if (url.startsWith(GOOD)) return {ok: true, status: 200, json: async () => ({state: {Language: 'en'}})};
      return {ok: false, status: 404, json: async () => ({}), text: async () => '404 page not found'};
    },
    chrome: {
      runtime: {id: 'test', getURL: p => 'chrome-extension://test/' + p},
      storage: {
        local: {
          async get(k) {
            const out = {};
            for (const key of [].concat(k)) out[key] = data[key];
            return out;
          },
          async set(o) { Object.assign(data, o); }
        },
        onChanged: {addListener() {}, removeListener() {}}
      }
    }
  };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync(file, 'utf8'), ctx);
  return {ctx, data, requests};
}

(async () => {
  for (const file of ['extension/locale.js', 'locale.js']) {
    const f = load(file, {connection: STALE, sailLanguage: 'en'});
    // Let the sync that runs on load finish, then poll several more times.
    await new Promise(r => setTimeout(r, 20));
    for (let i = 0; i < 4; i++) await vm.runInContext('SailLocale.sync()', f.ctx);
    const staleAsks = f.requests.filter(u => u.startsWith(STALE));
    assert.equal(staleAsks.length, 1, file + ': a refused link was asked ' + staleAsks.length + ' times');

    // A new saved link is asked again, and works.
    f.data.connection = GOOD;
    await vm.runInContext('SailLocale.sync()', f.ctx);
    assert.ok(f.requests.some(u => u === GOOD + 'state'), file + ': the new link was not asked');
  }
  console.log('locale refused-link checks passed');
})().catch(e => { console.error(e); process.exit(1); });
