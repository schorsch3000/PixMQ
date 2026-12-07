// The tools of interactive mode: a pixel painter, a builder for every draw
// operation, pictures, the layers and raw JSON.

import { h, icon, mount, api, run, toast, field, select, toggle, debounce, confirmDialog, preview, fontOptions, gradientDirection } from './lib.js';
import { store, canvasSize, loadLive, loadAssets } from './store.js';
import { pickAsset, uploadFiles } from './assets.js';

const PALETTE = ['#000000', '#ffffff', '#ff0000', '#ff8000', '#ffff00', '#80ff00', '#00ff00', '#00ff80',
  '#00ffff', '#0080ff', '#0000ff', '#8000ff', '#ff00ff', '#ff0080', '#808080', '#804000'];
const FITS = [['contain', 'contain (whole picture)'], ['cover', 'cover (fill, cropped)'], ['stretch', 'stretch']];

// draw sends operations and reports the results.
async function draw(screen, ops) {
  const results = await api('POST', `/screens/${encodeURIComponent(screen)}/draw`, ops);
  const failed = (results || []).filter((r) => !r.ok);
  if (failed.length) toast(failed.map((r) => r.error).join('; '), 'error');
  for (const r of results || []) if (r.warning) toast(r.warning, 'warn');
  setTimeout(() => loadLive().catch(() => {}), 300);
  return results;
}

export function drawStudio(screen, onSent) {
  const [w, hh] = canvasSize(screen);
  const transition = { effect: '', duration: '500ms' };
  const withTransition = (op) => (transition.effect ? { ...op, transition: { effect: transition.effect, duration: transition.duration } } : op);
  const sent = () => setTimeout(() => onSent?.(), 400);

  const effects = store.info.effects || [];
  const transitionBar = h('div.transition-bar',
    icon('play'),
    h('span', 'Show changes with'),
    select([['', 'no transition'], ...effects], '', { 'aria-label': 'Transition', onchange: (e) => (transition.effect = e.target.value) }),
    h('input.short', { value: transition.duration, 'aria-label': 'Transition length', title: 'e.g. 500ms, 1s', oninput: (e) => (transition.duration = e.target.value) }));

  const tabs = [
    ['paint', 'Paint', 'brush', () => painter(screen, w, hh, withTransition, sent)],
    ['shapes', 'Text & shapes', 'text', () => opBuilder(screen, withTransition, sent)],
    ['picture', 'Picture', 'image', () => pictureTab(screen, withTransition, sent)],
    ['layers', 'Layers', 'layers', () => layersTab(screen, withTransition, sent)],
    ['json', 'JSON', 'code', () => jsonTab(screen, sent)],
  ];
  const panel = h('div.tab-panel');
  const built = {};
  let current = null;
  const bar = h('div.tabs', { role: 'tablist' });
  const show = (key) => {
    current = key;
    for (const b of bar.children) {
      b.classList.toggle('on', b.dataset.key === key);
      b.setAttribute('aria-selected', String(b.dataset.key === key));
    }
    if (!built[key]) built[key] = tabs.find((t) => t[0] === key)[3]();
    mount(panel, built[key]);
    built[key].update?.();
  };
  mount(bar, tabs.map(([key, label, ic]) => h('button', { type: 'button', role: 'tab', dataset: { key }, onclick: () => show(key) }, icon(ic), label)));

  const el = h('section.studio', h('h2', 'Draw'), transitionBar, bar, panel);
  show('paint');
  el.update = () => built[current]?.update?.();
  el.stop = () => Object.values(built).forEach((b) => b.stop?.());
  return el;
}

// --- painter ---

