// Scenes: playlists of pictures, animations, drawn canvases, other scenes
// and transitions, with a live preview while editing.

import { h, icon, mount, api, run, toast, field, select, debounce, confirmDialog, promptDialog, validID, ID_PATTERN, thumb, preview, pixels, toggle, viewer } from './lib.js';
import { store, subscribe, saveConfig, deleteConfig, sceneName, screenName, command, screenIDs, controllingGroup } from './store.js';
import { pickAsset } from './assets.js';
import { opForm, opSummary, OP_TYPES } from './ops.js';

const ITEM_TYPES = {
  image: ['Picture', 'image'],
  animation: ['Animation', 'play'],
  canvas: ['Drawing', 'brush'],
  scene: ['Other scene', 'scene'],
  transition: ['Transition', 'layers'],
};
const DURATIONS = ['5s', '10s', '15s', '20s', '30s', '1m', '2m', '5m', '10m'];
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
const PLACEHOLDER = /\{\{(time|countdown|var):[^}]*\}\}/;

// mediaInfo asks the Juggler about a picture: size, frames, loop length.
const mediaCache = new Map();
function mediaInfo(url) {
  if (!url) return Promise.resolve(null);
  if (!mediaCache.has(url)) mediaCache.set(url, api('GET', '/media?url=' + encodeURIComponent(url)).catch(() => null));
  return mediaCache.get(url);
}

function fmtTime(ms) {
  if (ms < 60000) return (Math.round(ms / 100) / 10).toString() + ' s';
  const m = Math.floor(ms / 60000), sec = Math.round((ms % 60000) / 1000);
  return `${m} min${sec ? ' ' + sec + ' s' : ''}`;
}

function usedBy(sceneID) {
  return Object.entries(store.config.screen).filter(([, c]) => c.mode !== 'interactive' && c.scene === sceneID).map(([id]) => id);
}

// previewImage renders a scene document through the Juggler; a click
// shows it large, to download (showScene).
function previewImage(doc, screen, cls = '', id = '') {
  const el = pixels({ class: cls });
  let url = null;
  let last = null; // what the shown preview was made of
  const err = h('p.msg.error', { hidden: true });
  const box = h('div.preview-frame.zoomable', {
    class: cls,
    title: 'Show large',
    onclick: (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (last) showScene(id, last);
    },
  }, el, err);
  box.load = async (d, s) => {
    try {
      // APNG: all colours, and much faster to make than a GIF
      const q = new URLSearchParams({ format: 'apng' });
      if (s) q.set('screen', s);
      const res = await api('POST', '/preview?' + q, d, { raw: true });
      const blob = await res.blob();
      last = { doc: structuredClone(d), screen: s, blob, seed: res.headers.get('X-Preview-Seed'), at: res.headers.get('X-Preview-Time'), colors: +res.headers.get('X-Colors') || 0 };
      if (url) URL.revokeObjectURL(url);
      url = URL.createObjectURL(blob);
      el.src = url;
      err.hidden = true;
      box.classList.remove('broken');
    } catch (e) {
      err.textContent = e.message;
      err.hidden = false;
      box.classList.add('broken');
    }
  };
  if (doc) box.load(doc, screen);
  box.stop = () => url && URL.revokeObjectURL(url);
  return box;
}

// showScene shows a preview large. Downloads render it again with the same
// random effects and time, in the format chosen (the preview itself is
// the APNG original).
function showScene(id, p) {
  const again = (params) => {
    const q = new URLSearchParams({ seed: p.seed, at: p.at, ...params });
    if (p.screen) q.set('screen', p.screen);
    return api('POST', '/preview?' + q, p.doc);
  };
  viewer({
    title: sceneName(id) || 'Scene',
    formats: ['gif', 'apng', 'webp'],
    colors: p.colors,
    revoke: true,
    fetchAs: async (mode, format) => (mode === 'original' && format === 'apng' ? p.blob : again({ format, ...(mode === 'grid' ? { grid: '1' } : {}) })),
    load: async () => ({ src: URL.createObjectURL(p.blob), name: (id || 'scene') + '.png' }),
  });
}

