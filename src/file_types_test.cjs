const fs=require('fs'),vm=require('vm'),assert=require('assert');const c={URL};c.globalThis=c;vm.createContext(c);vm.runInContext(fs.readFileSync(__dirname+'/extension/file-types.js','utf8'),c);const p=c.SailFileTypes;
assert(p.allowed({},'https://test/noext',''));
assert(p.allowed({fileTypeFilterEnabled:true,captureFileTypes:'ZIP pdf'},'https://test/a.ZIP?x=1',''));
assert(!p.allowed({fileTypeFilterEnabled:true,captureFileTypes:'zip'},'https://test/a.pdf',''));
assert(p.allowed({fileTypeFilterEnabled:true,captureFileTypes:'zip'},'https://test/noext','foo.zip'));
assert(!p.allowed({fileTypeFilterEnabled:true,captureFileTypes:''},'https://test/a.zip',''));
assert.throws(()=>p.parse('zip ../exe'));assert.equal(p.parse('*.zip .PDF zip').join(' '),'zip pdf');console.log('PASS filetype policy parser, disabled compatibility, unknown rejection, name and case/query handling');

assert.equal(p.parseHosts('*.Example.com cdn.test example.com').join(' '),'example.com cdn.test');assert.throws(()=>p.parseHosts('a.com/x'));assert.throws(()=>p.parseHosts('*.*.com'));assert.throws(()=>p.parseHosts('x'.repeat(0)+Array(101).fill('a.com').map((h,i)=>i+h).join(' ')));console.log('PASS excluded host wildcard prefix parser');
assert.throws(()=>p.parseHosts('*.'));assert.throws(()=>p.parseHosts('*'));assert.throws(()=>p.parseHosts('*.com'));assert.equal(p.parseHosts('com').join(' '),'com');console.log('PASS wildcard-only and single-label wildcard refused, bare single label unchanged');
{const E=(o)=>Object.assign({ctrlKey:false,shiftKey:false,altKey:false,metaKey:false},o);
assert(p.keyHeld({},E({ctrlKey:true}))&&p.keyHeld({},E({metaKey:true})),'missing setting keeps all four');assert(!p.keyHeld({},E({})));
assert(!p.keyHeld({preventKeys:['alt']},E({ctrlKey:true})));assert(p.keyHeld({preventKeys:['alt']},E({altKey:true})));assert(!p.keyHeld({preventKeys:[]},E({ctrlKey:true,shiftKey:true,altKey:true,metaKey:true})));assert.equal(p.skipKeys({preventKeys:['x','shift','shift']}).join(' '),'shift');
console.log('PASS configurable skip keys: default all four, subset, none, junk ignored');}
