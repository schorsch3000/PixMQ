// Variables: values scene texts show with {{var:name}}, set by hand, by
// MQTT or taken from another topic.

import { h, icon, mount, api, run, toast, field, select, debounce, confirmDialog, promptDialog, validID, ID_PATTERN, ago } from './lib.js';
import { store, subscribe, saveConfig, deleteConfig, loadLive, sceneName } from './store.js';

const FORMATS = [['auto', 'auto (JSON, YAML or text)'], ['json', 'JSON'], ['yaml', 'YAML'], ['text', 'text']];

function names() {
  return [...new Set([...Object.keys(store.variables), ...Object.keys(store.config.variable)])].sort();
}

// scenesUsing lists the scenes that show a variable.
export function scenesUsing(name) {
  const re = new RegExp(`\\{\\{var:\\s*${name.replace(/[-]/g, '\\-')}\\s*(\\||\\}\\})`);
  return Object.entries(store.config.scene).filter(([, s]) =>
    (s.items || []).some((it) => (it.layers || []).some((op) => re.test(op.text || '')))).map(([id]) => id);
}

function source(v) {
  if (!v?.source) return '';
  if (v.source === 'set') return 'MQTT command';
  if (v.source === 'http') return 'web';
  return v.source;
}

function setForm(name, v, compact = false) {
  const input = h('input', { value: v?.value ?? '', placeholder: 'value', spellcheck: false, 'aria-label': `Value of ${name}` });
  return h('form.row.set-form', {
    onsubmit: async (e) => {
      e.preventDefault();
      await run(() => api('PUT', '/variables/' + encodeURIComponent(name), input.value, { type: 'text/plain' }), compact ? null : 'Set');
      loadLive().catch(() => {});
    },
  }, input, h('button', { type: 'submit' }, 'Set'));
}

export function variablesPage(root) {
  const list = h('div.var-list');
  const render = () => {
    const all = names();
    mount(list, all.length ? all.map((name) => {
      const v = store.variables[name];
      const cfg = store.config.variable[name];
      return h('article.card.var-card',
        h('div.card-head',
          h('a', { href: '#/variables/' + encodeURIComponent(name) }, h('h3', icon('variable'), cfg?.name || name)),
          cfg?.topic ? h('span.badge.ok', { title: cfg.topic }, 'bound') : h('span.badge', 'manual')),
        h('div.var-value', v?.value !== undefined && v.value !== '' ? v.value : h('span.muted', 'no value')),
        h('p.muted.small', h('code', `{{var:${name}}}`), v?.updated ? ` · ${ago(v.updated)} · ${source(v)}` : ''),
        v?.error && h('p.msg.error', v.error),
        !cfg?.topic && setForm(name, v, true));
    }) : h('div.empty',
      h('p', 'No variables yet. A variable is a value scene texts show with {{var:name}}: set it here, with MQTT (pixmq/variable/<name>/set) or let it follow another MQTT topic, e.g. a sensor.')));
  };
  mount(root,
    h('div.page-head', h('h1', 'Variables'),
      h('button.primary', { type: 'button', onclick: newVariable }, icon('plus'), 'New variable')),
    list);
  render();
  let last = '';
  return subscribe(() => {
    const k = JSON.stringify([store.variables, store.config.variable]);
    if (k !== last) { last = k; render(); }
  });
}

async function newVariable() {
  const name = await promptDialog('New variable', {
    placeholder: 'e.g. outside', pattern: ID_PATTERN, ok: 'Create',
    hint: 'Scenes show it with {{var:name}}. Letters, digits, - and _.',
  });
  if (!name) return;
  if (!validID(name)) { toast('Use letters, digits, - and _ only', 'error'); return; }
  if (names().includes(name)) {
    location.hash = '#/variables/' + encodeURIComponent(name);
    toast(`The variable ${name} exists already`);
    return;
  }
  await run(() => saveConfig('variable', name, { v: 1 }));
  location.hash = '#/variables/' + encodeURIComponent(name);
}

