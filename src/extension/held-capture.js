// Held capture (Chrome, Edge, Brave and other Chromium browsers).
// downloads.onDeterminingFilename fires after the response headers and before the browser's Save As window.
// Returning true keeps the browser waiting until suggest() is called. So the file is offered to Sail first:
// if Sail accepts it, the browser download is cancelled and erased before suggest() runs and no window ever opens;
// if Sail is not connected or refuses, suggest() lets the browser download as usual.

// What the browser sent for each recent request (method, referring page, cookies). The downloads API does not
// report these. Kept for one minute.
const sentRequests = new Map();
function rememberSent(d) {
  const h = n => (d.requestHeaders || []).find(x => x.name.toLowerCase() === n)?.value;
  const now = Date.now();
  sentRequests.delete(d.url);
  sentRequests.set(d.url, {method: d.method, referer: h('referer'), origin: h('origin'), cookie: h('cookie'), at: now});
  if (sentRequests.size > 300) for (const [k, v] of sentRequests) { if (now - v.at > 60000 || sentRequests.size > 220) sentRequests.delete(k); else break; }
}
try {
  const extra = chrome.webRequest.OnSendHeadersOptions && chrome.webRequest.OnSendHeadersOptions.EXTRA_HEADERS;
  chrome.webRequest.onSendHeaders.addListener(rememberSent, {urls: ['http://*/*', 'https://*/*'], types: ['main_frame', 'sub_frame', 'xmlhttprequest', 'other', 'object', 'media']}, extra ? ['requestHeaders', extra] : ['requestHeaders']);
} catch (e) { SailLocale.report('request tracking', e); }
function sentFor(url) {
  const r = sentRequests.get(url);
  return r && Date.now() - r.at < 60000 ? r : undefined;
}
function mergeCookieHeaders(sent, store) {
  const out = [], names = new Set();
  for (const part of String(sent || '').split(';')) { const p = part.trim(); if (!p) continue; names.add(p.split('=')[0]); out.push(p); }
  for (const part of String(store || '').split(';')) { const p = part.trim(); if (!p) continue; const n = p.split('=')[0]; if (!names.has(n)) { names.add(n); out.push(p); } }
  return out.join('; ');
}
// A page can start a download on its own. Cookies marked SameSite=Strict are added from the store only when the
// browser itself would have sent them: when the download began on the same site.
async function cookieHeaderForCapture(url, sent, referer, incognito) {
  let fromStore = '';
  try {
    if (!chrome.cookies) return mergeCookieHeaders(sent, '');
    const details = {url};
    if (incognito) {
      const stores = await chrome.cookies.getAllCookieStores();
      const s = stores.find(x => x.incognito) || stores.find(x => x.id === '1');
      if (!s) return mergeCookieHeaders(sent, '');
      details.storeId = s.id;
    }
    let jar = await chrome.cookies.getAll(details);
    let sameSite = false;
    try { const a = new URL(referer), b = new URL(url); sameSite = a.protocol === b.protocol && a.hostname === b.hostname; } catch (e) {}
    if (!(sent === undefined && sameSite)) jar = jar.filter(c => c.sameSite !== 'strict');
    fromStore = jar.map((c, i) => ({c, i})).sort((x, y) => (y.c.path || '').length - (x.c.path || '').length || x.i - y.i).map(({c}) => c.name ? c.name + '=' + c.value : c.value).join('; ');
  } catch (e) { SailLocale.report('browser cookies', e); }
  return mergeCookieHeaders(sent, fromStore);
}

