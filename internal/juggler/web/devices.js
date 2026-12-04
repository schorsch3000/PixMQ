// Displays: what the relays found, and the per-display settings.

import { h, icon, mount, run, field, select, toggle, confirmDialog, ago } from './lib.js';
import { store, subscribe, saveConfig, deviceName, controllingGroup, screenName } from './store.js';

// advertisement reads firmware and panel type from the manufacturer data
// (see idm.ParseAdvertisement).
function advertisement(d) {
  const hex = d.info?.manufacturer_data?.['5254'];
  if (!hex || hex.length < 10) return {};
  const b = hex.match(/../g).map((x) => parseInt(x, 16));
  return { firmware: `${b[3]}.${String(b[4]).padStart(2, '0')}`, size: { 1: 16, 3: 32, 4: 64 }[b[2]] };
}

function status(d) {
  if (store.config.device[d.id]?.enabled === false) return h('span.badge.warn', 'disabled');
  return d.status?.connected
    ? h('span.badge.ok', `${d.status.relay}${d.status.rssi ? ` · ${d.status.rssi} dB` : ''}`)
    : h('span.badge.bad', 'disconnected');
}

export function devicesPage(root) {
  const table = h('div.table-wrap');
  const render = () => {
    mount(table, store.devices.length ? h('table',
      h('thead', h('tr', ['Display', 'ID', 'Status', 'Firmware', 'Size', 'Since'].map((t) => h('th', t)))),
      h('tbody', store.devices.map((d) => {
        const ad = advertisement(d);
        return h('tr',
          h('td', h('a', { href: '#/displays/' + encodeURIComponent(d.id) }, icon('device'), deviceName(d.id))),
          h('td.mono', d.id),
          h('td', status(d)),
          h('td', ad.firmware || '–'),
          h('td', d.size ? `${d.size}×${d.size}` : '–'),
          h('td.muted', d.status?.since ? ago(d.status.since) : ''));
      }))) : h('div.empty', h('p', 'No displays yet. Start a relay near them; they show up within a minute.')));
  };
  mount(root, h('div.page-head', h('h1', 'Displays')), table);
  render();
  return subscribe(render);
}

export function devicePage(root, id) {
  const doc = structuredClone(store.config.device[id] || { v: 1 });
  doc.v = 1;
  let dirty = false;
  const saveBtn = h('button.primary', { type: 'button', disabled: true, onclick: async () => {
    await run(() => saveConfig('device', id, doc), 'Saved');
    dirty = false;
    saveBtn.disabled = true;
  } }, 'Save');
  const set = (k, v) => {
    if (v === undefined || v === '' || (typeof v === 'number' && isNaN(v))) delete doc[k];
    else doc[k] = v;
    dirty = true;
    saveBtn.disabled = false;
  };
  const facts = h('dl.facts');
  const renderFacts = () => {
    const d = store.devices.find((x) => x.id === id);
    const ad = d ? advertisement(d) : {};
    const group = controllingGroup(id);
    mount(facts,
      h('dt', 'Status'), h('dd', d ? status(d) : h('span.badge.bad', 'not seen')),
      d?.status?.since && [h('dt', 'Since'), h('dd', new Date(d.status.since).toLocaleString())],
      h('dt', 'Bluetooth name'), h('dd', d?.info?.name || '–'),
      h('dt', 'Address'), h('dd.mono', d?.info?.mac || '–'),
      h('dt', 'Firmware'), h('dd', ad.firmware || '–'),
      h('dt', 'Panel'), h('dd', d?.size ? `${d.size} × ${d.size}` : ad.size ? `${ad.size} × ${ad.size}` : '–'),
      h('dt', 'Screen'), h('dd', group
        ? ['controlled by ', h('a', { href: '#/screens/' + encodeURIComponent(group) }, screenName(group))]
        : h('a', { href: '#/screens/' + encodeURIComponent(id) }, store.config.screen[id] ? 'settings' : 'not set up')));
  };

  const enabled = toggle(doc.enabled !== false, async (on) => {
    if (!on && !(await confirmDialog('Disable this display? The relay disconnects it and leaves it alone, e.g. for the official app.', { ok: 'Disable', danger: false }))) {
      enabled.querySelector('input').checked = true;
      return;
    }
    set('enabled', on ? undefined : false);
  }, 'Connected by the relays');

  mount(root,
    h('div.page-head',
      h('a.back', { href: '#/displays', 'aria-label': 'All displays' }, icon('back')),
      h('h1', icon('device'), deviceName(id)), h('span.muted.id', id),
      h('div.row.push', saveBtn)),
    h('div.two-col',
      h('section.panel',
        h('h2', 'Settings'),
        field('Name', h('input', { value: doc.name || '', placeholder: id, oninput: (e) => set('name', e.target.value.trim()) }), 'Shown here and in Home Assistant.'),
        field('Rotation', select([[0, '0°'], [90, '90° clockwise'], [180, '180°'], [270, '270° clockwise']].map(([v, t]) => [String(v), t]), String(doc.rotation || 0),
          { onchange: (e) => set('rotation', +e.target.value || undefined) }), 'How every picture is turned, for displays hanging sideways.'),
        field('Colour correction (gamma)', h('input', { type: 'number', step: 0.1, min: 1, max: 4, value: doc.gamma ?? '', placeholder: '2.2', oninput: (e) => set('gamma', e.target.value === '' ? undefined : +e.target.value) }),
          '2.2 by default; 1 turns it off.'),
        field('Largest upload (KB)', h('input', { type: 'number', min: 0, step: 4, value: doc.max_kb ?? '', placeholder: 'no limit', oninput: (e) => set('max_kb', e.target.value === '' ? undefined : +e.target.value) }),
          'Bigger animations lose every second frame until they fit. Uploads run at about 4 KB/s and freeze the display meanwhile.'),
        field('Panel size', h('input', { type: 'number', value: doc.size ?? '', placeholder: 'from the display', oninput: (e) => set('size', e.target.value === '' ? undefined : +e.target.value) }),
          'Filled in from the display; change only if it is wrong.'),
        h('div.field', h('span.label', 'Relay'), enabled)),
      h('section.panel', h('h2', 'Display'), facts)));
  renderFacts();
  const unsub = subscribe(renderFacts);
  const beforeUnload = (e) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
  window.addEventListener('beforeunload', beforeUnload);
  return () => { unsub(); window.removeEventListener('beforeunload', beforeUnload); };
}
