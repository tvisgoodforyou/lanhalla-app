// The recap looks back on a LAN party. The same page is on the phone, in the
// management page and in the file that the organiser can send to others. The
// server only gives what may go along; see recap.go.
import { api, brandVars, dateRange, dialog, errorText, face, getLang, h, icon, logo, mount, playerName, shrink, t } from './common.js';

const FILE_SIDE = 1200; // the longest side of a photo in the file, in pixels
const funName = (x) => t(x.preset === 'guesses' ? 'guessBest' : x.preset);
const awardName = (x) => (x.preset ? t('award_' + x.preset) : x.name);

// people writes names, and counts the players whose name does not go along.
function people(list) {
  const names = list.filter((p) => p.name).map(playerName);
  const rest = list.length - names.length;
  if (!names.length) return rest === 1 ? t('recapSomeone') : t('recapSome', { n: rest });
  return names.join(', ') + (rest ? ` +${rest}` : '');
}
const numbers = (r) => [[r.players, 'players'], [r.matches, 'matches'], [r.photoCount, 'albumPhotos']].filter(([n]) => n > 0);

// recapView draws the recap. src gives the address of a photo.
function recapView(org, r, src) {
  const list = (title, rows, cls = '') => rows.length > 0 && h('section', { class: 'recap-box ' + cls }, h('h2', {}, t(title)), rows);
  const wins = (rows, name) => rows.map((x) => h('div', { class: 'recap-line' }, h('span', {}, name(x)), h('strong', {}, people(x.winners))));
  return h('article', { class: 'recap' },
    h('header', { class: 'recap-top' }, h('div', { class: 'recap-org' }, logo(org), h('span', {}, org.name)),
      h('h1', {}, r.name), h('p', {}, dateRange(r.from, r.to)),
      h('div', { class: 'recap-numbers' }, numbers(r).map(([n, key]) => h('div', {}, h('strong', {}, String(n)), h('span', {}, t(key)))))),
    r.champions.length > 0 && h('section', { class: 'recap-champion' }, icon('fame'), h('div', {}, h('span', {}, t(r.champions.length > 1 ? 'fameChampions' : 'fameChampion')), h('strong', {}, people(r.champions)))),
    h('div', { class: 'recap-boxes' },
      list('tabLadder', r.ladder.map((x) => h('div', { class: 'recap-line' }, h('span', { class: 'recap-pos' }, String(x.pos)), h('strong', {}, people([x])), h('span', { class: 'recap-end' }, String(x.points))))),
      list('recapBest', wins(r.games, (x) => x.name)),
      list('tournaments', wins(r.cups, (x) => x.name)),
      list('trials', wins(r.trials, (x) => x.name)),
      list('groupFun', wins(r.fun, funName)),
      list('tabAwards', wins(r.awards, awardName))),
    list('recapPhotos', r.photos.map((p) => h('img', { src: src(p), width: String(p.width), height: String(p.height), alt: '' })), 'recap-photos'),
    h('div', { class: 'recap-boxes' },
      list('shameStats', r.stats.map((x) => h('div', { class: 'recap-line' }, h('span', {}, `${t('shame_' + x.kind)}: ${t('shameN_' + x.kind, { n: x.n })}`), h('strong', {}, people(x.players))))),
      list('shamePosts', r.blunders.map((x) => h('blockquote', {}, h('p', {}, x.text), h('strong', {}, people([x.about])))))),
    h('footer', { class: 'recap-end-note' }, 'Lanhalla'));
}

// ---------- the file ----------

const dataURL = (blob) => new Promise((resolve, reject) => {
  const r = new FileReader();
  r.onload = () => resolve(r.result);
  r.onerror = () => reject(r.error);
  r.readAsDataURL(blob);
});
async function load(url) {
  const r = await fetch(url);
  if (!r.ok) throw new Error(`${url}: ${r.status}`);
  return r;
}
const fontRule = async (name, more = '') => `@font-face{font-family:Figtree;font-weight:300 900;src:url(${await dataURL(await (await load(`/static/fonts/figtree-${name}-wght-normal.woff2`)).blob())})${more}}`;

