'use strict';
let userAgentBusy=false;
function refreshUserAgent(){if(!el('manualUserAgent').dataset.loaded){el('manualUserAgent').value=state.state.ManualUserAgent||'';el('manualUserAgent').dataset.loaded='1';resetEditToken('manual-user-agent')}}
async function userAgentTransaction(fn){if(userAgentBusy)return;userAgentBusy=true;const nodes=[...el('manualUserAgentPanel').querySelectorAll('input,button')];nodes.forEach(n=>n.disabled=true);try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{nodes.forEach(n=>n.disabled=false);userAgentBusy=false}}
el('manualUserAgentDefault').onclick=()=>el('manualUserAgent').value='';
el('manualUserAgentCancel').onclick=()=>userAgentTransaction(async()=>{await refresh();el('manualUserAgent').value=state.state.ManualUserAgent||'';resetEditToken('manual-user-agent')});
el('manualUserAgentApply').onclick=()=>userAgentTransaction(async()=>{await api('manual-user-agent',{ManualUserAgent:el('manualUserAgent').value,ExpectedSettingsToken:editToken('manual-user-agent')});await refresh();el('manualUserAgent').value=state.state.ManualUserAgent||'';resetEditToken('manual-user-agent')});
