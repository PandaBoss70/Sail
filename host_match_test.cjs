const vm=require('vm'),fs=require('fs'),assert=require('assert');const c={};vm.createContext(c);vm.runInContext(fs.readFileSync('extension/host-match.js','utf8'),c);
const m=(l,h)=>vm.runInContext('SailHostMatch.excluded',c)(l,h);
assert(m(['example.com'],'example.com'));assert(m(['example.com'],'a.b.example.com'));assert(!m(['example.com'],'notexample.com'));assert(!m(['example.com'],'example.com.evil.test'));
assert(!m(undefined,'a.com'));assert(!m(null,'a.com'));assert(!m('a.com','a.com'));assert(!m([],'a.com'));assert(!m(['a.com'],undefined));
assert(m(['x.test'],['ok.test','sub.x.test']));assert(!m(['x.test'],['ok.test','y.test']));
console.log('PASS shared excluded-host matcher');
// v82: download managers document "*" as matching any number of characters; patterns also cover subdomains like plain names.
assert(m(['cdn*.example.com'],'cdn7.example.com'));assert(m(['cdn*.example.com'],'cdn.example.com'));assert(m(['cdn*.example.com'],'a.cdn12.example.com'));assert(!m(['cdn*.example.com'],'xcdn7.example.com'));assert(!m(['cdn*.example.com'],'cdn7.example.org'));
assert(m(['google.*'],'google.com'));assert(m(['google.*'],'www.google.co.uk'));assert(!m(['google.*'],'notgoogle.com'));assert(!m(['google.*'],'google'));
assert(!m(['bad/*.com'],'bad/x.com'));
const ft={};vm.createContext(ft);vm.runInContext(fs.readFileSync('extension/file-types.js','utf8'),ft);const ph=v=>vm.runInContext('(v)=>SailFileTypes.parseHosts(v)',ft)(v);
assert.deepEqual([...ph('cdn*.example.com google.* *.a.com')],['cdn*.example.com','google.*','a.com']);
for(const x of ['*','*.','*.com','*.*.com','a*.com','*.*','x*','a.*/b','*..com','.*','cdn*'])assert.throws(()=>ph(x));
console.log('PASS asterisk patterns accepted with safe shape, broad ones refused');
// v83: no backtracking. The auditor's case (5 stars, 240-char non-match) took 41 s with a regex; it must be instant now.
{const t0=Date.now();const bad='a*a*a*a*a*a.b.com',host='a'.repeat(240)+'.c.com';assert(!m([bad],host));assert(!m(['a*a*a*a*a*a*a*a.b.com'],host));assert(Date.now()-t0<200,'slow: '+(Date.now()-t0));
 const t1=Date.now();for(let i=0;i<2000;i++)m([bad],host);assert(Date.now()-t1<2000);
 // stored entries over the limits match nothing, even if they would otherwise match
 assert(!m(['a*a*a*a*a*a*a*a*a*.example.com'],'aaaaaaaaaaaa.example.com'));assert(!m(['a'.repeat(250)+'*.example.com'],'a'.repeat(250)+'x.example.com'));assert(!m(['cdn*.example.com'],'cdn.'+'x'.repeat(260)));
 // pieces must appear in order and without overlap; suffix semantics kept
 assert(m(['a*b*c.example.com'],'a1b2c.example.com'));assert(!m(['a*b*c.example.com'],'a1c2b.example.com'));assert(!m(['ab*bc.example.com'],'abc.example.com'));assert(m(['ab*bc.example.com'],'abbc.example.com'));assert(m(['cdn*.example.com'],'x.cdn1.example.com'));
 for(const x of ['a*a*a*a*a*a*a*a*a*a.b.com','a'.repeat(250)+'*.b.com'])assert.throws(()=>ph(x));assert.deepEqual([...ph('a*a*a*a*a*a*a*a.b.com')].length,1);
 console.log('PASS matcher is linear and bounded for stored and new entries');}
