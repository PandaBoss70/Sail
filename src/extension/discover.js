// Finds Sail again when its port changed. Sail takes its port from a small block (47720 to 47739). The extension keeps the
// private link (address, port and secret token). If the link stops answering, ask each port of the block who is there. A
// Sail instance answers with a fingerprint of its token, never the token. Only the port whose fingerprint matches the saved
// token gets a request that carries the token. The saved link is then rewritten with that port.
const SAIL_PORT_FIRST = 47720, SAIL_PORT_LAST = 47739;
async function sailFingerprint(token) {
  const bytes = new TextEncoder().encode('sail-link-v1:' + token);
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
  return Array.from(digest.slice(0, 16), b => b.toString(16).padStart(2, '0')).join('');
}
let sailRediscoverRun = null;
// Returns the new connection link (a string) when Sail was found, or '' when it was not. It never throws.
function sailRediscover() {
  if (sailRediscoverRun) return sailRediscoverRun;
  sailRediscoverRun = (async () => {
    try {
      const s = await chrome.storage.local.get('connection');
      if (!s.connection) return '';
      let saved;
      try { saved = new URL(s.connection); } catch { return ''; }
      const m = /^\/([a-f0-9]{48})\/$/.exec(saved.pathname);
      if (saved.protocol !== 'http:' || saved.hostname !== '127.0.0.1' || !m) return '';
      const token = m[1], want = await sailFingerprint(token);
      const ports = [];
      for (let p = SAIL_PORT_FIRST; p <= SAIL_PORT_LAST; p++) ports.push(p);
      const hits = await Promise.all(ports.map(async p => {
        try {
          const r = await fetch('http://127.0.0.1:' + p + '/sail-hello', { headers: { 'X-Sail': '1' }, signal: AbortSignal.timeout(1500) });
          if (!r.ok) return 0;
          const j = await r.json();
          return j && j.app === 'sail' && j.fp === want ? p : 0;
        } catch { return 0; }
      }));
      const port = hits.find(Boolean);
      if (!port) return '';
      const link = 'http://127.0.0.1:' + port + '/' + token + '/';
      const check = await fetch(link + 'state', { headers: { 'X-Sail': '1' }, signal: AbortSignal.timeout(4000) });
      if (!check.ok) return '';
      await chrome.storage.local.set({ connection: link });
      if (typeof SailLocale !== 'undefined') SailLocale.log('connection', 'found Sail again on port ' + port);
      return link;
    } catch { return ''; } finally { setTimeout(() => { sailRediscoverRun = null; }, 0); }
  })();
  return sailRediscoverRun;
}
