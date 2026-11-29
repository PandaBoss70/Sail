const fs=require('fs'),dir=process.argv[2]+'/extension/';globalThis.self=globalThis;
for(const f of ['file-types.js','host-match.js'])new Function('globalThis','self',fs.readFileSync(dir+f,'utf8'))(globalThis,globalThis);
const P=SailFileTypes.parseHosts,X=SailHostMatch.excludedUrl,E=SailHostMatch.excluded;
const eq=(a,b,m)=>{if(JSON.stringify(a)!==JSON.stringify(b))throw new Error(m+': '+JSON.stringify(a))};
eq(P('a.com b.com/x/y c.org/ *.d.net/Foo'),['a.com','b.com/x/y','c.org','d.net/Foo'],'parse');
for(const bad of ['a.com/..','a.com/./x','a.com/x?y','a.com/x#y','a.com/a//b','a.com/x*','*/x','*.com/x','a.com/ü','/x'])try{P(bad);throw new Error('accepted '+bad)}catch(e){if(!/hostname\/path/.test(e.message))throw e}
eq(P('a.com/'),['a.com'],'bare slash');
eq(P('a.com\nb.com'),['a.com','b.com'],'old lists unchanged');
const L=P('a.com/priv b.com *.c.org/dl/');
const t=(u,w)=>{if(X(L,u)!==w)throw new Error(u+' expected '+w)};
t('https://a.com/priv/f.zip',true);t('https://a.com/priv',true);t('https://a.com/priv/',true);t('https://a.com/private/f',false);t('https://a.com/Priv/f',false);t('https://a.com/other',false);t('https://a.com/',false);
t('https://x.a.com/priv/f',true);t('https://evila.com/priv/f',false);t('https://b.com/any',true);t('https://z.c.org/dl/a',true);t('https://z.c.org/dlx/a',false);t('https://a.com/x/../priv/f',true);
t('https://a.com/priv/../other',false);t('not a url',false);
if(E(L,'a.com')||E(L,['a.com','x.a.com']))throw new Error('a path entry must not exclude a bare host');
if(!E(L,'b.com'))throw new Error('host entry');
eq(X(['a.com/priv'],'https://a.com/priv/x?q=1#f'),true,'query ignored');eq(X(null,'https://a.com/'),false,'no list');eq(X(['a.com/p',5,{}],'https://a.com/p/x'),true,'junk entries');
for(const bad of ['a.com/'+'x'.repeat(200)])try{P(bad);throw new Error('accepted a 201-character path')}catch(e){if(!/hostname\/path/.test(e.message))throw e}
eq(P('a.com/'+'x'.repeat(199)).length,1,'200-character path allowed');
const many=[];for(let i=0;i<101;i++)many.push('h'+i+'.com/p');try{P(many.join(' '));throw new Error('accepted 101 entries')}catch(e){if(!/hostname\/path/.test(e.message))throw e}
// loose readings by servers (fail closed)
const F=['example.com/private/'];const y=(u)=>{if(!X(F,u))throw new Error('must be excluded: '+u)},n=(u)=>{if(X(F,u))throw new Error('must not be excluded: '+u)};
['/priv%61te/a','/%70rivate/a','/%50rivate/a'.replace('%50','%70'),'/private%2Fa','/private%2fa','/private%5ca','/private%5Ca','/private%00/a','//private/a','///private//a','/\\private/a','/private;x=1/a','/private;/a','/private/a;y','/private','/private/','/a/..%2fprivate','/PRIVATE/a'.toLowerCase(),'/%2e%2e/private/a','/private/%2e/a'].forEach(p=>y('https://example.com'+p));
['/privat/a','/privatex/a','/Private/a','/x/private/a','/','/priv%41te/a'].forEach(p=>n('https://example.com'+p));
n('https://example.org/private/a');n('https://example.com/privatee');
y('https://example.com:8443/private/a');y('https://user@example.com:8443/private/a');n('https://example.com:8443/other');
y('https://example.com./private/a');y('https://EXAMPLE.com./Private/a'.replace('Private','private'));y('blob:https://example.com/private');
n('blob:https://example.com/other');n('blob:https://example.org/private');n('blob:nonsense');
if(!E(['example.com'],'example.com.')||!E(['example.com'],['x.example.com.']))throw new Error('trailing dot host');
eq(X(['example.com'],'blob:https://example.com/anything'),true,'blob host entry');
// an escaped slash or backslash on a host without a path entry is not a reason to exclude
eq(X(['other.com/p'],'https://example.com/a%2Fb'),false,'unrelated host');
// save side
for(const bad of ['a.com/x%2e','a.com/%2E%2e/x','a.com/x%2fy','a.com/x%2Fy','a.com/x%5cy','a.com/x%5Cy','a.com/x%00','a.com/%zz','a.com/x%','a.com/x%4'])try{P(bad);throw new Error('accepted '+bad)}catch(e){if(!/hostname\/path/.test(e.message))throw e}
eq(P('a.com/x%61y'),['a.com/x%61y'],'plain escapes are kept as written');
y2=(l,u)=>{if(!X(l,u))throw new Error('escaped entry must match: '+u)};y2(P('a.com/x%61y'),'https://a.com/xay/f');y2(P('a.com/xay'),'https://a.com/x%61y/f');y2(P('a.com/x;p/y'),'https://a.com/x/y');
y2(P('a.com/x%3ay'),'https://a.com/x%3Ay/f');y2(P('a.com/x%3Ay'),'https://a.com/x%3ay/f');
// double encoding, dot segments with params, trailing dots and spaces (looser servers)
['/private/a%252e','/%252e%252e/x','/private%25/a','/..;/private/a','/.;/private/a','/x/..;/y','/.../private/a','/private./a','/private../a','/private /a','/private%20/a','/private%2e/a','/private%2E%2E/a','/private%20.%20/a','/private.%20/a'].forEach(p=>y('https://example.com'+p));
['/priv%61te%20x/a','/private.x/a','/pr ivate/a','/x.private/a'].forEach(p=>n('https://example.com'+p));
y2(P('a.com/priv'),'https://a.com/priv./f');y2(P('a.com/priv'),'https://a.com/priv%20/f');
eq(X(['other.com/p'],'https://example.com/a%252e/..;/b'),false,'unrelated host still unaffected');
