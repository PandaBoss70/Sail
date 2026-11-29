'use strict';
(function(){const panel=document.createElement('div');panel.className='panel';panel.id='completionSoundPanel';
const label=document.createElement('label');label.className='check-setting';const box=document.createElement('input');box.type='checkbox';box.id='completionSound';
const span=document.createElement('span');span.dataset.i18n='Play a sound when a download completes';span.textContent=span.dataset.i18n;
label.append(box,span);const note=document.createElement('p');note.className='meta';note.dataset.i18n='Uses the standard Windows system sound unless you choose a .wav file below. Off by default. Nothing is installed or downloaded for it.';note.textContent=note.dataset.i18n;
const evs=[['SoundOnFailure','Play a sound when a download fails'],['SoundQueueStart','Play a sound when a queue starts'],['SoundQueueEnd','Play a sound when a queue stops or has no downloads left']];
const evBoxes={};panel.append(label,note);
for(const [k,t] of evs){const l=document.createElement('label');l.className='check-setting';const b=document.createElement('input');b.type='checkbox';b.id='sound'+k;const s=document.createElement('span');s.dataset.i18n=t;s.textContent=t;l.append(b,s);panel.append(l);evBoxes[k]=b;
 b.onchange=async()=>{if(busy)return;busy=true;for(const x of Object.values(evBoxes))x.disabled=true;try{const q={};for(const [kk] of evs)q[kk]=evBoxes[kk].checked;await api('event-sounds',q);await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{for(const [kk] of evs){evBoxes[kk].checked=!!state.state[kk];evBoxes[kk].disabled=false}busy=false}}}
const fi=document.createElement('input');fi.type='text';fi.id='soundFile';fi.dir='ltr';fi.maxLength=1024;fi.placeholder='C:\\Sounds\\done.wav';
const fl=document.createElement('label');const fls=document.createElement('span');fls.dataset.i18n='Sound file path (.wav), empty for the standard sound';fls.textContent=fls.dataset.i18n;fl.append(fls);
const evSel=document.createElement('select');evSel.id='soundEvent';const evOpts=[['done','Play a sound when a download completes'],['failure','Play a sound when a download fails'],['queuestart','Play a sound when a queue starts'],['queueend','Play a sound when a queue stops or has no downloads left']];
for(const [v,t] of evOpts){const o=document.createElement('option');o.value=v;o.dataset.i18n=t;o.textContent=t;evSel.append(o)}
const el0=document.createElement('label');const el0s=document.createElement('span');el0s.dataset.i18n='Sound event';el0s.textContent=el0s.dataset.i18n;el0.append(el0s,evSel);
const evFile=()=>evSel.value==='done'?(state.state.SoundFile||''):((state.state.EventSounds||{})[evSel.value]||{}).File||'';
let dirty=false;fi.addEventListener('input',()=>{dirty=true});
evSel.onchange=()=>{dirty=false;fi.value=evFile()};
const fs=document.createElement('button');fs.type='button';fs.dataset.i18n='Save sound file';fs.textContent=fs.dataset.i18n;
const fp=document.createElement('button');fp.type='button';fp.dataset.i18n='Play preview';fp.textContent=fp.dataset.i18n;
fs.onclick=async()=>{try{await api('sound-file',{Event:evSel.value,SoundFile:fi.value.trim()});dirty=false;await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}};
fp.onclick=async()=>{try{await api('sound-preview',{Event:evSel.value})}catch(e){toast(SailLocale.errorText(e.message),true)}};
fs.style.marginInlineEnd='8px';fs.style.marginTop='0';fp.style.marginTop='0';const fn=document.createElement('p');fn.className='meta';fn.dataset.i18n='A private copy of the chosen .wav file (PCM, up to 5 MB and 30 seconds) is made when you save, and only the copy is played, so later changes to the original do not affect it. It is used for the event chosen above. If the copy is missing, the standard sound plays. Saving a file does not turn that event\'s sound on; use its checkbox above.';fn.textContent=fn.dataset.i18n;panel.append(el0,fl,fi,fs,fp,fn);
const evNote=document.createElement('p');evNote.className='meta';evNote.dataset.i18n='Unless you choose a .wav file for it, the failure, queue start and queue stop events each play a different standard Windows system sound. A failure sound plays only when no automatic retry is waiting. Not yet checked on Windows.';evNote.textContent=evNote.dataset.i18n;panel.append(evNote);document.getElementById('settings').append(panel);
let busy=false;box.onchange=async()=>{if(busy)return;busy=true;box.disabled=true;try{await api('completion-sound',{CompletionSound:box.checked});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{box.checked=!!state.state.CompletionSound;box.disabled=false;busy=false}};
window.refreshCompletionSound=()=>{if(!busy){if(!dirty&&document.activeElement!==fi&&document.activeElement!==evSel)fi.value=evFile();box.checked=!!state.state.CompletionSound;for(const [k] of evs)evBoxes[k].checked=!!state.state[k]}};
if(SailLocale.ready)SailLocale.translateStatic();
})();
