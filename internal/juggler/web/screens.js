// Screens: what every display and group shows, its controls, and the
// drawing tools of interactive mode.

import { h, icon, mount, api, run, toast, img, field, select, toggle, debounce, confirmDialog, ago, pixels } from './lib.js';
import {
  store, subscribe, command, saveConfig, deleteConfig, screenIDs, screenName, sceneName, deviceName,
  controllingGroup, groupMembers, canvasSize, loadLive,
} from './store.js';
import { drawStudio } from './draw.js';

// preview is a live picture of a screen; it reloads when the screen's
// state or config changes, and every minute (clocks).
function preview(id, cls = '') {
  const [w, hh] = canvasSize(id);
  const el = pixels({ class: cls, style: { aspectRatio: `${w} / ${hh}` } });
  const frame = h('div.preview-frame', { class: cls }, el);
  let key = '';
  let url = null;
  const load = async (force) => {
    const cfg = store.config.screen[id];
    const st = store.states[id];
    const k = JSON.stringify([cfg, st?.since, st?.layers, st?.scene, store.config.scene[cfg?.scene]]);
    if (!force && k === key) return;
    key = k;
    if (!cfg) {
      frame.classList.add('off');
      return;
    }
    try {
      const blob = await api('GET', `/screens/${encodeURIComponent(id)}/preview`);
      if (url) URL.revokeObjectURL(url);
      url = URL.createObjectURL(blob);
      el.src = url;
      frame.classList.remove('broken');
    } catch {
      frame.classList.add('broken');
    }
  };
  load(true);
  const unsub = subscribe(() => load(false));
  const timer = setInterval(() => { if (!document.hidden) load(true); }, 60000);
  frame.stop = () => { unsub(); clearInterval(timer); if (url) URL.revokeObjectURL(url); };
  frame.reload = () => load(true);
  return frame;
}

function statusBadges(id) {
  const g = store.config.group[id];
  if (g) {
    const members = groupMembers(g);
    const up = members.filter((m) => store.devices.find((d) => d.id === m.device)?.status?.connected).length;
    return h('span.badge', { class: up === members.length ? 'ok' : up ? 'warn' : 'bad' },
      `${g.type || 'group'} · ${up}/${members.length} connected`);
  }
  const d = store.devices.find((x) => x.id === id);
  if (!d) return h('span.badge.bad', 'not found');
  if (!d.status?.connected) return h('span.badge.bad', 'disconnected');
  return h('span.badge.ok', { title: `since ${new Date(d.status.since).toLocaleString()}` },
    `${d.status.relay}${d.status.rssi ? ` · ${d.status.rssi} dB` : ''}`);
}

// controls are power, brightness, mode and scene of a screen.
function controls(id, { compact = false } = {}) {
  const cfg = store.config.screen[id] || {};
  const st = store.states[id] || {};
  const scenes = Object.keys(store.config.scene).sort((a, b) => sceneName(a).localeCompare(sceneName(b)));
  const power = cfg.power ?? st.power ?? true;
  const brightness = cfg.brightness || st.brightness || 100;

  const bValue = h('output', brightness + '%');
  const setBrightness = debounce((v) => run(() => command(id, 'brightness', v)), 250);
  const slider = h('input', {
    type: 'range', min: 5, max: 100, step: 5, value: brightness, 'aria-label': 'Brightness',
    oninput: (e) => { bValue.textContent = e.target.value + '%'; setBrightness(e.target.value); },
  });

  const mode = cfg.mode || 'scene';
  const modeSwitch = h('div.segmented', { role: 'radiogroup', 'aria-label': 'Mode' },
    [['scene', 'Scene'], ['interactive', 'Interactive']].map(([m, label]) =>
      h('button', {
        type: 'button', role: 'radio', 'aria-checked': String(m === mode), class: m === mode ? 'on' : '',
        onclick: () => m !== mode && run(() => command(id, 'mode', m)),
      }, label)));

  const sceneSelect = select([['', scenes.length ? 'Choose a scene…' : 'No scenes yet'], ...scenes.map((s) => [s, sceneName(s)])],
    mode === 'scene' ? cfg.scene || '' : '', {
      'aria-label': 'Scene',
      onchange: (e) => e.target.value && run(() => command(id, 'scene', e.target.value)),
    });

  return h('div.controls' + (compact ? '.compact' : ''),
    h('div.row',
      toggle(power, (on) => run(() => command(id, 'power', on ? 'on' : 'off')), null),
      h('span.slider', icon('sun'), slider, bValue)),
    h('div.row', modeSwitch, mode === 'scene' && sceneSelect));
}

function messages(id) {
  const st = store.states[id] || {};
  return [
    st.error && h('p.msg.error', st.error),
    st.warning && h('p.msg.warn', st.warning),
  ];
}

