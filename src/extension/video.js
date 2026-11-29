(function () {
  var seen = new WeakMap();
  function scan() {
    document.querySelectorAll('video').forEach(function (v) {
      var src = v.currentSrc || v.src;
      var button = seen.get(v);
      if (!/^https?:/.test(location.href)) {
        if (button) button.style.display = 'none';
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
          cursor: 'pointer'
        });
        button.addEventListener('click', function (e) {
          e.preventDefault();
          e.stopPropagation();
          button.textContent = st('Preparing');
          chrome.runtime.sendMessage({
            type: 'video-page',
            url: location.href
          }, function (r) {
            button.textContent = r && r.ok ? st("Choose quality in Sail") : r && r.error ? st("Open Sail extension") : st("Connection failed");
            button.title = r && r.error || '';
            setTimeout(function () {
              button.textContent = st("↓ Sail");
            }, 4000);
          });
        });
        document.documentElement.appendChild(button);
        seen.set(v, button);
      }
      var r = v.getBoundingClientRect();
      button.style.display = r.width > 100 && r.height > 60 ? 'block' : 'none';
      button.style.top = r.top + window.scrollY + 10 + 'px';
      button.style.left = r.left + window.scrollX + 10 + 'px';
    });
  }
  scan();
  setInterval(scan, 1800);
  window.addEventListener('resize', scan);
  document.addEventListener('fullscreenchange', scan);
})();
