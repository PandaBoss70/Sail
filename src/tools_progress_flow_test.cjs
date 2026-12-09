// Drives the real UI in headless Chrome with a stubbed tools API: the tools banner must show an overall bar with percent and MB,
// and one line per tool (done / downloading with % / waiting), with ffprobe following FFmpeg.
// usage: node tools_progress_flow_test.cjs /path/to/linux-sail-binary [screenshot-dir]
const {spawn}=require('child_process');const fs=require('fs');const os=require('os');const path=require('path');
const bin=process.argv[2],shots=process.argv[3]||os.tmpdir();
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
let fails=0;const ok=(c,m)=>{console.log((c?'PASS ':'FAIL ')+m);if(!c)fails++};
(async()=>{
 const home=fs.mkdtempSync(path.join(os.tmpdir(),'sailtp-'));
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
 const ev=async e=>{const r=await send('Runtime.evaluate',{expression:e,awaitPromise:true,returnByValue:true});return r.result&&r.result.result&&r.result.result.value};
 const shot=async n=>{const s=await send('Page.captureScreenshot',{format:'png'});fs.writeFileSync(path.join(shots,n),Buffer.from(s.result.data,'base64'))};
 await send('Page.enable');await send('Emulation.setDeviceMetricsOverride',{width:1100,height:800,deviceScaleFactor:1,mobile:false});
 await send('Page.navigate',{url});for(let i=0;i<100;i++){await sleep(50);if(await ev(`typeof toolsLaunchCheck==='function'&&typeof api==='function'&&!!state&&!!state.state`)===true)break}
 await sleep(1500);
 const MB=1048576;
 await ev(`(()=>{const real=window.api;window.__phase=0;window.__finish=null;
  const row=(i,n,s,d,t)=>({id:i,name:n,state:s,done:d*${MB},total:t*${MB}});
  window.__views=[
   {active:true,done:0,total:136*${MB},tools:[row('yt-dlp','yt-dlp','waiting',0,18),row('deno','Deno','waiting',0,38),row('ffmpeg','FFmpeg','waiting',0,80),row('ffprobe','ffprobe','waiting',0,0)]},
   {active:true,done:33*${MB},total:136*${MB},tools:[row('yt-dlp','yt-dlp','done',18,18),row('deno','Deno','downloading',15,38),row('ffmpeg','FFmpeg','waiting',0,80),row('ffprobe','ffprobe','waiting',0,0)]},
   {active:true,done:106*${MB},total:136*${MB},tools:[row('yt-dlp','yt-dlp','done',18,18),row('deno','Deno','done',38,38),row('ffmpeg','FFmpeg','downloading',50,80),row('ffprobe','ffprobe','downloading',0,0)]},
   {active:false,done:136*${MB},total:136*${MB},tools:[row('yt-dlp','yt-dlp','done',18,18),row('deno','Deno','done',38,38),row('ffmpeg','FFmpeg','done',80,80),row('ffprobe','ffprobe','done',0,0)]}];
  window.api=async(a,b)=>{
   if(a==='tools'){
    if(b.Action==='status')return {supported:true,platform:'windows/amd64',selection:{},selectionToken:'t',tools:[{ID:'yt-dlp',Name:'yt-dlp',Error:'Not installed'},{ID:'deno',Name:'Deno',Error:'Not installed'},{ID:'ffmpeg',Name:'FFmpeg',Error:'Not installed'},{ID:'ffprobe',Name:'ffprobe',Error:'Not installed'}]};
    if(b.Action==='releases')return {started:true};if(b.Action==='releases-result')return {running:false,releases:[{Version:'v1'}]};
    if(b.Action==='progress')return window.__views[window.__phase];
    if(b.Action==='apply'){window.__applies++;return new Promise((r,j)=>{window.__finish=r;window.__fail=j})}
   }
   return real(a,b)};return 1})()`);
 await ev(`window.__applies=0;toolsLaunchCheck()`);await sleep(1300);
 ok(await ev(`window.__applies===1`),'the first start check starts the download by itself, no button pressed');
 const t0=await ev(`el('toolsBanner').innerText`);
 ok(/Setting up the video and audio tools\. This happens once\./.test(t0)&&/Keep Sail open/.test(t0)&&!/Sail needs some tools/.test(t0),'short banner: what is happening, once, keep Sail open, no repeated paragraph');
 let t=await ev(`el('toolsBanner').innerText`);
 ok(/Overall progress 0%/.test(t)&&/136\.0 MB/.test(t),'start: overall 0% of 136.0 MB');
 ok((await ev(`[...el('toolsBanner').querySelectorAll('.tp-state')].map(x=>x.textContent).join(',')`))==='Waiting,Waiting,Waiting,Waiting','start: all four tools waiting');
 ok(await ev(`[...el('toolsBanner').querySelectorAll('button')].every(b=>b.disabled)`),'buttons stay disabled while installing');
 await shot('tools-progress-1-start.png');
 await ev(`window.__phase=1`);await sleep(1300);
 t=await ev(`el('toolsBanner').innerText`);
 ok(/Overall progress 24%/.test(t)&&/33\.0 of 136\.0 MB, 103\.0 MB left/.test(t),'mid: 24%, 33.0 of 136.0 MB, 103.0 MB left');
 ok((await ev(`[...el('toolsBanner').querySelectorAll('.tp-state')].map(x=>x.textContent).join(',')`))==='Done,Downloading 39%,Waiting,Waiting','mid: yt-dlp done, Deno 39%, FFmpeg and ffprobe waiting');
 ok((await ev(`el('toolsBanner').querySelector('.fill').style.width`))==='24%','mid: bar is 24% wide');
 await shot('tools-progress-2-mid.png');
 await ev(`window.__phase=2`);await sleep(1300);
 t=await ev(`el('toolsBanner').innerText`);
 ok((await ev(`[...el('toolsBanner').querySelectorAll('.tp-state')].map(x=>x.textContent).join(',')`))==='Done,Done,Downloading 62%,Downloading 62%','late: FFmpeg and ffprobe both 62%');
 ok(/Overall progress 77%/.test(t),'late: overall 77%');
 await shot('tools-progress-3-late.png');
 // failure: clear message, Try again, no loop
 await ev(`window.__fail(new Error('dial tcp: no such host'))`);await sleep(1500);
 t=await ev(`el('toolsBanner').innerText`);
 ok(/could not be downloaded/.test(t)&&/Check your internet connection/.test(t),'failure shows a clear message and the internet hint');
 ok(await ev(`[...el('toolsBanner').querySelectorAll('button')].some(b=>b.textContent==='Try again'&&!b.disabled)`),'failure offers an enabled Try again');
 ok(await ev(`window.__applies===1&&!el('toolsBanner').querySelector('.tools-progress')`),'no automatic second attempt after a failure');
 await shot('tools-progress-4-failed.png');
 await ev(`window.__phase=0;[...el('toolsBanner').querySelectorAll('button')].find(b=>b.textContent==='Try again').click()`);await sleep(1000);
 ok(await ev(`window.__applies===2`),'Try again starts one new attempt');
 await ev(`window.__phase=3;window.__finish({ok:true})`);await sleep(1500);
 ok(await ev(`!el('toolsBanner').querySelector('.tools-progress')`),'progress panel is gone after the install ends');
 // with the switch on, pressing Check tools again with missing tools repairs them (one attempt, no loop)
 await ev(`toolsLaunchCheck(true)`);await sleep(1000);
 ok(await ev(`window.__applies===3`),'switch on: Check tools again with missing tools starts one download');
 await ev(`window.__phase=3;window.__finish({ok:true})`);await sleep(1500);
 // automatic download setting: on by default, off stops the automatic start but keeps the manual button
 ok(await ev(`el('autoTools')&&el('autoTools').checked&&!state.state.NoAutoTools`),'automatic download is on by default');
 await ev(`el('autoTools').click()`);await sleep(800);
 ok(await ev(`state.state.NoAutoTools===true&&!el('autoTools').checked`),'switching it off is saved');
 await ev(`toolsAutoTried=false;toolsLaunchCheck(false)`);await sleep(1200);
 ok(await ev(`window.__applies===3&&[...el('toolsBanner').querySelectorAll('button')].some(b=>b.textContent==='Download tools')`),'off: no automatic download, the Download tools button is offered');
 ok(await ev(`(async()=>{await toolsLaunchCheck(true);return window.__applies})()`)===3,'switch off: Check tools again does not download by itself');
 await ev(`el('autoTools').click()`);await sleep(800);
 ok(await ev(`state.state.NoAutoTools===false&&el('autoTools').checked`),'switching it on again is saved');
 // the status check failing must not be silent at start
 await ev(`(()=>{const prev=window.api;window.api=async(a,b)=>{if(a==='tools'&&b.Action==='status')throw new Error('Sail could not open its tools folder. Press Check tools again.');return prev(a,b)};window.__prevApi=prev;toolsAutoTried=false;return 1})()`);
 await ev(`toolsLaunchCheck()`);await sleep(800);
 ok(await ev(`!el('toolsBanner').hidden&&/tools folder/.test(el('toolsBanner').innerText)&&[...el('toolsBanner').querySelectorAll('button')].some(b=>b.textContent==='Check tools again')`),'a failed status check shows a banner with the reason and Check tools again');
 await ev(`window.api=window.__prevApi`);
 // opening the External tools tab with missing tools starts the repair (switch on)
 await ev(`toolsAutoTried=false;document.querySelector('[data-tab="tools"]').click()`);await sleep(1500);
 ok(await ev(`window.__applies===4`),'opening External tools with missing tools starts one repair download');
 ch.kill();app.kill();
 console.log(fails?'FAILED '+fails:'ALL PASSED');process.exit(fails?1:0)})();
