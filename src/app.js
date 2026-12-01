'use strict';

const el = id => document.getElementById(id),
  base = location.pathname;
const speedLimitDrafts = new Map();
const propertyDrafts = new Map();
const retryDrafts=new Map();
const queueSettingsDrafts=new Map();
const recurringSettingsDrafts=new Map();
const recurringOpen=new Map();
const editTokens=new Map();
function editToken(key){if(!editTokens.has(key))editTokens.set(key,state.settingsTokens?.[key]);return editTokens.get(key)}
function resetEditToken(key){editTokens.set(key,state.settingsTokens?.[key])}

const jobSettingsBusy=new Set();
async function jobSettingsTransaction(id,root,fn){if(jobSettingsBusy.has(id))return;for(const n of root.querySelectorAll(root.classList.contains('properties-panel')?'textarea,input:not([data-download-focus^=replacement-])':root.tagName==='ARTICLE'?':scope > input:not([type=datetime-local])':'input,select,textarea'))if(!n.checkValidity()){n.reportValidity();return}jobSettingsBusy.add(id);const controls=[...root.querySelectorAll('button,input,select,textarea')],disabled=controls.map(n=>n.disabled);controls.forEach(n=>n.disabled=true);try{await fn()}finally{jobSettingsBusy.delete(id);controls.forEach((n,i)=>n.disabled=disabled[i]);await refresh()}}
function latestJob(id){return state.state.Jobs.find(j=>j.ID===id)}
let state = null,
  reviewID = '',
  auxKind = '',
  auxID = '',
  lastVideo = '';