// Resolves true only when Sail accepted the file. Never throws.
async function offerToSail(item) {
  try {
    if (item.byExtensionId && item.byExtensionId === chrome.runtime.id) return false;
    const settings = await chrome.storage.local.get(['connection', 'capture', 'excludedHosts', 'skipNextCapture', 'fileTypeFilterEnabled', 'captureFileTypes', 'captureMinKB']);
    const target = item.finalUrl || item.url;
    if (!settings.capture || !settings.connection || !/^https?:\/\//i.test(target) || !/^https?:\/\//i.test(item.url)) return false;
    const name = String(item.filename || '').split(/[\\/]/).pop();
    if (!SailFileTypes.allowed(settings, target, name, item.totalBytes > 0 ? item.totalBytes : item.fileSize)) return false;
    let host;
    try { host = new URL(target).hostname.toLowerCase(); } catch (e) { return false; }
    if (SailHostMatch.excluded(settings.excludedHosts, host) || SailHostMatch.excludedUrl(settings.excludedHosts, target)) return false;
    const seen = sentFor(item.url) || sentFor(target);
    // Only a plain GET can be repeated by Sail. A form post or another method stays in the browser.
    if (seen && seen.method && seen.method.toUpperCase() !== 'GET') return false;
    if (await consumeOneShot()) { await message(st("Not captured: one-shot bypass. Browser continues.")); return false; }
    const records = await store();
    if (records[item.id]) return false;
    let captured;
    try { captured = browserHandoffMetadata(item, item); } catch (e) { return false; }
    const referer = (seen && seen.referer) || item.referrer || '';
    if (referer) captured.Referrer = referer;
    if (captured.URL.startsWith('https://')) {
      // Cookies are taken per address: what the browser sent to this exact address, never another host's.
      const finalSeen = sentFor(captured.URL);
      const header = await cookieHeaderForCapture(captured.URL, finalSeen && finalSeen.cookie, referer, !!item.incognito);
      if (header && header.length <= 16000) captured.BrowserCookies = header;
    }
    // The address after redirects can be a signed link that expires. Sail asks again from the address the browser started
    // with when the site refuses it, so it also gets the cookies for that address (memory only, sent only to that host).
    if (captured.OriginalURL && captured.OriginalURL !== captured.URL && captured.OriginalURL.startsWith('https://')) {
      const origSeen = sentFor(captured.OriginalURL);
      const oheader = await cookieHeaderForCapture(captured.OriginalURL, origSeen && origSeen.cookie, referer, !!item.incognito);
      if (oheader && oheader.length <= 16000) captured.OriginalCookies = oheader;
    }
    const r = {browserID: item.id, base: settings.connection, url: captured.URL, name: captured.Name || item.url, requestID: 'browser-' + item.id + '-' + Date.now(), phase: 'preparing', held: true, notice: ''};
    records[item.id] = r;
    await write(records);
    let answer;
    try {
      answer = await api(r.base, 'prepare', Object.assign({}, captured, {RequestID: r.requestID}));
    } catch (e) {
      // Sail did not answer: confirm nothing was created, then let the browser keep the file.
      try {
        const s = await api(r.base, 'state');
        const j = (s.state.Jobs || []).find(j => j.RequestID === r.requestID);
        if (j) answer = {id: j.ID};
      } catch (e2) {}
      if (!answer) {
        r.phase = 'done'; r.cancelledEarly = false;
        r.notice = st("Sail rejected the handoff. Browser resumed. {v0}", {v0: e.message});
        await write(records); await message(r.notice);
        return false;
      }
    }
    if (!answer || !answer.id) { r.phase = 'done'; r.cancelledEarly = false; await write(records); return false; }
    r.jobID = answer.id;
    await directLocked(async () => {
      const saved = await chrome.storage.local.get('directHandoffs');
      const ds = saved.directHandoffs || {};
      ds[r.requestID] = {requestID: r.requestID, base: r.base, url: captured.URL, original: captured.OriginalURL, id: answer.id, phase: 'waiting'};
      await chrome.storage.local.set({directHandoffs: ds});
    });
    r.phase = 'done';
    r.notice = st("Direct link accepted for review in Sail. Browser download has not started.");
    await write(records);
    await message(r.notice);
    return true;
  } catch (e) {
    SailLocale.report('held capture', e);
    return false;
  }
}

chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  let released = false;
  const release = () => { if (released) return; released = true; try { suggest(); } catch (e) {} };
  // The browser never waits longer than this for Sail.
  const timer = setTimeout(release, 15000);
  serial(async () => {
    const accepted = await offerToSail(item);
    if (accepted) {
      try { await call('cancel', item.id); } catch (e) {}
      try { await call('erase', {id: item.id}); } catch (e) {}
      SailLocale.log('handoff', 'browser download ' + item.id + ' handed to Sail before any browser window');
    }
    clearTimeout(timer);
    release();
  });
  return true;
});
