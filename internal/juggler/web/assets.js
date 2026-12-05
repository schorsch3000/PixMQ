// Images: uploads in the Juggler's data directory, used as asset:<id> in
// scenes and draw operations.

import { h, icon, mount, api, run, toast, img, kb, ago, confirmDialog, promptDialog, modal, assetImage } from './lib.js';
import { store, subscribe, loadAssets } from './store.js';
import { libraryBrowser, downloadPanel, isLibrary, libraryLabel, libraryFilter } from './library.js';

// uploadFiles uploads image files and returns their assets.
export async function uploadFiles(files) {
  const out = [];
  for (const f of files) {
    try {
      out.push(await api('POST', '/assets?name=' + encodeURIComponent(f.name), f));
    } catch (e) {
      toast(`${f.name}: ${e.message}`, 'error');
    }
  }
  if (out.length) {
    toast(out.length === 1 ? 'Uploaded' : `${out.length} images uploaded`);
    loadAssets().catch(() => {});
  }
  return out;
}

function dropzone(onFiles, text = 'Drop images here or click to choose') {
  const input = h('input', { type: 'file', accept: 'image/png,image/jpeg,image/gif', multiple: true, hidden: true,
    onchange: (e) => { onFiles(e.target.files); e.target.value = ''; } });
  const z = h('label.dropzone', input, icon('upload'), h('span', text), h('span.hint', 'PNG, JPEG or GIF, up to 16 MB'));
  for (const ev of ['dragover', 'dragenter']) z.addEventListener(ev, (e) => { e.preventDefault(); z.classList.add('over'); });
  z.addEventListener('dragleave', () => z.classList.remove('over'));
  z.addEventListener('drop', (e) => { e.preventDefault(); z.classList.remove('over'); onFiles(e.dataTransfer.files); });
  return z;
}

