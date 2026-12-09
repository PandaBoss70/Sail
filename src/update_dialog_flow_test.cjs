// Drives the real UI (ui.html + app.js served by a Linux build) in headless Chrome with a stubbed update API.
// usage: node update_dialog_flow_test.cjs /path/to/linux-sail-binary [screenshot-dir]
const {spawn}=require('child_process');const fs=require('fs');const os=require('os');const path=require('path');
const bin=process.argv[2],shots=process.argv[3]||os.tmpdir();
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
let fails=0;const ok=(c,m)=>{console.log((c?'PASS ':'FAIL ')+m);if(!c)fails++};
(async()=>{
 const home=fs.mkdtempSync(path.join(os.tmpdir(),'sailflow-'));
 const app=spawn(bin,[],{env:{...process.env,HOME:home,SAIL_NO_BROWSER:'1'}});
 let out='';app.stdout.on('data',d=>out+=d);app.stderr.on('data',d=>out+=d);
 for(let i=0;i<60&&!/http:\/\/127\.0\.0\.1:\d+\/\S+\//.test(out);i++)await sleep(200);
 const url=out.match(/http:\/\/127\.0\.0\.1:\d+\/\S+\//)[0];
 const port=9400+Math.floor(Math.random()*300);
 const ch=spawn('google-chrome',['--headless=new','--no-sandbox','--disable-gpu','--remote-debugging-port='+port,'--window-size=1100,800','--user-data-dir='+path.join(home,'chrome'),'about:blank'],{stdio:'ignore'});
 let tabs;for(let i=0;i<60;i++){try{tabs=await (await fetch('http://127.0.0.1:'+port+'/json')).json();if(tabs.length)break}catch{}await sleep(200)}
 const ws=new WebSocket(tabs.find(t=>t.type==='page').webSocketDebuggerUrl);await new Promise(r=>ws.onopen=r);
 let id=0;const pend={};ws.onmessage=m=>{const d=JSON.parse(m.data);if(pend[d.id])pend[d.id](d)};
 const send=(method,params={})=>new Promise(r=>{const i=++id;pend[i]=r;ws.send(JSON.stringify({id:i,method,params}))});
 const ev=async e=>{const r=await send('Runtime.evaluate',{expression:e,awaitPromise:true,returnByValue:true});if(r.result&&r.result.exceptionDetails)return 'EXC:'+JSON.stringify(r.result.exceptionDetails.exception&&r.result.exceptionDetails.exception.description);return r.result&&r.result.result&&r.result.result.value};
 const shot=async n=>{const s=await send('Page.captureScreenshot',{format:'png'});fs.writeFileSync(path.join(shots,n),Buffer.from(s.result.data,'base64'))};
 await send('Page.enable');
 // Stub installed right after load, before the 6 s startup timer fires.
 const stub=(outcome)=>`(()=>{if(window.__calls&&window.__real){window.__calls=[]}window.__calls=[];const real=window.api;window.__real=window.__real||real;window.api=async(a,b)=>{window.__calls.push(a+':'+JSON.stringify(b));if(a==='sail-update'&&b.Action==='check')return {started:true};if(a==='sail-update'&&b.Action==='check-result')return {running:false,result:${outcome==='newer'?`{outcome:'newer',newer:true,current:'0.8.1 Beta build 5',latest:{tag:'v0.8.1-beta.7',version:'0.8.1 Beta build 7',size:6779198,notes:'Fixed: the update dialog appears at startup again and Cancel closes it.'}}`:`{outcome:'current',newer:false,current:'0.8.1 Beta build 5'}`}};if(a==='sail-update'&&b.Action==='cancel')return {};if(a==='sail-update'&&b.Action==='download')return {};if(a==='sail-update'&&b.Action==='status')return {total:6779198,done:1000000,running:true};if(a==='auto-update-check')return {};return window.__real(a,b)};return 1})()`;
 const load=async()=>{await send('Page.navigate',{url});for(let i=0;i<100;i++){await sleep(50);if(await ev(`document.readyState!=='loading'&&typeof api==='function'&&typeof updateAutoCheck==='function'&&!window.__calls`)===true)break}};
 // A new window starts with empty sessionStorage, which is what a fresh start of Sail gives the page. A plain reload
 // of the same window keeps it: that is the case where the popup must stay away.
 const restart=async()=>{await ev('sessionStorage.clear()');await load()};
 const errs=[];
 await send('Page.navigate',{url});await sleep(2000);await ev(`api('auto-update-check',{NoAutoUpdateCheck:false})`); // start from the default: check on
 // 1 startup check, newer -> dialog appears by itself
 await load();await ev(stub('newer'));await sleep(7500);
 ok(await ev(`el('updateDialog').open`)===true,'startup: dialog opens by itself for a newer version');
 ok((await ev(`window.__calls.join('|')`)).includes('"Auto":true'),'startup: check sent with Auto:true');
 await shot('startup_dialog_open.png');
 // 2 Cancel closes it
 await ev(`el('updateDialogCancel').click()`);await sleep(400);
 ok(await ev(`el('updateDialog').open`)===false,'Cancel closes the dialog (offer)');
 await shot('startup_dialog_after_cancel.png');
 // 3 the same run must not offer it again, even when the page is loaded again
 await load();await ev(stub('newer'));await sleep(7500);
 ok(await ev(`el('updateDialog').open`)===false,'same run after a page load: no second popup');
 ok(!(await ev(`window.__calls.join('|')`)).includes('"Auto":true'),'same run after a page load: no second automatic check');
 await shot('same_run_after_page_load.png');
 // 4 a manual check still shows the result when the user asks for it
 await ev(`el('updateCheck').click()`);await sleep(1500);
 ok(await ev(`el('updateDialog').open`)===true,'same run: a manual check still shows the result');
 await ev(`el('updateDialogCancel').click()`);await sleep(400);
 // 5 comes back at the next start of Sail
 await restart();await ev(stub('newer'));await sleep(7500);
 ok(await ev(`el('updateDialog').open`)===true,'next start: dialog shows again');
 // 6 Cancel while downloading closes and cancels
 await ev(`el('updateDialogGo').click()`);await sleep(600);
 ok(await ev(`updateDialogMode`)==='downloading','Download and install moves to downloading');
 await shot('dialog_downloading.png');
 await ev(`el('updateDialogCancel').click()`);await sleep(600);
 ok(await ev(`el('updateDialog').open`)===false,'Cancel closes the dialog (downloading)');
 ok((await ev(`window.__calls.join('|')`)).includes('"Action":"cancel"'),'Cancel while downloading sends the cancel request');
 // 7 current -> no dialog
 await restart();await ev(stub('current'));await sleep(7500);
 ok(await ev(`el('updateDialog').open`)===false,'startup: no dialog when up to date');
 // 8 checkbox saves and the server then skips the startup check
 await ev(`window.__real('auto-update-check',{NoAutoUpdateCheck:true})`);
 await restart();await ev(stub('newer'));await sleep(7500);
 ok(await ev(`el('autoUpdateCheck').checked`)===false,'checkbox shows the saved off state');
 ok(!(await ev(`window.__calls.join('|')`)).includes('Auto'),'setting off: no startup check is sent');
 ok(await ev(`el('updateDialog').open`)===false,'setting off: no dialog');
 await ev(`el('autoUpdateCheck').checked=true;el('autoUpdateCheck').dispatchEvent(new Event('change'))`);await sleep(500);
 ok((await ev(`window.__calls.join('|')`)).includes('auto-update-check:{"NoAutoUpdateCheck":false}'),'checkbox change sends the setting');
 await ev(`window.__real('auto-update-check',{NoAutoUpdateCheck:false})`);
 ch.kill();app.kill();
 console.log(fails?('FAILED '+fails):'ALL PASSED');process.exit(fails?1:0)})();
