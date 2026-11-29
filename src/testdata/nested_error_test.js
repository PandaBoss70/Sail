const fs=require('fs');
const g={fetch:async u=>{const f=process.argv[2]+'/locales/'+u.split('locales/')[1].split('?')[0];return {ok:true,json:async()=>JSON.parse(fs.readFileSync(f,'utf8'))}},setInterval(){},confirm(){},location:{pathname:'/'}};
const code=fs.readFileSync(process.argv[2]+'/locale.js','utf8');
new Function('self','globalThis','fetch',code.replace('(function(g)','(function(g)').replace(/\}\)\(.*\);?\s*$/,'})(self);'))(g,g,g.fetch);
(async()=>{
 const L=g.SailLocale;await L.load('ar');
 const e=L.errorText('Could not publish without overwriting. The finished download was kept at /a/b.mkv and existing files were not changed: copy did not match the downloaded bytes');
 if(!e.includes('النسخة لا تطابق'))throw new Error('nested %w not translated: '+e);
 const o=L.errorText('Could not publish without overwriting. The finished download was kept at /a/b.mkv and existing files were not changed: some OS error');if(!o.endsWith('some OS error')||o===e)throw new Error('unknown inner text must stay as is: '+o);
 process.exit(0)})();
