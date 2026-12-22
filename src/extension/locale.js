/* Explicit catalog localization. Never translates user-supplied text. */
(function(g){'use strict';if(g.SailLocale)return;
// Language picker order: Arabic first, then by how widely the language is spoken.
const names={ar:'العربية',en:'English','zh-CN':'简体中文',hi:'हिन्दी',es:'Español','es-419':'Español (Latinoamérica)',fr:'Français',pt:'Português',ru:'Русский',de:'Deutsch',la:'Latina'};
const extension=typeof chrome!=='undefined'&&chrome.runtime&&chrome.storage;
let lang='en',dict={},base='',ready=false,loading=null;

function raw(key,args={}){let value=dict[key]??key;if(lang==='ru'){if(key===' · {v0} connections'){const n=Number(args.v0),m=n%100;value=' · {v0} '+(m>=11&&m<=14?'соединений':n%10===1?'соединение':n%10>=2&&n%10<=4?'соединения':'соединений')}if(key==='Capturing this tab. {v0} candidates, expires in {v1} min.')value='Захват этой вкладки. Кандидатов: {v0}; до завершения: {v1} мин.';if(key==='{v0} links visible, {v1} selected. Maximum 200 links.')value='Ссылок на странице: {v0}; выбрано: {v1}. Максимум 200 ссылок.';if(key==='{v0} links visible, {v1} selected')value='Ссылок на странице: {v0}; выбрано: {v1}';if(key==='Added {v0} links to the held queue. Review Sail and start the queue when ready.')value='Ссылок добавлено в приостановленную очередь: {v0}. Проверьте список в Sail и запустите очередь, когда будете готовы.';}return value.replace(/\{(v\d+)\}/g,(_,k)=>{const v=message(args[k]??'{'+k+'}');return lang==='ar'?'\u2068'+v+'\u2069':v})}
function st(key,args={}){if(typeof document==='undefined'&&extension){return {key,args,toString(){return raw(key,args)},toJSON(){return {sailMessage:key,args}}}}return raw(key,args)}
function message(value){if(value&&typeof value==='object'&&(value.sailMessage||value.key))return raw(value.sailMessage||value.key,value.args||{});return String(value??'')}
function errorText(value){
 const original=String(value),clean=original.trim();
 if(Object.prototype.hasOwnProperty.call(dict,clean)&&typeof dict[clean]==='string')return dict[clean];
 for(const [key,translated]of Object.entries(dict)){
  if(!key.includes('%')||typeof translated!=='string')continue;
  const parts=key.split(/(%[sdwvq])/g),types=parts.filter((_,i)=>i%2),literals=parts.filter((_,i)=>i%2===0);
  const escape=v=>v.replace(/[.*+?^${}()|[\]\\]/g,'\\$&');
  const pattern=parts.map((part,i)=>i%2?(part==='%d'?'(-?\\d+)':part==='%q'?'("(?:[^"\\\\]|\\\\[\\s\\S])*")':'([\\s\\S]*?)'):escape(part)).join('');
  try{const m=new RegExp('^'+pattern+'$').exec(original)||new RegExp('^'+pattern+'$').exec(clean);if(!m)continue;
   // A separator inside a value makes string parsing ambiguous. Keep the
   // original error instead of rewriting a filename or server-supplied text.
   const separators=literals.slice(1,-1).filter(Boolean);if(m.slice(1).some(v=>separators.some(separator=>v.includes(separator))))continue;
   let i=1;return translated.replace(/%[sdwvq]/g,t=>{const v=m[i++]??'';return t==='%w'?errorText(v):v});
  }catch{}
 }
 return original;
}
g.st=st;
function staticText(){if(typeof document==='undefined')return;document.documentElement.lang=lang;document.documentElement.dir=lang==='ar'?'rtl':'ltr';for(const n of document.querySelectorAll('[data-i18n]')){n.textContent=st(n.dataset.i18n)}for(const attr of ['placeholder','title','aria-label'])for(const n of document.querySelectorAll('[data-i18n-'+attr+']'))n.setAttribute(attr,st(n.getAttribute('data-i18n-'+attr)));for(const n of document.querySelectorAll('[data-language-selector]'))n.value=n.dataset.staged||lang;}
// A tab that was already open when the extension was reloaded or updated keeps running this old copy with no
// extension context. Every chrome.* call then fails with "Extension context invalidated", so the loops below stop
// themselves quietly instead of filling the browser's Errors page with a message nobody can act on.
function contextGone(e){if(e&&/context invalidated/i.test(String(e.message||e)))return true;try{return typeof chrome!=='undefined'&&(!chrome.runtime||!chrome.runtime.id)}catch{return true}}
let syncTimer=null;
function stopSync(){if(syncTimer){clearInterval(syncTimer);syncTimer=null}try{if(typeof chrome!=='undefined'&&chrome.storage&&chrome.storage.onChanged&&onStorageChanged)chrome.storage.onChanged.removeListener(onStorageChanged)}catch{}}
async function report(where,err,level){try{const m=(level||'error')+' '+String(where)+': '+(err&&err.message?err.message:String(err));console.warn('Sail',m);if(!extension)return;const s=await chrome.storage.local.get('connection');if(!s.connection)return;await fetch(s.connection+'extension-log',{method:'POST',headers:{'X-Sail':'1','Content-Type':'application/json'},body:JSON.stringify({Message:m.slice(0,400)}),signal:AbortSignal.timeout(2500)})}catch{}}
async function load(code){if(!names[code])code='en';if(code===lang&&ready)return;if(loading===code)return;loading=code;let d={};try{const u=extension?chrome.runtime.getURL('locales/'+code+'.json'):base+'locales/'+code+'.json';const r=await fetch(u);if(!r.ok)throw Error('Language catalog unavailable');d=await r.json()}catch(e){loading=null;report('language catalog '+code,e);throw e}lang=code;dict=d;ready=true;loading=null;staticText();if(typeof document!=='undefined')document.documentElement.classList.add('sail-language-ready');if(typeof document!=='undefined')document.dispatchEvent(new CustomEvent('sail-language',{detail:code}));}
async function choose(code){if(!names[code])return;const target=extension?(await chrome.storage.local.get('connection')).connection:base;if(target){const r=await fetch(target+'language',{method:'POST',headers:{'X-Sail':'1','Content-Type':'application/json'},body:JSON.stringify({Language:code})});if(!r.ok)throw Error(await r.text())}if(extension)await chrome.storage.local.set({sailLanguage:code});await load(code);}
function selector(){if(typeof document==='undefined')return;let host=document.getElementById('settings');if(!host)host=document.querySelector('body');if(!host||document.querySelector('[data-language-selector]'))return;const row=document.createElement('div');row.className='panel language-control';const label=document.createElement('label');label.htmlFor='sail-language';label.dataset.i18n='Language';label.textContent=st('Language');const select=document.createElement('select');select.id='sail-language';select.dataset.languageSelector='1';for(const [code,name]of Object.entries(names)){const o=document.createElement('option');o.value=code;o.textContent=name;select.append(o)}select.value=lang;select.onchange=async()=>{if(host.id==='settings'&&!extension){select.dataset.staged=select.value;return}const old=lang;select.disabled=true;try{await choose(select.value)}catch(e){select.value=old;alert(st('Unable to save language')+'\n'+e.message)}finally{select.disabled=false}};row.append(label,select);if(host.id==='settings')host.insertBefore(row,host.children[1]||null);else if(extension&&location.protocol==='chrome-extension:')host.prepend(row);}
// A saved link Sail refuses with 404 is an old link (another copy or install, with another token).
// Asking it again every 1.5 seconds can never succeed and filled Sail's log with refused requests, so
// that exact link is not asked again until the saved link changes, or five minutes pass in case that copy of Sail comes back.
let refusedLink='',refusedAt=0;
async function sync(){try{let code='en';if(extension){const s=await chrome.storage.local.get(['connection','sailLanguage']);code=s.sailLanguage||'en';if(s.connection&&!(s.connection===refusedLink&&Date.now()-refusedAt<300000)&&!(typeof location!=='undefined'&&location.protocol==='https:')){try{const r=await fetch(s.connection+'state',{headers:{'X-Sail':'1'},signal:AbortSignal.timeout(2500)});if(r.status===404){refusedLink=s.connection;refusedAt=Date.now()}else if(r.ok){const data=await r.json();code=data.state.Language||'en';if(code!==s.sailLanguage)await chrome.storage.local.set({sailLanguage:code})}}catch{}}}else {const r=await fetch(base+'state',{headers:{'X-Sail':'1'}});if(!r.ok)return;const s=await r.json();code=s.state.Language||'en'}await load(code)}catch(e){if(contextGone(e)){stopSync();return}console.warn('Sail language sync unavailable',e.message)}}
function onStorageChanged(c){if(!c.sailLanguage)return;load(c.sailLanguage.newValue).catch(e=>{if(contextGone(e))stopSync()})}
if(typeof document!=='undefined'){
 if(!extension){base=location.pathname;if(base.endsWith('help'))base=base.slice(0,-4);}
 const init=()=>{selector();sync();};if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',init);else init();syncTimer=setInterval(sync,1500);
 if(extension){try{chrome.storage.onChanged.addListener(onStorageChanged)}catch{}}
 // Localize native confirm text at call time, never on arbitrary page text.
 const confirm0=g.confirm.bind(g);g.confirm=message=>confirm0(message);
}else {sync();syncTimer=setInterval(sync,1500);if(extension){try{chrome.storage.onChanged.addListener(onStorageChanged)}catch{}}}
g.SailLocale={get language(){return lang},get ready(){return ready},load,choose,sync,message,errorText,entryCount:n=>lang==='ru'?n+' '+(n%100>=11&&n%100<=14?'записей':n%10===1?'запись':n%10>=2&&n%10<=4?'записи':'записей'):n+st(n===1?' entry':' entries'),translateStatic:staticText,names,report,log:(w,m)=>report(w,m,'info')};
})(globalThis);
