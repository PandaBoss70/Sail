'use strict';
(function(){
const mk=(tag,cls,text)=>{const n=document.createElement(tag);if(cls)n.className=cls;if(text!==undefined&&text!==''){n.dataset.i18n=text;n.textContent=text}return n};
const panel=mk('div','panel');panel.id='clipboardPanel';
const label=mk('label','check-setting');const box=document.createElement('input');box.type='checkbox';box.id='clipboardCapture';
label.append(box,mk('span','','Watch the clipboard for download links'));
const note=mk('p','meta','While on, Sail reads clipboard text on this computer to find web links. Nothing is added or started automatically, nothing is stored, and no network request is made until you choose a link and add it. Off by default.');
const na=mk('p','','Clipboard capture is not available on this system.');na.hidden=true;const bad=mk('p','','Clipboard capture stopped working. Turn it off and on to try again.');bad.hidden=true;
panel.append(label,na,bad,note);document.getElementById('settings').append(panel);
const strip=mk('div','notice');strip.id='clipboardPrompts';strip.hidden=true;strip.style.whiteSpace='normal';
const dz=document.getElementById('linkDropZone');(dz&&dz.parentNode?dz.parentNode:document.body).insertBefore(strip,dz||null);
let busy=false;
const sync=()=>{if(typeof state==='undefined'||!state||!state.state)return;const av=!!state.clipboardAvailable;box.checked=!!state.state.ClipboardCapture&&av;box.disabled=!av;na.hidden=av;bad.hidden=!(av&&state.clipboardFailed&&state.state.ClipboardCapture);if(SailLocale.ready)SailLocale.translateStatic()};
box.onchange=async()=>{if(busy)return;busy=true;box.disabled=true;try{await api('clipboard-capture',{ClipboardCapture:box.checked,ExpectedSettingsToken:editToken('clipboard-capture')});await refresh();resetEditToken('clipboard-capture')}catch(e){toast(SailLocale.errorText(e.message),true)}finally{busy=false;sync();poll()}};
let items=[];
const render=()=>{strip.replaceChildren();strip.hidden=!items.length;for(const c of items){const row=mk('div','');row.style.margin='4px 0';row.append(mk('p','','Link found in the clipboard'));const u=document.createElement('bdi');u.dir='ltr';u.textContent=c.URL;u.style.display='block';u.style.overflowWrap='anywhere';row.append(u);const a=mk('div','actions');const use=mk('button','','Use this link'),no=mk('button','','Dismiss');
 use.onclick=async()=>{try{const r=await api('clipboard-use',{ClipboardID:c.ID,ClipboardURL:c.URL});document.getElementById('url').value=r.URL;document.getElementById('url').focus()}catch(e){toast(SailLocale.errorText(e.message),true)}poll()};
 no.onclick=async()=>{try{await api('clipboard-dismiss',{ClipboardID:c.ID,ClipboardURL:c.URL})}catch(e){}poll()};
 a.append(use,no);row.append(a);strip.append(row)}
 if(SailLocale.ready)SailLocale.translateStatic()};
const poll=async()=>{if(typeof state==='undefined'||!state||!state.state||!state.state.ClipboardCapture||!state.clipboardAvailable){if(items.length){items=[];render()}return}try{const r=await api('clipboard-list',{});items=r.Items||[];render()}catch(e){}};
setInterval(poll,2000);
window.refreshClipboard=()=>{if(!busy)sync();poll()};
sync();
})();
