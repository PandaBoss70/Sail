// Explicit browser menu actions never start transfers. Automatic takeover policy
// is intentionally separate from a user selecting a manual review command.
let menuRebuildChain=Promise.resolve();
function menuCall(method,value){return new Promise((resolve,reject)=>{const callback=()=>{const e=chrome.runtime.lastError;if(e)reject(Error(e.message));else resolve()};if(value===undefined)chrome.contextMenus[method](callback);else chrome.contextMenus[method](value,callback)})}
function rebuildSailMenus(){const run=menuRebuildChain.then(async()=>{
 const hidden=(await chrome.storage.local.get('hiddenMenus')).hiddenMenus;const off=Array.isArray(hidden)?hidden:[];
 await menuCall('removeAll');
 if(!off.includes('link'))await menuCall('create',{id:'sail-link-review',title:SailLocale.message(st('Send link to Sail for review')),contexts:['link'],targetUrlPatterns:['http://*/*','https://*/*']});
 if(!off.includes('links'))await menuCall('create',{id:'sail-page-links',title:SailLocale.message(st('Collect page links in Sail')),contexts:['page']});
 if(!off.includes('video'))await menuCall('create',{id:'sail-page-video',title:SailLocale.message(st('Review page video formats in Sail')),contexts:['page','video','audio']});
});menuRebuildChain=run.catch(()=>{});return run}
function handleSailMenu(info,tab){
 if(!tab||!/^https?:/.test(tab.url||''))return;
 const action=async()=>{
  if(info.menuItemId==='sail-page-links'){await chrome.tabs.create({url:chrome.runtime.getURL('grabber.html')+'#'+tab.id});return}
  const cfg=await chrome.storage.local.get('connection');if(!cfg.connection)throw Error(st('Pair Sail first.'));
  if(info.menuItemId==='sail-page-video'){await openSailVideo(cfg.connection,tab.url,tab.title||'');return}
  if(info.menuItemId==='sail-link-review'){
   const u=new URL(info.linkUrl);if(!['http:','https:'].includes(u.protocol)||u.username||u.password)throw Error(st('Not a supported direct link.'));
   const answer=await directLocked(()=>submitDirectIntent(cfg,u,'','link-'+crypto.randomUUID(),tab.url,!!tab.incognito));
   if(!answer.ok&&!answer.pending)throw Error(st('Could not open Sail'));
  }
 };
 return action().catch(e=>message(e.message));
}
chrome.contextMenus.onClicked.addListener(handleSailMenu);
chrome.runtime.onInstalled.addListener(()=>rebuildSailMenus().catch(e=>SailLocale.report('menu', e)));
chrome.storage.onChanged.addListener((c,area)=>{if(area==='local'&&c.hiddenMenus)rebuildSailMenus().catch(e=>SailLocale.report('menu', e))});
chrome.storage.onChanged.addListener(c=>{if(c.sailLanguage)SailLocale.load(c.sailLanguage.newValue).then(rebuildSailMenus).catch(e=>SailLocale.report('menu language change',e))});
SailLocale.sync().then(rebuildSailMenus).catch(e=>SailLocale.report('menu build',e));
