// The web interface: navigation and routing. Pages live in their own
// modules; each exports a function (root, params) that fills root and may
// return a cleanup function.

import { h, icon, mount, toast } from './lib.js';
import { store, loadAll, startPolling, subscribe } from './store.js';
import { screensPage, screenPage } from './screens.js';
import { scenesPage, scenePage } from './scenes.js';
import { groupsPage, groupPage } from './groups.js';
import { devicesPage, devicePage } from './devices.js';
import { assetsPage } from './assets.js';
import { variablesPage, variablePage } from './variables.js';
import { relaysPage } from './relays.js';

const routes = [
  { path: 'screens', label: 'Screens', icon: 'screen', list: screensPage, item: screenPage },
  { path: 'scenes', label: 'Scenes', icon: 'scene', list: scenesPage, item: scenePage },
  { path: 'groups', label: 'Groups', icon: 'group', list: groupsPage, item: groupPage },
  { path: 'displays', label: 'Displays', icon: 'device', list: devicesPage, item: devicePage },
  { path: 'relays', label: 'Relays', icon: 'relay', list: relaysPage },
  { path: 'variables', label: 'Variables', icon: 'variable', list: variablesPage, item: variablePage },
  { path: 'images', label: 'Images', icon: 'image', list: assetsPage },
];

const main = h('main', { id: 'main' });
const nav = h('nav.nav', { 'aria-label': 'Sections' });
const version = h('span.version');
let cleanup = null;

function layout() {
  document.body.append(
    h('div.app',
      h('header.top',
        h('a.brand', { href: '#/screens' }, h('span.logo', { 'aria-hidden': 'true' }), 'PixMQ'),
        nav,
        version),
      main));
}

function renderNav(current) {
  mount(nav, routes.map((r) =>
    h('a', { href: '#/' + r.path, class: r.path === current ? 'active' : '', 'aria-current': r.path === current ? 'page' : null },
      icon(r.icon), h('span', r.label))));
}

function route() {
  const [, section = 'screens', ...rest] = location.hash.replace(/^#/, '').split('/');
  const r = routes.find((x) => x.path === section) || routes[0];
  const id = rest.length ? decodeURIComponent(rest.join('/')) : null;
  renderNav(r.path);
  if (cleanup) cleanup();
  cleanup = null;
  main.replaceChildren();
  window.scrollTo(0, 0);
  const page = id !== null && r.item ? r.item : r.list;
  try {
    cleanup = page(main, id) || null;
  } catch (e) {
    console.error(e);
    mount(main, h('div.empty', h('p', 'This page failed: ' + e.message)));
  }
}

async function start() {
  layout();
  mount(main, h('div.loading', 'Loading…'));
  try {
    await loadAll();
  } catch (e) {
    mount(main, h('div.empty', h('h2', 'The Juggler does not answer'), h('p', e.message)));
    return;
  }
  version.textContent = store.info.version || '';
  subscribe((what) => { if (what === 'all') version.textContent = store.info.version || ''; });
  window.addEventListener('hashchange', route);
  route();
  startPolling();
}

window.addEventListener('unhandledrejection', (e) => {
  if (e.reason && !e.reason.shown) console.error(e.reason);
});

start().catch((e) => toast(e.message, 'error'));