function painter(screen, w, hh, withTransition, sent) {
  const under = h('canvas', { width: w, height: hh });
  const over = h('canvas', { width: w, height: hh });
  const grid = h('canvas.grid', { width: w * 8, height: hh * 8 });
  const uctx = under.getContext('2d', { willReadFrequently: true });
  const octx = over.getContext('2d', { willReadFrequently: true });
  const stack = h('div.paint-stack', { style: { aspectRatio: `${w} / ${hh}` } }, under, over, grid);

  let tool = 'brush';
  let color = '#ff0000';
  let size = 1;
  let layer = 'paint';
  let live = false;
  let dirty = false;

  // pixel grid lines
  const g = grid.getContext('2d');
  g.strokeStyle = 'rgba(255,255,255,0.07)';
  for (let x = 0; x <= w; x++) { g.beginPath(); g.moveTo(x * 8 + 0.5, 0); g.lineTo(x * 8 + 0.5, hh * 8); g.stroke(); }
  for (let y = 0; y <= hh; y++) { g.beginPath(); g.moveTo(0, y * 8 + 0.5); g.lineTo(w * 8, y * 8 + 0.5); g.stroke(); }

  const loadUnder = async () => {
    try {
      const blob = await api('GET', `/screens/${encodeURIComponent(screen)}/preview?format=apng`);
      const bmp = await createImageBitmap(blob);
      uctx.clearRect(0, 0, w, hh);
      uctx.drawImage(bmp, 0, 0, w, hh);
    } catch {}
  };
  loadUnder();

  const colorInput = h('input', { type: 'color', value: color, 'aria-label': 'Colour', oninput: (e) => setColor(e.target.value) });
  const swatches = h('div.swatches', PALETTE.map((c) => h('button.swatch', { type: 'button', style: { background: c }, title: c, 'aria-label': c, onclick: () => setColor(c) })));
  const setColor = (c) => {
    color = c;
    colorInput.value = c;
    if (tool === 'eraser' || tool === 'pick') setTool('brush');
  };

  const toolButtons = {};
  const setTool = (t) => {
    tool = t;
    for (const [k, b] of Object.entries(toolButtons)) {
      b.classList.toggle('on', k === t);
      b.setAttribute('aria-pressed', String(k === t));
    }
  };
  const toolbar = h('div.toolbar',
    [['brush', 'Brush'], ['eraser', 'Eraser'], ['fill', 'Fill'], ['pick', 'Pick colour']].map(([t, label]) =>
      (toolButtons[t] = h('button.tool', { type: 'button', title: label, 'aria-label': label, onclick: () => setTool(t) }, icon(t)))),
    h('span.sep'),
    select([[1, '1 px'], [2, '2 px'], [3, '3 px'], [5, '5 px']].map(([v, t]) => [String(v), t]), '1', { 'aria-label': 'Brush size', onchange: (e) => (size = +e.target.value) }),
    colorInput);
  setTool('brush');

  const pixelAt = (e) => {
    const r = over.getBoundingClientRect();
    return [Math.floor(((e.clientX - r.left) / r.width) * w), Math.floor(((e.clientY - r.top) / r.height) * hh)];
  };
  const rgba = (hex) => [parseInt(hex.slice(1, 3), 16), parseInt(hex.slice(3, 5), 16), parseInt(hex.slice(5, 7), 16), 255];
  const composite = () => {
    const c = h('canvas', { width: w, height: hh });
    const x = c.getContext('2d');
    x.drawImage(under, 0, 0);
    x.drawImage(over, 0, 0);
    return x.getImageData(0, 0, w, hh);
  };
  const dab = (x, y) => {
    const o = Math.floor((size - 1) / 2);
    if (tool === 'eraser') octx.clearRect(x - o, y - o, size, size);
    else { octx.fillStyle = color; octx.fillRect(x - o, y - o, size, size); }
  };
  const line = (x0, y0, x1, y1) => {
    const dx = Math.abs(x1 - x0), dy = -Math.abs(y1 - y0), sx = x0 < x1 ? 1 : -1, sy = y0 < y1 ? 1 : -1;
    let err = dx + dy;
    for (;;) {
      dab(x0, y0);
      if (x0 === x1 && y0 === y1) break;
      const e2 = 2 * err;
      if (e2 >= dy) { err += dy; x0 += sx; }
      if (e2 <= dx) { err += dx; y0 += sy; }
    }
  };
  const flood = (x, y) => {
    const img = composite();
    const data = img.data;
    const at = (px, py) => (py * w + px) * 4;
    const target = data.slice(at(x, y), at(x, y) + 4).join();
    const fill = rgba(color);
    if (target === fill.join()) return;
    const out = octx.getImageData(0, 0, w, hh);
    const seen = new Uint8Array(w * hh);
    const queue = [[x, y]];
    while (queue.length) {
      const [px, py] = queue.pop();
      if (px < 0 || py < 0 || px >= w || py >= hh || seen[py * w + px]) continue;
      seen[py * w + px] = 1;
      if (data.slice(at(px, py), at(px, py) + 4).join() !== target) continue;
      out.data.set(fill, at(px, py));
      queue.push([px + 1, py], [px - 1, py], [px, py + 1], [px, py - 1]);
    }
    octx.putImageData(out, 0, 0);
  };

  let last = null;
  over.addEventListener('pointerdown', (e) => {
    e.preventDefault();
    over.setPointerCapture(e.pointerId);
    const [x, y] = pixelAt(e);
    if (tool === 'pick') {
      const d = composite().data, i = (y * w + x) * 4;
      setColor('#' + [d[i], d[i + 1], d[i + 2]].map((v) => v.toString(16).padStart(2, '0')).join(''));
      return;
    }
    if (tool === 'fill') { flood(x, y); changed(); return; }
    last = [x, y];
    dab(x, y);
  });
  over.addEventListener('pointermove', (e) => {
    if (!last) return;
    const [x, y] = pixelAt(e);
    line(last[0], last[1], x, y);
    last = [x, y];
  });
  const end = () => { if (last) { last = null; changed(); } };
  over.addEventListener('pointerup', end);
  over.addEventListener('pointercancel', end);

  const status = h('span.muted');
  const autoSend = debounce(() => send(), 350);
  const changed = () => {
    dirty = true;
    status.textContent = live ? '' : 'not sent';
    if (live) autoSend();
  };

  const send = async () => {
    const blob = await new Promise((res) => over.toBlob(res, 'image/png'));
    status.textContent = 'sending…';
    try {
      const a = await api('POST', '/assets?name=' + encodeURIComponent(`drawing (${screen})`), blob, { type: 'image/png' });
      await draw(screen, [
        { op: 'clear', layer },
        withTransition({ op: 'image', layer, url: a.url, fit: 'stretch' }),
      ]);
      dirty = false;
      status.textContent = 'sent';
      sent();
      setTimeout(loadUnder, 700);
    } catch (e) {
      status.textContent = '';
      toast(e.message, 'error');
    }
  };

  const el = h('div.painter',
    h('div.paint-area', stack),
    h('div.paint-side',
      toolbar,
      swatches,
      field('Layer', h('input', { value: layer, spellcheck: false, oninput: (e) => (layer = e.target.value.trim() || 'paint') }),
        'Sending replaces this layer with your drawing; layers below stay visible.'),
      h('div.row',
        toggle(live, (v) => { live = v; if (v && dirty) send(); }, 'Live'),
        h('button.primary', { type: 'button', onclick: send }, icon('send'), 'Send'),
        status),
      h('div.row',
        h('button', { type: 'button', onclick: () => { octx.clearRect(0, 0, w, hh); changed(); } }, icon('eraser'), 'Clear drawing'),
        h('button', { type: 'button', title: 'Start from what the screen shows', onclick: () => { octx.drawImage(under, 0, 0); changed(); } }, icon('copy'), 'Copy picture'),
        h('button', { type: 'button', title: 'Reload what the screen shows', onclick: loadUnder }, icon('refresh')))));
  el.update = () => {};
  return el;
}

