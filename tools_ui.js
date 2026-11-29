'use strict';
// The DOM exists before app.js loads this separate settings surface.
let toolSaved={},toolReleases={},toolRetained={},toolBusy=false,toolToken=null;
// The stream tool is only offered while stream downloads are available in this build (they are off by default).
function toolGroupList(){return typeof state!=='undefined'&&state&&state.streamAvailable?['yt-dlp','deno','ffmpeg','m3u8dl']:['yt-dlp','deno','ffmpeg']}
function toolsRenderChoices(draft){
 const root=el('toolChoices');root.replaceChildren();
 for(const id of toolGroupList()){
  const label=text('label','',id==='deno'?'Deno':id==='ffmpeg'?'FFmpeg + ffprobe':id==='m3u8dl'?'N_m3u8DL-RE':'yt-dlp');root.append(label);
  const select=document.createElement('select');select.id='toolChoice-'+id;
  select.append(new Option(st('Bundled tools'),''));
  const versions=new Set((toolReleases[id]||[]).map(r=>r.Version));for(const r of toolRetained[id]||[])versions.add(r.Version);if(toolSaved[id])versions.add(toolSaved[id]);
  for(const v of versions)select.append(new Option(v,v));select.value=draft[id]||'';select.disabled=toolBusy;root.append(select);
 }
}
function toolsDraft(){return Object.fromEntries(toolGroupList().map(id=>[id,el('toolChoice-'+id)?.value||'']))}
function toolsControls(){for(const id of ['toolsCheck','toolsDefault','toolsApply','toolsCancel','toolsReset'])el(id).disabled=toolBusy;for(const id of toolGroupList())if(el('toolChoice-'+id))el('toolChoice-'+id).disabled=toolBusy}
async function toolsTransaction(fn){if(toolBusy)return;toolBusy=true;toolsControls();try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{toolBusy=false;toolsControls()}}
async function toolsRefresh(){
 const s=await api('tools',{Action:'status'});toolToken=s.selectionToken;toolSaved=s.selection||{};toolRetained=s.retained||{};
 const root=el('toolInventory');root.replaceChildren();
 for(const t of s.tools){root.append(text('p','code',t.Name+': '+(t.Version||SailLocale.errorText(t.Error))));}
 el('toolsApply').dataset.supported=s.supported?'1':'0';el('toolPlatform').textContent=s.platform;
 toolsRenderChoices(toolSaved);
}
async function toolsCatalog(){for(const id of toolGroupList()){const r=await api('tools',{Action:'releases',ID:id});toolReleases[id]=r.releases||[];if(!toolReleases[id].length)throw Error('No stable releases available')};}
el('toolsCheck').onclick=()=>toolsTransaction(async()=>{const d=toolsDraft();await toolsCatalog();toolsRenderChoices(d);toast(st('Release list refreshed. Nothing was installed.'))});
el('toolsDefault').onclick=()=>toolsTransaction(async()=>{await toolsCatalog();toolsRenderChoices(Object.fromEntries(toolGroupList().map(id=>[id,toolReleases[id][0].Version])));toast(st('Latest stable releases staged. Apply installs and switches the profile.'))});
el('toolsCancel').onclick=()=>toolsTransaction(async()=>{await toolsRefresh()});
el('toolsApply').onclick=()=>toolsTransaction(async()=>{if(el('toolsApply').dataset.supported!=='1')throw Error('Managed releases currently target Windows x64');el('toolStatus').textContent=st('Installing verified packages. Keep this window open.');try{await api('tools',{Action:'apply',ExpectedSettingsToken:toolToken,Selection:toolsDraft()});await toolsRefresh();toast(st('External tools applied.'))}finally{el('toolStatus').textContent=''}});
for(const b of document.querySelectorAll('[data-tab="tools"]'))b.addEventListener('click',()=>toolsTransaction(toolsRefresh));
toolsRenderChoices({});

el('toolsReset').onclick=()=>toolsTransaction(async()=>{if(!confirm(st('Restore bundled tools? Damaged active metadata will be quarantined. Downloaded packages are kept.')))return;await api('tools',{Action:'reset-bundled'});await toolsRefresh()});
