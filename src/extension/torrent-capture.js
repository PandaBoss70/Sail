// Magnet links and .torrent links open in Sail, only when Sail says so and the user did not hold a skip key.
// If Sail does not take the link (Sail is closed or refuses it), the browser handles it as usual.
(()=>{let cfg={};const keys=['capture','connection','preventKeys','torrentCapture'];
chrome.storage.local.get(keys).then(s=>cfg=s);
chrome.storage.onChanged.addListener((c,area)=>{if(area==='local')for(const k of keys)if(c[k])cfg[k]=c[k].newValue});
document.addEventListener('click',e=>{
 if(!e.isTrusted||e.defaultPrevented||e.button!==0||!cfg.capture||!cfg.connection||cfg.torrentCapture===false)return;
 if(SailFileTypes.keyHeld(cfg,e))return;
 const a=e.target.closest&&e.target.closest('a[href]');if(!a)return;
 const href=a.getAttribute('href')||'';
 if(/^magnet:\?/i.test(href)&&href.length<=8192){e.preventDefault();e.stopPropagation();chrome.runtime.sendMessage({type:'sail-torrent',magnet:href},r=>{if(chrome.runtime.lastError||!r||!r.ok)location.href=href});return}
 let u;try{u=new URL(a.href,location.href)}catch{return}
 if(['http:','https:'].includes(u.protocol)&&!u.username&&!u.password&&/\.torrent$/i.test(u.pathname)){e.preventDefault();e.stopPropagation();chrome.runtime.sendMessage({type:'sail-torrent',url:u.href},r=>{if(chrome.runtime.lastError||!r||!r.ok)location.href=u.href})}
},true);
})();
