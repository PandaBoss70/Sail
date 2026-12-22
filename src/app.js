'use strict';
let trAssocBusy=false;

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
for (const k of ['preflight', 'progress', 'quality', 'complete', 'playlistdone', 'torrentadd', 'watch']) if (hash.has(k)) {
  auxKind = k;
  auxID = hash.get(k);
  document.body.classList.add('aux');
  if (k === 'torrentadd') document.body.classList.add('auxtorrent');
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
  window.sailLogViewError = (message) => report('view-error', {Message: String(message || '').slice(0, 300)});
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
const SETTINGS_GROUP=['settings','theme','toolbar','appearance','storage','categories','smartRules','downloadProxy','downloadQuota','userAgent','torrentSettings'];
function tab(id) {
  if(id!==currentTabId){const left=currentTabId;currentTabId=id;try{resetLeftTab(left)}catch(e){}}
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === id));
  document.querySelectorAll('[data-tab]').forEach(b => b.classList.toggle('active', b.dataset.tab === id));
  const inSettings=SETTINGS_GROUP.includes(id);
  document.querySelector('nav [data-tab="settings"]')?.classList.toggle('active',inSettings);
  document.querySelector('main')?.classList.toggle('settings-mode',inSettings);
  if(el('settingsNav'))el('settingsNav').hidden=!inSettings;
  if (id === 'torrentSettings') { try { loadSubFonts(); loadSubKeyState(); loadMetaKeyState() } catch (e) {} }
  if (id === 'help') el('helpFrame').src = base + 'help';
  if (id === 'developer' && typeof loadLogView === 'function') loadLogView();
  try { refreshPortInUse() } catch (e) {}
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
// Every table in the app sorts when a column header is clicked: the first click groups identical values
// together in ascending order, the second reverses those groups, the third goes back to the table's own order.
// The choice is kept per table and re-applied whenever rows change, so a redraw never loses it.
const tableSorts = new Map((() => { try { return Object.entries(JSON.parse(localStorage.getItem('sail.tableSorts.v1') || '{}')) } catch (e) { return [] } })());
function tableSortSave() { try { localStorage.setItem('sail.tableSorts.v1', JSON.stringify(Object.fromEntries(tableSorts))) } catch (e) {} }
const SORT_SIZE = { b: 1, kb: 1e3, mb: 1e6, gb: 1e9, tb: 1e12, kib: 1024, mib: 1048576, gib: 1073741824, tib: 1099511627776 };
function tableSortKey(table) {
  if (table.dataset.sailSort) return table.dataset.sailSort;
  const labels = [...(table.rows[0]?.cells || [])].map(c => c.textContent.trim()).join('|');
  return (table.closest('.view')?.id || '') + '#' + labels;
}
// Numbers sort as numbers, sizes and speeds by their real byte value, everything else as text in the
// interface language, so "1.2 GB" lands above "900 MB" and equal statuses sit together.
// A status column sorts in the order a download moves through its states, not alphabetically, so Queued sits
// above Downloading and Complete sits above Failed however the interface language spells them.
let statusRanks = null;
function statusRank(text) {
  if (!statusRanks) {
    const order = ['queued', 'waiting', 'scheduled', 'pending', 'connecting', 'downloading', 'finalizing', 'paused', 'stopped', 'complete', 'error', 'canceled'];
    statusRanks = new Map();
    order.forEach((key, i) => {
      const label = String(statusLabel(key)).toLowerCase();
      if (!statusRanks.has(label)) statusRanks.set(label, i + 1);
    });
  }
  return statusRanks.get(text);
}
function sortableValue(cell) {
  const raw = cell.dataset.sortValue !== undefined ? cell.dataset.sortValue : cell.textContent;
  const text = String(raw).replace(/[\u2066\u2069]/g, '').trim().replace(/\s+/g, ' ');
  const rank = statusRank(text.toLowerCase());
  const dm = /^(\d{4})-(\d{2})-(\d{2})(?:[ T](\d{2}):(\d{2})(?::(\d{2}))?)?/.exec(text);
  if (dm) return Date.UTC(+dm[1], +dm[2] - 1, +dm[3], +(dm[4] || 0), +(dm[5] || 0), +(dm[6] || 0));
  if (rank !== undefined) return rank;
  const m = /^(-?[\d.,]+)\s*([a-z%]*)(?:\/s)?$/i.exec(text);
  if (m) {
    const n = Number(m[1].replace(/(\d)[,](?=\d{3}\b)/g, '$1').replace(',', '.'));
    if (Number.isFinite(n)) {
      const unit = (m[2] || '').toLowerCase();
      return unit === '%' ? n : n * (SORT_SIZE[unit] || 1);
    }
  }
  return text.toLowerCase();
}
function sortableCompare(a, b, dir) {
  let r;
  if (typeof a === 'number' && typeof b === 'number') r = a - b;
  else if (typeof a === 'number') r = -1;
  else if (typeof b === 'number') r = 1;
  else r = a.localeCompare(b, SailLocale.language || undefined, { numeric: true, sensitivity: 'base' });
  return dir === 'desc' ? -r : r;
}
function downloadSortValue(j) {
  if (downloadSort === 'Filename') return j.Name.toLowerCase();
  if (downloadSort === 'File size') return j.Total;
  if (downloadSort === 'Status') return statusLabel(j.Status).toLowerCase();
  if (downloadSort === 'Transfer speed') return j.Speed;
  if (downloadSort === 'Time left') return eta(j);
  if (downloadSort === 'Queue') return queueName(state.state.Queues?.find(q => q.ID === j.QueueID)).toLowerCase();
  return j.Total > 0 ? j.Done / j.Total : -1;
}
function sortTableRows(table) {
  const head = table.rows[0];
  if (!head || !head.cells.length) return;
  const order = tableSorts.get(tableSortKey(table));
  const rows = [...table.rows].slice(1);
  for (let i = 0; i < rows.length; i++) if (rows[i].dataset.sailRow === undefined) rows[i].dataset.sailRow = String(i);
  [...head.cells].forEach((cell, i) => {
    if (order && order.index === i) cell.setAttribute('aria-sort', order.dir === 'asc' ? 'ascending' : 'descending');
    else cell.removeAttribute('aria-sort');
    if (cell.tabIndex !== 0) cell.tabIndex = 0;
  });
  const usable = order ? rows.filter(r => r.cells.length > order.index) : rows;
  const sorted = usable.slice().sort(order
    ? (a, b) => sortableCompare(sortableValue(a.cells[order.index]), sortableValue(b.cells[order.index]), order.dir)
    : (a, b) => Number(a.dataset.sailRow) - Number(b.dataset.sailRow));
  // The header row sits in its own thead, so rows are re-ordered inside the container that holds them,
  // walking from the last row backwards. A row that is already in place is left alone, so the observer
  // below is not woken by this function's own work.
  const holder = rows.length ? rows[0].parentNode : (table.tBodies[0] || head.parentNode);
  let cursor = null;
  for (const row of sorted.concat(rows.filter(r => !usable.includes(r))).reverse()) {
    if (row.parentNode !== holder) continue;
    if (row.nextSibling !== cursor) holder.insertBefore(row, cursor);
    cursor = row;
  }
}
function sortableTable(table, key) {
  if (key) table.dataset.sailSort = key;
  if (!table.dataset.sailSort) table.dataset.sailSort = tableSortKey(table);
  if (!table.sailSortObserver) {
    // Rows are added in batches by some builders (the zip preview shows 200 at a time), so the table
    // re-sorts itself whenever its rows change instead of every builder having to remember to ask.
    table.sailSortObserver = new MutationObserver(() => sortTableRows(table));
    // Rows are usually rebuilt inside a tbody while the header row stays in its own thead, so the
    // observer has to watch the whole table, not only its direct children.
    table.sailSortObserver.observe(table, { childList: true, subtree: true });
  }
  sortTableRows(table);
  applyTableLayout(table);
  return table;
}
function applyTableSorts(root) {
  for (const table of (root || document).querySelectorAll('table[data-sail-sort]')) { sortTableRows(table); applyTableLayout(table) }
  for (const table of (root || document).querySelectorAll('table:not([data-sail-sort])')) applyTableLayout(table);
}
function cycleTableSort(cell) {
  const table = cell.closest('table[data-sail-sort]');
  if (!table) return false;
  const index = [...cell.parentNode.cells].indexOf(cell);
  if (index < 0) return false;
  const key = tableSortKey(table), current = tableSorts.get(key);
  if (!current || current.index !== index) tableSorts.set(key, { index, dir: 'asc' });
  else if (current.dir === 'asc') tableSorts.set(key, { index, dir: 'desc' });
  else tableSorts.delete(key);
  tableSortSave();
  sortTableRows(table);
  return true;
}
document.addEventListener('click', e => {
  const th = e.target instanceof Element ? e.target.closest('th') : null;
  if (th) cycleTableSort(th);
});
document.addEventListener('keydown', e => {
  if (e.key !== 'Enter' && e.key !== ' ') return;
  const th = document.activeElement;
  if (th && th.tagName === 'TH' && th.closest('table[data-sail-sort]')) { e.preventDefault(); cycleTableSort(th) }
});