// --- operation builder ---

const OPS = {
  text: ['Text', ['text', 'font', 'align', 'xy', 'wh', 'paint']],
  rect: ['Rectangle', ['xy', 'wh', 'fill', 'width', 'paint']],
  circle: ['Circle', ['xy', 'r', 'fill', 'paint']],
  line: ['Line', ['xy', 'x2y2', 'width', 'paint']],
  pixel: ['Pixel', ['xy', 'color']],
  fill: ['Fill', ['paint']],
  image: ['Picture', ['url', 'xy', 'wh', 'fit']],
};

function opBuilder(screen, withTransition, sent) {
  const [w, hh] = canvasSize(screen);
  const s = {
    op: 'text', layer: 'main', text: 'Hello', font: 'small', align: 'center',
    x: 0, y: Math.floor(hh / 2) - 3, w: w, h: 7, x2: w - 1, y2: hh - 1, r: Math.floor(Math.min(w, hh) / 3),
    fill: true, width: 1, variable: false, paintKind: 'color', color: '#ffffff', gradient: ['#ff0000', '#ffff00', '#00ff00'],
    direction: 'horizontal', pattern: '', patternFit: 'cover', url: '', fit: 'contain', alpha: 1, clearFirst: false,
  };
  const form = h('div.op-fields');
  const out = h('pre.op-json');

  const build = () => {
    const [, fields] = OPS[s.op];
    const op = { op: s.op, layer: s.layer || 'main' };
    const has = (f) => fields.includes(f);
    if (has('text')) op.text = s.text;
    if (has('font') && s.font !== 'small') op.font = s.font;
    if (has('font') && s.variable) op.variable = true;
    if (has('align') && s.align !== 'left') op.align = s.align;
    const useRect = has('wh') && s.w > 0 && s.h > 0;
    if (useRect) op.rect = [s.x, s.y, s.w, s.h];
    else if (has('xy')) { op.x = s.x; op.y = s.y; }
    if (has('x2y2')) { op.x2 = s.x2; op.y2 = s.y2; }
    if (has('r')) op.r = s.r;
    if (has('fill') && s.fill) op.fill = true;
    if (has('width') && s.width > 1 && !(s.op === 'rect' && s.fill)) op.width = s.width;
    if (has('url')) op.url = s.url;
    if (has('fit') && s.fit !== 'contain') op.fit = s.fit;
    if (has('color')) op.color = s.color;
    if (has('paint')) {
      if (s.paintKind === 'gradient') {
        op.gradient = s.gradient;
        if (s.angle !== undefined) op.angle = s.angle;
        else if (s.direction !== 'horizontal') op.direction = s.direction;
      } else if (s.paintKind === 'pattern') {
        op.pattern = s.pattern;
        if (s.patternFit !== 'cover') op.fit = s.patternFit;
      } else op.color = s.color;
    }
    if (s.alpha < 1) op.alpha = s.alpha;
    return op;
  };

  const num = (key, label, attrs = {}) => field(label, h('input', { type: 'number', value: s[key], ...attrs, oninput: (e) => { s[key] = +e.target.value; update(); } }));

  const render = () => {
    const [, fields] = OPS[s.op];
    const has = (f) => fields.includes(f);
    const layers = store.states[screen]?.layers || [];
    mount(form,
      h('div.row.wrap',
        field('Operation', select(Object.entries(OPS).map(([k, [label]]) => [k, label]), s.op, { onchange: (e) => { s.op = e.target.value; render(); } })),
        field('Layer', h('input', { value: s.layer, list: 'layers-' + screen, spellcheck: false, oninput: (e) => { s.layer = e.target.value.trim(); update(); } })),
        h('datalist', { id: 'layers-' + screen }, layers.map((l) => h('option', { value: l })))),
      has('text') && field('Text', h('textarea', { rows: 2, value: s.text, oninput: (e) => { s.text = e.target.value; update(); } }),
        'Placeholders are for scenes; here the text is drawn as it is.'),
      (has('font') || has('align')) && h('div.row.wrap',
        has('font') && field('Font', select(fontOptions(store.info.fonts), s.font, { onchange: (e) => { s.font = e.target.value; update(); } })),
        has('font') && h('div.field', h('span.label', 'Width'), toggle(s.variable, (v) => { s.variable = v; update(); }, 'variable')),
        has('align') && field('Align', select(['left', 'center', 'right'], s.align, { onchange: (e) => { s.align = e.target.value; update(); } }))),
      h('div.row.wrap',
        has('xy') && [num('x', s.op === 'circle' ? 'Centre x' : 'x'), num('y', s.op === 'circle' ? 'Centre y' : 'y')],
        has('wh') && [num('w', 'Width', { min: 0 }), num('h', 'Height', { min: 0 })],
        has('x2y2') && [num('x2', 'To x'), num('y2', 'To y')],
        has('r') && num('r', 'Radius', { min: 0 }),
        has('width') && num('width', 'Line width', { min: 1 })),
      has('wh') && s.op !== 'rect' && h('p.hint', 'Width and height 0: placed at x, y. Otherwise inside that rectangle', s.op === 'text' ? ' (centred vertically).' : '.'),
      has('fill') && toggle(s.fill, (v) => { s.fill = v; update(); }, 'Filled'),
      has('url') && h('div.row', preview(s.url),
        h('input', { value: s.url, placeholder: 'asset:… or https://…', spellcheck: false, oninput: (e) => { s.url = e.target.value.trim(); update(); } }),
        h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) { s.url = u; render(); } } }, icon('image'), 'Choose')),
      has('fit') && field('Fit', select(FITS, s.fit, { onchange: (e) => { s.fit = e.target.value; update(); } })),
      has('color') && field('Colour', h('input', { type: 'color', value: s.color, oninput: (e) => { s.color = e.target.value; update(); } })),
      has('paint') && paintFields(s, render, update),
      field('Opacity', h('span.slider', h('input', { type: 'range', min: 0, max: 1, step: 0.05, value: s.alpha, oninput: (e) => { s.alpha = +e.target.value; update(); } }))),
      toggle(s.clearFirst, (v) => { s.clearFirst = v; }, 'Clear the layer first'));
    update();
  };
  const update = () => { out.textContent = JSON.stringify(build()); };

  const send = async () => {
    const op = withTransition(build());
    const ops = s.clearFirst ? [{ op: 'clear', layer: op.layer }, op] : [op];
    await run(() => draw(screen, ops));
    sent();
  };

  render();
  const el = h('div.op-builder', form,
    h('div.row', h('button.primary', { type: 'button', onclick: send }, icon('send'), 'Draw'), out));
  el.update = () => {};
  return el;
}