const hash = new URLSearchParams(location.hash.slice(1));
for (const k of ['preflight', 'progress', 'quality', 'complete', 'playlistdone']) if (hash.has(k)) {
  auxKind = k;
  auxID = hash.get(k);
  document.body.classList.add('aux');
}
if (auxKind === 'quality') {
  // Without this the video window is an empty white page until the first status reply arrives.
  const wait = document.getElementById('auxContent');
  if (wait) {
    const h = document.createElement('h1'), p = document.createElement('p');
    h.setAttribute('data-i18n', 'Preparing video options');
    h.textContent = 'Preparing video options';
    p.className = 'muted';
    p.setAttribute('data-i18n', 'Sail is reading the video address and listing the available qualities. This can take a few seconds.');
    p.textContent = 'Sail is reading the video address and listing the available qualities. This can take a few seconds.';
    wait.replaceChildren(h, p);
  }
}
if (auxKind) {
  // Tell Sail this window's page loaded, and show any script error on the window instead of leaving it blank.
  const report = (route, extra) => fetch(location.pathname + route, {
    method: 'POST',
    headers: {'X-Sail': '1', 'Content-Type': 'application/json'},
    body: JSON.stringify(Object.assign({Kind: auxKind, ID: auxID}, extra || {}))
  }).catch(() => {});
  const showFailure = (message) => {
    report('view-error', {Message: String(message || '')});
    const box = document.getElementById('auxContent');
    if (!box || box.dataset.failed) return;
    box.dataset.failed = '1';
    const h = document.createElement('h1'), p = document.createElement('p'), d = document.createElement('p');
    h.setAttribute('data-i18n', 'This window could not load');
    h.textContent = 'This window could not load';
    p.className = 'muted';
    p.setAttribute('data-i18n', 'Close this window and try again. Details were saved to the Sail log (Settings, Diagnostics).');
    p.textContent = 'Close this window and try again. Details were saved to the Sail log (Settings, Diagnostics).';
    d.className = 'muted';
    d.dir = 'ltr';
    d.textContent = String(message || '').slice(0, 300);
    box.replaceChildren(h, p, d);
    if (window.SailLocale && SailLocale.translateStatic) try { SailLocale.translateStatic(box); } catch (e) {}
  };
  window.addEventListener('error', e => showFailure(e.message + (e.filename ? ' (' + e.filename.split('/').pop() + ':' + e.lineno + ')' : '')));
  window.addEventListener('unhandledrejection', e => showFailure(e.reason && e.reason.message ? e.reason.message : e.reason));
  report('view-loaded', {Details: (() => { try { const cs = getComputedStyle(document.body), box = document.getElementById('auxContent'); return JSON.stringify({theme: document.documentElement.dataset.theme || '', bg: cs.backgroundColor, color: cs.color, w: innerWidth, h: innerHeight, dpr: devicePixelRatio, text: box ? box.innerText.length : -1, ua: navigator.userAgent.replace(/^Mozilla\/5.0 /, '')}); } catch (e) { return String(e); } })()});
}
function toast(s, bad = false) {
  const t = el('toast');
  t.textContent = s;
  t.style.background = bad ? '#f9d9df' : '#deeee6';
  t.style.display = 'block';
  clearTimeout(t.timer);
  t.timer = setTimeout(() => t.style.display = 'none', 6500);
}
async function api(path, data) {
  const r = await fetch(base + path, {
    method: data ? 'POST' : 'GET',
    headers: {
      'X-Sail': '1',
      'Content-Type': 'application/json'
    },
    body: data ? JSON.stringify(data) : undefined
  });
  if (!r.ok) throw Error(await r.text());
  return r.json();
}
// Removing downloads: the user chooses between removing only the list entries and also deleting the files Sail made for them.
function chooseRemoval() {
  return new Promise(resolve => {
    const d = el('removeDialog');
    let answer = null;
    const done = v => { answer = v; d.close(); };
    el('removeListOnly').onclick = () => done('list');
    el('removeWithFiles').onclick = () => done('files');
    el('removeCancel').onclick = () => done(null);
    d.onclose = () => resolve(answer);
    d.showModal();
  });
}
async function removeDownloads(ids, listAction) {
  if (!ids.length) return false;
  const choice = await chooseRemoval();
  if (!choice) return false;
  if (choice === 'list') { await listAction(); return true; }
  if (!confirm(st('Delete the files of {v0} download(s) from your disk? Sail deletes only the finished file it saved for each one and its own partial and temporary files, only in their download folders. Files Sail did not create, files that changed since the download and files kept for review stay. Deleted files cannot be restored by Sail.', { v0: ids.length }))) return false;
  const r = await action('remove-with-files', { IDs: ids });
  if (r) toast(r.Kept ? st('Removed {v0} entries. Deleted {v1} files. Kept {v2} items that Sail did not create, that changed, or that were kept for review.', { v0: r.Entries, v1: r.Deleted, v2: r.Kept }) : st('Removed {v0} entries. Deleted {v1} files.', { v0: r.Entries, v1: r.Deleted }));
  return !!r;
}
async function action(path, data) {
  try {
    const r = await api(path, data);
    await refresh();
    return r;
  } catch (e) {
    toast(SailLocale.errorText(e.message), true);
    return null;
  }
}
// Leaving a tab clears what was typed or fetched there and not yet used. Started downloads, saved settings and running
// operations are never touched. Form tabs return to their empty start; settings tabs return to their saved values.
let currentTabId='downloads';
const tabFormFields={
  downloads:['downloadSearch','downloadSearchTarget','downloadStatus','downloadQueue','downloadCategory','downloadType'],
  queues:['queueName','queueFolder','queueConcurrent'],
  new:['url','name','dlLogin'],
  media:['videoURL','videoName','videoStart','videoEnd','playlistURL','plMode','plQuality','plFolder','plSubfolder','plNumber'],
  batch:['batchInput','rangeTemplate','rangeKind','rangeFrom','rangeTo','rangePadding','advancedBatchInput','advancedBatchFolder','advancedBatchLogin','urlExportScope']
};
const tabSavedFields={settings:['folder','scanEnabled'],storage:['temporaryFolder','preserveServerDate'],downloadProxy:['downloadProxyMode'],userAgent:['manualUserAgent'],theme:['themeChoice']};
const tabInitial={};
function tabSnapshot(){for(const [t,ids] of Object.entries(tabFormFields))for(const id of ids){const n=el(id);if(n)tabInitial[id]=n.type==='checkbox'?n.checked:n.value}}
function resetLeftTab(t){
  for(const id of tabFormFields[t]||[]){
    const n=el(id);if(!n||!(id in tabInitial))continue;
    if(n.disabled&&(t==='batch'||t==='media'))continue;
    if(n.type==='checkbox')n.checked=tabInitial[id];else n.value=tabInitial[id];
    n.dispatchEvent(new Event('input',{bubbles:true}));n.dispatchEvent(new Event('change',{bubbles:true}));
  }
  if(t==='media'){
    videoInspection=null;
    for(const id of ['qualityButtons','manifestResults'])el(id).replaceChildren();
    for(const id of ['videoStatus','nameSource','playlistStatus'])el(id).textContent='';
    playlistState=null;el('playlistBody').hidden=true;el('playlistList').replaceChildren();
    if(!playlistBusy)el('playlistProgress').replaceChildren();
  }
  if(t==='batch'){
    el('batchList').textContent='';el('batchAdd').disabled=true;
    if(!el('advancedBatchCancel').disabled)el('advancedBatchCancel').click();
  }
  if(t==='new'&&typeof el('url').oninput==='function')el('url').oninput();
  let reload=false;
  for(const id of tabSavedFields[t]||[]){const n=el(id);if(n&&n.dataset.loaded){delete n.dataset.loaded;reload=true}}
  if(t==='downloadProxy'){for(const id of ['proxyLoginUser','proxyLoginPass'])if(el(id))el(id).value=''}
  if(reload&&typeof refresh==='function')refresh();
}
const SETTINGS_GROUP=['settings','theme','toolbar','appearance','storage','categories','downloadProxy','downloadQuota','userAgent'];
function tab(id) {
  if(id!==currentTabId){const left=currentTabId;currentTabId=id;try{resetLeftTab(left)}catch(e){}}
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === id));
  document.querySelectorAll('[data-tab]').forEach(b => b.classList.toggle('active', b.dataset.tab === id));
  const inSettings=SETTINGS_GROUP.includes(id);
  document.querySelector('nav [data-tab="settings"]')?.classList.toggle('active',inSettings);
  document.querySelector('main')?.classList.toggle('settings-mode',inSettings);
  if(el('settingsNav'))el('settingsNav').hidden=!inSettings;
  if (id === 'help') el('helpFrame').src = base + 'help';
  if (id === 'developer' && typeof loadLogView === 'function') loadLogView();
}
document.querySelectorAll('[data-tab]').forEach(b => b.onclick = () => tab(b.dataset.tab));
el('newButton').onclick = () => tab('new');
function text(tag, cls, value) {
  const n = document.createElement(tag);
  n.className = cls;
  n.textContent = value;
  return n;
}
function size(n) {
  if (n < 0) return st("Unknown size");
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < 4) {
    n /= 1024;
    i++;
  }
  return '\u2066' + n.toFixed(i ? 1 : 0) + ' ' + units[i] + '\u2069';
}
function statusLabel(status) {
  const labels = {
    stopped:st("Paused"),
    waiting:st("Queued"),
    connecting:st("Connecting"),
    pending: st("Awaiting review"),
    queued: st("Queued"),
    scheduled: st("Scheduled"),
    downloading: st("Downloading"),
    finalizing: st("Finalizing file"),
    paused: st("Paused"),
    complete: st("Complete"),
    error: st("Failed"),
    canceled: st("Canceled")
  };
  return labels[status] || status;
}
function button(box, label, fn, cls = '') {
  const b = text('button', cls, label);
  b.onclick = fn;
  box.append(b);
  return b;
}
function joinedPath(j) {
  const folder = j.Folder || state.state.Folder;
  const separator = state.platform?.startsWith('windows/') ? '\\' : '/';
  return folder.replace(/[\\/]$/, '') + separator + j.Name;
}
function fileTypeIcon(j) {
  const ext = (j.Name.split('.').pop() || '').toLowerCase();
  const kind = j.IsVideo ? (j.AudioOnly ? 'audio' : 'video') : /^(zip|rar|7z|gz|xz|bz2|tar|iso|cab)$/.test(ext) ? 'archive' : /^(mp4|mkv|webm|mov|avi|flv|wmv|m4v|ts)$/.test(ext) ? 'video' : /^(mp3|m4a|wav|flac|ogg|opus|aac|wma)$/.test(ext) ? 'audio' : /^(exe|msi|apk|dmg|deb|appimage)$/.test(ext) ? 'app' : /^(pdf|doc|docx|xls|xlsx|ppt|pptx|txt|epub|odt|rtf|csv)$/.test(ext) ? 'doc' : /^(jpg|jpeg|png|gif|webp|bmp|svg|ico|tif|tiff)$/.test(ext) ? 'image' : 'file';
  const paths = {
    archive: '<path d="M6 3h8l4 4v14H6z"/><path d="M12 3v3M12 8v2M12 12v2"/><rect x="10" y="15" width="4" height="3" rx="1"/>',
    video: '<rect x="3" y="5" width="18" height="14" rx="3"/><path d="M10 9.5v5l4.5-2.5z" fill="currentColor"/>',
    audio: '<path d="M9 18V6l10-2v12"/><circle cx="7" cy="18" r="2.5"/><circle cx="17" cy="16" r="2.5"/>',
    app: '<rect x="4" y="4" width="16" height="16" rx="3"/><path d="M8 12l3 3 5-6"/>',
    doc: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4M9 12h6M9 16h6"/>',
    image: '<rect x="3" y="5" width="18" height="14" rx="3"/><circle cx="9" cy="10" r="1.6"/><path d="M4 18l5-5 4 4 3-3 4 4"/>',
    file: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/>'
  };
  const wrap = document.createElement('span');
  wrap.className = 'file-icon';
  wrap.setAttribute('aria-hidden', 'true');
  wrap.dataset.kind = kind;
  wrap.innerHTML = '<svg viewBox="0 0 24 24" width="40" height="40" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">' + paths[kind] + '</svg>';
  return wrap;
}
function sizeOrEstimate(j) {
  return j.Total > 0 ? size(j.Total) : j.VideoEstimate > 0 ? '~' + size(j.VideoEstimate) : st('Size unknown');
}
function fileAppearance(j) {
  const ext = (j.Name.split('.').pop() || '').toLowerCase();
  const archive = /^(zip|rar|7z|gz|xz|bz2|tar|iso)$/.test(ext);
  const video = /^(mp4|mkv|webm|mov)$/.test(ext) || j.IsVideo;
  const audio = /^(mp3|m4a|wav|flac|ogg|opus)$/.test(ext);
  const kind = archive ? st('Archives & apps') : video ? st('Video') : audio ? st('Audio') : st('File');
  const badge = text('span', 'file-type', ext ? ext.toUpperCase() : st('File'));
  badge.title = st('File type inferred from filename');
  badge.setAttribute('aria-hidden', 'true');
  const info = text('div', 'file-summary', '');
  const label = text('span', '', kind + ' · ' + (j.Total >= 0 ? size(j.Total) : j.VideoEstimate > 0 ? '~' + size(j.VideoEstimate) : st('Unknown size')));
  info.append(fileTypeIcon(j), badge, label);
  return info;
}
function renderJob(j, box, aux = false) {
  const div = text('article', 'job', ''),
    head = text('div', 'row', '');
  head.append(text('div', 'filename', j.Name), text('span', 'pill', statusLabel(j.Status)+(j.BatchHeld?' · '+st('Batch held until explicit queue start'):'')));
  div.append(head);
  div.append(fileAppearance(j));
  if (j.BrowserMetadata && (j.BrowserMetadata.URL || j.BrowserMetadata.MIME) && auxKind !== 'complete') {
    const hint = j.BrowserMetadata;
    div.append(text('p', 'meta', st('Browser metadata') + ': ' + (hint.MIME || st('File')) + ' · ' + (hint.TotalBytes >= 0 ? size(hint.TotalBytes) : st('Unknown size')) + ' · ' + st('Reported by browser; not verified by Sail')));
  }
  const track = text('div', 'track', ''),
    fill = text('div', 'fill', '');
  fill.style.width = (j.Total > 0 ? Math.min(100, j.Done / j.Total * 100) : j.Status === 'complete' ? 100 : 0) + '%';
  track.setAttribute('role','progressbar');track.setAttribute('aria-label',st('Download progress'));track.setAttribute('aria-valuemin','0');track.setAttribute('aria-valuemax','100');if(j.Total>0||j.Status==='complete')track.setAttribute('aria-valuenow',String(j.Status==='complete'?100:Math.min(100,j.Done/j.Total*100)));
  track.append(fill);
  div.append(track);
  if(auxKind!=='complete'){
    const summary=text('div','meta',''),source=text('span','',j.Source==='Browser handoff'?st('Browser handoff'):'Sail');
    const bytes=text('bdi','',size(j.Done)+' / '+(j.TotalEstimated?st('About '):'')+size(j.Total));bytes.dir='ltr';
    summary.append(source,document.createTextNode(' · '),bytes);
    if(j.Running&&j.Status!=='finalizing'){const speed=text('bdi','',(j.IsVideo||j.Dynamic)&&!j.SpeedKnown?st('Speed unavailable'):size(j.Speed)+'/s');speed.dir='ltr';summary.append(document.createTextNode(' · '),speed);if(j.DynamicNetwork)summary.append(document.createTextNode(' · '+st('Active connections: {v0} of {v1} slots',{v0:j.DynamicNetwork.Active,v1:j.DynamicNetwork.Slots})));else if(!j.IsVideo&&j.Connections)summary.append(document.createTextNode(' · '+st('Active connections: {v0} of {v1} slots',{v0:(j.Segments||[]).filter(c=>c.Status==='downloading').length,v1:j.Connections})))}
    div.append(summary);
  }
  if (auxKind !== 'complete') {
    div.append(text('div','meta',st('Queue')+': '+queueName(state.state.Queues?.find(q=>q.ID===j.QueueID))));
    const destination=text('div','meta code',joinedPath(j));destination.dir='ltr';div.append(destination);
  }
  if (j.Status === 'scheduled') div.append(text('p', 'notice', st("Starts at {v0} while Sail is open.", {
    v0: new Date(j.ScheduledAt * 1000).toLocaleString(SailLocale.language)
  })));
  if (j.IsVideo && j.Running) div.append(text('p', 'meta', (SailLocale.errorText(j.VideoStage) || st("Preparing media")) + (j.ETA >= 0 ? st(" · Current stream ETA {v0} seconds", {
    v0: j.ETA
  }) : '')));
  if (j.Total > 0 && auxKind !== 'complete') div.append(text('p', 'meta', (j.Done / j.Total * 100).toFixed(1) + '%' + (j.Running && j.Speed > 0 ? st(" · Estimated time left {v0} seconds", {
    v0: Math.max(0, Math.ceil((j.Total - j.Done) / j.Speed))
  }) : '')));
  if (aux && auxKind !== 'complete') {
    const details = text('details', 'panel', '');
    details.open=connectionDetailsOpen;details.addEventListener('toggle',()=>connectionDetailsOpen=details.open);
    details.append(text('summary', '', st('Connection details')));
    if(j.DynamicNetwork)details.append(text('p','meta',st('Active connections: {v0} of {v1} slots',{v0:j.DynamicNetwork.Active,v1:j.DynamicNetwork.Slots})));if(!j.IsVideo)details.append(text('p','meta',st('Resume support')+': '+st(j.ResumeEvidence==='validated'?'Validated byte ranges':j.ResumeEvidence==='restart'?'Restart may be required':'Not yet verified')));
    if(j.Segments?.length>1)details.append(text('p','meta',st('The blue map shows fixed byte ranges, not simulated or dynamically reassigned connections.')));
    if(j.Segments?.length>1){
      const map=text('div','segment-map','');map.dir='ltr';map.setAttribute('aria-label',st('Connection details'));
      for(const c of j.Segments){const part=text('div','segment-map-part',''),done=text('div','segment-map-fill','');part.style.flex=String(Math.max(1,c.Total));done.style.width=(c.Total>0?Math.min(100,c.Done/c.Total*100):0)+'%';part.title=st('Connection {v0} · {v1}',{v0:c.Index,v1:statusLabel(c.Status)})+' · '+size(c.Done)+' / '+size(c.Total);part.append(done);map.append(part)}details.append(map);
    }

    if (j.Segments?.length) {
      for (const c of j.Segments) {
        const r = text('div', 'job', st("Connection {v0} · {v1}", {
          v0: c.Index,
          v1: statusLabel(c.Status)
        }));
        const segmentRow = text('div', 'meta', '');
        segmentRow.style.display = 'flex';
        segmentRow.style.gap = '8px';
        segmentRow.style.flexWrap = 'wrap';
        const range = document.createElement('bdi');
        range.dir = 'ltr';
        range.textContent = c.Start + '–' + c.End;
        const counters = document.createElement('bdi');
        counters.dir = 'ltr';
        counters.textContent = size(c.Done) + ' / ' + size(c.Total) + ' · ' + size(c.Speed) + '/s';
        segmentRow.append(range, counters);
        r.append(segmentRow);
        const partTrack=text('div','track segment-track',''),partFill=text('div','fill segment-fill','');
        const segmentBytes=j.SegmentCount>1?c.Done:Math.max(0,c.Done-c.Start);
        const segmentTotal=j.SegmentCount>1?c.Total:(c.End>=c.Start?c.End-c.Start+1:-1);
        const partPercent=segmentTotal>0?Math.min(100,segmentBytes/segmentTotal*100):c.Status==='complete'?100:0;
        partFill.style.width=partPercent+'%';partTrack.setAttribute('role','progressbar');partTrack.setAttribute('aria-label',st('Connection {v0} · {v1}',{v0:c.Index,v1:statusLabel(c.Status)}));partTrack.setAttribute('aria-valuemin','0');partTrack.setAttribute('aria-valuemax','100');if(segmentTotal>0)partTrack.setAttribute('aria-valuenow',String(partPercent));partTrack.append(partFill);r.append(partTrack);
        details.append(r);
      }
    } else details.append(text('p', 'muted', j.IsVideo ? st("The video tool does not report per-connection telemetry. No simulated connections are shown.") : j.Running ? st("Single-stream transfer. Detailed range telemetry is available only for segmented downloads.") : st("No active network connections.")));
    div.append(details);
  }
  if(!propertyDrafts.has(j.ID))resetEditToken('job-properties:'+j.ID);if(!speedLimitDrafts.has(j.ID))resetEditToken('job-speed-limit:'+j.ID);if(!retryDrafts.has(j.ID))resetEditToken('job-retry-policy:'+j.ID);
  const properties=text('details','panel',''),pd=propertyDrafts.get(j.ID)||{description:j.Description||'',referrer:j.Referrer||'',url:j.URL,open:false};properties.open=pd.open;properties.classList.add('properties-panel');
  properties.append(text('summary','',st('Download properties')));
  const description=document.createElement('textarea');description.value=pd.description;description.maxLength=4096;description.setAttribute('aria-label',st('Description'));description.dataset.downloadFocus='description-'+j.ID;
  const referrer=document.createElement('input');referrer.type='url';referrer.value=pd.referrer;referrer.setAttribute('aria-label',st('Referring page'));referrer.dataset.downloadFocus='referrer-'+j.ID;
  const replacement=document.createElement('input');replacement.type='url';replacement.value=pd.url;replacement.setAttribute('aria-label',st('Replacement download address'));replacement.dataset.downloadFocus='replacement-'+j.ID;
  const rememberProperties=()=>{description.setCustomValidity(new TextEncoder().encode(description.value).length>4096?st('Description must be at most 4096 UTF-8 bytes.'): '');pd.description=description.value;pd.referrer=referrer.value;pd.url=replacement.value;pd.open=properties.open;propertyDrafts.set(j.ID,pd)};
  description.oninput=referrer.oninput=replacement.oninput=rememberProperties;properties.addEventListener('toggle',rememberProperties);
  properties.append(text('label','',st('Description')),description,text('label','',st('Referring page')),referrer);
  properties.append(text('p','meta',st('The full referring page URL is sent to the download source and video-tool servers, including its query. Leave it empty to omit this header. Initial video inspection does not use this setting.')));
 const propertyActions=text('div','actions','');button(propertyActions,st('Apply'),()=>jobSettingsTransaction(j.ID,properties,async()=>{if(new TextEncoder().encode(description.value).length>4096){description.setCustomValidity(st('Description must be at most 4096 UTF-8 bytes.'));description.reportValidity();return}if(!referrer.validity.valid){referrer.reportValidity();return}const r=await action('job-properties',{ExpectedSettingsToken:editToken('job-properties:'+j.ID),ID:j.ID,Description:description.value,Referrer:referrer.value});if(r){resetEditToken('job-properties:'+j.ID);propertyDrafts.delete(j.ID);await refresh()}}));
 button(propertyActions,st('Default'),()=>{description.value='';referrer.value='';rememberProperties()});button(propertyActions,st('Cancel'),()=>{resetEditToken('job-properties:'+j.ID);const saved=latestJob(j.ID);description.value=saved?.Description||'';referrer.value=saved?.Referrer||'';replacement.value=saved?.URL||j.URL;rememberProperties()});
  if(j.Referrer){button(propertyActions,st('Open referring page'),()=>{const u=new URL(j.Referrer);if(['http:','https:'].includes(u.protocol))window.open(u.href,'_blank','noopener,noreferrer')})}properties.append(propertyActions);
  if(!j.IsVideo&&['paused','error'].includes(j.Status)&&!j.Running){properties.append(text('label','',st('Replacement download address')),replacement,text('p','meta',st('Checking a replacement reads the remote file again and compares all saved bytes. Existing partial files stay in place. This does not start the download.')));const replaceActions=text('div','actions','');button(replaceActions,st('Verify and replace address'),async()=>{if(!replacement.validity.valid||!replacement.value){replacement.reportValidity();return}if(!confirm(st('Read the replacement link to verify saved bytes? This uses network data and may take time.')))return;const r=await action('replace-address',{ID:j.ID,URL:replacement.value});if(r){propertyDrafts.delete(j.ID);await refresh()}});properties.append(replaceActions)}
  if(!j.IsVideo&&!j.Running){const mirrors=document.createElement('textarea');mirrors.rows=3;mirrors.value=(j.Mirrors||[]).join('\n');mirrors.setAttribute('aria-label',st('Mirror addresses, one per line'));properties.append(text('label','',st('Mirror addresses, one per line')),mirrors,text('p','meta',st('If the download fails, Sail tries these addresses in order. A mirror is used only when it serves a file of the same size and version.')));const mirrorActions=text('div','actions','');button(mirrorActions,st('Save mirrors'),async()=>{const r=await action('job-mirrors',{ID:j.ID,MirrorList:mirrors.value.split('\n').map(x=>x.trim()).filter(Boolean)});if(r)await refresh()});properties.append(mirrorActions)}
  div.append(properties);
  if (!['complete','canceled'].includes(j.Status)) {
    const policy=text('details','panel','');policy.open=!!speedLimitDrafts.get(j.ID)?.open;
    policy.append(text('summary','',st('Per-download speed limit')));
    const draft=speedLimitDrafts.get(j.ID)||{mode:j.SpeedLimitOverride==null?'inherit':'override',value:j.SpeedLimitOverride==null?'0':String(j.SpeedLimitOverride/1024),open:false};
    const mode=document.createElement('select');mode.setAttribute('aria-label',st('Speed limit mode'));mode.add(new Option(st('Use global limit'),'inherit'));mode.add(new Option(st('Custom limit'),'override'));mode.value=draft.mode;mode.dataset.downloadFocus='speed-mode-'+j.ID;
    const input=document.createElement('input');input.type='number';input.min='0';input.step='1';input.value=draft.value;input.disabled=mode.value==='inherit';input.setAttribute('aria-label',st('Speed limit, KB/s'));input.dataset.downloadFocus='speed-value-'+j.ID;
    const remember=()=>{draft.mode=mode.value;draft.value=input.value;draft.open=policy.open;speedLimitDrafts.set(j.ID,draft)};
    policy.addEventListener('toggle',remember);mode.onchange=()=>{input.disabled=mode.value==='inherit';remember()};input.oninput=remember;
    policy.append(mode,text('label','',st('Speed limit, KB/s')),input,text('p','meta',st('0 means unlimited. Direct-file changes apply while running. Pause a video before changing its limit.')));
    const controls=text('div','actions','');const save=button(controls,st('Apply'),()=>jobSettingsTransaction(j.ID,policy,async()=>{if(mode.value==='override'&&(!input.validity.valid||input.value.trim()==='')){input.reportValidity();return}const r=await action('job-speed-limit',{ExpectedSettingsToken:editToken('job-speed-limit:'+j.ID),ID:j.ID,SpeedLimitOverride:mode.value==='inherit'?null:Math.round(Number(input.value)*1024)});if(r){resetEditToken('job-speed-limit:'+j.ID);speedLimitDrafts.delete(j.ID);await refresh()}}));button(controls,st('Default'),()=>{mode.value='inherit';input.value='0';input.disabled=true;remember()});button(controls,st('Cancel'),()=>{resetEditToken('job-speed-limit:'+j.ID);const saved=latestJob(j.ID);mode.value=saved?.SpeedLimitOverride==null?'inherit':'override';input.value=String((saved?.SpeedLimitOverride||0)/1024);input.disabled=mode.value==='inherit';remember()});save.disabled=!!(j.IsVideo&&j.Running);policy.append(controls);div.append(policy);
  }
  if(!j.IsVideo&&!['complete','canceled'].includes(j.Status)){
    const rd=retryDrafts.get(j.ID)||{max:j.RetryPolicy?.MaxRetries||0,delay:j.RetryPolicy?.DelaySeconds||30,open:false};
    const rp=text('details','panel','');rp.open=rd.open;rp.append(text('summary','',st('Automatic retry')));
    const max=document.createElement('input');max.type='number';max.min='0';max.max='20';max.value=rd.max;max.setAttribute('aria-label',st('Maximum retries (0 disables)'));max.dataset.downloadFocus='retry-max-'+j.ID;
    const delay=document.createElement('input');delay.type='number';delay.min='5';delay.max='86400';delay.value=rd.delay;delay.setAttribute('aria-label',st('Initial retry delay, seconds'));delay.dataset.downloadFocus='retry-delay-'+j.ID;
    const rememberRetry=()=>{rd.max=max.value;rd.delay=delay.value;rd.open=rp.open;retryDrafts.set(j.ID,rd)};max.oninput=rememberRetry;delay.oninput=rememberRetry;rp.addEventListener('toggle',rememberRetry);
    rp.append(text('label','',st('Maximum retries (0 disables)')),max,text('label','',st('Initial retry delay, seconds')),delay,text('p','meta',st('Opt-in direct files only. Retries timeout, incomplete response and HTTP 502/503/504, within the same queue. No retry for sign-in, denial, changed files or disk errors. Delay doubles up to one hour.')));
    const rr=text('div','actions','');const rs=button(rr,st('Apply'),()=>jobSettingsTransaction(j.ID,rp,async()=>{if(!max.validity.valid||!delay.validity.valid||!max.value||!delay.value){max.reportValidity();delay.reportValidity();return}const r=await action('job-retry-policy',{ExpectedSettingsToken:editToken('job-retry-policy:'+j.ID),ID:j.ID,RetryPolicy:{MaxRetries:Number(max.value),DelaySeconds:Number(delay.value)}});if(r){resetEditToken('job-retry-policy:'+j.ID);retryDrafts.delete(j.ID);await refresh()}}));button(rr,st('Default'),()=>{max.value='0';delay.value='30';rememberRetry()});button(rr,st('Cancel'),()=>{resetEditToken('job-retry-policy:'+j.ID);const saved=latestJob(j.ID);max.value=String(saved?.RetryPolicy?.MaxRetries||0);delay.value=String(saved?.RetryPolicy?.DelaySeconds||30);rememberRetry()});rs.disabled=!!j.Running;rp.append(rr);div.append(rp);
    if(j.RetryAt)div.append(text('p','notice',st('Retry waiting for queue at')+': '+new Date(j.RetryAt*1000).toLocaleString(SailLocale.language)));
  }
  renderSyncControls(div,j);
  if (j.Error) div.append(text('p', 'error', SailLocale.errorText(j.Error)));
  if (j.Status === 'complete' && !j.Running) {const pr=text('div','actions','');const pb=button(pr,st('Pack into ZIP'),async()=>{pb.disabled=true;try{await action('pack-file',{ID:j.ID});await refresh()}finally{pb.disabled=j.PackResult==='running'}});pb.disabled=j.PackResult==='running';div.append(pr)}
  if (j.PackResult) div.append(text('p', j.PackResult === 'done' ? 'meta' : 'notice', j.PackResult === 'running' ? st('Packing the file…') : j.PackResult === 'done' ? st('ZIP created: {v0}', { v0: j.PackName }) : st('The file could not be packed. The original file was not changed. See the Developer page for details.')));
  if (state.state.ConvertEnabled && j.Status === 'complete' && !j.Running) {const cr=text('div','actions','');const sel=document.createElement('select');sel.setAttribute('aria-label',st('Convert to'));for(const f of ['mp3','m4a','wav','flac','ogg','mp4','webm','jpg','png','webp','gif']){const o=document.createElement('option');o.value=f;o.textContent=f.toUpperCase();sel.append(o)}cr.append(sel);const cb=button(cr,st('Convert'),async()=>{cb.disabled=true;try{await action('convert-file',{ID:j.ID,ConvertTarget:sel.value});await refresh()}finally{cb.disabled=false}});cb.disabled=j.ConvertResult==='running';div.append(cr);const sr=text('div','actions','');const lim=document.createElement('input');lim.type='number';lim.min='1';lim.step='1';lim.placeholder=st('Limit (MB)');lim.setAttribute('aria-label',st('Limit (MB)'));sr.append(lim);const sb=button(sr,st('Make smaller'),async()=>{if(!lim.value){lim.focus();return}sb.disabled=true;try{await action('shrink-file',{ID:j.ID,ShrinkMB:Math.floor(Number(lim.value))});await refresh()}finally{sb.disabled=j.ConvertResult==='running'}});sb.disabled=j.ConvertResult==='running';div.append(sr)}
  if (j.ConvertResult) div.append(text('p', j.ConvertResult === 'done' ? 'meta' : 'notice', j.ConvertResult === 'running' ? st('Converting the file…') : j.ConvertResult === 'done' ? st('Converted to {v0}.', { v0: j.ConvertName }) : j.ConvertResult === 'toosmall' ? st('The size limit is too small for this file, or the result stayed over the limit. Nothing was kept.') : j.ConvertResult === 'missing' ? st('FFmpeg is not installed, so the file could not be converted.') : st('The conversion failed. The original file was not changed. See the Developer page for details.')));
  if (j.HashVerdict) div.append(text('p', j.HashVerdict === 'match' ? 'meta' : j.HashVerdict === 'running' ? 'meta' : 'notice', j.HashVerdict === 'running' ? st('Checking the file against its SHA-256…') : j.HashVerdict === 'match' ? st('The file matches its SHA-256.') : j.HashVerdict === 'mismatch' ? st('The file does not match its SHA-256. Download it again.') : st('The SHA-256 check could not be done.')));
  if (j.ScanResult) div.append(text('p', j.ScanResult === 'clean' ? 'meta' : 'notice', j.ScanResult === 'running' ? st('Scanning the finished file…') : j.ScanResult === 'clean' ? st('Scan finished. No problem was reported.') : j.ScanResult === 'problem' ? st('Scan reported a problem (exit code {v0}). The file was kept.', { v0: j.ScanCode }) : st('The scan program could not run.')));
  if (j.ResumeWarning) div.append(text('p', 'notice', st('Progress could not be saved. If Sail is closed now, this download may start again.')));
  if (j.LeftoverCount > 0) {
    const kept = text('div', 'notice', '');
    kept.append(text('p', '', st('Working files kept from this download') + ': ' + j.LeftoverCount + '. ' + st('Nothing was deleted. Show where they are to review them. Sail does not remove them for you.')));
    kept.lastChild.style.margin = '0 0 8px';
    const list = text('pre', 'meta', ''); list.hidden = true; list.style.whiteSpace = 'pre-wrap'; list.style.overflowWrap = 'anywhere';
    button(kept, st('Show kept files'), async () => { if (!list.hidden) { list.hidden = true; return } try { const r = await api('leftovers?id=' + encodeURIComponent(j.ID)); list.textContent = (r.paths || []).join('\n'); list.hidden = false } catch (e) { toast(st('Could not read the list'), true) } });
    kept.append(list); div.append(kept);
  }
  const row = text('div', aux?'actions progress-controls':'actions', '');
  if (j.Status === 'pending') button(row, st("Review"), () => openReview(j.ID), 'primary');
  if (j.RetryAt||['downloading', 'finalizing', 'queued', 'scheduled'].includes(j.Status)) button(row, st("Pause"), () => action('job', {
    ID: j.ID,
    Action: 'pause'
  }));
  if (['paused', 'error'].includes(j.Status)) button(row, st("Resume / retry"), () => action('job', {
    ID: j.ID,
    Action: 'resume'
  }));
  if (!['complete', 'canceled'].includes(j.Status)) button(row, st("Cancel"), () => {
    if (confirm(st("Cancel this transfer? Downloaded and partial files will be kept."))) {
      if (j.Status === 'pending') action('decision', {
        ID: j.ID,
        Action: 'cancel'
      });else action('job', {
        ID: j.ID,
        Action: 'cancel'
      });
    }
  }, 'danger');
  if (['queued', 'scheduled', 'paused'].includes(j.Status)) for (const dir of ['up', 'down']) button(row, dir === 'up' ? st("Move up") : st("Move down"), () => action('queue', {
    ID: j.ID,
    Action: dir
  }));
  if (j.Status === 'complete' && !j.Running) {
    const saved = text('div', 'saved-path', '');
    saved.append(text('p', 'meta', st('Saved file')));
    const pathNode = text('p', 'code', joinedPath(j));
    pathNode.dir = 'ltr';
    pathNode.dataset.technical = '1';
    saved.append(pathNode);
    div.append(saved);
    button(row, st('Open file'), () => {
      if (/\.(exe|com|bat|cmd|ps1|vbs|js|msi|scr|lnk)$/i.test(j.Name) && !confirm(st('Open this downloaded program or script? Only continue if you trust its source.'))) return;
      action('completed-file', {
        ID: j.ID,
        Action: 'file'
      });
    });
    button(row, st('Open containing folder'), () => action('completed-file', {
      ID: j.ID,
      Action: 'folder'
    }));
    button(row, st('Verify checksum'), async () => {
      const want = prompt(st("Paste the expected checksum (MD5, SHA-1, SHA-256 or SHA-512). Leave it empty to only show the file's SHA-256."), '');
      if (want === null) return;
      const r = await action('completed-file', { ID: j.ID, Action: 'hash', HashExpected: want });
      if (!r) return;
      if (!r.Checked) alert(st('{v0} of the file: {v1}', { v0: r.Algorithm, v1: r.Actual }));
      else if (r.Match) alert(st('{v0} matches. The file is intact.', { v0: r.Algorithm }));
      else alert(st('{v0} does not match. Expected {v1}, got {v2}. The file may be damaged or changed.', { v0: r.Algorithm, v1: r.Expected, v2: r.Actual }));
    });
  }
  if (!aux && j.Status !== 'pending') button(row, st("Separate progress window"), async () => {
    const r = await action('progress-window', {
      ID: j.ID
    });
    if (r && !state.desktop) window.open(base + '#progress=' + j.ID, 'sail-progress-' + j.ID, 'width=800,height=900');
  });
  if (LOGIN_RETRY_ENABLED && !j.Running && !j.IsVideo && !j.RequestID && j.Status === 'error' && j.Error === AUTH_REFUSED) button(row, st('Retry with a saved login'), () => openAuthRetry(j));
  if (!j.Running && !j.IsVideo && j.Decision !== 'cancel' && ['error', 'paused', 'canceled'].includes(j.Status) && /^(browser-|link-)/.test(j.RequestID || '')) button(row, st('Return to browser'), () => {
    if (confirm(st('Return this transfer to the browser? Sail will stop managing it.'))) action('browser-fallback', {
      ID: j.ID
    });
  });
  if (auxKind !== 'complete' && !j.Running && !['pending', 'queued', 'scheduled'].includes(j.Status)) button(row, st("Remove entry"), () => {
    removeDownloads([j.ID], () => action('remove-entry', {
      ID: j.ID
    }));
  }, 'danger');
  const categoryRow=text('div','actions','');categoryRow.append(text('label','',st('Category')));const categorySelect=document.createElement('select');populateCategories(categorySelect,j.CategoryID);categorySelect.dataset.downloadFocus='category-'+j.ID;categorySelect.onchange=()=>action('job-category',{ID:j.ID,CategoryID:categorySelect.value,ExpectedSettingsToken:state.settingsTokens?.['job-category:'+j.ID]});categoryRow.append(categorySelect);div.append(categoryRow);
  div.append(row);
  if(j.ServerDateWarning)div.append(text('p','server-date-warning',st('Server date could not be applied; file contents were kept')));
  if(window.vtJobControls){const vt=vtJobControls(j);if(vt)div.append(vt)}
  if(j.QuotaWaiting>0)div.append(text('p','notice',st('Waiting for the shared download quota')));
  if(typeof dynamicJobControls==='function')dynamicJobControls(div,j);
  [...div.querySelectorAll('button')].forEach((b,i)=>b.dataset.downloadFocus='job-'+j.ID+'-'+i);
  if(jobSettingsBusy.has(j.ID))div.querySelectorAll('button,input,select,textarea').forEach(n=>n.disabled=true);
  box.append(div);
}
function closeAuxiliaryView(){if(auxKind&&typeof window.sailCloseView==='function')window.sailCloseView();else if(auxKind)window.close()}
function openReview(id) {
 if(state?.desktop&&!auxKind){action('review-window',{ID:id});return}

  const j = state.state.Jobs.find(x => x.ID === id);
  if (!j) return;
  reviewID = id;filenameSuggestionSerial++;resetZIPPreview(j);el('suggestFilename').classList.toggle('hidden',!!j.IsVideo);el('suggestFilenameHelp').classList.toggle('hidden',!!j.IsVideo);
  el('reviewQueue').replaceChildren();
  for (const q of state.state.Queues || []) {
    const option = text('option', '', queueName(q));
    option.value = q.ID;
    option.selected = q.ID === (j.QueueID || 'main');
    el('reviewQueue').append(option);
  }
  el('reviewDescription').value=j.Description||'';el('reviewName').value = j.IsVideo ? j.VideoName || 'video' : j.Name;
  el('reviewIcon').replaceChildren(fileTypeIcon(j));
  el('reviewIcon').style.fontSize = '14px';
  el('reviewMeta').textContent = (j.IsVideo ? j.AudioOnly ? st("MP3 audio") : st("Video {v0}", {
    v0: j.VideoChoiceLabel || (j.VideoHeight ? j.VideoHeight + 'p' : st("original quality"))
  }) : st("{v0} file", {
    v0: j.Name.split('.').pop().toUpperCase()
  })) + ' · ' + sizeOrEstimate(j);
  if (j.IsVideo) el('reviewSource').textContent = st("Video download · Quality chosen: {v0}. No transfer starts until you confirm.", {
    v0: j.AudioOnly ? st("MP3 audio") : j.VideoChoiceLabel || (j.VideoHeight ? j.VideoHeight + 'p' : st('original quality'))
  });
  {const dup=(state.state.Jobs||[]).find(x=>x.ID!==j.ID&&x.URL&&x.URL===j.URL&&x.Status!=='canceled'&&x.Decision!=='awaiting'&&x.Decision!=='cancel');const n=el('reviewDuplicate');n.style.display=dup?'':'none';n.textContent=dup?st('This link is already in the list as {v0}. Nothing was changed. Cancel here if you do not want a second copy. Or use "{v1}" to add it as a numbered copy.',{v0:dup.IsVideo?(dup.VideoName||dup.Name):dup.Name,v1:st('Find an unused filename')}):''}
  {const row=el('reviewResumeRow');row.style.display='none';el('reviewResume').disabled=false;
   if(state.resumeExistingAvailable&&!j.IsVideo){const id=j.ID;
    api('resume-candidates',{ID:id}).then(r=>{const c=(r&&r.candidates||[])[0];if(!c||reviewID!==id||!el('reviewDialog').open)return;
     el('reviewResumeText').textContent=st('Sail kept {v0} of an earlier download of this link and can check it before continuing.',{v0:size(c.bytes)});row.style.display='';
     el('reviewResume').onclick=async()=>{el('reviewResume').disabled=true;
      try{await api('resume-adopt',{ID:id,Source:c.source});el('reviewResumeText').textContent=st('The earlier file was checked. The download will continue from {v0}.',{v0:size(c.bytes)});el('reviewResume').style.display='none';el('reviewError').textContent=''}
      catch(e){el('reviewResume').disabled=false;el('reviewError').textContent=SailLocale.errorText(e.message)}}}).catch(()=>{})}
   el('reviewResume').style.display=''}
  renderReviewLogin(j);
  if (!j.IsVideo && !j.CredentialID) api('metadata', {
    ID: j.ID
  }).then(r => {
    if (reviewID === j.ID) el('reviewMeta').textContent = st(r.type || "File") + ' · ' + (r.size >= 0 ? size(r.size) : st("Size unknown"));
    if (reviewID === j.ID && r.name && el('reviewName').value === j.Name) el('reviewName').value = r.name;
  }).catch(() => {});
  populateCategories(el('reviewCategory'),j.CategoryID);reviewCategoryMemory();
  el('reviewFolder').value = j.Folder || state.state.Folder;
  fillRecentFolders();
  el('reviewSource').textContent = st(j.CredentialID ? "{v0} · No file is downloaded until you confirm." : "{v0} · No transfer starts until you confirm.", {
    v0: j.Source === 'Browser handoff' ? st('Browser handoff') : 'Sail'
  });
  el('reviewError').textContent = '';
  let hint = el('reviewBrowserHint');
  if (!hint) {
    hint = text('p', 'meta', '');
    hint.id = 'reviewBrowserHint';
    el('reviewMeta').parentElement.after(hint);
  }
  hint.textContent = j.BrowserMetadata ? st('Browser metadata') + ': ' + (j.BrowserMetadata.MIME || st('File')) + ' · ' + (j.BrowserMetadata.TotalBytes >= 0 ? size(j.BrowserMetadata.TotalBytes) : st('Unknown size')) + ' · ' + st('Reported by browser; not verified by Sail') : '';
  el('reviewTime').value = '';el('reviewCompactNote').textContent='';
  if (!el('reviewDialog').open) el('reviewDialog').showModal();
}
async function decide(kind) {
  try {
 if(['start','queue','schedule'].includes(kind)&&new TextEncoder().encode(el('reviewDescription').value).length>4096){el('reviewDescription').setCustomValidity(st('Description must be at most 4096 UTF-8 bytes.'));if(el('reviewDialog').classList.contains('compact')){el('reviewCompact').checked=false;el('reviewCompact').onchange()}el('reviewError').textContent=st('Description must be at most 4096 UTF-8 bytes.');el('reviewDescription').reportValidity();return}
    let at = 0;
    if (kind === 'schedule') {
      at = Math.floor(new Date(el('reviewTime').value).getTime() / 1000);
      if (!Number.isFinite(at)) throw Error(st("Choose a future date and time."));
    }
    await api('decision', {
      ID: reviewID,
      Action: kind,
      Folder: el('reviewFolder').value,
      Name: el('reviewName').value,ReviewDescription:el('reviewDescription').value,
      ScheduledAt: at,
      CategoryID:el('reviewCategory').value,
      QueueID: el('reviewQueue').value
    });
    el('reviewDialog').close();
    await refresh();
    if(auxKind==='preflight'||auxKind==='quality')closeAuxiliaryView();
    if (auxKind === 'preflight') el('auxContent').replaceChildren(text('h1', '', kind === 'cancel' ? st("Download canceled") : kind === 'browser' ? st("Returned to browser") : st("Download accepted")), text('p', 'muted', kind === 'cancel' ? st("No automatic browser fallback will resume. This window can be closed.") : kind === 'browser' ? st("An existing browser download resumes. For an app-first direct link, the original link will start in the browser. This window can be closed.") : st("Progress is available in the separate progress window and the main app. This window can be closed.")));
  } catch (e) {
    el('reviewError').textContent = SailLocale.errorText(e.message);
  }
}
el('startNow').onclick = () => decide('start');
el('scheduleDownload').onclick = () => decide('schedule');
el('queueDownload').onclick = () => decide('queue');
el('cancelReview').onclick = () => decide('cancel');
el('browserReview').onclick = () => decide('browser');
el('closeReview').onclick = () => {
  el('reviewDialog').close();
  if(auxKind)closeAuxiliaryView();
  toast(st("Kept pending. Use Review in the main list to continue. Browser fallback stays paused."));
};
el('reviewDialog').addEventListener('cancel', () => {toast(st("Kept pending. No transfer started."));if(auxKind)closeAuxiliaryView()});
async function browse(id) {
  try {
    const r = await api('choose-folder', {
      Folder: el(id).value
    });
    if (r.folder) el(id).value = r.folder;
  } catch (e) {
    toast(SailLocale.errorText(e.message), true);
  }
}
el('browseQueue').onclick = () => browse('queueFolder');
el('reviewQueue').onchange = () => {
  const q = state.state.Queues.find(q => q.ID === el('reviewQueue').value);
  if (q) el('reviewFolder').value = q.Folder;
};
el('browseDefault').onclick = () => browse('folder');
el('browseReview').onclick = () => browse('reviewFolder');
function fillRecentFolders() {
  const sel = el('reviewRecent'), list = state.state.RecentFolders || [];
  sel.textContent = '';
  sel.hidden = !list.length;
  if (!list.length) return;
  const head = document.createElement('option');
  head.value = '';
  head.textContent = st('Recent folders');
  sel.appendChild(head);
  list.forEach(f => {
    const o = document.createElement('option');
    o.value = f;
    o.textContent = f;
    o.title = f;
    sel.appendChild(o);
  });
  const clr = document.createElement('option');
  clr.value = '\u0000clear';
  clr.textContent = st('Clear recent folders');
  sel.appendChild(clr);
}
el('reviewRecent').onchange = async () => {
  const v = el('reviewRecent').value;
  if (v === '\u0000clear') {
    try {
      await api('clear-recent-folders', {});
      state.state.RecentFolders = [];
    } catch (e) {
      toast(SailLocale.errorText(e.message), true);
    }
  } else if (v) el('reviewFolder').value = v;
  fillRecentFolders();
};
let selectedJobID='',downloadSort='',downloadSortDescending=false;
const selectedDownloads=new Set();
let connectionDetailsOpen=false;
function downloadKind(j){const e=(j.Name.split('.').pop()||'').toLowerCase();return /^(zip|rar|7z|gz|xz|bz2|tar|iso|exe|msi)$/.test(e)?'Archives & apps':/^(mp4|mkv|webm|mov)$/.test(e)||j.IsVideo?'Video':/^(mp3|m4a|wav|flac|ogg|opus)$/.test(e)?'Audio':'File'}
function eta(j){return j.Running&&j.Status!=='finalizing'&&j.Speed>0&&j.Total>0?Math.max(0,Math.ceil((j.Total-j.Done)/j.Speed)):-1}
function downloadSelectionState(){
 const jobs=state?.state.Jobs||[],chosen=jobs.filter(j=>selectedDownloads.has(j.ID));
 el('selectionCount').textContent=st('{v0} selected',{v0:chosen.length});
 el('pauseSelected').disabled=!chosen.some(j=>j.Running||['queued','scheduled'].includes(j.Status));
 el('resumeSelected').disabled=!chosen.length||chosen.some(j=>j.Running||!['paused','error'].includes(j.Status));
 el('removeSelected').disabled=!chosen.length||chosen.some(j=>j.Running||['pending','queued','scheduled'].includes(j.Status));
}
function renderDownloadTable(jobs,box){if(columnDragKey)return;
 const previousScroll=box.querySelector('.download-table-wrap')?.scrollLeft||0;const focusedRow=document.activeElement?.matches?.('tr[data-job-id]')?document.activeElement.dataset.jobId:null;const focused=document.activeElement?.dataset.downloadFocus,activeIDs=new Set(jobs.map(j=>j.ID));
 for(const id of selectedDownloads)if(!activeIDs.has(id))selectedDownloads.delete(id);
 const search=el('downloadSearch').value.trim().toLocaleLowerCase(),status=el('downloadStatus').value,queue=el('downloadQueue').value,kind=el('downloadType').value;
 el('downloadFindNext').disabled=!search;const target=el('downloadSearchTarget').value;
 const searchValue=j=>{let host='';try{host=new URL(j.URL).hostname}catch{}const fields={filename:j.Name,description:j.Description||'',site:host,url:j.URL,referrer:j.Referrer||''};return target==='all'?[...Object.values(fields),j.Folder,queueName(state.state.Queues?.find(q=>q.ID===j.QueueID))].join(' '):(fields[target]||'')};
 const category=el('downloadCategory').value;const visible=jobs.filter(j=>(!category||(category==='__none'?!j.CategoryID:j.CategoryID===category))&&(!search||searchValue(j).toLocaleLowerCase().includes(search))&&(!status||j.Status===status)&&(!queue||(j.QueueID||'main')===queue)&&(!kind||downloadKind(j)===kind));

 const appearance=state.state.ListAppearance||defaultListAppearance();const wrap=text('div','download-table-wrap',''),table=document.createElement('table');table.className='download-table';table.style.fontSize=appearance.FontSize+'px';table.style.fontFamily=listFontCSS(appearance.FontFamily);table.style.tableLayout='fixed';if(downloadSort&&!appearance.Columns.some(c=>c.Visible&&c.Key===downloadSort)){downloadSort='';downloadSortDescending=false}table.style.width=(200+appearance.Columns.filter(c=>c.Visible).reduce((n,c)=>n+c.Width,0))+'px';const cols=document.createElement('colgroup');for(const width of [40,...appearance.Columns.filter(c=>c.Visible).map(c=>c.Width),160]){const col=document.createElement('col');col.style.width=width+'px';cols.append(col)}table.append(cols);
 const thead=document.createElement('thead'),head=document.createElement('tr'),selectHead=document.createElement('th'),all=document.createElement('input');
 all.type='checkbox';all.dataset.downloadFocus='all';all.setAttribute('aria-label',st('Select visible downloads'));all.checked=visible.length>0&&visible.every(j=>selectedDownloads.has(j.ID));all.indeterminate=!all.checked&&visible.some(j=>selectedDownloads.has(j.ID));all.onchange=()=>{for(const j of visible)if(all.checked)selectedDownloads.add(j.ID);else selectedDownloads.delete(j.ID);renderDownloadTable(jobs,box)};selectHead.append(all);head.append(selectHead);
 for(const k of [...appearance.Columns.filter(c=>c.Visible).map(c=>c.Key),'Actions']){const th=document.createElement('th');th.scope='col';th.style.overflow='hidden';th.style.textOverflow='ellipsis';th.title=st(k);const config=appearance.Columns.find(c=>c.Key===k);if(config){bindColumnDrag(th,k);th.style.minWidth=config.Width+'px';th.style.maxWidth=config.Width+'px'}if(k==='Actions')th.textContent=st(k);else{const b=button(th,st(k),()=>{if(downloadSort===k)downloadSortDescending=!downloadSortDescending;else{downloadSort=k;downloadSortDescending=false}renderDownloadTable(jobs,box)});b.dataset.downloadFocus='sort-'+k;th.setAttribute('aria-sort',downloadSort===k?(downloadSortDescending?'descending':'ascending'):'none')}head.append(th)}thead.append(head);table.append(thead);
 const body=document.createElement('tbody'),sorted=[...visible];
 if(downloadSort)sorted.sort((a,b)=>{const val=j=>downloadSort==='Filename'?j.Name:downloadSort==='File size'?j.Total:downloadSort==='Status'?statusLabel(j.Status):downloadSort==='Transfer speed'?j.Speed:downloadSort==='Time left'?eta(j):downloadSort==='Queue'?queueName(state.state.Queues?.find(q=>q.ID===j.QueueID)):j.Total>0?j.Done/j.Total:-1;const x=val(a),y=val(b);return (typeof x==='string'?x.localeCompare(y,SailLocale.language):x-y)*(downloadSortDescending?-1:1)});
 for(const j of sorted){const tr=document.createElement('tr');tr.dataset.jobId=j.ID;tr.tabIndex=-1;if(j.ID===lastFoundID)tr.style.outline='2px solid var(--sail-color-4)';const selection=document.createElement('td'),check=document.createElement('input');check.type='checkbox';check.checked=selectedDownloads.has(j.ID);check.dataset.downloadFocus='select-'+j.ID;check.setAttribute('aria-label',st('Select download')+': '+j.Name);check.onchange=()=>{if(check.checked)selectedDownloads.add(j.ID);else selectedDownloads.delete(j.ID);downloadSelectionState();all.checked=visible.every(j=>selectedDownloads.has(j.ID));all.indeterminate=!all.checked&&visible.some(j=>selectedDownloads.has(j.ID))};selection.append(check);tr.append(selection);
 for(const column of appearance.Columns.filter(c=>c.Visible)){const key=column.Key,cell=document.createElement('td');cell.style.minWidth=column.Width+'px';cell.style.maxWidth=column.Width+'px';cell.style.overflow='hidden';cell.style.textOverflow='ellipsis';
 if(key==='Filename'){const name=text('span','filename',j.Name);cell.append(fileAppearance(j).firstChild,name);cell.title=j.Name}
 else if(key==='File size'){cell.textContent=j.Total>=0?(j.TotalEstimated?'~':'')+size(j.Total):j.VideoEstimate>0?'~'+size(j.VideoEstimate):st('Unknown size');cell.dir='ltr'}
 else if(key==='Status')cell.textContent=statusLabel(j.Status);
 else if(key==='Download progress'){const track=text('div','track',''),fill=text('div','fill','');const percent=j.Total>0?Math.min(100,j.Done/j.Total*100):j.Status==='complete'?100:0;fill.style.width=percent+'%';track.append(fill);cell.append(track,text('span','meta',(j.Total>0||j.Status==='complete')?percent.toFixed(1)+'%':size(j.Done)))}
 else if(key==='Transfer speed')cell.textContent=j.Running?((j.IsVideo||j.Dynamic)&&!j.SpeedKnown?st('Speed unavailable'):size(j.Speed)+'/s'):'−';
 else if(key==='Time left')cell.textContent=eta(j)>=0?st(' · Estimated time left {v0} seconds',{v0:eta(j)}).replace(/^ · /,''):'−';
 else if(key==='Queue')cell.textContent=queueName(state.state.Queues?.find(q=>q.ID===j.QueueID));tr.append(cell)}
 const actions=document.createElement('td');const b=button(actions,st(j.Status==='pending'?'Review':'Actions'),()=>{if(j.Status==='pending')openReview(j.ID);else{const r=b.getBoundingClientRect();window.SailJobMenu(j.ID,document.documentElement.dir==='rtl'?r.right:r.left,r.bottom,b)}});if(j.Status!=='pending'){b.setAttribute('aria-haspopup','menu');b.setAttribute('aria-expanded','false')}b.dataset.downloadFocus='actions-'+j.ID;tr.append(actions);body.append(tr);
 if(selectedJobID!==j.ID&&window.vtJobControls&&['choice-needed','unknown','flagged','not-checkable'].includes(j.VTState)){const vr=document.createElement('tr'),vc=document.createElement('td');vc.colSpan=appearance.Columns.filter(c=>c.Visible).length+2;vc.append(vtJobControls(j));vr.append(vc);body.append(vr)}
 if(selectedJobID===j.ID){const detailRow=document.createElement('tr'),detail=document.createElement('td');detail.colSpan=appearance.Columns.filter(c=>c.Visible).length+2;renderJob(j,detail,false);detailRow.append(detail);body.append(detailRow)}
 }
 table.append(body);wrap.append(table);box.replaceChildren(wrap);wrap.scrollLeft=previousScroll;if(!visible.length)box.append(text('p','muted',st('No downloads match these filters.')));downloadSelectionState();if(focused)box.querySelector('[data-download-focus="'+CSS.escape(focused)+'"]')?.focus({preventScroll:true});if(focusedRow)box.querySelector('tr[data-job-id="'+CSS.escape(focusedRow)+'"]')?.focus({preventScroll:true});
}
for(const id of ['downloadSearch','downloadSearchTarget','downloadStatus','downloadQueue','downloadType'])el(id).addEventListener(id==='downloadSearch'?'input':'change',()=>{if(state)renderDownloadTable(state.state.Jobs||[],el('jobs'))});
let lastFoundID='';
function findNextDownload(){if(!el('downloadSearch').value.trim())return;const rows=[...document.querySelectorAll('#jobs tbody tr[data-job-id]')];if(!rows.length)return;const index=rows.findIndex(r=>r.dataset.jobId===lastFoundID);const row=rows[(index+1)%rows.length];lastFoundID=row.dataset.jobId;row.focus();row.scrollIntoView({block:'nearest'});rows.forEach(r=>r.style.outline=r===row?'2px solid var(--sail-color-4)':'')}
el('downloadFindNext').onclick=findNextDownload;
document.addEventListener('keydown',e=>{if(auxKind)return;const active=document.activeElement;const editable=active?.tagName==='TEXTAREA'||active?.tagName==='INPUT'&&!['checkbox','radio','button','submit','range','color'].includes(active.type)||active?.isContentEditable;if(editable&&document.activeElement.id!=='downloadSearch')return;if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='f'){e.preventDefault();tab('downloads');el('downloadSearch').focus();el('downloadSearch').select()}else if(e.key==='F3'&&el('downloads').classList.contains('active')&&!el('reviewDialog').open){e.preventDefault();findNextDownload()}});
async function bulkDownloadAction(actionName){const result=await action('bulk-jobs',{IDs:[...selectedDownloads],Action:actionName});if(result&&actionName==='remove'){selectedDownloads.clear();downloadSelectionState()}}
el('pauseSelected').onclick=()=>bulkDownloadAction('pause');
el('resumeSelected').onclick=()=>bulkDownloadAction('resume');
el('removeSelected').onclick=async()=>{const ids=[...selectedDownloads];if(await removeDownloads(ids,()=>bulkDownloadAction('remove'))){selectedDownloads.clear();downloadSelectionState()}};
el('pauseAll').onclick=()=>{if(confirm(st('Pause all transfers and hold every queue? Partial files stay in place. Queue start timers are cleared.')))bulkDownloadAction('pause-all')};
// macOS phase 1 ports direct downloads only. On macOS, features that are not ported yet are hidden or say so; every
// change below runs only when the engine reports a darwin platform, so other systems are not affected.
function isMacOS(){return !!(state&&typeof state.platform==='string'&&state.platform.startsWith('darwin/'))}
function macHide(n){if(n&&n.style.display!=='none')n.style.display='none'}
function macNote(host,id,key,before){let n=el(id);if(!n&&host){n=document.createElement('p');n.id=id;n.className='notice';n.dataset.i18n=key;n.textContent=st(key);host.insertBefore(n,before||null)}return n}
function macRelabel(n,key){if(n&&n.dataset.i18n!==key){n.dataset.i18n=key;n.textContent=st(key)}}
function applyMacAvailability(){
  if(!isMacOS())return;
  const VIDEO='Video and audio downloads are coming to macOS in a later version.',NA='Not available on macOS yet.';
  // Video & audio and the tool part of External tools exist only for the video tools: one note replaces them. The
  // retained synchronization panel on External tools is about direct files and stays.
  for(const id of ['media','tools']){const s=el(id);if(!s)continue;const h=s.querySelector(':scope > h1');const n=macNote(s,id+'MacNote',VIDEO,h?h.nextSibling:s.firstChild);for(const c of s.children)if(c!==h&&c!==n&&c.id!=='syncRetainedPanel')macHide(c)}
  macHide(el('toolsBanner'));
  const auto=el('autoTools');if(auto){const l=auto.closest('label');macHide(l);if(l&&l.nextElementSibling&&l.nextElementSibling.tagName==='P')macHide(l.nextElementSibling)}
  // Video options and file conversion need the video tools; Start with Windows has no macOS counterpart yet.
  for(const id of ['videoOptionsPanel','convertPanel','startupPanel'])macHide(el(id));
  // Saved logins are protected with Windows DPAPI only.
  macHide(el('digestPanel'));
  for(const id of ['dlLogin','advancedBatchLogin']){const sel=el(id);if(!sel)continue;macHide(sel);const l=document.querySelector('label[for="'+id+'"]')||sel.previousElementSibling;if(l&&l.tagName==='LABEL')macHide(l);const p=sel.nextElementSibling;if(p&&p.tagName==='P'&&/^Windows only/.test(p.dataset.i18n||''))macHide(p)}
  macHide(el('grabberLoginLabel'));macHide(el('grabberLoginBox'));
  // Completion sounds play only through Windows system sounds for now.
  const snd=el('completionSoundPanel');if(snd){const n=macNote(snd,'completionSoundMacNote',NA);for(const c of snd.children)if(c.tagName!=='SUMMARY'&&c!==n)macHide(c)}
  // Browser connection: the extension folder is copied out of the app by the Show extension folder button.
  const help=el('browserHelp');if(help)macRelabel(help.querySelector('[data-i18n]')||help,'Show extension folder');
  macRelabel(document.querySelector('[data-i18n="Select Load unpacked, then choose the Browser-Extension folder next to Sail.exe. Keep that folder in a permanent place."]'),'Select Load unpacked, then choose the Browser-Extension folder (Show extension folder). Keep that folder in a permanent place.');
}
async function refresh() {
  try {
    const savedFocus=document.activeElement?.dataset.downloadFocus;
    const detailScroll=el('auxContent')?.querySelector('details')?.scrollTop||0;
    state = await api('state');
    refreshManifestHint();
    {const sb=el('addStream');if(sb){sb.style.display=state.streamAvailable?'':'none';if(sb.nextElementSibling)sb.nextElementSibling.style.display=state.streamAvailable?'':'none'}}
    const jobs = state.state.Jobs || [];
    el('edition').textContent = "";
    el('version').textContent = state.version;
    el('count').textContent = SailLocale.entryCount(jobs.length);
    for(const [id,key] of [['startQueue','Start queue'],['pauseQueue','Hold after current']])el(id).textContent=st('Main queue')+': '+st(key);
    el('queueState').textContent = (state.state.QueuePaused ? st("Queue held. The current transfer can finish. Timed schedules remain armed.") : st("Main queue running. Each queue has its own concurrency limit."));
    el('add').disabled = false;
    el('startQueue').disabled = false;
    el('inspectVideo').disabled = false;for(const b of document.querySelectorAll('[data-toolbar-action]'))b.disabled=el(b.dataset.toolbarAction).disabled;
    if(notificationsPending===null)el('showNotifications').checked=!state.state.HideNotifications;if(startDialogPending===null)el('startDialog').checked=!state.state.SkipStartDialog;if(autoToolsPending===null&&el('autoTools'))el('autoTools').checked=!state.state.NoAutoTools;if(dupPending===null)el('duplicateLinks').value=state.state.DuplicateLinks||'ask';
    if (!el('folder').dataset.loaded) {
 resetEditToken('settings');
      el('folder').value = state.state.Folder;
      el('limit').value = Math.round(state.state.Limit / 1024);
      el('maxConnections').value = state.state.MaxConnections || 4;
      el('connectionRules').value=(state.state.ConnectionRules||[]).map(r=>r.Host+' '+r.Connections).join('\n');
      el('showProgressOnStart').checked=!state.state.HideProgressOnStart;
      el('showCompletion').checked=!state.state.HideCompletion;
      el('folder').dataset.loaded = '1';
    }
    if(!el('temporaryFolder').dataset.loaded){el('temporaryFolder').value=state.state.TemporaryFolder||'';el('temporaryFolder').dataset.loaded='1';resetEditToken('temporary-storage')}
    refreshTheme();refreshToolbar();refreshUserAgent();refreshDownloadProxy();refreshServerDate();if(window.refreshScanSettings)window.refreshScanSettings();if(window.refreshCompletionSound)refreshCompletionSound();if(window.refreshQuotaWarn)refreshQuotaWarn();if(window.refreshVirusCheck)refreshVirusCheck();if(window.refreshClipboard)refreshClipboard();if(window.refreshWhenDone)refreshWhenDone();if(window.refreshStartup)refreshStartup();applyMacAvailability();
    refreshListAppearance();
    refreshCategoryUI();
 refreshDownloadQuota();
    refreshManualURLHistory();
    renderQueues();
    const filterQueue=el('downloadQueue'),oldQueue=filterQueue.value;
    const queueSignature=SailLocale.language+JSON.stringify((state.state.Queues||[]).map(q=>[q.ID,q.Name]));
    if(filterQueue.dataset.signature!==queueSignature){filterQueue.replaceChildren(new Option(st('All queues'),''));for(const q of state.state.Queues||[])filterQueue.add(new Option(queueName(q),q.ID));filterQueue.value=oldQueue;filterQueue.dataset.signature=queueSignature}
    const box = el('jobs');
    if (!jobs.length) box.replaceChildren();
    if (!jobs.length) box.append(text('p', 'muted', st("No downloads yet. Add a direct file link to get started.")));
    if(jobs.length)renderDownloadTable(jobs,box);
    if (auxKind && auxKind !== 'quality') {
      if (auxKind === 'playlistdone') { renderPlaylistDone(); return; }
      const j = jobs.find(x => x.ID === auxID),
        aux = el('auxContent');
      if (!j) {
        aux.replaceChildren(text('h1', '', st("Entry is no longer in the list")));
        return;
      }
      if (auxKind === 'progress' || auxKind === 'complete') {
        aux.replaceChildren(text('h1', '', st(auxKind === 'complete' ? 'Download complete' : 'Download progress')));
        renderJob(j, aux, true);
      } else if (j.Status === 'pending') {
        if (!el('reviewDialog').open && reviewID !== j.ID) {
          aux.replaceChildren(text('h1', '', st("Review download")), text('p', 'muted', st("Review your destination and start time.")));
          button(aux, st("Open review"), () => openReview(j.ID));
          openReview(j.ID);
        }
      }
    }
    if(savedFocus)document.querySelector('[data-download-focus="'+CSS.escape(savedFocus)+'"]')?.focus({preventScroll:true});
    const connectionPanel=el('auxContent')?.querySelector('details');if(connectionPanel)connectionPanel.scrollTop=detailScroll;
    {
      const box = el('extStatus'), x = state.extension || {};
      if (box) {
        const fresh = x.lastSeen && (!x.staleSeen || x.lastSeen >= x.staleSeen);
        let line;
        if (x.staleSeen && !fresh) line = st('Not connected. The extension is using an old connection link. Copy the private connection link again and paste it into the extension.');
        else if (x.lastSeen) line = st('Connected. Last request received at') + ' ' + new Date(x.lastSeen).toLocaleTimeString() + (x.lastRoute ? ' (' + x.lastRoute + ')' : '');
        else line = st('Not connected yet. Sail has not received any request from the extension.');
        box.textContent = st('Extension status') + ': ' + line;
        const pn = x.portNotice;
        if (pn && (pn.kind === 'outside' || !fresh)) {
          const msg = pn.kind === 'outside'
            ? st("All of Sail's usual local ports were busy, so Sail is using port {v0}. The browser extension cannot find it on its own. Copy the private connection link again and paste it into the extension.", {v0: pn.port})
            : st("Sail started on port {v0} because port {v1} was busy. The browser extension looks for Sail on its own and should reconnect within a minute. If it does not, copy the private connection link again and paste it into the extension.", {v0: pn.port, v1: pn.old});
          box.append(document.createElement('br'), document.createElement('br'), document.createTextNode(msg));
        }
      }
    }
    if (state.pendingVideoURL && state.pendingVideoURL !== lastVideo) {
      lastVideo = state.pendingVideoURL;
      if (isMacOS()) tab('media');
      else if (auxKind === 'quality' || !state.desktop) {
        el('videoURL').value = state.pendingVideoURL;
        el('videoName').value = state.pendingVideoTitle || '';
        if (auxKind === 'quality') {
          el('auxContent').replaceChildren(el('media'));
          el('media').style.display = 'block';
          el('media').className = '';
        } else tab('media');
        el('inspectVideo').click();
      }
    }
  } catch (e) {
    el('edition').textContent = st("Disconnected");
    if (auxKind) el('auxContent').replaceChildren(text('h1', '', st("Sail is not running")), text('p', 'error', st("Open the main app again. This window does not run the download engine.")));
  }
}
let playlistDoneShown=false;
async function renderPlaylistDone(){
  if(playlistDoneShown)return;playlistDoneShown=true;
  const aux=el('auxContent');
  try{
    const r=await api('playlist-summary',{ID:auxID});
    const box=document.createElement('div');
    box.append(text('h1','',st('Playlist finished')));
    if(r.title)box.append(text('p','muted',r.title));
    box.append(text('p','',st('{v0} done, {v1} failed',{v0:r.done,v1:r.failed.length})));
    if(r.failed.length){
      box.append(text('h2','',st('Videos that failed')));
      for(const f of r.failed){const row=text('div','job','');row.append(text('div','filename',f.title),text('p','error',SailLocale.errorText(f.reason)));box.append(row)}
    }
    const actions=text('div','actions','');button(actions,st('Close'),()=>closeAuxiliaryView(),'primary');box.append(actions);
    aux.replaceChildren(box);
  }catch(e){playlistDoneShown=false;aux.replaceChildren(text('h1','',st('Entry is no longer in the list')))}
}
async function copy(s) {
  try {
    await navigator.clipboard.writeText(s);
    toast(st("Copied"));
  } catch {
    toast(st("Copy failed. Select and copy the text manually."), true);
  }
}
// A download with a saved login is not probed automatically. The review names the login first and the size check
// runs only when the user presses the button; the final download uses the same login.
async function renderReviewLogin(j) {
  let box = el('reviewLoginBox');
  if (!box) {
    box = text('div', 'meta', '');
    box.id = 'reviewLoginBox';
    el('reviewMeta').parentElement.after(box);
  }
  box.replaceChildren();
  if (!j.CredentialID || j.IsVideo) return;
  let label = '';
  try {
    const r = await api('credentials', {
      Action: 'list'
    });
    const l = (r.Logins || []).find(x => x.id === j.CredentialID);
    label = l ? l.username + ' @ ' + l.origin : '';
  } catch {}
  if (reviewID !== j.ID) return;
  const note = text('p', 'meta', '');
  note.dir = 'auto';
  note.style.unicodeBidi = 'plaintext';
  note.textContent = label ? st('Saved login chosen: {v0}. Nothing has been sent yet. The optional size check and the download act as this account and send it only to this exact site.', {
    v0: label
  }) : st('The saved login for this download is no longer available. The download will stop.');
  box.append(note);
  if (!label) return;
  const b = button(box, st('Check size with saved login'), async () => {
    b.disabled = true;
    try {
      const r = await api('metadata', {
        ID: j.ID,
        UseLogin: true
      });
      if (reviewID === j.ID) el('reviewMeta').textContent = (r.type || st('File')) + ' · ' + (r.size >= 0 ? size(r.size) : st('Size unknown'));
    } catch {} finally {
      b.disabled = false;
    }
  });
}

