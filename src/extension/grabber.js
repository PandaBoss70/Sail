const tabID = Number(location.hash.slice(1));
let items = [],
  selected = new Set();
const $ = id => document.getElementById(id);
let busy = false;
let admission = null;
function group(i) {
  const e = i.ext;
  if (/^(mp4|webm|mkv|mov|mp3|m4a|aac|wav|ogg|opus|m3u8|mpd)$/.test(e)) return 'video';
  if (/^(pdf|docx?|xlsx?|pptx?|txt|csv|epub)$/.test(e)) return 'docs';
  if (/^(zip|7z|rar|gz|tar|exe|msi|iso|dmg)$/.test(e)) return 'archives';
  return '';
}
function visible() {
  return items.filter(i => $('filter').value === 'all' || ($('filter').value === 'files' ? !!group(i) : group(i) === $('filter').value));
}
function render() {
  $('list').textContent = '';
  const shown = visible();
  $('count').textContent = st("{v0} links visible, {v1} selected. Maximum 200 links.", {
    v0: shown.length,
    v1: selected.size
  });
  for (const i of shown) {
    const card = document.createElement('article'),
      label = document.createElement('label'),
      check = document.createElement('input');
    check.type = 'checkbox';
    check.checked = selected.has(i.url);
    check.onchange = () => {
      if (check.checked) selected.add(i.url);else selected.delete(i.url);
      $('count').textContent = st("{v0} links visible, {v1} selected", {
        v0: shown.length,
        v1: selected.size
      });
    };
    label.append(check, document.createTextNode(i.text || i.file || st("Unnamed link")));
    const details = document.createElement('small');
    details.textContent = i.host + ' · ' + (i.ext || st("Unknown type")) + ' · ' + i.file;
    card.append(label, details);
    $('list').append(card);
  }
}
$('scan').onclick = async () => {
  if (busy) return;
  try {
    const tab = await chrome.tabs.get(tabID);
    if (!tab || !/^https?:/.test(tab.url || '')) throw Error(st("Source tab unavailable. Open the collector again from the extension."));
    const result = await chrome.tabs.sendMessage(tabID, {
      type: 'sail-grab-links'
    }, {
      frameId: 0
    });
    items = result.items || [];
    selected.clear();
    $('source').textContent = st("Source: {v0} · {v1}", {
      v0: result.title,
      v1: new URL(result.page).hostname
    });
    render();
    $('status').textContent = result.truncated ? st("Showing the first 200 unique links only.") : '';
  } catch (e) {
    $('status').textContent = st("Cannot scan this page. Reload once after installing the extension. {v0}", {
      v0: e.message
    });
  }
};
$('filter').onchange = render;
$('select').onclick = () => {
  for (const i of visible()) selected.add(i.url);
  render();
};
$('clear').onclick = () => {
  selected.clear();
  render();
};
async function api(base, path, data) {
  const r = await fetch(base + path, {
    method: 'POST',
    headers: {
      'X-Sail': '1',
      'Content-Type': 'application/json'
    },
    body: JSON.stringify(data),
    signal: AbortSignal.timeout(10000)
  });
  if (!r.ok) throw Error(await r.text());
  return r.json();
}
$('queue').onclick = async () => {
  if (busy || !selected.size) return;
  busy = true;
  $('queue').disabled = true;
  let added = 0;
  try {
    const s = await chrome.storage.local.get('connection');
    if (!s.connection) throw Error(st("Connect Sail in the extension first."));
    const entries=items.filter(i=>selected.has(i.url)).map(i=>({URL:i.url,Name:''}));
    const signature=JSON.stringify([s.connection,entries]);
    if(!admission||admission.signature!==signature)admission={signature,id:'grabber-'+crypto.randomUUID()};
    const data=await api(s.connection,'batch-admit',{Entries:entries,QueueID:'main',Folder:'',RequestID:admission.id});
    if(!Array.isArray(data.ids)||data.ids.length!==entries.length)throw Error(st("Sail did not confirm acceptance."));
    for(const i of entries)selected.delete(i.URL);
    added=data.ids.length;admission=null;
    render();
    $('status').textContent = data.removed ? st("This batch was already accepted. {v0} entries were later removed and have not been recreated.",{v0:data.removed}) : st("Added {v0} links to the held queue. Review Sail and start the queue when ready.", {v0:added});
  } catch (e) {
    render();
    $('status').textContent = st("Confirmed added: {v0} only. {v1} Inspect Sail before retrying. The last request may have been accepted.", {
      v0: added,
      v1: e.message
    });
  } finally {
    busy = false;
    $('queue').disabled = false;
  }
};
document.addEventListener("sail-language", render);
