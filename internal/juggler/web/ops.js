// Editing one draw operation in place: the layers of canvas items.

import { h, icon, mount, field, select, toggle, preview, fontOptions, gradientDirection } from './lib.js';
import { pickAsset } from './assets.js';
import { store } from './store.js';

export const OP_TYPES = {
  fill: 'Fill', text: 'Text', rect: 'Rectangle', circle: 'Circle', line: 'Line', pixel: 'Pixel', image: 'Picture', clear: 'Clear layer', remove: 'Remove layer',
};
const PAINTED = ['fill', 'text', 'rect', 'circle', 'line'];
const FITS = ['contain', 'cover', 'stretch'];

// summary is a short description of an operation.
export function opSummary(op) {
  const where = op.rect ? `[${op.rect.join(', ')}]` : op.x !== undefined || op.y !== undefined ? `${op.x || 0}, ${op.y || 0}` : '';
  const paint = op.gradient ? 'gradient' : op.pattern ? 'picture' : op.color || '';
  switch (op.op) {
    case 'text': return `“${(op.text || '').replace(/\n/g, ' ⏎ ')}” ${where}`;
    case 'image': return `${op.url || 'no picture'} ${where}`;
    case 'fill': return paint;
    case 'circle': return `${op.x || 0}, ${op.y || 0} r${op.r || 0} ${paint}`;
    case 'line': return `${op.x || 0}, ${op.y || 0} → ${op.x2 || 0}, ${op.y2 || 0} ${paint}`;
    default: return `${where} ${paint}`.trim();
  }
}

// placeholder buttons for scene texts
function placeholders(insert) {
  const variable = () => {
    const known = [...new Set([...Object.keys(store.variables || {}), ...Object.keys(store.config.variable || {})])].sort();
    const name = h('input', { list: 'var-names', required: true, pattern: '[A-Za-z0-9_\\-]+', placeholder: 'name' });
    const fmt = h('input', { placeholder: 'format, e.g. %.1f °C (optional)' });
    const dlg = h('dialog', h('form', {
      onsubmit: (e) => {
        e.preventDefault();
        insert(`{{var:${name.value.trim()}${fmt.value.trim() ? '|' + fmt.value.trim() : ''}}}`);
        dlg.close(); dlg.remove();
      },
    }, h('h2', 'Show a variable'), name, h('datalist', { id: 'var-names' }, known.map((n) => h('option', { value: n }))), fmt,
    h('p.hint', 'Numbers: %d, %.1f, %.2f; text: %s. Variables are set on the Variables page, with MQTT or from another topic.'),
    h('div.actions', h('button', { type: 'button', onclick: () => { dlg.close(); dlg.remove(); } }, 'Cancel'), h('button.primary', { type: 'submit' }, 'Insert'))));
    dlg.addEventListener('close', () => dlg.remove());
    document.body.append(dlg);
    dlg.showModal();
    name.focus();
  };
  const countdown = async () => {
    const d = h('input', { type: 'datetime-local', required: true });
    const fmt = h('input', { placeholder: 'format, e.g. %H:%m (optional)' });
    const dlg = h('dialog', h('form', {
      onsubmit: (e) => {
        e.preventDefault();
        const t = new Date(d.value);
        const off = -t.getTimezoneOffset();
        const pad = (n) => String(Math.floor(Math.abs(n))).padStart(2, '0');
        const iso = `${d.value.length === 16 ? d.value + ':00' : d.value}${off >= 0 ? '+' : '-'}${pad(off / 60)}:${pad(off % 60)}`;
        insert(`{{countdown:${iso}${fmt.value.trim() ? '|' + fmt.value.trim() : ''}}}`);
        dlg.close(); dlg.remove();
      },
    }, h('h2', 'Countdown to'), d, fmt,
    h('p.hint', '%d days, %h hours of the day, %H hours in total, %m / %M minutes, %s / %S seconds.'),
    h('div.actions', h('button', { type: 'button', onclick: () => { dlg.close(); dlg.remove(); } }, 'Cancel'), h('button.primary', { type: 'submit' }, 'Insert'))));
    dlg.addEventListener('close', () => dlg.remove());
    document.body.append(dlg);
    dlg.showModal();
  };
  return h('div.chips',
    h('span.hint', 'Insert:'),
    [['15:04', 'clock'], ['15:04:05', 'clock with seconds'], ['02.01.', 'date'], ['Mon', 'weekday']].map(([layout, label]) =>
      h('button.chip', { type: 'button', onclick: () => insert(`{{time:${layout}}}`) }, label)),
    h('button.chip', { type: 'button', onclick: countdown }, 'countdown…'),
    h('button.chip', { type: 'button', onclick: variable }, 'variable…'));
}