async function refreshDownloadLogins() {
  const sel = el('dlLogin'),
    keep = sel.value;
  let r;
  try {
    r = await api('credentials', {
      Action: 'list'
    });
  } catch {
    return;
  }
  const none = document.createElement('option');
  none.value = '';
  none.textContent = st('None');
  sel.replaceChildren(none);
  for (const l of r.Logins || []) {
    const o = document.createElement('option');
    o.value = l.id;
    o.textContent = l.username + ' @ ' + l.origin;
    sel.append(o);
  }
  sel.value = [...sel.options].some(o => o.value === keep) ? keep : '';
}
el('dlLogin').onfocus = refreshDownloadLogins;
el('add').onclick = async () => {
  const r = await action('prepare', {
    URL: el('url').value,
    Name: el('name').value,
    Credential: el('dlLogin').value
  });
  if (r) {
    await refresh();
    if (!state.desktop) openReview(r.id);else {
      tab('downloads');
      toast(st("Review window opened. You can also choose Review in the list."));
    }
  }
};
el('url').onkeydown = e => {
  if (e.key === 'Enter') el('add').click();
};
el('startQueue').onclick = () => action('queue', {
  Action: 'start'
});
el('pauseQueue').onclick = () => action('queue', {
  Action: 'pause'
});
el('retryFailed').onclick = () => action('queue', {
  Action: 'retry-failed'
});
el('clearCompleted').onclick = () => action('queue', {
  Action: 'clear-completed'
});
el('clearAll').onclick = () => {
  removeDownloads(((state && state.Jobs) || []).map(j => j.ID), () => action('clear-entries', {}));
};
el('compact').onclick = () => {
  document.body.classList.toggle('compact');
  localStorage.setItem('sail-compact', document.body.classList.contains('compact') ? '1' : '0');
};
if (localStorage.getItem('sail-compact') === '1') document.body.classList.add('compact');
function fillSettings(s,resetToken=true){
 if(resetToken)resetEditToken('settings');
 const language=el('sail-language');if(language){language.value=s.Language||'en';delete language.dataset.staged}
 el('folder').value=s.Folder;el('limit').value=Math.round(s.Limit/1024);el('maxConnections').value=s.MaxConnections||4;el('showProgressOnStart').checked=!s.HideProgressOnStart;el('showCompletion').checked=!s.HideCompletion;el('connectionRules').value=(s.ConnectionRules||[]).map(r=>r.Host+' '+r.Connections).join('\n');
}
let settingsBusy=false;
async function settingsTransaction(fn){
 if(settingsBusy)return;settingsBusy=true;const controls=[...el('settings').querySelectorAll('input,select,textarea,button')];const previous=controls.map(n=>n.disabled);controls.forEach(n=>n.disabled=true);
 try{await fn()}finally{controls.forEach((n,i)=>n.disabled=previous[i]);settingsBusy=false}
}
el('settingsDefault').onclick=()=>settingsTransaction(async()=>{try{const defaults=await api('settings-defaults');defaults.Language=el('sail-language')?.value||state.state.Language;fillSettings(defaults,false)}catch(e){toast(SailLocale.errorText(e.message),true)}});
el('settingsCancel').onclick=()=>settingsTransaction(async()=>{await refresh();fillSettings(state.state)});
el('settingsSave').onclick=()=>settingsTransaction(async()=>{
 const rules=[];for(const line of el('connectionRules').value.split(/\r?\n/)){if(!line.trim())continue;const parts=line.trim().split(/\s+/);if(parts.length!==2||!/^\d+$/.test(parts[1])){toast(st('Enter each server rule as a name and connection count.'),true);return}rules.push({Host:parts[0],Connections:Number(parts[1])})}
 const result=await action('settings',{ExpectedSettingsToken:editToken('settings'),Language:el('sail-language')?.value||state.state.Language,Folder:el('folder').value,Limit:Math.round(Number(el('limit').value)*1024),MaxConnections:Number(el('maxConnections').value),HideProgressOnStart:!el('showProgressOnStart').checked,HideCompletion:!el('showCompletion').checked,ConnectionRules:rules});if(result){fillSettings(state.state);await SailLocale.load(state.state.Language)}
});
el('openFolder').onclick = () => action('folder', {});
el('browserHelp').onclick = () => action('browser-help', {});
el('connection').onclick = () => copy(location.origin + base);
let videoInspection=null;
el('videoURL').addEventListener('input',()=>{videoInspection=null;el('qualityButtons').replaceChildren();el('videoStatus').textContent=''});

