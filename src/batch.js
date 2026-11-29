function sailExpandBatch(text) {
  const lines = text.split(/\r?\n/).map(s => s.trim()).filter(Boolean),
    out = [];
  for (const line of lines) {
    const m = line.match(/\[(\d{1,6}):(\d{1,6})\]/);
    if (m) {
      const start = Number(m[1]),
        end = Number(m[2]);
      if (end < start || end - start >= 200) throw Error(st("Range must be ascending, maximum 200 links."));
      for (let n = start; n <= end; n++) {
        out.push(line.replace(m[0], String(n).padStart(m[1].length, '0')));
      }
    } else out.push(line);
    if (out.length > 200) throw Error(st("Maximum 200 links."));
  }
  for (const raw of out) {
    const u = new URL(raw);
    if (!['http:', 'https:'].includes(u.protocol) || u.username || u.password) throw Error(st("Use direct HTTP/HTTPS links without credentials."));
  }
  return [...new Set(out)];
}
if (typeof document !== 'undefined') {
  (() => {
    let preview = [], admission = null, admitting = false;
    const el = id => document.getElementById(id);
    const base = location.pathname;
    el('batchInput').oninput = () => {
      if(admitting)return;
      preview = [];
      el('batchAdd').disabled = true;
      el('batchList').textContent = '';
    };
    el('batchPreview').onclick = () => {
      if(admitting)return;
      try {
        preview = sailExpandBatch(el('batchInput').value);
        el('batchList').textContent = preview.join('\n');
        el('batchAdd').disabled = !preview.length;
      } catch (e) {
        el('batchList').textContent = e.message;
        el('batchAdd').disabled = true;
      }
    };
    async function api(path, data) {
      const r = await fetch(base + path, {
        method: 'POST',
        headers: {
          'X-Sail': '1',
          'Content-Type': 'application/json'
        },
        body: JSON.stringify(data)
      });
      if (!r.ok) throw Error(await r.text());
      return r.json();
    }
    ;
    el('batchAdd').onclick = async () => {
      if(admitting||!preview.length)return;
      admitting=true;el('batchAdd').disabled=true;el('batchInput').disabled=true;el('batchPreview').disabled=true;
      const entries=preview.map(URL=>({URL,Name:''})),signature=JSON.stringify(entries);
      if(!admission||admission.signature!==signature)admission={signature,id:'batch-'+crypto.randomUUID()};
      try {
        const data=await api('batch-admit',{Entries:entries,QueueID:'main',Folder:'',RequestID:admission.id});
        if(!Array.isArray(data.ids)||data.ids.length!==entries.length)throw Error(st("Sail did not confirm acceptance."));
        el('batchList').textContent=data.removed ? st("This batch was already accepted. {v0} entries were later removed and have not been recreated.",{v0:data.removed}) : st("Added to held queue: {v0}",{v0:data.ids.length});
        preview=[];admission=null;
      }catch(e){
        el('batchList').textContent=st("Added: {v0}\n{v1}\nInspect queue before retry.",{v0:0,v1:e.message});
      }finally{
        admitting=false;el('batchInput').disabled=false;el('batchPreview').disabled=false;el('batchAdd').disabled=!preview.length;
      }
    };
  })();
}
if (typeof module !== 'undefined') module.exports = sailExpandBatch;
