// Narrow early handoff for the anonymous folder ZIP endpoint observed in Drive.
// No cookies, headers, account tokens, response bodies, or browser settings used.
const driveRuleID=701001;
async function syncDriveRule(){
 if(!chrome.declarativeNetRequest)return;
 const cfg=await chrome.storage.local.get(['connection','capture','excludedHosts','skipNextCapture']);
 const excluded=SailHostMatch.excluded(cfg.excludedHosts,['storage.googleapis.com','drive.google.com']);
 const enabled=cfg.capture&&cfg.connection&&!excluded&&!cfg.skipNextCapture;
 const rule={id:driveRuleID,priority:1,action:{type:'redirect',redirect:{regexSubstitution:chrome.runtime.getURL('drive-handoff.html')+'#\\0'}},condition:{regexFilter:'^https://storage\\.googleapis\\.com/drive-bulk-export-anonymous/[^#]+$',initiatorDomains:['drive.google.com'],resourceTypes:['main_frame','sub_frame']}};
 await chrome.declarativeNetRequest.updateDynamicRules({removeRuleIds:[driveRuleID],addRules:enabled?[rule]:[]});
}
let driveRuleChain=Promise.resolve();function updateDriveRule(){driveRuleChain=driveRuleChain.then(syncDriveRule).catch(e=>message(st('Cannot connect. Start Sail and paste the new link. ')+e.message));return driveRuleChain}
chrome.storage.onChanged.addListener((changes,area)=>{if(area==='local'&&['connection','capture','excludedHosts','skipNextCapture'].some(k=>changes[k]))updateDriveRule()});updateDriveRule();
async function driveGeneratedPreflight(msg,sender){
 if(sender.id!==chrome.runtime.id||!sender.url?.startsWith(chrome.runtime.getURL('drive-handoff.html')+'#'))throw Error(st('Invalid request.'));
 const u=new URL(msg.url);if(u.origin!=='https://storage.googleapis.com'||!u.pathname.startsWith('/drive-bulk-export-anonymous/')||u.username||u.password)throw Error(st('Unsupported browser download URL.'));
 const cfg=await chrome.storage.local.get(['capture','connection','excludedHosts']);if(!cfg.capture||!cfg.connection)throw Error(st('Pair Sail first.'));
 if(SailHostMatch.excluded(cfg.excludedHosts,['storage.googleapis.com','drive.google.com']))throw Error(st('Not captured: excluded download-source domain '));
 // A deterministic non-secret request ID prevents duplicate jobs if the iframe reloads.
 const digest=await crypto.subtle.digest('SHA-256',new TextEncoder().encode(u.href));
 const requestID='link-drive-'+Array.from(new Uint8Array(digest),v=>v.toString(16).padStart(2,'0')).join('');
 const result=await directLocked(()=>submitDirectIntent(cfg,u,'Drive-download.zip',requestID,''));
 if(result.ok&&sender.tab?.id){chrome.tabs.sendMessage(sender.tab.id,{type:'sail-drive-status',jobID:result.id}).catch(()=>{})}return result;
}
chrome.runtime.onMessage.addListener((msg,sender,respond)=>{if(msg.type!=='drive-generated-preflight')return;driveGeneratedPreflight(msg,sender).then(respond).catch(e=>respond({ok:false,error:e.message}));return true});

chrome.runtime.onMessage.addListener((msg,sender,respond)=>{if(msg.type!=='sail-open-review')return;if(!sender.tab||!sender.url?.startsWith('https://drive.google.com/'))return;chrome.storage.local.get('connection').then(async c=>{const s=await api(c.connection,'state'),j=(s.state.Jobs||[]).find(j=>j.ID===msg.id);if(!j||j.Status!=='pending')throw Error(st('Invalid request.'));if(s.desktop)await api(c.connection,'review-window',{ID:j.ID});else await chrome.tabs.create({url:c.connection+'#preflight='+j.ID})}).then(()=>respond({ok:true})).catch(e=>respond({ok:false,error:e.message}));return true});

chrome.runtime.onMessage.addListener((msg,sender,respond)=>{if(msg.type!=='sail-drive-job-status')return;if(!sender.tab||!sender.url?.startsWith('https://drive.google.com/'))return;chrome.storage.local.get('connection').then(async c=>{const s=await api(c.connection,'state'),j=(s.state.Jobs||[]).find(j=>j.ID===msg.id);if(!j)throw Error();return {ok:true,job:{Status:j.Status,Error:j.Error}}}).then(respond).catch(()=>respond({ok:false}));return true});
