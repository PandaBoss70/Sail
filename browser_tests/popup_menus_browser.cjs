// Real-browser regression for the popup right-click menu toggles. Needs Google Chrome (>=137, headless=new)
// and playwright-core. Not run by `go test`. Usage: node browser_tests/popup_menus_browser.cjs
// env: CHROME=/usr/bin/google-chrome PLAYWRIGHT_CORE=/path/to/playwright-core EXT=/path/to/extension
const assert=require('assert'),cpm=require('child_process'),fs=require('fs'),path=require('path');
const{chromium}=require(process.env.PLAYWRIGHT_CORE||'playwright-core');
const chrome=process.env.CHROME||'/usr/bin/google-chrome',ext=path.resolve(process.env.EXT||path.join(__dirname,'../extension')),prof='/tmp/sail-popup-menus-profile';
(async()=>{fs.rmSync(prof,{recursive:true,force:true});
const proc=cpm.spawn(chrome,['--headless=new','--no-sandbox','--remote-debugging-port=9334','--enable-unsafe-extension-debugging','--user-data-dir='+prof,'about:blank'],{stdio:'ignore'});
try{await new Promise(r=>setTimeout(r,2500));const b=await chromium.connectOverCDP('http://127.0.0.1:9334');
const s=await b.newBrowserCDPSession();const{id}=await s.send('Extensions.loadUnpacked',{path:ext});const ctx=b.contexts()[0];
const w=await ctx.newPage();await w.goto('chrome-extension://'+id+'/popup.html');
let sw;for(let i=0;i<30&&!sw;i++){sw=ctx.serviceWorkers().find(x=>x.url().includes(id));if(!sw)await new Promise(r=>setTimeout(r,300))}assert(sw,'service worker');
const ev=e=>sw.evaluate(x=>eval(x),e);
await ev(`globalThis.__c=[];const o=chrome.contextMenus.create.bind(chrome.contextMenus);chrome.contextMenus.create=(v,cb)=>{__c.push(v.id);return o(v,cb)};1`);
const p=w;
for(const k of ['#menuLink','#menuLinks','#menuVideo'])assert(await p.isChecked(k),'default shown '+k);
// save: hide one item
await p.uncheck('#menuLinks');await ev('__c.length=0;1');await p.click('#save');await p.waitForTimeout(1500);
assert.deepStrictEqual(JSON.parse(await ev(`chrome.storage.local.get('hiddenMenus').then(x=>JSON.stringify(x.hiddenMenus))`)),['links']);
assert.deepStrictEqual(JSON.parse(await ev('JSON.stringify(__c)')).sort(),['sail-link-review','sail-page-video']);
await p.reload();await p.waitForTimeout(500);assert(!await p.isChecked('#menuLinks')&&await p.isChecked('#menuLink'));
// conflict: another window changes the value after this popup loaded
await p.uncheck('#menuVideo');await ev(`chrome.storage.local.set({hiddenMenus:['link']})`);await p.click('#save');await p.waitForTimeout(1200);
const st=await p.textContent('#status');assert(/another window/i.test(st),'conflict message, got: '+st);
assert.deepStrictEqual(JSON.parse(await ev(`chrome.storage.local.get('hiddenMenus').then(x=>JSON.stringify(x.hiddenMenus))`)),['link'],'conflicting save must not overwrite');
// default re-checks all
await p.reload();await p.waitForTimeout(500);await p.click('#popupDefault');
for(const k of ['#menuLink','#menuLinks','#menuVideo'])assert(await p.isChecked(k),'default re-checks '+k);
// skip keys: default all four checked; uncheck all but Alt, save, stored
await p.reload();await p.waitForTimeout(500);for(const k of ['#keyCtrl','#keyShift','#keyAlt','#keyMeta'])assert(await p.isChecked(k),'default key '+k);
for(const k of ['#keyCtrl','#keyShift','#keyMeta'])await p.uncheck(k);await p.click('#save');await p.waitForTimeout(1200);
assert.deepStrictEqual(JSON.parse(await ev(`chrome.storage.local.get('preventKeys').then(x=>JSON.stringify(x.preventKeys))`)),['alt']);
await p.reload();await p.waitForTimeout(500);assert(await p.isChecked('#keyAlt')&&!await p.isChecked('#keyCtrl'));
// real click: content script skips capture only for the chosen key
const http=require('http');globalThis.srv=http.createServer((q,r)=>{r.setHeader('content-type','text/html');r.end('<a id=a href="/f.zip">f</a><script>document.addEventListener("click",e=>{window.__dp=e.defaultPrevented;e.preventDefault()})</script>')}).listen(0);
const port=globalThis.srv.address().port;
await ev(`chrome.storage.local.set({capture:true,connection:'http://127.0.0.1:1/'+'a'.repeat(48)+'/',preventKeys:['alt']})`);
const cp=await ctx.newPage();await cp.goto('http://127.0.0.1:'+port+'/');await cp.waitForTimeout(1000);
// captured = the content script stopped the event before the page's own listener ran (__dp stays null); skipped = the page listener saw an unprevented click (false)
const click=async mods=>{await cp.evaluate(()=>{window.__dp=null});await cp.click('#a',{modifiers:mods});return cp.evaluate(()=>window.__dp)};
assert.strictEqual(await click([]),null,'plain click is captured');
assert.strictEqual(await click(['Alt']),false,'Alt skips capture');
assert.strictEqual(await click(['Control']),null,'Ctrl no longer skips when only Alt is chosen');
await ev(`chrome.storage.local.set({preventKeys:['ctrl','shift','alt','meta']})`);await cp.waitForTimeout(500);
assert.strictEqual(await click(['Control']),false,'default keys: Ctrl skips');
await ev(`chrome.storage.local.remove('preventKeys')`);await cp.waitForTimeout(500);
assert.strictEqual(await click(['Shift']),false,'missing setting keeps original behaviour');
console.log('PASS popup menu toggles: save, menu rebuild, reload, conflict refusal, default, skip keys');
await b.close()}finally{proc.kill();globalThis.srv&&globalThis.srv.close()}})().catch(e=>{console.error(e);process.exitCode=1});