function paintFields(s, render, update) {
  const kind = h('div.segmented', { role: 'radiogroup', 'aria-label': 'Paint with' },
    [['color', 'Colour'], ['gradient', 'Gradient'], ['pattern', 'Picture']].map(([k, label]) =>
      h('button', { type: 'button', role: 'radio', 'aria-checked': String(s.paintKind === k), class: s.paintKind === k ? 'on' : '', onclick: () => { s.paintKind = k; render(); } }, label)));
  let body;
  if (s.paintKind === 'gradient') {
    body = h('div.row.wrap',
      s.gradient.map((c, i) => h('span.stop',
        h('input', { type: 'color', value: c, 'aria-label': `Colour ${i + 1}`, oninput: (e) => { s.gradient[i] = e.target.value; update(); } }),
        s.gradient.length > 2 && h('button.icon-only', { type: 'button', 'aria-label': 'Remove colour', onclick: () => { s.gradient.splice(i, 1); render(); } }, icon('x')))),
      h('button.icon-only', { type: 'button', 'aria-label': 'Add colour', onclick: () => { s.gradient.push('#0000ff'); render(); } }, icon('plus')),
      gradientDirection(s.direction, s.angle, (dir, angle) => { s.angle = angle; if (dir) s.direction = dir; update(); }));
  } else if (s.paintKind === 'pattern') {
    body = h('div.row', preview(s.pattern),
      h('input', { value: s.pattern, placeholder: 'asset:… or https://…', spellcheck: false, oninput: (e) => { s.pattern = e.target.value.trim(); update(); } }),
      h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) { s.pattern = u; render(); } } }, icon('image'), 'Choose'),
      select(FITS, s.patternFit, { 'aria-label': 'Fit', onchange: (e) => { s.patternFit = e.target.value; update(); } }));
  } else {
    body = h('input', { type: 'color', value: s.color, 'aria-label': 'Colour', oninput: (e) => { s.color = e.target.value; update(); } });
  }
  return h('div.field', h('span.label', 'Paint with'), kind, body);
}

