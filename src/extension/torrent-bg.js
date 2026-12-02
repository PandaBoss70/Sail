// Hands a magnet link or a .torrent file to Sail. Sail shows its Add dialog; nothing is downloaded here except the small .torrent file itself.
chrome.runtime.onMessage.addListener((msg,sender,respond)=>{
 if(!msg||msg.type!=='sail-torrent'||sender.id!==chrome.runtime.id)return;
 (async()=>{
  const s=await chrome.storage.local.get(['capture','connection','torrentCapture']);
  if(!s.capture||!s.connection||s.torrentCapture===false)throw Error('off');
  let body;
  if(typeof msg.magnet==='string'&&/^magnet:\?/i.test(msg.magnet))body={Action:'handoff',Magnet:msg.magnet};
  else if(typeof msg.url==='string'&&/^https?:\/\//i.test(msg.url)){
   const r=await fetch(msg.url,{credentials:'include',signal:AbortSignal.timeout(20000)});
   if(!r.ok)throw Error('download failed');
   const buf=new Uint8Array(await r.arrayBuffer());
   if(buf.length>10485760||buf.length===0)throw Error('size');
   let bin='';for(let i=0;i<buf.length;i+=8192)bin+=String.fromCharCode.apply(null,buf.subarray(i,i+8192));
   body={Action:'handoff',TorrentB64:btoa(bin)};
  }else throw Error('bad');
  await api(s.connection,'torrents',body);
  respond({ok:true});
 })().catch(e=>{SailLocale.log('torrent','not handed to Sail: '+e.message);respond({ok:false})});
 return true;
});
