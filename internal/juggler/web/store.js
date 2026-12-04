// The data the pages show: configs, devices, screen states, assets. Live
// data (devices and screen states) is polled while the page is visible.

import { api } from './lib.js';

export const store = {
  info: {},
  config: { device: {}, scene: {}, group: {}, screen: {}, variable: {} },
  variables: {},
  devices: [],
  states: {},
  assets: [],
};

const listeners = new Set();

// subscribe calls f after every change of the store; it returns the
// function that ends the subscription.
export function subscribe(f) {
  listeners.add(f);
  return () => listeners.delete(f);
}

function changed(what) {
  for (const f of [...listeners]) f(what);
}

export async function loadAll() {
  const [info, device, scene, group, screen, variable] = await Promise.all([
    api('GET', '/info'),
    api('GET', '/config/device'),
    api('GET', '/config/scene'),
    api('GET', '/config/group'),
    api('GET', '/config/screen'),
    api('GET', '/config/variable').catch(() => ({})),
  ]);
  store.info = info;
  store.config = { device, scene, group, screen, variable };
  await Promise.all([loadLive(), loadAssets()]);
  changed('all');
}

let lastLive = '';
export async function loadLive() {
  const [devices, states, variables] = await Promise.all([
    api('GET', '/devices'), api('GET', '/screens'), api('GET', '/variables').catch(() => ({})),
  ]);
  devices?.sort((a, b) => a.id.localeCompare(b.id));
  const key = JSON.stringify([devices, states, variables]);
  if (key === lastLive) return;
  lastLive = key;
  store.devices = devices || [];
  store.states = states || {};
  store.variables = variables || {};
  changed('live');
}

export async function loadAssets() {
  if (!store.info.uploads) {
    store.assets = [];
    return;
  }
  const list = await api('GET', '/assets');
  list.sort((a, b) => (b.created || '').localeCompare(a.created || ''));
  store.assets = list;
  changed('assets');
}

export async function loadConfig(kind) {
  store.config[kind] = await api('GET', '/config/' + kind);
  changed('config');
}

// saveConfig writes a config document. The Juggler sees it through MQTT a
// moment later, so the local copy is updated right away.
export async function saveConfig(kind, id, doc) {
  await api('PUT', `/config/${kind}/${encodeURIComponent(id)}`, doc);
  store.config[kind] = { ...store.config[kind], [id]: doc };
  changed('config');
  setTimeout(() => loadConfig(kind).catch(() => {}), 800);
}

export async function deleteConfig(kind, id) {
  await api('DELETE', `/config/${kind}/${encodeURIComponent(id)}`);
  const docs = { ...store.config[kind] };
  delete docs[id];
  store.config[kind] = docs;
  changed('config');
  setTimeout(() => loadConfig(kind).catch(() => {}), 800);
}

export async function command(screen, cmd, value) {
  const r = await api('POST', `/screens/${encodeURIComponent(screen)}/cmd/${cmd}`, String(value), { type: 'text/plain' });
  setTimeout(() => {
    loadLive().catch(() => {});
    loadConfig('screen').catch(() => {});
  }, 400);
  return r;
}

let timer = null;
let fast = 0;
export function startPolling() {
  const tick = async () => {
    if (!document.hidden) await loadLive().catch(() => {});
    timer = setTimeout(tick, fast > 0 ? 1000 : 3000);
  };
  if (!timer) timer = setTimeout(tick, 3000);
}

// pollFast makes live data come every second (e.g. while upload progress
// is shown); the returned function ends that.
export function pollFast() {
  fast++;
  clearTimeout(timer);
  timer = null;
  startPolling();
  return () => { fast = Math.max(fast - 1, 0); };
}

// names

export function deviceName(id) {
  const c = store.config.device[id];
  if (c?.name) return c.name;
  const d = store.devices.find((x) => x.id === id);
  return d?.info?.name || id;
}

export function screenName(id) {
  const g = store.config.group[id];
  if (g) return g.name || id;
  return deviceName(id);
}

export function sceneName(id) {
  return store.config.scene[id]?.name || id;
}

export function groupMembers(g) {
  return (g?.members || []).map((m) => (typeof m === 'string' ? { device: m, x: 0, y: 0 } : m));
}

// screenIDs are all screens that exist or could exist: every display and
// every group, configured or not.
export function screenIDs() {
  const ids = new Set([
    ...store.devices.map((d) => d.id),
    ...Object.keys(store.config.group),
    ...Object.keys(store.config.screen),
  ]);
  return [...ids].sort((a, b) => {
    const ga = a in store.config.group, gb = b in store.config.group;
    if (ga !== gb) return ga ? -1 : 1;
    return screenName(a).localeCompare(screenName(b));
  });
}

// controllingGroup returns the configured group screen that controls a
// display, if any (the first by ID, like the Juggler).
export function controllingGroup(device) {
  return Object.keys(store.config.group).sort().find((g) =>
    store.config.screen[g] && groupMembers(store.config.group[g]).some((m) => m.device === device));
}

export function deviceSize(id) {
  return store.config.device[id]?.size || store.devices.find((d) => d.id === id)?.size || 32;
}

export function canvasSize(screen) {
  const g = store.config.group[screen];
  if (!g) {
    const s = deviceSize(screen);
    return [s, s];
  }
  const members = groupMembers(g);
  if (g.type !== 'tiled') {
    const s = members.length ? deviceSize(members[0].device) : 32;
    return [s, s];
  }
  let w = 0, hh = 0;
  for (const m of members) {
    const s = deviceSize(m.device);
    w = Math.max(w, m.x + s);
    hh = Math.max(hh, m.y + s);
  }
  return [w || 32, hh || 32];
}