function qualityRank(c){const v=String(c.vcodec||'').toLowerCase(),e=String(c.ext||'').toLowerCase();return (e==='mp4'&&v.startsWith('avc')?0:e==='mp4'&&v.startsWith('vp09')?1:e==='mp4'?2:e==='webm'?3:4)}
function qualityLabel(c,full){const label=c.audioOnly?st("Audio only, MP3"):full?(c.label||st("Original quality")):(c.height>0?c.height+'p':(c.label||st("Original quality")))+(!full&&c.fps>31?' · '+Math.round(c.fps)+' fps':'');return label+(c.estSize>0?' · ~'+size(c.estSize):'')}
function qualityRow(c,full){const group=text('div','quality-choice','');button(group,qualityLabel(c,full),()=>addVideoChoice(c.id));if(c.audioOnly)group.append(text('p','muted',st('MP3 conversion uses the selected source audio. Encoding cannot improve the source quality.')));else if(!c.hasAudio)group.append(text('p','muted',st('Video only; audio is not confirmed for this format.')));return group}
function renderQualityChoices(choices){
  const box=el('qualityButtons');box.replaceChildren();
  const audio=choices.filter(c=>c.audioOnly),video=choices.filter(c=>!c.audioOnly);
  const best=new Map();
  for(const c of video){const k=c.height>0?String(c.height):'x'+c.id;const cur=best.get(k);if(!cur||(c.fps||0)>(cur.fps||0)||((c.fps||0)===(cur.fps||0)&&(qualityRank(c)<qualityRank(cur)||(qualityRank(c)===qualityRank(cur)&&(c.estSize||0)>0&&!(cur.estSize>0)))))best.set(k,c)}
  const main=[...best.values()].sort((x,y)=>(y.height||0)-(x.height||0));
  for(const c of main)box.append(qualityRow(c,false));
  for(const c of audio)box.append(qualityRow(c,false));
  if(video.length>main.length){const d=document.createElement('details');d.className='quality-advanced';const s=document.createElement('summary');s.textContent=st('Advanced formats');d.append(s);d.append(text('p','muted',st('Every available video format with its codec and ID. Most people do not need these.')));for(const c of [...video].sort((x,y)=>(y.height||0)-(x.height||0)||qualityRank(x)-qualityRank(y)))d.append(qualityRow(c,true));box.append(d)}
}
el('inspectVideo').onclick = async () => {
  videoInspection=null;
  el('videoStatus').textContent = st("Inspecting source...");
  el('qualityButtons').replaceChildren();
  const requestedURL=el('videoURL').value.trim();
  try {
    const r = await api('video-info', {URL:requestedURL});
    if(el('videoURL').value.trim()!==requestedURL)return;
    videoInspection={url:r.inspectedURL||requestedURL,token:r.inspection};
    el('videoStatus').textContent = r.title || st("Title unavailable");
    el('videoName').value = r.title || el('videoName').value;
    el('nameSource').textContent = st("Review the title before adding.");
    renderQualityChoices(r.choices||[]);
  } catch (e) {el('videoStatus').textContent = SailLocale.errorText(e.message);}
};
const manifestHintKeys={"direct": "Connects directly from this computer because no proxy applies. Reads one HLS or DASH playlist over HTTPS with Sail itself and lists its variants. It starts no download and does not use the stream tool.", "consent": "A saved proxy applies, so Sail asks you first. The site name, and the name of any site it redirects to, is looked up on this computer, and your proxy is asked to connect to the address. Reads one HLS or DASH playlist over HTTPS with Sail itself and lists its variants. It starts no download and does not use the stream tool.", "consent-socks5h": "A saved SOCKS5h proxy normally looks up names itself. To review through it, Sail asks you first and you must tick a separate box to look names up on this computer instead, for the site and any site it redirects to. Reads one HLS or DASH playlist over HTTPS with Sail itself and lists its variants. It starts no download and does not use the stream tool.", "refused": "A saved proxy applies and this review cannot use it, so it is unavailable. Choose Direct in Direct-file proxy settings to use it. Reads one HLS or DASH playlist over HTTPS with Sail itself and lists its variants. It starts no download and does not use the stream tool."};
const manifestNoProxyKey='A site on your No-proxy list is refused here, because this review never connects around your proxy.';
function refreshManifestHint(){const h=el('manifestHint');if(!h||!state)return;const key=manifestHintKeys[state.manifestReviewMode]||manifestHintKeys.refused;h.dataset.i18n=key;const m=state.manifestReviewMode;h.textContent=st(key)+(m==='consent'||m==='consent-socks5h'?' '+st(manifestNoProxyKey):'')}
let manifestBusy=false;
function renderManifest(box,r){
  box.append(text('p','',st('{count} variants listed').replace('{count}',String(r.variants.length))));
  const kinds={video:st('Video'),audio:st('Audio'),subtitles:st('Subtitles'),mixed:st('Video and audio')};
  const list=document.createElement('ul');
  for(const v of r.variants){
    const li=document.createElement('li');li.dir='auto';
    const add=(t,iso)=>{if(!t)return;if(li.childNodes.length)li.append(' · ');const s=document.createElement(iso?'bdi':'span');if(iso)s.dir=iso===true?'ltr':'auto';s.textContent=t;li.append(s)};
    add(kinds[v.kind]||'');add(v.resolution,true);add(v.bandwidth?Math.round(v.bandwidth/1000)+' '+st('kbit/s'):'','auto');add(v.codecs,true);add(v.language,true);add(v.id);list.append(li)
  }
  box.append(list);
  if(r.capped)box.append(text('p','muted',st('Only the first 200 variants are shown.')));
  if(r.childTotal>0){
    box.append(text('p','muted',st('{checked} of {total} variant playlists were read; {protected} of them declare protection. The rest were not read.').replace('{checked}',String(r.childChecked||0)).replace('{total}',String(r.childTotal)).replace('{protected}',String(r.childProtected||0))));
    box.append(text('p','muted',st("This shows declared metadata only. It does not show that the stream is unprotected.")))
  }else box.append(text('p','muted',st("Only this manifest was read. No protection was declared in it. Variant playlists were not checked, so this does not show that the stream is unprotected.")))
}
// Under a saved manual proxy the review needs this notice and an explicit click first. Nothing is looked up before that click.
async function manifestProxyNotice(box,url,refusal){
  const override=state.manifestReviewMode==='consent-socks5h';
  let info;try{info=await api('manifest-review-consent',{URL:url,Socks5hOverride:override})}catch(e){box.append(text('p','error',SailLocale.errorText(e.message)));return}
  const note=document.createElement('div');note.className='manifest-proxy-notice';
  const p=text('p','',st('This review looks up {host} and any site it redirects to on this computer, not through your proxy, then asks your proxy at {proxy} to connect to the address. The proxy sees the address, not the name. Your DNS resolver sees the name.').replace('{host}',info.Host+(info.Port&&info.Port!=='443'?':'+info.Port:'')).replace('{proxy}',info.ProxyHost));p.dir='auto';note.append(p);
  let box5;if(info.Socks5hOverride){const l=document.createElement('label');l.className='meta';l.style.cssText='display:flex;gap:8px;align-items:center;margin:0 0 10px';box5=document.createElement('input');box5.type='checkbox';box5.style.cssText='width:auto;margin:0';const lt=document.createElement('span');lt.textContent=st('This proxy is saved as SOCKS5h, which normally lets the proxy look up names. Look up names on this computer for this review instead.');l.append(box5,lt);note.append(l)}
  const actions=text('div','actions','');
  const go=button(actions,st('Look up here and review'),async()=>{
    if(info.Socks5hOverride&&!box5.checked)return;
    go.disabled=true;note.remove();
    try{renderManifest(box,await api('manifest-review',{URL:url,Consent:info.Token,Socks5hOverride:!!info.Socks5hOverride}));box.append(text('p','muted',st('Reviewed through your saved proxy. The address lookup was done on this computer.')))}catch(e){box.append(text('p','error',SailLocale.errorText(e.message)))}
  });
  button(actions,st('Cancel'),()=>box.replaceChildren());
  note.append(actions);box.append(note)
}
el('reviewManifest').onclick=async()=>{
  if(manifestBusy)return;
  manifestBusy=true;el('reviewManifest').disabled=true;
  const box=el('manifestResults');box.replaceChildren();
  const url=el('videoURL').value.trim();
  try{
    renderManifest(box,await api('manifest-review',{URL:url}))
  }catch(e){
    const refusal=SailLocale.errorText(e.message);
    if(String(state.manifestReviewMode||'').startsWith('consent'))await manifestProxyNotice(box,url,refusal);
    else box.append(text('p','error',refusal))
  }
  finally{manifestBusy=false;el('reviewManifest').disabled=false}
};
let streamBusy=false;
el('addStream').onclick=async()=>{
  if(streamBusy)return;
  streamBusy=true;
  try{
    const r=await action('stream-add',{URL:el('videoURL').value.trim(),Name:el('videoName').value});
    if(r){await refresh();if(!state.desktop)openReview(r.id);else{const opened=await action('review-window',{ID:r.id});if(!opened||!auxKind)tab('downloads')}}
  }finally{streamBusy=false}
};
let videoChoiceBusy=false;
async function addVideoChoice(id) {
 if(videoChoiceBusy)return;
  if(!videoInspection||videoInspection.url!==el('videoURL').value.trim()){el('qualityButtons').replaceChildren();return}
  videoChoiceBusy=true;
  try {
  const r = await action('video-add', {URL:videoInspection.url,Inspection:videoInspection.token,ChoiceID:id,Name:el('videoName').value,VideoStart:el('videoStart').value,VideoEnd:el('videoEnd').value});
  if (r) {await refresh();if(!state.desktop)openReview(r.id);else {const opened=await action('review-window',{ID:r.id});if(opened&&auxKind==='quality'){closeAuxiliaryView();}else if(!auxKind)tab('downloads');}}
 }finally{videoChoiceBusy=false}
}

