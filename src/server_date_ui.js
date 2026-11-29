'use strict';
let serverDateBusy=false;
function refreshServerDate(){const n=el('preserveServerDate');if(!n.dataset.loaded){n.checked=!!state.state.PreserveServerDate;n.dataset.loaded='1';resetEditToken('server-date')}}
async function serverDateTransaction(fn){if(serverDateBusy)return;serverDateBusy=true;const nodes=[...el('serverDatePanel').querySelectorAll('input,button')];nodes.forEach(n=>n.disabled=true);try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{nodes.forEach(n=>n.disabled=false);serverDateBusy=false}}
el('serverDateDefault').onclick=()=>el('preserveServerDate').checked=false;
el('serverDateCancel').onclick=()=>serverDateTransaction(async()=>{await refresh();el('preserveServerDate').checked=!!state.state.PreserveServerDate;resetEditToken('server-date')});
el('serverDateApply').onclick=()=>serverDateTransaction(async()=>{await api('server-date',{PreserveServerDate:el('preserveServerDate').checked,ExpectedSettingsToken:editToken('server-date')});await refresh();el('preserveServerDate').checked=!!state.state.PreserveServerDate;resetEditToken('server-date')});