export function variablePage(root, name) {
  const doc = structuredClone(store.config.variable[name] || { v: 1 });
  let dirty = false;
  const saveBtn = h('button.primary', { type: 'button', disabled: true, onclick: async () => {
    await run(() => saveConfig('variable', name, clean(doc)), 'Saved');
    dirty = false;
    saveBtn.disabled = true;
  } }, 'Save');
  const changed = () => { dirty = true; saveBtn.disabled = false; tryQuery(); };

  const valueBox = h('div.var-value.big');
  const meta = h('p.muted');
  const err = h('p.msg.error', { hidden: true });
  const payload = h('textarea.code', { rows: 8, spellcheck: false, placeholder: 'A message as it comes on the topic, to try the query on. The last received one appears here.' });
  const result = h('div.query-result');
  let payloadTouched = false;
  payload.addEventListener('input', () => { payloadTouched = true; tryQuery(); });

  const tryQuery = debounce(async () => {
    if (!payload.value.trim()) { mount(result); return; }
    try {
      const r = await api('POST', '/query', { payload: payload.value, format: doc.format || 'auto', query: doc.query || '' });
      mount(result, h('span.label', 'Result'), h('code.ok', r.value === '' ? '(empty)' : r.value));
    } catch (e) {
      mount(result, h('span.label', 'Result'), h('span.error', e.message));
    }
  }, 300);

  const renderLive = () => {
    const v = store.variables[name];
    mount(valueBox, v?.value !== undefined && v.value !== '' ? v.value : h('span.muted', 'no value'));
    meta.textContent = v?.updated ? `Updated ${ago(v.updated)} by ${source(v)}` : '';
    err.hidden = !v?.error;
    err.textContent = v?.error ? 'The last message could not be read: ' + v.error : '';
    if (!payloadTouched && v?.payload && payload.value !== v.payload) {
      payload.value = v.payload;
      tryQuery();
    }
  };

  const used = scenesUsing(name);
  mount(root,
    h('div.page-head',
      h('a.back', { href: '#/variables', 'aria-label': 'All variables' }, icon('back')),
      h('h1', icon('variable'), doc.name || name), h('span.muted.id', `{{var:${name}}}`),
      h('div.row.push', saveBtn)),
    h('div.two-col',
      h('section.panel',
        h('h2', 'Value'),
        valueBox, meta, err,
        setForm(name, store.variables[name]),
        h('p.hint', 'Also with MQTT: ', h('code', `${'pixmq'}/variable/${name}/set`), ' (plain payload). Scenes show it with ',
          h('code', `{{var:${name}}}`), ', numbers formatted with ', h('code', `{{var:${name}|%.1f °C}}`), '.'),
        h('h2.spaced', 'Used by'),
        used.length ? h('ul.plain', used.map((s) => h('li', h('a', { href: '#/scenes/' + encodeURIComponent(s) }, sceneName(s)))))
          : h('p.muted', 'No scene shows it yet.')),
      h('section.panel',
        h('h2', 'Follow an MQTT topic'),
        h('p.hint', 'The variable takes its value from every message on this topic, e.g. from a sensor. Leave it empty to set the value by hand.'),
        field('Name', h('input', { value: doc.name || '', placeholder: name, oninput: (e) => { doc.name = e.target.value; changed(); } })),
        field('Topic', h('input', { value: doc.topic || '', placeholder: 'e.g. zigbee2mqtt/living-room', spellcheck: false, oninput: (e) => { doc.topic = e.target.value.trim(); changed(); } }),
          '+ and # work as in MQTT.'),
        h('div.row.wrap',
          field('Format', h('select', { onchange: (e) => { doc.format = e.target.value; changed(); } },
            FORMATS.map(([v, t]) => h('option', { value: v, selected: (doc.format || 'auto') === v }, t)))),
          field('Query', h('input', { value: doc.query || '', placeholder: '.temperature', spellcheck: false, oninput: (e) => { doc.query = e.target.value.trim(); changed(); } }))),
        h('p.hint', 'A path into the message: ', h('code', '.temperature'), ', ', h('code', '.sensors[0].value'), ', ', h('code', `.["key with spaces"]`),
          ' (also JSONPath style, ', h('code', '$.a.b'), '). Empty: the whole message.'),
        field('Try it', payload),
        result)),
    h('details.danger-zone',
      h('summary', 'More'),
      h('div.row.wrap',
        h('button', { type: 'button', onclick: async () => {
          await run(() => api('DELETE', '/variables/' + encodeURIComponent(name)), 'Value removed');
          loadLive().catch(() => {});
        } }, 'Remove the value'),
        h('button.danger', { type: 'button', onclick: async () => {
          if (!(await confirmDialog(`Delete the variable ${name}?${used.length ? ' Scenes that show it will show "?".' : ''}`))) return;
          await run(async () => {
            if (store.config.variable[name]) await deleteConfig('variable', name);
            if (store.variables[name]) await api('DELETE', '/variables/' + encodeURIComponent(name));
          }, 'Deleted');
          dirty = false;
          location.hash = '#/variables';
        } }, icon('trash'), 'Delete variable'))));
  renderLive();
  const unsub = subscribe(renderLive);
  const beforeUnload = (e) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
  window.addEventListener('beforeunload', beforeUnload);
  loadLive().catch(() => {});
  return () => { unsub(); window.removeEventListener('beforeunload', beforeUnload); };
}

function clean(doc) {
  const out = { v: 1 };
  for (const k of ['name', 'topic', 'query', 'format']) if (doc[k]) out[k] = doc[k];
  if (out.format === 'auto') delete out.format;
  return out;
}