// --- pictures ---

function pictureTab(screen, withTransition, sent) {
  let layer = 'picture';
  let fit = 'contain';
  const showURL = async (url) => {
    await run(() => draw(screen, [{ op: 'clear', layer }, withTransition({ op: 'image', layer, url, fit })]));
    sent();
  };
  const drop = h('label.dropzone',
    h('input', {
      type: 'file', accept: 'image/png,image/jpeg,image/gif', hidden: true,
      onchange: async (e) => {
        const [a] = await uploadFiles(e.target.files);
        if (a) showURL(a.url);
        e.target.value = '';
      },
    }),
    icon('upload'), h('span', 'Drop a picture here or click to choose one'), h('span.hint', 'PNG, JPEG or GIF; GIFs animate.'));
  for (const ev of ['dragover', 'dragenter']) drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.add('over'); });
  drop.addEventListener('dragleave', () => drop.classList.remove('over'));
  drop.addEventListener('drop', async (e) => {
    e.preventDefault();
    drop.classList.remove('over');
    const [a] = await uploadFiles(e.dataTransfer.files);
    if (a) showURL(a.url);
  });
  const el = h('div.picture-tab',
    h('div.row.wrap',
      field('Layer', h('input', { value: layer, spellcheck: false, oninput: (e) => (layer = e.target.value.trim() || 'picture') })),
      field('Fit', select(FITS, fit, { onchange: (e) => (fit = e.target.value) }))),
    drop,
    h('div.row', h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) showURL(u); } }, icon('image'), 'Choose from the images')));
  return el;
}

