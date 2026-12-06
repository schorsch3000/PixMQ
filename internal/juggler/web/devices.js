// Displays: what the relays found, and the per-display settings.

import { h, icon, mount, api, run, toast, field, select, toggle, confirmDialog, ago, debounce, pixels, thumb } from './lib.js';
import { pickAsset } from './assets.js';
import { store, subscribe, saveConfig, deviceName, controllingGroup, screenName, pollFast } from './store.js';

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

// reconnectButton asks the relays to try a disconnected display now
// instead of after their waiting time; null for other displays.
const reconnecting = new Map(); // device ID -> when it was asked
function reconnectButton(d) {
  if (!d?.info?.mac || d.status?.connected || store.config.device[d.id]?.enabled === false) {
    reconnecting.delete(d?.id);
    return null;
  }
  const busy = Date.now() - (reconnecting.get(d.id) || 0) < 30000;
  return h('button.small', {
    type: 'button', disabled: busy,
    title: 'The relays try again right away instead of after their waiting time',
    onclick: async (e) => {
      e.currentTarget.disabled = true;
      reconnecting.set(d.id, Date.now());
      try {
        await api('POST', `/devices/${encodeURIComponent(d.id)}/reconnect`);
        toast('Asked the relays to connect it');
      } catch (err) {
        reconnecting.delete(d.id);
        toast(err.message, 'error');
      }
    },
  }, icon('refresh'), busy ? 'Connecting…' : 'Reconnect now');
}

export function devicesPage(root) {
  const table = h('div.table-wrap');
  const render = () => {
    mount(table, store.devices.length ? h('table',
      h('thead', h('tr', ['Display', 'ID', 'Status', 'Activity', 'Firmware', 'Size', 'Since'].map((t) => h('th', t)))),
      h('tbody', store.devices.map((d) => {
        const ad = advertisement(d);
        return h('tr',
          h('td', h('a', { href: '#/displays/' + encodeURIComponent(d.id) }, icon('device'), deviceName(d.id))),
          h('td.mono', d.id),
          h('td', h('span.row', status(d), reconnectButton(d))),
          h('td', activityChip(d)),
          h('td', ad.firmware || '–'),
          h('td', d.size ? `${d.size}×${d.size}` : '–'),
          h('td.muted', d.status?.since ? ago(d.status.since) : ''));
      }))) : h('div.empty', h('p', 'No displays yet. Start a relay near them; they show up within a minute.')));
  };
  mount(root, h('div.page-head', h('h1', 'Displays')), table);
  render();
  const slow = pollFast();
  const unsub = subscribe(render);
  return () => { unsub(); slow(); };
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
  const activityBox = h('div.activity');
  const renderFacts = () => {
    const d = store.devices.find((x) => x.id === id);
    mount(activityBox, d ? activityDetail(d) : h('p.muted', 'Not seen by a relay.'));
    const ad = d ? advertisement(d) : {};
    const group = controllingGroup(id);
    mount(facts,
      h('dt', 'Status'), h('dd', d ? h('span.row', status(d), reconnectButton(d)) : h('span.badge.bad', 'not seen')),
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

  const colours = colourPanel(id, doc, () => { dirty = false; saveBtn.disabled = true; });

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
        field('Largest upload (KB)', h('input', { type: 'number', min: 0, step: 4, value: doc.max_kb ?? '', placeholder: 'no limit', oninput: (e) => set('max_kb', e.target.value === '' ? undefined : +e.target.value) }),
          'Bigger animations lose every second frame until they fit. Uploads run at about 4 KB/s and freeze the display meanwhile.'),
        field('Panel size', h('input', { type: 'number', value: doc.size ?? '', placeholder: 'from the display', oninput: (e) => set('size', e.target.value === '' ? undefined : +e.target.value) }),
          'Filled in from the display; change only if it is wrong.'),
        h('div.field', h('span.label', 'Relay'), enabled)),
      h('div.stack', h('section.panel', h('h2', 'Activity'), activityBox), h('section.panel', h('h2', 'Display'), facts))),
    colours.el);
  renderFacts();
  const unsub = subscribe(renderFacts);
  const slow = pollFast();
  const beforeUnload = (e) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
  window.addEventListener('beforeunload', beforeUnload);
  return () => { unsub(); slow(); window.removeEventListener('beforeunload', beforeUnload); colours.stop(); };
}

// Colour calibration: white balance and gamma, tried live on the display.

const PRESETS = [
  ['None', [255, 255, 255]],
  ['Typical LED strip', [255, 176, 240]],
  ['Typical pixel string', [255, 224, 140]],
  ['Less blue', [255, 235, 200]],
];
const CHANNELS = [['Red', '#ff5d73'], ['Green', '#3ddc97'], ['Blue', '#59a8ff']];

