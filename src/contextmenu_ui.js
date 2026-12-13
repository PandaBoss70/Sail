'use strict';
// Right-click menus for the whole program: text fields, selected text, the downloads list (also opened by its Actions
// button), queues, playlist rows and other text. One menu element is reused for all of them.
(function () {
  const menu = document.createElement('div');
  menu.id = 'sailMenu';
  menu.setAttribute('role', 'menu');
  menu.hidden = true;
  document.body.append(menu);
  const sub = document.createElement('div');
  sub.id = 'sailSubMenu';
  sub.setAttribute('role', 'menu');
  sub.hidden = true;
  document.body.append(sub);
  let anchorButton = null;

  function closeMenu() {
    menu.hidden = true;
    sub.hidden = true;
    menu.replaceChildren();
    sub.replaceChildren();
    if (anchorButton) anchorButton.setAttribute('aria-expanded', 'false');
    anchorButton = null;
  }
  function place(box, x, y, rect) {
    box.style.left = '0px';
    box.style.top = '0px';
    box.hidden = false;
    const w = box.offsetWidth, h = box.offsetHeight, vw = innerWidth, vh = innerHeight;
    let left = x, top = y;
    if (rect) {
      // Next to the parent item; flip to the other side when there is no room.
      const rtl = document.documentElement.dir === 'rtl';
      left = rtl ? rect.left - w : rect.right;
      if (left < 4 || left + w > vw - 4) left = rtl ? rect.right : rect.left - w;
      top = rect.top - 4;
    }
    if (left + w > vw - 4) left = vw - w - 4;
    if (top + h > vh - 4) top = vh - h - 4;
    box.style.left = Math.max(4, left) + 'px';
    box.style.top = Math.max(4, top) + 'px';
  }
  function fill(box, items, isSub) {
    box.replaceChildren();
    for (const it of items) {
      if (it === '-') {
        const hr = document.createElement('div');
        hr.className = 'sep';
        hr.setAttribute('role', 'separator');
        box.append(hr);
        continue;
      }
      if (it.checked !== undefined) {
        const row = document.createElement('button');
        row.type = 'button';
        row.setAttribute('role', 'menuitemcheckbox');
        row.setAttribute('aria-checked', it.checked ? 'true' : 'false');
        row.className = 'check';
        const tick = document.createElement('input');
        tick.type = 'checkbox';
        tick.checked = !!it.checked;
        tick.tabIndex = -1;
        tick.style.pointerEvents = 'none';
        const label = document.createElement('span');
        label.textContent = it.label;
        row.append(tick, label);
        box.append(row);
        if (it.disabled) { row.disabled = true; tick.disabled = true }
        row.onclick = e => {
          e.stopPropagation();
          if (row.disabled) return;
          tick.checked = !tick.checked;
          row.setAttribute('aria-checked', tick.checked ? 'true' : 'false');
          if (!it.run) return;
          try { const r = it.run(tick.checked); if (r && r.catch) r.catch(err => toast(SailLocale.errorText(err.message || String(err)), true)) }
          catch (err) { toast(SailLocale.errorText(err.message || String(err)), true) }
        };
        continue;
      }
      const b = document.createElement('button');
      b.type = 'button';
      b.setAttribute('role', 'menuitem');
      b.className = it.danger ? 'danger' : '';
      const label = document.createElement('span');
      label.textContent = it.label;
      b.append(label);
      if (it.sub) {
        b.setAttribute('aria-haspopup', 'menu');
        const arrow = document.createElement('span');
        arrow.className = 'arrow';
        arrow.textContent = document.documentElement.dir === 'rtl' ? '‹' : '›';
        b.append(arrow);
      }
      if (it.disabled) b.disabled = true;
      const open = () => {
        if (!isSub) {
          if (it.sub) {
            fill(sub, it.sub, true);
            place(sub, 0, 0, b.getBoundingClientRect());
          } else sub.hidden = true;
        }
      };
      b.onmouseenter = () => { if (!b.disabled) open(); };
      b.onfocus = open;
      b.onclick = e => {
        e.stopPropagation();
        if (it.sub) { open(); sub.querySelector('button:not(:disabled)')?.focus(); return; }
        const run = it.run;
        closeMenu();
        if (run) setTimeout(() => { try { const r = run(); if (r && r.catch) r.catch(err => toast(SailLocale.errorText(err.message || String(err)), true)); } catch (err) { toast(SailLocale.errorText(err.message || String(err)), true); } }, 0);
      };
      box.append(b);
    }
  }
  function openMenu(items, x, y, anchor) {
    items = items.filter((it, i, a) => !(it === '-' && (i === 0 || i === a.length - 1 || a[i - 1] === '-')));
    if (!items.length) return;
    closeMenu();
    fill(menu, items, false);
    place(menu, x, y);
    if (anchor) { anchorButton = anchor; anchor.setAttribute('aria-expanded', 'true'); }
    menu.querySelector('button:not(:disabled)')?.focus({ preventScroll: true });
  }
  window.SailMenu = { open: openMenu, close: closeMenu };

  // Keyboard: arrows move, Right/Enter open a submenu, Left/Escape close it.
  document.addEventListener('keydown', e => {
    if (menu.hidden) return;
    const inSub = !sub.hidden && sub.contains(document.activeElement);
    const box = inSub ? sub : menu;
    const list = [...box.querySelectorAll('button:not(:disabled)')];
    const at = list.indexOf(document.activeElement);
    if (e.key === 'Escape') { e.preventDefault(); if (inSub) { const p = [...menu.querySelectorAll('button')].find(x => x.getAttribute('aria-haspopup')); sub.hidden = true; (p || menu.querySelector('button'))?.focus(); } else closeMenu(); }
    else if (e.key === 'ArrowDown') { e.preventDefault(); list[(at + 1) % list.length]?.focus(); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); list[(at - 1 + list.length) % list.length]?.focus(); }
    else if (e.key === 'Tab') closeMenu();
    else if ((e.key === 'ArrowRight' && document.documentElement.dir !== 'rtl') || (e.key === 'ArrowLeft' && document.documentElement.dir === 'rtl')) { const t = document.activeElement; if (t && t.getAttribute('aria-haspopup')) { e.preventDefault(); t.click(); } }
    else if ((e.key === 'ArrowLeft' && document.documentElement.dir !== 'rtl') || (e.key === 'ArrowRight' && document.documentElement.dir === 'rtl')) { if (inSub) { e.preventDefault(); const p = [...menu.querySelectorAll('button')].find(x => x.getAttribute('aria-haspopup')); sub.hidden = true; p?.focus(); } }
  }, true);
  document.addEventListener('mousedown', e => { if (!menu.hidden && !menu.contains(e.target) && !sub.contains(e.target)) closeMenu(); }, true);
  addEventListener('blur', closeMenu);
  addEventListener('resize', closeMenu);
  document.addEventListener('scroll', e => { if (!menu.contains(e.target) && !sub.contains(e.target)) closeMenu(); }, true);
  document.addEventListener('sail-language', closeMenu);

  // ---- clipboard and text helpers
  const textTypes = ['text', 'search', 'url', 'tel', 'password', 'email', 'number', ''];
  function editableOf(t) {
    if (!t || !t.closest) return null;
    const n = t.closest('input,textarea,[contenteditable=""],[contenteditable="true"]');
    if (!n) return null;
    if (n.tagName === 'INPUT' && !textTypes.includes(n.type)) return null;
    return n;
  }
  function selectedIn(n) {
    if (n.tagName === 'INPUT' || n.tagName === 'TEXTAREA') {
      try { if (n.selectionStart != null) return n.value.substring(n.selectionStart, n.selectionEnd); } catch (e) { /* number and email fields */ }
      return getSelection().toString();
    }
    return getSelection().toString();
  }
  async function writeClipboard(s) {
    try { await navigator.clipboard.writeText(s); toast(st('Copied')); }
    catch (e) { toast(st('Copy failed. Select and copy the text manually.'), true); }
  }
  function editMenu(n, x, y) {
    const sel = selectedIn(n);
    const readOnly = n.readOnly || n.disabled;
    const secret = n.tagName === 'INPUT' && n.type === 'password';
    const hasText = (n.value != null ? n.value : n.textContent || '').length > 0;
    const focus = () => { n.focus({ preventScroll: true }); };
    openMenu([
      { label: st('Undo'), disabled: readOnly, run: () => { focus(); document.execCommand('undo'); } },
      '-',
      { label: st('Cut'), disabled: readOnly || secret || !sel, run: () => { focus(); if (!document.execCommand('cut')) writeClipboard(sel); } },
      { label: st('Copy'), disabled: secret || !sel, run: () => { focus(); if (!document.execCommand('copy')) writeClipboard(sel); } },
      {
        label: st('Paste'), disabled: readOnly, run: async () => {
          let t = '';
          try { t = await navigator.clipboard.readText(); } catch (e) { toast(st('Paste failed. Use Ctrl+V instead.'), true); return; }
          if (!t) return;
          focus();
          if (!document.execCommand('insertText', false, t) && n.setRangeText) {
            n.setRangeText(t, n.selectionStart, n.selectionEnd, 'end');
            n.dispatchEvent(new Event('input', { bubbles: true }));
          }
        }
      },
      '-',
      { label: st('Select all'), disabled: !hasText, run: () => { focus(); if (n.select) n.select(); else document.execCommand('selectAll'); } }
    ], x, y);
  }

  // Nearest piece of text worth copying: a row, a card line or a code value.
  function blockText(t) {
    const n = t.closest && t.closest('.code,bdi,td,.pl-row,.job .filename,.meta,p,li,label,h1,h2,summary,.pill');
    if (!n) return '';
    const row = n.closest('tr') && n.tagName !== 'TD' ? n.closest('tr') : n;
    return (row.innerText || row.textContent || '').trim().replace(/\s+\n/g, '\n');
  }
  function textMenu(t, x, y) {
    const sel = getSelection().toString().trim();
    const link = t.closest && t.closest('a[href]');
    const items = [];
    if (sel) items.push({ label: st('Copy'), run: () => writeClipboard(getSelection().toString()) });
    else {
      const block = blockText(t);
      if (block) items.push({ label: st('Copy text'), run: () => writeClipboard(block) });
    }
    if (link && /^https?:/i.test(link.href)) items.push({ label: st('Copy link address'), run: () => writeClipboard(link.href) });
    return items;
  }

  // ---- downloads
  const running = j => j.Running || ['downloading', 'finalizing', 'connecting'].includes(j.Status);
  const job = id => state?.state.Jobs.find(j => j.ID === id);
  function openCard(j) {
    if (typeof currentTabId !== 'undefined' && currentTabId !== 'downloads') tab('downloads');
    selectedJobID = j.ID;
    renderDownloadTable(state.state.Jobs || [], el('jobs'));
    const card = el('jobs').querySelector('article.job');
    if (!card) { toast(st('This download is hidden by the list filters.'), true); return null; }
    return card;
  }
  function cardButton(card, key) { return [...card.querySelectorAll('button')].find(b => b.textContent === st(key)); }
  function viaCard(id, key, how) {
    const j = job(id);
    if (!j) return;
    const card = openCard(j);
    if (!card) return;
    const b = cardButton(card, key);
    if (!b) { toast(st('This action is not available for this download right now.'), true); return; }
    const d = b.closest('details');
    if (d) d.open = true;
    if (how === 'click') b.click();
    else { b.scrollIntoView({ block: 'center' }); b.focus(); }
  }
  function openPanel(id, summaryKey, focusSel) {
    const j = job(id);
    if (!j) return;
    const card = openCard(j);
    if (!card) return;
    const d = [...card.querySelectorAll('details')].find(x => x.querySelector('summary')?.textContent === st(summaryKey));
    if (!d) return;
    d.open = true;
    d.dispatchEvent(new Event('toggle'));
    d.scrollIntoView({ block: 'center' });
    (focusSel && d.querySelector(focusSel) || d.querySelector('input,textarea,select,button'))?.focus();
  }
  const exeLike = /\.(exe|com|bat|cmd|ps1|vbs|js|msi|scr|lnk)$/i;
  function redownload(j) {
    if (j.IsVideo) {
      tab('media');
      el('videoURL').value = j.URL;
      el('videoName').value = j.VideoName || '';
      el('videoURL').dispatchEvent(new Event('input', { bubbles: true }));
      el('inspectVideo').click();
      return;
    }
    tab('new');
    el('url').value = j.URL;
    el('name').value = j.Name || '';
    if (typeof el('url').oninput === 'function') el('url').oninput();
    el('add').click();
  }
  function bulk(ids, fn) { return Promise.all(ids.map(fn)); }

  function jobItems(ids) {
    const jobs = ids.map(job).filter(Boolean);
    if (!jobs.length) return [];
    const queues = state.state.Queues || [];
    const categories = state.state.Categories || [];
    const items = [];
    const moveItems = () => queues.map(q => ({ label: queueName(q), disabled: jobs.every(j => (j.QueueID || 'main') === q.ID) || jobs.some(j => j.Running), run: () => bulk(ids, id => action('assign-queue', { ID: id, QueueID: q.ID })) }));
    const categoryItems = () => [{ label: st('Uncategorized'), run: () => bulk(ids, id => action('job-category', { ID: id, CategoryID: '', ExpectedSettingsToken: state.settingsTokens?.['job-category:' + id] })) }].concat(categories.map(c => ({ label: c.Name, run: () => bulk(ids, id => action('job-category', { ID: id, CategoryID: c.ID, ExpectedSettingsToken: state.settingsTokens?.['job-category:' + id] })) })));
    const copyItems = () => [
      { label: st('Copy link'), run: () => writeClipboard(jobs.map(j => j.URL).join('\n')) },
      { label: st('Copy file name'), run: () => writeClipboard(jobs.map(j => j.Name).join('\n')) }
    ];
    if (jobs.length === 1) {
      const j = jobs[0], id = j.ID;
      const done = j.Status === 'complete' && !j.Running;
      const canPause = j.RetryAt || ['downloading', 'finalizing', 'queued', 'scheduled'].includes(j.Status);
      const canResume = ['paused', 'error'].includes(j.Status);
      if (j.Status === 'pending') items.push({ label: st('Review'), run: () => openReview(id) });
      if (done) {
        items.push({ label: st('Open file'), run: () => { if (exeLike.test(j.Name) && !confirm(st('Open this downloaded program or script? Only continue if you trust its source.'))) return; return action('completed-file', { ID: id, Action: 'file' }); } });
        items.push({ label: st('Open containing folder'), run: () => action('completed-file', { ID: id, Action: 'folder' }) });
      }
      if (canPause) items.push({ label: st('Pause'), run: () => action('job', { ID: id, Action: 'pause' }) });
      if (canResume) items.push({ label: st('Resume / retry'), run: () => action('job', { ID: id, Action: 'resume' }) });
      if (j.Status !== 'pending' && j.URL) items.push({ label: st('Redownload'), run: () => redownload(j) });
      if (!running(j) && j.Status !== 'pending' && !j.IsVideo) items.push({ label: st('Refresh address'), run: () => openPanel(id, 'Download properties', 'input[data-download-focus^=replacement-]') });
      if (j.Status !== 'pending') items.push({ label: st('Speed limit'), run: () => openPanel(id, 'Per-download speed limit') });
      items.push('-');
      items.push({ label: st('Move to queue'), sub: moveItems() });
      if (categories.length) items.push({ label: st('Category'), sub: categoryItems() });
      if (['queued', 'scheduled', 'paused'].includes(j.Status)) {
        items.push({ label: st('Move up'), run: () => action('queue', { ID: id, Action: 'up' }) });
        items.push({ label: st('Move down'), run: () => action('queue', { ID: id, Action: 'down' }) });
      }
      items.push('-');
      items.push({ label: st('Copy'), sub: copyItems() });
      items.push({ label: st('Properties'), run: () => openPanel(id, 'Download properties') });
      const more = [];
      if (done) more.push({ label: st('Verify checksum'), run: () => viaCard(id, 'Verify checksum', 'click') });
      if (done && !j.IsVideo) {
        more.push({ label: st('Convert'), run: () => viaCard(id, 'Convert', 'focus') });
        more.push({ label: st('Make smaller'), run: () => viaCard(id, 'Make smaller', 'focus') });
        more.push({ label: st('Pack into ZIP'), run: () => viaCard(id, 'Pack into ZIP', 'click') });
      }
      if (j.Referrer) more.push({ label: st('Open referring page'), run: () => viaCard(id, 'Open referring page', 'click') });
      if (j.Status !== 'pending') more.push({ label: st('Separate progress window'), run: () => viaCard(id, 'Separate progress window', 'click') });
      if (j.Status !== 'pending' && !j.IsVideo) more.push({ label: st('Mirrors'), run: () => viaCard(id, 'Save mirrors', 'focus') });
      if (selectedJobID === id) more.push({ label: st('Hide details'), run: () => { selectedJobID = ''; renderDownloadTable(state.state.Jobs || [], el('jobs')); } });
      if (more.length) items.push({ label: st('More'), sub: more });
    } else {
      const pausable = jobs.some(j => j.Running || ['queued', 'scheduled'].includes(j.Status));
      const resumable = jobs.every(j => !j.Running && ['paused', 'error'].includes(j.Status));
      if (resumable) items.push({ label: st('Resume / retry'), run: () => action('bulk-jobs', { IDs: ids, Action: 'resume' }) });
      if (pausable) items.push({ label: st('Pause'), run: () => action('bulk-jobs', { IDs: ids, Action: 'pause' }) });
      items.push('-');
      items.push({ label: st('Move to queue'), sub: moveItems() });
      if (categories.length) items.push({ label: st('Category'), sub: categoryItems() });
      items.push('-');
      items.push({ label: st('Copy'), sub: copyItems() });
    }
    items.push('-');
    items.push({
      label: st('Remove from list...'), danger: true, run: async () => {
        const ok = await removeDownloads(ids, () => action('bulk-jobs', { IDs: ids, Action: 'remove' }));
        if (ok) { for (const id of ids) selectedDownloads.delete(id); downloadSelectionState(); }
      }
    });
    return items;
  }
  function selectJob(id) {
    if (!selectedDownloads.has(id)) {
      selectedDownloads.clear();
      selectedDownloads.add(id);
      downloadSelectionState();
      renderDownloadTable(state.state.Jobs || [], el('jobs'));
    }
    return selectedDownloads.size > 1 ? [...selectedDownloads] : [id];
  }
  function downloadsMenuFor(id, x, y, anchor) {
    const ids = selectJob(id);
    openMenu(jobItems(ids), x, y, anchor);
  }
  window.SailJobMenu = downloadsMenuFor;

  // ---- queues
  function queueItems(q) {
    const items = [];
    items.push({ label: st('Start queue'), run: () => action('managed-queue', { Action: 'start', ID: q.ID }) });
    items.push({ label: st('Hold after active files'), run: () => action('managed-queue', { Action: 'hold', ID: q.ID }) });
    items.push({ label: st('Stop active files'), run: () => { if (confirm(st('Pause active files in this queue and hold it? Partial data will be kept.'))) return action('managed-queue', { Action: 'stop', ID: q.ID }); } });
    if (q.ID !== 'main') {
      items.push('-');
      const empty = !(state.state.Jobs || []).some(j => (j.QueueID || 'main') === q.ID);
      items.push({ label: st('Delete empty queue'), danger: true, disabled: !empty, run: () => { if (confirm(st('Delete this empty queue? Files are never deleted.'))) return action('managed-queue', { Action: 'delete', ID: q.ID }); } });
    }
    return items;
  }

  // ---- playlist
  function playlistItems(row) {
    const entry = typeof playlistState !== 'undefined' && playlistState && playlistState.entries[Number(row.dataset.plIndex)];
    const cb = row.querySelector('input[type=checkbox]');
    const items = [];
    if (cb && !cb.disabled) items.push({ label: cb.checked ? st('Deselect this video') : st('Select this video'), run: () => cb.click() });
    items.push({ label: st('Select all'), run: () => el('playlistAll').click() });
    items.push({ label: st('Select none'), run: () => el('playlistNone').click() });
    if (entry) {
      items.push('-');
      items.push({ label: st('Copy title'), run: () => writeClipboard(entry.title) });
      if (entry.url) items.push({ label: st('Copy link'), run: () => writeClipboard(entry.url) });
    }
    return items;
  }

  // ---- dispatcher
  document.addEventListener('contextmenu', e => {
    const t = e.target;
    if (!(t instanceof Element)) return;
    e.preventDefault();
    const x = e.clientX, y = e.clientY;
    const editable = editableOf(t);
    if (editable) { editMenu(editable, x, y); return; }
    if (t.closest('#sailMenu,#sailSubMenu')) return;
    // The Torrents tab has its own menu; it must be the only one that shows.
    if (t.closest('#trMenu')) return;
    const jobRow = t.closest('#jobs tr[data-job-id]');
    if (jobRow && !t.closest('article.job')) { downloadsMenuFor(jobRow.dataset.jobId, x, y); return; }
    const queueJob = t.closest('[data-queue-job]');
    if (queueJob) { openMenu(jobItems([queueJob.dataset.queueJob]), x, y); return; }
    const queueTab = t.closest('[data-queue-id]');
    if (queueTab) { const q = (state.state.Queues || []).find(z => z.ID === queueTab.dataset.queueId); if (q) { openMenu(queueItems(q), x, y); return; } }
    const plRow = t.closest('.pl-row');
    if (plRow && !t.closest('select')) { openMenu(playlistItems(plRow), x, y); return; }
    const items = textMenu(t, x, y);
    if (t.closest('#jobs') && !t.closest('article.job')) {
      const visible = [...document.querySelectorAll('#jobs tr[data-job-id]')].map(r => r.dataset.jobId);
      if (items.length) items.push('-');
      items.push({ label: st('Select all'), run: () => { for (const id of visible) selectedDownloads.add(id); downloadSelectionState(); renderDownloadTable(state.state.Jobs || [], el('jobs')); } });
      if (selectedDownloads.size) items.push({ label: st('Clear selection'), run: () => { selectedDownloads.clear(); downloadSelectionState(); renderDownloadTable(state.state.Jobs || [], el('jobs')); } });
    }
    if (t.closest('#downloads .download-table th')) {
      if (items.length) items.push('-');
      items.push({ label: st('Download list appearance'), run: () => tab('appearance') });
    }
    if (t.closest('#tools')) {
      if (items.length) items.push('-');
      items.push({ label: st('Check tools again'), run: () => el('toolsRecheck').click() });
    }
    if (t.closest('#categoryEditor article.panel')) {
      const card = t.closest('#categoryEditor article.panel');
      const rm = [...card.querySelectorAll('button')].find(b => b.textContent === st('Remove'));
      if (rm) { if (items.length) items.push('-'); items.push({ label: st('Remove'), danger: true, run: () => rm.click() }); }
    }
    if (items.length) openMenu(items, x, y);
  });
})();
