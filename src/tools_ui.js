'use strict';
// The DOM exists before app.js loads this separate settings surface.
let toolSaved={},toolReleases={},toolRetained={},toolBusy=false,toolToken=null;
function toolAllGroups(){return toolGroupList().concat(['mpv'])}
// The stream tool is only offered while stream downloads are available in this build (they are off by default).
function toolGroupList(){return typeof state!=='undefined'&&state&&state.streamAvailable?['yt-dlp','deno','ffmpeg','m3u8dl']:['yt-dlp','deno','ffmpeg']}
function toolsRenderChoices(draft){
 const root=el('toolChoices');root.replaceChildren();
 for(const id of toolAllGroups()){
  const label=text('label','',id==='deno'?'Deno':id==='mpv'?'mpv':id==='ffmpeg'?'FFmpeg + ffprobe':id==='m3u8dl'?'N_m3u8DL-RE':'yt-dlp');root.append(label);
  const select=document.createElement('select');select.id='toolChoice-'+id;
  select.append(new Option(st('Bundled tools'),''));
  const versions=new Set((toolReleases[id]||[]).map(r=>r.Version));for(const r of toolRetained[id]||[])versions.add(r.Version);if(toolSaved[id])versions.add(toolSaved[id]);
  for(const v of versions)select.append(new Option(v,v));select.value=draft[id]||'';select.disabled=toolBusy;root.append(select);
 }
}
function toolsDraft(){return Object.fromEntries(toolAllGroups().map(id=>[id,el('toolChoice-'+id)?.value||'']))}
function toolsControls(){for(const id of ['toolsCheck','toolsDefault','toolsApply','toolsCancel','toolsReset'])el(id).disabled=toolBusy;for(const id of toolAllGroups())if(el('toolChoice-'+id))el('toolChoice-'+id).disabled=toolBusy}
async function toolsTransaction(fn){if(toolBusy)return;toolBusy=true;toolsControls();try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{toolBusy=false;toolsControls()}}
async function toolsRefresh(){
 let s;try{s=await api('tools',{Action:'status'})}catch(e){el('toolInventory').replaceChildren();throw e}
 toolToken=s.selectionToken;toolSaved=Object.assign({},s.selection||{});{const mp=(s.tools||[]).find(t=>t.ID==='mpv');if(mp&&!mp.Error&&mp.Version!=='installed')toolSaved.mpv=mp.Version}toolRetained=s.retained||{};
 const root=el('toolInventory');root.replaceChildren();
 for(const t of s.tools){root.append(text('p','code',t.Name+': '+(t.Version||SailLocale.errorText(t.Error))));}
 el('toolsApply').dataset.supported=s.supported?'1':'0';el('toolPlatform').textContent=s.platform;
 toolsRenderChoices(toolSaved);
 return s;
}
async function toolsCatalog(){for(const id of toolAllGroups()){const r=await api('tools',{Action:'releases',ID:id});toolReleases[id]=r.releases||[];if(!toolReleases[id].length)throw Error('No stable releases available')};}
el('toolsCheck').onclick=()=>toolsTransaction(async()=>{const d=toolsDraft();await toolsCatalog();toolsRenderChoices(d);toast(st('Release list refreshed. Nothing was installed.'))});
el('toolsDefault').onclick=()=>toolsTransaction(async()=>{await toolsCatalog();toolsRenderChoices(Object.fromEntries(toolAllGroups().map(id=>[id,toolReleases[id][0].Version])));toast(st('Latest stable releases staged. Apply installs and switches the profile.'))});
el('toolsCancel').onclick=()=>toolsTransaction(async()=>{await toolsRefresh()});
el('toolsApply').onclick=()=>toolsTransaction(async()=>{if(el('toolsApply').dataset.supported!=='1')throw Error('Managed releases currently target Windows x64');el('toolStatus').textContent=st('Installing verified packages. Keep this window open.');try{const d=toolsDraft(),mv=d.mpv||'';delete d.mpv;const wantMpv=!!mv&&mv!==toolSaved.mpv;await api('tools',{Action:'apply',ExpectedSettingsToken:toolToken,Selection:d,Mpv:wantMpv,MpvVersion:mv});await toolsRefresh();toast(st('External tools applied.'))}finally{el('toolStatus').textContent=''}});
for(const b of document.querySelectorAll('[data-tab="tools"]'))b.addEventListener('click',()=>toolsTransaction(async()=>{if(typeof isMacOS==='function'&&isMacOS()){await toolsMacRefresh();return}const s=await toolsRefresh();if(s&&(s.tools||[]).some(t=>toolRequired.includes(t.ID)&&t.Error))await toolsLaunchCheck()}));
toolsRenderChoices({});

