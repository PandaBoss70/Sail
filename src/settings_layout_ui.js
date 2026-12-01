(function(){
const root=document.getElementById('settings');if(!root)return;
function summaryFrom(h){const s=document.createElement('summary');if(h.dataset&&h.dataset.i18n)s.dataset.i18n=h.dataset.i18n;while(h.firstChild)s.append(h.firstChild);h.remove();return s}
function layout(){
  const panels=[...root.children].filter(n=>n.classList&&n.classList.contains('panel'));
  const main=panels[0];
  if(main&&!main.dataset.grouped){
    main.dataset.grouped='1';
    const save=main.querySelector('#settingsSave');const bar=save?save.closest('.actions'):null;
    const kids=[...main.children];let current=null;
    for(const k of kids){
      if(k===bar)continue;
      if(k.tagName==='H2'){
        current=document.createElement('details');current.className='settings-group';
        current.append(summaryFrom(k));main.insertBefore(current,k.nextSibling?k.nextSibling:null);
        continue;
      }
      if(current){if(k.tagName==='P'&&/Default stages the standard values/.test(k.textContent)){current=null;continue}current.append(k)}
    }
    if(bar){bar.classList.add('settings-save-bar');main.append(bar)}
  }
  for(const p of panels.slice(1)){
    if(p.tagName==='DETAILS')continue;
    const h=p.querySelector(':scope > h2, :scope > h3');
    const d=document.createElement('details');d.className='panel';if(p.id)d.id=p.id;
    if(h)d.append(summaryFrom(h));else{
      const src=p.querySelector('label span[data-i18n], label');if(!src)continue;
      const sm=document.createElement('summary'),sp=document.createElement('span');
      const inner=src.matches('span')?src:(src.querySelector('span')||src);
      if(inner.dataset&&inner.dataset.i18n)sp.dataset.i18n=inner.dataset.i18n;sp.textContent=inner.textContent;sm.append(sp);d.append(sm);
    }while(p.firstChild)d.append(p.firstChild);
    p.replaceWith(d);
  }
}
layout();setTimeout(layout,0);
})();