// recapFile makes one page with everything in it: no script, no links, and it
// loads nothing from anywhere. Its own rules in the head make sure of that.
async function recapFile(org, r, src) {
  // In a document of its own, so that this page does not try to show it too.
  const doc = document.implementation.createHTMLDocument(`${r.name} · ${org.name}`);
  const view = doc.adoptNode(recapView(org, r, () => ''));
  const photos = view.querySelectorAll('.recap-photos img');
  for (const [i, p] of r.photos.entries()) photos[i].src = await dataURL(await shrink(await (await load(src(p))).blob(), FILE_SIDE));
  const sign = view.querySelector('img.logo');
  if (sign) sign.src = await dataURL(await (await load(sign.getAttribute('src'))).blob());
  const vars = Object.entries(brandVars(org, false)).map(([k, v]) => `${k}:${v}`).join(';');
  const css = [await fontRule('latin'), await fontRule('latin-ext', ';unicode-range:U+100-130,U+132-151,U+154-17F,U+18F,U+192,U+1A0-1B0,U+1C4-233,U+1E00-1EFF'),
    `:root{${vars};--tint:var(--brand-on-light);color-scheme:light}`, await (await load('/static/recap.css')).text()];
  doc.documentElement.lang = getLang();
  const meta = (attrs) => { const m = doc.createElement('meta'); for (const [k, v] of Object.entries(attrs)) m.setAttribute(k, v); return m; };
  doc.head.prepend(meta({ charset: 'utf-8' }), meta({ 'http-equiv': 'Content-Security-Policy', content: "default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'" }),
    meta({ name: 'viewport', content: 'width=device-width, initial-scale=1' }), meta({ name: 'robots', content: 'noindex' }), meta({ name: 'referrer', content: 'no-referrer' }));
  doc.body.className = 'recap-page';
  doc.body.append(view);
  const html = doc.documentElement.outerHTML.replace('</head>', () => `<style>${css.join('\n')}</style></head>`);
  return new Blob(['<!doctype html>\n' + html], { type: 'text/html' });
}

function save(blob, name) {
  const a = h('a', { href: URL.createObjectURL(blob), download: name.replace(/[<>:"/\\|?*]/g, '_') });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 60000);
}

// ---------- players ----------

export function createRecap(getOrg) {
  const main = h('div', { class: 'stack gap' });
  const foot = h('section', { class: 'card stack' });
  const problem = h('p', { class: 'tool-error', role: 'alert' });
  const el = h('div', { class: 'tools' }, main, foot);
  let data = null;
  let edition = 0;
  let drawn = '';

  async function refresh() {
    try {
      data = await api('GET', '/api/recap?edition=' + edition);
      draw();
    } catch (e) {
      if (e.status === 401) data = null;
    }
  }
  function draw() {
    const key = JSON.stringify([data, getLang(), getOrg()]);
    if (!data || key === drawn) return;
    drawn = key;
    mount(main, data.list.length > 1 && h('select', { 'aria-label': t('editions'), 'data-k': 'recapedition', value: String(data.edition), onchange: (e) => { edition = Number(e.target.value); refresh(); } },
      data.list.map((x) => h('option', { value: String(x.id) }, x.name))),
    data.recap ? recapView(getOrg(), data.recap, (p) => `/api/album/${p.id}/thumb`) : h('p', { class: 'card empty' }, t('recapSoon')));
    mount(foot, h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': 'recapoff', checked: data.off, onchange: async (e) => {
      problem.textContent = '';
      const on = e.target.checked;
      try {
        await api('PUT', '/api/recap/off', { on });
      } catch (err) {
        problem.textContent = errorText(err);
        drawn = ''; // puts the tick back
      }
      refresh();
    } }), t('recapOff')), h('p', { class: 'sub' }, t('recapOffHint')), problem);
  }
  return { el, refresh, draw, open: () => { problem.textContent = ''; draw(); refresh(); } };
}

// ---------- organiser ----------

