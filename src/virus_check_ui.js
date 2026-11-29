'use strict';
(function(){
const T=k=>String(st(k));
const mk=(tag,cls,key)=>{const n=document.createElement(tag);if(cls)n.className=cls;if(key){n.dataset.i18n=key;n.textContent=String(st(key))}return n};
const DISCLOSURE='When a check runs, the download address (including any path or query text) is sent to VirusTotal, which may request it from the server. Sail skips addresses that look private or that show credentials, signatures or tokens in the host, path or query, or whose name resolves to a private address. This is a best-effort filter. It cannot see every secret, so only check addresses you are comfortable sharing. The file itself is never uploaded. A check reads existing engine results, cannot prove a file is safe and is not a replacement for antivirus. It uses the same proxy setting as the download; no anonymity is implied. If it cannot finish, the download stays paused until you decide.';
const panel=mk('div','panel');panel.id='virusCheckPanel';
panel.append(mk('h2','','VirusTotal check before download'));
const modes=[['never','Never check'],['ask','Ask before each download'],['always','Always check']];const radios={};
for(const [v,k] of modes){const l=mk('label','check-setting');const r=document.createElement('input');r.type='radio';r.name='virusMode';r.value=v;radios[v]=r;l.append(r,mk('span','',k));panel.append(l)}
panel.append(mk('p','meta',DISCLOSURE));
const keyLabel=mk('label','','VirusTotal API key');const key=document.createElement('input');key.type='password';key.autocomplete='off';key.id='virusKey';key.setAttribute('data-technical','');
const keyState=mk('p','meta');const actions=mk('div','actions');
const save=mk('button','','Save key');const rm=mk('button','','Remove key');actions.append(save,rm);
panel.append(keyLabel,key,actions,keyState);document.getElementById('settings').append(panel);
let busy=false;const guard=async fn=>{if(busy)return;busy=true;panel.querySelectorAll('input,button').forEach(n=>n.disabled=true);try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{busy=false;panel.querySelectorAll('input,button').forEach(n=>n.disabled=false);sync()}};
const note=mk('p','','VirusTotal checking is not available in this build.');note.hidden=true;panel.insertBefore(note,panel.children[1]);const sync=()=>{if(typeof state==='undefined'||!state||!state.state)return;const m=state.state.VirusCheckMode||'never';radios[m].checked=true;const has=!!state.state.VirusKeySet;keyState.dataset.i18n=has?'A key is saved on this device in protected form. It is only sent to virustotal.com.':'No key is saved.';keyState.textContent=SailLocale.ready?T(keyState.dataset.i18n):keyState.dataset.i18n;rm.hidden=!has;const av=!!state.virusAvailable;for(const [v] of modes)if(v!=='never')radios[v].disabled=!av;key.disabled=!av;save.disabled=!av;note.hidden=av;if(SailLocale.ready)SailLocale.translateStatic()};
for(const [v] of modes)radios[v].onchange=()=>guard(async()=>{if(v==='always'&&!confirm(T(DISCLOSURE)))return;await api('virus-mode',{VirusMode:v,ExpectedSettingsToken:editToken('virus-mode')});await refresh();resetEditToken('virus-mode')});
save.onclick=()=>guard(async()=>{const k=key.value.trim();if(!k)return;await api('virus-key',{VirusKey:k,ExpectedSettingsToken:editToken('virus-key')});resetEditToken('virus-key');key.value='';await refresh()});
rm.onclick=()=>guard(async()=>{await api('virus-key',{VirusKey:'',ExpectedSettingsToken:editToken('virus-key')});await refresh();resetEditToken('virus-key')});
window.refreshVirusCheck=()=>{if(!busy)sync()};
window.vtJobControls=j=>{if(!j.VTState)return null;const d=mk('div','notice');
 if(j.VTState==='checking')d.append(mk('p','','Checking with VirusTotal...'));
 else if(j.VTState==='no-detections')d.append(mk('p','','VirusTotal reported no detections for the address. This is not a guarantee that the file is safe.'));
 else if(j.VTState==='flagged')d.append(mk('p','','VirusTotal engines flagged this address. The download did not start.'));
 else if(j.VTState==='not-checkable'){d.append(mk('p','','This address cannot be checked: it looks private or carries credentials, a signature or a token. Nothing was sent to VirusTotal.'));const a=mk('div','actions');const n=mk('button','','Download without checking');n.onclick=async()=>{try{await api('virus-choice',{ID:j.ID,VirusChoice:'no',VirusShownURL:j.URL});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}};a.append(n);d.append(a)}
 else if(j.VTState==='choice-needed'||j.VTState==='unknown'){
  d.append(mk('p','',j.VTDetail==='unavailable'?'VirusTotal checking is not available in this build.':j.VTState==='choice-needed'?'Check this address with VirusTotal before downloading?':'The VirusTotal check could not finish, so the download is paused.'));
  if(j.VTDetail==='no-key')d.append(mk('p','meta','No API key is saved. Add one in Settings.'));
  const a=mk('div','actions');const y=mk('button','',j.VTState==='unknown'?'Check again':'Check with VirusTotal'),n=mk('button','','Download without checking');
  const ans=c=>async()=>{try{await api('virus-choice',{ID:j.ID,VirusChoice:c,VirusShownURL:j.URL});await refresh()}catch(e){toast(SailLocale.errorText(e.message),true)}};
  y.onclick=ans('yes');n.onclick=ans('no');if(j.VTDetail!=='no-key'&&j.VTDetail!=='unavailable')a.append(y);a.append(n);d.append(a)}
 d.style.position='sticky';d.style.insetInlineStart='0';d.style.boxSizing='border-box';d.style.whiteSpace='normal';d.style.width='min(92vw,640px)';requestAnimationFrame(()=>{const w=d.closest('.download-table-wrap');if(w)d.style.width=Math.max(220,Math.min(640,w.clientWidth-16))+'px'});return d};
sync();
})();