// Playlist section (Video & audio). Server steps: playlist-info lists the videos, playlist-add reads each chosen video in the background.
let playlistState=null,playlistBusy=false,playlistTimer=0;
function plDuration(s){if(!(s>0))return '';s=Math.round(s);const h=Math.floor(s/3600),m=Math.floor(s%3600/60),x=s%60,p=n=>String(n).padStart(2,'0');return h?h+':'+p(m)+':'+p(x):m+':'+p(x)}
function plRowQuality(sel){const o=[['best',st('Best available')],['2160','2160p'],['1440','1440p'],['1080','1080p'],['720','720p'],['480','480p'],['360','360p'],['audio',st('Audio only, MP3')]];for(const [v,l] of o){const x=document.createElement('option');x.value=v;x.textContent=l;sel.append(x)}}
function plUpdateSelected(){
  if(!playlistState)return;
  const n=playlistState.entries.filter(e=>!e.unavailable&&e.on).length;
  el('playlistSelected').textContent=st('{count} of {total} selected').replace('{count}',String(n)).replace('{total}',String(playlistState.entries.filter(e=>!e.unavailable).length));
  el('playlistStart').disabled=el('playlistQueue').disabled=n===0||playlistBusy;
}
function plSyncMode(){
  const m=el('plMode').value;
  el('plQualityBox').hidden=m==='audio';
  for(const s of document.querySelectorAll('#playlistList select'))s.hidden=m!=='each';
}
function plRender(){
  const box=el('playlistList');box.replaceChildren();
  playlistState.entries.forEach(e=>{
    const row=document.createElement('div');row.className='pl-row'+(e.unavailable?' off':'');row.dataset.plIndex=String(e.index);
    const cb=document.createElement('input');cb.type='checkbox';cb.checked=!!e.on;cb.disabled=!!e.unavailable;
    cb.onchange=()=>{e.on=cb.checked;plUpdateSelected()};
    const n=text('span','pl-n',String(e.index+1));
    const t=text('span','pl-t',e.unavailable?e.title+' ('+st('Unavailable')+')':e.title);t.dir='auto';t.title=e.title;
    const d=text('span','pl-d',plDuration(e.duration));
    const sel=document.createElement('select');plRowQuality(sel);sel.value=el('plQuality').value;sel.dataset.index=String(e.index);sel.setAttribute('aria-label',st('Quality'));
    row.append(cb,n,t,d,sel);box.append(row);
  });
  plSyncMode();plUpdateSelected();
}
function plFillRecent(){
  const sel=el('plRecent'),list=state.state.RecentFolders||[];
  sel.textContent='';sel.hidden=!list.length;if(!list.length)return;
  const h=document.createElement('option');h.value='';h.textContent=st('Recent folders');sel.append(h);
  for(const f of list){const o=document.createElement('option');o.value=f;o.textContent=f;o.title=f;sel.append(o)}
}
el('plRecent').onchange=()=>{if(el('plRecent').value)el('plFolder').value=el('plRecent').value;el('plRecent').value=''};
el('browsePlaylist').onclick=()=>browse('plFolder');
el('plMode').onchange=plSyncMode;
el('plQuality').onchange=()=>{for(const s of document.querySelectorAll('#playlistList select'))s.value=el('plQuality').value};
el('playlistAll').onclick=()=>{if(!playlistState)return;playlistState.entries.forEach(e=>{if(!e.unavailable)e.on=true});plRender()};
el('playlistNone').onclick=()=>{if(!playlistState)return;playlistState.entries.forEach(e=>e.on=false);plRender()};
el('loadPlaylist').onclick=async()=>{
  const url=el('playlistURL').value.trim()||el('videoURL').value.trim();
  if(!url)return;
  el('playlistURL').value=url;playlistState=null;el('playlistBody').hidden=true;
  el('playlistStatus').textContent=st('Loading playlist...');el('loadPlaylist').disabled=true;
  try{
    const r=await api('playlist-info',{URL:url});
    if(el('playlistURL').value.trim()!==url)return;
    playlistState={token:r.inspection,entries:(r.entries||[]).map(e=>Object.assign({on:!e.unavailable},e))};
    el('playlistStatus').textContent='';
    el('playlistTitle').textContent=r.title||st('Playlist');
    el('playlistCount').textContent=st('{count} videos').replace('{count}',String(playlistState.entries.length));
    el('playlistCap').hidden=!r.capped;
    if(!el('plFolder').value)el('plFolder').value=state.state.LastDownloadFolder||state.state.Folder;
    plFillRecent();plRender();el('playlistBody').hidden=false;
  }catch(e){el('playlistStatus').textContent=SailLocale.errorText(e.message)}
  finally{el('loadPlaylist').disabled=false}
};
function plRenderProgress(r){
  const box=el('playlistProgress');box.replaceChildren();
  if(!r||!(r.total>0))return;
  if(r.running){
    box.append(text('p','',st('Adding {done} of {total}: {title}').replace('{done}',String(r.done)).replace('{total}',String(r.total)).replace('{title}',r.current||'')));
    button(box,st('Stop adding'),async()=>{try{await api('playlist-cancel',{})}catch(e){}});
  }else{
    box.append(text('p','',st('{added} added, {failed} could not be added.').replace('{added}',String(r.added)).replace('{failed}',String((r.failed||[]).length))));
    for(const f of r.failed||[]){const p=text('p','err muted','');p.dir='auto';p.textContent=f.title+': '+SailLocale.errorText(f.reason);box.append(p)}
  }
}
async function plPoll(){
  clearTimeout(playlistTimer);
  let r;try{r=await api('playlist-status',{})}catch(e){return}
  plRenderProgress(r);
  playlistBusy=!!r.running;plUpdateSelected();
  if(r.running)playlistTimer=setTimeout(plPoll,1200);
  else{await refresh();plFillRecent()}
}
async function plAdd(start){
  if(!playlistState||playlistBusy)return;
  const mode=el('plMode').value,q=el('plQuality').value;
  const items=playlistState.entries.filter(e=>!e.unavailable&&e.on).map(e=>{
    let quality=q;
    if(mode==='audio')quality='audio';
    else if(mode==='each'){const s=document.querySelector('#playlistList select[data-index="'+e.index+'"]');if(s)quality=s.value}
    return {Index:e.index,Quality:quality};
  });
  if(!items.length){toast(st('Select at least one video.'),true);return}
  playlistBusy=true;plUpdateSelected();
  try{
    await api('playlist-add',{Inspection:playlistState.token,Folder:el('plFolder').value.trim(),Subfolder:el('plSubfolder').checked,Number:el('plNumber').checked,Start:start,Items:items});
    plPoll();
  }catch(e){playlistBusy=false;plUpdateSelected();toast(SailLocale.errorText(e.message),true)}
}
el('playlistStart').onclick=()=>plAdd(true);
el('playlistQueue').onclick=()=>plAdd(false);