function colourPanel(id, doc, onSaved) {
  const saved = () => ({ wb: [...(store.config.device[id]?.white_balance || [255, 255, 255])], gamma: store.config.device[id]?.gamma ?? 2.2 });
  let wb = [...(doc.white_balance || [255, 255, 255])];
  let gamma = doc.gamma ?? 2.2;
  let url = '';
  let active = false;
  const [w] = [store.devices.find((d) => d.id === id)?.size || doc.size || 32];

  const status = h('p.hint');
  const reference = pixels({ class: 'calib-ref' });
  const loadReference = async () => {
    try {
      const blob = url ? await api('GET', '/assets/' + url.slice(6)) : await api('GET', '/testcard?size=' + w);
      reference.src = URL.createObjectURL(blob);
    } catch (e) { toast(e.message, 'error'); }
  };

  const send = async () => {
    try {
      await api('POST', `/devices/${encodeURIComponent(id)}/calibrate`, { white_balance: wb, gamma, url });
      active = true;
      status.textContent = 'The display shows the picture with these values. Compare it with the one here, then save or cancel.';
      buttons();
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  const sendSoon = debounce(send, 250);
  const end = async () => {
    if (!active) return;
    active = false;
    await api('DELETE', `/devices/${encodeURIComponent(id)}/calibrate`).catch(() => {});
    status.textContent = '';
    buttons();
  };

  const sliders = h('div.calib-sliders');
  const renderSliders = () => mount(sliders,
    CHANNELS.map(([name, col], i) => h('label.calib-slider',
      h('span.label', name),
      h('input', { type: 'range', min: 0, max: 255, value: wb[i], style: { accentColor: col }, oninput: (e) => { wb[i] = +e.target.value; out[i].textContent = wb[i]; changed(); } }),
      out[i] = h('output', wb[i]))),
    h('label.calib-slider',
      h('span.label', 'Gamma'),
      h('input', { type: 'range', min: 1, max: 3, step: 0.1, value: gamma, oninput: (e) => { gamma = +e.target.value; gOut.textContent = gamma.toFixed(1); changed(); } }),
      gOut = h('output', gamma.toFixed(1))));
  const out = [];
  let gOut;
  const changed = () => {
    doc.white_balance = wb.every((v) => v === 255) ? undefined : [...wb];
    if (doc.white_balance === undefined) delete doc.white_balance;
    if (gamma === 2.2) delete doc.gamma; else doc.gamma = gamma;
    sendSoon();
  };

  const actions = h('div.row.wrap');
  const buttons = () => mount(actions,
    active
      ? [h('button.primary', { type: 'button', onclick: save }, 'Save'), h('button', { type: 'button', onclick: cancel }, 'Cancel')]
      : h('button.primary', { type: 'button', onclick: send }, icon('play'), 'Show on the display'));
  const save = async () => {
    await run(() => saveConfig('device', id, doc), 'Saved');
    await end();
    onSaved();
  };
  const cancel = async () => {
    const s = saved();
    wb = s.wb; gamma = s.gamma;
    if (s.wb.every((v) => v === 255)) delete doc.white_balance; else doc.white_balance = [...s.wb];
    if (s.gamma === 2.2) delete doc.gamma; else doc.gamma = s.gamma;
    renderSliders();
    await end();
  };

  const pictureChoice = h('div.row.wrap',
    h('button', { type: 'button', onclick: () => { url = ''; loadReference(); if (active) send(); } }, 'Test card'),
    h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) { url = u; loadReference(); if (active) send(); } } }, icon('image'), 'Your own picture'));

  renderSliders();
  buttons();
  loadReference();
  const el = h('section.panel.calibration',
    h('h2', 'Colours'),
    h('p.hint', 'Many panels show white bluish: their green and blue LEDs are brighter than the red ones. Lower green and blue until white and skin tones look right next to your monitor, then the other colours follow.'),
    h('div.calib-layout',
      h('div.calib-picture', h('div.preview-frame', reference), h('p.hint', 'How it should look'), pictureChoice),
      h('div.calib-controls',
        sliders,
        h('div.chips', h('span.hint', 'Starting points:'), PRESETS.map(([name, v]) =>
          h('button.chip', { type: 'button', onclick: () => { wb = [...v]; renderSliders(); changed(); } }, name))),
        actions,
        status)));

  const leave = () => {
    if (active) fetch(`/api/v1/devices/${encodeURIComponent(id)}/calibrate`, { method: 'DELETE', keepalive: true, headers: tokenHeader() });
  };
  window.addEventListener('beforeunload', leave);
  return { el, stop: () => { window.removeEventListener('beforeunload', leave); if (active) end(); } };
}

