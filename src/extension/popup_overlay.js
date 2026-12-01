(function(){
const box=document.getElementById('overlayShow'),wrap=document.getElementById('overlayHidden'),list=document.getElementById('overlayHiddenList');if(!box)return;
function render(v){
 const hosts=Array.isArray(v&&v.sailOverlayHiddenHosts)?v.sailOverlayHiddenHosts:[];
 box.checked=!(v&&v.sailOverlayOff)&&!hosts.length;
 if(!wrap||!list)return;
 list.replaceChildren();wrap.hidden=!hosts.length;
 hosts.forEach(function(host){
  const row=document.createElement('div');row.style.cssText='display:flex;align-items:center;justify-content:space-between;gap:8px';
  const name=document.createElement('span');name.textContent=host;name.dir='ltr';name.style.overflowWrap='anywhere';
  const b=document.createElement('button');b.type='button';
  const t=document.createElement('span');t.dataset.i18n='Show again';t.textContent=(typeof st==='function')?String(st('Show again')):'Show again';b.append(t);
  b.addEventListener('click',function(){chrome.storage.local.get(['sailOverlayHiddenHosts'],function(s){const cur=Array.isArray(s.sailOverlayHiddenHosts)?s.sailOverlayHiddenHosts:[];chrome.storage.local.set({sailOverlayHiddenHosts:cur.filter(function(x){return x!==host})})})});
  row.append(name,b);list.append(row);
 });
 if(window.SailLocale&&SailLocale.translateStatic)try{SailLocale.translateStatic()}catch(e){}
}
function load(){chrome.storage.local.get(['sailOverlayOff','sailOverlayHiddenHosts'],render)}
load();
chrome.storage.onChanged.addListener(function(c,a){if(a==='local'&&(c.sailOverlayOff||c.sailOverlayHiddenHosts))load()});
box.addEventListener('change',function(){chrome.storage.local.set(box.checked?{sailOverlayOff:false,sailOverlayHiddenHosts:[]}:{sailOverlayOff:true})});
})();
