// Relays: the Bluetooth bridges, which displays each holds and which it
// can see.

import { h, icon, mount, api, ago, run, confirmDialog } from './lib.js';
import { subscribe, deviceName, pollFast } from './store.js';

// signal draws an RSSI as bars: -55 dB and better is excellent, below -85
// poor.
function signal(rssi) {
  if (!rssi) return h('span.muted', '–');
  const level = rssi >= -60 ? 4 : rssi >= -70 ? 3 : rssi >= -80 ? 2 : 1;
  return h('span.signal', { title: `${rssi} dB` },
    h('span.bars', [1, 2, 3, 4].map((i) => h('span', { class: i <= level ? 'on' : '' }))),
    `${rssi} dB`);
}

function relayCard(r, reload) {
  const state = !r.known ? h('span.badge.warn', 'no status') : r.online ? h('span.badge.ok', 'online') : h('span.badge.bad', 'offline');
  const free = r.sees.filter((s) => !s.held_by);
  const elsewhere = r.sees.filter((s) => s.held_by && s.held_by !== r.id);
  return h('article.card.relay-card',
    h('div.card-head', h('h3', icon('relay'), r.id, h('span.version-tag', { title: 'relay version' }, r.version || 'version unknown')), state),
    h('p.muted.small', r.adapter ? `adapter ${r.adapter}` : '\u00a0'),
    h('h4', `Connected displays (${r.displays.length})`),
    r.displays.length
      ? h('ul.relay-list', r.displays.map((d) => h('li',
        h('a', { href: '#/displays/' + encodeURIComponent(d.id) }, icon('device'), deviceName(d.id)),
        signal(d.rssi),
        h('span.muted', { title: new Date(d.since).toLocaleString() }, ago(d.since)))))
      : h('p.muted', r.online ? 'None.' : '–'),
    (free.length > 0 || elsewhere.length > 0) && [
      h('h4', 'Also in range'),
      h('ul.relay-list', [...free, ...elsewhere].map((s) => h('li',
        h('a', { href: '#/displays/' + encodeURIComponent(s.id) }, icon('device'), deviceName(s.id)),
        signal(s.rssi),
        h('span.muted', s.held_by ? `held by ${s.held_by}` : 'free', ' · seen ', ago(s.at))))),
    ],
    !r.online && h('div.row.card-foot',
      h('button.danger.small', {
        type: 'button',
        onclick: async () => {
          if (!(await confirmDialog(`Forget the relay ${r.id}? Its status and what its scans saw are removed from the broker. It shows up again when it comes back online.`, { ok: 'Forget' }))) return;
          await run(() => api('DELETE', '/relays/' + encodeURIComponent(r.id)), `${r.id} forgotten`);
          reload();
        },
      }, icon('trash'), 'Forget')));
}

export function relaysPage(root) {
  const grid = h('div.cards.relays');
  let last = '';
  const load = async () => {
    try {
      const relays = await api('GET', '/relays');
      const k = JSON.stringify(relays);
      if (k === last) return;
      last = k;
      mount(grid, relays.length ? relays.map((r) => relayCard(r, () => { last = ''; load(); }))
        : h('div.empty', h('p', 'No relay has reported yet. Start pixmq-relay near your displays.')));
    } catch (e) {
      mount(grid, h('p.msg.error', e.message));
    }
  };
  mount(root,
    h('div.page-head', h('h1', 'Relays')),
    h('p.hint', 'Each relay connects the displays it can reach. A connected display stops advertising, so other relays only see it while it is free; "also in range" shows what their scans found, with the signal of that moment.'),
    grid);
  load();
  const slow = pollFast();
  const unsub = subscribe((what) => { if (what === 'live') load(); });
  return () => { unsub(); slow(); };
}
