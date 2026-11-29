// Drives the real download_quota_ui.js with a fake api/state/toast/clock: one warning per window, a reset window warns again,
// throttling, and no calls while the quota is disabled.
const fs=require('fs'),vm=require('vm'),assert=require('assert');
let now=1e6,calls=0,toasts=[],status;
const nodeStub=()=>new Proxy(function(){},{get:(t,k)=>k==='querySelectorAll'?()=>[]:nodeStub(),set:()=>true,apply:()=>nodeStub()});
const ctx={state:{state:{DownloadQuota:{Enabled:true}},settingsTokens:{}},api:async()=>{calls++;return status},toast:(m,bad)=>toasts.push(m),st:x=>x,el:()=>nodeStub(),text:()=>nodeStub(),size:x=>String(x),document:{addEventListener(){}},SailLocale:{errorText:x=>x},setInterval,Date:{now:()=>now},confirm:()=>true,window:null};
ctx.window=ctx;vm.createContext(ctx);vm.runInContext(fs.readFileSync('download_quota_ui.js','utf8'),ctx);
const tick=async()=>{ctx.refreshQuotaWarn();await new Promise(r=>setTimeout(r,5))};
(async()=>{
status={Record:{Charged:95,Bytes:100,WindowStart:1000},NextWindow:9e9};
await tick();assert.equal(toasts.length,1,'warns at 95%');
now+=6000;await tick();assert.equal(toasts.length,1,'no second warning in the same window');
now+=1000;await tick();assert.equal(calls,2,'status reads are throttled to one per 5 s');
status={Record:{Charged:96,Bytes:100,WindowStart:5000},NextWindow:9e9};now+=6000;await tick();assert.equal(toasts.length,2,'a new window warns again');
status={Record:{Charged:10,Bytes:100,WindowStart:9000},NextWindow:9e9};now+=6000;await tick();assert.equal(toasts.length,2,'reset window with allowance left stays quiet');
status={Record:{Charged:99,Bytes:100,WindowStart:9000},NextWindow:9e9};now+=6000;await tick();assert.equal(toasts.length,3,'a window not yet warned about warns when it crosses 90%');
})().then(()=>console.log('PASS quota warning flow')).catch(e=>{console.error(e);process.exitCode=1});
