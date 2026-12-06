// Native feel: the window behaves like an installed program, not a web page. Added behaviour only.
(function () {
  if (window.__sailNativeFeel) return;
  window.__sailNativeFeel = true;
  const editable = n => {
    if (!n || !n.closest) return false;
    const t = n.closest('input,textarea,select,[contenteditable="true"]');
    if (!t) return false;
    if (t.tagName === 'INPUT') return !['checkbox', 'radio', 'button', 'submit', 'range', 'color', 'file'].includes(t.type);
    return true;
  };
  // Text is selectable in fields, dialogs, detail cards, errors, code and logs; elsewhere it is not.
  const css = document.createElement('style');
  css.textContent = 'html,body{-webkit-user-select:none;user-select:none}' +
    'input,textarea,select,[contenteditable="true"],dialog,.aux,.error,.code,pre,code,.selectable{-webkit-user-select:text;user-select:text}' +
    'img,a{-webkit-user-drag:none;user-drag:none}';
  document.head.appendChild(css);
  // Reload, print, view-source, zoom and find-in-browser keys do nothing.
  document.addEventListener('keydown', e => {
    const k = (e.key || '').toLowerCase();
    const ctrl = e.ctrlKey || e.metaKey;
    const blocked = k === 'f5' || (ctrl && ['r', 'p', 'u', 's', 'g'].includes(k)) || (ctrl && ['+', '=', '-', '_', '0'].includes(k)) ||
      (ctrl && e.shiftKey && ['i', 'j', 'c', 'r'].includes(k)) || k === 'f12' || (e.altKey && (k === 'arrowleft' || k === 'arrowright')) || k === 'browserback' || k === 'browserforward';
    if (blocked) { e.preventDefault(); e.stopPropagation(); }
  }, true);
  // Ctrl + mouse wheel and pinch do not zoom the page.
  window.addEventListener('wheel', e => { if (e.ctrlKey) e.preventDefault(); }, { passive: false, capture: true });
  // The browser's own right-click menu never shows, except in text fields where Sail has no menu of its own.
  document.addEventListener('contextmenu', e => { if (!e.defaultPrevented && !editable(e.target)) e.preventDefault(); });
  // Dropping a file or a link anywhere must never open it in the window. Sail's own drop areas run first.
  const noNavigate = e => { if (!e.defaultPrevented) e.preventDefault(); };
  document.addEventListener('dragover', noNavigate);
  document.addEventListener('drop', noNavigate);
  document.addEventListener('dragstart', e => { const t = e.target; if (t && t.tagName && ['IMG', 'A'].includes(t.tagName)) e.preventDefault(); });
  // Switching tab opens the new tab at the top.
  const scrollTop = () => {
    try { window.scrollTo(0, 0); } catch (e) {}
    for (const n of [document.scrollingElement, document.documentElement, document.body, document.querySelector('main'), document.querySelector('.view.active')]) if (n) n.scrollTop = 0;
  };
  if (typeof window.tab === 'function' && !window.tab.__sailTop) {
    const original = window.tab;
    const wrapped = function (id) {
      const before = typeof currentTabId !== 'undefined' ? currentTabId : undefined;
      const result = original.apply(this, arguments);
      if (before === undefined || before !== id) { scrollTop(); requestAnimationFrame(scrollTop); }
      return result;
    };
    wrapped.__sailTop = true;
    window.tab = wrapped;
    try { tab = wrapped; } catch (e) {}
  }
  // Progress on the taskbar button (Windows only: the main window offers sailTaskbar).
  let lastKey = '';
  const progressOf = jobs => {
    let done = 0, total = 0, active = 0, unknown = false;
    for (const j of jobs || []) {
      if (j.Status !== 'downloading') continue;
      active++;
      if (j.Total > 0) { total += j.Total; done += Math.min(j.Done || 0, j.Total); } else unknown = true;
    }
    if (!active) return { state: 'none', percent: 0 };
    if (unknown || total <= 0) return { state: 'indeterminate', percent: 0 };
    return { state: 'normal', percent: Math.max(0, Math.min(100, Math.round(done * 100 / total))) };
  };
  window.sailTaskbarProgress = progressOf;
  setInterval(() => {
    if (typeof window.sailTaskbar !== 'function') return;
    let jobs;
    try { jobs = (typeof state !== 'undefined' && state && state.state && state.state.Jobs) || []; } catch (e) { return; }
    const p = progressOf(jobs), key = p.state + ':' + p.percent;
    if (key === lastKey) return;
    lastKey = key;
    try { window.sailTaskbar(p.state, p.percent); } catch (e) {}
  }, 1000);
})();