export function scenesPage(root) {
  const grid = h('div.cards');
  let previews = [];
  const render = () => {
    previews.forEach((p) => p.stop());
    previews = [];
    const ids = Object.keys(store.config.scene).sort((a, b) => sceneName(a).localeCompare(sceneName(b)));
    mount(grid, ids.length ? ids.map((id) => {
      const doc = store.config.scene[id];
      const users = usedBy(id);
      const p = previewImage(doc, users.find((u) => !controllingGroup(u)) || users[0], '', id);
      previews.push(p);
      return h('article.card',
        h('a.card-link', { href: '#/scenes/' + encodeURIComponent(id) },
          p,
          h('div.card-head', h('h3', icon('scene'), sceneName(id), sceneName(id) !== id && h('span.id-tag', id)), h('span.muted', plural(doc.items?.length || 0, 'item')))),
        h('p.muted', users.length ? ['On ', users.map((u, i) => [i ? ', ' : '', h('a', { href: '#/screens/' + encodeURIComponent(u) }, screenName(u))])] : 'Not shown anywhere'));
    }) : h('div.empty', h('p', 'No scenes yet.')));
  };
  mount(root,
    h('div.page-head', h('h1', 'Scenes'),
      h('button.primary', { type: 'button', onclick: () => newScene() }, icon('plus'), 'New scene')),
    grid);
  render();
  const unsub = subscribe((what) => { if (what === 'config' || what === 'all') render(); });
  return () => { unsub(); previews.forEach((p) => p.stop()); };
}

async function newScene(copyOf) {
  const id = await promptDialog(copyOf ? 'Copy scene' : 'New scene', {
    value: copyOf ? copyOf + '-copy' : '', placeholder: 'e.g. morning', pattern: ID_PATTERN,
    hint: 'The ID is used in MQTT topics and commands: letters, digits, - and _.', ok: 'Create',
  });
  if (!id) return;
  if (!validID(id)) { toast('Use letters, digits, - and _ only', 'error'); return; }
  if (store.config.scene[id]) {
    if (await confirmDialog(`The ID ${id} belongs to the scene “${sceneName(id)}” already. Open it?`, { ok: 'Open', danger: false })) {
      location.hash = '#/scenes/' + encodeURIComponent(id);
    }
    return;
  }
  const doc = copyOf
    ? { ...structuredClone(store.config.scene[copyOf]), name: (store.config.scene[copyOf].name || copyOf) + ' (copy)' }
    : { v: 1, name: id, items: [{ type: 'canvas', duration: '10s', layers: [
      { op: 'fill', color: '#001030' },
      { op: 'text', text: '{{time:15:04}}', rect: [0, 12, 32, 7], align: 'center' }] }] };
  await run(() => saveConfig('scene', id, doc));
  location.hash = '#/scenes/' + encodeURIComponent(id);
}

// playbackHint tells whether the Juggler can store the scene in the
// displays (the rules of scene.CompileStored).
function playbackHint(doc) {
  const items = [];
  const walk = (d, path) => {
    for (const it of d?.items || []) {
      if (it.disabled) continue;
      if (it.type === 'scene') {
        if (!path.includes(it.ref) && store.config.scene[it.ref]) walk(store.config.scene[it.ref], [...path, it.ref]);
      } else if (it.type !== 'transition') items.push(it);
    }
  };
  walk(doc, []);
  if (items.length > 12) return `Plays live: ${items.length} items, a display stores at most 12.`;
  for (const [i, it] of items.entries()) {
    if (it.type === 'canvas' && (it.layers || []).some((op) => !op.disabled && PLACEHOLDER.test(op.text || ''))) return `Plays live: item ${i + 1} changes over time (clock, countdown or variable).`;
    if (it.duration) {
      const s = seconds(it.duration);
      if (s !== null && (s < 5 || s % 5 !== 0)) return `Plays live: item ${i + 1} lasts ${it.duration}; stored items last multiples of 5 s.`;
    }
  }
  return 'Stored in the displays: they play it on their own, without Bluetooth traffic.';
}

function seconds(d) {
  const m = /^(?:(\d+(?:\.\d+)?)h)?(?:(\d+(?:\.\d+)?)m(?!s))?(?:(\d+(?:\.\d+)?)s)?(?:(\d+)ms)?$/.exec(d || '');
  if (!m) return null;
  return (+m[1] || 0) * 3600 + (+m[2] || 0) * 60 + (+m[3] || 0) + (+m[4] || 0) / 1000;
}