// opForm edits op in place and calls onChange after every change; render
// is called when the form must be rebuilt (e.g. another op type).
export function opForm(op, onChange, { scene = false } = {}) {
  const box = h('div.op-form');
  const set = (k, v, rebuild) => {
    if (v === '' || v === undefined || v === null || (typeof v === 'number' && isNaN(v))) delete op[k];
    else op[k] = v;
    onChange();
    if (rebuild) render();
  };
  const num = (k, label, def = 0) => field(label, h('input', { type: 'number', value: op[k] ?? def, oninput: (e) => set(k, e.target.value === '' ? undefined : +e.target.value) }));
  const rectFields = (optional) => {
    const r = op.rect || [];
    const setR = (i, v) => {
      const nr = [...(op.rect || [0, 0, 0, 0])];
      nr[i] = +v || 0;
      if (optional && nr[2] === 0 && nr[3] === 0) {
        delete op.rect;
        op.x = nr[0]; op.y = nr[1];
      } else {
        op.rect = nr;
        delete op.x; delete op.y;
      }
      onChange();
    };
    const vals = op.rect ? r : [op.x || 0, op.y || 0, 0, 0];
    return h('div.row.wrap', ['x', 'y', 'width', 'height'].map((label, i) =>
      field(label, h('input', { type: 'number', min: i >= 2 ? 0 : null, value: vals[i] ?? 0, oninput: (e) => setR(i, e.target.value) }))));
  };

  const paint = () => {
    const kind = op.gradient ? 'gradient' : op.pattern !== undefined ? 'pattern' : 'color';
    const choose = (k) => {
      delete op.color; delete op.gradient; delete op.pattern; delete op.direction; delete op.angle;
      if (k === 'gradient') op.gradient = ['#ff0000', '#0000ff'];
      else if (k === 'pattern') op.pattern = '';
      else op.color = '#ffffff';
      onChange(); render();
    };
    let body;
    if (kind === 'gradient') {
      body = h('div.row.wrap',
        op.gradient.map((c, i) => h('span.stop',
          h('input', { type: 'color', value: toHex(c), oninput: (e) => { op.gradient[i] = e.target.value; onChange(); } }),
          op.gradient.length > 2 && h('button.icon-only', { type: 'button', 'aria-label': 'Remove colour', onclick: () => { op.gradient.splice(i, 1); onChange(); render(); } }, icon('x')))),
        h('button.icon-only', { type: 'button', 'aria-label': 'Add colour', onclick: () => { op.gradient.push('#00ff00'); onChange(); render(); } }, icon('plus')),
        gradientDirection(op.direction, op.angle, (dir, angle) => {
          delete op.direction; delete op.angle;
          if (angle !== undefined) op.angle = angle;
          else if (dir !== 'horizontal') op.direction = dir;
          onChange();
        }));
    } else if (kind === 'pattern') {
      body = h('div.row', preview(op.pattern),
        h('input', { value: op.pattern || '', placeholder: 'asset:… or https://…', spellcheck: false, oninput: (e) => set('pattern', e.target.value.trim() || '') }),
        h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) set('pattern', u, true); } }, icon('image')),
        select(FITS, op.fit || 'cover', { 'aria-label': 'Fit', onchange: (e) => set('fit', e.target.value === 'cover' ? undefined : e.target.value) }));
    } else {
      body = h('input', { type: 'color', value: toHex(op.color || '#ffffff'), 'aria-label': 'Colour', oninput: (e) => set('color', e.target.value) });
    }
    return h('div.field', h('span.label', 'Paint'),
      h('div.segmented.small', [['color', 'Colour'], ['gradient', 'Gradient'], ['pattern', 'Picture']].map(([k, label]) =>
        h('button', { type: 'button', class: k === kind ? 'on' : '', 'aria-pressed': String(k === kind), onclick: () => k !== kind && choose(k) }, label))),
      body);
  };

  const render = () => {
    const t = op.op;
    let textArea;
    mount(box,
      h('div.row.wrap',
        field('Operation', select(Object.entries(OP_TYPES), t, { onchange: (e) => { op.op = e.target.value; onChange(); render(); } })),
        field('Layer', h('input.short', { value: op.layer || '', placeholder: 'main', spellcheck: false, oninput: (e) => set('layer', e.target.value.trim()) }))),
      t === 'text' && [
        field('Text', textArea = h('textarea', { rows: 2, value: op.text || '', oninput: (e) => set('text', e.target.value) })),
        scene && placeholders((s) => {
          const ta = textArea;
          const at = ta.selectionStart ?? ta.value.length;
          ta.value = ta.value.slice(0, at) + s + ta.value.slice(ta.selectionEnd ?? at);
          set('text', ta.value);
        }),
        h('div.row.wrap',
          field('Font', select(fontOptions(store.info.fonts), op.font === 'medium' ? '7x13' : op.font || 'small', { onchange: (e) => set('font', e.target.value === 'small' ? undefined : e.target.value) })),
          h('div.field', h('span.label', 'Width'), toggle(!!op.variable, (v) => set('variable', v || undefined), 'variable')),
          field('Align', select(['left', 'center', 'right'], op.align || 'left', { onchange: (e) => set('align', e.target.value === 'left' ? undefined : e.target.value) }))),
        rectFields(true),
        h('p.hint', 'Width and height 0: the text starts at x, y. Otherwise it is placed in that box, centred vertically.'),
      ],
      t === 'rect' && [rectFields(false), h('div.row.wrap', toggle(!!op.fill, (v) => set('fill', v || undefined, true), 'Filled'), !op.fill && num('width', 'Line width', 1))],
      t === 'circle' && [h('div.row.wrap', num('x', 'Centre x'), num('y', 'Centre y'), num('r', 'Radius')), toggle(!!op.fill, (v) => set('fill', v || undefined), 'Filled')],
      t === 'line' && h('div.row.wrap', num('x', 'From x'), num('y', 'From y'), num('x2', 'To x'), num('y2', 'To y'), num('width', 'Width', 1)),
      t === 'pixel' && [h('div.row.wrap', num('x', 'x'), num('y', 'y')),
        field('Colour', h('input', { type: 'color', value: toHex(op.color || '#ffffff'), oninput: (e) => set('color', e.target.value) }))],
      t === 'image' && [
        h('div.row', preview(op.url),
          h('input', { value: op.url || '', placeholder: 'asset:… or https://…', spellcheck: false, oninput: (e) => set('url', e.target.value.trim()) }),
          h('button', { type: 'button', onclick: async () => { const u = await pickAsset(); if (u) set('url', u, true); } }, icon('image'), 'Choose')),
        rectFields(true),
        field('Fit', select(FITS, op.fit || 'contain', { onchange: (e) => set('fit', e.target.value === 'contain' ? undefined : e.target.value) })),
      ],
      PAINTED.includes(t) && paint(),
      !['clear', 'remove'].includes(t) && field('Opacity', h('span.slider',
        h('input', { type: 'range', min: 0, max: 1, step: 0.05, value: op.alpha ?? 1, oninput: (e) => set('alpha', +e.target.value >= 1 ? undefined : +e.target.value) }))));
  };
  render();
  return box;
}

// toHex turns colour names and short forms into #rrggbb for <input type=color>.
const NAMES = { black: '#000000', white: '#ffffff', red: '#ff0000', green: '#00ff00', blue: '#0000ff', yellow: '#ffff00', cyan: '#00ffff', magenta: '#ff00ff', orange: '#ffa500', purple: '#800080', gray: '#808080' };
export function toHex(c) {
  if (!c) return '#000000';
  if (NAMES[c]) return NAMES[c];
  if (/^#[0-9a-f]{3}$/i.test(c)) return '#' + [...c.slice(1)].map((x) => x + x).join('');
  if (/^#[0-9a-f]{6}/i.test(c)) return c.slice(0, 7);
  return '#000000';
}
