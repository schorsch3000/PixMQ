// The picture library of the official iDotMatrix app: browse it, take
// single pictures into the image library, or download all of it.

import { h, icon, mount, api, run, toast, img, select } from './lib.js';
import { loadAssets, store } from './store.js';

let info = null; // categories and types, from the Juggler

async function libraryInfo() {
  info = await api('GET', '/library');
  return info;
}

const TYPES = [['animation', 'Animations'], ['image', 'Images']];
const SIZES = [['16x16', '16 × 16'], ['32x32', '32 × 32'], ['64x64', '64 × 64']];

// assetLabel names a library picture for people.
export function libraryLabel(name) {
  const m = /^library\/(\w+)\/(\w+)\/(\d+x\d+)\/(\d+)$/.exec(name || '');
  if (!m) return null;
  const cat = info?.categories?.find((c) => c.id === m[2])?.name || m[2];
  return `${cat} ${m[1]} #${m[4]}`;
}

export const isLibrary = (a) => /^library\//.test(a.name || '');

// libraryBrowser shows the library; onPick(url) gets the asset URL of a
// chosen picture (imported first). Without onPick a click imports only.
export function libraryBrowser({ onPick, size = '32x32' } = {}) {
  let type = 'animation';
  let category = 'everyday';
  let page = 0;
  let pages = 1;
  let loading = false;
  const grid = h('div.asset-grid.small.library-grid');
  const more = h('button', { type: 'button', hidden: true, onclick: () => loadMore() }, 'More');
  const status = h('p.muted.small');
  const cats = h('div.chips');
  const types = h('div.segmented.small');

  const reset = () => {
    page = 0;
    pages = 1;
    grid.replaceChildren();
    renderControls();
    loadMore();
  };
  const renderControls = () => {
    mount(types, TYPES.map(([k, label]) => h('button', { type: 'button', class: k === type ? 'on' : '', 'aria-pressed': String(k === type), onclick: () => { type = k; reset(); } }, label)));
    mount(cats, (info?.categories || []).map((c) => h('button.chip', { type: 'button', class: c.id === category ? 'on' : '', onclick: () => { category = c.id; reset(); } }, c.name)));
  };

  const card = (it) => {
    let asset = it.asset;
    const el = h('button.asset-card.pick', {
      type: 'button',
      title: asset ? 'In your images' : 'Take into your images',
      onclick: async () => {
        el.disabled = true;
        try {
          if (!asset) {
            const a = await api('POST', '/library/import', { id: it.id, url: it.url, type, category, width: it.width, height: it.height });
            asset = a.id;
            el.classList.add('imported');
            loadAssets().catch(() => {});
            if (!onPick) toast('Taken into your images');
          }
          onPick?.('asset:' + asset);
        } catch (e) {
          toast(e.message, 'error');
        } finally {
          el.disabled = false;
        }
      },
    },
    h('div.thumb', img(`/library/file/${it.id}?loop&url=${encodeURIComponent(it.url)}`, { class: 'pixelated' }, { cache: true })),
    h('span.name', `#${it.id}`, asset && h('span.badge.ok', 'yours')));
    if (asset) el.classList.add('imported');
    return el;
  };

  const loadMore = async () => {
    if (loading || page >= pages) return;
    loading = true;
    more.hidden = true;
    status.textContent = page === 0 ? 'Asking the library… (its server is slow, the first answer can take half a minute)' : 'Loading…';
    try {
      const r = await api('GET', `/library/${type}/${category}?page=${page + 1}&size=${size}`);
      page = r.page || page + 1;
      pages = r.pages || 1;
      for (const it of r.items) grid.append(card(it));
      status.textContent = `${r.total} ${type === 'animation' ? 'animations' : 'images'} for ${r.width} × ${r.height}`;
      if (!r.items.length && page === 1) status.textContent = 'Nothing in this category for this size.';
    } catch (e) {
      status.textContent = '';
      toast(e.message, 'error');
    } finally {
      loading = false;
      more.hidden = page >= pages;
    }
  };

  const el = h('div.library', h('div.row.wrap', types, cats), status, grid, h('div.row', more));
  (info ? Promise.resolve(info) : libraryInfo()).then(() => { renderControls(); loadMore(); }).catch((e) => toast(e.message, 'error'));
  return el;
}

