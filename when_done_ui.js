'use strict';
(function(){
const mk=(tag,cls,text)=>{const n=document.createElement(tag);if(cls)n.className=cls;if(text!==undefined&&text!==''){n.dataset.i18n=text;n.textContent=text}return n};
const panel=mk('div','panel');panel.id='whenDonePanel';
const label=mk('label','','When all downloads finish');const sel=document.createElement('select');sel.id='whenDone';
for(const [v,t] of [['nothing','Do nothing'],['exit','Close Sail']]){const o=document.createElement('option');o.value=v;o.dataset.i18n=t;o.textContent=t;sel.append(o)}
const na=mk('p','','Closing when downloads finish is not available in this build.');na.hidden=true;const note=mk('p','meta','Sail does not shut down, sleep or sign out the computer. Closing waits 30 seconds and can be canceled. It does not close while downloads, retries, schedules, reviews or recurring queues are pending.');
panel.append(label,sel,na,note);document.getElementById('settings').append(panel);
const bar=mk('div','notice');bar.id='whenDoneBar';bar.hidden=true;bar.style.whiteSpace='normal';
const msg=mk('p','');const lab=mk('span','','Sail will close because all downloads finished. Seconds left:');const num=document.createElement('bdi');num.style.marginInlineStart='6px';msg.append(lab,document.createTextNode('\u00a0'),num);const cancel=mk('button','','Cancel closing');bar.append(msg,cancel);
const dz=document.getElementById('linkDropZone');(dz&&dz.parentNode?dz.parentNode:document.body).insertBefore(bar,dz||null);
let busy=false;
const sync=()=>{if(typeof state==='undefined'||!state||!state.state)return;const av=!!state.whenDoneAvailable;if(!busy)sel.value=av?(state.state.WhenDone||'nothing'):'nothing';na.hidden=av;note.hidden=!av;for(const o of sel.options)if(o.value==='exit')o.disabled=!av;const n=state.whenDoneSecs||0;bar.hidden=!n;if(n)num.textContent=String(n);if(SailLocale.ready)SailLocale.translateStatic()};
sel.onchange=async()=>{if(busy)return;busy=true;sel.disabled=true;try{await api('when-done',{WhenDone:sel.value,ExpectedSettingsToken:editToken('when-done')});await refresh();resetEditToken('when-done')}catch(e){toast(SailLocale.errorText(e.message),true)}finally{busy=false;sel.disabled=false;sync()}};
cancel.onclick=async()=>{try{await api('when-done-cancel',{});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}};
window.refreshWhenDone=sync;sync();
})();
