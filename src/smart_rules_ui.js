'use strict';
// Download rules screen: a list of rules, each with an on/off switch, Edit and Delete, and a form to add or edit one.
// Every change is saved to Sail at once; nothing here moves or changes a file that already exists.
let ruleEditing = null, ruleBusy = false;
function ruleQueueName(id) {
  const q = (state?.state.Queues || []).find(x => x.ID === id);
  return q ? queueName(q) : id;
}
function ruleSummary(r) {
  const when = [], then = [];
  if ((r.Extensions || []).length) when.push(st('File types: {v0}', { v0: r.Extensions.join(' ') }));
  if ((r.Sites || []).length) when.push(st('Sites: {v0}', { v0: r.Sites.join(' ') }));
  if (r.LargerMB > 0) when.push(st('Larger than {v0} MB', { v0: r.LargerMB }));
  if (r.SmallerMB > 0) when.push(st('Smaller than {v0} MB', { v0: r.SmallerMB }));
  if (r.Folder) then.push(st('Folder: {v0}', { v0: r.Folder }));
  if (r.QueueID) then.push(st('Queue: {v0}', { v0: ruleQueueName(r.QueueID) }));
  if (r.StartFrom) then.push(st('Starts only between {v0} and {v1}', { v0: r.StartFrom, v1: r.StartTo }));
  return [when.join(' · '), then.join(' · ')];
}
async function saveRules(list) {
  if (ruleBusy) return false;
  ruleBusy = true;
  try {
    await api('smart-rules', { SmartRules: list });
    await refresh();
    return true;
  } catch (e) {
    toast(SailLocale.errorText(e.message), true);
    return false;
  } finally {
    ruleBusy = false;
    renderRulesEditor();
  }
}
function ruleField(card, label, value, opts = {}) {
  card.append(text('label', '', label));
  const input = document.createElement('input');
  input.type = opts.type || 'text';
  if (opts.min !== undefined) input.min = opts.min;
  input.value = value;
  if (opts.ltr) input.dir = 'ltr';
  card.append(input);
  return input;
}
function renderRuleForm(root, rule, isNew) {
  const card = text('article', 'panel', '');
  const name = ruleField(card, st('Rule name'), rule.Name);
  card.append(text('p', 'meta', st('If the download matches')));
  const exts = ruleField(card, st('File types (for example zip exe pdf)'), (rule.Extensions || []).join(' '), { ltr: true });
  const sites = ruleField(card, st('Sites (for example example.com or *.example.com)'), (rule.Sites || []).join(' '), { ltr: true });
  const larger = ruleField(card, st('Larger than (MB)'), rule.LargerMB || '', { type: 'number', min: 0, ltr: true });
  const smaller = ruleField(card, st('Smaller than (MB)'), rule.SmallerMB || '', { type: 'number', min: 0, ltr: true });
  card.append(text('p', 'meta', st('Then')));
  const folder = ruleField(card, st('Save into this folder'), rule.Folder || '', { ltr: true });
  button(card, st('Browse...'), async () => {
    try {
      const r = await api('choose-folder', { Folder: folder.value });
      if (r.folder) folder.value = r.folder;
    } catch (e) { toast(SailLocale.errorText(e.message), true); }
  });
  card.append(text('label', '', st('Put into this queue')));
  const queue = document.createElement('select');
  queue.append(new Option(st('Keep the default queue'), ''));
  for (const q of state.state.Queues || []) queue.append(new Option(queueName(q), q.ID));
  queue.value = rule.QueueID || '';
  card.append(queue);
  card.append(text('label', '', st('Only start between these times')));
  const times = text('div', 'actions', '');
  const from = document.createElement('input'), to = document.createElement('input');
  from.type = to.type = 'time';
  from.value = rule.StartFrom || '';
  to.value = rule.StartTo || '';
  from.dir = to.dir = 'ltr';
  times.append(from, text('span', 'meta', st('and')), to);
  card.append(times);
  const actions = text('div', 'actions', '');
  button(actions, st('Save'), async () => {
    const updated = {
      ID: rule.ID, Enabled: rule.Enabled, Name: name.value.trim(),
      Extensions: exts.value.split(/[\s,;]+/).filter(Boolean),
      Sites: sites.value.split(/[\s,;]+/).filter(Boolean),
      LargerMB: Math.max(0, parseInt(larger.value, 10) || 0),
      SmallerMB: Math.max(0, parseInt(smaller.value, 10) || 0),
      Folder: folder.value.trim(), QueueID: queue.value,
      StartFrom: from.value, StartTo: to.value
    };
    const list = structuredClone(state.state.SmartRules || []);
    const i = list.findIndex(x => x.ID === rule.ID);
    if (i >= 0) list[i] = updated; else list.push(updated);
    if (await saveRules(list)) ruleEditing = null;
    renderRulesEditor();
  });
  button(actions, st('Cancel'), () => { ruleEditing = null; renderRulesEditor(); });
  card.append(actions);
  root.append(card);
  name.focus();
}
function renderRulesEditor() {
  const root = el('smartRulesEditor');
  if (!root || !state) return;
  root.replaceChildren();
  root.append(text('p', 'meta', st('A rule has a condition and an action. When a new download matches, the first matching rule decides the folder, the queue and the start time instead of the defaults. You can still change them in the review window. Existing files never move.')));
  const rules = state.state.SmartRules || [];
  if (!rules.length && !ruleEditing) root.append(text('p', 'muted', st('No rules yet.')));
  for (const r of rules) {
    if (ruleEditing && ruleEditing.ID === r.ID) { renderRuleForm(root, ruleEditing, false); continue; }
    const card = text('article', 'panel', '');
    const label = text('label', 'check-setting', '');
    const on = document.createElement('input');
    on.type = 'checkbox';
    on.checked = !!r.Enabled;
    on.setAttribute('aria-label', st('Rule on'));
    on.onchange = async () => {
      const list = structuredClone(rules);
      list.find(x => x.ID === r.ID).Enabled = on.checked;
      await saveRules(list);
    };
    label.append(on, text('strong', '', r.Name));
    card.append(label);
    const [when, then] = ruleSummary(r);
    if (when) card.append(text('p', 'meta', when));
    if (then) card.append(text('p', 'meta', '→ ' + then));
    const actions = text('div', 'actions', '');
    button(actions, st('Edit'), () => { ruleEditing = structuredClone(r); renderRulesEditor(); });
    button(actions, st('Delete'), async () => {
      if (!confirm(st('Delete this rule? Downloads already started keep where they went.'))) return;
      await saveRules(rules.filter(x => x.ID !== r.ID));
    });
    card.append(actions);
    root.append(card);
  }
  if (ruleEditing && !rules.some(r => r.ID === ruleEditing.ID)) renderRuleForm(root, ruleEditing, true);
  const bar = text('div', 'actions', '');
  button(bar, st('Add rule'), () => {
    ruleEditing = { ID: crypto.randomUUID(), Name: '', Enabled: true, Extensions: [], Sites: [], LargerMB: 0, SmallerMB: 0, Folder: '', QueueID: '', StartFrom: '', StartTo: '' };
    renderRulesEditor();
  });
  root.append(bar);
}
document.addEventListener('sail-language', () => { if (el('smartRulesEditor')?.closest('.view')?.classList.contains('active')) renderRulesEditor(); });
document.querySelector('[data-tab="smartRules"]')?.addEventListener('click', () => { ruleEditing = null; if (state) renderRulesEditor(); });