// About > Updates: check, download and verify. Nothing is installed by Sail.
let updateLatest=null,updateTimer=0,updateReady='',updateWantInstall=false,updateWaitIdle=false,updateSkipWarn=false;
function updateButtons(running,done){el('updateCheck').disabled=running;el('updateCancel').hidden=!running;el('updateDownload').hidden=running||done||!updateLatest||!updateLatest.newer;el('updateOpen').hidden=!done;el('updateInstall').hidden=!done||!updateReady}
function updateShowVersion(){if(typeof state!=='undefined'&&state)el('updateVersion').textContent=state.version}
el('updateCheck').onclick=async()=>{
  el('updateStatus').textContent=st('Checking for updates...');updateButtons(true,false);updateShowVersion();
  try{
    const r=await api('sail-update',{Action:'check'});
    updateLatest=r.outcome==='newer'&&!r.releaseOnly?r:null;
    el('updateRelease').hidden=!(r.outcome==='newer'&&r.releaseOnly);
    const t=el('updateStatus');
    if(r.outcome==='newer'&&!r.releaseOnly)updateShowDialog(r);
    if(r.outcome==='newer')t.textContent=st('A newer version is available: {latest}. This version: {version}.').replace('{latest}',r.latest.version).replace('{version}',r.current)+(r.latest.size?' ('+size(r.latest.size)+')':'');
    else if(r.outcome==='pending')t.textContent=st('Version {v0} is published, but its package is not ready or cannot be verified yet. Nothing to download. Try again later.',{v0:r.pendingVersion});
    else if(r.outcome==='nopackage')t.textContent=st('Version {v0} is published, but it has no package Sail can verify yet. Try again later.',{v0:r.pendingVersion});
    else if(r.outcome==='none')t.textContent=st('No Sail release has been published yet.');
    else t.textContent=st('Sail is up to date. This version: {version}.').replace('{version}',r.current);
  }catch(e){updateLatest=null;el('updateStatus').textContent=SailLocale.errorText(e.message)}
  updateButtons(false,false);
};
async function updatePoll(){
  clearTimeout(updateTimer);
  let s;try{s=await api('sail-update',{Action:'status'})}catch(e){return}
  if(s.running){
    el('updateStatus').textContent=st('Downloading {done} of {total}').replace('{done}',size(s.done)).replace('{total}',size(s.total));
    if(el('updateDialog').open&&updateDialogMode==='downloading'){el('updateDialogLine').textContent=el('updateStatus').textContent;el('updateDialogBar').max=s.total||1;el('updateDialogBar').value=s.done||0}
    updateButtons(true,false);updateTimer=setTimeout(updatePoll,800);return;
  }
  if(s.error){updateWantInstall=false;el('updateStatus').textContent=SailLocale.errorText(s.error);if(el('updateDialog').open&&updateDialogMode==='downloading')updateDialogSet('error',SailLocale.errorText(s.error));updateButtons(false,false);return}
  if(s.path){updateReady=s.tag;if(updateWantInstall){if(updateWaitIdle&&updateRunningCount()>0){el('updateStatus').textContent=st('Downloaded and checked. Sail will update by itself when your running downloads finish.');updateButtons(true,false);updateTimer=setTimeout(updatePoll,1500);return}updateWaitIdle=false;updateWantInstall=false;el('updateStatus').textContent=st('Sail is closing to install the update and will start again by itself.');if(el('updateDialog').open)updateDialogSet('installing',st('Sail is closing to install the update and will start again by itself.'));updateDoInstall();return}el('updateStatus').textContent=st('Downloaded and checked against its published checksum. Press Install and restart to update. Your settings and downloads stay as they are.');if(el('updateDialog').open&&updateDialogMode==='downloading')updateDialogSet('ready',st('Sail will close and start again by itself. Running downloads ({n}) are paused and continue afterwards. Your settings and downloads stay as they are. Continue?',{n:updateRunningCount()}));updateButtons(false,true)}
}
// The dialog carries the whole flow: offer (notes) -> downloading (progress) -> ready (one confirmation) -> restart.
let updateDialogMode='',updateWarned=false;
const updateWarnText=()=>st('Running downloads: {n}. The restart pauses them, and they continue by themselves after Sail starts again.',{n:updateRunningCount()});
function updateDialogSet(mode,line){
  updateDialogMode=mode;
  const offer=mode==='offer';
  el('updateDialogNotes').hidden=!offer;el('updateDialogHead').hidden=!offer;el('updateDialogFoot').hidden=!(offer||mode==='warn');
  el('updateDialogBar').hidden=mode!=='downloading';
  el('updateDialogGo').hidden=!(offer||mode==='error'||mode==='warn');
  el('updateDialogGo').textContent=st(mode==='error'?'Try again':mode==='warn'?'Pause downloads and update now':'Download and install');
  el('updateDialogWait').hidden=mode!=='warn';
  el('updateDialogInstall').hidden=mode!=='ready';
  if(mode==='installing'){el('updateDialogGo').hidden=true;el('updateDialogCancel').hidden=true}else el('updateDialogCancel').hidden=false;
  el('updateDialogCancel').textContent=st(mode==='ready'?'Not now':'Cancel');
  if(line!==undefined)el('updateDialogLine').textContent=line;
}
function updateShowDialog(r){
  updateDialogSet('offer',st('A newer version is available: {latest}. This version: {version}.').replace('{latest}',r.latest.version).replace('{version}',r.current)+(r.latest.size?' ('+size(r.latest.size)+')':''));
  el('updateDialogHead').textContent=st("What's new in {v0}",{v0:r.latest.version});
  el('updateDialogNotes').textContent=r.latest.notes||st('No release notes were published for this version.');
  updateWarned=updateRunningCount()>0;
  el('updateDialogFoot').textContent=updateWarned?updateWarnText():st('Release notes are shown as published, in English.');
  try{el('updateDialog').showModal()}catch(e){}
}
let updateDismissed='',autoUpdateDone=false;
el('updateDialogCancel').onclick=async()=>{
  updateDismissed=updateLatest&&updateLatest.latest?updateLatest.latest.tag:'';
  const wasDownloading=updateDialogMode==='downloading';
  el('updateDialog').close();
  if(wasDownloading){updateWantInstall=false;try{await api('sail-update',{Action:'cancel'})}catch(e){}}};
el('autoUpdateCheck').onchange=async()=>{const on=el('autoUpdateCheck').checked;try{await api('auto-update-check',{NoAutoUpdateCheck:!on});if(state&&state.state)state.state.NoAutoUpdateCheck=!on}catch(e){toast(SailLocale.errorText(e.message),true);el('autoUpdateCheck').checked=!(state&&state.state&&state.state.NoAutoUpdateCheck)}};
function updateAutoSync(){if(!state||!state.state||document.activeElement===el('autoUpdateCheck'))return;el('autoUpdateCheck').checked=!state.state.NoAutoUpdateCheck}
// Automatic check once per window start: silent unless a newer version exists.
async function updateAutoCheck(){
  if(autoUpdateDone||!state||!state.state||state.state.NoAutoUpdateCheck)return;autoUpdateDone=true;
  try{
    const r=await api('sail-update',{Action:'check',Auto:true});
    if(r.skipped||r.outcome!=='newer')return;
    updateLatest=r.releaseOnly?null:r;el('updateRelease').hidden=!r.releaseOnly;updateShowVersion();updateButtons(false,false);
    el('updateStatus').textContent=st('A newer version is available: {latest}. This version: {version}.').replace('{latest}',r.latest.version).replace('{version}',r.current)+(r.latest.size?' ('+size(r.latest.size)+')':'');
    if(!r.releaseOnly&&r.latest.tag!==updateDismissed&&!document.querySelector('dialog[open]'))updateShowDialog(r);
  }catch(e){}
}
setTimeout(updateAutoCheck,6000);setInterval(updateAutoSync,1500);
el('updateDialogWait').onclick=()=>{
  updateWaitIdle=true;updateSkipWarn=true;el('updateDialog').close();el('updateDownload').click()};
