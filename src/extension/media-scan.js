// Read existing DOM/timing data only when the user starts or rescans this tab.
// No fetch/reload, page-script injection, cookies, body or header access.
chrome.runtime.onMessage.addListener(msg=>{if(msg.type!=='sail-scan-existing-media')return;const found=[],seen=new Set();function add(raw,kind){if(!raw||typeof raw!=='string')return;try{const u=new URL(raw,location.href);if(!['http:','https:'].includes(u.protocol)||u.username||u.password||seen.has(u.href)||found.length>=30)return;seen.add(u.href);found.push({url:u.href,kind})}catch{}}
for(const media of document.querySelectorAll('video,audio')){add(media.currentSrc||media.src,'Existing media source');for(const src of media.querySelectorAll('source[src]'))add(src.src,'Existing media source')}
for(const entry of performance.getEntriesByType('resource').slice(-300).reverse()){try{if(/\.(m3u8|mpd|mp4|webm|mkv|mov|mp3|m4a|aac|ogg|opus)$/i.test(new URL(entry.name).pathname))add(entry.name,'Recent media request')}catch{}}
chrome.runtime.sendMessage({type:'media-discovered',scanID:msg.scanID,items:found},()=>{void chrome.runtime.lastError});});

// Discover sources on first playback without asking the user to press Capture.
// These events observe playback only, never start it or transmit media bytes.
function notifyPlaying(){chrome.runtime.sendMessage({type:'sail-media-playing'},()=>{void chrome.runtime.lastError})}
document.addEventListener('loadstart',e=>{if(e.target instanceof HTMLMediaElement)notifyPlaying()},true);
document.addEventListener('playing',e=>{if(e.target instanceof HTMLMediaElement)notifyPlaying()},true);
for(const m of document.querySelectorAll('video,audio'))if(!m.paused||m.currentSrc)notifyPlaying();
