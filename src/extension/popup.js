var conn = document.getElementById('connection'),
  capture = document.getElementById('capture'),
  statusEl = document.getElementById('status');
let popupBusy=false,popupInitialized=false,popupSavedLanguage=null,popupSnapshot=null;
async function popupSaved(){const s=await chrome.storage.local.get(['connection','capture','autoMedia','excludedHosts','sailLanguage','fileTypeFilterEnabled','captureFileTypes','captureMinKB','hiddenMenus','preventKeys']);popupSnapshot={connection:s.connection||'',capture:!!s.capture,autoMedia:!!s.autoMedia,excludedHosts:s.excludedHosts||[],sailLanguage:s.sailLanguage||SailLocale.language,fileTypeFilterEnabled:!!s.fileTypeFilterEnabled,captureFileTypes:s.captureFileTypes??SailFileTypes.standard,captureMinKB:Number(s.captureMinKB)>0?Math.floor(Number(s.captureMinKB)):0,hiddenMenus:SailFileTypes.menuIds.filter(x=>(s.hiddenMenus||[]).includes(x)),preventKeys:SailFileTypes.skipKeys(s)};for(const [k,id] of Object.entries(SailFileTypes.keyBoxes))document.getElementById(k).checked=popupSnapshot.preventKeys.includes(id);for(const [k,id] of Object.entries(SailFileTypes.menuBoxes))document.getElementById(k).checked=!popupSnapshot.hiddenMenus.includes(id);popupSavedLanguage=popupSnapshot.sailLanguage;conn.value=s.connection||'';capture.checked=!!s.capture;document.getElementById('autoMedia').checked=!!s.autoMedia;document.getElementById('excludedHosts').value=(s.excludedHosts||[]).join('\n');document.getElementById('fileTypeFilterEnabled').checked=!!s.fileTypeFilterEnabled;document.getElementById('captureFileTypes').value=s.captureFileTypes??SailFileTypes.standard;document.getElementById('captureMinKB').value=popupSnapshot.captureMinKB;const select=document.getElementById('sail-language');if(select){delete select.dataset.staged;select.value=s.sailLanguage||SailLocale.language;}}
async function popupTransaction(fn){if(popupBusy||!popupInitialized)return;popupBusy=true;const controls=[...document.querySelectorAll('button,input,textarea,select')],disabled=controls.map(n=>n.disabled);controls.forEach(n=>n.disabled=true);try{await fn()}catch(e){statusEl.textContent=SailLocale.errorText(e.message)}finally{popupBusy=false;controls.forEach((n,i)=>n.disabled=disabled[i])}}
async function applyPopup(){
 let hosts;try{hosts=SailFileTypes.parseHosts(document.getElementById('excludedHosts').value)}catch{throw Error(st('Use hostnames or hostname/path, maximum 100.'))}
 let u;const value=conn.value.trim();if(value){try{u=new URL(value);if(u.protocol!=='http:'||u.hostname!=='127.0.0.1'||!/^\/([a-f0-9]{48})\/$/.test(u.pathname)||!u.port||u.search||u.hash)throw Error()}catch{throw Error(st('Paste the exact local connection URL copied from Sail.'))}}
 if(capture.checked&&!u)throw Error(st('Paste the exact local connection URL copied from Sail.'));
 const language=document.getElementById('sail-language')?.value||SailLocale.language;
 const draft={connection:u?.href||'',capture:capture.checked,autoMedia:document.getElementById('autoMedia').checked,excludedHosts:[...new Set(hosts)],sailLanguage:language,fileTypeFilterEnabled:document.getElementById('fileTypeFilterEnabled').checked,captureFileTypes:SailFileTypes.parse(document.getElementById('captureFileTypes').value).join(' '),captureMinKB:Math.max(0,Math.min(10485760,Math.floor(Number(document.getElementById('captureMinKB').value)||0))),hiddenMenus:SailFileTypes.menuIds.filter(id=>!document.getElementById(Object.keys(SailFileTypes.menuBoxes).find(k=>SailFileTypes.menuBoxes[k]===id)).checked),preventKeys:SailFileTypes.keyIds.filter(id=>document.getElementById(Object.keys(SailFileTypes.keyBoxes).find(k=>SailFileTypes.keyBoxes[k]===id)).checked)};
 const latest=await chrome.storage.local.get(Object.keys(draft));const patch={};
 for(const key of Object.keys(draft))if(JSON.stringify(draft[key])!==JSON.stringify(popupSnapshot[key])){
  const current=key==='connection'?(latest[key]||''):key==='capture'||key==='autoMedia'||key==='fileTypeFilterEnabled'?!!latest[key]:key==='excludedHosts'?(latest[key]||[]):key==='preventKeys'?SailFileTypes.skipKeys(latest):key==='hiddenMenus'?SailFileTypes.menuIds.filter(x=>(latest[key]||[]).includes(x)):key==='captureFileTypes'?(latest[key]??SailFileTypes.standard):key==='captureMinKB'?(Number(latest[key])>0?Math.floor(Number(latest[key])):0):(latest[key]||'en');
  if(JSON.stringify(current)!==JSON.stringify(popupSnapshot[key])&&JSON.stringify(current)!==JSON.stringify(draft[key]))throw Error(st('Settings changed in another window. Cancel to reload saved values before applying.'));
  patch[key]=draft[key];
 }
 let info;if(u&&(patch.connection!==undefined||patch.capture===true)){const response=await fetch(u.href+'state',{headers:{'X-Sail':'1'}});if(!response.ok)throw Error(st('Sail did not accept this connection.'));info=await response.json()}
 // Commit local choices first. A failed language sync must not prevent disabling
 // capture or saving exclusions while the app is offline.
 const languageChanged=patch.sailLanguage!==undefined;delete patch.sailLanguage;
 await chrome.storage.local.set(patch);
 let languageFailed=false;
 if(languageChanged){try{if(u){const r=await fetch(u.href+'language',{method:'POST',headers:{'X-Sail':'1','Content-Type':'application/json'},body:JSON.stringify({Language:language})});if(!r.ok)throw Error()};await chrome.storage.local.set({sailLanguage:language});await SailLocale.load(language)}catch{languageFailed=true}}
 const stillStaged=languageFailed?language:null;await popupSaved();
 if(stillStaged){const select=document.getElementById('sail-language');select.value=stillStaged;select.dataset.staged='1'}
 chrome.runtime.sendMessage({type:'reconnect'});
 statusEl.textContent=languageFailed?st('Language could not be synchronized. Other settings were saved; retry the language change when Sail is available.'):info?(info.unlocked?st('Connected. Direct video buttons are enabled.'):st('Connected, but this guest copy needs an invitation first.')):st('Settings saved.');

}
document.getElementById('save').onclick=()=>popupTransaction(applyPopup);
document.getElementById('popupDefault').onclick=()=>popupTransaction(async()=>{capture.checked=false;document.getElementById('autoMedia').checked=false;document.getElementById('excludedHosts').value='';document.getElementById('fileTypeFilterEnabled').checked=false;document.getElementById('captureFileTypes').value=SailFileTypes.standard;document.getElementById('captureMinKB').value=0;for(const k of [...Object.keys(SailFileTypes.menuBoxes),...Object.keys(SailFileTypes.keyBoxes)])document.getElementById(k).checked=true});
document.getElementById('popupCancel').onclick=()=>popupTransaction(popupSaved);
document.querySelectorAll('#save,#popupDefault,#popupCancel,#saveExclusions,#excludeSite,input,textarea,select').forEach(n=>n.disabled=true);popupSaved().then(()=>{popupInitialized=true;document.querySelectorAll('#save,#popupDefault,#popupCancel,#saveExclusions,#excludeSite,input,textarea,select').forEach(n=>n.disabled=false)}).catch(e=>{statusEl.textContent=SailLocale.errorText(e.message)});
async function showTransfers() {
  const s = await chrome.storage.local.get(['lastOutcome', 'handoffs', 'directHandoffs']);
  document.getElementById('outcome').textContent = SailLocale.message(s.lastOutcome) || st("No browser handoff yet.");
  const div = document.getElementById('transfers');
  div.textContent = '';
  if(Object.values(s.directHandoffs||{}).some(r=>r.phase==='unresolved')){const p=document.createElement('p');p.textContent=st(' Inspect Sail before retrying. The last request may have been accepted.');div.appendChild(p)}
  if(Object.values(s.directHandoffs||{}).some(r=>r.phase==='missing')){const p=document.createElement('p');p.textContent=st('Download no longer exists');div.appendChild(p)}
  Object.values(s.handoffs || {}).slice(-6).reverse().forEach(r => {
    const p = document.createElement('p');
    p.style.borderTop = '1px solid #52616a';
    p.style.paddingTop = '10px';
    p.textContent = SailLocale.message(r.notice) || r.phase;
    div.appendChild(p);
  });
}
document.getElementById('recheck').onclick = () => chrome.runtime.sendMessage({
  type: 'check'
}, () => showTransfers());
showTransfers();
setInterval(showTransfers, 1500);
document.getElementById('videoPage').onclick = () => chrome.tabs.query({
  active: true,
  currentWindow: true
}, tabs => {
  const tab = tabs[0];
  if (!tab || !/^https?:/.test(tab.url || '')) {
    statusEl.textContent = st("Open a video watch page first.");
    return;
  }
  chrome.runtime.sendMessage({
    type: 'video-page',
    url: tab.url,
    title: tab.title
  }, r => {
    if (!r || !r.ok) statusEl.textContent = r && r.error || st("Could not open Sail");else statusEl.textContent = st("Choose qualities in the Sail tab that opened.");
  });
});
function mediaSend(msg) {
  return new Promise(resolve => chrome.runtime.sendMessage(msg, r => resolve(r || {
    ok: false,
    error: chrome.runtime.lastError?.message || st("Extension unavailable")
  })));
}
async function activeMediaTab() {
  return (await chrome.tabs.query({
    active: true,
    currentWindow: true
  }))[0];
}
async function refreshMedia() {
  const tab = await activeMediaTab(),
    r = await mediaSend({
      type: 'media-list',tabID:tab?.id
    }),
    box = document.getElementById('mediaItems');
  box.textContent = '';
  if (!r.ok) {
    document.getElementById('mediaStatus').textContent = r.error;
    return;
  }
  const s = r.state;
  if (!s || !tab || s.tabID !== tab.id) {
    document.getElementById('mediaStatus').textContent = st("Not capturing this tab.");
    return;
  }
  document.getElementById('mediaStatus').textContent = st("Capturing this tab. {v0} candidates, expires in {v1} min.", {
    v0: s.items.length,
    v1: Math.max(1, Math.ceil((s.expires - Date.now()) / 60000))
  });
  for (const item of s.items) {
    const p = document.createElement('p');
    p.textContent = st(item.kind) + ' · ' + item.label;
    const b = document.createElement('button');
    b.textContent = st("Open qualities in Sail");
    b.onclick = async () => {
      const r = await mediaSend({
        type: 'media-open',
        tabID: tab.id,
        id: item.id
      });
      if (!r.ok) document.getElementById('mediaStatus').textContent = r.error;
    };
    p.appendChild(document.createElement('br'));
    p.appendChild(b);
    box.appendChild(p);
  }
}
let mediaTargetTab = null;
activeMediaTab().then(t => mediaTargetTab = t);
document.getElementById('armMedia').onclick = async () => {
  try {
    const t = mediaTargetTab;
    if (!t) throw Error(st("Open the extension again on the video tab."));
    const r = await mediaSend({
      type: 'media-arm',
      tabID: t.id
    });
    if (!r.ok) throw Error(r.error);
    await refreshMedia();
  } catch (e) {
    document.getElementById('mediaStatus').textContent = e.message;
  }
};
document.getElementById('stopMedia').onclick = async () => {
  await mediaSend({
    type: 'media-stop',tabID:mediaTargetTab?.id
  });
  await refreshMedia();
};
refreshMedia();
setInterval(refreshMedia, 1500);
document.getElementById('rescanMedia').onclick = async () => {
  const r = await mediaSend({
    type: 'media-rescan',
    tabID: mediaTargetTab?.id
  });
  if (!r.ok) document.getElementById('mediaStatus').textContent = r.error;else setTimeout(refreshMedia, 250);
};
document.getElementById('openGrabber').onclick = async () => {
  const tab = await activeMediaTab();
  if (!tab || !/^https?:/.test(tab.url || '')) {
    statusEl.textContent = st("Open a public source page first.");
    return;
  }
  await chrome.tabs.create({
    url: chrome.runtime.getURL('grabber.html') + '#' + tab.id
  });
};
document.getElementById('saveExclusions').onclick=()=>popupTransaction(applyPopup);
document.getElementById('excludeSite').onclick = async () => {
 if(popupBusy||!popupInitialized)return;
  const tab = await activeMediaTab();
 if(popupBusy)return;
  try {
    const u = new URL(tab.url);
    if (!['https:', 'http:'].includes(u.protocol)) throw Error();
    const hosts=[...new Set([...document.getElementById('excludedHosts').value.split(/\s+/).filter(Boolean),u.hostname.toLowerCase()])];
 document.getElementById('excludedHosts').value=hosts.join('\n');
 statusEl.textContent=st('Changes staged. Apply to save.');
  } catch (e) {
    statusEl.textContent = st("Open a normal website first.");
  }
};
document.getElementById('skipNext').onclick = async () => {
 const button=document.getElementById('skipNext');button.disabled=true;
 try{const result=await chrome.runtime.sendMessage({type:'sail-toggle-one-shot'});if(!result?.ok)throw Error(result?.error||st('Cannot connect. Start Sail and paste the new link. '));statusEl.textContent=result.enabled?st('Next eligible browser download will stay in browser.'):st('One-shot bypass canceled.')}catch(e){statusEl.textContent=SailLocale.errorText(e.message)}finally{button.disabled=false}
};
document.addEventListener("sail-language", () => {
 statusEl.textContent='';
  showTransfers();
  refreshMedia();
});