// downloadPanel is "download all" with its progress.
export function downloadPanel() {
  let size = '32x32';
  const box = h('div.download-panel');
  let timer = null;
  const render = (job) => {
    const running = job?.running;
    const pct = job?.listed && job.total ? Math.round((job.done / job.total) * 100) : null;
    mount(box,
      h('div.row.wrap',
        h('span', icon('download'), ' The library of the official app'),
        !running && select(SIZES, size, { 'aria-label': 'Size', onchange: (e) => { size = e.target.value; } }),
        running
          ? h('button', { type: 'button', onclick: () => run(() => api('DELETE', '/library/download-all')).then(poll) }, icon('x'), 'Stop')
          : h('button.primary', { type: 'button', onclick: () => run(() => api('POST', '/library/download-all?size=' + size)).then(poll) }, icon('download'), 'Download all')),
      job && h('div.download-status',
        running && h('div.progress', h('span', { style: { width: (pct ?? 2) + '%' } })),
        h('p.muted.small',
          running
            ? (job.listed ? `${job.done} of ${job.total} (${pct} %) · ${job.new} new` : `Listing the library… ${job.total} so far`) + (job.current ? ` · ${job.current}` : '')
            : `Last download (${job.size}): ${job.new} new, ${job.done - job.new - job.failed} already there${job.failed ? `, ${job.failed} failed` : ''}${job.error ? ` · ${job.error}` : ''}.`)),
      h('p.hint', 'Downloads every animation and image of the app for that size into your images (about 1,100 for 32 × 32; the server is slow, this takes a while). They stay on this Juggler; PixMQ does not ship them.'));
  };
  const poll = async () => {
    clearTimeout(timer);
    try {
      const i = await libraryInfo();
      render(i.job);
      if (i.job?.running) {
        timer = setTimeout(poll, 2000);
        loadAssets().catch(() => {});
      }
    } catch (e) {
      mount(box, h('p.msg.error', e.message));
    }
  };
  poll();
  box.stop = () => clearTimeout(timer);
  return box;
}

const CATEGORIES = [['everyday', 'Everyday'], ['festival', 'Festival'], ['expression', 'Expressions'], ['creative', 'Creative'], ['business', 'Business']];

// libraryParts reads type, category, size and number from a library
// picture's name.
export function libraryParts(name) {
  const m = /^library\/(\w+)\/(\w+)\/(\d+x\d+)\/(\d+)$/.exec(name || '');
  return m ? { type: m[1], category: m[2], size: m[3], id: +m[4] } : null;
}

// libraryFilter is the type and category choice for the library pictures
// you have; onChange(test) gets a function that tells whether an asset
// matches.
export function libraryFilter(onChange, defaultSize = '32x32') {
  let type = '';
  let category = '';
  let size = '';
  const bar = h('div.row.wrap.library-filter');
  const test = (a) => {
    const p = libraryParts(a.name);
    return !!p && (!type || p.type === type) && (!category || p.category === category) && (!size || p.size === size);
  };
  const render = () => {
    // the sizes you have; with several, one at a time
    const sizes = [...new Set(store.assets.map((a) => libraryParts(a.name)?.size).filter(Boolean))]
      .sort((a, b) => parseInt(a) - parseInt(b));
    if (sizes.length > 1 && !sizes.includes(size)) size = sizes.includes(defaultSize) ? defaultSize : sizes[0];
    if (sizes.length <= 1) size = '';
    mount(bar,
      sizes.length > 1 && h('div.segmented.small', sizes.map((k) =>
        h('button', { type: 'button', class: k === size ? 'on' : '', 'aria-pressed': String(k === size), onclick: () => { size = k; render(); onChange(test); } }, k.replace('x', ' × ')))),
      h('div.segmented.small', [['', 'All'], ...TYPES].map(([k, label]) =>
        h('button', { type: 'button', class: k === type ? 'on' : '', 'aria-pressed': String(k === type), onclick: () => { type = k; render(); onChange(test); } }, label))),
      h('div.chips', [['', 'All categories'], ...CATEGORIES].map(([k, label]) =>
        h('button.chip', { type: 'button', class: k === category ? 'on' : '', onclick: () => { category = k; render(); onChange(test); } }, label))));
  };
  render();
  bar.test = test;
  return bar;
}
