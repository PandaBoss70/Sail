const vm=require('vm'),fs=require('fs'),assert=require('assert');
(async()=>{
for(const code of ['en','ar','es','es-419','fr','pt','ru','zh-CN','hi','la','de']){
 const dict=JSON.parse(fs.readFileSync('locales/'+code+'.json'));const context={console,setInterval:()=>{},location:undefined,chrome:{runtime:{getURL:p=>p},storage:{local:{get:async()=>({sailLanguage:code})},onChanged:{addListener:()=>{}}}},fetch:async()=>({ok:true,json:async()=>dict})};vm.createContext(context);vm.runInContext(fs.readFileSync('locale.js','utf8'),context);await context.SailLocale.load(code);
 const detail='Server refused validated dynamic ranges: HTTP206 range="bytes 0-9/20" length=10 expected="bytes 0-19/20" length=20';const translated=context.SailLocale.errorText(detail);assert(translated.includes('206')&&translated.includes('"bytes 0-9/20"')&&translated.includes('10')&&translated.includes('"bytes 0-19/20"')&&translated.includes('20'));
 if(code!=='en')assert(!translated.startsWith('Server refused'));
 const nested=context.SailLocale.errorText('worker result: Dynamic range is incomplete; retry checkpoint failed: Dynamic source changed');assert.equal(nested,dict['worker result: %v; retry checkpoint failed: %w'].replace('%v','Dynamic range is incomplete').replace('%w','Dynamic source changed'));
 assert.equal(context.SailLocale.errorText('__proto__'),'__proto__');assert.equal(context.SailLocale.errorText('worker result: file \"a; retry checkpoint failed: b\" missing; retry checkpoint failed: Dynamic source changed'),'worker result: file \"a; retry checkpoint failed: b\" missing; retry checkpoint failed: Dynamic source changed');assert.equal(context.SailLocale.errorText('Split rejected: line1\nline2'),dict['Split rejected: %w'].replace('%w','line1\nline2'));assert.equal(context.SailLocale.errorText('Split rejected: '),dict['Split rejected: %w'].replace('%w',''));const unknown='unrecognized /home/test/%s data';assert.equal(context.SailLocale.errorText(unknown),unknown);
}
console.log('PASS all10 exact/compound/range quoted placeholder diagnostic localization');
})().catch(e=>{console.error(e);process.exitCode=1});
