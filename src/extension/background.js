importScripts('locale.js', 'host-match.js', 'media.js','file-types.js','discover.js','torrent-bg.js');
self.addEventListener('unhandledrejection',e=>SailLocale.report('background rejection',e.reason));
self.addEventListener('error',e=>SailLocale.report('background error',e.error||e.message));
// Browser bytes stay paused as a fallback until Sail has finalized the whole file.
// Durable recovery records + alarms survive Manifest V3 worker suspension.
async function openSailVideo(connection, url, title) {
  const info = await api(connection, 'state');
  if (info.desktop) {
    await api(connection, 'desktop-video', {
      URL: url,
      Title: title || ''
    });
    return;
  }
  await chrome.tabs.create({
    url: connection + '#video=' + encodeURIComponent(url) + '&title=' + encodeURIComponent(title || '')
  });
}
const recordsKey = 'handoffs';
let bypassChain=Promise.resolve();
function toggleOneShot(){const result=bypassChain.then(async()=>{const s=await chrome.storage.local.get('skipNextCapture');const enabled=!s.skipNextCapture;await chrome.storage.local.set({skipNextCapture:enabled});return enabled});bypassChain=result.catch(()=>{});return result}
function consumeOneShot(){const result=bypassChain.then(async()=>{const s=await chrome.storage.local.get('skipNextCapture');if(!s.skipNextCapture)return false;await chrome.storage.local.set({skipNextCapture:false});return true});bypassChain=result.catch(()=>{});return result}
let chain = Promise.resolve();
function serial(fn) {
  chain = chain.then(fn).catch(e => SailLocale.report('background task', e));
  return chain;
}
function call(method, ...args) {
  return new Promise((resolve, reject) => {
    chrome.downloads[method](...args, result => {
      const e = chrome.runtime.lastError;
      if (e) reject(Error(e.message));else resolve(result);
    });
  });
}
async function store() {
  return (await chrome.storage.local.get(recordsKey))[recordsKey] || {};
}
async function write(records) {
  await chrome.storage.local.set({
    handoffs: records
  });
  const active = Object.values(records).filter(r => r.phase !== 'done');
  await chrome.action.setBadgeText({
    text: active.length ? '!' : ''
  });
  await chrome.action.setBadgeBackgroundColor({
    color: '#ddaa55'
  });
}
let sailConnected = null;
// A state request answered with 404 is Sail saying that this saved link is not its link any more: a new
// install makes a new token, so the link the extension kept is refused. Asking it again cannot succeed, so
// the handoff poll stops until a request does succeed or the link is changed. A genuinely wrong token is
// still refused, and nothing here guesses one: the port block is asked by fingerprint only.
let linkRefused = false;
// One failed request is not proof that Sail is gone: a kept-alive connection the server just closed, or a reply
// that took longer than the probe waits for, looks exactly like a disconnection for a moment. The state only
// changes after two real failures in a row, and a timeout never changes it at all.
let probeFailures = 0;
function noteFailure(e) {
  if (e && (e.name === 'TimeoutError' || e.name === 'AbortError')) return;
  probeFailures++;
  if (probeFailures >= 2) setConnected(false);
}
function noteSuccess() {
  probeFailures = 0;
  linkRefused = false;
  setConnected(true);
}
function setConnected(ok) {
  if (sailConnected === ok) return;
  sailConnected = ok;
  SailLocale.log('connection', ok ? 'connected to Sail' : 'not connected to Sail');
  const set = {};
  for (const s of [16, 32, 48, 128]) set[s] = 'icons/' + (ok ? 'on-' : 'off-') + s + '.png';
  chrome.action.setIcon({ path: set }).catch(() => {});
}
async function probeConnection() {
  try {
    const s = await chrome.storage.local.get('connection');
    if (!s.connection) return setConnected(false);
    const r = await fetch(s.connection + 'state', { headers: { 'X-Sail': '1' }, signal: AbortSignal.timeout(8000) });
    if (r.ok) {
      try { const j = await r.json(); chrome.storage.local.set({ torrentCapture: j.torrentCapture !== false }); } catch (e3) {}
      return noteSuccess();
    }
    throw Error('Sail did not accept the saved link');
  } catch (e) {
    // The saved link may point to a port Sail has left. Look for Sail in its port block with the same private link.
    try { if (await sailRediscover()) return noteSuccess(); } catch (e2) {}
    noteFailure(e);
  }
}
SailLocale.log('startup', 'extension started, version ' + chrome.runtime.getManifest().version);
probeConnection();
chrome.storage.onChanged.addListener(c => { if (c.connection) probeConnection(); });
// Two minutes, not one: Sail closes an idle connection after 120 s, and a probe on the same minute as that
// boundary kept meeting the connection the server had just closed.
chrome.alarms.create('sail-probe', { periodInMinutes: 2 });
chrome.alarms.onAlarm.addListener(a => { if (a.name === 'sail-probe') probeConnection(); });
// Request failures are reported into Sail's log. The state poll runs every 1.5 seconds, so a Sail that
// is busy or closing turned one timeout into a stream of identical error lines. Each kind of failure
// for a path is reported at most once a minute; the request itself still fails and is retried as before.
const apiReportAt = new Map();
function reportApiFailure(where, e) {
  const now = Date.now();
  if (now - (apiReportAt.get(where) || 0) < 60000) return;
  apiReportAt.set(where, now);
  SailLocale.report(where, e);
}
async function api(base, path, data, retried) {
  let r;
  try {
    r = await fetch(base + path, {
    method: data ? 'POST' : 'GET',
    headers: {
      'X-Sail': '1',
      'Content-Type': 'application/json'
    },
    body: data ? JSON.stringify(data) : undefined,
    signal: AbortSignal.timeout(10000)
  });
  } catch (e) {
    noteFailure(e);
    reportApiFailure('request ' + path + ' failed', e);
    // One retry on the port where Sail answers now, if it moved inside its block.
    let moved = '';
    try { if (!retried) moved = await sailRediscover(); } catch (e2) {}
    if (moved && typeof moved === 'string' && moved !== base) return api(moved, path, data, true);
    throw e;
  }
  if (!r.ok) {
    const e=Error(await r.text());e.responseReceived=true;
    // Any 404 means this port does not know the saved link: Sail may have moved, or another program now holds the
    // port. A magnet hand-off is a POST on the torrents path, so this must not be limited to the state probes.
    if (r.status === 404) {
      if (path === 'state') linkRefused = true;
      let moved = '';
      try { if (!retried) moved = await sailRediscover(); } catch (e2) {}
      if (moved && typeof moved === 'string' && moved !== base) { if (path === 'state') linkRefused = false; return api(moved, path, data, true); }
    }
    reportApiFailure('request ' + path + ' refused (' + r.status + ')', e);
    throw e;
  }
  noteSuccess();
  return r.json();
}
async function message(text) {
  await chrome.storage.local.set({
    lastOutcome: text
  });
}
async function restartInBrowser(url) {
  // The browser copy was cancelled early so the browser opens nothing while Sail is connected.
  // When Sail does not take the file, the same address is started again once, and Sail skips that one.
  await chrome.storage.local.set({skipNextCapture: true});
  if (typeof updateDriveRule === 'function') await updateDriveRule();
  await call('download', {url});
}
async function start(item) {
  const settings = await chrome.storage.local.get(['connection', 'capture', 'excludedHosts', 'skipNextCapture','fileTypeFilterEnabled','captureFileTypes','captureMinKB']);
  if (!settings.capture || !settings.connection || !/^https?:\/\//i.test(item.finalUrl || item.url)) return;
  if(!SailFileTypes.allowed(settings,item.finalUrl||item.url,item.filename?.split(/[\\/]/).pop(),item.totalBytes>0?item.totalBytes:item.fileSize))return;
  let host = '';
  try {
    host = new URL(item.finalUrl || item.url).hostname.toLowerCase();
  } catch (e) {
    return;
  }
  if (SailHostMatch.excluded(settings.excludedHosts, host) || SailHostMatch.excludedUrl(settings.excludedHosts, item.finalUrl || item.url)) {
    await message(st("Not captured: excluded download-source domain {v0}", {
      v0: host
    }));
    return;
  }
  let records = await store();
  if (records[item.id]) return;
  if (await consumeOneShot()) {
    await message(st("Not captured: one-shot bypass. Browser continues."));
    return;
  }
  const r = {
    browserID: item.id,
    base: settings.connection,
    url: item.finalUrl || item.url,
    requestID: 'browser-' + item.id + '-' + Date.now(),
    phase: 'preparing',
    name: item.filename || item.url,
    notice: st("Captured because direct browser-download handoff is enabled; source {v0}", {
      v0: host
    })
  };
  records[item.id] = r;
  await write(records);
  try {
    await call('pause', item.id);
  } catch (e) {
    r.phase = 'done';
    r.notice = st("Browser finished or could not be paused. No Sail download was started.");
    await message(r.notice);
    await write(records);
    return;
  }
  const current = (await call('search', {
    id: item.id
  }))[0];
  if (!current || current.state !== 'in_progress' || !current.paused) {
    r.phase = 'done';
    r.notice = st("Browser completed first. No Sail duplicate was started.");
    await write(records);
    await message(r.notice);
    return;
  }
  // Use the post-pause snapshot: the initial onCreated URL/name may be provisional.
  let captured;
  try {
    captured = browserHandoffMetadata(current, item);
  } catch (e) {
    await call('resume', item.id);
    r.phase = 'done';
    r.notice = st("Unsupported download handoff. Browser continues.");
    await write(records);
    await message(r.notice);
    return;
  }
  if(!SailFileTypes.allowed(settings,captured.URL,captured.Name)){
   await call('resume',item.id);r.phase='done';r.notice=st('Unsupported download handoff. Browser continues.');await write(records);await message(r.notice);return;
  }
  const finalHost = new URL(captured.URL).hostname.toLowerCase();
  if (SailHostMatch.excluded(settings.excludedHosts, finalHost) || SailHostMatch.excludedUrl(settings.excludedHosts, captured.URL)) {
    await call('resume', item.id);
    r.phase = 'done';
    r.notice = st("Redirected source is excluded. Browser continues.");
    await write(records);
    await message(r.notice);
    return;
  }
  r.url = captured.URL;
  r.name = captured.Name;
  // Some links (for example a Google Drive export) only work with the browser's sign-in. The cookies for this exact
  // address are handed to Sail, which keeps them in memory only and sends them only to this host.
  try {
    if (chrome.cookies && captured.URL.startsWith('https://')) {
      const jar = await chrome.cookies.getAll({url: captured.URL});
      const header = jar.map(c => c.name + '=' + c.value).join('; ');
      if (header && header.length <= 16000) captured.BrowserCookies = header;
    }
  } catch (e) { SailLocale.report('browser cookies', e); }
  // A signed link from a redirect can expire before the download starts. Sail then asks again from the address the browser
  // started with, so it also gets the cookies for that address (memory only, sent only to that exact host).
  try {
    if (chrome.cookies && captured.OriginalURL && captured.OriginalURL !== captured.URL && captured.OriginalURL.startsWith('https://')) {
      const jar = await chrome.cookies.getAll({url: captured.OriginalURL});
      const header = jar.map(c => c.name + '=' + c.value).join('; ');
      if (header && header.length <= 16000) captured.OriginalCookies = header;
    }
  } catch (e) { SailLocale.report('browser original cookies', e); }
  r.metadata = Object.assign({}, captured, {BrowserCookies: undefined, OriginalCookies: undefined});
  let early = false;
  if (sailConnected === true) {
    // Cancel and remove the browser's own download before anything else, so no Save As prompt or download bar stays open.
    try {
      await call('cancel', item.id);
      try { await call('erase', {id: item.id}); } catch (e) {}
      early = true;
      r.cancelledEarly = true;
      await write(records);
      SailLocale.log('handoff', 'browser download ' + item.id + ' cancelled before handoff');
    } catch (e) {
      SailLocale.report('early browser cancel', e);
    }
  }
  try {
    const answer = await api(r.base, 'prepare', {
      ...captured,
      RequestID: r.requestID
    });
    if (!answer.id) throw Error(st("App update required: no transfer ID returned."));
    r.jobID = answer.id;
    r.phase = "waiting";
    r.notice = st("Browser paused. Review destination and choose Start now or Schedule in Sail. No bytes are downloaded by Sail before confirmation.");
    await write(records);
    // Sail accepted the file, so the browser's own download is cancelled and removed at once: the file opens only in
    // Sail. The address is kept as a direct handoff, so "Return to browser" still starts a fresh browser download.
    try {
      await directLocked(async () => {
        const saved = await chrome.storage.local.get('directHandoffs');
        const ds = saved.directHandoffs || {};
        ds[r.requestID] = {requestID: r.requestID, base: r.base, url: captured.URL, original: captured.OriginalURL, id: answer.id, phase: 'waiting'};
        await chrome.storage.local.set({directHandoffs: ds});
      });
      if (!early) {
        await call('cancel', item.id);
        try { await call('erase', {id: item.id}); } catch (e) {}
      }
      r.phase = 'done';
      r.notice = st("Direct link accepted for review in Sail. Browser download has not started.");
      await write(records);
    } catch (e) {
      // The browser copy could not be cancelled: it stays paused and the older recovery path below applies.
      SailLocale.report('browser download cancel', e);
    }
    await message(r.notice);
  } catch (e) {
    // A rejected API response is safe to resume. An uncertain transport response is not:
    // the request might already have been accepted. Keep paused for explicit recovery.
    try {
      const s = await api(r.base, 'state');
      const j = (s.state.Jobs || []).find(j => j.RequestID === r.requestID);
      if (j) {
        r.jobID = j.ID;
        r.phase = "waiting";
        r.notice = st("Recovered an accepted Sail transfer.");
      } else {
        if (early) await restartInBrowser(captured.URL);
        else await call('resume', item.id);
        r.phase = 'done';
        r.notice = st("Sail rejected the handoff. Browser resumed. {v0}", {
          v0: e.message
        });
      }
    } catch (checkError) {
      if (early) {
        try { await restartInBrowser(captured.URL); r.phase = 'done'; r.notice = st("Sail rejected the handoff. Browser resumed. {v0}", {v0: checkError.message}); } catch (e2) { r.phase = 'attention'; r.notice = String(e2.message || e2); }
        await write(records);
        await message(r.notice);
        return;
      }
      r.phase = 'attention';
      r.notice = st("Cannot verify whether Sail accepted the file. Browser stays paused to avoid duplicates. Restart/reconnect Sail, or check both download lists before choosing where to resume.");
    }
    await write(records);
    await message(r.notice);
  }
}
async function check() {
  // A refused link is not asked again every 1.5 s: that only fills the log with 404s and can never succeed.
  if (linkRefused) return;
  await checkDirectHandoffs();
  const records = await store();
  for (const r of Object.values(records)) {
    if (r.phase === 'done') continue;
    if (r.phase === 'preparing') {
      // A worker restart interrupted setup before a durable acceptance result.
      try {
        const s = await api(r.base, 'state');
        const j = (s.state.Jobs || []).find(j => j.RequestID === r.requestID);
        if (j) {
          r.jobID = j.ID;
          r.phase = "waiting";
        } else if (r.cancelledEarly) {
          try { await restartInBrowser(r.url); r.phase = 'done'; r.notice = st("Setup interrupted before Sail accepted it. Browser resumed."); } catch (e) { r.phase = 'attention'; r.notice = st("Setup interrupted. Browser may be paused. Check both lists before resuming."); }
        } else {
          const b = (await call('search', {
            id: r.browserID
          }))[0];
          if (b && b.paused) await call('resume', r.browserID);
          r.phase = 'done';
          r.notice = st("Setup interrupted before Sail accepted it. Browser resumed.");
        }
      } catch (e) {
        r.phase = 'attention';
        r.notice = st("Setup interrupted. Browser may be paused. Check both lists before resuming.");
      }
      continue;
    }
    try {
      const s = await api(r.base, 'state');
      const j = (s.state.Jobs || []).find(j => j.ID === r.jobID || j.RequestID === r.requestID);
      if (!j) {
        r.phase = 'attention';
        r.notice = st("Sail transfer not found. Browser kept paused; inspect before resuming.");
        continue;
      }
      r.jobID = j.ID;
      const b = (await call('search', {
        id: r.browserID
      }))[0];
      if (j.Status === "complete") {
        if (b && b.state === "complete") {
          r.phase = 'done';
          r.notice = st("Both transfers completed. Duplicate possible: inspect both folders. Sail: {v0} / {v1}", {
            v0: j.Folder || s.state.Folder,
            v1: j.Name
          });
        } else if (b && b.state === 'in_progress') {
          try {
            await call('cancel', r.browserID);
            r.phase = 'done';
            r.notice = st("Downloaded by Sail: {v0} / {v1}. Browser transfer canceled only after Sail completed.", {
              v0: j.Folder || s.state.Folder,
              v1: j.Name
            });
          } catch (e) {
            r.phase = 'attention';
            r.notice = st("Sail completed; browser cancellation failed. Leave browser copy paused and inspect: {v0}", {
              v0: j.Name
            });
          }
        } else {
          r.phase = 'done';
          r.notice = st("Sail completed: {v0} / {v1}", {
            v0: j.Folder || s.state.Folder,
            v1: j.Name
          });
        }
        await message(r.notice);
      } else if (j.Status === "canceled" && j.Decision === 'cancel' && !j.Running) {
        if (b && b.state === 'in_progress') await call('cancel', r.browserID);
        r.phase = 'done';
        r.notice = st("Canceled by you. Browser fallback canceled too; no automatic download resumes.");
        await message(r.notice);
      } else if (j.Status === "canceled" && j.Decision === 'browser' && !j.Running) {
        if (b && b.state === 'in_progress' && b.paused) {
          await call('resume', r.browserID);
          r.phase = 'done';
          r.notice = st("Returned to browser at your request.");
        } else if (b && b.state === 'in_progress') {
          r.phase = 'done';
          r.notice = st("Browser is already running.");
        } else {
          r.phase = 'attention';
          r.notice = st("Original browser transfer is unavailable. Check the browser download list before restarting.");
        }
        await message(r.notice);
      } else if ((j.Status === "error" || j.Status === "canceled") && !j.Running) {
        r.phase = 'attention';
        r.notice = st("Sail stopped. Browser fallback remains paused. Retry in Sail, cancel, or choose Return to browser. {v0}", {
          v0: j.Error || ''
        });
        await message(r.notice);
      } else {
        r.phase = "waiting";
        r.notice = j.Status === 'pending' ? st("Browser paused. Awaiting your review in Sail. Choose Start now, Schedule or Cancel.") : j.Status === 'queued' ? st("Browser paused. Sail is queued{v0}", {
          v0: s.state.QueuePaused ? ' because the queue is held. Choose Start queue in Sail.' : '. Another transfer may be running.'
        }) : j.Status === 'scheduled' ? st("Browser paused. Scheduled for {v0}. Keep Sail open.", {
          v0: new Date(j.ScheduledAt * 1000).toLocaleString()
        }) : st("Browser paused as fallback. Sail: {v0} {v1} bytes.", {
          v0: j.Status,
          v1: j.Done
        });
      }
    } catch (e) {
      r.phase = 'attention';
      r.notice = st("Sail status unavailable. Browser kept paused to avoid duplicate/lost transfer. Check Sail and reconnect before resuming.");
      await message(r.notice);
    }
  }
  await write(records);
}
chrome.runtime.onMessage.addListener((msg, sender, respond) => {
  if(msg.type==='sail-toggle-one-shot'){if(sender.id!==chrome.runtime.id||sender.url!==chrome.runtime.getURL('popup.html'))return;toggleOneShot().then(enabled=>respond({ok:true,enabled})).catch(e=>respond({ok:false,error:e.message}));return true;}
  if(msg.type==='sail-capture-labels'){respond({accepted:SailLocale.message(st('Direct link accepted for review in Sail. Browser download has not started.')),missing:SailLocale.message(st('Download no longer exists')),pending:SailLocale.message(st(' Inspect Sail before retrying. The last request may have been accepted.')),failed:SailLocale.message(st('Cannot connect. Start Sail and paste the new link. ')),fallback:SailLocale.message(st('Return to browser')),close:SailLocale.message(st('Close'))});return;}

  if (msg.type === 'direct-preflight') {
    serial(()=>directPreflight(msg, sender).then(respond).catch(e => respond({
      ok: false,
      error: e.message
    })));
    return true;
  }
  if (msg.type === 'video-page') {
    chrome.storage.local.get('connection').then(s => {
      if (!s.connection) throw Error(st("Pair Sail first."));
      return openSailVideo(s.connection, msg.url, (sender.tab?.title || msg.title || '').slice(0, 200));
    }).then(() => respond({
      ok: true
    })).catch(e => respond({
      ok: false,
      error: e.message
    }));
    return true;
  }
  if (msg.type === 'send') {
    chrome.storage.local.get('connection').then(s => api(s.connection, 'prepare', {
      URL: msg.url,
      Name: msg.name || '',
      RequestID: msg.requestID || ''
    })).then(() => respond({
      ok: true
    })).catch(e => respond({
      ok: false,
      error: e.message
    }));
    return true;
  }
  if (msg.type === 'check') {
    serial(async()=>{await resumeDirectRecovery();await check()}).then(() => respond({
      ok: true
    }));
    return true;
  }
  if (msg.type === 'reconnect') {
    serial(async () => {
      const s = await chrome.storage.local.get('connection');
      const records = await store();
      for (const r of Object.values(records)) {
        if (r.phase !== 'done') r.base = s.connection;
      }
      await write(records);
      await resumeDirectRecovery(s.connection);
      await check();
    }).then(() => respond({
      ok: true
    }));
    return true;
  }
});
// Chromium browsers hold the download in held-capture.js. Any browser without onDeterminingFilename keeps the
// older paused handoff.
if (!chrome.downloads.onDeterminingFilename) chrome.downloads.onCreated.addListener(item => serial(() => start(item)));
else importScripts('held-capture.js');
chrome.alarms.create('sail-handoff-check', {
  periodInMinutes: 0.5
});
chrome.alarms.onAlarm.addListener(a => {
  if (a.name === 'sail-handoff-check') serial(check);
});
setInterval(() => serial(check), 1500);
serial(check);
let directChain=Promise.resolve();
function directLocked(fn){const result=directChain.then(fn);directChain=result.catch(()=>{});return result}
function directPreflight(msg,sender){return directLocked(()=>directPreflightUnlocked(msg,sender))}
async function directPreflightUnlocked(msg, sender) {
  if (!sender.tab || !/^https?:/.test(sender.url || sender.tab.url || '')) throw Error(st("Open a normal web page first."));
  const u = new URL(msg.url);
  if (!['http:', 'https:'].includes(u.protocol) || u.username || u.password) throw Error(st("Not a supported direct link."));
  const cfg = await chrome.storage.local.get(['connection', 'capture', 'excludedHosts', 'skipNextCapture','fileTypeFilterEnabled','captureFileTypes','captureMinKB']);
  if (!cfg.capture || !cfg.connection) return {
    ok: false,
    skipped: true
  };
  if (SailHostMatch.excluded(cfg.excludedHosts, u.hostname) || SailHostMatch.excludedUrl(cfg.excludedHosts, u.href)) return {
    ok: false,
    skipped: true
  };
  if(!SailFileTypes.allowed(cfg,u.href,msg.name))return {ok:false,skipped:true};
  if (await consumeOneShot()) {
    return {
      ok: false,
      skipped: true
    };
  }
  const requestID = msg.requestID;
  if (typeof requestID !== 'string' || !/^link-[a-z0-9-]{8,100}$/i.test(requestID)) throw Error(st("Invalid request."));
  return submitDirectIntent(cfg,u,String(msg.name||'').slice(0,160),requestID,sender.tab.url||sender.url||'',!!(sender.tab&&sender.tab.incognito));
}
// The site's sign-in cookies for this exact address, so Sail can fetch a protected link. Kept in memory by Sail and sent only to
// that site. Cookies marked SameSite=Strict are left out unless the page that held the link is on the same site.
async function linkCookieHeader(u,referrer,incognito){
  if(u.protocol!=='https:')return '';
  try{
    if(typeof cookieHeaderForCapture==='function')return await cookieHeaderForCapture(u.href,undefined,referrer,!!incognito);
    if(!chrome.cookies)return '';
    const details={url:u.href};
    if(incognito){const stores=await chrome.cookies.getAllCookieStores();const s=stores.find(x=>x.incognito);if(!s)return '';details.storeId=s.id}
    let sameSite=false;try{const a=new URL(referrer);sameSite=a.protocol===u.protocol&&a.hostname===u.hostname}catch{}
    const jar=(await chrome.cookies.getAll(details)).filter(c=>sameSite||c.sameSite!=='strict');
    return jar.map(c=>c.name?c.name+'='+c.value:c.value).join('; ');
  }catch{return ''}
}
async function submitDirectIntent(cfg,u,name,requestID,referrer,incognito){
  // Persist intent before the request. A lost response must not offer a
  // browser fallback while an accepted Sail job may still own the download.
  const saved = await chrome.storage.local.get('directHandoffs');
  const ds = saved.directHandoffs || {};
  const prior=ds[requestID];
  if(prior&&prior.url!==u.href)return {ok:false,pending:true};
  const record={...prior,requestID,base:cfg.connection,url:u.href,id:prior?.id||'',phase:'preparing'};
  ds[requestID]=record;
  await chrome.storage.local.set({directHandoffs:ds});
  try {
    const body={URL:u.href,Name:name,RequestID:requestID,Referrer:referrer};
    const cookies=await linkCookieHeader(u,referrer,incognito);
    if(cookies&&cookies.length<=16000)body.BrowserCookies=cookies;
    const answer=await api(cfg.connection,'prepare',body);
    if(!answer.id)throw Error('Missing transfer identity');
    record.id=answer.id;record.phase='waiting';
  }catch(e){
    let verifiedAbsent=false;try {const current=await api(cfg.connection,'state');const j=(current.state.Jobs||[]).find(j=>j.RequestID===requestID);if(j){record.id=j.ID;record.phase='waiting'}else verifiedAbsent=true}catch{}
    if(e.responseReceived&&verifiedAbsent&&prior?.id){record.phase='missing';record.absences=3;const current=(await chrome.storage.local.get('directHandoffs')).directHandoffs||{};current[requestID]=record;await chrome.storage.local.set({directHandoffs:current});return {ok:false,pending:true,missing:true}}
    if(e.responseReceived&&verifiedAbsent&&!prior?.id){const current=(await chrome.storage.local.get('directHandoffs')).directHandoffs||{};delete current[requestID];await chrome.storage.local.set({directHandoffs:current});return {ok:false,rejected:true}}
  }
  const latest=(await chrome.storage.local.get('directHandoffs')).directHandoffs||{};
  latest[requestID]=record;
  await chrome.storage.local.set({directHandoffs:latest});
  if(!record.id){await message(st(' Inspect Sail before retrying. The last request may have been accepted.'));return {ok:false,pending:true}}
  await message(st('Direct link accepted for review in Sail. Browser download has not started.'));
  return {ok:true,id:record.id};
}

function checkDirectHandoffs(){return directLocked(checkDirectHandoffsUnlocked)}
async function checkDirectHandoffsUnlocked() {
  const saved = await chrome.storage.local.get('directHandoffs');
  const ds = saved.directHandoffs || {};
  for (const [id, r] of Object.entries(ds)) {
    if(r.phase==='unresolved'||r.phase==='missing'||r.retryAfter>Date.now())continue;
    try {
      const s = await api(r.base, 'state');
      const j = (s.state.Jobs || []).find(j => r.id ? j.ID===r.id : r.requestID ? j.RequestID===r.requestID : j.ID===id);
      if (!j) {r.misses=0;r.absences=(r.absences||0)+1;if(r.absences>=3){if(r.id){r.phase='missing';r.retryAfter=0}else r.phase='unresolved'}continue;}
      r.misses=0;r.absences=0;r.retryAfter=0;r.id=j.ID;r.phase='waiting';
      if (j.Status === "canceled" && j.Decision === 'browser' && !j.Running) {
        await chrome.storage.local.set({
          skipNextCapture: true
        });
        if(typeof updateDriveRule==='function')await updateDriveRule();
        await call('download', {
          // The address the browser started with gives a fresh redirect; a signed link from before may have expired.
          url: r.original || r.url,
          saveAs: true
        });
        delete ds[id];
        await message(j.AutoBrowserFallback ? st("The site did not let Sail download this file, so it was handed back to the browser. Sail will skip this download.") : st("Returned to browser at your request. Sail will skip this download."));
      } else if (j.Status === "complete" || j.Decision === 'cancel') {
        delete ds[id];
      }
    } catch (e) {
      r.absences=0;r.misses=(r.misses||0)+1;if(r.misses>=3){if(r.id){r.phase="attention";r.retryAfter=Date.now()+Math.min(60000,5000*Math.pow(2,Math.min(r.misses-3,4)))}else r.phase="unresolved"}
      await message(st("Direct-link review status unavailable. Open Sail and reconnect; no browser download was started."));
    }
  }
  await chrome.storage.local.set({
    directHandoffs: ds
  });
}

// Browser metadata is a source hint, not engine progress or a successful transfer.
function browserHandoffMetadata(current, initial) {
  const candidate = current.finalUrl || current.url || initial.finalUrl || initial.url;
  const u = new URL(candidate);
  if (!['http:', 'https:'].includes(u.protocol) || u.username || u.password) throw Error(st("Unsupported browser download URL."));
  const name = String(current.filename || initial.filename || '').split(/[\\/]/).pop();
  const total = current.totalBytes;
  return {
    URL: u.href,
    OriginalURL: initial.url || u.href,
    Referrer: String(current.referrer || initial.referrer || ''),
    Name: name,
    BrowserMIME: String(current.mime || initial.mime || '').slice(0, 200),
    BrowserTotal: Number.isSafeInteger(total) && total >= 0 ? total : -1
  };
}

importScripts('drive-early.js');

function resumeDirectRecovery(base){return directLocked(async()=>{const ds=(await chrome.storage.local.get("directHandoffs")).directHandoffs||{};for(const r of Object.values(ds)){if(base)r.base=base;r.retryAfter=0;r.misses=0;r.absences=0;if(r.phase==="unresolved"||r.phase==="missing"){r.phase="preparing";r.misses=0}}await chrome.storage.local.set({directHandoffs:ds})})}

importScripts('context-menus.js');