el('toolsRecheck').onclick=()=>toolsTransaction(async()=>{await toolsRefresh();await toolsLaunchCheck(true)});
el('toolsReset').onclick=()=>toolsTransaction(async()=>{if(!confirm(st('Restore bundled tools? Damaged active metadata will be quarantined. Downloaded packages are kept.')))return;await api('tools',{Action:'reset-bundled'});await toolsRefresh()});

// Launch check: Sail ships no third-party tools. Once per start it looks for missing tools and for newer stable releases
// of the tools it installed itself, and offers a one-click download through the same verified install as External tools.
const toolRequired=['yt-dlp','deno','ffmpeg','ffprobe','mpv'];
function toolGroupOf(id){return id==='ffprobe'?'ffmpeg':id}
function toolsBannerShow(paragraphs,buttons){
 const b=el('toolsBanner');b.replaceChildren();
 for(const p of paragraphs)b.append(text('p','',p));
 const actions=text('div','actions','');for(const [label,fn,cls] of buttons)button(actions,label,fn,cls||'');b.append(actions);b.hidden=false;
}
// Progress view for the tools download: one overall bar and one line per tool (done, downloading with %, waiting).
function toolsMB(n){return (Math.max(0,n)/1048576).toFixed(1)}
function toolsProgressRender(box,v){
 box.replaceChildren();
 const total=v.total||0,done=v.done||0,pct=total>0?Math.min(100,Math.floor(done*100/total)):0;
 const head=text('div','tp-head','');head.append(text('strong','',st('Overall progress')+' '+pct+'%'));
 if(total>0)head.append(text('span','meta',st('{v0} of {v1} MB, {v2} MB left',{v0:toolsMB(done),v1:toolsMB(total),v2:toolsMB(total-done)})));
 box.append(head);
 const track=text('div','track','');const fill=text('div','fill','');fill.style.width=pct+'%';track.append(fill);box.append(track);
 const tools=v.tools||[];const ff=tools.find(t=>t.id==='ffmpeg');
 const ffPct=ff&&ff.total>0?Math.min(100,Math.floor(ff.done*100/ff.total)):0;
 for(const t of tools){
  const own=t.total>0?Math.min(100,Math.floor(t.done*100/t.total)):(t.id==='ffprobe'?ffPct:0);
  const label=t.state==='done'?st('Done'):t.state==='checking'?st('Checking'):t.state==='downloading'?st('Downloading {v0}%',{v0:own}):t.state==='failed'?st('Failed'):st('Waiting');
  const r=text('div','tp-row'+(t.state==='failed'?' error':''),'');r.append(text('span','tp-name',t.name),text('span','tp-state',label));box.append(r);
 }
}
// Missing tools are downloaded by themselves the first time the start check finds them (once per start, so a failure never loops).
let toolsAutoTried=false,toolsLastError='';
async function toolsInstallLatest(groups,s){
 el('toolsBanner').querySelectorAll('button').forEach(x=>x.disabled=true);
 el('toolsBanner').prepend(text('p','',st('Downloading and checking the tools. Keep Sail open.')));
 const panel=text('div','tools-progress','');el('toolsBanner').querySelector('.actions').before(panel);
 toolsProgressRender(panel,{tools:[],done:0,total:0});
 let polling=true;const poll=async()=>{while(polling){try{toolsProgressRender(panel,await api('tools',{Action:'progress'}))}catch(e){}await new Promise(r=>setTimeout(r,500))}};poll();
 try{
  const wantMpv=groups.includes('mpv');groups=groups.filter(g=>g!=='mpv');
  const sel={};
  if(groups.length||!wantMpv)for(const id of toolGroupList()){
   if(groups.includes(id)){const r=await api('tools',{Action:'releases',ID:id});if(!(r.releases||[]).length)throw Error('No stable releases available');sel[id]=r.releases[0].Version}
   else sel[id]=(s.selection||{})[id]||'';
  }
  if(groups.length||!wantMpv)await api('tools',{Action:'apply',ExpectedSettingsToken:s.selectionToken,Selection:sel,Mpv:wantMpv,Update:!!(s.tools||[]).find(t=>t.ID==='mpv'&&!t.Error)});
  else await api('tools',{Action:'mpv-install',Update:!!(s.tools||[]).find(t=>t.ID==='mpv'&&!t.Error),Append:false});
  toolsLastError='';toast(st('Tools are ready.'));
 }catch(e){toolsLastError=SailLocale.errorText(e.message);toast(toolsLastError,true)}
 polling=false;
 await toolsLaunchCheck();
}
async function toolsLaunchCheck(manual){
 if(manual)toolsAutoTried=false;
 let s;try{s=await api('tools',{Action:'status'})}catch(e){
  const m=SailLocale.errorText(e.message);
  if(manual)toast(m,true);
  else toolsBannerShow([m],[[st('Check tools again'),()=>toolsLaunchCheck(true)],[st('Open External tools'),()=>{el('toolsBanner').hidden=true;tab('tools')}],[st('Not now'),()=>{el('toolsBanner').hidden=true}]]);
  return}
 // The video tools are not ported to macOS yet: no banner there; the External tools page says so instead.
 if(String(s.platform||'').startsWith('darwin/')){el('toolsBanner').hidden=true;return}
 const bad=(s.tools||[]).filter(t=>toolRequired.includes(t.ID)&&t.Error);
 const open=()=>{el('toolsBanner').hidden=true;tab('tools')};
 const later=()=>{el('toolsBanner').hidden=true};
 if(bad.length){
  const groups=[...new Set(bad.map(t=>toolGroupOf(t.ID)))].filter(g=>g==='mpv'||toolGroupList().includes(g));
  const all=bad.length>=toolRequired.length;
  const lines=[st('Sail needs some tools to download video and audio, and they are not included in the download. Missing or not working: {tools}.').replace('{tools}',bad.map(t=>t.Name).join(', '))];
  if(all&&!toolsLastError)lines.push(st('Sail does not include these tools. Download them once and Sail keeps them up to date. Each file comes from the tool\'s official release page and is checked against its published checksum before it is used.'));
  if(toolsLastError)lines.unshift(st('The tools could not be downloaded: {v0}').replace('{v0}',toolsLastError),st('Check your internet connection, then press Try again.'));
  if(s.supported!==false&&!toolsAutoTried&&!(state&&state.state&&state.state.NoAutoTools)){toolsAutoTried=true;toolsBannerShow([st('Setting up the video and audio tools. This happens once.')],[]);toolsInstallLatest(groups,s);return}
  const buttons=[];
  if(s.supported!==false)buttons.push([toolsLastError?st('Try again'):st('Download tools'),()=>toolsInstallLatest(groups,s),'primary']);
  buttons.push([st('Check tools again'),()=>toolsLaunchCheck(true)],[st('Open External tools'),open],[st('Not now'),later]);
  toolsBannerShow(lines,buttons);return;
 }
 el('toolsBanner').hidden=true;
 if(manual)toast(st('All the tools Sail needs were found.'));
 const old=[];
 try{
  for(const g of toolGroupList()){
   const cur=(s.selection||{})[g];if(!cur)continue;
   const r=await api('tools',{Action:'releases',ID:g});const top=(r.releases||[])[0];
   if(top&&top.Version!==cur&&toolVersionIsNewer(top.Version,cur))old.push(g);
  }
  if(mp&&!mp.Error&&mp.Version!=='installed'){const r=await api('tools',{Action:'releases',ID:'mpv'});const top=(r.releases||[])[0];if(top&&top.Version!==mp.Version&&toolVersionIsNewer(top.Version,mp.Version))old.push('mpv')}
 }catch(e){return}
 if(old.length){
  const names={'yt-dlp':'yt-dlp',deno:'Deno',ffmpeg:'FFmpeg + ffprobe',m3u8dl:'N_m3u8DL-RE',mpv:'mpv'};
  toolsBannerShow([st('Tool updates are available: {tools}.').replace('{tools}',old.map(g=>names[g]).join(', '))],[[st('Update tools'),()=>toolsInstallLatest(old,s),'primary'],[st('Open External tools'),open],[st('Not now'),later]]);
 }
}
function toolVersionIsNewer(a,b){
 const x=String(a).replace(/^v/,'').split('.').map(n=>parseInt(n,10)||0),y=String(b).replace(/^v/,'').split('.').map(n=>parseInt(n,10)||0);
 for(let i=0;i<Math.max(x.length,y.length);i++){const p=x[i]||0,q=y[i]||0;if(p!==q)return p>q}
 return false;
}

