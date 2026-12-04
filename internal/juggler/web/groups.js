// Groups: displays that play together, mirrored or tiled into one picture.

import { h, icon, mount, run, toast, field, select, confirmDialog, promptDialog, validID, ID_PATTERN } from './lib.js';
import { store, subscribe, saveConfig, deleteConfig, deviceName, deviceSize, groupMembers, screenName } from './store.js';

export function groupsPage(root) {
  const grid = h('div.cards');
  const render = () => {
    const ids = Object.keys(store.config.group).sort();
    mount(grid, ids.length ? ids.map((id) => {
      const g = store.config.group[id];
      const members = groupMembers(g);
      return h('article.card',
        h('a.card-link', { href: '#/groups/' + encodeURIComponent(id) },
          layoutSketch(g),
          h('div.card-head', h('h3', icon('group'), g.name || id, g.name && g.name !== id && h('span.id-tag', id)), h('span.badge', g.type || '?'))),
        h('p.muted', members.map((m) => deviceName(m.device)).join(', ') || 'No members'),
        h('p.muted', store.config.screen[id] ? h('a', { href: '#/screens/' + encodeURIComponent(id) }, 'Screen settings') : 'No screen config: the members play their own screens.'));
    }) : h('div.empty', h('p', 'No groups yet. A group plays one scene on several displays: mirrored, or spread over them as one big picture.')));
  };
  mount(root, h('div.page-head', h('h1', 'Groups'), h('button.primary', { type: 'button', onclick: newGroup }, icon('plus'), 'New group')), grid);
  render();
  return subscribe((what) => { if (what !== 'assets') render(); });
}

async function newGroup() {
  const id = await promptDialog('New group', { placeholder: 'e.g. wall', pattern: ID_PATTERN, hint: 'The ID is also the group\'s screen ID: letters, digits, - and _.', ok: 'Create' });
  if (!id) return;
  if (!validID(id)) { toast('Use letters, digits, - and _ only', 'error'); return; }
  if (store.config.group[id] || store.devices.some((d) => d.id === id)) {
    toast(store.config.group[id] ? `The ID ${id} belongs to the group “${store.config.group[id].name || id}” already` : `${id} is the ID of a display`, 'error');
    return;
  }
  const devices = store.devices.map((d) => d.id);
  await run(() => saveConfig('group', id, { v: 1, name: id, type: 'mirror', members: devices.slice(0, 2) }));
  location.hash = '#/groups/' + encodeURIComponent(id);
}

// layoutSketch draws the members of a group as boxes.
function layoutSketch(g) {
  const members = groupMembers(g);
  const tiled = g.type === 'tiled';
  let w = 0, hh = 0;
  const boxes = members.map((m, i) => {
    const s = deviceSize(m.device);
    const x = tiled ? m.x : i * (s + 4), y = tiled ? m.y : 0;
    w = Math.max(w, x + s); hh = Math.max(hh, y + s);
    return { x, y, s, m };
  });
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', `-2 -2 ${(w || 32) + 4} ${(hh || 32) + 4}`);
  svg.classList.add('sketch');
  for (const b of boxes) {
    const r = document.createElementNS(svg.namespaceURI, 'rect');
    Object.entries({ x: b.x, y: b.y, width: b.s, height: b.s, rx: 1.5 }).forEach(([k, v]) => r.setAttribute(k, v));
    svg.append(r);
  }
  return h('div.sketch-box', svg);
}