el('updateDialogGo').onclick=()=>{
  if(updateDialogMode==='offer'&&!updateWarned&&updateRunningCount()>0){updateWarned=true;updateDialogSet('warn',updateWarnText());el('updateDialogFoot').textContent=updateWarnText();return}
  updateDialogSet('downloading',st('Downloading {done} of {total}').replace('{done}',size(0)).replace('{total}',size(updateLatest&&updateLatest.latest?updateLatest.latest.size:0)));el('updateDownload').click()};
el('updateDownload').onclick=async()=>{
  if(!updateLatest||!updateLatest.newer)return;
  // Both entry points use the dialog, so the flow is the same: progress, one confirmation, restart.
  if(!el('updateDialog').open&&!updateSkipWarn&&updateRunningCount()>0){updateWarned=true;updateDialogSet('warn',updateWarnText());el('updateDialogFoot').textContent=updateWarnText();try{el('updateDialog').showModal()}catch(e){}return}
  if(!el('updateDialog').open){updateDialogSet('downloading',st('Downloading {done} of {total}').replace('{done}',size(0)).replace('{total}',size(updateLatest.latest.size||0)));try{el('updateDialog').showModal()}catch(e){}}
  updateWantInstall=true;updateSkipWarn=false;
  try{await api('sail-update',{Action:'download',Tag:updateLatest.latest.tag});updateButtons(true,false);updatePoll()}
  catch(e){updateWantInstall=false;const m=SailLocale.errorText(e.message);el('updateStatus').textContent=m;if(el('updateDialog').open)updateDialogSet('error',m)}
};
el('updateCancel').onclick=async()=>{const waiting=updateWaitIdle;updateWantInstall=false;updateWaitIdle=false;try{await api('sail-update',{Action:'cancel'})}catch(e){}if(waiting){clearTimeout(updateTimer);el('updateStatus').textContent=st('Downloaded and checked against its published checksum. Press Install and restart to update. Your settings and downloads stay as they are.');updateButtons(false,true)}};
async function updateDoInstall(){
  if(!updateReady)return;
  el('updateInstall').disabled=true;el('updateDialogInstall').disabled=true;
  try{await api('sail-update',{Action:'install',Tag:updateReady});el('updateStatus').textContent=st('Sail is closing to install the update and will start again by itself.');if(el('updateDialog').open)el('updateDialogLine').textContent=st('Sail is closing to install the update and will start again by itself.')}
  catch(e){el('updateInstall').disabled=false;el('updateDialogInstall').disabled=false;el('updateStatus').textContent=SailLocale.errorText(e.message);if(el('updateDialog').open)el('updateDialogLine').textContent=SailLocale.errorText(e.message)}
}
function updateRunningCount(){return((state&&state.state&&state.state.Jobs)||[]).filter(j=>j.Running&&j.Status!=='complete').length}
el('updateInstall').onclick=async()=>{
  if(!updateReady)return;
  updateDoInstall();
};
el('updateDialogInstall').onclick=updateDoInstall;
async function updateNotice(){
  let r;try{r=await api('sail-update',{Action:'notice'})}catch(e){return}
  const n=r&&r.notice;if(!n)return;
  if(n.kind==='updated'){toast(st('Sail was updated from {from} to {to}.',{from:n.from,to:n.to}));if(n.extension)setTimeout(()=>toast(st("The browser extension files were updated. Reload the extension on your browser's extensions page, or restart the browser.")),4000)}
  else if(n.kind==='rolledback')toast(st('The update to {to} did not work and was undone. You are using {from} again. Reason: {reason}',{to:n.to,from:n.from,reason:SailLocale.errorText(n.reason)}),true);
}
setTimeout(updateNotice,2500);
el('updateRelease').onclick=async()=>{try{await api('sail-update',{Action:'open-release'})}catch(e){toast(SailLocale.errorText(e.message),true)}};
el('updateOpen').onclick=async()=>{try{await api('sail-update',{Action:'open-folder'})}catch(e){toast(SailLocale.errorText(e.message),true)}};
for(const b of document.querySelectorAll('[data-tab="about"]'))b.addEventListener('click',updateShowVersion);

tabSnapshot();
refresh();
setInterval(refresh, 1500);
setTimeout(()=>{if(typeof toolsLaunchCheck==='function')toolsLaunchCheck()},1500);
// Icons: Lucide (https://lucide.dev), ISC license; see About.
const iconSvg = {
 "downloads": "<path d=\"M12 15V3\" /> <path d=\"M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4\" /> <path d=\"m7 10 5 5 5-5\" />",
 "queues": "<path d=\"M11 5h10\" /> <path d=\"M11 12h10\" /> <path d=\"M11 19h10\" /> <path d=\"M4 4h1v5\" /> <path d=\"M4 9h2\" /> <path d=\"M6.5 20H3.4c0-1 2.6-1.925 2.6-3.5a1.5 1.5 0 0 0-2.6-1.02\" />",
 "new": "<path d=\"M5 12h14\" /> <path d=\"M12 5v14\" />",
 "media": "<path d=\"M5 5a2 2 0 0 1 3.008-1.728l11.997 6.998a2 2 0 0 1 .003 3.458l-12 7A2 2 0 0 1 5 19z\" />",
 "batch": "<path d=\"M15 2h-4a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2V8\" /> <path d=\"M16.706 2.706A2.4 2.4 0 0 0 15 2v5a1 1 0 0 0 1 1h5a2.4 2.4 0 0 0-.706-1.706z\" /> <path d=\"M5 7a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h8a2 2 0 0 0 1.732-1\" />",
 "theme": "<path d=\"M12 22a1 1 0 0 1 0-20 10 9 0 0 1 10 9 5 5 0 0 1-5 5h-2.25a1.75 1.75 0 0 0-1.4 2.8l.3.4a1.75 1.75 0 0 1-1.4 2.8z\" /> <circle cx=\"13.5\" cy=\"6.5\" r=\".5\" fill=\"currentColor\" /> <circle cx=\"17.5\" cy=\"10.5\" r=\".5\" fill=\"currentColor\" /> <circle cx=\"6.5\" cy=\"12.5\" r=\".5\" fill=\"currentColor\" /> <circle cx=\"8.5\" cy=\"7.5\" r=\".5\" fill=\"currentColor\" />",
 "toolbar": "<path d=\"M10 5H3\" /> <path d=\"M12 19H3\" /> <path d=\"M14 3v4\" /> <path d=\"M16 17v4\" /> <path d=\"M21 12h-9\" /> <path d=\"M21 19h-5\" /> <path d=\"M21 5h-7\" /> <path d=\"M8 10v4\" /> <path d=\"M8 12H3\" />",
 "appearance": "<rect width=\"7\" height=\"7\" x=\"3\" y=\"3\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"3\" y=\"14\" rx=\"1\" /> <path d=\"M14 4h7\" /> <path d=\"M14 9h7\" /> <path d=\"M14 15h7\" /> <path d=\"M14 20h7\" />",
 "storage": "<path d=\"M10 16h.01\" /> <path d=\"M2.212 11.577a2 2 0 0 0-.212.896V18a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-5.527a2 2 0 0 0-.212-.896L18.55 5.11A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z\" /> <path d=\"M21.946 12.013H2.054\" /> <path d=\"M6 16h.01\" />",
 "categories": "<rect width=\"7\" height=\"7\" x=\"3\" y=\"3\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"14\" y=\"3\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"14\" y=\"14\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"3\" y=\"14\" rx=\"1\" />",
 "downloadProxy": "<circle cx=\"12\" cy=\"12\" r=\"10\" /> <path d=\"M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20\" /> <path d=\"M2 12h20\" />",
 "downloadQuota": "<path d=\"m12 14 4-4\" /> <path d=\"M3.34 19a10 10 0 1 1 17.32 0\" />",
 "userAgent": "<rect width=\"20\" height=\"14\" x=\"2\" y=\"3\" rx=\"2\" /> <line x1=\"8\" x2=\"16\" y1=\"21\" y2=\"21\" /> <line x1=\"12\" x2=\"12\" y1=\"17\" y2=\"21\" />",
 "settings": "<path d=\"M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915\" /> <circle cx=\"12\" cy=\"12\" r=\"3\" />",
 "tools": "<path d=\"M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.106-3.105c.32-.322.863-.22.983.218a6 6 0 0 1-8.259 7.057l-7.91 7.91a1 1 0 0 1-2.999-3l7.91-7.91a6 6 0 0 1 7.057-8.259c.438.12.54.662.219.984z\" />",
 "browser": "<rect x=\"2\" y=\"4\" width=\"20\" height=\"16\" rx=\"2\" /> <path d=\"M10 4v4\" /> <path d=\"M2 8h20\" /> <path d=\"M6 4v4\" />",
 "about": "<circle cx=\"12\" cy=\"12\" r=\"10\" /> <path d=\"M12 16v-4\" /> <path d=\"M12 8h.01\" />",
 "developer": "<path d=\"M12 19h8\" /> <path d=\"m4 17 6-6-6-6\" />",
 "help": "<circle cx=\"12\" cy=\"12\" r=\"10\" /> <path d=\"M9 9.5a3 2.5 0 016 0c0 2-2 2-3 3.5\" /> <path d=\"M12 17h.01\" />"
};
for (const b of document.querySelectorAll('[data-tab]')) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  for (const [k, v] of Object.entries({
    viewBox: '0 0 24 24',
    width: '18',
    height: '18',
    fill: 'none',
    stroke: 'currentColor',
    'stroke-width': '1.75',
    'stroke-linecap': 'round',
    'stroke-linejoin': 'round',
    'aria-hidden': 'true'
  })) svg.setAttribute(k, v);
  svg.innerHTML = iconSvg[b.dataset.tab] || '';
  svg.style.verticalAlign = 'middle';
  svg.style.marginInlineEnd = '11px';
  b.prepend(svg);
}
el('createQueue').onclick = async () => {
  const r = await action('managed-queue', {
    Action: 'create',
    Name: el('queueName').value,
    Folder: el('queueFolder').value,
    Concurrent: Number(el('queueConcurrent').value)
  });
  if (r) {
    el('createQueue').closest('details').open = false;
    el('queueName').value = '';
  }
};
let selectedQueue = "main";
function queueName(q) {
  return q?.ID === 'main' && q.Name === 'Main queue' ? st('Main queue') : q?.Name || st('Main queue');
}
function renderQueues() {
  const box = el('queueList');
  if (box.contains(document.activeElement) && ['INPUT', 'SELECT', 'TEXTAREA'].includes(document.activeElement.tagName)) return;
  box.replaceChildren();
  for (const choice of state.state.Queues || []) {
    button(box, queueName(choice) + ' · ' + (choice.Running ? st("Running") : choice.StartAt ? st("Scheduled") : st("Held")), () => {
      selectedQueue = choice.ID;
      renderQueues();

    }, choice.ID === selectedQueue ? 'primary' : '').dataset.queueId = choice.ID;
  }
  for (const q of (state.state.Queues || []).filter(q => q.ID === selectedQueue)) {
    const card = text('article', 'panel', ''),
      h = text('h2', '', queueName(q));
    if((state.state.Jobs||[]).some(j=>j.QueueID===q.ID&&j.BatchHeld)){card.append(text('p','notice',st('Batch held until explicit queue start or authorized scheduled release')));const armed=(state.state.Jobs||[]).filter(j=>j.QueueID===q.ID&&j.BatchHeld&&j.BatchReleaseScheduled).length;if(armed)card.append(text('p','notice',st('Batch entries armed for the next scheduled start')+': '+armed));const ar=text('div','actions','');const ab=button(ar,st('Release current batch at next scheduled start'),()=>{if(confirm(st('Release currently held batch entries at the next scheduled start? Later batches stay held. Changing the schedule clears this permission.')))action('managed-queue',{ID:q.ID,Action:'schedule-batch-release'})});ab.disabled=!(q.StartAt>Date.now()/1000||q.Recurring?.Enabled);card.append(ar)}
    card.append(h, text('p', 'muted', q.StartAt ? st("Scheduled {v0}", {
      v0: new Date(q.StartAt * 1000).toLocaleString(SailLocale.language)
    }) : q.Running ? st("Running") : st("Held")));
    if(!queueSettingsDrafts.has(q.ID))resetEditToken('managed-queue:'+q.ID);if(!recurringSettingsDrafts.has(q.ID))resetEditToken('recurring-queue:'+q.ID);
    const qd=queueSettingsDrafts.get(q.ID)||{name:queueName(q),folder:q.Folder,concurrent:q.Concurrent};
    const name = document.createElement('input');
    name.value = qd.name;
    name.dataset.original = q.Name;
    const folder = document.createElement('input');
    folder.value = qd.folder;
    const concurrency = document.createElement('input');
    concurrency.type = 'number';
    concurrency.min = 1;
    concurrency.max = 8;
    concurrency.value = qd.concurrent;
 const rememberQueue=()=>{qd.name=name.value;qd.folder=folder.value;qd.concurrent=concurrency.value;queueSettingsDrafts.set(q.ID,qd)};name.oninput=folder.oninput=concurrency.oninput=rememberQueue;
    const runRow = text('div', 'actions', ''), schedRow = text('div', 'actions', '');
    card.append(runRow);
    for (const [label, input] of [[st("Name"), name], [st("Default destination for new jobs"), folder], [st("Simultaneous files"), concurrency]]) {
      card.append(text('label', '', label), input);
    }
    ;
    const row = text('div', 'actions', '');
    button(row,st('Apply'),()=>jobSettingsTransaction('queue-'+q.ID,card,async()=>{const r=await action('managed-queue',{ExpectedSettingsToken:editToken('managed-queue:'+q.ID),Action:'save',ID:q.ID,Name:q.ID==='main'&&name.value===queueName(q)?q.Name:name.value,Folder:folder.value,Concurrent:Number(concurrency.value)});if(r){resetEditToken('managed-queue:'+q.ID);queueSettingsDrafts.delete(q.ID);await refresh()}}));
 button(row,st('Default'),()=>{folder.value=state.state.Folder;concurrency.value='1';rememberQueue()});button(row,st('Cancel'),()=>{resetEditToken('managed-queue:'+q.ID);const saved=state.state.Queues.find(x=>x.ID===q.ID);name.value=queueName(saved);folder.value=saved.Folder;concurrency.value=saved.Concurrent;rememberQueue()});
    card.append(row);
    {const sl=document.createElement('input');sl.type='number';sl.min=0;sl.max=1048576;sl.step=1;sl.value=String(Math.round((q.SpeedLimit||0)/1024));
     const sr=text('div','actions','');button(sr,st('Apply speed limit'),async()=>{try{await api('queue-speed',{ID:q.ID,QueueSpeedLimit:Math.round(Number(sl.value)*1024)});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}});
     card.append(text('label','',st('Queue speed limit in KB/s, 0 for no limit')),sl,sr)}
    button(runRow, st("Start queue"), () => action('managed-queue', {
      Action: 'start',
      ID: q.ID
    }), 'primary');
    button(runRow, st("Hold after active files"), () => action('managed-queue', {
      Action: 'hold',
      ID: q.ID
    }));
    button(runRow, st("Stop active files"), () => {
      if (confirm(st("Pause active files in this queue and hold it? Partial data will be kept."))) action('managed-queue', {
        Action: 'stop',
        ID: q.ID
      });
    });
    const time = document.createElement('input');
    time.type = 'datetime-local';
    card.append(text('label', '', st("Scheduled start, local time")), time, schedRow);
    button(schedRow, st("Schedule queue"), () => {
      const at = Math.floor(new Date(time.value).getTime() / 1000);
      if (!Number.isFinite(at)) {
        toast(st("Choose a future date and time"), true);
        return;
      }
      action('managed-queue', {
        Action: 'schedule',
        ID: q.ID,
        ScheduledAt: at
      });
    });
    if (q.ID !== 'main') button(runRow, st("Delete empty queue"), () => {
      if (confirm(st("Delete this empty queue? Files are never deleted."))) action('managed-queue', {
        Action: 'delete',
        ID: q.ID
      });
    }, 'danger');
    const recurring=text('details','panel','');recurring.open=!!recurringOpen.get(q.ID);recurring.addEventListener('toggle',()=>recurringOpen.set(q.ID,recurring.open));recurring.append(text('summary','',st('Repeating queue schedule')));
    const policy=q.Recurring,config=policy?.Schedule||{};
    const enabled=document.createElement('input');enabled.type='checkbox';enabled.style.width='18px';enabled.checked=!!policy?.Enabled;
    const zone=document.createElement('input');zone.value=config.Timezone||Intl.DateTimeFormat().resolvedOptions().timeZone||'UTC';
    const start=document.createElement('input');start.type='time';const wall=m=>String(Math.floor(m/60)).padStart(2,'0')+':'+String(m%60).padStart(2,'0');start.value=wall(config.StartMinute||0);
    const stop=document.createElement('input');stop.type='time';stop.value=config.StopMinute==null?'':wall(config.StopMinute);
    const weekdays=document.createElement('input');weekdays.value=(config.Weekdays||[]).join(',');
    const repeat=document.createElement('input');repeat.type='number';repeat.min='0';repeat.value=String((config.Repeat||0)/60000000000);
    const missed=document.createElement('select');missed.add(new Option(st('Skip missed starts'),'skip'));missed.add(new Option(st('Catch up latest within open window'),'catch_up'));missed.value=config.MissedPolicy||'skip';
    for(const [label,input] of [[st('Enable repeating schedule'),enabled],[st('Timezone (IANA)'),zone],[st('Start time'),start],[st('Stop time (optional)'),stop],[st('Weekdays: 0 Sunday to 6 Saturday; blank means daily'),weekdays],[st('Repeat every minutes; 0 means once per day'),repeat],[st('Missed starts'),missed]])recurring.append(text('label','',label),input);
    recurring.append(text('p','meta',st('Sail must stay open. Saving an enabled schedule holds future dispatch until its next start. Manual Start or Hold disables repetition. Stop pauses active files. Equal or earlier stop time means next day. Missing DST times are skipped; repeated times use the first occurrence.')));
    if(policy?.NextAt)recurring.append(text('p','meta',st('Next scheduled start')+': '+new Date(policy.NextAt).toLocaleString(SailLocale.language,{timeZone:config.Timezone})));
    if(policy?.Error)recurring.append(text('p','notice',st('Schedule could not be calculated')));
    const sd=recurringSettingsDrafts.get(q.ID);const scheduleInputs=[enabled,zone,start,stop,weekdays,repeat,missed];const rememberSchedule=()=>recurringSettingsDrafts.set(q.ID,scheduleInputs.map(n=>n.type==='checkbox'?n.checked:n.value));if(sd)scheduleInputs.forEach((n,i)=>{if(n.type==='checkbox')n.checked=sd[i];else n.value=sd[i]});scheduleInputs.forEach(n=>{n.oninput=rememberSchedule;n.onchange=rememberSchedule});
 const saveRepeat=text('div','actions','');button(saveRepeat,st('Apply'),()=>jobSettingsTransaction('queue-'+q.ID,recurring,async()=>{const minutes=v=>Number(v.split(':')[0])*60+Number(v.split(':')[1]);if(!start.value||!repeat.validity.valid||!/^([0-6](,[0-6])*)?$/.test(weekdays.value.trim())){toast(st('Check schedule times and weekdays.'),true);return}if(enabled.checked&&!confirm(st('Enable repeating schedule? This holds new dispatch until the next start and replaces any one-time queue start. Active files can finish.')))return;const result=await action('recurring-queue',{ExpectedSettingsToken:editToken('recurring-queue:'+q.ID),QueueID:q.ID,Recurring:{Enabled:enabled.checked,Schedule:{Timezone:zone.value,StartMinute:minutes(start.value),StopMinute:stop.value?minutes(stop.value):null,Weekdays:weekdays.value.trim()?weekdays.value.split(',').map(Number):[],Repeat:Math.round(Number(repeat.value)*60000000000),MissedPolicy:missed.value,LateGrace:60000000000}}});if(result){resetEditToken('recurring-queue:'+q.ID);recurringSettingsDrafts.delete(q.ID);await refresh()}}));button(saveRepeat,st('Default'),()=>{enabled.checked=false;zone.value=Intl.DateTimeFormat().resolvedOptions().timeZone||'UTC';start.value='00:00';stop.value='';weekdays.value='';repeat.value='0';missed.value='skip';rememberSchedule()});button(saveRepeat,st('Cancel'),()=>{resetEditToken('recurring-queue:'+q.ID);recurringSettingsDrafts.delete(q.ID);renderQueues()});recurring.append(saveRepeat);card.append(recurring);
    for (const j of state.state.Jobs || []) if ((j.QueueID || 'main') === q.ID) {
      const r = text('div', 'job', j.Name + ' · ' + statusLabel(j.Status));
      r.dataset.queueJob = j.ID;
      const move = document.createElement('select');
      for (const other of state.state.Queues || []) {
        const o = text('option', '', queueName(other));
        o.value = other.ID;
        o.selected = other.ID === q.ID;
        move.append(o);
      }
      ;
      move.disabled = j.Running;
      move.onchange = () => action('assign-queue', {
        ID: j.ID,
        QueueID: move.value
      });
      r.append(move);
      if (['queued', 'scheduled', 'paused'].includes(j.Status)) for (const dir of ['up', 'down']) button(r, dir === 'up' ? st("Move up") : st("Move down"), () => action('queue', {
        ID: j.ID,
        Action: dir
      }));
      card.append(r);
    }
    if(jobSettingsBusy.has('queue-'+q.ID))card.querySelectorAll('button,input,select,textarea').forEach(n=>n.disabled=true);
    box.append(card);
  }
}
document.addEventListener("sail-language", () => {
 if(state)downloadSelectionState();
 el("toast").style.display="none";
  if (el("helpFrame").src) el("helpFrame").src = base + "help?language=" + SailLocale.language;
  el("queueList").replaceChildren();
  refresh();
  if (reviewID && el("reviewDialog").open) {
    const current = reviewID;
    const description=el("reviewDescription").value,name = el("reviewName").value,
      folder = el("reviewFolder").value,
      time = el("reviewTime").value,
      queue = el("reviewQueue").value,category=el('reviewCategory').value;
    openReview(current);
    el("reviewName").value = name;el("reviewDescription").value=description;
    el("reviewFolder").value = folder;
    el("reviewTime").value = time;
    el("reviewQueue").value = queue;el("reviewCategory").value=category;compactSummary();
  }
});