function setupButtons(id) {
  const scenes = Object.keys(store.config.scene);
  return h('div.setup',
    h('p.muted', 'Not set up yet.'),
    h('div.row',
      scenes.length > 0 && h('button.primary', {
        onclick: () => run(() => saveConfig('screen', id, { v: 1, mode: 'scene', scene: scenes.sort()[0] })),
      }, icon('scene'), 'Show a scene'),
      h('button', { onclick: () => run(() => saveConfig('screen', id, { v: 1, mode: 'interactive' })) }, icon('brush'), 'Interactive')));
}

// screensPage is the dashboard: a card per screen.
export function screensPage(root) {
  const grid = h('div.cards');
  let previews = [];
  const render = () => {
    previews.forEach((p) => p.stop());
    previews = [];
    const ids = screenIDs();
    mount(grid, ids.length ? ids.map((id) => {
      const group = controllingGroup(id);
      const configured = id in store.config.screen;
      const p = preview(id);
      previews.push(p);
      return h('article.card.screen-card',
        h('a.card-link', { href: '#/screens/' + encodeURIComponent(id) },
          p,
          h('div.card-head',
            h('h3', id in store.config.group ? icon('group') : icon('screen'), screenName(id)),
            statusBadges(id))),
        group && h('p.muted', 'Controlled by group ', h('a', { href: '#/screens/' + encodeURIComponent(group) }, screenName(group))),
        !group && (configured ? controls(id, { compact: true }) : setupButtons(id)),
        messages(id));
    }) : h('div.empty', h('p', 'No displays found yet. A relay publishes them within a minute after it starts.')));
  };
  mount(root, h('div.page-head', h('h1', 'Screens')), grid);
  render();
  let last = '';
  const unsub = subscribe(() => {
    // re-render only when something the cards show changed
    const k = JSON.stringify([store.config, store.devices.map((d) => [d.id, d.status]), store.states]);
    if (k !== last) { last = k; render(); }
  });
  return () => { unsub(); previews.forEach((p) => p.stop()); };
}

// screenPage shows one screen with all its controls.
export function screenPage(root, id) {
  let p = null;
  let studio = null;
  const side = h('div.screen-side');
  const body = h('div.screen-body');

  const render = () => {
    const cfg = store.config.screen[id];
    const st = store.states[id] || {};
    const group = controllingGroup(id);
    const isGroup = id in store.config.group;

    const info = h('dl.facts',
      isGroup ? [
        h('dt', 'Group'), h('dd', h('a', { href: '#/groups/' + encodeURIComponent(id) }, store.config.group[id].type || 'group')),
        h('dt', 'Members'), h('dd', groupMembers(store.config.group[id]).map((m) => deviceName(m.device)).join(', ') || '–'),
      ] : [
        h('dt', 'Display'), h('dd', h('a', { href: '#/displays/' + encodeURIComponent(id) }, id)),
      ],
      st.mode === 'scene' && [
        h('dt', 'Playback'), h('dd', st.playback === 'live' ? 'live, from the Juggler' : st.playback === 'stored' ? `stored in the display${st.items ? `, ${st.items} items` : ''}` : '–'),
      ],
      st.since && [h('dt', 'Changed'), h('dd', ago(st.since))]);

    mount(side,
      group && h('p.msg.info', 'This display is controlled by the group ', h('a', { href: '#/screens/' + encodeURIComponent(group) }, screenName(group)), '. Its own settings apply again when that group screen is removed.'),
      cfg ? [controls(id), messages(id)] : setupButtons(id),
      info,
      cfg && cfg.mode === 'scene' && cfg.scene && h('a.button', { href: '#/scenes/' + encodeURIComponent(cfg.scene) }, icon('edit'), 'Edit scene ', sceneName(cfg.scene)),
      cfg && h('details.danger-zone',
        h('summary', 'More'),
        h('p.muted', 'Removing the screen config stops the Juggler from controlling this screen; the display keeps showing what it has.'),
        h('button.danger', {
          onclick: async () => {
            if (await confirmDialog(`Remove the screen config of ${screenName(id)}?`, { ok: 'Remove' })) {
              run(() => deleteConfig('screen', id), 'Removed');
            }
          },
        }, icon('trash'), 'Remove screen config')));

    const interactive = cfg?.mode === 'interactive' && !group;
    if (interactive && !studio) {
      studio = drawStudio(id, () => p?.reload());
      mount(body, studio);
    } else if (!interactive && studio) {
      studio.stop?.();
      studio = null;
      body.replaceChildren();
    } else if (studio) {
      studio.update?.();
    }
  };

  p = preview(id, 'big');
  mount(root,
    h('div.page-head',
      h('a.back', { href: '#/screens', 'aria-label': 'All screens' }, icon('back')),
      h('h1', screenName(id)), statusBadges(id)),
    h('div.screen-layout', h('div.screen-main', p, body), side));
  render();
  let last = '';
  const unsub = subscribe(() => {
    const k = JSON.stringify([store.config.screen[id], store.config.group, store.states[id], store.config.scene, store.devices]);
    if (k !== last) { last = k; render(); }
  });
  loadLive().catch(() => {});
  return () => { unsub(); p.stop(); studio?.stop?.(); };
}
