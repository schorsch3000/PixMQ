// The picture library of the official iDotMatrix app: browse it, take
// single pictures into the image library, or download all of it.

import { h, icon, mount, api, run, toast, img, select, assetImage } from './lib.js';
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

// libraryBrowser shows the library by type, category and size. The
// pictures you have come from your images; the app's server is asked only
// for what you do not have (all of it while you have none of that
// choice). onPick(url) gets the asset URL of a chosen picture (taken into
// your images first); without it, renderLocal(asset) draws your pictures
// (e.g. with their actions) and a click on the server's only takes them.
export function libraryBrowser({ onPick, renderLocal } = {}) {
  let type = 'animation';
  let category = 'everyday';
  let size = '32x32';
  const have = [...new Set(store.assets.map((a) => libraryParts(a.name)?.size).filter(Boolean))];
  if (have.length && !have.includes(size)) size = have[0];

  let page = 0;
  let pages = 1;
  let loading = false;
  let generation = 0; // a new choice drops answers for the old one
  const grid = h('div.asset-grid.small.library-grid');
  const more = h('button', { type: 'button', hidden: true, onclick: () => loadServer() }, 'More from the app\'s server');
  const status = h('p.muted.small');
  const controls = h('div.library-controls');

  const local = () => store.assets
    .filter((a) => { const p = libraryParts(a.name); return p && p.type === type && p.category === category && p.size === size; })
    .sort((a, b) => libraryParts(a.name).id - libraryParts(b.name).id);
  const localIDs = new Set();

  const renderControls = () => mount(controls,
    h('div.row.wrap',
      h('div.segmented.small', TYPES.map(([k, label]) => h('button', { type: 'button', class: k === type ? 'on' : '', 'aria-pressed': String(k === type), onclick: () => { type = k; reset(); } }, label))),
      select(SIZES, size, { 'aria-label': 'Size', onchange: (e) => { size = e.target.value; reset(); } })),
    h('div.chips', CATEGORIES.map(([k, label]) => h('button.chip', { type: 'button', class: k === category ? 'on' : '', onclick: () => { category = k; reset(); } }, label))));

  const pickCard = (a) => h('button.asset-card.pick.imported', { type: 'button', title: libraryLabel(a.name), onclick: () => onPick?.(a.url) },
    h('div.thumb', img(assetImage(a.id), { loading: 'lazy' }, { cache: true })),
    h('span.name', '#' + libraryParts(a.name).id));

  const serverCard = (it) => {
    let asset = it.asset;
    const el = h('button.asset-card.pick', {
      type: 'button',
      title: asset ? 'In your images' : 'Take into your images',
      onclick: async () => {
        el.disabled = true;
        try {
          if (!asset) {
            const [w, hh] = size.split('x').map(Number);
            const a = await api('POST', '/library/import', { id: it.id, url: it.url, type, category, width: it.width || w, height: it.height || hh });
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
    h('div.thumb', img(`/library/file/${it.id}?loop&url=${encodeURIComponent(it.url)}`, {}, { cache: true })),
    h('span.name', `#${it.id}`));
    if (asset) el.classList.add('imported');
    return el;
  };

  const reset = () => {
    generation++;
    page = 0;
    pages = 1;
    loading = false;
    renderControls();
    const mine = local();
    localIDs.clear();
    mine.forEach((a) => localIDs.add(libraryParts(a.name).id));
    mount(grid, mine.map((a) => (renderLocal ? renderLocal(a) : pickCard(a))));
    if (mine.length) {
      status.textContent = `${mine.length} in your images`;
      more.hidden = false;
    } else {
      loadServer();
    }
  };

  // loadServer adds the next page of the server, without the pictures
  // you have
  const loadServer = async () => {
    if (loading || page >= pages) return;
    loading = true;
    more.hidden = true;
    const gen = generation;
    const had = localIDs.size;
    status.textContent = 'Asking the app\'s server…';
    try {
      const r = await api('GET', `/library/${type}/${category}?page=${page + 1}&size=${size}`);
      if (gen !== generation) return;
      page = r.page || page + 1;
      pages = r.pages || 1;
      let added = 0;
      for (const it of r.items) {
        if (localIDs.has(it.id)) continue;
        grid.append(serverCard(it));
        added++;
      }
      const shown = grid.children.length;
      status.textContent = had
        ? `${had} in your images · the server has ${r.total}` + (page >= pages && shown === had ? ', you have all of them' : '')
        : `${r.total} on the app's server`;
      if (!r.total) status.textContent = 'Nothing in this category for this size.';
      if (!added && page < pages) { loading = false; return loadServer(); }
    } catch (e) {
      if (gen === generation) { status.textContent = ''; toast(e.message, 'error'); }
    } finally {
      if (gen === generation) {
        loading = false;
        more.hidden = page >= pages;
      }
    }
  };

  const el = h('div.library', controls, status, grid, h('div.row', more));
  reset();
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