export function groupPage(root, id) {
  const saved = store.config.group[id];
  if (!saved) {
    mount(root, h('div.page-head', h('a.back', { href: '#/groups' }, icon('back')), h('h1', id)), h('div.empty', h('p', 'This group does not exist.')));
    return;
  }
  const doc = structuredClone(saved);
  doc.members = groupMembers(doc);
  let dirty = false;
  const saveBtn = h('button.primary', { type: 'button', disabled: true, onclick: () => save() }, 'Save');
  const body = h('div.group-body');

  const changed = () => { dirty = true; saveBtn.disabled = false; render(); };
  const save = async () => {
    const out = { ...doc, members: doc.type === 'tiled' ? doc.members.map(({ device, x, y }) => ({ device, x, y })) : doc.members.map((m) => m.device) };
    await run(() => saveConfig('group', id, out), 'Saved');
    dirty = false;
    saveBtn.disabled = true;
  };

  const render = () => {
    const all = [...new Set([...store.devices.map((d) => d.id), ...doc.members.map((m) => m.device)])];
    const isMember = (d) => doc.members.some((m) => m.device === d);
    mount(body,
      h('div.row.wrap',
        field('Name', h('input', { value: doc.name || '', oninput: (e) => { doc.name = e.target.value; dirty = true; saveBtn.disabled = false; } })),
        field('Type', h('div.segmented',
          [['mirror', 'Mirror'], ['tiled', 'Tiled']].map(([t, label]) =>
            h('button', { type: 'button', class: doc.type === t ? 'on' : '', 'aria-pressed': String(doc.type === t), onclick: () => {
              if (doc.type === t) return;
              doc.type = t;
              if (t === 'tiled') autoArrange(doc);
              changed();
            } }, label))))),
      h('p.hint', doc.type === 'tiled' ? 'Tiled: one picture spread over all members. Drag the displays to where they hang; leave gaps for their frames.' : 'Mirror: every member shows the same.'),
      field('Members', h('div.checks', all.map((d) => h('label.check',
        h('input', { type: 'checkbox', checked: isMember(d), onchange: (e) => {
          if (e.target.checked) {
            const right = Math.max(0, ...doc.members.map((m) => m.x + deviceSize(m.device) + 3));
            doc.members.push({ device: d, x: doc.members.length ? right : 0, y: 0 });
          } else doc.members = doc.members.filter((m) => m.device !== d);
          changed();
        } }),
        deviceName(d), h('span.muted', ' ' + d))))),
      doc.type === 'tiled' && doc.members.length > 0 && tiledEditor(doc, () => { dirty = true; saveBtn.disabled = false; }, render));
  };

  mount(root,
    h('div.page-head',
      h('a.back', { href: '#/groups', 'aria-label': 'All groups' }, icon('back')),
      h('h1', icon('group'), saved.name || id), h('span.muted.id', id),
      h('div.row.push',
        h('a.button', { href: '#/screens/' + encodeURIComponent(id) }, icon('screen'), store.config.screen[id] ? 'Screen' : 'Set up screen'),
        saveBtn)),
    body,
    h('details.danger-zone',
      h('summary', 'More'),
      h('button.danger', {
        type: 'button',
        onclick: async () => {
          if (!(await confirmDialog(`Delete the group ${saved.name || id}?${store.config.screen[id] ? ' Its screen config is deleted too.' : ''}`))) return;
          await run(async () => {
            if (store.config.screen[id]) await deleteConfig('screen', id);
            await deleteConfig('group', id);
          }, 'Deleted');
          dirty = false;
          location.hash = '#/groups';
        },
      }, icon('trash'), 'Delete group')));
  render();
  const beforeUnload = (e) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
  window.addEventListener('beforeunload', beforeUnload);
  return () => window.removeEventListener('beforeunload', beforeUnload);
}

function autoArrange(doc) {
  let x = 0;
  for (const m of doc.members) {
    m.x = x; m.y = 0;
    x += deviceSize(m.device) + 3;
  }
}

// tiledEditor places the members on the group canvas by dragging; one unit
// is one pixel.
function tiledEditor(doc, onChange, rerender) {
  const scale = 6;
  const boxes = doc.members.map((m) => ({ m, s: deviceSize(m.device) }));
  const extent = () => {
    let w = 0, hh = 0;
    for (const b of boxes) { w = Math.max(w, b.m.x + b.s); hh = Math.max(hh, b.m.y + b.s); }
    return [w, hh];
  };
  const area = h('div.tile-area');
  const size = h('span.muted');
  const coords = new Map();
  const place = () => {
    const [w, hh] = extent();
    area.style.width = (w + 40) * scale + 'px';
    area.style.height = (hh + 20) * scale + 'px';
    for (const b of boxes) {
      b.el.style.left = b.m.x * scale + 'px';
      b.el.style.top = b.m.y * scale + 'px';
      coords.get(b).textContent = `${b.m.x}, ${b.m.y}`;
    }
    size.textContent = `Group canvas: ${w} × ${hh} pixels`;
  };
  for (const b of boxes) {
    const c = h('span.coords');
    coords.set(b, c);
    b.el = h('div.tile', { style: { width: b.s * scale + 'px', height: b.s * scale + 'px' }, title: b.m.device },
      h('span', deviceName(b.m.device)), c);
    let start = null;
    b.el.addEventListener('pointerdown', (e) => {
      e.preventDefault();
      b.el.setPointerCapture(e.pointerId);
      start = { px: e.clientX, py: e.clientY, x: b.m.x, y: b.m.y };
      b.el.classList.add('drag');
    });
    b.el.addEventListener('pointermove', (e) => {
      if (!start) return;
      b.m.x = Math.max(0, Math.round(start.x + (e.clientX - start.px) / scale));
      b.m.y = Math.max(0, Math.round(start.y + (e.clientY - start.py) / scale));
      place();
    });
    const end = () => {
      if (!start) return;
      start = null;
      b.el.classList.remove('drag');
      // the canvas starts at the top left member
      const minX = Math.min(...boxes.map((x) => x.m.x)), minY = Math.min(...boxes.map((x) => x.m.y));
      for (const x of boxes) { x.m.x -= minX; x.m.y -= minY; }
      onChange();
      rerender();
    };
    b.el.addEventListener('pointerup', end);
    b.el.addEventListener('pointercancel', end);
    area.append(b.el);
  }
  const numbers = h('div.tile-numbers', boxes.map((b) => h('div.row',
    h('span.tile-name', deviceName(b.m.device)),
    field('x', h('input.short', { type: 'number', min: 0, value: b.m.x, onchange: (e) => { b.m.x = +e.target.value; onChange(); rerender(); } })),
    field('y', h('input.short', { type: 'number', min: 0, value: b.m.y, onchange: (e) => { b.m.y = +e.target.value; onChange(); rerender(); } })))));
  place();
  return h('div.field', h('span.label', 'Layout'), h('div.tile-scroll', area), size, numbers);
}