const isDrawing = (a) => /^drawing \(/.test(a.name || '');

function assetCard(a, { onPick } = {}) {
  const label = libraryLabel(a.name) || a.name || a.id.slice(0, 8) + '…';
  const meta = `${(a.format || '?').toUpperCase()} · ${a.width}×${a.height} · ${kb(a.size)}`;
  if (onPick) {
    return h('button.asset-card.pick', { type: 'button', onclick: () => onPick(a.url), title: label },
      h('div.thumb', img(assetImage(a.id), { loading: 'lazy' }, { cache: true })),
      h('span.name', label));
  }
  return h('article.asset-card',
    h('div.thumb', img(assetImage(a.id), { loading: 'lazy' }, { cache: true })),
    h('div.asset-info',
      h('span.name', { title: label }, label),
      h('span.muted', meta),
      h('span.muted', ago(a.created), a.used ? h('span.badge.ok', 'in use') : null)),
    h('div.asset-actions',
      h('button.icon-only', {
        type: 'button', title: 'Copy URL', 'aria-label': 'Copy URL',
        onclick: () => navigator.clipboard?.writeText(a.url).then(() => toast('Copied ' + a.url), () => toast(a.url)),
      }, icon('copy')),
      h('button.icon-only', {
        type: 'button', title: 'Rename', 'aria-label': 'Rename',
        onclick: async () => {
          const name = await promptDialog('Rename image', { value: a.name || '' });
          if (name !== null) run(() => api('PUT', `/assets/${a.id}/name`, name, { type: 'text/plain' }).then(loadAssets));
        },
      }, icon('edit')),
      h('button.icon-only.danger', {
        type: 'button', title: 'Delete', 'aria-label': 'Delete',
        onclick: async () => {
          const warn = a.used ? ' A scene or a screen still uses it; it would show an error there.' : '';
          if (await confirmDialog(`Delete ${label}?${warn}`)) run(() => api('DELETE', '/assets/' + a.id).then(loadAssets), 'Deleted');
        },
      }, icon('trash'))));
}

export function assetsPage(root) {
  const grid = h('div.asset-grid');
  let filter = 'images';
  const filters = h('div.segmented', { role: 'radiogroup', 'aria-label': 'Show' });
  const cleanup = h('button', {
    type: 'button',
    onclick: async () => {
      const old = store.assets.filter((a) => isDrawing(a) && !a.used);
      if (!old.length) { toast('No unused drawings'); return; }
      if (!(await confirmDialog(`Delete ${old.length} drawings no screen uses any more?`))) return;
      await run(async () => { for (const a of old) await api('DELETE', '/assets/' + a.id); await loadAssets(); }, 'Deleted');
    },
  }, icon('trash'), 'Delete unused drawings');

  const panel = downloadPanel();
  const libFilter = libraryFilter(() => render());
  const render = () => {
    if (!store.info.uploads) {
      mount(root, h('div.page-head', h('h1', 'Images')),
        h('div.empty', h('p', 'Uploads need a data directory: start the Juggler with -data (PIXMQ_DATA). The Docker image has one.')));
      return;
    }
    const own = (a) => !isDrawing(a) && !isLibrary(a);
    const counts = { images: store.assets.filter(own).length, library: store.assets.filter(isLibrary).length, drawings: store.assets.filter(isDrawing).length, unused: store.assets.filter((a) => !a.used && !isLibrary(a)).length };
    mount(filters, [['images', 'Uploads'], ['library', 'Library'], ['drawings', 'Drawings'], ['unused', 'Unused']].map(([k, label]) =>
      h('button', { type: 'button', role: 'radio', 'aria-checked': String(k === filter), class: k === filter ? 'on' : '', onclick: () => { filter = k; render(); } },
        label, h('span.count', counts[k]))));
    const list = store.assets.filter((a) => (filter === 'images' ? own(a) : filter === 'library' ? libFilter.test(a) : filter === 'drawings' ? isDrawing(a) : !a.used && !isLibrary(a)));
    libraryArea.hidden = filter !== 'library';
    libFilter.hidden = filter !== 'library' || !counts.library;
    mount(grid, list.length ? list.map((a) => assetCard(a)) : h('p.muted', filter === 'library' ? (counts.library ? 'None of these.' : 'Nothing from the library yet: download all of it, or find single pictures on the app\'s server below.') : 'Nothing here.'));
  };
  const browser = h('details.library-browse', { ontoggle: (e) => { if (e.target.open && !e.target.dataset.built) { e.target.dataset.built = '1'; e.target.append(libraryBrowser()); } } },
    h('summary', 'Find more on the app\'s server'));
  const libraryArea = h('div.library-area', { hidden: true }, panel, browser);
  mount(root,
    h('div.page-head', h('h1', 'Images'), h('div.row', filters, cleanup)),
    dropzone(uploadFiles),
    libraryArea,
    libFilter,
    grid);
  render();
  loadAssets().catch(() => {});
  const unsub = subscribe((what) => { if (what === 'assets' || what === 'all') render(); });
  return () => { unsub(); panel.stop(); };
}

// pickAsset lets the user choose or upload an image; it resolves to its
// URL, or null.
export function pickAsset() {
  return new Promise((resolve) => {
    let done = false;
    const finish = (v) => { if (!done) { done = true; close(); resolve(v); } };
    const grid = h('div.asset-grid.small');
    const render = () => {
      const list = store.assets.filter((a) => !isDrawing(a));
      mount(grid, list.length ? list.map((a) => assetCard(a, { onPick: finish })) : h('p.muted', 'No images yet.'));
    };
    const close = modal((closeModal) => h('div.picker',
      h('div.dialog-head', h('h2', 'Choose an image'), h('button.icon-only', { type: 'button', 'aria-label': 'Close', onclick: () => finish(null) }, icon('x'))),
      store.info.uploads
        ? pickerTabs([
          ['Your images', () => [dropzone(async (files) => { const [a] = await uploadFiles(files); if (a) finish(a.url); }, 'Upload a new one'), grid]],
          ['App library', () => libraryPick(finish)],
        ])
        : h('p.muted', 'Uploads need a data directory (-data). Use an http(s) URL instead.')), { wide: true });
    render();
    loadAssets().then(render).catch(() => {});
    document.querySelector('dialog:last-of-type')?.addEventListener('close', () => { if (!done) { done = true; resolve(null); } });
  });
}

// pickerTabs switches between parts of the picker; each is built when
// first shown.
function pickerTabs(tabs) {
  const panel = h('div');
  const built = new Map();
  const bar = h('div.tabs');
  const show = (i) => {
    [...bar.children].forEach((b, k) => b.classList.toggle('on', k === i));
    if (!built.has(i)) built.set(i, h('div', tabs[i][1]()));
    mount(panel, built.get(i));
  };
  mount(bar, tabs.map(([label], i) => h('button', { type: 'button', onclick: () => show(i) }, label)));
  show(0);
  return h('div', bar, panel);
}

// libraryPick shows the library pictures you have, filtered, and the app's
// server for the others (only the server while you have none).
function libraryPick(onPick) {
  const have = store.assets.filter(isLibrary);
  if (!have.length) return libraryBrowser({ onPick });
  const grid = h('div.asset-grid.small');
  const show = (test) => mount(grid, store.assets.filter(test).map((a) => assetCard(a, { onPick })));
  const filter = libraryFilter(show);
  show(filter.test);
  const more = h('details.library-browse', { ontoggle: (e) => { if (e.target.open && !e.target.dataset.built) { e.target.dataset.built = '1'; e.target.append(libraryBrowser({ onPick })); } } },
    h('summary', 'Find more on the app\'s server'));
  return h('div.library', filter, grid, more);
}
