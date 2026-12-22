'use strict';
// Torrents tab: list, filter sidebar, details (General, Files, Peers, Trackers), Add window.
// Data comes from api('torrents'). window.SAIL_TORRENT_SAMPLE (preview only) supplies labelled sample data.
(function(){
const T=(k,a)=>typeof st==='function'?st(k,a):k;
const h=(tag,cls,txt)=>{const n=document.createElement(tag);if(cls)n.className=cls;if(txt!=null)n.textContent=txt;return n};
const fmt=n=>{if(n<0)return '-';const u=['B','KB','MB','GB','TB'];let i=0;while(n>=1024&&i<4){n/=1024;i++}return (i?n.toFixed(n<10?2:1):n)+' '+u[i]};
const rate=n=>n>0?fmt(n)+'/s':'-';
const eta=s=>{if(!(s>0))return '-';const hh=Math.floor(s/3600),m=Math.floor(s%3600/60);return hh?hh+'h '+m+'m':m+'m '+Math.floor(s%60)+'s'};
const ICON={
 down:'<path d="M12 4v12m0 0 5-5m-5 5-5-5M5 20h14"/>',up:'<path d="M12 20V8m0 0-5 5m5-5 5 5M5 4h14"/>',
 pause:'<path d="M9 5v14M15 5v14"/>',alert:'<circle cx="12" cy="12" r="9"/><path d="M12 7v6m0 3v.01"/>',
 clock:'<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',all:'<path d="M4 6h16M4 12h16M4 18h16"/>',
 play:'<path d="m7 5 12 7-12 7z"/>',check:'<path d="m5 12 5 5 9-10"/>',file:'<path d="M7 3h7l5 5v13H7zM14 3v5h5"/>',
 video:'<rect x="3" y="6" width="14" height="12" rx="2"/><path d="m17 10 4-2v8l-4-2"/>',eye:'<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>',
 plus:'<path d="M12 5v14M5 12h14"/>',folder:'<path d="M3 7h6l2 2h10v10H3z"/>',globe:'<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18"/>'};
const ic=(n,s)=>{const w=h('span','tr-ic');w.innerHTML='<svg viewBox="0 0 24 24" width="'+(s||16)+'" height="'+(s||16)+'" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">'+ICON[n]+'</svg>';return w};
const STATUS={downloading:['down','Downloading'],seeding:['up','Seeding'],paused:['pause','Paused'],stalled:['clock','Stalled'],error:['alert','Error'],done:['check','Completed'],meta:['clock','Getting info'],checking:['check','Checking files'],queued:['clock','Queued']};
const FILTERS=[['all','All','all'],['downloading','Downloading','down'],['seeding','Seeding','up'],['paused','Paused','pause'],['active','Active','play'],['stalled','Stalled','clock'],['error','Error','alert']];
const hist={};let list=[],filter='all',sel=null,pane='general',sample=false;
async function playerDownloadNote(){try{const r=await call('player-status');if(r&&r.installed===false)toast(T('Starting the player. The first time, mpv is downloaded (about 34 MB), so this can take a moment.'))}catch(_){}}
async function call(action,data){if(window.SAIL_TORRENT_SAMPLE)return window.SAIL_TORRENT_SAMPLE(action,data||{});return api('torrents',Object.assign({Action:action},data||{}))}
function match(t,f){if(f.startsWith('cat:'))return t.category===f.slice(4);return f==='all'||t.status===f||(f==='active'&&(t.downSpeed>0||t.upSpeed>0))}
function renderSide(){const s=el('trSide');s.replaceChildren();for(const[f,l,i]of FILTERS){const b=h('button','tr-f'+(f===filter?' on':''));b.append(ic(i),h('span','',T(l)),h('em','',String(list.filter(t=>match(t,f)).length)));b.onclick=()=>{filter=f;render()};s.append(b)}
 const cats=[...new Set(list.map(t=>t.category).filter(Boolean))].sort();if(cats.length){s.append(h('div','tr-cat-h',T('Categories')));for(const c of cats){const f='cat:'+c;const b=h('button','tr-f'+(f===filter?' on':''));b.append(ic('file'),h('span','',c),h('em','',String(list.filter(t=>match(t,f)).length)));b.onclick=()=>{filter=f;render()};s.append(b)}}}
function renderList(){const body=el('trRows');body.replaceChildren();
 for(const t of list.filter(x=>match(x,filter))){const r=h('tr',t.hash===sel?'on':'');const[i,l]=STATUS[t.status]||STATUS.paused;
  const c=(v,cls)=>{const d=h('td',cls||'',v);r.append(d);return d};
  const n=h('td','tr-name');const w=h('div','tr-nm');w.append(ic(i,16),h('span','',t.name));n.append(w);n.title=t.name;r.append(n);
  c(fmt(t.size),'num').dataset.sortValue=String(t.size);
  const p=h('td','tr-prog');const bar=h('div','tr-bar');const shown=t.status==='checking'?(t.checkProgress||0):t.progress;const fill=h('i');fill.style.width=Math.round(shown*100)+'%';bar.append(fill);p.append(bar,h('span','',Math.round(shown*100)+'%'));r.append(p);
  (()=>{const st=T(l)+(t.stream==='temp'?' · '+T('Streaming'):'')+(t.noUpload&&t.status!=='paused'?' · '+T('Upload off'):'');const d=c(st,'tr-status');d.title=st})();c(rate(t.downSpeed),'num').dataset.sortValue=String(t.downSpeed||0);c(rate(t.upSpeed),'num').dataset.sortValue=String(t.upSpeed||0);c(eta(t.eta),'num').dataset.sortValue=String(t.eta>0?t.eta:Number.MAX_SAFE_INTEGER);c(t.seeds+' / '+t.peers,'num').dataset.sortValue=String(t.seeds*100000+t.peers);
  r.onclick=()=>{sel=t.hash;render()};r.oncontextmenu=e=>{e.preventDefault();e.stopPropagation();sel=t.hash;render();menu(e.clientX,e.clientY,t)};body.append(r)}
 if(!body.children.length){const r=h('tr');const d=h('td','tr-empty',T('No torrents here yet. Paste a magnet link above or press Add torrent.'));d.colSpan=8;r.append(d);body.append(r)}}
const ACT={'Force start':'force-start','Force stop':'force-stop','Stop seeding':'seeding-off','Start seeding':'seeding-on','Open folder':'open-folder','Recheck':'recheck','Start':'start','Stop':'stop','Remove...':'remove'};
async function act(item,t){
 try{
 if(item==='Export .torrent file'){const r=await call('export',{Hash:t.hash});const bin=atob(r.torrentB64),u=new Uint8Array(bin.length);for(let i=0;i<bin.length;i++)u[i]=bin.charCodeAt(i);const a=document.createElement('a');a.href=URL.createObjectURL(new Blob([u],{type:'application/x-bittorrent'}));a.download=(r.name||'torrent').replace(/[\\/:*?"<>|]/g,'_')+'.torrent';document.body.append(a);a.click();a.remove();return}
 if(item==='Edit trackers'){openTrackerEditor(t);return}
 if(item==='Watch now'){await playerDownloadNote();await watchInWindow(t.hash,bigVideo(t.files),t.name,document.body,async()=>{await call('watch',{Hash:t.hash,File:bigVideo(t.files),Temp:false,Name:t.name})});refresh();return}
 if(['Top','Up','Down','Bottom'].includes(item)){await call('move',{Hash:t.hash,How:item.toLowerCase()});refresh();return}
 if(item==='Force reannounce'){await call('reannounce',{Hash:t.hash});toast(T('Contacting trackers again'));refresh();return}
 if(item==='Set location'){openLocation(t);return}
 if(item==='Limit speed for this torrent'){const d=prompt(T('Download limit in KB/s (0 = no limit)'),String(t.downLimit||0));if(d===null)return;const u=prompt(T('Upload limit in KB/s (0 = no limit)'),String(t.upLimit||0));if(u===null)return;await call('limits',{Hash:t.hash,Down:parseInt(d)||0,Up:parseInt(u)||0});refresh();return}
 if(item==='Sequential download'){await call('sequential',{Hash:t.hash,On:!t.sequential});refresh();return}
 if(item==='Category'){const v=prompt(T('Category name (empty to clear)'),t.category||'');if(v===null)return;await call('category',{Hash:t.hash,Name:v});refresh();return}
 if(item==='Rename'){const v=prompt(T('New name (shown in Sail only)'),t.name);if(!v)return;await call('rename',{Hash:t.hash,Name:v});refresh();return}
 if(item==='Name'){navigator.clipboard.writeText(t.name);return}if(item==='Info hash'){navigator.clipboard.writeText(t.hash);return}if(item==='Magnet link'){item='Copy magnet link'}
 }catch(e){toast(SailLocale.errorText(e.message),true);return}
 if(item==='Copy magnet link'){navigator.clipboard&&navigator.clipboard.writeText('magnet:?xt=urn:btih:'+t.hash+'&dn='+encodeURIComponent(t.name)).then(()=>toast(T('Copied')),()=>{});return}
 if(item==='Remove...'){askRemove(t,false);return}
 const a=ACT[item];if(!a)return;call(a,{Hash:t.hash,Delete:item==='Remove and delete files'}).then(refresh).catch(e=>toast(SailLocale.errorText(e.message),true))}
const MENU=[['Start','play'],['Stop','pause'],['Force start','play'],['Force stop','pause'],['Open folder','folder'],['Copy magnet link','file'],['Watch now','video'],0,
 ['Priority','down',[['Top'],['Up'],['Down'],['Bottom']]],['Stop seeding','up'],['Start seeding','up'],0,
 ['Advanced','plus',[['Recheck','check'],['Force reannounce','globe'],['Edit trackers','file'],['Set location','folder'],['Rename','file'],['Limit speed for this torrent','clock'],['Export .torrent file','down'],['Sequential download','down'],['Category','all'],['Copy','file',[['Name'],['Info hash'],['Magnet link']]]]],0,
 ['Remove...','alert']];
function menuList(items,t,top){const m=h('div','tr-menu-list');
 for(const it of items){if(!it){m.append(h('hr'));continue}
  const b=h('button','');if(it[1])b.append(ic(it[1],15));b.append(h('span','',T(it[0])));if(it[0]==='Watch now'){if(bigVideo(t.files)<0){b.disabled=true}}else if(it[3]){b.disabled=true}if(it[0]==='Sequential download'&&t.sequential){b.append(ic('check',14))}
  if(it[2]){b.classList.add('sub');b.append(h('em','tr-arrow','\u203a'));const f=menuList(it[2],t);f.classList.add('fly');if(it[0]==='Advanced')f.classList.add('up');b.append(f)}
  else b.onclick=e=>{e.stopPropagation();el('trMenu').hidden=true;act(it[0],t)};
  m.append(b)}return m}
function menu(x,y,t){const m=el('trMenu');m.replaceChildren(menuList(MENU,t,true));m.hidden=false;
 m.style.left=Math.min(x,innerWidth-240)+'px';m.style.top=Math.max(8,Math.min(y,innerHeight-m.offsetHeight-8))+'px';
 m.classList.toggle('flip',x>innerWidth-520)}
const kv=(a,b)=>{const r=h('div','tr-kv');r.append(h('span','',T(a)),h('b','',b));return r};
// The Trackers tab lists Sail's own checks of each address, which are separate from the torrent's own
// announces. The line under the table states the live connection, so the tab can never read as "nothing
// works" while the download is running.
function trackerNote(t){const n=(t&&t.peers)||0;return T('Sail checks these addresses itself. Peers connected now: {n}.').replace('{n}',String(n))}
// The piece map's written percentage: one decimal below 1%, whole numbers above it.
const fmtPct=p=>{const v=p*100;return (v>0&&v<1?v.toFixed(1):Math.round(v))+'%'};
// Tables live in the same scrolling box as the torrent list, so a long path or client name can never paint outside
// the window.
const wrapTbl=tb=>{const w=h('div','download-table-wrap');w.append(tb);return w};
const flag=c=>{const f=h('span','tr-flag');let nm=c;if(c){try{nm=new Intl.DisplayNames([document.documentElement.lang||'en'],{type:'region'}).of(c)}catch{}}f.title=c?nm:'';if(c&&/^[A-Za-z]{2}$/.test(c)&&!window.SAIL_TORRENT_SAMPLE){const i=document.createElement('img');i.src='flag?c='+c.toLowerCase();i.alt=c;i.width=20;i.height=15;i.onerror=()=>{i.remove();f.textContent=c};f.append(i)}else if(c)f.textContent=c;else f.append(ic('globe',13));return f};

function renderDetails(){const d=el('trDetails');d.replaceChildren();const t=list.find(x=>x.hash===sel);
 const tabs=h('div','tr-tabs');for(const[k,l]of[['general','General'],['files','Files'],['peers','Peers'],['trackers','Trackers'],['speed','Speed']]){const b=h('button',k===pane?'on':'',T(l));b.onclick=()=>{pane=k;renderDetails();if(k==='trackers'&&t)call('trackers-refresh',{Hash:t.hash}).then(refresh).catch(()=>{})};tabs.append(b)}d.append(tabs);
 if(!t){d.append(h('p','meta',T('Select a torrent to see its details.')));return}
 const box=h('div','tr-pane');
 if(pane==='general'){
  // The piece map: 120 segments, each one turning the accent colour as that part of the file completes. It sits in a
  // bordered bar with the percentage written beside it, so it reads as progress instead of as a striped strip.
  const wrap=h('div','tr-piecewrap'),pc=h('div','tr-pieces');
  for(let i=0;i<120;i++){const s=h('i');if(i/120<t.progress)s.className='ok';pc.append(s)}
  wrap.append(pc,h('span','tr-pct',fmtPct(t.progress)));box.append(wrap);
  // One grid of four columns, label value label value, so both halves share a row and their rule lines line up. A
  // label never wraps and a long value truncates with an ellipsis, the whole value in its tooltip.
  const rows=[['Downloaded',fmt(t.size*t.progress)],['Uploaded',fmt(t.uploaded)],['Ratio',(t.uploaded/Math.max(1,t.size*t.progress)).toFixed(2)],['Availability',t.availability.toFixed(2)],['Time remaining',eta(t.eta)],['Active time',eta(t.active)],['Save folder',t.dir],['Info hash',t.hash],['Pieces',t.pieces],['Created by',t.creator||'-'],['Comment',t.comment||'-']];
  // A record that could not be restored says why, so it is clear what to do with it.
  if(t.broken)rows.unshift(['Problem',t.broken]);
  const g=h('div','tr-grid');
  const cell=p=>{const k=h('div','tr-k',T(p[0])),v=h('div','tr-v',String(p[1]));v.title=String(p[1]);return[k,v]};
  for(let i=0;i<rows.length;i+=2){const[k1,v1]=cell(rows[i]);g.append(k1,v1);const p2=rows[i+1];if(p2){const[k2,v2]=cell(p2);g.append(k2,v2)}else{g.append(h('div','tr-k'),h('div','tr-v'))}}
  box.append(g)}
 if(pane==='files'){const tb=sortableTable(h('table','tr-t'),'torrent-files');const hd=h('tr');for(const x of['Name','Size','Progress','Priority','Status'])hd.append(h('th','',T(x)));tb.append(hd);
  for(const f of t.files){const r=h('tr');const n=h('td','tr-name');const w=h('div','tr-nm');w.append(ic(/\.(mkv|mp4|avi|webm)$/i.test(f.path)?'video':'file'),h('span','',f.path));n.title=f.path;n.append(w);r.append(n,h('td','num',fmt(f.size)),h('td','num',Math.round(f.progress*100)+'%'),h('td','',T(f.priority==='skip'?'Skip':f.priority==='high'?'High':'Normal')));const sc=h('td','tr-filechk');if(t.status==='checking'){const pct=Math.round((f.check||0)*100);const bar=h('div','tr-bar');const fi=h('i');fi.style.width=pct+'%';bar.append(fi);sc.append(h('span','',T('Checking files')),h('div','tr-chkrow'));sc.lastChild.append(bar,h('span','',pct+'%'))}r.append(sc);tb.append(r)}box.append(wrapTbl(tb))}
 if(pane==='peers'){const tb=sortableTable(h('table','tr-t'),'torrent-peers');const hd=h('tr');for(const x of['Country','IP','Client','Progress','Down','Up'])hd.append(h('th','',T(x)));tb.append(hd);
  for(const p of t.peerList){const r=h('tr');const c=h('td');c.append(flag(p.cc));r.append(c);const ip=h('td','code',p.ip+':'+p.port);ip.dir='ltr';r.append(ip,h('td','',p.client),h('td','num',Math.round(p.progress*100)+'%'),h('td','num',rate(p.down)),h('td','num',rate(p.up)));tb.append(r)}box.append(wrapTbl(tb));
  box.append(h('p','meta',T('Peers see your IP address. A VPN can help if you want to hide it.')))}
 if(pane==='trackers'){const tb=sortableTable(h('table','tr-t tr-trk-table'),'torrent-trackers');const hd=h('tr');for(const x of['Tracker','Status','Seeds','Peers','Leechers','Message'])hd.append(h('th','',T(x)));tb.append(hd);
  for(const k of t.trackers){const r=h('tr');const u=h('td','code tr-trk-url',k.url);u.dir='ltr';u.title=k.url;const sc=h('td','tr-st '+(k.ok?'ok':'bad'));sc.append(ic(k.message==='Checking'?'clock':k.ok?'check':'alert',15),h('span','',T(k.message==='Checking'?'Checking':k.ok?'Working':'Not working')));
   r.append(u,sc,h('td','num',k.seeds<0?'-':String(k.seeds)),h('td','num',k.peers<0?'-':String(k.peers)),h('td','num',k.leechers<0?'-':String(k.leechers)),(()=>{const m=h('td','tr-trk-msg',k.message?T(k.message):'-');if(k.detail)m.title=k.detail;return m})());tb.append(r)}box.append(wrapTbl(tb));box.append(h('p','meta',trackerNote(t)))}
 if(pane==='speed'){const H=hist[t.hash]||[];const W=720,Ht=150;const mx=Math.max(1,...H.map(p=>Math.max(p[0],p[1])));
  const pts=i=>H.map((p,j)=>(j*W/Math.max(1,H.length-1)).toFixed(1)+','+(Ht-4-(Ht-12)*p[i]/mx).toFixed(1)).join(' ');
  const g=h('div','tr-graph');g.innerHTML='<svg viewBox="0 0 '+W+' '+Ht+'" preserveAspectRatio="none" width="100%" height="'+Ht+'"><line x1="0" x2="'+W+'" y1="'+(Ht/2)+'" y2="'+(Ht/2)+'" class="gl"/><polyline points="'+pts(0)+'" class="gd"/><polyline points="'+pts(1)+'" class="gu"/></svg>';
  const lg=h('div','tr-legend');const d1=h('span','tr-lg d',T('Download')+' '+rate(t.downSpeed)),d2=h('span','tr-lg u',T('Upload')+' '+rate(t.upSpeed)),d3=h('span','meta',T('Peak')+' '+rate(mx));lg.append(d1,d2,d3);box.append(g,lg)}
 d.append(box)}
function render(){if(!sel||!list.some(t=>t.hash===sel)){const first=list.find(x=>match(x,filter))||list[0];sel=first?first.hash:null}renderSide();renderList();renderDetails();const tb=el('trRows')&&el('trRows').closest('table');if(tb&&typeof applyTableLayout==='function')applyTableLayout(tb)}
// The list is polled while the tab is open. A reply that is identical to the one before it would rebuild the same
// rows, so the page keeps the drawing it already has and re-renders only when something actually changed.
let lastList='';
async function refresh(){try{const r=await call('list');const all=r.torrents||[];const q=all.find(t=>t.stream==='temp'&&t.streamClosed);const sig=JSON.stringify(all);list=all;if(sig===lastList&&!q){if(sel&&!list.some(t=>t.hash===sel))sel=null;return}lastList=sig;for(const t of list){const H=hist[t.hash]||(hist[t.hash]=[]);if(!t.sampleHistory){H.push([t.downSpeed,t.upSpeed]);if(H.length>120)H.shift()}}if(sel&&!list.some(t=>t.hash===sel))sel=null;render();if(q&&!AUX())askStream(q)}catch(e){}}
// Metadata card: poster, title, ratings and plot for the torrent being added, plus per-episode rows
// in the file list. Resolved by the meta-lookup action; images come through the local meta-img proxy.
const metaImg=u=>u?'meta-img?u='+encodeURIComponent(u):'';
function metaRatings(rs){const w=h('div','tr-meta-ratings');for(const r of rs||[]){const b=h('span','tr-meta-rating');b.append(h('b','',r.score),h('i','',r.source));w.append(b)}return w}
function metaCard(hash,name,host){
 const box=h('div','tr-meta');host.append(box);
 // the lookup is bounded now, but a few seconds of nothing still looks broken: say what is happening
 box.append(h('p','meta',T('Looking up the title...')));
 let tries=0;
 const poll=async()=>{
  let r;try{r=await call('meta-lookup',{Hash:hash,Name:name})}catch(e){return}
  if(!box.isConnected)return;
  if(r.off){box.remove();return}
  if(r.pending){if(++tries<40)setTimeout(poll,1500);return}
  if(!r.found){drawMetaNone(box,hash,name,r);return}
  drawMeta(box,hash,name,r)};
 setTimeout(poll,800);
 return box}
function drawMeta(box,hash,name,r){
 box.replaceChildren();
 const m=r.meta||{};
 const head=h('div','tr-meta-head');
 if(m.poster){const img=document.createElement('img');img.className='tr-meta-poster';img.alt='';img.loading='lazy';img.src=metaImg(m.poster);head.append(img)}
 const mid=h('div','tr-meta-mid');
 mid.append(h('div','tr-meta-title',m.title+(m.year?' ('+m.year+')':'')));
 if(m.ratings&&m.ratings.length)mid.append(metaRatings(m.ratings));
 if(m.plot)mid.append(h('p','tr-meta-plot',m.plot));
 head.append(mid);box.append(head);
 const rows=h('div','tr-meta-rows');rows.hidden=true;box.append(rows);
 drawMetaRows(rows,r.files||[],m.poster||'');
 rows.hidden=!rows.childElementCount;
 const wrong=h('button','tr-meta-wrong',T('Wrong title?'));wrong.type='button';
 wrong.onclick=()=>metaPickDialog(hash,name,box,r);box.append(wrong);
}
// drawMetaNone replaces the card with an explicit "no match" state, so an empty result is never
// mistaken for a lookup that did not run. The button opens the same title search the picker uses.
function drawMetaNone(box,hash,name,r){
 box.replaceChildren();
 const mid=h('div','tr-meta-mid');
 mid.append(h('div','tr-meta-title',T('No match found')));
 // the card says which item it could not match, so it is never read as some other torrent's card
 if(name)mid.append(h('div','tr-meta-name',name));
 mid.append(h('p','tr-meta-plot',r.reason==='noanswer'?T('No source answered. Check the connection and try again.'):T('None of the sources know this title.')));
 box.append(mid);
 const again=h('button','tr-meta-wrong',T('Search title'));again.type='button';
 again.onclick=()=>metaPickDialog(hash,name,box,{meta:{title:name}});box.append(again);
}
// drawMetaRows puts each file's own detail directly under that file's row: the episode still, its name,
// rating and the whole plot for a series, the poster for a movie. Only a file whose row cannot be found falls
// back to the card above, so the data is never dropped.
function drawMetaRows(rows,files,poster){
 rows.replaceChildren();
 const scope=rows.closest('dialog')||document;
 for(const f of files){
  const series=!!(f.season||f.episode);
  const target=scope.querySelector('.tr-file[data-idx="'+f.idx+'"]');
  // A movie has no episode of its own, so its poster goes on the file row itself. Only a single-file
  // torrent counts as a movie here; a pack whose episodes could not be read keeps the card alone.
  const movie=!series&&files.length===1;
  if(movie&&poster&&target&&target.parentNode&&!target.querySelector('.tr-file-poster')){
   const img=document.createElement('img');img.className='tr-file-poster';img.alt='';img.loading='lazy';img.src=metaImg(poster);target.insertBefore(img,target.firstChild)}
  if(!series){continue}
  const row=h('div','tr-meta-row');row.dataset.fileIdx=f.idx;
  if(f.thumbnail){const img=document.createElement('img');img.className='tr-meta-thumb';img.alt='';img.loading='lazy';img.src=metaImg(f.thumbnail);row.append(img)}
  const tx=h('div','tr-meta-row-tx');
  const ep=h('div','tr-meta-ep');
  if(series)ep.append('S'+String(f.season||0).padStart(2,'0')+'E'+String(f.episode||0).padStart(2,'0'));
  if(f.name)ep.append((ep.childNodes.length?' · ':'')+f.name);
  if(f.rating)ep.append((ep.childNodes.length?' · ':'')+'★ '+f.rating);
  if(ep.childNodes.length)tx.append(ep);
  if(f.overview)tx.append(h('p','tr-meta-plot tr-meta-plot-full',f.overview));
  if(!tx.childNodes.length){continue}
  row.append(tx);
  if(target&&target.parentNode)target.after(row);else rows.append(row)}
}
function metaPickDialog(hash,name,box,r,onPick){
 const d=el('trLocDialog'),b=el('trLocBody');b.replaceChildren();
 b.append(h('h2','',T('Pick the right title')),h('p','tr-title',name));
 const inp=h('input');inp.dir='auto';inp.placeholder=T('Search titles...');inp.value=(r.query)||(r.meta&&r.meta.title)||name;
 const list=h('div','tr-meta-cands');
 const show=(cs,off)=>{list.replaceChildren();if(!cs.length){list.append(h('p','meta',T('No match found')));return}
  for(const c of cs){const bt=h('button','tr-meta-cand');
   if(c.poster){const img=document.createElement('img');img.alt='';img.loading='lazy';img.src=metaImg(c.poster);bt.append(img)}
   const tx=h('div');tx.append(h('b','',c.title+(c.year?' ('+c.year+')':'')),h('span','meta',(c.sources&&c.sources.length?c.sources.join(', '):c.source)+' · '+(c.kind==='movie'?T('Movie'):T('Series'))));bt.append(tx);
   bt.onclick=async()=>{bt.disabled=true;try{const rr=await call('meta-pick',{Hash:hash,Name:name,Candidate:c});d.close();if(onPick)onPick(rr);else drawMeta(box,hash,name,rr)}catch(e){toast(SailLocale.errorText(e.message),true);bt.disabled=false}};
   list.append(bt)}};
 const go=async()=>{list.replaceChildren(h('p','meta',T('Looking up the title...')));try{const rr=await call('meta-search',{Query:inp.value.trim(),Hash:hash});show(rr.candidates||[],rr.adultoff)}catch(e){list.replaceChildren(h('p','meta',SailLocale.errorText(e.message)))}};
 inp.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();go()}};
 const a=h('div','actions');const sb=h('button','primary',T('Search'));sb.onclick=go;const cx=h('button','',T('Cancel'));cx.onclick=()=>d.close();a.append(sb,cx);
 b.append(inp,list,a);d.showModal();go();
}
// Add window
let add=null;
function tree(files){const root=h('div','tr-tree');files.forEach((f,i)=>{const r=h('label','tr-file');r.dataset.idx=i;const c=h('input');c.type='checkbox';c.checked=f.priority!=='skip';c.onchange=()=>{f.priority=c.checked?'normal':'skip'};
 const n=h('span','tr-fn');n.append(ic(/\.(mkv|mp4|avi|webm)$/i.test(f.path)?'video':'file',15),h('span','',f.path));n.title=f.path;
 const s=h('select');for(const[v,l]of[['normal','Normal'],['high','High'],['skip','Skip']])s.append(new Option(T(l),v));s.value=f.priority==='skip'?'normal':f.priority;s.onchange=()=>{f.priority=s.value;c.checked=s.value!=='skip'};
 r.append(c,n,h('span','num',fmt(f.size)),s);root.append(r)});return root}
window.openTrackerEditor=function(t){const d=el('trTrkDialog'),b=el('trTrkBody');b.replaceChildren();
 let list=t.trackers.map(k=>k.url);const st={};t.trackers.forEach(k=>st[k.url]=k);
 b.append(h('h2','',T('Edit trackers')),h('p','tr-title',t.name));
 const box=h('div','tr-trk');b.append(box);
 const draw=()=>{box.replaceChildren();list.forEach(u=>{const r=h('div','tr-trk-row');const k=st[u];const s=h('span','tr-st '+(k&&k.ok?'ok':k?'bad':''));if(k)s.append(ic(k.message==='Checking'?'clock':k.ok?'check':'alert',15),h('span','',T(k.message==='Checking'?'Checking':k.ok?'Working':'Not working')));else s.append(h('span','meta','-'));const n=h('span','code',u);n.dir='ltr';const x=h('button','',T('Remove'));x.onclick=()=>{list=list.filter(v=>v!==u);draw()};r.append(n,s,x);box.append(r)})};draw();
 const row=h('div','tr-add');const inp=h('textarea');inp.rows=3;inp.dir='ltr';inp.spellcheck=false;inp.placeholder=T('Paste tracker addresses, one per line or separated by spaces');const ad=h('button','',T('Add'));
 const add=async()=>{if(!inp.value.trim())return;try{const r=await call('add-trackers',{Hash:t.hash,TrackerText:inp.value});inp.value='';toast(T('Added')+' '+(r.added||0)+((r.rejected&&r.rejected.length)?' · '+T('Skipped')+' '+r.rejected.length+': '+r.rejected.map(x=>x.reason).join(', '):''));refresh()}catch(e){toast(String(e.message||e),true)}};
 ad.onclick=add;row.append(inp,ad);b.append(row);
 const a=h('div','actions');const sv=h('button','primary',T('Save'));const cx=h('button','',T('Cancel'));cx.onclick=()=>d.close();
 sv.onclick=async()=>{try{await call('set-trackers',{Hash:t.hash,Trackers:list,TrackerText:inp.value});d.close();toast(T('Trackers saved'));refresh()}catch(e){toast(String(e.message||e),true)}};
 a.append(sv,cx);b.append(a);d.showModal()};
const VIDEO=/\.(mkv|mp4|avi|webm|mov|m4v|ts|wmv|flv|mpg|mpeg)$/i;
// bigVideo is the file the Watch and Stream buttons open. A season pack opens its first episode, in the torrent's
// own order, not its largest file: the largest file of a pack is one arbitrary episode, so the old choice could
// open the middle of the season instead of the start.
const isSampleFile=p=>/(^|[\\/. _-])sample([\\/. _-]|$)/i.test(p||'');
const bigVideo=files=>{const fs=files||[];let first=-1,any=-1;fs.forEach((f,i)=>{if(!VIDEO.test(f.path||''))return;if(any<0)any=i;if(first<0&&!isSampleFile(f.path))first=i});return first>=0?first:any};
const AUX=()=>typeof auxKind!=='undefined'&&auxKind==='torrentadd';
function folderPicker(initial){const wrap=h('div','tr-folder');const inp=h('input');inp.value=initial||'';inp.dir='ltr';
 const br=h('button','',T('Browse...'));br.type='button';
 br.onclick=async()=>{try{const r=await api('choose-folder',{Folder:inp.value});if(r&&r.folder)inp.value=r.folder}catch(e){toast(SailLocale.errorText(e.message),true)}};
 const sel=h('select');sel.setAttribute('aria-label',T('Recent folders'));
 const fill=()=>{const list=(typeof state!=='undefined'&&state&&state.state&&state.state.RecentFolders)||[];sel.textContent='';sel.hidden=!list.length;if(!list.length)return;
  const o0=h('option','',T('Recent folders'));o0.value='';sel.append(o0);list.forEach(f=>{const o=h('option','',f);o.value=f;o.title=f;sel.append(o)});const c=h('option','',T('Clear recent folders'));c.value='\u0000clear';sel.append(c)};
 sel.onchange=async()=>{const v=sel.value;if(v==='\u0000clear'){try{await api('clear-recent-folders',{});if(state&&state.state)state.state.RecentFolders=[]}catch(e){}fill();return}if(v)inp.value=v;sel.value=''};
 fill();wrap.append(inp,br,sel);return{wrap,inp}}
function askRemove(t,withData){const d=el('trLocDialog');const b=el('trLocBody');b.replaceChildren();
 b.append(h('h2','',T('Remove torrent')),h('p','tr-title',t.name),h('p','meta',T('Choose what to remove. Removing only the list entries keeps every file on disk.')));
 const row=(txt,on)=>{const l=h('label','check-setting');const c=document.createElement('input');c.type='checkbox';c.checked=on;l.append(c,h('span','',T(txt)));b.append(l);return c};
 const data=row('Also delete the downloaded data',!!withData);const tf=t.hasTorrentFile?row('Also delete the saved .torrent file',false):null;
 const a=h('div','actions');const go=h('button','primary',T('Remove'));const x=h('button','',T('Cancel'));x.onclick=()=>d.close();
 go.onclick=async()=>{d.close();try{const r=await call('remove',{Hash:t.hash,Delete:data.checked,DeleteTorrent:!!(tf&&tf.checked)});if(r&&r.notDeleted&&r.notDeleted.length)toast(T('Removed from the list, but {v0} file(s) could not be deleted: {v1}',{v0:r.notDeleted.length,v1:r.notDeleted[0]}),true)}catch(e){toast(SailLocale.errorText(e.message),true)}refresh()};
 a.append(go,x);b.append(a);d.showModal()}
function openLocation(t){const d=el('trLocDialog');const b=el('trLocBody');b.replaceChildren();b.append(h('h2','',T('Set location')),h('p','meta',T('Move this torrent to folder')));
 const fp=folderPicker(t.dir);b.append(fp.wrap);const a=h('div','actions');const go=h('button','primary',T('Set location'));const x=h('button','',T('Cancel'));x.onclick=()=>d.close();
 go.onclick=async()=>{const v=fp.inp.value.trim();if(!v||v===t.dir){d.close();return}d.close();toast(T('Moving files...'));try{await call('set-location',{Hash:t.hash,Dir:v});}catch(e){toast(SailLocale.errorText(e.message),true)}refresh()};
 a.append(go,x);b.append(a);d.showModal()}
let asking=false;
function askStream(t){if(asking)return;asking=true;const d=el('trLocDialog');const b=el('trLocBody');b.replaceChildren();b.append(h('h2','',T('The player was closed')),h('p','tr-title',t.name),h('p','meta',T('Keep the downloaded part as a normal download, or delete it?')));
 const def=(typeof state!=='undefined'&&state&&state.state&&(state.state.LastDownloadFolder||state.state.Folder))||'';const fp=folderPicker(def);b.append(h('label','',T('Save folder')),fp.wrap);
 const a=h('div','actions');const k=h('button','primary',T('Keep'));const del=h('button','',T('Delete'));
 const fin=()=>{asking=false;d.close();refresh()};
 k.onclick=async()=>{try{await call('stream-keep',{Hash:t.hash,Dir:fp.inp.value.trim()});fin()}catch(e){toast(SailLocale.errorText(e.message),true)}};
 del.onclick=async()=>{try{await call('stream-delete',{Hash:t.hash});fin()}catch(e){toast(SailLocale.errorText(e.message),true)}};
 a.append(k,del);b.append(a);d.addEventListener('cancel',e=>e.preventDefault(),{once:true});d.addEventListener('close',()=>{asking=false},{once:true});try{d.showModal()}catch(e){asking=false}}
window.torrentsOpenAdd=function(info){add=info;let d=el('trAddDialog');let b=el('trAddBody');
 if(AUX()){const ls=[];b=el('auxContent');d={close(){ls.splice(0).forEach(f=>f());closeAuxiliaryView()},addEventListener(e,f){if(e==='close')ls.push(f)},showModal(){}};window.addEventListener('pagehide',()=>{ls.splice(0).forEach(f=>{try{f()}catch(e){}})},{once:true})}
 b.replaceChildren();
 b.append(h('h2','',T('Add torrent')),h('p','tr-title',info.name),(()=>{const p=h('p','meta');const s=document.createElement('bdi');s.textContent=fmt(info.size);p.append(s,' · '+info.files.length+' '+T('files'));return p})());
 metaCard(info.hash,info.name,b);
 b.append(tree(info.files));
 const l=h('label','',T('Save folder'));const fp=folderPicker(info.dir);const inp=fp.inp;b.append(l,fp.wrap);
 const opts=h('div','tr-opts');const chk={};for(const x of['Create a subfolder','Download in order (good for watching)','Keep the .torrent file'])
  {const o=h('label','pl-check');const c=h('input');c.type='checkbox';c.checked=x==='Create a subfolder';chk[x]=c;o.append(c,h('span','',T(x)));opts.append(o)}b.append(opts);
 const sl=h('label','',T('Subtitle file (optional, used when you watch)'));const sf=h('input');sf.type='file';sf.accept='.srt,.ass,.ssa,.vtt,.sub';sf.style.display='none';const sfb=h('button','',T('Browse...'));sfb.type='button';sfb.onclick=()=>sf.click();const sfn=h('span','meta');sfn.style.marginInlineStart='10px';sf.onchange=()=>{sfn.textContent=sf.files&&sf.files[0]?sf.files[0].name:''};b.append(sl,sfb,sfn,sf);
 const subPart=async()=>{const f=sf.files&&sf.files[0];if(!f)return{};if(f.size>5*1024*1024)throw Error('That subtitle file could not be read, or it is larger than 5 MB.');const buf=new Uint8Array(await f.arrayBuffer());let s='';for(let i=0;i<buf.length;i+=8192)s+=String.fromCharCode.apply(null,buf.subarray(i,i+8192));return{SubName:f.name,SubB64:btoa(s)}};
 const lm=h('label','',T('Start mode'));const sm=h('select');for(const [v,k] of [['queue','Add to queue (waits if Max active is reached)'],['force','Start now (force start)'],['paused','Add paused']]){const o=h('option','',T(k));o.value=v;sm.append(o)}
 b.append(lm,sm,h('p','meta',T('Max active in Settings limits how many torrents download at once. Queued torrents start by themselves, in list order.')));
 const adv=h('div','tr-adv');const cats=[...new Set(((window.torrentsInternals&&window.torrentsInternals.list)||[]).map(x=>x.category).filter(Boolean))];
 const lc=h('label','',T('Category'));const ci=h('input');ci.setAttribute('list','trCatList');ci.maxLength=64;const dl=h('datalist');dl.id='trCatList';cats.forEach(c=>{const o=h('option');o.value=c;dl.append(o)});
 const ld=h('label','',T('Download limit in KB/s (0 = no limit)'));const di=h('input');di.type='number';di.min='0';di.value='0';di.dir='ltr';
 const lu=h('label','',T('Upload limit in KB/s (0 = no limit)'));const ui=h('input');ui.type='number';ui.min='0';ui.value='0';ui.dir='ltr';
 const ls=h('label','',T("Start at (this computer's time). Sail must stay open."));const si=h('input');si.type='datetime-local';si.dir='ltr';
 const cell=(...n)=>{const c=h('div','tr-cell');c.append(...n);return c};const cc=cell(lc,ci,dl);cc.classList.add('wide');const sc=cell(ls,si);sc.classList.add('wide');adv.append(cc,cell(ld,di),cell(lu,ui),sc);b.append(adv);

 const a=h('div','actions');const go=h('button','primary',T('Download'));const vi=bigVideo(info.files);const w=h('button','',T('Watch now'));w.disabled=vi<0;const so=h('button','',T('Stream only (not saved)'));so.disabled=vi<0;const x=h('button','',T('Cancel'));x.onclick=()=>d.close();
 let ok=false;d.addEventListener('close',()=>{if(!ok)call('remove',{Hash:info.hash}).catch(()=>{})},{once:true});go.onclick=async()=>{go.disabled=w.disabled=so.disabled=true;try{await call('add-confirm',{Hash:info.hash,Files:info.files,Dir:inp.value,Name:info.name,Sub:chk['Create a subfolder'].checked,Paused:sm.value==='paused',Force:sm.value==='force',Seq:chk['Download in order (good for watching)'].checked,Keep:chk['Keep the .torrent file'].checked,Cat:ci.value.trim(),Down:Math.max(0,parseInt(di.value)||0),Up:Math.max(0,parseInt(ui.value)||0),At:si.value?Math.floor(new Date(si.value).getTime()/1000):0});ok=true;d.close();refresh()}catch(e){go.disabled=w.disabled=so.disabled=false;toast(SailLocale.errorText(e.message),true);refresh()}};const conf=()=>call('add-confirm',{Hash:info.hash,Files:info.files,Dir:inp.value,Name:info.name,Sub:chk['Create a subfolder'].checked,Paused:false,Seq:true,Keep:chk['Keep the .torrent file'].checked,Cat:ci.value.trim(),Down:Math.max(0,parseInt(di.value)||0),Up:Math.max(0,parseInt(ui.value)||0),At:0});
 w.onclick=async()=>{w.disabled=so.disabled=go.disabled=true;try{ok=true;await conf();await playerDownloadNote();await watchInWindow(info.hash,vi,info.name,b,async()=>{await call('watch',{Hash:info.hash,File:vi,Temp:false,Name:info.name,...await subPart()})});d.close();refresh()}catch(e){ok=true;toast(SailLocale.errorText(e.message),true);d.close();refresh()}};
 so.onclick=async()=>{w.disabled=so.disabled=go.disabled=true;try{await playerDownloadNote();await watchInWindow(info.hash,vi,info.name,b,async()=>{await call('watch',{Hash:info.hash,File:vi,Temp:true,Name:info.name,...await subPart()})});ok=true;d.close();refresh()}catch(e){toast(SailLocale.errorText(e.message),true);w.disabled=so.disabled=go.disabled=false}};
 a.append(go,w,so,x);b.append(a);
 const seen=window.state&&state.state&&state.state.TorrentNoticeSeen;if(!seen){b.append(h('p','meta',T('Torrent downloads share your IP address with other peers. A VPN can help.')));d.addEventListener('close',()=>{if(ok)api('torrent-notice',{}).catch(()=>{})},{once:true})}d.showModal()};
function watchStatus(name,host,hash){
 const ov=h('div','tr-watch');const card=h('div','tr-watch-card');
 const art=h('div','tr-watch-art');const body=h('div','tr-watch-body');
 body.append(h('div','ttl',T('Getting the video ready. The player opens by itself.')),h('div','tr-title',name));
 const line=h('div','meta','');body.append(line);card.append(art,body);ov.append(card);host.append(ov);
 if(hash){let tries=0;const poll=async()=>{if(!ov.isConnected)return;let r;try{r=await call('meta-lookup',{Hash:hash,Name:name})}catch(e){return}
  if(r.pending){if(++tries<60)setTimeout(poll,1000);return}
  if(r.found&&r.meta){const m=r.meta;const wide=m.background||m.poster;if(wide){const img=document.createElement('img');img.alt='';img.onload=()=>card.classList.add('with-art');img.onerror=()=>{img.remove();card.classList.remove('with-art')};img.src=metaImg(wide);art.append(img)}else if(hash){let n=0;const tryFrame=()=>{if(!ov.isConnected)return;const img=document.createElement('img');img.alt='';img.onload=()=>card.classList.add('with-art');img.onerror=()=>{img.remove();card.classList.remove('with-art');if(++n<5)setTimeout(tryFrame,2000)};img.src='meta-frame?hash='+encodeURIComponent(hash);art.append(img)};tryFrame()}if(m.logo){const lg=document.createElement('img');lg.className='tr-watch-logo';lg.alt='';lg.onerror=()=>{lg.style.display='none'};lg.src=metaImg(m.logo);body.prepend(lg)}}};
  setTimeout(poll,400)}
 return {set(t){line.textContent=t},close(){ov.remove()}};
}
// watchLine is the one status line both the window and the fallback card show.
function watchLine(t,fileIdx){
 if(!t)return '';
 // The stream itself says the file is not being seeded; that line replaces the progress line, because progress
 // will not move.
 if(t.streamNote)return t.streamNote;
 if(t.status==='meta')return T('Getting torrent info...');
 if(!t.peers)return T('Connecting to peers...');
 const f=t.files&&t.files[fileIdx];const pct=f&&f.progress?Math.round(f.progress*100):0;
 return T('Downloading the start of the video... {v0}%',{v0:pct});
}
// watchTicker keeps that line current while the video is prepared.
function watchTicker(hash,fileIdx,ws){
 let alive=true;
 const tick=async()=>{if(!alive)return;try{const r=await call('list');const t=(r.torrents||[]).find(x=>x.hash===hash);if(!t)return;const s=watchLine(t,fileIdx);if(s)ws.set(s)}catch(e){}};
 const tm=setInterval(tick,1000);tick();
 return ()=>{alive=false;clearInterval(tm)};
}
// The player is a tab inside Sail. Two tabs: one that carries the build-2 card while the video is prepared, and one
// that holds the player itself. The card tab closes the moment playback starts.
// The card is a window of its own, and the player is a window of its own: build 2's arrangement, which is
// what the user asked for.
async function watchInWindow(hash,fileIdx,name,host,fn){
 let windowed=false;
 try{const r=await call('watch-window',{Hash:hash,File:fileIdx,Name:name});windowed=!!(r&&r.window)}catch(e){windowed=false}
 let ws=null,stop=null;
 if(!windowed){ws=watchStatus(name,host,hash);stop=watchTicker(hash,fileIdx,ws)}
 try{await fn()}
 finally{
  if(stop)stop();
  if(ws)ws.close();
  // A windowed card is not closed here, and the card never closes itself. Sail closes it when the player reports
  // that the video is really playing; until then the card stays up with its loading state.
 }
}
function init(){
 if(typeof auxKind!=='undefined'&&auxKind==='watch'){
  // The status window's own page: the card fills it, and the wide backdrop of the title fills the card.
  (async()=>{
   document.body.classList.add('auxwatch');
   // The card never closes itself. It used to ask Sail whether the player was up and close on that answer, and
   // because the player was already running when the page loaded, the card closed 375 ms after it appeared: that
   // was the flash. Only Sail closes a card, and only when the player reports that the video is really playing.
   const parts=String(auxID||'').split('|');
   const hash=parts[0]||'';const idx=parseInt(parts[1],10);const name=parts.slice(2).join('|');
   const ws=watchStatus(name,document.body,hash);
   watchTicker(hash,isNaN(idx)?-1:idx,ws);
  })();
  return;
 }
 const queue=[];let busy=false;
 const pump=async()=>{if(busy||!queue.length)return;busy=true;const d=queue.shift();const b=el('trAddButton');b.disabled=true;
  // A magnet can take up to 90 seconds before its file list arrives. Count them on screen so the wait is
  // never a frozen message, and so a slow swarm is visible as slow rather than as nothing happening.
  const t0=Date.now();toast(T('Getting torrent info...'));
  const tick=setInterval(()=>{const sec=Math.max(1,Math.round((Date.now()-t0)/1000));toast(T('Getting torrent info...')+' ('+sec+'s)')},1000);
  try{const info=await call('inspect',d);window.torrentsOpenAdd(info);el('trMagnet').value='';await new Promise(r=>el('trAddDialog').addEventListener('close',r,{once:true}))}catch(e){toast(SailLocale.errorText(e.message),true)}finally{clearInterval(tick);b.disabled=false;busy=false;pump()}};
 const inspect=d=>{if(!AUX()&&!window.SAIL_TORRENT_SAMPLE&&typeof state!=='undefined'&&state&&state.desktop){call('add-window',d).then(r=>{if(!r||!r.window)queue.push(d),pump()}).catch(()=>{queue.push(d);pump()});return}queue.push(d);pump()};
 if(AUX()){(async()=>{const box=el('auxContent');// The file list can take up to a minute and a half to arrive. An empty window in that time looks like a
// broken window, so it says what it is waiting for from the first moment and counts the seconds.
const wait=h('p','muted',T('Getting torrent info...'));
const attempt=async()=>{box.replaceChildren(h('h2','',T('Add torrent')),wait);const t1=Date.now();const tick=setInterval(()=>{const n=Math.max(1,Math.round((Date.now()-t1)/1000));wait.textContent=T('Getting torrent info...')+' ('+n+'s)'},1000);
try{for(let i=0;i<50&&!(typeof state!=='undefined'&&state);i++)await new Promise(r=>setTimeout(r,100));try{await refresh()}catch(e){}const p=await call('pending',{Name:auxID});const info=await call('inspect',p);clearInterval(tick);window.torrentsOpenAdd(info)}catch(e){clearInterval(tick);const retry=h('button','primary',T('Resume / retry'));retry.onclick=attempt;box.replaceChildren(h('h2','',T('Add torrent')),h('p','muted',SailLocale.errorText(e.message)),retry)}};attempt();})();return}
 // A dropped .torrent file can wait two seconds; this used to run every 0.7 seconds for the whole session.
 if(!window.SAIL_TORRENT_SAMPLE)setInterval(async()=>{try{const r=await call('inbox');if(r&&r.items&&r.items.length){tab('torrents');r.items.forEach(inspect)}}catch(e){}},2000);
 const addFile=async f=>{if(f.size>10485760){toast(T('Torrent file is too large'),true);return}const buf=new Uint8Array(await f.arrayBuffer());let bin='';for(let i=0;i<buf.length;i+=8192)bin+=String.fromCharCode.apply(null,buf.subarray(i,i+8192));inspect({TorrentB64:btoa(bin)})};
 const onTab=()=>el('torrents').classList.contains('active');const zone=el('trDrop');let depth=0;
 const hasData=e=>e.dataTransfer&&[...e.dataTransfer.types].some(x=>x==='Files'||x==='text/plain'||x==='text/uri-list');
 window.addEventListener('dragenter',e=>{if(!onTab()||!hasData(e))return;e.preventDefault();depth++;zone.classList.add('hot')});
 window.addEventListener('dragover',e=>{if(onTab()&&hasData(e))e.preventDefault()});
 window.addEventListener('dragleave',e=>{if(!onTab())return;depth=Math.max(0,depth-1);if(!depth)zone.classList.remove('hot')});
 window.addEventListener('drop',async e=>{if(!onTab()||!hasData(e))return;e.preventDefault();depth=0;zone.classList.remove('hot');
  for(const f of e.dataTransfer.files)if(/\.torrent$/i.test(f.name))await addFile(f);
  const tx=e.dataTransfer.getData('text/plain')||'';for(const l of tx.split(/\s+/))if(/^magnet:\?/i.test(l))inspect({Magnet:l})});
 window.torrentsDropped=async fl=>{for(const f of fl)await addFile(f)};
 const inspectOld=async d=>{const b=el('trAddButton');b.disabled=true;toast(T('Getting torrent info...'));try{const info=await call('inspect',d);window.torrentsOpenAdd(info);el('trMagnet').value=''}catch(e){toast(SailLocale.errorText(e.message),true)}finally{b.disabled=false}};
 el('trAddButton').onclick=()=>{const v=el('trMagnet').value.trim();if(v)inspect({Magnet:v});else el('trFile').click()};
 el('trFile').multiple=true;el('trFile').onchange=async()=>{const fl=[...el('trFile').files];el('trFile').value='';for(const f of fl)await addFile(f)};
 let tick=0;setInterval(()=>{if(window.SAIL_TORRENT_SAMPLE||AUX())return;tick++;if(el('torrents').classList.contains('active')||tick%2===0)refresh()},2000);
 document.addEventListener('click',()=>{el('trMenu').hidden=true});
 for(const b of document.querySelectorAll('[data-tab="torrents"]'))b.addEventListener('click',refresh);
 // The torrent list is a table in the page itself, so it is marked once here; its rows are replaced on
 // every refresh and the sorter re-applies itself when they change.
 if(el('trRows')&&el('trRows').closest('table'))sortableTable(el('trRows').closest('table'),'torrent-list');
 if(window.SAIL_TORRENT_SAMPLE)refresh();
}
window.torrentsInternals={hist,refresh,render,get list(){return list}};
init();
})();
