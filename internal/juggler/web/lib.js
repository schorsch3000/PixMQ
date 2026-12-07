// Shared helpers of the web interface: elements, the API client, dialogs.

// h creates an element: h('div.card', {onclick}, child, ...). Attributes
// starting with "on" become listeners, "class" and "style" work as in HTML,
// other keys set properties (value, checked, ...) or attributes.
export function h(tag, attrs, ...children) {
  const [name, ...classes] = tag.split('.');
  const el = document.createElement(name || 'div');
  if (classes.length) el.className = classes.join(' ');
  if (attrs != null && (typeof attrs !== 'object' || attrs instanceof Node || Array.isArray(attrs))) {
    children.unshift(attrs);
    attrs = null;
  }
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className += (el.className ? ' ' : '') + v;
    else if (k === 'style' && typeof v === 'object') Object.assign(el.style, v);
    else if (k === 'dataset') Object.assign(el.dataset, v);
    else if (k in el && typeof v !== 'string') el[k] = v;
    else if (k === 'value' || k === 'checked') el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

// mount replaces the children of el.
export function mount(el, ...children) {
  el.replaceChildren();
  append(el, children);
  return el;
}

export function icon(name) {
  const span = h('span.icon', { 'aria-hidden': 'true' });
  span.innerHTML = ICONS[name] || '';
  return span;
}

const svg = (d) => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${d}</svg>`;
const ICONS = {
  screen: svg('<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M7 7h2v2H7zM11 7h2v2h-2zM15 7h2v2h-2zM7 11h2v2H7zM15 11h2v2h-2zM7 15h2v2H7zM11 15h2v2h-2zM15 15h2v2h-2z"/>'),
  scene: svg('<path d="M4 6h16M4 12h16M4 18h10"/><path d="m17 16 3 2-3 2z"/>'),
  group: svg('<rect x="2" y="6" width="9" height="9" rx="1"/><rect x="13" y="6" width="9" height="9" rx="1"/><path d="M6 19h12"/>'),
  device: svg('<path d="M12 3v4M8 5l2 2M16 5l-2 2"/><rect x="5" y="9" width="14" height="12" rx="2"/>'),
  image: svg('<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-5-5L5 21"/>'),
  power: svg('<path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.8 0"/>'),
  sun: svg('<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>'),
  plus: svg('<path d="M12 5v14M5 12h14"/>'),
  trash: svg('<path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/>'),
  up: svg('<path d="m18 15-6-6-6 6"/>'),
  down: svg('<path d="m6 9 6 6 6-6"/>'),
  copy: svg('<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/>'),
  edit: svg('<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>'),
  back: svg('<path d="m15 18-6-6 6-6"/>'),
  code: svg('<path d="m16 18 6-6-6-6M8 6l-6 6 6 6"/>'),
  upload: svg('<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m17 8-5-5-5 5M12 3v12"/>'),
  play: svg('<path d="m6 4 14 8-14 8z"/>'),
  brush: svg('<path d="M9.06 11.9 18 3l3 3-8.94 8.94"/><path d="M7 14c-2 0-3 1.5-3 3s-1 2-2 2c2 2 5 2 7 0 1.5-1.5 1-5-2-5z"/>'),
  eraser: svg('<path d="m7 21-4-4 10-10 8 8-6 6z"/><path d="M22 21H7"/>'),
  fill: svg('<path d="m19 11-8-8-8.5 8.5a2.1 2.1 0 0 0 0 3l5 5a2.1 2.1 0 0 0 3 0z"/><path d="M20 16s2 2.2 2 3.5a2 2 0 0 1-4 0c0-1.3 2-3.5 2-3.5z"/>'),
  pick: svg('<path d="m2 22 1-1h3l9-9"/><path d="M3 21v-3l9-9"/><path d="m15 6 3.4-3.4a2.1 2.1 0 1 1 3 3L18 9l.4.4a2.1 2.1 0 1 1-3 3l-3.8-3.8a2.1 2.1 0 1 1 3-3z"/>'),
  text: svg('<path d="M4 7V4h16v3M9 20h6M12 4v16"/>'),
  layers: svg('<path d="m12 2 10 5-10 5L2 7z"/><path d="m2 17 10 5 10-5M2 12l10 5 10-5"/>'),
  send: svg('<path d="m22 2-7 20-4-9-9-4z"/><path d="M22 2 11 13"/>'),
  key: svg('<circle cx="7.5" cy="15.5" r="5.5"/><path d="m21 2-9.6 9.6M15.5 7.5l3 3L22 7l-3-3"/>'),
  refresh: svg('<path d="M21 12a9 9 0 1 1-3-6.7L21 8"/><path d="M21 3v5h-5"/>'),
  download: svg('<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5M12 15V3"/>'),
  x: svg('<path d="M18 6 6 18M6 6l12 12"/>'),
  relay: svg('<path d="M5 12.55a11 11 0 0 1 14.08 0"/><path d="M1.42 9a16 16 0 0 1 21.16 0"/><path d="M8.53 16.11a6 6 0 0 1 6.95 0"/><circle cx="12" cy="20" r="1"/>'),
  variable: svg('<path d="M8 4c-3 0-3 2-3 4s-1 4-3 4c2 0 3 2 3 4s0 4 3 4M16 4c3 0 3 2 3 4s1 4 3 4c-2 0-3 2-3 4s0 4-3 4"/><path d="m10 9 4 6M14 9l-4 6"/>'),
};

// --- API ---

const TOKEN_KEY = 'pixmq-token';

function token() {
  try { return localStorage.getItem(TOKEN_KEY) || ''; } catch { return ''; }
}

export function setToken(t) {
  try { t ? localStorage.setItem(TOKEN_KEY, t) : localStorage.removeItem(TOKEN_KEY); } catch {}
}

export class APIError extends Error {
  constructor(status, message, body) {
    super(message);
    this.status = status;
    this.body = body;
  }
}

let loginPending = null;

// api calls /api/v1<path>. body may be an object (JSON), a string or a
// Blob/File. It returns the parsed JSON, the text, or for images a Blob.
export async function api(method, path, body, { type, raw } = {}) {
  const headers = {};
  if (token()) headers.Authorization = 'Bearer ' + token();
  let payload = body;
  if (body !== undefined && !(body instanceof Blob) && typeof body !== 'string') {
    payload = JSON.stringify(body);
    headers['Content-Type'] = 'application/json';
  } else if (body instanceof Blob) {
    headers['Content-Type'] = type || body.type || 'application/octet-stream';
  } else if (type) {
    headers['Content-Type'] = type;
  }
  const res = await fetch('/api/v1' + path, { method, headers, body: payload });
  if (res.status === 401) {
    await login();
    return api(method, path, body, { type, raw });
  }
  const ct = res.headers.get('Content-Type') || '';
  if (!res.ok) {
    let msg = res.statusText;
    let data = null;
    if (ct.includes('json')) {
      data = await res.json().catch(() => null);
      if (data && data.error) msg = data.error;
    } else {
      msg = (await res.text()) || msg;
    }
    throw new APIError(res.status, msg, data);
  }
  if (raw) return res;
  if (res.status === 204) return null;
  if (ct.startsWith('image/')) return res.blob();
  if (ct.includes('json')) return res.json();
  return res.text();
}

// login asks for the API token until a request with it works.
function login() {
  if (loginPending) return loginPending;
  loginPending = new Promise((resolve) => {
    const input = h('input', { type: 'password', placeholder: 'Token', autocomplete: 'current-password' });
    const err = h('p.error');
    const submit = async (e) => {
      e.preventDefault();
      setToken(input.value.trim());
      const res = await fetch('/api/v1/info', { headers: { Authorization: 'Bearer ' + token() } });
      if (res.status === 401) {
        err.textContent = 'Wrong token.';
        input.select();
        return;
      }
      dialog.close();
      dialog.remove();
      loginPending = null;
      resolve();
    };
    const dialog = h('dialog.login',
      h('form', { onsubmit: submit },
        h('h2', icon('key'), 'Sign in'),
        h('p.muted', 'This Juggler needs its API token (-http-token / PIXMQ_HTTP_TOKEN).'),
        input, err,
        h('div.actions', h('button.primary', { type: 'submit' }, 'Sign in'))));
    dialog.addEventListener('cancel', (e) => e.preventDefault());
    document.body.append(dialog);
    dialog.showModal();
    input.focus();
  });
  return loginPending;
}

// imageURL loads an image through the API (with the token) and returns an
// object URL. Assets are immutable and cached; previews are not.
const assetCache = new Map();
export async function imageURL(path, { cache = false } = {}) {
  if (cache && assetCache.has(path)) return assetCache.get(path);
  const p = api('GET', path).then((blob) => URL.createObjectURL(blob));
  if (cache) {
    assetCache.set(path, p);
    p.catch(() => assetCache.delete(path));
  }
  return p;
}

// img is an <img> that loads path through the API.
// Images load when they come into view (galleries can be long).
const lazy = typeof IntersectionObserver !== 'undefined' && new IntersectionObserver((entries) => {
  for (const e of entries) {
    if (e.isIntersecting) {
      lazy.unobserve(e.target);
      e.target.loadNow?.();
    }
  }
}, { rootMargin: '300px' });

export function img(path, attrs = {}, opts = {}) {
  const el = h('img', { alt: '', ...attrs });
  el.loadNow = () => load(el, path, attrs, opts);
  if (lazy) lazy.observe(el);
  else el.loadNow();
  return el;
}

function load(el, path, attrs, opts) {
  el.loadNow = null;
  imageURL(path, opts).then((u) => {
    if (!opts.cache && el.dataset.url) URL.revokeObjectURL(el.dataset.url);
    el.dataset.url = u;
    el.src = u;
  }).catch((e) => {
    el.replaceWith(h('div.img-error', { title: e.message, class: attrs.class }, '⚠'));
  });
}

// assetPath turns an asset:<id> URL into its API path, other URLs into
// null (they are shown directly if http(s)).
export function assetPath(url) {
  const m = /^asset:([0-9a-f]{32})$/.exec(url || '');
  return m ? assetImage(m[1]) : null;
}

// assetImage is the address of an image for showing it; "?loop" is new
// since GIFs loop forever (browsers kept the old answers cached).
export function assetImage(id) {
  return '/assets/' + id + '?loop';
}

// thumb shows any image URL a scene may use.
export function thumb(url, attrs = {}) {
  const p = assetPath(url);
  if (p) return img(p, attrs, { cache: true });
  if (/^https?:/.test(url || '')) return h('img', { alt: '', src: url, referrerpolicy: 'no-referrer', ...attrs });
  return h('div.img-placeholder', attrs, icon('image'));
}

// preview is the small picture next to an image URL field; a click shows
// it large.
export function preview(url) {
  const t = thumb(url, { class: 'mini' });
  if (!assetPath(url) && !/^https?:/.test(url || '')) return t;
  return h('button.mini-preview', { type: 'button', title: 'Show large', 'aria-label': 'Show large', onclick: () => showImage(url) }, t);
}

// showImage shows an image URL large (see viewer).
export function showImage(url) {
  const fetchAs = (mode) => (mode === 'original' ? null : api('GET', '/grid?url=' + encodeURIComponent(url)));
  const p = assetPath(url);
  if (!p) {
    return viewer({ title: 'Image', fetchAs, external: true, load: async () => ({ src: url, name: url.split(/[?#]/)[0].split('/').pop() || 'image' }) });
  }
  const id = url.slice('asset:'.length);
  return viewer({
    title: 'Image',
    fetchAs,
    load: async () => {
      const src = await imageURL(p, { cache: true });
      const { store } = await import('./store.js');
      const a = store.assets.find((x) => x.id === id);
      let name = a?.name || id;
      if (a?.format && !/\.(png|jpe?g|gif)$/i.test(name)) name += '.' + (a.format === 'jpeg' ? 'jpg' : a.format);
      return { src, name, title: a?.name };
    },
  });
}

// viewer shows a picture large, either pixel by pixel (Original) or with
// the gaps between the LEDs like on a display (Grid), and downloads it
// that way. load() gives { src, name, title }. fetchAs(mode, format) gives
// the download as a Blob, or null for src itself. With formats, the
// download format can be chosen; colors (the picture's number of colours)
// warns when a GIF cannot keep them all.
let viewMode = 'grid';
let viewFormat = 'apng';
const EXT = { 'image/gif': 'gif', 'image/apng': 'png', 'image/png': 'png', 'image/webp': 'webp', 'image/jpeg': 'jpg' };
export function viewer({ title, load, fetchAs, formats = null, colors = 0, external = false, revoke = false }) {
  const led = pixels();
  const frame = h('div.preview-frame.big.image-view', led);
  const heading = h('h2', title);
  const size = h('span.muted');
  let info = null;
  const got = new Map();
  const note = h('p.msg.warn', { hidden: true });
  const warn = () => {
    const limit = viewMode === 'grid' ? 255 : 256; // the grid needs black for the gaps
    note.hidden = !(formats && viewFormat === 'gif' && colors > limit);
    note.textContent = `This has ${colors > 65536 ? 'more than 65,536' : colors.toLocaleString('en')} colours. A GIF keeps at most 256, so similar colours merge; APNG and WebP keep all of them.`;
  };
  const modes = h('div.segmented.small', { role: 'radiogroup', 'aria-label': 'Download as' });
  const setMode = (m) => {
    viewMode = m;
    led.classList.toggle('no-grid', m === 'original');
    mount(modes, [['original', 'Original'], ['grid', 'Grid']].map(([k, label]) =>
      h('button', { type: 'button', role: 'radio', 'aria-checked': String(k === m), class: k === m ? 'on' : '', onclick: () => setMode(k) }, label)));
    warn();
  };
  const format = formats && select(formats.map((f) => [f, f.toUpperCase()]), formats.includes(viewFormat) ? viewFormat : formats[0], {
    'aria-label': 'Format', title: 'Format of the download',
    onchange: (e) => { viewFormat = e.target.value; warn(); },
  });
  if (formats && !formats.includes(viewFormat)) viewFormat = formats[0];
  setMode(viewMode);
  const saveAs = (href, name) => {
    const a = h('a', { href, download: name, hidden: true });
    document.body.append(a);
    a.click();
    a.remove();
  };
  const save = h('button', {
    type: 'button',
    disabled: true,
    onclick: async () => {
      const fmt = formats ? viewFormat : '';
      const key = viewMode + '/' + fmt;
      save.disabled = true;
      try {
        if (!got.has(key)) got.set(key, await fetchAs(viewMode, fmt));
        const blob = got.get(key);
        if (!blob) {
          // another site's picture: the browser downloads it only from there
          if (external) window.open(info.src, '_blank', 'noopener,noreferrer');
          else saveAs(info.src, info.name);
          return;
        }
        const u = URL.createObjectURL(blob);
        saveAs(u, info.name.replace(/\.\w+$/, '') + (viewMode === 'grid' ? '-grid' : '') + '.' + (EXT[blob.type] || 'bin'));
        setTimeout(() => URL.revokeObjectURL(u), 60000);
      } catch (e) {
        toast(e.message, 'error');
      } finally {
        save.disabled = false;
      }
    },
  }, icon('download'), 'Download');
  const close = modal(() => [
    h('div.dialog-head', heading, h('button.icon-only', { type: 'button', 'aria-label': 'Close', onclick: () => close() }, icon('x'))),
    frame,
    h('div.actions.spread', size, h('div.row', format, modes, save)),
    note], { wide: true });
  document.querySelector('dialog:last-of-type')?.addEventListener('close', () => { if (revoke && info) URL.revokeObjectURL(info.src); });
  const image = led.querySelector('img');
  image.addEventListener('load', () => { size.textContent = `${image.naturalWidth} × ${image.naturalHeight}`; });
  if (external) image.referrerPolicy = 'no-referrer';
  load().then((i) => {
    info = i;
    led.src = i.src;
    if (i.title) heading.textContent = i.title;
    save.disabled = false;
  }).catch((e) => frame.append(h('p.msg.error', e.message)));
}

// --- feedback ---

export function toast(message, kind = 'ok') {
  // An open modal dialog sits in the top layer above everything in the
  // body, so the toasts go into the topmost one.
  const host = [...document.querySelectorAll('dialog[open]')].pop() || document.body;
  let box = host.querySelector(':scope > .toasts');
  if (!box) host.append(box = h('div.toasts', { role: 'status', 'aria-live': 'polite' }));
  if (kind === 'error') console.error(message);
  const t = h('div.toast.' + kind, message);
  box.append(t);
  setTimeout(() => t.classList.add('out'), 3500);
  setTimeout(() => t.remove(), 4000);
}

// run awaits f and shows a toast on failure (and on success if ok is set).
export async function run(f, ok) {
  try {
    const r = await f();
    if (ok) toast(ok);
    return r;
  } catch (e) {
    toast(e.message || String(e), 'error');
    throw e;
  }
}

export function confirmDialog(message, { ok = 'Delete', danger = true } = {}) {
  return new Promise((resolve) => {
    const done = (v) => { d.close(); d.remove(); resolve(v); };
    const d = h('dialog',
      h('form', { method: 'dialog', onsubmit: (e) => { e.preventDefault(); done(true); } },
        h('p', message),
        h('div.actions',
          h('button', { type: 'button', onclick: () => done(false) }, 'Cancel'),
          h('button' + (danger ? '.danger' : '.primary'), { type: 'submit' }, ok))));
    d.addEventListener('cancel', () => done(false));
    document.body.append(d);
    d.showModal();
  });
}

export function promptDialog(title, { value = '', placeholder = '', hint = '', pattern, ok = 'OK' } = {}) {
  return new Promise((resolve) => {
    const input = h('input', { value, placeholder, pattern, required: true, spellcheck: false });
    const done = (v) => { d.close(); d.remove(); resolve(v); };
    const d = h('dialog',
      h('form', { onsubmit: (e) => { e.preventDefault(); done(input.value.trim()); } },
        h('h2', title),
        hint && h('p.muted', hint),
        input,
        h('div.actions',
          h('button', { type: 'button', onclick: () => done(null) }, 'Cancel'),
          h('button.primary', { type: 'submit' }, ok))));
    d.addEventListener('cancel', () => done(null));
    document.body.append(d);
    d.showModal();
    input.select();
  });
}

// A click on the backdrop of a dialog closes it like Escape, except the
// login. Press and release must both be outside it: a text selection that
// ends outside does not count.
const outside = (d, e) => {
  const r = d.getBoundingClientRect();
  return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
};
let pressedOutside = null;
document.addEventListener('pointerdown', (e) => {
  pressedOutside = e.target instanceof HTMLDialogElement && outside(e.target, e) ? e.target : null;
});
document.addEventListener('click', (e) => {
  const d = e.target;
  if (!(d instanceof HTMLDialogElement) || d !== pressedOutside || !outside(d, e) || d.classList.contains('login')) return;
  if (d.requestClose) d.requestClose();
  else if (d.dispatchEvent(new Event('cancel', { cancelable: true }))) d.close();
});

// modal shows content in a dialog; close() ends it.
export function modal(build, { wide = false } = {}) {
  const d = h('dialog' + (wide ? '.wide' : ''));
  const close = () => { d.close(); d.remove(); };
  d.addEventListener('close', () => d.remove());
  mount(d, build(close));
  document.body.append(d);
  d.showModal();
  return close;
}

// --- small things ---

export const ID_PATTERN = '[A-Za-z0-9_\\-]+';
export const validID = (s) => new RegExp('^' + ID_PATTERN + '$').test(s);

export function debounce(f, ms) {
  let t;
  return (...args) => { clearTimeout(t); t = setTimeout(() => f(...args), ms); };
}

export function ago(time) {
  const s = (Date.now() - new Date(time)) / 1000;
  if (!isFinite(s) || s < 0) return '';
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + ' min ago';
  if (s < 86400) return Math.floor(s / 3600) + ' h ago';
  return Math.floor(s / 86400) + ' d ago';
}

export function kb(bytes) {
  return bytes < 1024 ? bytes + ' B' : bytes < 1048576 ? (bytes / 1024).toFixed(0) + ' KB' : (bytes / 1048576).toFixed(1) + ' MB';
}

// fontOptions are the fonts for a <select>, from the Juggler's list.
export function fontOptions(fonts) {
  const list = fonts?.length ? fonts : [{ name: 'small', width: 3, height: 5 }];
  return list.map((f) => [f.name, f.name === 'small' ? 'small (3×5, capitals)' : `${f.width}×${f.height}${f.bold ? ' bold' : ''}`]);
}

// field is a labelled form control.
export function field(label, control, hint) {
  return h('label.field', h('span.label', label), control, hint && h('span.hint', hint));
}

export function select(options, value, attrs = {}) {
  return h('select', attrs, options.map((o) => {
    const [v, text] = Array.isArray(o) ? o : [o, o];
    return h('option', { value: v, selected: v === value }, text);
  }));
}

// gradientDirection chooses where a gradient runs: a named direction or
// an angle in degrees (0 left to right, 90 top to bottom). onChange gets
// (direction, angle) with one of them undefined.
const DIRECTION_ANGLES = { horizontal: 0, vertical: 90, diagonal: 45, 'diagonal-up': 315 };
export function gradientDirection(direction, angle, onChange) {
  let named = direction || 'horizontal';
  const norm = (v) => ((Math.round(v) % 360) + 360) % 360;
  const slider = h('input', { type: 'range', min: 0, max: 359, step: 1, value: norm(angle ?? 0), 'aria-label': 'Angle',
    oninput: (e) => { deg.value = e.target.value; onChange(undefined, +e.target.value); } });
  const deg = h('input.angle-deg', { type: 'number', min: -360, max: 360, step: 1, value: angle ?? 0, 'aria-label': 'Angle in degrees',
    oninput: (e) => { const v = parseFloat(e.target.value); if (Number.isFinite(v)) { slider.value = norm(v); onChange(undefined, v); } } });
  const box = h('span.slider.angle', { hidden: angle === undefined }, slider, deg, '°');
  const sel = select([...Object.keys(DIRECTION_ANGLES), ['angle', 'angle…']], angle !== undefined ? 'angle' : named, {
    'aria-label': 'Direction',
    onchange: (e) => {
      const v = e.target.value;
      box.hidden = v !== 'angle';
      if (v !== 'angle') { named = v; onChange(v, undefined); return; }
      const a = DIRECTION_ANGLES[named] ?? 0;
      slider.value = a; deg.value = a;
      onChange(undefined, a);
    },
  });
  return h('span.row.wrap.direction', sel, box);
}

export function toggle(checked, onchange, label) {
  return h('label.toggle',
    h('input', { type: 'checkbox', role: 'switch', checked, onchange: (e) => onchange(e.target.checked) }),
    h('span.track', h('span.knob')),
    label && h('span', label));
}

// pixels is an upscaled, crisp display picture with thin black lines
// between the pixels, like the LED panels. Set its src like an <img>.
export function pixels(attrs = {}) {
  const image = h('img', { alt: '' });
  const el = h('div.led', attrs, image, h('div.led-grid'));
  image.addEventListener('load', () => {
    el.style.setProperty('--w', image.naturalWidth);
    el.style.setProperty('--h', image.naturalHeight);
    el.classList.add('ready');
  });
  Object.defineProperty(el, 'src', { get: () => image.src, set: (v) => { image.src = v; } });
  return el;
}