let storageBusy=false;
async function storageTransaction(fn){if(storageBusy)return;storageBusy=true;const controls=[...el('storage').querySelectorAll('button,input')];controls.forEach(n=>n.disabled=true);try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{controls.forEach(n=>n.disabled=false);storageBusy=false}}
el('browseTemporary').onclick=()=>browse('temporaryFolder');
el('temporaryDefault').onclick=()=>{el('temporaryFolder').value=''};
el('temporaryCancel').onclick=()=>storageTransaction(async()=>{await refresh();el('temporaryFolder').value=state.state.TemporaryFolder||'';resetEditToken('temporary-storage')});
el('temporaryApply').onclick=()=>storageTransaction(async()=>{await api('temporary-storage',{TemporaryFolder:el('temporaryFolder').value.trim(),ExpectedSettingsToken:editToken('temporary-storage')});await refresh();el('temporaryFolder').value=state.state.TemporaryFolder||'';resetEditToken('temporary-storage')});

el('reviewDescription').addEventListener('input',()=>el('reviewDescription').setCustomValidity(''));

let filenameSuggestionBusy=false,filenameSuggestionSerial=0;
el('suggestFilename').onclick=async()=>{
 if(filenameSuggestionBusy)return;
 const serial=filenameSuggestionSerial,id=reviewID,name=el('reviewName').value,folder=el('reviewFolder').value;
 filenameSuggestionBusy=true;el('suggestFilename').disabled=true;
 try{const result=await api('suggest-filename',{ID:id,Name:name,Folder:folder});
 if(serial===filenameSuggestionSerial&&reviewID===id&&el('reviewDialog').open&&el('reviewName').value===name&&el('reviewFolder').value===folder){el('reviewName').value=result.name;el('reviewError').textContent=''}
 }catch(e){if(serial===filenameSuggestionSerial&&reviewID===id&&el('reviewDialog').open)el('reviewError').textContent=SailLocale.errorText(e.message)}
 finally{filenameSuggestionBusy=false;el('suggestFilename').disabled=false}
};

function compactSummary(){const o=id=>{const s=el(id);return s&&s.selectedOptions&&s.selectedOptions[0]?s.selectedOptions[0].textContent:''};const parts=[];if(o('reviewCategory'))parts.push(st('Category')+': '+o('reviewCategory'));if(o('reviewQueue'))parts.push(st('Queue')+': '+o('reviewQueue'));el('reviewCompactSummary').textContent=parts.join(' · ')}
['reviewCategory','reviewQueue'].forEach(id=>el(id).addEventListener('change',compactSummary));
let compactPending=null,compactSeq=0,compactChain=Promise.resolve();
let startDialogChain=Promise.resolve(),startDialogSeq=0,startDialogPending=null;
let dupChain=Promise.resolve(),dupSeq=0,dupPending=null;
el('duplicateLinks').onchange=()=>{const v=el('duplicateLinks').value,seq=++dupSeq;dupPending=v;dupChain=dupChain.then(()=>api('duplicate-links',{DuplicateLinks:v})).then(()=>{if(state.state)state.state.DuplicateLinks=v;if(seq===dupSeq)dupPending=null},e=>{if(seq===dupSeq){dupPending=null;toast(SailLocale.errorText(e.message),true);el('duplicateLinks').value=(state.state&&state.state.DuplicateLinks)||'ask'}})};
let autoToolsPending=null;
if (el('autoTools')) el('autoTools').onchange = async () => { const on = el('autoTools').checked; autoToolsPending = on; try { await api('auto-tools', { NoAutoTools: !on }); if (state.state) state.state.NoAutoTools = !on; } catch (e) { toast(SailLocale.errorText(e.message), true); el('autoTools').checked = !(state.state && state.state.NoAutoTools); } finally { autoToolsPending = null; } };
let notificationsPending=null;
el('showNotifications').onchange=async()=>{const show=el('showNotifications').checked;notificationsPending=show;try{await api('notifications',{HideNotifications:!show});if(state.state)state.state.HideNotifications=!show}catch(e){toast(SailLocale.errorText(e.message),true);el('showNotifications').checked=!(state.state&&state.state.HideNotifications)}finally{notificationsPending=null}};
el('startDialog').onchange=()=>{const show=el('startDialog').checked,seq=++startDialogSeq;startDialogPending=show;startDialogChain=startDialogChain.then(()=>api('start-dialog',{SkipStartDialog:!show})).then(()=>{if(state.state)state.state.SkipStartDialog=!show;if(seq===startDialogSeq)startDialogPending=null},e=>{if(seq===startDialogSeq){startDialogPending=null;toast(SailLocale.errorText(e.message),true);el('startDialog').checked=!(state.state&&state.state.SkipStartDialog)}})};
function applyCompactReview(){compactSummary();let on=compactPending!==null?compactPending:!!(state.state&&state.state.CompactReview);el('reviewCompact').checked=on;el('reviewDialog').classList.toggle('compact',on)}
el('reviewCompact').onchange=()=>{el('reviewCompactNote').textContent='';if(el('reviewCompact').checked&&!el('zipPreviewCancel').classList.contains('hidden')){el('zipPreviewCancel').click();el('reviewCompactNote').textContent=st('ZIP preview canceled. The download is still awaiting review.')}el('reviewDialog').classList.toggle('compact',el('reviewCompact').checked);const want=el('reviewCompact').checked,seq=++compactSeq;compactPending=want;compactChain=compactChain.then(()=>api('compact-review',{CompactReview:want})).then(()=>{if(state.state)state.state.CompactReview=want;if(seq===compactSeq)compactPending=null},e=>{if(seq===compactSeq){compactPending=null;toast(SailLocale.errorText(e.message),true);const saved=!!(state.state&&state.state.CompactReview);el('reviewCompact').checked=saved;el('reviewDialog').classList.toggle('compact',saved)}})};
new MutationObserver(()=>{if(el('reviewDialog').open)applyCompactReview()}).observe(el('reviewDialog'),{attributes:true,attributeFilter:['open']});
let moveAsideBusy=false;
el('moveAside').onclick=async()=>{
 if(moveAsideBusy)return;
 const id=reviewID,name=el('reviewName').value,folder=el('reviewFolder').value;
 moveAsideBusy=true;el('moveAside').disabled=true;
 try{const plan=await api('move-existing-aside',{ID:id,Name:name,Folder:folder,Execute:false});
 if(reviewID!==id||!el('reviewDialog').open)return;
 if(!confirm(st('Rename the existing file {from} to {to}? Nothing is deleted or overwritten. The download will then use the original name.').replace('{from}','"'+plan.from+'"').replace('{to}','"'+plan.to+'"')))return;
 await api('move-existing-aside',{ID:id,Name:name,Folder:folder,To:plan.to,Identity:plan.identity,Execute:true});
 if(reviewID===id&&el('reviewDialog').open)el('reviewError').textContent=''
 }catch(e){if(reviewID===id&&el('reviewDialog').open)el('reviewError').textContent=SailLocale.errorText(e.message)}
 finally{moveAsideBusy=false;el('moveAside').disabled=false}
};

// Connection presets: only fill the connection count field. Saving still goes through the normal validated settings call.
(function(){
 const inp=document.getElementById('maxConnections');if(!inp||document.getElementById('connPreset'))return;
 const sel=document.createElement('select');sel.id='connPreset';
 const opts=[['','Custom'],['1','Slow or unstable line (1)'],['4','Typical line (4)'],['8','Fast broadband (8)'],['16','Very fast line (16)']];
 for(const [v,t] of opts){const o=document.createElement('option');o.value=v;o.setAttribute('data-i18n',t);o.textContent=t;sel.appendChild(o)}
 const lab=document.createElement('label');const sp=document.createElement('span');sp.setAttribute('data-i18n','Connection preset');sp.textContent='Connection preset';lab.appendChild(sp);
 inp.insertAdjacentElement('afterend',sel);inp.insertAdjacentElement('afterend',lab);
 const sync=()=>{const v=String(Number(inp.value));sel.value=opts.some(o=>o[0]===v)?v:''};
 sel.onchange=()=>{if(sel.value){inp.value=sel.value;inp.dispatchEvent(new Event('input',{bubbles:true}))}};
 inp.addEventListener('input',sync);
 new MutationObserver(sync).observe(inp,{attributes:true});
 setInterval(sync,1000);sync();
})();

const AUTH_REFUSED = 'The site refused access and may need you to sign in. For a browser download, use Return to browser. For a link you added in Sail, add the link again as a new download in New download and choose a saved login there.';
async function openAuthRetry(j) {
  let r;
  try { r = await api('credentials', { Action: 'list' }); } catch (e) { toast(SailLocale.errorText(e.message), true); return; }
  let origin = '';
  try { origin = new URL(j.URL).origin.toLowerCase(); } catch {}
  const logins = (r.Logins || []).filter(l => String(l.origin).toLowerCase() === origin);
  if (!logins.length) { toast(st('No saved login for this site. Save one in Saved logins first.'), true); return; }
  const sel = el('authRetryLogin');
  sel.replaceChildren();
  for (const l of logins) { const o = document.createElement('option'); o.value = l.id; o.textContent = l.username + ' @ ' + l.origin; sel.append(o); }
  sel.selectedIndex = -1;
  el('authRetryGo').disabled = true;
  el('authRetryGo').dataset.job = j.ID;
  if (!el('authRetryDialog').open) el('authRetryDialog').showModal();
}
el('authRetryLogin').onchange = () => { el('authRetryGo').disabled = !el('authRetryLogin').value; };
el('authRetryCancel').onclick = () => el('authRetryDialog').close();
el('authRetryGo').onclick = async () => {
  const id = el('authRetryGo').dataset.job, cred = el('authRetryLogin').value;
  if (!id || !cred) return;
  el('authRetryGo').disabled = true;
  try { await api('job-login', { LoginRetryID: id, Credential: cred }); el('authRetryDialog').close(); }
  catch (e) { toast(SailLocale.errorText(e.message), true); el('authRetryGo').disabled = false; }
};

// Off until the server route is enabled (fresh staging identity). Must match loginRetryEnabled in main.go.
var LOGIN_RETRY_ENABLED = false;

{
  // Hidden detail in About: five quick taps on the creator's avatar make it do a flip. No text, nothing saved or sent.
  const av = document.querySelector('.credit-avatar');
  let taps = 0, last = 0;
  // A single click opens the creator's GitHub profile; quick repeated taps (the flip) do not.
  let openTimer = 0;
  if (av) { av.title = 'github.com/PandaBoss70'; av.addEventListener('click', () => { clearTimeout(openTimer); openTimer = setTimeout(() => api('sail-update', { Action: 'open-creator' }).catch(() => {}), 450); }); }
  if (av) av.addEventListener('click', () => {
    const now = Date.now();
    taps = now - last < 1500 ? taps + 1 : 1;
    last = now;
    if (taps >= 5) {
      taps = 0;
      av.classList.remove('flip');
      void av.offsetWidth;
      av.classList.add('flip');
      setTimeout(() => av.classList.remove('flip'), 1000);
    }
  });
}

{
  const copyLog = el('copyLog'), openLog = el('openLogFolder'), status = el('logStatus');
  if (copyLog) copyLog.onclick = async () => {
    try {
      const r = await api('app-log');
      el('logPath').textContent = r.Path;
      let ok = false;
      try { await navigator.clipboard.writeText(r.Text); ok = true; } catch (e) {}
      if (!ok) {
        const t = document.createElement('textarea');
        t.value = r.Text;
        t.style.position = 'fixed';
        t.style.opacity = '0';
        document.body.appendChild(t);
        t.select();
        ok = document.execCommand('copy');
        t.remove();
      }
      status.textContent = ok ? st('Log copied.') : st('The log could not be copied. Use Open log folder instead.');
    } catch (e) { status.textContent = SailLocale.errorText(e.message); }
  };
  if (openLog) openLog.onclick = async () => {
    try { await api('open-log-folder', {}); status.textContent = ''; } catch (e) { status.textContent = SailLocale.errorText(e.message); }
  };
}

async function loadLogView() {
  const view = el('logView'), status = el('logStatus');
  if (!view) return;
  try {
    const r = await api('app-log');
    el('logPath').textContent = r.Path;
    view.value = r.Text;
    view.scrollTop = view.scrollHeight;
  } catch (e) { status.textContent = SailLocale.errorText(e.message); }
}
if (el('refreshLog')) el('refreshLog').onclick = loadLogView;