// createRecapAdmin gets the state of the management page with get.
export function createRecapAdmin(get) {
  const URL_ = '/api/admin/recap';
  const problem = h('p', { class: 'tool-error', role: 'alert' });
  const parts = Object.fromEntries(['top', 'names', 'photos', 'blunders', 'share'].map((x) => [x, h('section', { class: 'card stack' })]));
  const el = h('div', { class: 'tools' }, Object.values(parts));
  const src = (p) => `/api/admin/album/${p.id}/file`;
  let data = null;
  let edition = 0; // 0 is the active one
  let making = false;
  let drawn = '';
  let grid = ''; // which photos are drawn: they stay in place when one is picked

  async function refresh() {
    const asked = edition;
    try {
      const next = await api('GET', URL_ + (edition ? '?edition=' + edition : ''));
      if (asked !== edition) return;
      data = next;
      draw();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
      if (e.status === 404 && edition) { edition = 0; refresh(); } // just deleted
    }
  }
  async function change(what, on, id = 0) {
    problem.textContent = '';
    try {
      await api('PUT', URL_, { edition: data.edition, what, id, on });
    } catch (e) {
      problem.textContent = errorText(e);
      problem.scrollIntoView({ block: 'center' });
      drawn = '';
    }
    await refresh();
  }

  const flip = (what, title, hint) => h('div', { class: 'row nowrap' }, h('div', { class: 'grow' }, h('strong', {}, t(title)), h('div', { class: 'sub' }, t(hint))),
    h('button', { class: 'switch', type: 'button', role: 'switch', 'data-k': 'rc-' + what, 'aria-label': t(title), 'aria-checked': String(what === 'screen' ? data.state.onScreen : data.state.open), onclick: (e) => change(what, e.currentTarget.getAttribute('aria-checked') !== 'true') }));

  function draw() {
    if (!data) return;
    const { org, editions } = get();
    const key = JSON.stringify([data, org, editions, making, getLang()]);
    if (key === drawn) return;
    drawn = key;
    const picked = data.photos.filter((x) => x.on).length;
    mount(parts.top, h('h2', {}, t('recap')), h('p', { class: 'sub' }, t('recapHow')),
      editions.length > 1 && h('select', { 'aria-label': t('editions'), 'data-k': 'rc-edition', value: String(data.edition), onchange: (e) => { edition = Number(e.target.value); refresh(); } },
        editions.map((x) => h('option', { value: String(x.id) }, x.name))),
      !data.recap.over && h('p', { class: 'notice' }, t('recapNotOver')), problem);

    const free = data.names.filter((x) => !x.why);
    const all = free.length > 0 && free.every((x) => x.on);
    mount(parts.names, h('div', { class: 'row spread' }, h('h2', {}, t('recapNames')), free.length > 0 && h('button', { class: 'btn small-btn', 'data-k': 'rc-all', onclick: () => change('everyone', !all) }, t(all ? 'recapNobody' : 'recapEveryone'))),
      h('p', { class: 'sub' }, t('recapNamesHint')),
      h('div', { class: 'chips' }, data.names.map((x) => h('button', { class: 'chip', type: 'button', 'data-k': 'rc-n' + x.id, 'aria-pressed': String(x.on), disabled: x.why === 'off', onclick: () => change('name', !x.on, x.id) },
        face(x.player, 'recap-face', '/api/admin/players'), playerName(x.player), x.why === 'off' && ` (${t('recapStaysOut')})`))));

    parts.photos.hidden = !data.photos.length;
    const now = JSON.stringify([data.photos.map((x) => x.id), getLang()]);
    if (now !== grid) {
      grid = now;
      mount(parts.photos, h('div', { class: 'row spread' }, h('h2', {}, t('recapPhotos')), h('span', { class: 'sub recap-count', role: 'status' })), h('p', { class: 'sub' }, t('recapPhotosHint')),
        h('ul', { class: 'album-grid recap-pick' }, data.photos.map((x, i) => h('li', {}, h('button', { type: 'button', 'data-k': 'rc-p' + x.id, 'data-photo': String(x.id), 'aria-label': t('recapPhoto', { n: i + 1 }), onclick: (e) => change('photo', e.currentTarget.getAttribute('aria-pressed') !== 'true', x.id) },
          h('img', { src: `/api/admin/album/${x.id}/thumb`, alt: '', loading: 'lazy' }))))));
    }
    const on = new Set(data.photos.filter((x) => x.on).map((x) => String(x.id)));
    parts.photos.querySelectorAll('[data-photo]').forEach((b) => b.setAttribute('aria-pressed', String(on.has(b.dataset.photo))));
    parts.photos.querySelector('.recap-count').textContent = `${picked} / ${data.maxPhotos}`;

    parts.blunders.hidden = !data.shame;
    const tick = (k, x, checked, label, hint, onchange) => h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': k, checked, onchange }), h('span', { class: 'grow' }, label, hint && h('span', { class: 'sub recap-why' }, hint)));
    mount(parts.blunders, h('h2', {}, t('shame')), h('p', { class: 'sub' }, t('recapShameHint')),
      tick('rc-stats', null, data.state.stats, t('shameStats'), '', (e) => change('stats', e.target.checked)),
      data.blunders.map((x) => tick('rc-b' + x.id, x, x.on, [h('strong', {}, playerName(x.player)), ': ', x.text], x.why && t(x.why === 'name' ? 'recapNeedsName' : 'recapMentions'), (e) => change('blunder', e.target.checked, x.id))));

    mount(parts.share, h('h2', {}, t('recapShare')),
      flip('open', 'recapOpen', 'recapOpenHint'), flip('screen', 'recapScreen', 'recapScreenHint'),
      h('p', { class: 'sub' }, t('recapFileHint')),
      h('div', { class: 'row' }, h('button', { class: 'btn', 'data-k': 'rc-look', onclick: look }, t('recapLook')),
        h('button', { class: 'btn primary', 'data-k': 'rc-file', disabled: making, onclick: download }, icon('download'), t(making ? 'recapMaking' : 'recapFile'))));
  }

  function look() {
    const d = dialog(t('recap'), recapView(get().org, data.recap, src), h('button', { class: 'btn', autofocus: true, onclick: () => d.close() }, t('close')));
    d.classList.add('recap-dialog');
  }
  async function download() {
    if (making) return;
    problem.textContent = '';
    making = true;
    draw();
    try {
      await refresh(); // what was just deleted or reported stays out
      const { recap } = data;
      save(await recapFile(get().org, recap, src), `${recap.name}.html`);
    } catch (e) {
      console.error(e);
      problem.textContent = t('recapFileFailed');
      problem.scrollIntoView({ block: 'center' });
    }
    making = false;
    draw();
  }
  return { el, refresh, draw };
}

