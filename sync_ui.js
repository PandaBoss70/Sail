'use strict';
const syncPanelsOpen=new Map();
function renderSyncControls(div,j){
 if(j.IsVideo||j.Dynamic||j.PortablePublicOnly)return;
 const panel=text('details','properties-panel','');panel.open=!!syncPanelsOpen.get(j.ID);panel.addEventListener('toggle',()=>{if(panel.isConnected)syncPanelsOpen.set(j.ID,panel.open)});panel.append(text('summary','',st('Synchronization checks')));
 panel.append(text('p','meta',st('Checks only. Never replaces files. Capture uses one connection and an extra HEAD outside the byte quota. Admission reads the whole file three times; each later check reads it twice.')));
 panel.append(text('p','meta',st('No redirects, query URLs, resume, parallel, video or unknown sizes for capture. Missing HEAD metadata requires review. Saved evidence is not a fresh disk check. No automatic checks.')));
 panel.append(text('p','meta',st('The downloaded file is complete before admission. Capture can still be checking and delaying temporary cleanup or removal. Stop capture keeps the file.')));
 const capture={ready:'Evidence saved, not freshly checked',checking:'Checking capture',review:'Capture needs review','not-captured':'Not captured'};
 panel.append(text('p','meta',st(capture[j.SyncCaptureStatus]||'Not captured')));
 const checks={unchanged:'Server reports unchanged',candidate:'Server reports a validator change, candidate only',checking:'Checking source',review:'Check needs review',canceled:'Check canceled'};
 if(checks[j.SyncCheckStatus])panel.append(text('p','panel meta',st(checks[j.SyncCheckStatus])));
 const run=async(action,enabled)=>{try{const review=await api('sync',{Action:'review',ID:j.ID});if(!confirm(st('Run this synchronization action with the stated limits?')))return;await api('sync',{Action:action,ID:j.ID,Enabled:enabled,Token:review.Token});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}};
 const row=text('div','actions','');
 if(!j.Running&&['paused','queued','pending'].includes(j.Status)&&!j.Done&&!j.SyncCaptureRequested)button(row,st('Capture next transfer'),()=>run('capture',true));
 if(j.SyncCaptureRequested&&!j.Running)button(row,st('Forget capture'),()=>run('capture',false));
 if(j.SyncCaptureStatus==='ready'&&!j.Running&&j.Status==='complete'&&j.SyncCheckStatus!=='checking')button(row,st('Check once'),()=>run('check',false));
 if(j.SyncCheckStatus==='checking')button(row,st('Cancel check'),()=>run('cancel-check',false));
 if(j.SyncCaptureStatus==='checking')button(row,st('Stop capture'),()=>action('job',{ID:j.ID,Action:'pause'}));
 if(j.SyncCaptureStatus==='ready'&&!j.Running&&j.Status==='complete'&&j.SyncCheckStatus==='candidate')button(row,st('Review separate candidate'),async()=>{try{const member=await api('sync',{Action:'review',ID:j.ID});const review=await api('sync',{Action:'candidate-prepare',ID:j.ID,Token:member.Token});if(!confirm(st('Stage a separate candidate of {v0} bytes? The original stays unchanged. Retained data uses disk space until explicitly discarded. HEAD metadata is outside the byte quota. No install or automatic replacement. One review slot replaces any earlier candidate review, including another download.',{v0:review.Size})))return;await api('sync',{Action:'candidate-run',Token:review.Token});toast(st('Separate candidate bytes retained for fresh review. Nothing was installed.'));await refresh()}catch(e){toast(SailLocale.errorText(e.message),true);await refresh()}});
 panel.append(row);div.append(panel);
}

function initSyncRetained(){
 const host=document.getElementById('tools');if(!host)return;
 const old=document.getElementById('syncRetainedPanel');if(old)old.remove();
 const panel=text('section','panel','');panel.id='syncRetainedPanel';panel.append(text('h2','',st('Retained synchronization candidates')));
 panel.append(text('p','meta',st('Separate private staging only, not installed files or full synchronization. Stages contain source paths and captured network settings. Failed and interrupted stages stay on disk. No automatic retry, recovery or deletion. Up to 100 retained stages; a 4096-entry folder scan limit also applies.')));
 panel.append(text('p','meta',st('Preparation reads the original file twice and sends HEAD. Staging reads it several more times, downloads through the byte quota and sends HEAD before and after. Free-space checks are estimates, not reservations. Native crash durability and replacement are not verified.')));
 const list=text('div','',''),message=text('p','meta','');message.setAttribute('role','status');
 const row=text('div','actions','');button(row,st('Refresh retained stages'),async()=>{try{const r=await api('sync',{Action:'candidate-inventory'});list.replaceChildren();if(!r.Stages.length)message.textContent=st('No retained stages.');else message.textContent='';for(const item of r.Stages){const box=text('div','panel','');box.append(text('p','code',item.ID),text('p','meta',st(item.Status==='retained-bytes-needs-fresh-review'?'Retained bytes need fresh verification':item.Status==='retained-failed'?'Failed retained stage':item.Status==='retained-incomplete'?'Interrupted or incomplete stage':'Unknown retained stage')));const actions=text('div','actions','');button(actions,st('Review discard'),async()=>{try{const review=await api('sync',{Action:'candidate-discard-review',ID:item.ID});const confirmation=prompt(st('Discard {v0} files using {v1} bytes? Type the exact stage ID shown. This cannot be undone.',{v0:review.Files,v1:review.Bytes})+'\n'+item.ID);if(confirmation!==item.ID)return;await api('sync',{Action:'candidate-discard',ID:item.ID,Token:review.Token,Confirmation:confirmation});box.remove();message.textContent=st('Selected retained stage discarded. Original downloads are unchanged.')}catch(e){message.textContent=SailLocale.errorText(e.message)}});box.append(actions);list.append(box)}}catch(e){message.textContent=SailLocale.errorText(e.message)}});panel.append(row,message,list);host.append(panel)
}
document.addEventListener('DOMContentLoaded',initSyncRetained);
document.addEventListener('sail-language',initSyncRetained);
