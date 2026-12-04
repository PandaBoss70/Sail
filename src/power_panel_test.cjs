// The Power options panel is shown only where the power settings work (state.powerAvailable: Windows). The settings
// layout replaces each panel with a <details> of the same id after scan_ui.js has run, so the panel is looked up on each
// refresh: hiding the element scan_ui.js saw at load time would leave the new one showing on macOS.
const fs=require('fs'),vm=require('vm'),assert=require('assert');
const nodes=new Map();
const node=id=>{if(!nodes.has(id))nodes.set(id,{id,dataset:{},hidden:false,disabled:false,checked:false,value:''});return nodes.get(id)};
const ctx={el:node,state:{powerAvailable:false,state:{}},api:async()=>({}),refresh:async()=>{},toast(){},st:x=>x,SailLocale:{errorText:x=>x},window:{},console};
vm.createContext(ctx);vm.runInContext(fs.readFileSync(__dirname+'/scan_ui.js','utf8'),ctx);
const old=nodes.get('powerPanel');
nodes.set('powerPanel',{id:'powerPanel',dataset:{},hidden:false}); // what settings_layout_ui.js does
ctx.window.refreshScanSettings();
assert.equal(nodes.get('powerPanel').hidden,true,'panel shown where the power settings do nothing');
ctx.state.powerAvailable=true;ctx.window.refreshScanSettings();
assert.equal(nodes.get('powerPanel').hidden,false,'panel hidden where the power settings work');
assert.ok(!old||old.hidden===false,'the replaced element is not the one changed');
console.log('PASS Power options follow powerAvailable after the settings layout replaced the panel');