function tokenHeader() {
  try {
    const t = localStorage.getItem('pixmq-token');
    return t ? { Authorization: 'Bearer ' + t } : {};
  } catch { return {}; }
}

// --- activity ---

const RATE = 4200; // bytes per second a display takes

// state sums up what a display is doing, most important first.
function activityState(d) {
  const a = { bytes: 0, total: 0, waiting: 0, ...d.activity }; // the API leaves out zeros
  if (store.config.device[d.id]?.enabled === false) return { kind: 'off', label: 'disabled' };
  if (!d.status?.connected) return { kind: 'bad', label: 'disconnected' };
  if (a.op === 'upload') {
    const p = a.total ? a.bytes / a.total : 0;
    return { kind: 'busy', label: `uploading ${a.detail}`, progress: p, a };
  }
  if (a.op === 'command') return { kind: 'busy', label: a.detail || 'command', a };
  if (d.calibrating) return { kind: 'warn', label: 'calibrating' };
  if (d.preparing) return { kind: 'busy', label: 'preparing content' };
  return { kind: 'idle', label: 'idle' };
}

function activityChip(d) {
  const s = activityState(d);
  return h('span.activity-chip', { class: s.kind },
    s.kind === 'busy' && h('span.spinner', { 'aria-hidden': 'true' }),
    s.label,
    s.progress !== undefined && h('span.mini-bar', h('span', { style: { width: Math.round(s.progress * 100) + '%' } })),
    s.progress !== undefined && ` ${Math.round(s.progress * 100)} %`,
    s.a?.waiting > 0 && h('span.muted', ` +${s.a.waiting} waiting`));
}

function kb(n) { return n < 1024 ? n + ' B' : (n / 1024).toFixed(n < 10240 ? 1 : 0) + ' KB'; }
function secs(s) { return s < 60 ? Math.round(s) + ' s' : Math.floor(s / 60) + ' min ' + Math.round(s % 60) + ' s'; }

function activityDetail(d) {
  const s = activityState(d);
  const a = { bytes: 0, total: 0, waiting: 0, ...d.activity }; // the API leaves out zeros
  const rows = [];
  rows.push(h('div.activity-now', activityChip(d)));
  if (a.op === 'upload' && a.total) {
    const elapsed = (Date.now() - new Date(a.started)) / 1000;
    const rate = elapsed > 1 && a.bytes > 0 ? a.bytes / elapsed : RATE;
    rows.push(h('div.progress', { role: 'progressbar', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': Math.round(s.progress * 100) },
      h('span', { style: { width: (s.progress * 100).toFixed(1) + '%' } })));
    rows.push(h('p.muted', `${kb(a.bytes)} of ${kb(a.total)} · ${secs(elapsed)} so far · about ${secs((a.total - a.bytes) / rate)} left` +
      (a.attempt > 1 ? ` · attempt ${a.attempt}` : '')));
    rows.push(h('p.hint', 'The display stands still while it receives data.'));
  }
  if (a.waiting > 0) rows.push(h('p.muted', `${a.waiting} more operation${a.waiting > 1 ? 's' : ''} waiting for the display`));
  if (d.preparing && s.label !== 'preparing content') rows.push(h('p.muted', 'The Juggler is also preparing the next content.'));
  if (d.calibrating) rows.push(h('p.muted', 'The colour calibration has the display; its screen is paused.'));

  const facts = [];
  if (d.screen) {
    const st = store.states[d.screen] || {};
    facts.push(h('dt', 'Shows'), h('dd', h('a', { href: '#/screens/' + encodeURIComponent(d.screen) }, screenName(d.screen)),
      st.mode === 'interactive' ? ' · interactive' : st.scene ? ` · ${st.scene} (${st.playback || '…'})` : ''));
  } else {
    facts.push(h('dt', 'Shows'), h('dd.muted', 'no screen config'));
  }
  if (a.last_upload) {
    const u = a.last_upload;
    facts.push(h('dt', 'Last upload'), h('dd', `${u.target}, ${kb(u.bytes)}, ${u.already ? 'already on the display' : secs(u.took_ns / 1e9)} · ${ago(u.at)}`));
  }
  if (a.last_error) {
    facts.push(h('dt', 'Last error'), h('dd.error', `${a.last_error.op}: ${a.last_error.error} · ${ago(a.last_error.at)}`));
  }
  rows.push(h('dl.facts', facts));
  return rows;
}
