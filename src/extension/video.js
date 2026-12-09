(function () {
  var seen = new WeakMap();
  var closers = new WeakMap();
  var dismissed = new WeakSet();
  var prefs = { off: false, hosts: [] };
  var menu = null;
  function hostHidden() { return prefs.off || prefs.hosts.indexOf(location.hostname) !== -1; }
  function loadPrefs() {
    try {
      chrome.storage.local.get(['sailOverlayOff', 'sailOverlayHiddenHosts'], function (v) {
        prefs.off = !!(v && v.sailOverlayOff);
        prefs.hosts = Array.isArray(v && v.sailOverlayHiddenHosts) ? v.sailOverlayHiddenHosts : [];
        scan();
      });
    } catch (e) {}
  }
  function closeMenu() { if (menu) { menu.remove(); menu = null; } }
  function openMenu(v, anchor) {
    closeMenu();
    menu = document.createElement('div');
    menu.setAttribute('role', 'menu');
    Object.assign(menu.style, { position: 'absolute', zIndex: '2147483647', background: '#10251c', border: '1px solid #80e0b8', borderRadius: '8px', padding: '4px', display: 'flex', flexDirection: 'column', gap: '2px' });
    var items = [
      [st('Hide for this video'), function () { dismissed.add(v); }],
      [st('Hide on this site'), function () {
        var h = prefs.hosts.slice(); if (h.indexOf(location.hostname) === -1) h.push(location.hostname);
        prefs.hosts = h; try { chrome.storage.local.set({ sailOverlayHiddenHosts: h }); } catch (e) {}
      }],
      [st('Hide everywhere'), function () {
        prefs.off = true; try { chrome.storage.local.set({ sailOverlayOff: true }); } catch (e) {}
      }]
    ];
    items.forEach(function (it) {
      var b = document.createElement('button');
      b.textContent = it[0];
      b.setAttribute('role', 'menuitem');
      Object.assign(b.style, { background: 'transparent', color: '#e8fff5', border: '0', font: '13px Arial', padding: '7px 12px', cursor: 'pointer', textAlign: 'start' });
      b.addEventListener('click', function (e) { e.preventDefault(); e.stopPropagation(); it[1](); closeMenu(); scan(); });
      menu.appendChild(b);
    });
    var r = anchor.getBoundingClientRect();
    menu.style.top = r.bottom + window.scrollY + 4 + 'px';
    menu.style.left = r.left + window.scrollX + 'px';
    document.documentElement.appendChild(menu);
  }
  try {
    chrome.storage.onChanged.addListener(function (c, area) {
      if (area === 'local' && (c.sailOverlayOff || c.sailOverlayHiddenHosts)) loadPrefs();
    });
  } catch (e) {}
  document.addEventListener('keydown', function (e) { if (e.key === 'Escape') closeMenu(); });
  document.addEventListener('click', function (e) { if (menu && !menu.contains(e.target)) closeMenu(); }, true);
  function scan() {
    document.querySelectorAll('video').forEach(function (v) {
      var src = v.currentSrc || v.src;
      var button = seen.get(v);
      var closer = closers.get(v);
      if (!/^https?:/.test(location.href)) {
        if (button) button.style.display = 'none';
        if (closer) closer.style.display = 'none';
        return;
      }
      if (hostHidden() || dismissed.has(v)) {
        if (button) button.style.display = 'none';
        if (closer) closer.style.display = 'none';
        return;
      }
      if (!button) {
        button = document.createElement('button');
        button.textContent = st("↓ Sail");
        button.setAttribute('aria-label', st("Open video quality choices in Sail"));
        Object.assign(button.style, {
          position: 'absolute',
          zIndex: '2147483647',
          background: '#80e0b8',
          color: '#10251c',
          border: '1px solid #173d2e',
          borderRadius: '7px',
          font: 'bold 13px Arial',
          padding: '9px 14px',
          cursor: 'pointer',
          boxSizing: 'border-box',
          height: '36px',
          lineHeight: '16px'
        });
        button.addEventListener('click', function (e) {
          e.preventDefault();
          e.stopPropagation();
          button.textContent = st('Preparing');
          // Never leave the button on "Preparing": a request that never answers says so, and a refusal keeps its
          // reason on the button long enough to read.
          var answered = false, back = function (text, ms) {
            button.textContent = text;
            setTimeout(function () { button.textContent = st("↓ Sail"); }, ms);
          };
          setTimeout(function () {
            if (answered) return;
            answered = true;
            button.title = st("Sail did not answer. Check that Sail is running, then try again.");
            back(st("Connection failed"), 8000);
          }, 25000);
          chrome.runtime.sendMessage({
            type: 'video-page',
            url: location.href
          }, function (r) {
            answered = true;
            button.title = r && r.error || '';
            back(r && r.ok ? st("Choose quality in Sail") : r && r.error ? st("Open Sail extension") : st("Connection failed"), 8000);
          });
        });
        document.documentElement.appendChild(button);
        seen.set(v, button);
        closer = document.createElement('button');
        closer.textContent = '\u00d7';
        closer.setAttribute('aria-label', st('Close'));
        closer.title = st('Close');
        Object.assign(closer.style, {
          position: 'absolute', zIndex: '2147483647', background: '#10251c', color: '#e8fff5',
          border: '1px solid #80e0b8', borderRadius: '7px', font: 'bold 15px Arial',
          padding: '0', cursor: 'pointer', lineHeight: '16px', boxSizing: 'border-box', height: '36px', width: '36px'
        });
        closer.addEventListener('click', function (e) {
          e.preventDefault();
          e.stopPropagation();
          openMenu(v, closer);
        });
        document.documentElement.appendChild(closer);
        closers.set(v, closer);
      }
      var r = v.getBoundingClientRect();
      button.style.display = r.width > 100 && r.height > 60 ? 'block' : 'none';
      button.style.top = r.top + window.scrollY + 10 + 'px';
      button.style.left = r.left + window.scrollX + 10 + 'px';
      if (closer) {
        closer.style.display = button.style.display;
        closer.style.top = button.style.top;
        closer.style.left = r.left + window.scrollX + 10 + button.offsetWidth + 8 + 'px';
      }
    });
  }
  loadPrefs();
  scan();
  setInterval(scan, 1800);
  window.addEventListener('resize', scan);
  document.addEventListener('fullscreenchange', scan);
})();
