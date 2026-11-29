'use strict';
const systemTheme=matchMedia('(prefers-color-scheme: light)');
function applyTheme(){const choice=state?.state.Theme||'dark';document.documentElement.dataset.theme=choice==='system'?(systemTheme.matches?'light':'dark'):choice}
systemTheme.addEventListener('change',applyTheme);
let themeBusy=false;
async function themeTransaction(fn){if(themeBusy)return;themeBusy=true;const controls=[...el('theme').querySelectorAll('input,select,button')];controls.forEach(n=>n.disabled=true);try{await fn()}catch(e){toast(SailLocale.errorText(e.message),true)}finally{controls.forEach(n=>n.disabled=false);themeBusy=false}}
function refreshTheme(){applyTheme();if(!el('themeChoice').dataset.loaded){el('themeChoice').value=state.state.Theme||'dark';el('themeChoice').dataset.loaded='1';resetEditToken('theme')}}
el('themeDefault').onclick=()=>{el('themeChoice').value='dark'};
el('themeCancel').onclick=()=>themeTransaction(async()=>{await refresh();el('themeChoice').value=state.state.Theme||'dark';resetEditToken('theme')});
el('themeApply').onclick=()=>themeTransaction(async()=>{await api('theme',{Theme:el('themeChoice').value,ExpectedSettingsToken:editToken('theme')});await refresh();el('themeChoice').value=state.state.Theme||'dark';resetEditToken('theme')});
