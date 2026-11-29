// Tab-scoped, short-lived passive media discovery. No cookies, request bodies,
// stored browsing history or automatic playback/download.
const MEDIA_TTL=10*60*1000,MEDIA_KEY='mediaCapture';
let mediaChain=Promise.resolve();
function mediaSerial(fn){mediaChain=mediaChain.then(fn).catch(()=>{});return mediaChain}
function mediaKind(url,mime){let p;try{const u=new URL(url);if(!['http:','https:'].includes(u.protocol)||u.username||u.password)return '';p=u.pathname.toLowerCase()}catch{return ''}mime=(mime||'').split(';')[0].trim().toLowerCase();if(/\.m3u8$/.test(p)||['application/vnd.apple.mpegurl','application/x-mpegurl','audio/mpegurl'].includes(mime))return 'HLS manifest';if(/\.mpd$/.test(p)||mime==='application/dash+xml')return 'DASH manifest';if(/\.(ts|m4s|cmfv|cmfa)$/.test(p)||mime==='video/mp2t')return '';if(/\.(mp4|webm|mkv|mov|mp3|m4a|aac|ogg|opus)$/.test(p)||/^(video|audio)\//.test(mime))return 'Media file';return ''}
async function mediaRecords(){const raw=(await chrome.storage.session.get(MEDIA_KEY))[MEDIA_KEY];const all=raw?.tabID!=null?{[raw.tabID]:raw}:raw||{};let changed=false;for(const [id,s]of Object.entries(all))if(s.expires<=Date.now()){await chrome.storage.session.set({['mediaStopped-'+id]:true});delete all[id];changed=true}if(changed)await chrome.storage.session.set({[MEDIA_KEY]:all});return all}
async function mediaState(tabID){const all=await mediaRecords();return all[tabID]||null}
async function saveMedia(s){const all=await mediaRecords();if(!all[s.tabID]&&Object.keys(all).length>=20){const oldest=Object.values(all).sort((a,b)=>a.expires-b.expires)[0];delete all[oldest.tabID]}all[s.tabID]=s;await chrome.storage.session.set({[MEDIA_KEY]:all})}
async function clearMedia(tabID){const all=await mediaRecords();delete all[tabID];await chrome.storage.session.set({[MEDIA_KEY]:all})}
async function scanExisting(s){s.scanID=crypto.randomUUID();s.lastScan=Date.now();await saveMedia(s);chrome.tabs.sendMessage(s.tabID,{type:'sail-scan-existing-media',scanID:s.scanID},()=>{void chrome.runtime.lastError})}
async function mediaCommand(msg,sender){
 if(sender.url!==chrome.runtime.getURL('popup.html'))throw Error('Use the extension popup for capture controls.');
 const tabID=Number(msg.tabID);if(!Number.isSafeInteger(tabID)||tabID<0)throw Error('Open a public video page first.');
 if(msg.type==='media-arm'){const tab=await chrome.tabs.get(tabID);if(!tab||!/^https?:/.test(tab.url||''))throw Error('Open a public video page first.');const cfg=await chrome.storage.local.get(['excludedHosts']);const host=new URL(tab.url).hostname;if(SailHostMatch.excluded(cfg.excludedHosts,host)||SailHostMatch.excludedUrl(cfg.excludedHosts,tab.url))throw Error('Not captured: excluded download-source domain ');await chrome.storage.session.remove('mediaStopped-'+tabID);await scanExisting({tabID,expires:Date.now()+MEDIA_TTL,items:[]});return{ok:true}}
 if(msg.type==='media-stop'){await clearMedia(tabID);await chrome.storage.session.set({['mediaStopped-'+tabID]:true});return{ok:true}}
 let state=await mediaState(tabID);
 if(state){const cfg=await chrome.storage.local.get(['excludedHosts']);const tab=await chrome.tabs.get(tabID);const host=new URL(tab.url).hostname;if(SailHostMatch.excluded(cfg.excludedHosts,host)||SailHostMatch.excludedUrl(cfg.excludedHosts,tab.url)){await clearMedia(tabID);state=null}else{state.items=state.items.filter(i=>{const hst=new URL(i.url).hostname;return !SailHostMatch.excluded(cfg.excludedHosts,hst)&&!SailHostMatch.excludedUrl(cfg.excludedHosts,i.url)});await saveMedia(state)}}
 if(msg.type==='media-list')return{ok:true,state};
 if(msg.type==='media-rescan'){if(!state)throw Error('Start capture on this tab first.');await scanExisting(state);return{ok:true}}
 if(msg.type==='media-open'){if(!state)throw Error('Capture expired or page changed. Start again.');const item=state.items.find(x=>x.id===msg.id);if(!item)throw Error('Candidate expired.');const s=await chrome.storage.local.get('connection');if(!s.connection)throw Error('Connect Sail first.');const tab=await chrome.tabs.get(tabID);await openSailVideo(s.connection,item.url,(tab.title||'').slice(0,200));return{ok:true}}
 throw Error('Unknown capture action')
}
async function autoPlaying(msg,sender){
 const id=sender.tab?.id;if(!Number.isSafeInteger(id)||!/^https?:/.test(sender.url||''))return;
 const cfg=await chrome.storage.local.get(['capture','connection','excludedHosts','autoMedia']);if(!cfg.autoMedia||!cfg.connection)return;
 const u=new URL(sender.url);let top;try{top=new URL(sender.tab.url||sender.url)}catch{return};if(SailHostMatch.excluded(cfg.excludedHosts,[u.hostname,top.hostname])||SailHostMatch.excludedUrl(cfg.excludedHosts,u.href)||SailHostMatch.excludedUrl(cfg.excludedHosts,top.href))return;
 if((await chrome.storage.session.get('mediaStopped-'+id))['mediaStopped-'+id])return;
 let s=await mediaState(id);if(!s){if((await chrome.storage.session.get('mediaStopped-'+id))['mediaStopped-'+id])return;s={tabID:id,expires:Date.now()+MEDIA_TTL,items:[],automatic:true,origin:u.hostname};await scanExisting(s)}else if(Date.now()-(s.lastScan||0)>1000){s.lastScan=Date.now();await scanExisting(s)}
}
chrome.runtime.onMessage.addListener((msg,sender,respond)=>{
 if(msg.type==='sail-media-playing'){mediaSerial(()=>autoPlaying(msg,sender));return}
 if(msg.type==='media-discovered'){mediaSerial(async()=>{const s=await mediaState(sender.tab?.id);if(!s||msg.scanID!==s.scanID)return;const cfg=await chrome.storage.local.get(['autoMedia','excludedHosts']);if(s.automatic&&!cfg.autoMedia)return;const top=sender.tab?.url;const frame=sender.url;for(const raw of [top,frame])if(raw){try{const host=new URL(raw).hostname;if(SailHostMatch.excluded(cfg.excludedHosts,host)||SailHostMatch.excludedUrl(cfg.excludedHosts,raw))return}catch{return}}for(const item of(Array.isArray(msg.items)?msg.items:[]).slice(0,30)){let u;try{u=new URL(item.url)}catch{continue}if(SailHostMatch.excluded(cfg.excludedHosts,u.hostname)||SailHostMatch.excludedUrl(cfg.excludedHosts,u.href))continue;if(!['http:','https:'].includes(u.protocol)||u.username||u.password||s.items.length>=30||s.items.some(i=>i.url===u.href))continue;const kind=mediaKind(u.href,'')||(item.kind==='Existing media source'?'Existing media source':'');if(!kind)continue;s.items.push({id:crypto.randomUUID(),url:u.href,kind,label:u.hostname,seen:Date.now(),discovered:true})}await saveMedia(s)});return}
 if(!String(msg.type||'').startsWith('media-'))return;
 mediaSerial(()=>mediaCommand(msg,sender).then(respond).catch(e=>respond({ok:false,error:e.message})));return true
});
chrome.webRequest.onResponseStarted.addListener(d=>{mediaSerial(async()=>{const s=await mediaState(d.tabId);if(!s||d.statusCode<200||d.statusCode>=300)return;const cfg=await chrome.storage.local.get(['autoMedia','excludedHosts']);if(s.automatic&&!cfg.autoMedia)return;let tab;try{tab=await chrome.tabs.get(d.tabId)}catch{return};const th=new URL(tab.url).hostname;if(SailHostMatch.excluded(cfg.excludedHosts,th)||SailHostMatch.excludedUrl(cfg.excludedHosts,tab.url))return;if(d.initiator){try{const ih=new URL(d.initiator).hostname;if(SailHostMatch.excluded(cfg.excludedHosts,ih))return}catch{return}}const host=new URL(d.url).hostname;if(SailHostMatch.excluded(cfg.excludedHosts,host)||SailHostMatch.excludedUrl(cfg.excludedHosts,d.url))return;const mime=(d.responseHeaders||[]).find(h=>h.name.toLowerCase()==='content-type')?.value||'';const kind=mediaKind(d.url,mime);if(!kind||s.items.some(i=>i.url===d.url)||s.items.length>=30)return;const u=new URL(d.url);s.items.push({id:crypto.randomUUID(),url:d.url,kind,label:u.hostname,seen:Date.now()});await saveMedia(s)})},{urls:['http://*/*','https://*/*']},['responseHeaders']);
chrome.tabs.onUpdated.addListener((id,change)=>{if(change.status==='loading')mediaSerial(async()=>{await clearMedia(id);await chrome.storage.session.remove('mediaStopped-'+id)})});
chrome.tabs.onRemoved.addListener(id=>mediaSerial(async()=>{await clearMedia(id);await chrome.storage.session.remove('mediaStopped-'+id)}));
chrome.alarms.create('sail-media-expire',{periodInMinutes:1});chrome.alarms.onAlarm.addListener(a=>{if(a.name==='sail-media-expire')mediaSerial(mediaRecords)});
// Opting out clears automatically collected candidates, not an explicitly
// started manual scan in another tab.
chrome.storage.onChanged.addListener((changes,area)=>{if(area==='local'&&changes.autoMedia?.newValue===false)mediaSerial(async()=>{const all=await mediaRecords();for(const [id,s]of Object.entries(all))if(s.automatic)delete all[id];await chrome.storage.session.set({[MEDIA_KEY]:all})})});