// soloDoc is the scene of one item for the preview, also of a disabled
// one. A transition plays between its enabled neighbours, shortened so
// that it comes round quickly.
function soloDoc(doc, i) {
  const items = doc.items;
  const it = { ...items[i], disabled: undefined };
  if (it.type !== 'transition') return { v: 1, items: [it] };
  const near = (step) => {
    for (let k = 1; k < items.length; k++) {
      const c = items[(i + step * k + items.length * k) % items.length];
      if (c.type !== 'transition' && !c.disabled) return c;
    }
    return null;
  };
  const prev = near(-1), next = near(1);
  if (!prev || !next) return { v: 1, items: [it, ...(next ? [next] : [])] };
  const short = (c, d) => (c.type === 'scene' ? c : { ...c, duration: d, loops: undefined });
  return { v: 1, items: [short(prev, '1s'), it, short(next, '2s')] };
}

// onOff is the switch that leaves an item or a drawing operation out of
// the scene without deleting it.
function onOff(thing, what, onchange) {
  const t = toggle(!thing.disabled, (on) => {
    if (on) delete thing.disabled; else thing.disabled = true;
    onchange();
  });
  t.classList.add('small');
  t.title = thing.disabled ? `Disabled: switch the ${what} on` : `Switch the ${what} off`;
  t.querySelector('input').setAttribute('aria-label', `${what[0].toUpperCase() + what.slice(1)} enabled`);
  return t;
}

function itemSummary(it) {
  switch (it.type) {
    case 'image': return `${it.duration || '10s'}${it.fit ? ' · ' + it.fit : ''}`;
    case 'animation': return it.duration ? it.duration : `${it.loops || 1}×`;
    case 'canvas': return `${it.duration || '10s'} · ${(it.layers || []).length} operations`;
    case 'scene': return it.ref ? sceneName(it.ref) : 'no scene chosen';
    case 'transition': return `${it.effect || 'fade'} · ${it.duration || '500ms'}`;
    default: return '';
  }
}

