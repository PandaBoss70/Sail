'use strict';
(function(){
const mk=(tag,cls,text)=>{const n=document.createElement(tag);if(cls)n.className=cls;if(text!==undefined&&text!==''){n.dataset.i18n=text;n.textContent=text}return n};
const panel=mk('div','panel');panel.id='startupPanel';
const row=document.createElement('label');const box=document.createElement('input');box.type='checkbox';box.id='startupWithWindows';const lab=mk('span','','Start Sail when I sign in to Windows');row.style.cssText='display:flex;align-items:center;gap:10px';box.style.cssText='width:auto;margin:0;flex:none';lab.style.margin='0';row.append(box,lab);
const info=mk('p','meta','By default Sail opens its normal window at sign-in. This changes only your Windows account and can be turned off here or in Windows Startup settings.');
const pinfo=mk('p','meta','The startup entry points to the folder Sail is in now. If you move this folder, turn this off and on again.');
const hrow=document.createElement('label');const hbox=document.createElement('input');hbox.type='checkbox';hbox.id='startupHidden';const hlab=mk('span','','Start in the tray without opening the window');hrow.style.cssText=row.style.cssText;hbox.style.cssText=box.style.cssText;hlab.style.margin='0';hrow.append(hbox,hlab);
const hinfo=mk('p','meta','Sail waits for the tray icon. If the icon cannot be created, the window opens so Sail is never running unseen. Not yet checked on a real Windows sign-in.');
const na=mk('p','','Starting with Windows is not available here: this is not Windows, or the program path cannot be used.');
const bad=mk('p','','Windows startup could not be read, so it is not changed here.');
const other=mk('p','','A Windows startup entry named for Sail already points to a different program. Turning this on replaces it with this copy.');
const moved=mk('p','','The Windows startup entry points to a Sail that is no longer there, probably because the folder was moved. Turn this on to use this folder.');
panel.append(row,info,pinfo,hrow,hinfo,na,bad,other,moved);document.getElementById('settings').append(panel);
let busy=false,movedShown=false;
const sync=()=>{if(typeof state==='undefined'||!state||!state.state)return;const s=state.startup||{available:false,state:'off',reason:'system'};
 if(!busy)box.checked=s.state==='on';box.disabled=busy||!s.available;if(!busy)hbox.checked=!!s.hidden;hbox.disabled=busy||!s.available||s.state!=='on';hrow.style.display=s.available?'flex':'none';hinfo.hidden=!s.available;pinfo.hidden=!s.available;moved.hidden=!(s.available&&s.moved);if(s.available&&s.moved&&!movedShown){movedShown=true;toast(st('The Windows startup entry points to a Sail that is no longer there, probably because the folder was moved. Turn this on to use this folder.'),true)}
 na.hidden=s.available||s.reason==='unreadable';bad.hidden=s.reason!=='unreadable';other.hidden=!(s.available&&s.state==='other');info.hidden=!s.available;
 if(SailLocale.ready)SailLocale.translateStatic()};
box.onchange=async()=>{if(busy)return;busy=true;box.disabled=true;const want=box.checked;try{await api('startup-set',{StartupOn:want,ExpectedSettingsToken:editToken('startup-set')});await refresh();resetEditToken('startup-set')}catch(e){toast(SailLocale.errorText(e.message),true);try{await refresh()}catch(_){}}finally{busy=false;sync()}};
hbox.onchange=async()=>{if(busy)return;busy=true;hbox.disabled=true;const want=hbox.checked;try{await api('startup-set',{StartupOn:true,StartupHidden:want,ExpectedSettingsToken:editToken('startup-set')});await refresh();resetEditToken('startup-set')}catch(e){toast(SailLocale.errorText(e.message),true);try{await refresh()}catch(_){}}finally{busy=false;sync()}};
window.refreshStartup=sync;sync();
})();