// ---------- big screen ----------

const TEXT = 9000; // how long each slide stays
const PHOTO = 7000;

// createRecapShow fills the big screen with one slide after another, for as long
// as the organiser leaves it on. show gets the recap, or nothing to stop.
export function createRecapShow() {
  let box = null;
  let list = [];
  let key = '';
  let at = 0;
  let timer = 0;

  const slide = (title, main, small, sign = 'recap') => () => [icon(sign), h('div', { class: 'recap-cap' }, title), h('h1', { class: String(main).length > 34 ? 'long' : undefined }, main), small && h('p', {}, small)];
  function slides(org, r) {
    const text = [
      () => [logo(org), h('div', { class: 'recap-cap' }, org.name), h('h1', {}, r.name), h('p', {}, dateRange(r.from, r.to))],
      () => h('div', { class: 'recap-numbers' }, numbers(r).map(([n, k]) => h('div', {}, h('strong', {}, String(n)), h('span', {}, t(k))))),
      ...r.games.map((x) => slide(x.name, people(x.winners), t('recapBest'), 'ladder')),
      ...r.cups.map((x) => slide(x.name, people(x.winners), t('tournaments'), 'tournaments')),
      ...r.trials.map((x) => slide(x.name, people(x.winners), t('trials'), 'trials')),
      ...r.fun.map((x) => slide(funName(x), people(x.winners), '', x.preset)),
      ...r.stats.map((x) => slide(t('shame_' + x.kind), people(x.players), t('shameN_' + x.kind, { n: x.n }), 'shame')),
      ...r.blunders.map((x) => slide(people([x.about]), x.text, '', 'shame')),
      ...r.awards.map((x) => slide(awardName(x), people(x.winners), '', 'awards')),
      r.ladder.length > 0 && (() => [h('div', { class: 'recap-cap' }, t('tabLadder')), h('ol', {}, r.ladder.slice(0, 5).map((x) => h('li', {}, h('span', {}, String(x.pos)), h('strong', { class: 'cut' }, people([x])), h('span', {}, String(x.points)))))]),
      r.champions.length > 0 && slide(t(r.champions.length > 1 ? 'fameChampions' : 'fameChampion'), people(r.champions), '', 'fame'),
    ].filter(Boolean).map((draw) => ({ draw }));
    // The photos are spread evenly between the rest.
    const out = [];
    let used = 0;
    text.forEach((x, i) => {
      out.push(x);
      const until = Math.ceil(r.photos.length * (i + 1) / text.length);
      for (; used < until; used++) out.push({ photo: r.photos[used].src });
    });
    return out;
  }

  async function next() {
    clearTimeout(timer);
    const mine = key;
    const now = list[at++ % list.length];
    let wait = TEXT;
    let content;
    if (now.photo) {
      wait = PHOTO;
      content = h('img', { src: now.photo, alt: '' });
      try {
        await content.decode();
      } catch {
        content = null; // just taken out, or the connection is gone
        wait = 500;
      }
      if (mine !== key) return; // something else is on by now
    } else content = now.draw();
    if (content) {
      box.classList.toggle('photo', !!now.photo);
      box.replaceChildren(h('div', { class: 'recap-slide' }, content));
    }
    timer = setTimeout(next, wait);
  }

  function show(org, r) {
    const want = r ? JSON.stringify([org, r, getLang()]) : '';
    if (want === key) return;
    key = want;
    clearTimeout(timer);
    if (!r) {
      box?.remove();
      box = null;
      at = 0;
      return;
    }
    list = slides(org, r);
    if (!box) {
      box = h('div', { class: 'cover recap-cover' });
      document.body.append(box);
    }
    next();
  }
  return { show, on: () => !!box };
}