// ---- every table keeps its own layout -------------------------------------------------------------
// Widths, column order and hidden columns are the user's, not the builder's: each table remembers them by
// the same key that remembers its sort, so a redraw, a restart or a language change keeps the shape the
// user gave it. Nothing here touches the download list, which keeps its own appearance settings.
const TABLE_LAYOUTS = 'sail.tableLayout.v1';
const tableLayouts = (() => {
  try { return JSON.parse(localStorage.getItem(TABLE_LAYOUTS) || '{}') || {} } catch (e) { return {} }
})();
function tableLayoutSave() {
  try { localStorage.setItem(TABLE_LAYOUTS, JSON.stringify(tableLayouts)) } catch (e) { /* a private window has no storage; the layout still works for this session */ }
}
function tableLayoutOf(table) {
  const key = tableSortKey(table);
  const layout = tableLayouts[key] || (tableLayouts[key] = { w: {}, order: [], hidden: [] });
  layout.w = layout.w || {}; layout.order = layout.order || []; layout.hidden = layout.hidden || [];
  return layout;
}
function columnKeys(table) {
  const head = table.rows[0];
  if (!head) return [];
  return [...head.cells].map((cell, i) => cell.dataset.col || (cell.dataset.col = (cell.textContent.trim() || 'column-' + i)));
}
// The column that names the row gets the most room the first time a table is laid out.
function isNameColumn(key) { return /^(name|filename|file name|tracker|url|message|title|country|description)$/i.test(String(key).trim()) }
function defaultColumnWidth(key) { return isNameColumn(key) ? 320 : 130 }
// The order the columns are drawn in: the remembered order first, any column added since at the end.
function columnOrder(table) {
  const keys = columnKeys(table);
  const layout = tableLayoutOf(table);
  const remembered = layout.order.filter(k => keys.includes(k));
  const rest = keys.filter(k => !remembered.includes(k));
  return remembered.concat(rest);
}
function applyTableLayout(table) {
  const head = table.rows[0];
  if (!head || head.cells.length < 2 || table.dataset.sailLayout === 'off') return;
  const keys = columnKeys(table);
  const layout = tableLayoutOf(table);
  // Column order: move the cells of every row into the remembered order. The header row is the reference.
  const order = columnOrder(table);
  const wanted = order.map(k => keys.indexOf(k)).filter(i => i >= 0);
  const isIdentity = wanted.every((v, i) => v === i);
  if (!isIdentity) {
    for (const row of [...table.rows]) {
      const cells = [...row.cells];
      if (cells.length !== keys.length) continue;
      for (const i of wanted) row.append(cells[i]);
    }
  }
  // Widths and hidden columns, applied to the header and to every row under it.
  const hidden = layout.hidden;
  const cells = [...table.rows[0].cells];
  const drawn = [...table.rows[0].cells].map((_, i) => i);
  drawn.forEach((original, position) => {
    const key = order[position];
    const shown = !hidden.includes(key);
    const width = layout.w[key] || defaultColumnWidth(key);
    for (const row of [...table.rows]) {
      const cell = row.cells[position];
      if (!cell) continue;
      cell.style.display = shown ? '' : 'none';
      if (row === table.rows[0]) {
        cell.style.width = width + 'px';
        cell.style.minWidth = width + 'px';
        cell.style.maxWidth = width + 'px';
      }
    }
  });
  table.style.tableLayout = 'fixed';
  if (!table.style.width) table.style.width = '100%';
  for (const cell of cells) addColumnGrip(cell);
  for (const cell of cells) bindColumnReorder(cell);
}
function cell_of(table) { return table.rows[0] || null }
function addColumnGrip(th) {
  if (th.querySelector(':scope > .col-grip')) return;
  const grip = document.createElement('span');
  grip.className = 'col-grip';
  grip.setAttribute('aria-hidden', 'true');
  grip.addEventListener('mousedown', e => startColumnResize(e, th));
  th.append(grip);
}
function startColumnResize(e, th) {
  e.preventDefault(); e.stopPropagation();
  const table = th.closest('table');
  if (!table) return;
  const key = th.dataset.col;
  const startX = e.clientX, startWidth = th.getBoundingClientRect().width;
  const move = ev => {
    const rtl = document.documentElement.dir === 'rtl'; const width = Math.max(60, Math.round(startWidth + (rtl ? startX - ev.clientX : ev.clientX - startX)));
    const layout = tableLayoutOf(table);
    layout.w[key] = width;
    for (const row of [...table.rows]) { const cell = row.cells[[...th.parentNode.cells].indexOf(th)]; if (cell && row === th.parentNode) cell.style.width = width + 'px' }
    th.style.width = width + 'px'; th.style.minWidth = width + 'px'; th.style.maxWidth = width + 'px';
  };
  const up = () => {
    document.removeEventListener('mousemove', move); document.removeEventListener('mouseup', up);
    tableLayoutSave();
    document.body.style.cursor = '';
  };
  document.addEventListener('mousemove', move); document.addEventListener('mouseup', up);
  document.body.style.cursor = 'col-resize';
}
function bindColumnReorder(th) {
  if (!th || th.ondragstart) return;
  th.draggable = true;
  th.ondragstart = e => {
    tableDragKey = th.dataset.col;
    if (e.dataTransfer) { e.dataTransfer.setData('text/plain', tableDragKey); e.dataTransfer.effectAllowed = 'move' }
  };
  th.ondragover = e => { if (tableDragKey && tableDragKey !== th.dataset.col) e.preventDefault() };
  th.ondrop = e => {
    e.preventDefault();
    const table = th.closest('table'), from = tableDragKey;
    tableDragKey = '';
    if (!table || !from || from === th.dataset.col) return;
    const layout = tableLayoutOf(table);
    const order = columnOrder(table);
    const target = order.indexOf(th.dataset.col);
    if (target < 0) return;
    const next = order.filter(k => k !== from);
    next.splice(target, 0, from);
    layout.order = next;
    tableLayoutSave();
    applyTableLayout(table);
  };
  th.ondragend = () => { tableDragKey = '' };
}
let tableDragKey = '';
// Right-clicking any table header lists its columns, so one can be put away or brought back.
function closeColumnMenu() { const m = document.getElementById('tableColumnMenu'); if (m) m.remove() }
function openColumnMenu(table, x, y) {
  closeColumnMenu();
  const menu = document.createElement('div');
  menu.id = 'tableColumnMenu';
  menu.className = 'table-cols-menu';
  menu.setAttribute('role', 'menu');
  const layout = tableLayoutOf(table);
  for (const key of columnOrder(table)) {
    const row = document.createElement('label');
    row.className = 'table-cols-item';
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.checked = !layout.hidden.includes(key);
    box.onchange = () => {
      const visible = columnOrder(table).filter(k => !layout.hidden.includes(k));
      if (box.checked) layout.hidden = layout.hidden.filter(k => k !== key);
      else if (visible.length <= 1) { box.checked = true; return }
      else layout.hidden = layout.hidden.concat([key]);
      tableLayoutSave();
      applyTableLayout(table);
    };
    row.append(box, document.createTextNode(key));
    menu.append(row);
  }
  menu.style.left = Math.min(x, window.innerWidth - 220) + 'px';
  menu.style.top = Math.min(y, window.innerHeight - 40 - 26 * columnOrder(table).length) + 'px';
  document.body.append(menu);
  setTimeout(() => document.addEventListener('mousedown', closeOnOutside, { once: true }), 0);
}
function closeOnOutside(e) { if (!(e.target instanceof Element) || !e.target.closest('#tableColumnMenu')) closeColumnMenu() }
// The right-click menu on a download column header shows and hides that column, saved the same way the
// appearance panel saves it so both views agree.
async function setDownloadColumnVisible(key, visible) {
  if (key === 'Filename') return;
  const look = structuredClone((state && state.state && state.state.ListAppearance) || defaultListAppearance());
  const col = look.Columns.find(c => c.Key === key);
  if (!col || (col.Visible !== false) === !!visible) return;
  col.Visible = !!visible;
  await api('list-appearance', { ListAppearance: look, ExpectedSettingsToken: editToken('list-appearance') });
  await refresh();
}
document.addEventListener('contextmenu', e => {
  const th = e.target instanceof Element ? e.target.closest('th, td') : null;
  const table = th && th.closest('table');
  if (!table || table.dataset.sailLayout === 'off' || table.rows[0].cells.length < 2) return;
  e.preventDefault();
  openColumnMenu(table, e.clientX, e.clientY);
});
document.addEventListener('keydown', e => { if (e.key === 'Escape') closeColumnMenu() });
// Right-clicking a download column header opens the list's own menu: Select all, the appearance panel, and one
// checkbox per column to show or hide it. It is the only menu that opens for these headers.
document.addEventListener('contextmenu', e => {
  const th = e.target instanceof Element ? e.target.closest('#downloads .download-table th') : null;
  if (!th) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  const look = structuredClone((state && state.state && state.state.ListAppearance) || defaultListAppearance());
  const ids = () => [...document.querySelectorAll('#jobs tr[data-job-id]')].map(r => r.dataset.jobId);
  const items = [{ label: st('Select all'), run: () => { for (const id of ids()) selectedDownloads.add(id); downloadSelectionState(); renderDownloadTable(state.state.Jobs || [], el('jobs')) } }];
  if (selectedDownloads.size) items.push({ label: st('Clear selection'), run: () => { selectedDownloads.clear(); downloadSelectionState(); renderDownloadTable(state.state.Jobs || [], el('jobs')) } });
  items.push({ label: st('Download list appearance'), run: () => tab('appearance') }, '-');
  for (const c of look.Columns) {
    const fixed = c.Key === 'Filename';
    items.push({ label: st(c.Key), checked: fixed ? true : c.Visible !== false, disabled: fixed, run: v => setDownloadColumnVisible(c.Key, v) });
  }
  SailMenu.open(items, e.clientX, e.clientY);
});
function applyTableLayouts(root) {
  for (const table of (root || document).querySelectorAll('table')) applyTableLayout(table);
}
document.addEventListener('DOMContentLoaded', () => applyTableLayouts());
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
function reviewRuleNote(name, from, to) {
  let note = el('reviewRuleNote');
  if (!note) {
    note = text('p', 'meta', '');
    note.id = 'reviewRuleNote';
    el('reviewRecent').after(note);
  }
  note.textContent = name ? st('Rule applied: {v0}', { v0: name }) + (from ? ' · ' + st('Starts only between {v0} and {v1}', { v0: from, v1: to }) : '') : '';
}
// The progress bar element is kept between draws so its width transition always has a before-value. A bar that
// is built from scratch on every draw never transitions, which is what made the bars look frozen.
const jobBars = new WeakMap();
function jobProgressBar(box, j, percent) {
  const running = !!j.Running && j.Status !== 'complete';
  const cached = jobBars.get(box);
  if (cached && cached.jobID === j.ID && cached.track) {
    cached.fill.classList.toggle('running', running);
    return { track: cached.track, fill: cached.fill, pending: percent };
  }
  const track = text('div', 'track', ''), fill = text('div', 'fill', '');
  fill.style.width = percent + '%';
  fill.classList.toggle('running', running);
  track.append(fill);
  jobBars.set(box, { jobID: j.ID, track, fill });
  return { track, fill, pending: null };
}
function renderJob(j, box, aux = false) {
  const div = text('article', 'job', ''),
    head = text('div', 'row', '');
  head.append(text('div', 'filename', j.Name), text('span', 'pill', statusLabel(j.Status)+(j.BatchHeld?' · '+st('Batch held until explicit queue start'):'')));
  div.append(head);
  if (j.RuleName) div.append(text('p', 'meta', st('Rule applied: {v0}', { v0: j.RuleName }) + (j.RuleFrom ? ' · ' + st('Starts only between {v0} and {v1}', { v0: j.RuleFrom, v1: j.RuleTo }) : '')));
  div.append(fileAppearance(j));
  if (j.BrowserMetadata && (j.BrowserMetadata.URL || j.BrowserMetadata.MIME) && auxKind !== 'complete') {
    const hint = j.BrowserMetadata;
    div.append(text('p', 'meta', st('Browser metadata') + ': ' + (hint.MIME || st('File')) + ' · ' + (hint.TotalBytes >= 0 ? size(hint.TotalBytes) : st('Unknown size')) + ' · ' + st('Reported by browser; not verified by Sail')));
  }
  const barPercent = j.Total > 0 ? Math.min(100, j.Done / j.Total * 100) : j.Status === 'complete' ? 100 : 0;
  const bar = jobProgressBar(box, j, barPercent), track = bar.track, fill = bar.fill;
  track.setAttribute('role','progressbar');track.setAttribute('aria-label',st('Download progress'));track.setAttribute('aria-valuemin','0');track.setAttribute('aria-valuemax','100');if(j.Total>0||j.Status==='complete')track.setAttribute('aria-valuenow',String(barPercent));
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
    const rd=retryDrafts.get(j.ID)||{max:j.RetryPolicy?j.RetryPolicy.MaxRetries:(j.RetryOff?0:3),delay:j.RetryPolicy?.DelaySeconds||10,open:false};
    const rp=text('details','panel','');rp.open=rd.open;rp.append(text('summary','',st('Automatic retry')));
    const max=document.createElement('input');max.type='number';max.min='0';max.max='20';max.value=rd.max;max.setAttribute('aria-label',st('Maximum retries (0 disables)'));max.dataset.downloadFocus='retry-max-'+j.ID;
    const delay=document.createElement('input');delay.type='number';delay.min='5';delay.max='86400';delay.value=rd.delay;delay.setAttribute('aria-label',st('Initial retry delay, seconds'));delay.dataset.downloadFocus='retry-delay-'+j.ID;
    const rememberRetry=()=>{rd.max=max.value;rd.delay=delay.value;rd.open=rp.open;retryDrafts.set(j.ID,rd)};max.oninput=rememberRetry;delay.oninput=rememberRetry;rp.addEventListener('toggle',rememberRetry);
    rp.append(text('label','',st('Maximum retries (0 disables)')),max,text('label','',st('Initial retry delay, seconds')),delay,text('p','meta',st('Opt-in direct files only. Retries timeout, incomplete response and HTTP 502/503/504, within the same queue. No retry for sign-in, denial, changed files or disk errors. Delay doubles up to one hour.')));
    const rr=text('div','actions','');const rs=button(rr,st('Apply'),()=>jobSettingsTransaction(j.ID,rp,async()=>{if(!max.validity.valid||!delay.validity.valid||!max.value||!delay.value){max.reportValidity();delay.reportValidity();return}const r=await action('job-retry-policy',{ExpectedSettingsToken:editToken('job-retry-policy:'+j.ID),ID:j.ID,RetryPolicy:{MaxRetries:Number(max.value),DelaySeconds:Number(delay.value)}});if(r){resetEditToken('job-retry-policy:'+j.ID);retryDrafts.delete(j.ID);await refresh()}}));button(rr,st('Default'),()=>{max.value='3';delay.value='10';rememberRetry()});button(rr,st('Cancel'),()=>{resetEditToken('job-retry-policy:'+j.ID);const saved=latestJob(j.ID);max.value=String(saved?.RetryPolicy?saved.RetryPolicy.MaxRetries:(saved?.RetryOff?0:3));delay.value=String(saved?.RetryPolicy?.DelaySeconds||10);rememberRetry()});rs.disabled=!!j.Running;rp.append(rr);div.append(rp);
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
  if (bar.pending !== null) {
    // The bar element was carried over from the previous draw at its old width. Settle that width as the
    // starting point, then set the new one so the transition runs instead of the bar jumping.
    fill.getBoundingClientRect();
    fill.style.width = bar.pending + '%';
  }
}
function closeAuxiliaryView(){if(auxKind&&typeof window.sailCloseView==='function')window.sailCloseView();else if(auxKind)window.close()}
function openReview(id) {
 if(state?.desktop&&!auxKind){action('review-window',{ID:id});return}

  const j = state.state.Jobs.find(x => x.ID === id);
  if (!j) return;
  reviewID = id;autoNumberTried = false;filenameSuggestionSerial++;resetZIPPreview(j);el('suggestFilename').classList.toggle('hidden',!!j.IsVideo);el('suggestFilenameHelp').classList.toggle('hidden',!!j.IsVideo);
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
    if (reviewID === j.ID && r.rule) {
      if (r.rule.Folder && el('reviewFolder').value === (j.Folder || state.state.Folder)) el('reviewFolder').value = r.rule.Folder;
      if (r.rule.QueueID && el('reviewQueue').value === (j.QueueID || 'main') && [...el('reviewQueue').options].some(o => o.value === r.rule.QueueID)) el('reviewQueue').value = r.rule.QueueID;
      reviewRuleNote(r.rule.Name, r.rule.StartFrom, r.rule.StartTo);
    }
  }).catch(() => {});
  populateCategories(el('reviewCategory'),j.CategoryID);reviewCategoryMemory();
  el('reviewFolder').value = j.Folder || state.state.Folder;
  reviewRuleNote(j.RuleName, j.RuleFrom, j.RuleTo);
  fillRecentFolders();
  el('reviewSource').textContent = st(j.CredentialID ? "{v0} · No file is downloaded until you confirm." : "{v0} · No transfer starts until you confirm.", {
    v0: j.Source === 'Browser handoff' ? st('Browser handoff') : 'Sail'
  });
  el('reviewError').textContent = '';if(el('reviewSameName'))el('reviewSameName').replaceChildren();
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
      QueueID: el('reviewQueue').value,
      Overwrite: decideOverwrite
    });
    el('reviewDialog').close();
    await refresh();
    if(auxKind==='preflight'||auxKind==='quality')closeAuxiliaryView();
    if (auxKind === 'preflight') el('auxContent').replaceChildren(text('h1', '', kind === 'cancel' ? st("Download canceled") : kind === 'browser' ? st("Returned to browser") : st("Download accepted")), text('p', 'muted', kind === 'cancel' ? st("No automatic browser fallback will resume. This window can be closed.") : kind === 'browser' ? st("An existing browser download resumes. For an app-first direct link, the original link will start in the browser. This window can be closed.") : st("Progress is available in the separate progress window and the main app. This window can be closed.")));
  } catch (e) {
    // The name is taken: offer both ways forward next to the message. Cancel is the dialog's own button.
    const taken = String(e.message || '');
    if (['start','queue','schedule'].includes(kind) && /uses that destination/i.test(taken)) {
      el('reviewError').textContent = SailLocale.errorText(e.message);
      // Keep both is the default: the numbered name is staged and the same action is retried, so a destination
      // another entry holds is not a dead end. Overwrite stays one click away in the row below.
      if (!autoNumberTried) {
        autoNumberTried = true;
        try {
          const sug = await api('suggest-filename', { ID: reviewID, Name: el('reviewName').value, Folder: el('reviewFolder').value });
          if (sug && sug.name && sug.name !== el('reviewName').value) {
            el('reviewName').value = sug.name;
            el('reviewError').textContent = '';
            await decide(kind);
            return;
          }
        } catch (_) {}
      }
      showSameNameChoices(kind);
      return;
    }
    if (['start','queue','schedule'].includes(kind) && /already exists there/i.test(taken)) {
      el('reviewError').textContent = SailLocale.errorText(e.message);
      showSameNameChoices(kind);
      return;
    }
    el('reviewError').textContent = SailLocale.errorText(e.message);
  }
}
function showSameNameChoices(kind) {
  let row = el('reviewSameName');
  if (!row) { row = document.createElement('div'); row.id = 'reviewSameName'; row.className = 'actions'; el('reviewError').after(row); }
  row.replaceChildren();
  const num = document.createElement('button');
  num.type = 'button'; num.textContent = st('Rename'); num.dataset.i18n = 'Rename';
  num.onclick = async () => {
    try {
      const sug = await api('suggest-filename', { ID: reviewID, Name: el('reviewName').value, Folder: el('reviewFolder').value });
      if (sug && sug.name) el('reviewName').value = sug.name;
      row.replaceChildren(); el('reviewError').textContent = '';
      await decide(kind);
    } catch (e) { el('reviewError').textContent = SailLocale.errorText(e.message); }
  };
  const over = document.createElement('button');
  over.type = 'button'; over.textContent = st('Overwrite'); over.dataset.i18n = 'Overwrite';
  over.onclick = async () => { row.replaceChildren(); el('reviewError').textContent = ''; decideOverwrite = true; try { await decide(kind); } finally { decideOverwrite = false; } };
  row.append(num, over);
}
let decideOverwrite = false;
let autoNumberTried = false;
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
// The table is redrawn on every refresh (setInterval(refresh,1500)). Rows and their progress fills are kept
// between draws and updated in place: a .fill created fresh on each draw never runs its width transition, so
// the bar looked frozen. A row is only moved when its position really changed, because moving a node also
// restarts its transition.
let downloadView=null;
function setNodeText(node,value){if(node.textContent!==value)node.textContent=value}
function downloadColumnsKey(appearance,columns){return columns.map(c=>c.Key+':'+c.Width).join('|')+'#'+appearance.FontSize+'#'+appearance.FontFamily}
function ensureDownloadView(box,appearance,columns){
 const signature=downloadColumnsKey(appearance,columns);
 if(downloadView&&downloadView.box===box&&downloadView.signature===signature&&downloadView.wrap.parentNode===box){
  for(const node of [...box.childNodes])if(node!==downloadView.wrap&&node!==downloadView.note)box.removeChild(node);
  return downloadView;
 }
 const wrap=text('div','download-table-wrap',''),table=document.createElement('table'),colgroup=document.createElement('colgroup'),thead=document.createElement('thead'),body=document.createElement('tbody');
 table.className='download-table';table.append(colgroup,thead,body);wrap.append(table);
 const note=text('p','muted',st('No downloads match these filters.'));note.hidden=true;
 box.replaceChildren(wrap,note);
 downloadView={box,signature,wrap,table,colgroup,thead,body,note,columns,rows:new Map()};bindNameScroll(wrap);
 return downloadView;
}
// A name too long for its column scrolls inside its own cell while the pointer rests on it, which is how the
// rest of Sail shows a long name. It is not a tooltip: nothing pops up over the list.
function bindNameScroll(wrap){
  if(!wrap||wrap.dataset.nameScroll)return;
  wrap.dataset.nameScroll='1';
  wrap.addEventListener('mouseover',e=>{
    const span=e.target instanceof Element?e.target.closest('.filename'):null;
    const cell=span&&span.closest('td');
    if(!cell)return;
    const over=Math.max(span.scrollWidth-span.clientWidth,cell.scrollWidth-cell.clientWidth);
    if(over<=8){span.classList.remove('scrolling');return}
    span.style.setProperty('--o',over+'px');
    span.style.setProperty('--d',Math.max(2,over/45)+'s');
    span.classList.add('scrolling');
  });
  wrap.addEventListener('mouseout',e=>{
    const span=e.target instanceof Element?e.target.closest('.filename'):null;
    if(span)span.classList.remove('scrolling');
  });
}
function downloadRow(view,j){
 const existing=view.rows.get(j.ID);if(existing)return existing;
 const tr=document.createElement('tr');tr.dataset.jobId=j.ID;tr.tabIndex=-1;
 tr.onclick=e=>{if(e.target instanceof Element&&e.target.closest('input,button,a,select'))return;selectedJobID=selectedJobID===j.ID?'':j.ID;if(drawDownloadTable)drawDownloadTable()};
 const selection=document.createElement('td'),check=document.createElement('input');
 check.type='checkbox';check.dataset.downloadFocus='select-'+j.ID;selection.append(check);tr.append(selection);
 check.onchange=()=>{const job=row.job;if(!job)return;if(check.checked)selectedDownloads.add(job.ID);else selectedDownloads.delete(job.ID);downloadSelectionState();const allBox=document.querySelector('.download-table thead input[type=checkbox]');if(allBox){const ids=[...document.querySelectorAll('.download-table tbody tr[data-job-id]')].map(r=>r.dataset.jobId);allBox.checked=ids.length>0&&ids.every(id=>selectedDownloads.has(id));allBox.indeterminate=!allBox.checked&&ids.some(id=>selectedDownloads.has(id))}};
 const cells=new Map();
 for(const column of view.columns){
  const cell=document.createElement('td');cell.style.overflow='hidden';cell.style.textOverflow='ellipsis';
  const slot={cell};
  if(column.Key==='Download progress'){const track=text('div','track',''),fill=text('div','fill','');track.append(fill);slot.track=track;slot.fill=fill;slot.percent=text('span','meta','');cell.append(track,slot.percent)}
  cells.set(column.Key,slot);tr.append(cell);
 }
 const actions=document.createElement('td');
 const actionButton=button(actions,'',()=>{const job=row.job;if(!job)return;if(job.Status==='pending')openReview(job.ID);else{const r=actionButton.getBoundingClientRect();window.SailJobMenu(job.ID,document.documentElement.dir==='rtl'?r.right:r.left,r.bottom,actionButton)}});
 actionButton.dataset.downloadFocus='actions-'+j.ID;tr.append(actions);
 const row={tr,check,cells,actionButton,job:null,status:'',filenameSignature:null,detailTr:null,detailTd:null};
 view.rows.set(j.ID,row);
 return row;
}
function updateDownloadRow(view,row,j){
 row.job=j;
 row.check.checked=selectedDownloads.has(j.ID);
 const selectLabel=st('Select download')+': '+j.Name;
 if(row.check.getAttribute('aria-label')!==selectLabel)row.check.setAttribute('aria-label',selectLabel);
 for(const column of view.columns){
  const slot=row.cells.get(column.Key);if(!slot)continue;
  const cell=slot.cell;
  if(column.Key==='Filename'){
   const signature=j.Name+'\u0000'+(j.RuleName||'');
   if(slot.filenameSignature!==signature){
    slot.filenameSignature=signature;cell.replaceChildren(fileAppearance(j).firstChild,text('span','filename',j.Name));cell.title=j.Name;
    if(j.RuleName){cell.append(text('span','meta rule-badge',' · '+st('Rule: {v0}',{v0:j.RuleName})));cell.title=j.Name+' · '+st('Rule: {v0}',{v0:j.RuleName})}
   }
  }
  else if(column.Key==='File size'){setNodeText(cell,j.Total>=0?(j.TotalEstimated?'~':'')+size(j.Total):j.VideoEstimate>0?'~'+size(j.VideoEstimate):st('Unknown size'));cell.dir='ltr'}
  else if(column.Key==='Status')setNodeText(cell,statusLabel(j.Status));
  else if(column.Key==='Download progress'){
   const percent=j.Total>0?Math.min(100,j.Done/j.Total*100):j.Status==='complete'?100:0;
   slot.fill.style.width=percent+'%';
   slot.fill.classList.toggle('running',!!j.Running&&j.Status!=='complete');
   setNodeText(slot.percent,(j.Total>0||j.Status==='complete')?percent.toFixed(1)+'%':size(j.Done));
  }
  else if(column.Key==='Transfer speed')setNodeText(cell,j.Running?((j.IsVideo||j.Dynamic)&&!j.SpeedKnown?st('Speed unavailable'):size(j.Speed)+'/s'):'−');
  else if(column.Key==='Time left')setNodeText(cell,eta(j)>=0?st(' · Estimated time left {v0} seconds',{v0:eta(j)}).replace(/^ · /,''):'−');
  else if(column.Key==='Queue')setNodeText(cell,queueName(state.state.Queues?.find(q=>q.ID===j.QueueID)));
 }
 setNodeText(row.actionButton,st(j.Status==='pending'?'Review':'Actions'));
 if(row.status!==j.Status){
  row.status=j.Status;
  if(j.Status==='pending'){row.actionButton.removeAttribute('aria-haspopup');row.actionButton.removeAttribute('aria-expanded')}
  else{row.actionButton.setAttribute('aria-haspopup','menu');row.actionButton.setAttribute('aria-expanded','false')}
 }
}
// Dragging the edge of a download column sets its width and keeps it, through the same appearance settings
// the settings panel writes, so the two never disagree.
function bindDownloadColumnWidth(th,key,jobs,box){
  if(th.querySelector(':scope > .dl-grip'))return;
  const grip=document.createElement('span');grip.className='col-grip dl-grip';grip.setAttribute('aria-hidden','true');
  grip.onmousedown=e=>{
    e.preventDefault();e.stopPropagation();
    const startX=e.clientX,startWidth=th.getBoundingClientRect().width;
    const move=ev=>{const w=Math.max(80,Math.round(startWidth+ev.clientX-startX));th.style.width=w+'px';th.style.minWidth=w+'px';th.style.maxWidth=w+'px';th.dataset.dragWidth=String(w)};
    const up=async()=>{
      document.removeEventListener('mousemove',move);document.removeEventListener('mouseup',up);document.body.style.cursor='';
      const w=Number(th.dataset.dragWidth||0);delete th.dataset.dragWidth;
      if(w>0&&typeof saveAppearanceColumns==='function'){const ok=await saveAppearanceColumns(p=>{const c=p.Columns.find(c=>c.Key===key);if(c)c.Width=w});if(ok)renderDownloadTable(jobs,box)}
    };
    document.addEventListener('mousemove',move);document.addEventListener('mouseup',up);document.body.style.cursor='col-resize';
  };
  th.append(grip);
}
let drawDownloadTable=null;
function renderDownloadTable(jobs,box){if(columnDragKey)return;
 drawDownloadTable=()=>renderDownloadTable(jobs,box);
 const previousScroll=box.querySelector('.download-table-wrap')?.scrollLeft||0;const focusedRow=document.activeElement?.matches?.('tr[data-job-id]')?document.activeElement.dataset.jobId:null;const focused=document.activeElement?.dataset.downloadFocus,activeIDs=new Set(jobs.map(j=>j.ID));
 for(const id of selectedDownloads)if(!activeIDs.has(id))selectedDownloads.delete(id);
 const search=el('downloadSearch').value.trim().toLocaleLowerCase(),status=el('downloadStatus').value,queue=el('downloadQueue').value,kind=el('downloadType').value;
 el('downloadFindNext').disabled=!search;const target=el('downloadSearchTarget').value;
 const searchValue=j=>{let host='';try{host=new URL(j.URL).hostname}catch{}const fields={filename:j.Name,description:j.Description||'',site:host,url:j.URL,referrer:j.Referrer||''};return target==='all'?[...Object.values(fields),j.Folder,queueName(state.state.Queues?.find(q=>q.ID===j.QueueID))].join(' '):(fields[target]||'')};
 const category=el('downloadCategory').value;const visible=jobs.filter(j=>(!category||(category==='__none'?!j.CategoryID:j.CategoryID===category))&&(!search||searchValue(j).toLocaleLowerCase().includes(search))&&(!status||j.Status===status)&&(!queue||(j.QueueID||'main')===queue)&&(!kind||downloadKind(j)===kind));

 const appearance=state.state.ListAppearance||defaultListAppearance();
 if(downloadSort&&!appearance.Columns.some(c=>c.Visible&&c.Key===downloadSort)){downloadSort='';downloadSortDescending=false}
 const columns=appearance.Columns.filter(c=>c.Visible),view=ensureDownloadView(box,appearance,columns),table=view.table;
 table.style.fontSize=appearance.FontSize+'px';table.style.fontFamily=listFontCSS(appearance.FontFamily);table.style.tableLayout='fixed';table.style.width=(200+columns.reduce((n,c)=>n+c.Width,0))+'px';
 // The columns keep their proportions but share the panel they are in: a table wider than the panel pushed the
// last columns out of view, and the panel scrolls only when the user makes a column too wide for it.
 view.colgroup.replaceChildren();{const widths=[40,...columns.map(c=>c.Width),120],total=widths.reduce((a,b)=>a+b,0);for(const width of widths){const col=document.createElement('col');col.style.width=(width/total*100).toFixed(3)+'%';view.colgroup.append(col)}}
 const head=document.createElement('tr'),selectHead=document.createElement('th'),all=document.createElement('input');
 all.type='checkbox';all.dataset.downloadFocus='all';all.setAttribute('aria-label',st('Select visible downloads'));all.checked=visible.length>0&&visible.every(j=>selectedDownloads.has(j.ID));all.indeterminate=!all.checked&&visible.some(j=>selectedDownloads.has(j.ID));all.onchange=()=>{for(const j of visible)if(all.checked)selectedDownloads.add(j.ID);else selectedDownloads.delete(j.ID);renderDownloadTable(jobs,box)};selectHead.append(all);head.append(selectHead);
 for(const k of [...columns.map(c=>c.Key),'Actions']){const th=document.createElement('th');th.scope='col';th.style.overflow='hidden';th.style.textOverflow='ellipsis';th.title=st(k);const config=appearance.Columns.find(c=>c.Key===k);// The width the user set is the width the column should look, so the cell padding is taken out of it here
// rather than added on top, which is what pushed the last columns past the panel.
 if(config){bindColumnDrag(th,k);bindDownloadColumnWidth(th,k,jobs,box)}if(k==='Actions')th.textContent=st(k);else{const b=button(th,st(k),()=>{if(downloadSort!==k){downloadSort=k;downloadSortDescending=false}else if(!downloadSortDescending){downloadSortDescending=true}else{downloadSort='';downloadSortDescending=false}renderDownloadTable(jobs,box)});b.dataset.downloadFocus='sort-'+k;th.setAttribute('aria-sort',downloadSort===k?(downloadSortDescending?'descending':'ascending'):'none')}head.append(th)}
 table.dataset.sailLayout='off';
 // The columns keep the widths the user gave them instead of being squeezed to fit the panel: a long name is
 // the one thing in this table that must stay readable, so the wrap scrolls rather than the name shrinking.
 // Fixed layout with the name column left unpinned: every other column keeps exactly its width and the name
// takes all the room that is left, so it is always the widest column and Actions is never pushed out of view.
 table.style.tableLayout='fixed';table.style.width='100%';table.style.minWidth='';
 view.thead.replaceChildren(head);
 const sorted=[...visible];
 if(downloadSort)sorted.sort((a,b)=>sortableCompare(downloadSortValue(a),downloadSortValue(b),downloadSortDescending?'desc':'asc'));
 const nodes=[];
 for(const j of sorted){
  const row=downloadRow(view,j);updateDownloadRow(view,row,j);
  const outline=j.ID===lastFoundID?'2px solid var(--sail-color-4)':'';if(row.tr.style.outline!==outline)row.tr.style.outline=outline;
  nodes.push(row.tr);
  if(selectedJobID!==j.ID&&window.vtJobControls&&['choice-needed','unknown','flagged','not-checkable'].includes(j.VTState)){const vr=document.createElement('tr'),vc=document.createElement('td');vc.className='download-detail-cell';vc.colSpan=columns.length+2;vc.append(vtJobControls(j));vr.append(vc);nodes.push(vr)}
  if(selectedJobID===j.ID){
   if(!row.detailTr){row.detailTr=document.createElement('tr');row.detailTd=document.createElement('td');row.detailTd.className='download-detail-cell';row.detailTr.append(row.detailTd)}
   row.detailTd.colSpan=columns.length+2;row.detailTd.replaceChildren();renderJob(j,row.detailTd,false);nodes.push(row.detailTr);
  }
 }
 for(const id of [...view.rows.keys()])if(!activeIDs.has(id))view.rows.delete(id);
 let cursor=view.body.firstChild;
 for(const node of nodes){if(node===cursor){cursor=cursor.nextSibling;continue}view.body.insertBefore(node,cursor)}
 while(cursor){const next=cursor.nextSibling;view.body.removeChild(cursor);cursor=next}
 view.note.hidden=visible.length>0;
 view.wrap.scrollLeft=previousScroll;
 downloadSelectionState();
 if(focused)box.querySelector('[data-download-focus="'+CSS.escape(focused)+'"]')?.focus({preventScroll:true});
 if(focusedRow)box.querySelector('tr[data-job-id="'+CSS.escape(focusedRow)+'"]')?.focus({preventScroll:true});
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
// One control that cannot draw must never blank the rest of the page. Each writer runs on its own and names itself
// in the Sail log, so a single bad element cannot hide the connection status and the port line as well.
function safeDraw(what,fn){try{return fn()}catch(e){if(window.sailLogViewError)window.sailLogViewError('state drawing failed: '+what+': '+(e&&e.message?e.message:e))}}
let refreshFailures = 0;
async function refresh() {
  let stateLoaded = false;
  try {
    const savedFocus=document.activeElement?.dataset.downloadFocus;
    const detailScroll=el('auxContent')?.querySelector('details')?.scrollTop||0;
    state = await api('state');
    stateLoaded = true;
    refreshFailures = 0;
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
    if(notificationsPending===null)el('showNotifications').checked=!state.state.HideNotifications;el('showTorrentsTab').checked=!state.state.HideTorrents;{const s=state.torrentAssoc||{available:false,state:'off'};if(!trAssocBusy)el('trAssoc').checked=s.state==='on';el('trAssoc').disabled=trAssocBusy||!s.available;el('trAssocNote').hidden=!s.available;el('trAssocOther').hidden=!(s.available&&s.state==='other');el('trAssocRow').style.display=s.available?'':'none'}if(document.activeElement!==el('trackerListURL'))el('trackerListURL').value=state.state.TrackerListURL||'';el('trCaptureLinks').checked=!state.state.NoTorrentCapture;if(!trCfgDirty)loadTorrentCfg();document.querySelectorAll('[data-tab="torrents"]').forEach(b=>b.hidden=!!state.state.HideTorrents);if(startDialogPending===null)el('startDialog').checked=!state.state.SkipStartDialog;if(autoToolsPending===null&&el('autoTools'))el('autoTools').checked=!state.state.NoAutoTools;if(dupPending===null)el('duplicateLinks').value=state.state.DuplicateLinks||'ask';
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
    safeDraw('theme',()=>{if(typeof refreshTheme==="function")refreshTheme()});safeDraw('toolbar',()=>refreshToolbar());safeDraw('user agent',()=>{if(typeof refreshUserAgent==="function")refreshUserAgent()});safeDraw('download proxy',()=>refreshDownloadProxy());safeDraw('server date',()=>refreshServerDate());safeDraw('scan',()=>{if(window.refreshScanSettings)window.refreshScanSettings()});safeDraw('completion sound',()=>{if(window.refreshCompletionSound)refreshCompletionSound()});safeDraw('quota warning',()=>{if(window.refreshQuotaWarn)refreshQuotaWarn()});safeDraw('virus check',()=>{if(window.refreshVirusCheck)refreshVirusCheck()});safeDraw('clipboard',()=>{if(window.refreshClipboard)refreshClipboard()});safeDraw('when done',()=>{if(window.refreshWhenDone)refreshWhenDone()});safeDraw('startup',()=>{if(window.refreshStartup)refreshStartup()});
    safeDraw('listen port',()=>refreshPortInUse());
    safeDraw('list appearance',()=>refreshListAppearance());
    safeDraw('categories',()=>refreshCategoryUI());
    safeDraw('download quota',()=>refreshDownloadQuota());
    safeDraw('url history',()=>refreshManualURLHistory());
    safeDraw('queues',()=>renderQueues());
    const filterQueue=el('downloadQueue'),oldQueue=filterQueue.value;
    const queueSignature=SailLocale.language+JSON.stringify((state.state.Queues||[]).map(q=>[q.ID,q.Name]));
    if(filterQueue.dataset.signature!==queueSignature){filterQueue.replaceChildren(new Option(st('All queues'),''));for(const q of state.state.Queues||[])filterQueue.add(new Option(queueName(q),q.ID));filterQueue.value=oldQueue;filterQueue.dataset.signature=queueSignature}
    const box = el('jobs');
    if (!jobs.length) box.replaceChildren();
    if (!jobs.length) box.append(text('p', 'muted', st("No downloads yet. Add a direct file link to get started.")));
    if(jobs.length)renderDownloadTable(jobs,box);
    if (auxKind && auxKind !== 'quality' && auxKind !== 'torrentadd') {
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
    safeDraw('connection status', () => {
      const box = el('extStatus'), x = state.extension || {};
      if (box) {
        // Connected means a real request from the extension arrived in the last minute. The extension's background asks for
        // state every 1.5 s, so an older stamp is a closed or broken extension, not a live one. The stamp is memory only:
        // it starts empty on every launch and is never read from the saved profile.
        const seenAge = x.lastSeen ? (Date.now() - x.lastSeen) : null;
        const fresh = seenAge !== null && seenAge <= 60000 && (!x.staleSeen || x.lastSeen >= x.staleSeen);
        let line;
        if (x.staleSeen && x.lastSeen && x.lastSeen < x.staleSeen) line = st('Not connected. The extension is using an old connection link. Copy the private connection link again and paste it into the extension.');
        else if (fresh) line = st('Connected. Last request received at') + ' ' + new Date(x.lastSeen).toLocaleTimeString() + (x.lastRoute ? ' (' + x.lastRoute + ')' : '');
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
    });
    // A quality window adopts only the candidate it was opened for (its view id). A candidate that failed
    // inspection is freed server-side, so a newer video can arrive while this window is still open showing
    // the error; without the view check this window would steal the new candidate and inspect it too.
    if (state.pendingVideoURL && state.pendingVideoURL !== lastVideo && (auxKind !== 'quality' || state.pendingVideoView === auxID)) {
      lastVideo = state.pendingVideoURL;
      if (auxKind === 'quality' || !state.desktop) {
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
    // The Add torrent window has its own screen. A hiccup while drawing the main-window parts of this page, or a
    // single missed reply, must never wipe what the user is choosing. The real error goes to the Sail log.
    if (auxKind === 'torrentadd') {
      refreshFailures++;
      if (window.sailLogViewError && (stateLoaded || refreshFailures === 1)) window.sailLogViewError((stateLoaded ? 'state drawing failed: ' : 'state request failed: ') + (e && e.message ? e.message : e));
      if (stateLoaded || refreshFailures < 4) return;
    }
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
  if(!choices.length){box.append(text('p','error',st('No confirmed playable source formats are available.')));return}
  const audio=choices.filter(c=>c.audioOnly),video=choices.filter(c=>!c.audioOnly);
  const best=new Map();
  for(const c of video){const k=c.height>0?String(c.height):'x'+c.id;const cur=best.get(k);if(!cur||(c.fps||0)>(cur.fps||0)||((c.fps||0)===(cur.fps||0)&&(qualityRank(c)<qualityRank(cur)||(qualityRank(c)===qualityRank(cur)&&(c.estSize||0)>0&&!(cur.estSize>0)))))best.set(k,c)}
  const main=[...best.values()].sort((x,y)=>(y.height||0)-(x.height||0));
  for(const c of main)box.append(qualityRow(c,false));
  for(const c of audio)box.append(qualityRow(c,false));
  if(video.length>main.length){const d=document.createElement('details');d.className='quality-advanced';const s=document.createElement('summary');s.textContent=st('Advanced formats');d.append(s);d.append(text('p','muted',st('Every available video format with its codec and ID. Most people do not need these.')));for(const c of [...video].sort((x,y)=>(y.height||0)-(x.height||0)||qualityRank(x)-qualityRank(y)))d.append(qualityRow(c,true));box.append(d)}
}
let inspectVideoBusy=false;
el('inspectVideo').onclick = async () => {
  if(inspectVideoBusy)return;
  inspectVideoBusy=true;
  videoInspection=null;
  el('videoStatus').textContent = st("Inspecting source...");
  el('qualityButtons').replaceChildren();
  const requestedURL=el('videoURL').value.trim();
  try {
    const r = await api('video-info', {URL:requestedURL,View:auxKind==='quality'?auxID:''});
    if(el('videoURL').value.trim()!==requestedURL){el('videoStatus').textContent='';return}
    videoInspection={url:r.inspectedURL||requestedURL,token:r.inspection};
    el('videoStatus').textContent = r.title || st("Title unavailable");
    el('videoName').value = r.title || el('videoName').value;
    el('nameSource').textContent = st("Review the title before adding.");
    renderQualityChoices(r.choices||[]);
  } catch (e) {if(el('videoURL').value.trim()===requestedURL)el('videoStatus').textContent = SailLocale.errorText(e.message);}
  finally{inspectVideoBusy=false}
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
    // Same rule as choosing a format: the review window is not gated on a state refresh.
    const r=await api('stream-add',{URL:el('videoURL').value.trim(),Name:el('videoName').value});
    if(!state||!state.desktop){await refresh();openReview(r.id)}
    else{try{await api('review-window',{ID:r.id});if(auxKind==='quality')closeAuxiliaryView();else if(!auxKind)tab('downloads')}catch(e){toast(SailLocale.errorText(e.message),true)}refresh()}
  }catch(e){toast(SailLocale.errorText(e.message),true)}
  finally{streamBusy=false}
};
let videoChoiceBusy=false;
async function addVideoChoice(id) {
 if(videoChoiceBusy)return;
  if(!videoInspection||videoInspection.url!==el('videoURL').value.trim()){el('qualityButtons').replaceChildren();el('videoStatus').textContent=st('Inspect this URL again before choosing a format.');return}
  videoChoiceBusy=true;
  const buttons=[...el('qualityButtons').querySelectorAll('button')];
  buttons.forEach(b=>b.disabled=true);
  try {
  // api(), not action(): action() awaits a full state refresh before returning, and the review window was
  // gated on that refresh. In the reported log video-add succeeded and no review-window request ever
  // followed, so choosing a format opened nothing. Open the review first; refresh is cosmetic here.
  const r = await api('video-add', {URL:videoInspection.url,Inspection:videoInspection.token,ChoiceID:id,Name:el('videoName').value,VideoStart:el('videoStart').value,VideoEnd:el('videoEnd').value});
  if(!state||!state.desktop){await refresh();buttons.forEach(b=>b.disabled=false);openReview(r.id);return}
  try{
    await api('review-window',{ID:r.id});
  }catch(e){
    // The entry exists and is awaiting review in the main window; say so instead of silently staying put.
    // Buttons come back so the same choice can be clicked again (the add is idempotent) to retry the window.
    el('videoStatus').textContent=SailLocale.errorText(e.message);
    toast(SailLocale.errorText(e.message),true);
    buttons.forEach(b=>b.disabled=false);
    refresh();
    return;
  }
  if(auxKind==='quality')closeAuxiliaryView();else tab('downloads');
  refresh();
 }catch(e){
  el('videoStatus').textContent=SailLocale.errorText(e.message);
  toast(SailLocale.errorText(e.message),true);
  buttons.forEach(b=>b.disabled=false);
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
// Sail reads the release list in the background, so the page asks for the answer instead of holding a request open.
async function updateCheckResult(auto){
  const start=await api('sail-update',{Action:'check',Auto:!!auto});
  if(start.skipped)return start;
  for(let i=0;i<200;i++){
    const s=await api('sail-update',{Action:'check-result'});
    if(!s.running){if(s.error)throw Error(s.error);return s.result||{}}
    await new Promise(r=>setTimeout(r,500))
  }
  throw Error(st('Could not reach GitHub to check for updates. Check your internet connection and try again.'))
}
el('updateCheck').onclick=async()=>{
  el('updateStatus').textContent=st('Checking for updates...');updateButtons(true,false);updateShowVersion();
  try{
    const r=await updateCheckResult();
    updateLatest=r.outcome==='newer'?r:null;
    const t=el('updateStatus');
    if(r.outcome==='newer')updateShowDialog(r);
    if(r.outcome==='newer')t.textContent=updateOfferText(r);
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
const updateOfferText=r=>st('A newer version is available: {latest}. This version: {version}.').replace('{latest}',r.latest.version).replace('{version}',r.current)+(r.latest.prerelease?' '+st('This is a prerelease (beta), not a final release.'):'')+(r.latest.size?' ('+size(r.latest.size)+')':'');
function updateShowDialog(r){
  updateDialogSet('offer',updateOfferText(r));
  el('updateDialogHead').textContent=st("What's new in {v0}",{v0:r.latest.version});
  el('updateDialogNotes').textContent=r.latest.notes||st('No release notes were published for this version.');
  updateWarned=updateRunningCount()>0;
  el('updateDialogFoot').textContent=updateWarned?updateWarnText():st('Release notes are shown as published, in English.');
  try{el('updateDialog').showModal()}catch(e){}
}
let updateDismissed='',autoUpdateDone=false;
// The update popup belongs to this run of Sail, not to this load of the page: the page can be loaded again inside
// one run, and a second automatic popup after the user closed the first one is the bug. sessionStorage survives a
// reload of the window and is empty in a new one, so the next start of Sail offers the update again.
function updatePopupOffered(){try{return sessionStorage.getItem('sailUpdatePopup')==='1'}catch(e){return false}}
function updatePopupOffer(){try{sessionStorage.setItem('sailUpdatePopup','1')}catch(e){}}
el('updateDialogCancel').onclick=async()=>{
  updateDismissed=updateLatest&&updateLatest.latest?updateLatest.latest.tag:'';
  const wasDownloading=updateDialogMode==='downloading';
  el('updateDialog').close();
  if(wasDownloading){updateWantInstall=false;try{await api('sail-update',{Action:'cancel'})}catch(e){}}};
el('autoUpdateCheck').onchange=async()=>{const on=el('autoUpdateCheck').checked;try{await api('auto-update-check',{NoAutoUpdateCheck:!on});if(state&&state.state)state.state.NoAutoUpdateCheck=!on}catch(e){toast(SailLocale.errorText(e.message),true);el('autoUpdateCheck').checked=!(state&&state.state&&state.state.NoAutoUpdateCheck)}};
function updateAutoSync(){if(!state||!state.state||document.activeElement===el('autoUpdateCheck'))return;el('autoUpdateCheck').checked=!state.state.NoAutoUpdateCheck}
// Automatic check once per run of Sail: silent unless a newer version exists.
async function updateAutoCheck(){
  if(autoUpdateDone||updatePopupOffered()||!state||!state.state||state.state.NoAutoUpdateCheck)return;autoUpdateDone=true;
  try{
    const r=await updateCheckResult(true);
    if(r.skipped||r.outcome!=='newer')return;
    updateLatest=r;updateShowVersion();updateButtons(false,false);
    el('updateStatus').textContent=updateOfferText(r);
    if(r.latest.tag!==updateDismissed&&!document.querySelector('dialog[open]')){updatePopupOffer();updateShowDialog(r)}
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
el('updateOpen').onclick=async()=>{try{await api('sail-update',{Action:'open-folder'})}catch(e){toast(SailLocale.errorText(e.message),true)}};
for(const b of document.querySelectorAll('[data-tab="about"]'))b.addEventListener('click',updateShowVersion);

tabSnapshot();
// The first draw waits for the page to finish loading. app.js runs before the UI scripts that follow it, and a
// state reply that arrived between two script tags used to reach this draw while helpers such as
// refreshToolbar, refreshUserAgent and refreshServerDate were not defined yet, which threw and left the window
// half drawn. DOMContentLoaded fires only after every script tag below this one has run.
let refreshingStarted = false;
const startRefreshing = () => {
  if (refreshingStarted) return;
  refreshingStarted = true;
  // The header pill starts with the word Connecting... in the HTML. Clear it before the first request, so a slow
  // or refused reply can never leave that word sitting in the header. The failure path still sets its own text.
  {const ed=el('edition');if(ed)ed.textContent=''}
  refresh();
  setInterval(refresh, 1500);
};
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', startRefreshing, { once: true });
  setTimeout(startRefreshing, 4000); // fallback if that event never comes
} else startRefreshing();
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
 "smartRules": "<path d=\"M3 6h18\" /> <path d=\"M7 12h10\" /> <path d=\"M10 18h4\" />",
 "categories": "<rect width=\"7\" height=\"7\" x=\"3\" y=\"3\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"14\" y=\"3\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"14\" y=\"14\" rx=\"1\" /> <rect width=\"7\" height=\"7\" x=\"3\" y=\"14\" rx=\"1\" />",
 "downloadProxy": "<circle cx=\"12\" cy=\"12\" r=\"10\" /> <path d=\"M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20\" /> <path d=\"M2 12h20\" />",
 "downloadQuota": "<path d=\"m12 14 4-4\" /> <path d=\"M3.34 19a10 10 0 1 1 17.32 0\" />",
 "userAgent": "<rect width=\"20\" height=\"14\" x=\"2\" y=\"3\" rx=\"2\" /> <line x1=\"8\" x2=\"16\" y1=\"21\" y2=\"21\" /> <line x1=\"12\" x2=\"12\" y1=\"17\" y2=\"21\" />",
 "settings": "<path d=\"M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915\" /> <circle cx=\"12\" cy=\"12\" r=\"3\" />",
 "tools": "<path d=\"M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.106-3.105c.32-.322.863-.22.983.218a6 6 0 0 1-8.259 7.057l-7.91 7.91a1 1 0 0 1-2.999-3l7.91-7.91a6 6 0 0 1 7.057-8.259c.438.12.54.662.219.984z\" />",
 "browser": "<rect x=\"2\" y=\"4\" width=\"20\" height=\"16\" rx=\"2\" /> <path d=\"M10 4v4\" /> <path d=\"M2 8h20\" /> <path d=\"M6 4v4\" />",
 "torrentSettings": "<path d=\"M10 7.75a.75.75 0 0 1 1.142-.638l3.664 2.249a.75.75 0 0 1 0 1.278l-3.664 2.25a.75.75 0 0 1-1.142-.64z\" /> <path d=\"M12 17v4\" /> <path d=\"M8 21h8\" /> <rect x=\"2\" y=\"3\" width=\"20\" height=\"14\" rx=\"2\" />",
 "torrents": "<path d=\"m6 15-4-4 6.75-6.77a7.79 7.79 0 0 1 11 11L13 22l-4-4 6.39-6.36a2.14 2.14 0 0 0-3-3L6 15\" /> <path d=\"m5 8 4 4\" /> <path d=\"m12 15 4 4\" />",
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
let trCfgDirty=false;
// The listen port setting: "auto" is a new port at every start, "keep" is one port Sail picks once, "fixed" is
// the number typed here. The line under it always shows the port the engine really opened.
function portModeValue(){const s=el('trPortMode');return s&&['auto','keep','fixed'].includes(s.value)?s.value:'auto'}
function setPortMode(mode,port){const s=el('trPortMode');if(!s)return;if(!['auto','keep','fixed'].includes(mode))mode='auto';s.value=mode;const p=el('trPort');if(p){if(document.activeElement!==p)p.value=port||0;p.readOnly=mode!=='fixed';p.setAttribute('aria-readonly',mode!=='fixed'?'true':'false')}}
// Connectability, measured locally: a port is open, and whether a peer has ever connected in from outside.
// Nothing here is an outside test, so the label never claims more than Sail can see.
function connectLabel(k){return k==='online'?st('Reachable'):(k==='firewalled'?st('Listening, no incoming connection yet'):st('Offline'))}
function connectDetail(k){
  if(k==='online')return st('Reachable: a peer connected to your port from outside.');
  if(k==='firewalled')return st('Listening on the port, but no peer has connected in yet. That is normal when nothing is downloading; a router forward or firewall may also be the reason.');
  return st('Not listening on the port yet.');
}
function refreshPortInUse(){
  const c=(state&&state.torrentConnect)||{state:'offline',port:0};
  const k=['online','firewalled','offline'].includes(c.state)?c.state:'offline';
  const v=Number((state&&state.torrentPort)||c.port||0);
  // The port number stays visible in every mode. Automatic and Sail-picked show the port the engine really opened; only
  // "A port I choose" lets it be typed.
  const mode=portModeValue(),num=el('trPort');
  if(num){num.readOnly=mode!=='fixed';if(mode!=='fixed'&&v>0&&document.activeElement!==num)num.value=v}
  const n=el('trPortInUse');if(n)n.textContent=v>0?st('Port in use: {v0}',{v0:v}):st('The torrent engine is not running yet.');
  const d=el('trPortStatus');if(d)d.textContent=connectDetail(k);
  // Both header pills report connection state to the user, so both belong to the Torrents tab: the port pill here
  // and the edition pill next to it. Its text and its failure path are unchanged; only where it is shown changes.
  const ed=el('edition');
  if(ed)ed.classList.toggle('hidden',currentTabId!=='torrents');
  const bar=el('netBar');
  if(bar){
    bar.className='netbar '+k;
    // The pill reports the torrent listen port. Shown on every tab it read as the browser-extension
    // connection status, so it belongs to the torrent tabs only.
    // The pill reports the torrent listen port, so it belongs to the torrent tab only. The separate
    // download and progress windows have no tabs and hide the whole header, so nothing shows there.
    bar.classList.toggle('hidden',currentTabId!=='torrents');
    const l=el('netLabel');if(l)l.textContent=connectLabel(k);
    const p=el('netPort');if(p)p.textContent=v>0?st('Port {v0}',{v0:v}):'';
    bar.title=connectDetail(k)+' '+st('Checked locally from incoming peer connections, not by an outside test.');
  }
}
function loadTorrentCfg(){const c=(state.state&&state.state.TorrentCfg)||{};el('trDownKB').value=c.DownKB||0;el('trUpKB').value=c.UpKB||0;el('trMaxActive').value=c.MaxActive||0;el('trPort').value=c.Port||0;el('trWatchDir').value=c.WatchDir||'';el('trCacheGB').value=c.CacheGB||5;el('trDeleteCache').checked=!c.KeepCache;setPortMode(c.PortMode||((c.RandomPort||!c.Port)?'auto':'fixed'),c.Port||0);el('trPortForward').checked=!c.NoPortForward;el('trDHT').checked=!c.NoDHT;el('trPEX').checked=!c.NoPEX;el('trLSD').checked=!!c.LSD;el('trUTP').checked=!c.NoUTP;el('trTCP').checked=!c.NoTCP;el('trEncryption').value=c.Encryption||'';el('trAnon').checked=!!c.Anonymous;el('trMaxConns').value=c.MaxConns||0;el('trRatio').value=c.RatioLimit||0;el('trSeedMin').value=c.SeedMinutes||0;loadSubCfg(c)}
for(const id of['trDownKB','trUpKB','trMaxActive','trPort','trWatchDir','trCacheGB','trDeleteCache','trPortMode','trPortForward','trDHT','trPEX','trLSD','trUTP','trTCP','trEncryption','trAnon','trMaxConns','trRatio','trSeedMin'])el(id).addEventListener('input',()=>{trCfgDirty=true});
if(el('trPortMode'))el('trPortMode').addEventListener('change',()=>{trCfgDirty=true;setPortMode(portModeValue(),Number(el('trPort').value)||0)});
el('trWatchBrowse').onclick=async()=>{await browse('trWatchDir');trCfgDirty=true};

var SUB_LANGS=[['en','English'],['ar','العربية'],['fa','فارسی'],['de','Deutsch'],['es','Español'],['fr','Français'],['pt','Português'],['ru','Русский'],['tr','Türkçe'],['it','Italiano'],['hi','हिन्दी'],['id','Bahasa Indonesia']];
var subFontsLoaded=false;
function subPct(v,def){const n=parseInt(v,10);return n>0?n:def}
function loadSubCfg(c){
  const sl=el('trSubLang');if(!sl.options.length)for(const [k,n] of SUB_LANGS){const o=document.createElement('option');o.value=k;o.textContent=n;sl.append(o)}
  for(const [id,key] of [['trSubLang2','SubLang2'],['trSubLang3','SubLang3']]){const s2=el(id);if(!s2.options.length){const o0=document.createElement('option');o0.value='';o0.textContent=trT('None');o0.dataset.i18n='None';s2.append(o0);for(const [k,n] of SUB_LANGS){const o=document.createElement('option');o.value=k;o.textContent=n;s2.append(o)}}s2.value=c[key]||''}
  sl.value=c.SubLang||'en';el('trSubAuto').checked=!c.NoSubAuto;
  const f=c.SubFont||'Arial';const fs=el('trSubFont');if(![...fs.options].some(o=>o.value===f)){const o=document.createElement('option');o.value=f;o.textContent=f;fs.append(o)}fs.value=f;
  el('trSubSize').value=c.SubSize||36;el('trSubRaise').value=c.SubRaise||0;el('trSubTextColor').value=c.SubTextColor||'#ffffff';el('trSubTextOpacity').value=c.SubTextOpacity||100;
  el('trSubOutline').checked=!c.NoSubOutline;el('trSubOutlineW').value=c.SubOutlineWidth||3;el('trSubOutlineColor').value=c.SubOutlineColor||'#000000';
  el('trSubShadow').checked=!!c.SubShadow;el('trSubBox').checked=!!c.SubBox;el('trSubBackColor').value=c.SubBackColor||'#000000';el('trSubBackOpacity').value=c.SubBackOpacity||60;
  subPreview();
}
function subCfg(){return{SubLang2:el('trSubLang2').value,SubLang3:el('trSubLang3').value,SubLang:el('trSubLang').value==='en'?'':el('trSubLang').value,NoSubAuto:!el('trSubAuto').checked,SubFont:el('trSubFont').value,SubSize:subPct(el('trSubSize').value,36),SubRaise:Math.max(0,Math.min(60,parseInt(el('trSubRaise').value,10)||0)),SubTextColor:el('trSubTextColor').value,SubTextOpacity:subPct(el('trSubTextOpacity').value,100),NoSubOutline:!el('trSubOutline').checked,SubOutlineWidth:subPct(el('trSubOutlineW').value,3),SubOutlineColor:el('trSubOutlineColor').value,SubBox:el('trSubBox').checked,SubShadow:el('trSubShadow').checked,SubBackColor:el('trSubBackColor').value,SubBackOpacity:subPct(el('trSubBackOpacity').value,60)}}
function subRGBA(hex,pct){const n=parseInt(hex.slice(1),16);return 'rgba('+(n>>16&255)+','+(n>>8&255)+','+(n&255)+','+(Math.max(0,Math.min(100,pct))/100)+')'}
const SUB_FRAME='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';
function subPreview(){
  const c=subCfg(),p=el('trSubPreview'),s=p.firstElementChild;
  // The preview is a small 16:9 player: sizes follow the frame height the way the player scales them (720 px is the reference).
  const H=p.clientHeight||315,k=H/720;
  s.style.fontFamily='"'+c.SubFont+'",sans-serif';s.style.fontSize=Math.max(8,c.SubSize*k)+'px';s.style.color=subRGBA(c.SubTextColor,c.SubTextOpacity);
  p.style.paddingBottom=(H*(c.SubRaise/100)+H*0.03)+'px';
  s.style.background=c.SubBox?subRGBA(c.SubBackColor,c.SubBackOpacity):'none';
  s.style.padding=c.SubBox?'0 '+Math.round(8*k*2)+'px':'0';
  const w=Math.max(1,Math.round(c.SubOutlineWidth*k)),o=c.SubOutlineColor;
  const sh=[];if(!c.SubBox&&!c.NoSubOutline)for(const d of [[-w,0],[w,0],[0,-w],[0,w],[-w,-w],[w,w],[-w,w],[w,-w]])sh.push(d[0]+'px '+d[1]+'px 0 '+o);
  if(!c.SubBox&&c.SubShadow)sh.push(Math.max(1,Math.round(2*k*2))+'px '+Math.max(1,Math.round(3*k*2))+'px '+Math.max(2,Math.round(4*k*2))+'px rgba(0,0,0,.7)');
  s.style.textShadow=sh.length?sh.join(','):'none';
  if(!p.dataset.framed){p.dataset.framed='1';p.style.backgroundImage='url(data:image/jpeg;base64,'+SUB_FRAME+')';p.style.backgroundSize='100% 100%';p.style.backgroundPosition='center';if(window.ResizeObserver)new ResizeObserver(()=>subPreview()).observe(p)}
}
async function loadSubFonts(){
  if(subFontsLoaded)return;subFontsLoaded=true;
  try{const r=await api('torrents',{Action:'fonts'});const fs=el('trSubFont'),cur=fs.value;fs.textContent='';for(const f of r.fonts||[]){const o=document.createElement('option');o.value=f;o.textContent=f;fs.append(o)}if(![...fs.options].some(o=>o.value===cur)){const o=document.createElement('option');o.value=cur;o.textContent=cur;fs.append(o)}fs.value=cur;subPreview()}catch(_){subFontsLoaded=false}
}
const trT=(k,a)=>String(st(k,a));
// Links to other sites open in the default browser, never inside the Sail window.
(function(){
  const external=h=>{try{const u=new URL(h,location.href);return (u.protocol==='https:'||u.protocol==='http:')&&u.origin!==location.origin?u.href:''}catch(_){return ''}};
  const openOut=u=>api('open-external',{Url:u}).catch(e=>toast(SailLocale.errorText(e.message),true));
  document.addEventListener('click',e=>{if(!state.desktop||e.defaultPrevented)return;const a=e.target.closest&&e.target.closest('a[href]');if(!a)return;const u=external(a.getAttribute('href'));if(!u)return;e.preventDefault();openOut(u)},true);
  const wo=window.open;
  window.open=function(u,...r){if(state.desktop){const x=external(u);if(x){openOut(x);return null}}return wo.call(window,u,...r)};
})();
async function loadSubKeyState(){return loadKeyStates('sub')}
// The mature-results gate: the key field for the adult source exists only while the setting is on,
// and turning the setting on asks for the owner's password first. Turning it off never asks.
let adultRevealed=false;
function applyMetaAdultGate(){
  const ad=el('trMetaAdult');if(!ad)return;
  const on=!!ad.checked;
  // The option itself stays out of sight until the hidden gesture in About reveals it for this session.
  const box=el('trMetaAdultBox');if(box){box.hidden=!adultRevealed;box.style.display=adultRevealed?'':'none'}
  const row=el('trMetaAdultRow');if(row){row.hidden=!adultRevealed;row.style.display=adultRevealed?'':'none'}
  const key=el('trMetaAdultKey');if(key){const k=on&&adultRevealed;key.hidden=!k;key.style.display=k?'':'none'}
  // The password row is shown only while it is being asked for, never on its own.
  const pr=el('trMetaAdultPass');if(pr){pr.hidden=true;pr.style.display='none'}
  const pi=el('trMetaAdultPassInput');if(pi)pi.value='';
  const st=el('trMetaAdultPassState');if(st)st.textContent='';
}
function showAdultPassError(text){
  const st=el('trMetaAdultPassState');if(!st)return;
  st.textContent=text||'';st.style.color=text?'#d64545':'';
}
function askAdultPassword(){
  const ad=el('trMetaAdult');if(!ad)return;
  ad.checked=false;
  const key=el('trMetaAdultKey');if(key){key.hidden=true;key.style.display='none'}
  const pr=el('trMetaAdultPass');if(pr){pr.hidden=false;pr.style.display=''}
  const pi=el('trMetaAdultPassInput');if(pi){pi.value='';pi.focus()}
  showAdultPassError('');
}
async function unlockAdult(){
  const ad=el('trMetaAdult'),pi=el('trMetaAdultPassInput');if(!ad||!pi)return;
  const pass=pi.value;
  if(!pass){showAdultPassError(trT('Invalid password'));pi.focus();return}
  const btn=el('trMetaAdultUnlock');if(btn)btn.disabled=true;
  try{
    await api('torrents',{Action:'meta-adult',On:true,Pass:pass});
    pi.value='';ad.checked=true;applyMetaAdultGate();
  }catch(e){
    showAdultPassError(SailLocale.errorText(e.message));
    pi.value='';pi.focus();
  }finally{if(btn)btn.disabled=false}
}
async function lockAdult(){
  const ad=el('trMetaAdult');if(!ad)return;
  try{await api('torrents',{Action:'meta-adult',On:false});ad.checked=false;applyMetaAdultGate()}
  catch(e){toast(SailLocale.errorText(e.message),true);ad.checked=true;applyMetaAdultGate()}
}
async function loadMetaKeyState(){
  await loadKeyStates('meta');
  try{const r=await api('torrents',{Action:'meta-keys'});const on=el('trMetaOn'),ad=el('trMetaAdult');if(on&&document.activeElement!==on)on.checked=r.on!==false;if(ad&&document.activeElement!==ad)ad.checked=!!r.adult}catch(_){}
  applyMetaAdultGate();
}
async function loadKeyStates(kind){
  try{const r=await api('torrents',{Action:kind+'-keys'});document.querySelectorAll('.subkey').forEach(b=>{if((b.dataset.kind||'sub')!==kind)return;const on=!!(r.saved||{})[b.dataset.svc];const sv=b.querySelector('.subkey-state');sv.dataset.i18n=on?'Key saved':'No key saved';sv.textContent=trT(on?'Key saved':'No key saved');b.querySelector('.subkey-remove').disabled=!on;const ip=b.querySelector('.subkey-input');if(on&&(ip.value===''||ip.dataset.masked==='1')){ip.value='\u2022'.repeat(24);ip.dataset.masked='1'}else if(!on&&ip.dataset.masked==='1'){ip.value='';ip.dataset.masked=''}})}catch(_){}
}
// ThePornDB hands out tokens with a separator, so its field accepts one more character.
const keyShape=(k,svc)=>(svc==='theporndb'?/^[A-Za-z0-9._\-|]{8,200}$/:/^[A-Za-z0-9._\-]{8,200}$/).test(k);
document.querySelectorAll('.subkey').forEach(b=>{
  const kind=b.dataset.kind||'sub';
  const reload=()=>loadKeyStates(kind);
  const inp=b.querySelector('.subkey-input');
  const set=async key=>{try{await api('torrents',{Action:kind+'-key-set',Service:b.dataset.svc,Key:key});inp.value='';inp.dataset.masked='';toast(trT(key?'Key saved':'Key removed'))}catch(e){toast(SailLocale.errorText(e.message),true)}reload()};
  const chk=document.createElement('p');chk.className='meta subkey-check';chk.setAttribute('role','status');chk.setAttribute('aria-live','polite');chk.style.minHeight='1.3em';chk.style.margin='4px 0';
  b.querySelector('.subkey-row').after(chk);
  let chkTimer=null,chkSeq=0;
  const showChk=(kind,text)=>{chk.textContent='';if(!kind)return;const ic=document.createElement('strong');ic.setAttribute('aria-hidden','true');ic.textContent=kind==='valid'?'\u2713 ':kind==='invalid'?'\u2717 ':kind==='busy'?'':'! ';ic.style.color=kind==='valid'?'#2e9e5b':kind==='invalid'?'#d64545':'inherit';const t=document.createElement('span');t.textContent=text;if(kind==='valid'||kind==='invalid'){t.style.color=ic.style.color;t.style.fontWeight='600'}chk.append(ic,t)};
  inp.addEventListener('focus',()=>{if(inp.dataset.masked==='1'){inp.value='';inp.dataset.masked=''}});
  inp.addEventListener('blur',()=>{if(inp.value.trim()===''){inp.dataset.masked='';reload()}});
  inp.addEventListener('input',()=>{if(inp.dataset.masked==='1'){inp.dataset.masked='';inp.value=''}clearTimeout(chkTimer);chkSeq++;const k=inp.value.trim();if(!keyShape(k,b.dataset.svc)){showChk('');return}const my=chkSeq;showChk('busy',trT('Checking key...'));chkTimer=setTimeout(async()=>{try{const r=await api('torrents',{Action:kind+'-key-check',Service:b.dataset.svc,Key:k});if(my!==chkSeq)return;if(r.result==='valid')showChk('valid',trT('Valid key'));else if(r.result==='invalid')showChk('invalid',trT('Invalid key'));else showChk('warn',trT("Can't reach the service"))}catch(_){if(my===chkSeq)showChk('warn',trT("Can't reach the service"))}},800)});
  b.querySelector('.subkey-save').onclick=()=>{const k=inp.dataset.masked==='1'?'':inp.value.trim();if(k){chkSeq++;clearTimeout(chkTimer);showChk('');set(k)}};
  b.querySelector('.subkey-remove').onclick=()=>set('');
});
for(const id of['trSubLang','trSubLang2','trSubLang3','trSubAuto','trSubFont','trSubSize','trSubRaise','trSubTextColor','trSubTextOpacity','trSubOutline','trSubOutlineW','trSubOutlineColor','trSubBox','trSubBackColor','trSubBackOpacity'])el(id).addEventListener('input',()=>{trCfgDirty=true;subPreview()});
el('trSubFont').addEventListener('focus',loadSubFonts);
el('trSettingsApply').onclick=async()=>{const n=id=>Math.max(0,parseInt(el(id).value,10)||0);const c={DownKB:n('trDownKB'),UpKB:n('trUpKB'),MaxActive:n('trMaxActive'),Port:(()=>{const m=portModeValue();return m==='fixed'?n('trPort'):(m==='keep'?Number(((state.state||{}).TorrentCfg||{}).Port||0):0)})(),PortMode:portModeValue(),WatchDir:el('trWatchDir').value.trim(),CacheGB:Math.max(1,n('trCacheGB')),KeepCache:!el('trDeleteCache').checked,RandomPort:portModeValue()==='auto',NoPortForward:!el('trPortForward').checked,NoDHT:!el('trDHT').checked,NoPEX:!el('trPEX').checked,LSD:el('trLSD').checked,NoUTP:!el('trUTP').checked,NoTCP:!el('trTCP').checked&&el('trUTP').checked,Encryption:el('trEncryption').value,Anonymous:el('trAnon').checked,MaxConns:n('trMaxConns'),RatioLimit:Math.max(0,parseFloat(el('trRatio').value)||0),SeedMinutes:n('trSeedMin'),...subCfg()};if(portModeValue()==='fixed'&&(n('trPort')<1024||n('trPort')>65535)){toast(st('Enter a port number between 1024 and 65535.'),true);return}try{await api('torrent-settings',{TorrentCfg:c});if(state.state)state.state.TorrentCfg=c;trCfgDirty=false;toast(trT('Torrent settings saved'))}catch(e){toast(SailLocale.errorText(e.message),true)}};
el('trSettingsDefault').onclick=()=>{el('trDownKB').value=0;el('trUpKB').value=0;el('trMaxActive').value=0;el('trPort').value=0;el('trWatchDir').value='';el('trCacheGB').value=5;el('trDeleteCache').checked=true;setPortMode('auto',0);el('trPortForward').checked=true;el('trDHT').checked=true;el('trPEX').checked=true;el('trLSD').checked=false;el('trUTP').checked=true;el('trTCP').checked=true;el('trEncryption').value='';el('trAnon').checked=false;el('trMaxConns').value=0;el('trRatio').value=0;el('trSeedMin').value=0;loadSubCfg({});trCfgDirty=true};
el('trSettingsCancel').onclick=()=>{trCfgDirty=false;loadTorrentCfg()};
el('trMetaOn').onchange=async()=>{const on=el('trMetaOn').checked;try{await api('torrents',{Action:'meta-toggle',On:on})}catch(e){toast(SailLocale.errorText(e.message),true);el('trMetaOn').checked=!on}};
el('trMetaAdult').onchange=()=>{if(el('trMetaAdult').checked){askAdultPassword();return}lockAdult()};
el('trMetaAdultUnlock').onclick=unlockAdult;
// Clearing the cached lookups: the button says what it deletes and the toast confirms, so a wrong match or a
// lookup that failed while a source was down is looked up again instead of staying on the card for good.
const metaClear=el('trMetaClear');
if(metaClear){metaClear.textContent=trT('Delete')+' '+trT('Metadata');metaClear.title=metaClear.textContent;metaClear.onclick=async()=>{metaClear.disabled=true;try{await api('torrents',{Action:'meta-clear'});toast(trT('Done'))}catch(e){toast(SailLocale.errorText(e.message),true)}finally{metaClear.disabled=false}}}
el('trMetaAdultCancel').onclick=()=>{const ad=el('trMetaAdult');if(ad)ad.checked=false;applyMetaAdultGate()};
el('trMetaAdultPassInput').addEventListener('keydown',e=>{if(e.key==='Enter'){e.preventDefault();unlockAdult()}});
applyMetaAdultGate();
el('trAssoc').onchange=async()=>{if(trAssocBusy)return;trAssocBusy=true;const want=el('trAssoc').checked;try{await api('torrents',{Action:'assoc-set',On:want})}catch(e){toast(SailLocale.errorText(e.message),true)}trAssocBusy=false;try{await refresh()}catch(_){}};
el('trCaptureLinks').onchange=async()=>{const on=el('trCaptureLinks').checked;try{await api('torrent-capture',{NoTorrentCapture:!on});if(state.state)state.state.NoTorrentCapture=!on}catch(e){toast(SailLocale.errorText(e.message),true);el('trCaptureLinks').checked=!(state.state&&state.state.NoTorrentCapture)}};
el('showTorrentsTab').onchange=async()=>{const show=el('showTorrentsTab').checked;try{await api('torrents-tab',{HideTorrents:!show});if(state.state)state.state.HideTorrents=!show;document.querySelectorAll('[data-tab="torrents"]').forEach(b=>b.hidden=!show)}catch(e){toast(SailLocale.errorText(e.message),true);el('showTorrentsTab').checked=!(state.state&&state.state.HideTorrents)}};
el('trackerListURL').onchange=async()=>{try{await api('tracker-list-url',{TrackerListURL:el('trackerListURL').value.trim()});if(state.state)state.state.TrackerListURL=el('trackerListURL').value.trim();toast(trT('Tracker list saved'))}catch(e){toast(SailLocale.errorText(e.message),true);el('trackerListURL').value=(state.state&&state.state.TrackerListURL)||''}};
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

let logViewLoading = false;
async function loadLogView() {
  const view = el('logView'), status = el('logStatus');
  if (!view || logViewLoading) return;
  logViewLoading = true;
  const refresh = el('refreshLog');
  if (refresh) refresh.disabled = true;
  try {
    // The newest lines only: the whole log is about 2 MB once it has rotated, and putting that in
    // this box left it blank. Copy log still copies everything.
    const r = await api('app-log?tail=1');
    if (r.Path) el('logPath').textContent = r.Path;
    // Never leave the box blank: an empty reply, or one without text, is shown as what it is.
    view.value = (r.Text && String(r.Text).trim()) ? r.Text : 'Sail returned no log lines. Use Open log folder to check the log file, then choose Refresh log.';
    status.textContent = '';
    // Scroll after the box is on screen. Setting scrollTop while Show log is still closed measures
    // a hidden box and can leave the opened log scrolled past its last line, looking empty.
    requestAnimationFrame(() => { view.scrollTop = view.scrollHeight; });
  } catch (e) {
    const message = SailLocale.errorText(e.message);
    status.textContent = message;
    if (!view.value) view.value = 'The log could not be loaded: ' + message;
  } finally {
    logViewLoading = false;
    if (refresh) refresh.disabled = false;
  }
}
if (el('refreshLog')) el('refreshLog').onclick = loadLogView;
// Opening Show log loads the log. It used to load only when the Developer Log tab was opened, so
// expanding it later showed whatever that first load had left behind, including nothing.
if (el('logDetails')) el('logDetails').addEventListener('toggle', e => { if (e.target.open) loadLogView(); });
(function(){const v=el('updateVersion');if(!v)return;let n=0,t=0;v.addEventListener('click',()=>{const now=Date.now();if(now-t>1500)n=0;t=now;n++;if(n>=10){n=0;adultRevealed=true;applyMetaAdultGate();v.style.transition='opacity .25s';v.style.opacity='.25';setTimeout(()=>{v.style.opacity=''},300)}})})();
