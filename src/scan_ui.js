'use strict';
(function(){
let busy=false;
const on=el('scanEnabled'),prog=el('scanProgram'),args=el('scanArguments');
function load(){if(on.dataset.loaded)return;on.checked=!!state.state.ScanEnabled;prog.value=state.state.ScanProgram||'';args.value=state.state.ScanArguments||'';on.dataset.loaded='1'}
const pk=el('keepAwake'),pw=el('wakeSchedule');async function savePower(){pk.disabled=pw.disabled=true;try{await api('power-settings',{KeepAwake:pk.checked,WakeForSchedule:pw.checked});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{pk.disabled=pw.disabled=false;pk.checked=!!state.state.KeepAwake;pw.checked=!!state.state.WakeForSchedule}}pk.onchange=pw.onchange=savePower;
const cv=el('convertEnabled');cv.onchange=async()=>{cv.disabled=true;try{await api('convert-settings',{ConvertEnabled:cv.checked});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{cv.disabled=false;cv.checked=!!state.state.ConvertEnabled}};

const hfOn=el('hfEnabled'),hfBox=el('hfBox'),hfRepo=el('hfRepo'),hfFiles=el('hfFiles'),hfAdd=el('hfAdd'),hfList=el('hfList');let hfData=[];
const fmtSize=n=>n>=1073741824?(n/1073741824).toFixed(2)+' GB':n>=1048576?(n/1048576).toFixed(1)+' MB':n>=1024?Math.round(n/1024)+' KB':n+' B';
function hfRender(files){hfData=files;hfFiles.textContent='';for(const [i,f] of files.entries()){const l=document.createElement('label');l.className='check-setting';const c=document.createElement('input');c.type='checkbox';c.dataset.i=i;c.onchange=()=>{hfAdd.disabled=!hfFiles.querySelector('input:checked')};const s=document.createElement('span');s.textContent=f.path+' ('+fmtSize(f.size)+')'+(f.sha256?'':'');l.append(c,s);hfFiles.append(l)}hfAdd.disabled=true}
hfOn.onchange=async()=>{hfOn.disabled=true;try{await api('hf-settings',{HFEnabled:hfOn.checked});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{hfOn.disabled=false;hfOn.checked=!!state.state.HFEnabled;hfBox.hidden=!hfOn.checked}};
hfList.onclick=async()=>{hfList.disabled=true;try{const r=await api('hf-list',{HFRepo:hfRepo.value});hfRender(r.files||[])}catch(e){toast(SailLocale.errorText(e.message),true)}finally{hfList.disabled=false}};
hfAdd.onclick=async()=>{hfAdd.disabled=true;let n=0;try{const picked=[...hfFiles.querySelectorAll('input:checked')].map(c=>hfData[+c.dataset.i]);const base=p=>p.split('/').pop();for(const f of picked){const dup=picked.filter(x=>base(x.path)===base(f.path)).length>1;await api('add',{URL:f.url,Name:dup?f.path.replace(/\//g,'_'):base(f.path),ExpectedHash:f.sha256||''});n++}toast(st('Added {v0} files.',{v0:n}));await refresh()}catch(e){toast(SailLocale.errorText(e.message),true);await refresh()}finally{hfAdd.disabled=false}};
const dg=el('digestAuth');const sb=el('sponsorBlock');window.refreshScanSettings=()=>{load();const pp=el('powerPanel');if(pp)pp.hidden=!state.powerAvailable;if(!hfOn.disabled){hfOn.checked=!!state.state.HFEnabled;hfBox.hidden=!hfOn.checked}if(!cv.disabled)cv.checked=!!state.state.ConvertEnabled;if(!pk.disabled){pk.checked=!!state.state.KeepAwake;pw.checked=!!state.state.WakeForSchedule}if(!sb.dataset.busy)sb.checked=!!state.state.SponsorBlock;if(!dg.dataset.busy)dg.checked=!!state.state.DigestAuth};
sb.onchange=async()=>{sb.dataset.busy='1';sb.disabled=true;try{await api('sponsorblock',{SponsorBlock:sb.checked});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{sb.disabled=false;delete sb.dataset.busy;sb.checked=!!state.state.SponsorBlock}};
dg.onchange=async()=>{dg.dataset.busy='1';dg.disabled=true;try{await api('digest-auth',{DigestAuth:dg.checked});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{dg.disabled=false;delete dg.dataset.busy;dg.checked=!!state.state.DigestAuth}};
el('scanSave').onclick=async()=>{if(busy)return;busy=true;const b=el('scanSave');b.disabled=true;
 try{await api('scan-settings',{ScanEnabled:on.checked,ScanProgram:prog.value,ScanArguments:args.value});delete on.dataset.loaded;await refresh();load()}
 catch(e){toast(SailLocale.errorText(e.message),true)}finally{b.disabled=false;busy=false}};
})();