// macOS: the video tools are not ported yet, so External tools lists them as not available and offers only mpv, the
// player for Watch now and Stream only (the official build, checked against its digest and code signature). A Homebrew
// mpv is used as it is; on macOS 13-14 without one the row says what is needed.
const toolsMacNeeds='Needs macOS 15 or newer, or mpv installed with Homebrew';
async function toolsMacRefresh(){
 const sec=el('tools');if(!sec)return;
 let box=el('toolsMacPanel');
 if(!box){box=document.createElement('div');box.id='toolsMacPanel';box.className='panel';const note=el('toolsMacNote');sec.insertBefore(box,note?note.nextSibling:null)}
 const s=await api('tools',{Action:'status'});
 const mp=(s.tools||[]).find(t=>t.ID==='mpv')||{Error:'Not installed'};
 const brew=mp.Version==='installed';
 box.replaceChildren(text('h2','',st('Installed versions')));
 for(const name of ['yt-dlp','Deno','FFmpeg + ffprobe'])box.append(text('p','code',name+': '+st('Not available on macOS yet.')));
 box.append(text('p','code','mpv: '+(brew?st('Installed with Homebrew')+' ('+mp.Path+')':mp.Version||SailLocale.errorText(mp.Error||'Not installed'))));
 const status=text('p','meta','');status.id='toolsMacStatus';status.setAttribute('role','status');
 if(!brew&&mp.Error!==toolsMacNeeds){const actions=text('div','actions','');button(actions,mp.Version?st('Update mpv'):st('Download mpv'),()=>toolsMacInstall(!!mp.Version),'primary');box.append(actions)}
 box.append(status);
}
async function toolsMacInstall(update){
 if(toolBusy)return;toolBusy=true;
 const box=el('toolsMacPanel');if(box)box.querySelectorAll('button').forEach(b=>b.disabled=true);
 const say=t=>{const s=el('toolsMacStatus');if(s)s.textContent=t};
 say(st('Downloading and checking mpv. Keep Sail open.'));
 let polling=true;(async()=>{while(polling){try{const v=await api('tools',{Action:'progress'});const m=(v.tools||[]).find(t=>t.id==='mpv');if(polling&&m&&m.state==='downloading'&&m.total>0)say(st('Downloading {v0}%',{v0:Math.min(100,Math.floor(m.done*100/m.total))}));else if(polling&&m&&m.state==='checking')say(st('Downloading and checking mpv. Keep Sail open.'))}catch(e){}await new Promise(r=>setTimeout(r,500))}})();
 try{await api('tools',{Action:'mpv-install',Update:update,Append:false});polling=false;toast(st('mpv is ready.'))}
 catch(e){polling=false;toast(SailLocale.errorText(e.message),true)}
 finally{polling=false;toolBusy=false;try{await toolsMacRefresh()}catch(e){}}
}
