// node capture_min_size_test.cjs : the minimum-size capture rule (extension/file-types.js)
require('./extension/file-types.js');const F=globalThis.SailFileTypes,assert=require('assert');
const ok=(c,s)=>F.allowed(c,'https://x.test/a.zip','a.zip',s);
assert.strictEqual(ok({},100),true);assert.strictEqual(ok({captureMinKB:10},5000),false);assert.strictEqual(ok({captureMinKB:10},20000),true);
assert.strictEqual(ok({captureMinKB:10},0),true);assert.strictEqual(ok({captureMinKB:10},-1),true);
console.log('ok');