// --- layers ---

function layersTab(screen, withTransition, sent) {
  const list = h('ol.layer-list');
  const el = h('div.layers-tab', h('p.hint', 'Bottom first; each operation paints into its layer, and new layers go on top.'), list);
  el.update = () => {
    const layers = store.states[screen]?.layers || [];
    mount(list, layers.length ? layers.map((l) => h('li',
      icon('layers'), h('span.name', l),
      h('button', { type: 'button', onclick: async () => { await run(() => draw(screen, [withTransition({ op: 'clear', layer: l })])); sent(); } }, 'Clear'),
      h('button.danger', { type: 'button', onclick: async () => { await run(() => draw(screen, [withTransition({ op: 'remove', layer: l })])); sent(); } }, icon('trash'), 'Remove')))
      : h('li.muted', 'No layers: the screen is black.'));
  };
  el.update();
  const all = h('button.danger', {
    type: 'button',
    onclick: async () => {
      const layers = store.states[screen]?.layers || [];
      if (!layers.length || !(await confirmDialog('Remove all layers?', { ok: 'Remove all' }))) return;
      await run(() => draw(screen, layers.map((l, i) => (i === layers.length - 1 ? withTransition({ op: 'remove', layer: l }) : { op: 'remove', layer: l }))));
      sent();
    },
  }, icon('trash'), 'Remove all');
  el.append(h('div.row', all));
  return el;
}

// --- raw JSON ---

function jsonTab(screen, sent) {
  const example = '[\n  {"layer": "bg", "op": "fill", "color": "#001030"},\n  {"layer": "txt", "op": "text", "text": "HI", "rect": [0, 12, 32, 7], "align": "center", "gradient": ["red", "yellow"]}\n]';
  const ta = h('textarea.code', { rows: 10, spellcheck: false, value: example });
  const out = h('pre.results');
  const send = async () => {
    let ops;
    try { ops = JSON.parse(ta.value); } catch (e) { toast('Not valid JSON: ' + e.message, 'error'); return; }
    const results = await run(() => draw(screen, ops));
    out.textContent = JSON.stringify(results, null, 1);
    sent();
  };
  return h('div.json-tab',
    h('p.hint', 'One operation or an array, as on ', h('code', `pixmq/screen/${screen}/draw`), '. See the README for all fields.'),
    ta, h('div.row', h('button.primary', { type: 'button', onclick: send }, icon('send'), 'Send')), out);
}