export function scenePage(root, id) {
  const saved = store.config.scene[id];
  if (!saved) {
    mount(root, h('div.page-head', h('a.back', { href: '#/scenes', 'aria-label': 'All scenes' }, icon('back')), h('h1', id)),
      h('div.empty', h('p', 'This scene does not exist (yet).')));
    return;
  }
  let doc = structuredClone(saved);
  let open = new Set([0]);
  let dirty = false;
  let jsonMode = false;

  const users = usedBy(id);
  const screens = screenIDs();
  let previewScreen = users.find((u) => !controllingGroup(u)) || users[0] || '';

  const nameInput = h('input.title-input', { value: doc.name || '', placeholder: id, 'aria-label': 'Name', oninput: (e) => { doc.name = e.target.value; changed(); } });
  const saveBtn = h('button.primary', { type: 'button', onclick: () => save() }, 'Save');
  const state = h('span.muted');
  const list = h('ol.items');
  const hint = h('p.msg.info');
  const pv = previewImage(null, null, 'big', id);
  const json = h('textarea.code', { rows: 24, spellcheck: false });
  const body = h('div.scene-items');

  // solo: the index of the item played alone in the preview, or null
  let solo = null;
  const soloBar = h('div.solo-bar', { hidden: true });
  const previewDoc = () => (solo === null || !doc.items[solo] ? doc : soloDoc(doc, solo));
  const loadPreview = () => pv.load(previewDoc(), previewScreen);
  const play = (i) => {
    solo = solo === i ? null : i;
    mount(soloBar, solo === null ? [] : [
      icon('play'), h('span', `Item ${solo + 1} only`),
      h('button.small', { type: 'button', onclick: () => play(solo) }, 'Whole scene')]);
    soloBar.hidden = solo === null;
    renderItems();
    loadPreview();
  };
  const refresh = debounce(loadPreview, 500);
  const changed = (rerender = false) => {
    dirty = true;
    state.textContent = 'unsaved changes';
    saveBtn.disabled = false;
    hint.textContent = playbackHint(doc);
    if (rerender) renderItems();
    refresh();
  };

  const save = async () => {
    if (jsonMode && !applyJSON()) return;
    await run(() => saveConfig('scene', id, doc), 'Saved');
    dirty = false;
    state.textContent = '';
    saveBtn.disabled = true;
  };

  const applyJSON = () => {
    try {
      const d = JSON.parse(json.value);
      if (!Array.isArray(d.items)) throw new Error('"items" must be a list');
      doc = d;
      nameInput.value = doc.name || '';
      return true;
    } catch (e) {
      toast('Not valid: ' + e.message, 'error');
      return false;
    }
  };

  const endSolo = () => { if (solo !== null) play(solo); };
  const move = (i, d) => {
    endSolo();
    const j = i + d;
    if (j < 0 || j >= doc.items.length) return;
    [doc.items[i], doc.items[j]] = [doc.items[j], doc.items[i]];
    open = new Set([...open].map((k) => (k === i ? j : k === j ? i : k)));
    changed(true);
  };

  const itemForm = (it) => {
    const set = (k, v) => { if (v === '' || v === undefined) delete it[k]; else it[k] = v; changed(); };
    const durationField = (def) => field('Duration', h('span.combo',
      h('input', { value: it.duration || '', placeholder: def, list: 'durations', spellcheck: false, oninput: (e) => set('duration', e.target.value.trim()) })),
      'e.g. 10s, 1m30s. Multiples of 5 s can be stored in the display.');
    const urlField = () => h('div.row',
      preview(it.url),
      h('input', { value: it.url || '', placeholder: 'asset:…, https://… or file:///assets/…', spellcheck: false, onchange: () => it.type === 'animation' && renderItems(), oninput: (e) => set('url', e.target.value.trim()) }),
      h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) { it.url = u; changed(true); } } }, icon('image'), 'Choose'));
    const fitField = () => field('Fit', select([['', 'contain (whole picture)'], ['cover', 'cover (fill, cropped)'], ['stretch', 'stretch']], it.fit || '', { onchange: (e) => set('fit', e.target.value) }));
    switch (it.type) {
      case 'image':
        return [urlField(), h('div.row.wrap', durationField('10s'), fitField())];
      case 'animation': {
        const byLoops = !it.duration;
        const loopsLabel = h('span', 'Loops');
        const loopHint = h('p.hint');
        // how long the loops last, from the length of one loop of the GIF
        const showLength = () => mediaInfo(it.url).then((m) => {
          if (!m || !m.duration_ms) { loopsLabel.textContent = 'Loops'; loopHint.textContent = ''; return; }
          const loops = it.loops || 1;
          loopsLabel.textContent = `Loops (${fmtTime(loops * m.duration_ms)})`;
          loopHint.textContent = `One loop: ${fmtTime(m.duration_ms)}, ${m.frames} frames, ${m.width}×${m.height}.` +
            (byLoops && playbackHint(doc).startsWith('Stored') ? ' Stored in the display, the item lasts up to the next multiple of 5 s; the animation keeps looping until then.' : '');
        });
        showLength();
        return [urlField(),
          h('div.row.wrap',
            field('Length', h('div.segmented.small',
              h('button', { type: 'button', class: byLoops ? 'on' : '', onclick: () => { delete it.duration; changed(true); } }, 'Loops'),
              h('button', { type: 'button', class: byLoops ? '' : 'on', onclick: () => { delete it.loops; it.duration = '10s'; changed(true); } }, 'Duration'))),
            byLoops ? field(loopsLabel, h('input', { type: 'number', min: 1, value: it.loops || 1, oninput: (e) => { set('loops', +e.target.value > 1 ? +e.target.value : undefined); showLength(); } })) : durationField('10s'),
            fitField()),
          loopHint];
      }
      case 'canvas': {
        it.layers = it.layers || [];
        const ops = h('ol.ops');
        const openOps = new Set();
        const renderOps = () => mount(ops, it.layers.map((op, k) => {
          const isOpen = openOps.has(k);
          return h('li.op' + (isOpen ? '.open' : '') + (op.disabled ? '.off' : ''),
            h('div.op-head',
              onOff(op, 'operation', () => { changed(); renderOps(); }),
              h('button.op-toggle', { type: 'button', 'aria-expanded': String(isOpen), onclick: () => { isOpen ? openOps.delete(k) : openOps.add(k); renderOps(); } },
                h('strong', OP_TYPES[op.op] || op.op), h('span.muted', opSummary(op)), op.layer && h('span.badge', op.layer)),
              h('button.icon-only', { type: 'button', 'aria-label': 'Up', disabled: k === 0, onclick: () => { [it.layers[k - 1], it.layers[k]] = [it.layers[k], it.layers[k - 1]]; changed(); renderOps(); } }, icon('up')),
              h('button.icon-only', { type: 'button', 'aria-label': 'Down', disabled: k === it.layers.length - 1, onclick: () => { [it.layers[k + 1], it.layers[k]] = [it.layers[k], it.layers[k + 1]]; changed(); renderOps(); } }, icon('down')),
              h('button.icon-only.danger', { type: 'button', 'aria-label': 'Delete', onclick: () => { it.layers.splice(k, 1); openOps.delete(k); changed(); renderOps(); } }, icon('trash'))),
            isOpen && opForm(op, () => { changed(); const head = ops.children[k]?.querySelector('.op-head .muted'); if (head) head.textContent = opSummary(op); }, { scene: true }));
        }));
        renderOps();
        return [durationField('10s'),
          h('div.field', h('span.label', 'Drawing operations, bottom first'), ops,
            h('div.row.wrap', ['text', 'fill', 'rect', 'circle', 'line', 'image'].map((t) =>
              h('button.small', { type: 'button', onclick: () => {
                const defaults = { text: { text: 'Text', rect: [0, 12, 32, 7], align: 'center' }, fill: { color: '#000020' }, rect: { rect: [2, 2, 28, 28], color: '#ffffff' }, circle: { x: 16, y: 16, r: 8, fill: true, color: '#ffff00' }, line: { x: 0, y: 0, x2: 31, y2: 31, color: '#ffffff' }, image: { url: '', fit: 'cover' } };
                it.layers.push({ op: t, ...defaults[t] });
                openOps.add(it.layers.length - 1);
                changed();
                renderOps();
              } }, icon('plus'), OP_TYPES[t]))))];
      }
      case 'scene':
        return field('Scene', select([['', 'Choose…'], ...Object.keys(store.config.scene).filter((s) => s !== id).map((s) => [s, sceneName(s)])], it.ref || '', { onchange: (e) => { set('ref', e.target.value); renderItems(); } }),
          'Its items play here, in order.');
      case 'transition':
        return [h('p.hint', 'Leads into the next item (after the last item: into the first).'),
          h('div.row.wrap',
            field('Effect', select(store.info.effects || ['fade'], it.effect || 'fade', { onchange: (e) => set('effect', e.target.value) })),
            field('Length', h('input', { value: it.duration || '', placeholder: '500ms', spellcheck: false, oninput: (e) => set('duration', e.target.value.trim()) })))];
      default:
        return h('p.muted', 'Unknown item type; edit it as JSON.');
    }
  };

  const renderItems = () => {
    mount(list, doc.items.map((it, i) => {
      const [label, ic] = ITEM_TYPES[it.type] || [it.type, 'code'];
      const isOpen = open.has(i);
      return h('li.item' + (it.type === 'transition' ? '.transition' : '') + (isOpen ? '.open' : '') + (solo === i ? '.playing' : '') + (it.disabled ? '.off' : ''),
        h('div.item-head',
          onOff(it, 'item', () => changed(true)),
          h('button.item-toggle', { type: 'button', 'aria-expanded': String(isOpen), onclick: () => { isOpen ? open.delete(i) : open.add(i); renderItems(); } },
            (it.type === 'image' || it.type === 'animation') ? thumb(it.url, { class: 'mini' }) : h('span.item-icon', icon(ic)),
            h('span.item-title',
              it.name ? h('strong', it.name, h('span.item-type', label)) : h('strong', label),
              h('span.muted', itemSummary(it)))),
          h('div.item-actions',
            h('button.icon-only.play', {
              type: 'button', class: solo === i ? 'on' : '', 'aria-pressed': String(solo === i),
              'aria-label': solo === i ? 'Back to the whole scene' : 'Play this item in the preview',
              title: solo === i ? 'Back to the whole scene' : 'Play this item in the preview',
              onclick: () => play(i),
            }, icon('play')),
            h('button.icon-only', { type: 'button', 'aria-label': 'Up', disabled: i === 0, onclick: () => move(i, -1) }, icon('up')),
            h('button.icon-only', { type: 'button', 'aria-label': 'Down', disabled: i === doc.items.length - 1, onclick: () => move(i, 1) }, icon('down')),
            h('button.icon-only', { type: 'button', 'aria-label': 'Duplicate', onclick: () => { doc.items.splice(i + 1, 0, structuredClone(it)); changed(true); } }, icon('copy')),
            h('button.icon-only.danger', { type: 'button', 'aria-label': 'Delete', onclick: () => { endSolo(); doc.items.splice(i, 1); open.delete(i); changed(true); } }, icon('trash')))),
        isOpen && h('div.item-body',
          field('Name', h('input', {
            value: it.name || '', placeholder: 'optional, only to keep things apart', spellcheck: false,
            oninput: (e) => {
              const v = e.target.value.trim();
              if (v) it.name = v; else delete it.name;
              changed();
              const title = e.target.closest('.item').querySelector('.item-title strong');
              if (title) mount(title, v || label, v ? h('span.item-type', label) : null);
            },
          })),
          itemForm(it)));
    }));
  };

  const addItem = (type) => {
    const defaults = {
      image: { type: 'image', url: '', duration: '10s' },
      animation: { type: 'animation', url: '', loops: 1 },
      canvas: { type: 'canvas', duration: '10s', layers: [{ op: 'fill', color: '#001030' }, { op: 'text', text: '{{time:15:04}}', rect: [0, 12, 32, 7], align: 'center' }] },
      scene: { type: 'scene', ref: '' },
      transition: { type: 'transition', effect: 'fade', duration: '500ms' },
    };
    doc.items.push(defaults[type]);
    open = new Set([doc.items.length - 1]);
    changed(true);
  };

  const renderBody = () => {
    if (jsonMode) {
      json.value = JSON.stringify(doc, null, 2);
      mount(body, json, h('div.row', h('button', { type: 'button', onclick: () => { if (applyJSON()) changed(); } }, 'Apply')));
    } else {
      mount(body, list, h('div.add-items', h('span.label', 'Add'),
        Object.entries(ITEM_TYPES).map(([t, [label, ic]]) => h('button', { type: 'button', onclick: () => addItem(t) }, icon(ic), label))));
      renderItems();
    }
  };

  const showOn = select([['', 'Show on…'], ...screens.filter((s) => !controllingGroup(s)).map((s) => [s, screenName(s)])], '', {
    'aria-label': 'Show on a screen',
    onchange: async (e) => {
      const s = e.target.value;
      e.target.value = '';
      if (!s) return;
      if (dirty) await save();
      run(() => command(s, 'scene', id), `Showing on ${screenName(s)}`);
    },
  });

  // the head with the save button stays in view like the preview; the
  // preview sits below it
  const head = h('div.page-head.sticky-head',
    h('a.back', { href: '#/scenes', 'aria-label': 'All scenes' }, icon('back')),
    nameInput, h('span.muted.id', id), state,
    h('div.row.push', showOn, saveBtn));
  new ResizeObserver(() => root.style.setProperty('--head-h', head.offsetHeight + 'px')).observe(head);
  mount(root,
    head,
    h('div.editor-layout',
      h('div.editor-main',
        h('div.row.between',
          h('div.segmented.small',
            h('button', { type: 'button', class: 'on', onclick: (e) => { if (jsonMode && !applyJSON()) return; jsonMode = false; e.target.classList.add('on'); e.target.nextSibling.classList.remove('on'); renderBody(); } }, 'Items'),
            h('button', { type: 'button', onclick: (e) => { jsonMode = true; e.target.classList.add('on'); e.target.previousSibling.classList.remove('on'); renderBody(); } }, icon('code'), 'JSON'))),
        body),
      h('aside.editor-side',
        soloBar,
        pv,
        field('Preview size', select([['', '32 × 32'], ...screens.map((s) => [s, screenName(s)])], previewScreen, { onchange: (e) => { previewScreen = e.target.value; loadPreview(); } })),
        hint,
        h('p.hint', 'The preview shows each item for at most 8 s, without the colour correction of the displays.'),
        h('div.row.wrap',
          h('button', { type: 'button', onclick: () => newScene(id) }, icon('copy'), 'Copy'),
          h('button.danger', {
            type: 'button',
            onclick: async () => {
              const u = usedBy(id);
              const warn = u.length ? ` It is shown on ${u.map(screenName).join(', ')}; those screens will show an error.` : '';
              if (await confirmDialog(`Delete the scene ${sceneName(id)}?${warn}`)) {
                await run(() => deleteConfig('scene', id), 'Deleted');
                dirty = false;
                location.hash = '#/scenes';
              }
            },
          }, icon('trash'), 'Delete')))),
    h('datalist', { id: 'durations' }, DURATIONS.map((d) => h('option', { value: d }))));

  saveBtn.disabled = true;
  hint.textContent = playbackHint(doc);
  renderBody();
  pv.load(doc, previewScreen);

  const beforeUnload = (e) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
  window.addEventListener('beforeunload', beforeUnload);
  const unsub = subscribe((what) => {
    // somebody else changed the scene while it is not edited here
    if (!dirty && what === 'config' && store.config.scene[id] && JSON.stringify(store.config.scene[id]) !== JSON.stringify(doc)) {
      doc = structuredClone(store.config.scene[id]);
      nameInput.value = doc.name || '';
      renderBody();
      hint.textContent = playbackHint(doc);
      refresh();
    }
  });
  return () => {
    window.removeEventListener('beforeunload', beforeUnload);
    unsub();
    pv.stop();
    if (dirty) toast('Unsaved changes of the scene were dropped', 'warn');
  };
}
