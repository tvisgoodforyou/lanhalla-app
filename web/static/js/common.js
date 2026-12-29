// Shared by all pages: building elements, translations, style and the server.

export const LANGS = ['nl', 'en', 'fr', 'de', 'es'];
let texts = {};
let lang = 'nl';

export async function loadTexts() {
  texts = await (await fetch('/static/i18n.json')).json();
}
export function setLang(l) {
  lang = LANGS.includes(l) ? l : 'nl';
  document.documentElement.lang = lang;
}
export const getLang = () => lang;
// getLocale is for dates, times and amounts: matches show 24-hour times, so
// English gets them too.
export const getLocale = () => (lang === 'en' ? 'en-GB' : lang);
export function t(key, vars = {}) {
  const row = texts[key];
  if (!row) return key;
  return row[LANGS.indexOf(lang)].replace(/\{(\w+)\}/g, (_, k) => vars[k] ?? '');
}
export const langLabel = (l) => texts.langName[LANGS.indexOf(l)];
export function errorText(e) {
  if (!(e instanceof ApiError)) console.error(e); // a mistake in the page itself
  return t('err_' + (texts['err_' + e.code] ? e.code : 'server'));
}

// h builds an element. Text always goes in as text and never as HTML, so
// nothing a person types can turn into code.
const SVG = new Set(['svg', 'g', 'path', 'text']);
export function h(tag, props, ...children) {
  const el = SVG.has(tag) ? document.createElementNS('http://www.w3.org/2000/svg', tag) : document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'style') for (const [n, s] of Object.entries(v)) el.style.setProperty(n, s);
    else if (k === 'value') continue; // set below, once the options exist
    else el.setAttribute(k, v === true ? '' : v);
  }
  el.append(...children.flat(3).filter((c) => c !== null && c !== undefined && c !== false));
  if (props && props.value !== undefined) el.value = props.value;
  return el;
}

// mount replaces the content and keeps the keyboard focus on the same control.
export function mount(box, ...nodes) {
  const key = box.contains(document.activeElement) && document.activeElement.dataset.k;
  box.replaceChildren(...nodes.flat(3).filter(Boolean));
  if (key) box.querySelector(`[data-k="${CSS.escape(key)}"]`)?.focus();
}

export class ApiError extends Error {
  constructor(code, status) {
    super(code);
    this.code = code;
    this.status = status;
  }
}
export async function api(method, url, body, headers = {}) {
  const opt = { method, headers: { ...headers } };
  if (body instanceof Blob) opt.body = body;
  else if (body !== undefined) {
    opt.body = JSON.stringify(body);
    opt.headers['Content-Type'] = 'application/json';
  }
  let r;
  try {
    r = await fetch(url, opt);
  } catch {
    throw new ApiError('network', 0);
  }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new ApiError(data.error || 'server', r.status);
  return data;
}

// live calls refresh whenever something changed on the server, and onChat when
// there is news in a chat of this player. The server looks at the login when
// the connection starts, so call the returned function after logging in or out.
//
// A browser opens at most six connections to one server, for all its tabs
// together, and every stream keeps one. So with rest, a tab that nobody sees
// lets go of its stream and only looks now and then. Otherwise the sixth tab
// has nothing left to load a picture with. Screens and OBS do not rest.
export function live(refresh, onState = () => {}, onChat = () => {}, rest = false) {
  if (location.hostname.endsWith('.trycloudflare.com')) return livePoll(refresh, onState, onChat);
  let timer = 0;
  let es = null;
  const resting = () => rest && document.hidden;
  const connect = () => {
    es?.close();
    es = new EventSource('/api/events');
    es.onopen = () => onState(true);
    es.onerror = () => onState(false);
    es.onmessage = () => {
      clearTimeout(timer);
      timer = setTimeout(refresh, 60);
      if (!resting()) return;
      es.close();
      onChat();
    };
    es.addEventListener('chat', onChat);
  };
  if (rest) {
    document.addEventListener('visibilitychange', () => (document.hidden ? es.close() : connect()));
    setInterval(() => { if (document.hidden) connect(); }, 30000);
  }
  connect();
  return connect;
}

// livePoll does the same for a temporary address of Cloudflare, which does not
// pass on a stream of events. The server answers as soon as there is news.
function livePoll(refresh, onState, onChat) {
  const pause = (ms) => new Promise((resolve) => { setTimeout(resolve, ms); });
  let current = 0;
  const connect = async () => {
    const mine = ++current;
    let seen = null;
    while (mine === current) {
      let wait = 60;
      try {
        // A phone that changes networks may never hear that a question got lost.
        const r = await fetch('/api/events/next' + (seen ? `?changes=${seen.changes}&chat=${seen.chat}` : ''), { signal: AbortSignal.timeout(40000) });
        if (!r.ok) throw new ApiError('busy', r.status);
        const now = await r.json();
        if (mine !== current) return;
        onState(true);
        if (now.changes !== seen?.changes) refresh();
        if (seen && now.chat !== seen.chat) onChat();
        seen = now;
      } catch (e) {
        if (mine !== current) return;
        seen = null;
        wait = 5000;
        if (e.status === 503) {
          refresh(); // too many people are waiting: look now and then instead
          wait = 15000;
        } else onState(false);
      }
      await pause(wait);
    }
  };
  connect();
  return connect;
}

// Style: the organisation picks the colours, we keep the text readable.
const luminance = (hex) => {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
};
export const textOn = (hex) => (luminance(hex) > 0.179 ? '#000000' : '#ffffff');
const contrast = (a, b) => {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
};
// readable moves a colour towards black or white until it can be read as text.
function readable(hex, bg, towards) {
  const mix = (f) => '#' + [1, 3, 5].map((i) => Math.round(parseInt(hex.slice(i, i + 2), 16) * (1 - f) + parseInt(towards.slice(i, i + 2), 16) * f).toString(16).padStart(2, '0')).join('');
  for (let f = 0; f < 1; f += 0.05) if (contrast(mix(f), bg) >= 4.5) return mix(f);
  return towards;
}
// Ready-made colours: main and second colour, by day and at night. Black would
// disappear on a dark page, so those themes turn grey at night. Their third
// colour marks what is chosen, which grey cannot do next to grey text.
export const COLORS = {
  gray: { light: ['#26272b', '#c4c6cc'], dark: ['#43444a', '#d5d6da', '#d5d6da'] },
  blue: { light: ['#1f3fd1', '#ffd23f'], dark: ['#1f3fd1', '#ffd23f'] },
  sea: { light: ['#0f4c5c', '#ff8a70'], dark: ['#17647a', '#ff8a70'] },
  green: { light: ['#0b6b4f', '#ff9f43'], dark: ['#0b6b4f', '#ff9f43'] },
  purple: { light: ['#6b2a86', '#5fe0d0'], dark: ['#7a359a', '#5fe0d0'] },
  red: { light: ['#b8202c', '#16181d'], dark: ['#b8202c', '#f3d3d5'] },
  coffee: { light: ['#5b4636', '#e3c9a0'], dark: ['#6d5543', '#e3c9a0'] },
  gold: { light: ['#1d1b18', '#dcae3c'], dark: ['#45413a', '#dcae3c', '#dcae3c'] },
  lime: { light: ['#17191c', '#7ee03a'], dark: ['#3b4046', '#7ee03a', '#7ee03a'] },
  pink: { light: ['#16181d', '#ff7ab0'], dark: ['#41434c', '#ff7ab0', '#ff7ab0'] },
};
export const isColors = (org, c) => org.brand === c.light[0] && org.accent === c.light[1];
export function brandVars(org, dark) {
  const pair = [org.brand, org.accent];
  const c = Object.values(COLORS).find((x) => isColors(org, x)) || { light: pair, dark: pair };
  const [brand, accent] = dark ? c.dark : c.light;
  return {
    '--brand': brand,
    '--on-brand': textOn(brand),
    '--accent': accent,
    '--on-accent': textOn(accent),
    '--brand-on-light': readable(c.light[0], '#f4f4f5', '#000000'),
    '--brand-on-dark': readable(c.dark[2] || c.dark[0], '#33343d', '#ffffff'),
  };
}
// Everyone can pick other colours on their own device. The big screen and OBS
// always keep the colours of the organisation: they leave personal out.
let brandOrg = null;
let ownAllowed = false;
export function applyBrand(org, personal = false) {
  brandOrg = org;
  ownAllowed = personal;
  paintBrand();
}
const getColors = () => (Object.hasOwn(COLORS, store('colors') || '') ? store('colors') : '');
function paintBrand() {
  if (!brandOrg) return;
  const own = ownAllowed && COLORS[getColors()];
  const org = own ? { brand: own.light[0], accent: own.light[1] } : brandOrg;
  for (const [k, v] of Object.entries(brandVars(org, document.documentElement.dataset.theme === 'dark'))) document.documentElement.style.setProperty(k, v);
}

const darkQuery = matchMedia('(prefers-color-scheme: dark)');
const getTheme = () => store('theme') || 'auto';
function setTheme(v) {
  store('theme', v);
  applyTheme();
}
// The style is a choice of each person, kept on their own device.
const STYLES = ['soft', 'clean', 'arena'];
export const getStyle = () => (STYLES.includes(store('style')) ? store('style') : STYLES[0]);
export function applyTheme() {
  const v = getTheme();
  document.documentElement.dataset.style = getStyle();
  document.documentElement.dataset.theme = v === 'auto' ? (darkQuery.matches ? 'dark' : 'light') : v;
  paintBrand();
}
darkQuery.addEventListener('change', applyTheme);

export const stylePicker = (after) => segmented(STYLES.map((v) => [v, t('style_' + v)]), getStyle(), (v) => { store('style', v); applyTheme(); after(); }, 'style', t('style'));
export const themePicker = (after) => segmented([['auto', t('themeAuto')], ['light', t('themeLight')], ['dark', t('themeDark')]], getTheme(), (v) => { setTheme(v); after(); }, 'theme', t('brightness'));

const swatch = ([a, b]) => [h('span', { style: { background: a } }), h('span', { style: { background: b } })];
// colorButtons shows the ready-made colours. The name of the chosen one is
// written out by the caller.
export const colorButtons = (isOn, pick) => h('div', { class: 'combos' }, Object.entries(COLORS).map(([id, c]) => h('button', {
  type: 'button', class: 'combo', 'data-k': 'color' + id, title: t('color_' + id), 'aria-label': t('color_' + id), 'aria-pressed': String(isOn(id, c)), onclick: () => pick(id, c),
}, swatch(c.light))));
export function colorPicker(org, after) {
  const now = getColors();
  const pick = (id) => { store('colors', id); paintBrand(); after(); };
  return h('div', { class: 'stack', role: 'group', 'aria-label': t('colors') },
    h('div', { class: 'row spread' }, h('strong', {}, t('colors')), h('span', { class: 'sub', role: 'status' }, t(now ? 'color_' + now : 'colorsOrg'))),
    h('button', { type: 'button', class: 'btn colors-org', 'data-k': 'colororg', 'aria-pressed': String(!now), onclick: () => pick('') },
      h('span', { class: 'combo', 'aria-hidden': 'true' }, swatch([org.brand, org.accent])), t('colorsOrg')),
    colorButtons((id) => id === now, pick));
}

// Browsers can refuse to store anything; the app then simply forgets.
export function store(key, value) {
  try {
    if (value === undefined) return localStorage.getItem('lanhalla.' + key);
    localStorage.setItem('lanhalla.' + key, value);
  } catch { /* nothing to do */ }
  return null;
}

const PAD = 'M12 11h16a9 9 0 0 1 9 9c0 6-2 11-6 11-3 0-4-4-7-4h-8c-3 0-4 4-7 4-4 0-6-5-6-11a9 9 0 0 1 9-9zm-1 5v3H8v3h3v3h3v-3h3v-3h-3v-3zm15 1v3h3v-3zm3 4v3h3v-3z';
export function logo(org) {
  if (org.logoVersion) return h('img', { class: 'logo plate-' + org.plate, src: '/api/logo?v=' + org.logoVersion, alt: '' });
  return h('svg', { class: 'logo', viewBox: '0 0 40 40', 'aria-hidden': 'true', fill: 'currentColor' },
    h('path', { d: PAD, 'fill-rule': 'evenodd' }));
}

// Simple line icons, drawn for Lanhalla.
const ICONS = {
  now: 'M13 3 5 14h6l-1 7 9-12h-6l1-6z',
  ladder: 'M4 20v-6h5v6M9 20V6h6v14M15 20v-9h5v9M3 20h18',
  program: 'M4 6h16v14H4zM4 10h16M8 3v4M16 3v4',
  profile: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21c0-4 3.5-6 8-6s8 2 8 6',
  chat: 'M4 5h16v11H10l-5 4v-4H4z',
  matches: 'M4 5h7v14H4zM13 5h7v14h-7zM7.500 10v4M16.500 10v4',
  tournaments: 'M7 4h10v5a5 5 0 0 1-10 0zM7 5H4v2a3 3 0 0 0 3 3M17 5h3v2a3 3 0 0 1-3 3M12 14v4M8 20h8',
  players: 'M9 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM2 20c0-3.500 3-5.500 7-5.500s7 2 7 5.500M16 4.500a4 4 0 0 1 0 7M18 15c2.500.6 4 2.300 4 5',
  buddies: 'M12 20 4.500 12.500a4.500 4.500 0 0 1 7.500-5 4.500 4.500 0 0 1 7.500 5z',
  show: 'M3 5h18v11H3zM8 20h8M12 16v4M10.500 8.500v4l3.500-2z',
  settings: 'M4 7h9M17 7h3M15 5v4M4 17h3M11 17h9M9 15v4',
  screen: 'M3 5h18v11H3zM8 20h8M12 16v4',
  logout: 'M14 4h5v16h-5M10 8l-4 4 4 4M6 12h9',
  wheel: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 3v18M3 12h18M5.600 5.600l12.800 12.800M18.400 5.600 5.600 18.400',
  nextgame: 'M7 8h10a4 4 0 0 1 4 4.500c0 3-1 5.500-3 5.500-1.700 0-2-2-3.500-2h-5c-1.500 0-1.800 2-3.500 2-2 0-3-2.500-3-5.500A4 4 0 0 1 7 8zM8 10.500v3M6.500 12h3M16 11h.01M17.500 13h.01',
  awards: 'M12 15a6 6 0 1 0 0-12 6 6 0 0 0 0 12zM8.500 14 7 21l5-2.500 5 2.500-1.500-7M9.500 9l2 2 3.500-4',
  shame: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM8.500 16.500c1.800-2.300 5.200-2.300 7 0M9 9.500h.01M15 9.500h.01',
  food: 'M4 10h16l-1.500 10h-13zM8 10 7 3M12 10V3M16 10l1-7',
  costs: 'M6 3h12v18l-3-2-3 2-3-2-3 2zM9 8h6M9 12h6',
  guesses: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 12h.01',
  bingo: 'M4 4h16v16H4zM4 9.300h16M4 14.700h16M9.300 4v16M14.700 4v16',
  eggs: 'M12 3c4 0 7 6.500 7 11a7 7 0 0 1-14 0c0-4.500 3-11 7-11zM5.500 12l3.500 2 3-2 3 2 3.500-2',
  quiz: 'M4 4h16v12h-8l-5 4v-4H4zM10 8.500a2 2 0 1 1 2.500 2c-.4.100-.5.400-.5.800M12 13.500h.01',
  trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5',
  plus: 'M12 5v14M5 12h14',
  check: 'M5 12.500l4.500 4.500L19 7.500',
  album: 'M7 4h13v13H7zM4 8v12h12M7 14l4-4 3 3 2-2 4 4M16 8h.01',
  play: 'M8 5l11 7-11 7z',
  pause: 'M9 5v14M15 5v14',
  push: 'M6 17V11a6 6 0 0 1 12 0v6l2 2H4zM10 21h4',
  mic: 'M12 15a3 3 0 0 0 3-3V6a3 3 0 0 0-6 0v6a3 3 0 0 0 3 3zM6 11a6 6 0 0 0 12 0M12 17v4',
  download: 'M12 4v11M7 11l5 5 5-5M4 20h16',
  back: 'M15 5l-7 7 7 7',
  next: 'M9 5l7 7-7 7',
  close: 'M6 6l12 12M18 6 6 18',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  restore: 'M4 12a8 8 0 1 0 2.5-5.8M4 4v5h5',
  extras: 'M5 5h5v5H5zM14 5h5v5h-5zM5 14h5v5H5zM14 16.500h5M16.500 14v5',
  power: 'M12 3v9M7 6a8 8 0 1 0 10 0',
  fame: 'M4 19h16M4.500 15.500L3 6.500l5 4 4-6 4 6 5-4-1.500 9z',
  pin: 'M12 21s7-6.200 7-11.500a7 7 0 1 0-14 0C5 14.800 12 21 12 21zM12 12a2.500 2.500 0 1 0 0-5 2.500 2.500 0 0 0 0 5z',
  cast: 'M3 6h18v12H3zM3 10a8 8 0 0 1 8 8M3 14a4 4 0 0 1 4 4M14.500 9.500v4l3.500-2z',
  recap: 'M4 12a8 8 0 1 0 2.500-5.800M4 4v5h5M12 8v4.500l3 1.500',
  servers: 'M4 4h16v7H4zM4 13h16v7H4zM8 7.500h.01M8 16.500h.01M12 7.500h5M12 16.500h5',
  music: 'M9 18V5l11-2v13M9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0zM20 16a3 3 0 1 1-6 0 3 3 0 0 1 6 0z',
  trials: 'M12 21a7.500 7.500 0 1 0 0-15 7.500 7.500 0 0 0 0 15zM12 13.500V9.500M9.500 3h5M12 3v3M17.500 7.500 19 6',
  search: 'M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM16 16l5 5',
  rules: 'M12 3l8 3v6c0 5-3.500 7.500-8 9-4.500-1.500-8-4-8-9V6zM8.500 12l2.500 2.500 4.500-5',
  about: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 11v5M12 8h.01',
  coffee: 'M5 9h11v6a4 4 0 0 1-4 4H9a4 4 0 0 1-4-4zM16 10h1.500a2.500 2.500 0 0 1 0 5H16M8 3v3M12 3v3',
  smile: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM8.5 14.5c1.8 2.300 5.200 2.300 7 0M9 9.500h.01M15 9.500h.01',
  photo: 'M4 5h16v14H4zM4 16l5-5 4 4 2-2 5 5M15.500 9h.01',
  send: 'M4 12 20 4l-5 16-3.500-6.500zM11.500 13.500 20 4',
};
ICONS.honours = ICONS.awards;
export const icon = (name) => h('svg', { class: 'icon', viewBox: '0 0 24 24', 'aria-hidden': 'true', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }, h('path', { d: ICONS[name] }));

export function langSelect(value, onchange, attrs = {}) {
  return h('select', { 'aria-label': t('lang'), 'data-k': 'lang', ...attrs, value, onchange: (e) => onchange(e.target.value) },
    LANGS.map((l) => h('option', { value: l }, langLabel(l))));
}

export function segmented(options, value, pick, key, label) {
  return h('div', { class: 'seg', role: 'group', 'aria-label': label }, options.map(([v, name]) =>
    h('button', { type: 'button', 'data-k': key + v, 'aria-pressed': String(v === value), onclick: () => pick(v) }, name)));
}

// ask shows a question with yes and cancel, and resolves to true or false.
export function ask(question) {
  return new Promise((resolve) => {
    const d = h('dialog', { onclose: () => { d.remove(); resolve(d.returnValue === 'yes'); } },
      h('form', { method: 'dialog', class: 'stack' }, h('p', {}, question), h('div', { class: 'row' },
        h('button', { class: 'btn danger', value: 'yes', type: 'submit' }, t('yes')),
        h('button', { class: 'btn', type: 'submit', autofocus: true }, t('cancel')))));
    d.querySelector('.danger').value = 'yes';
    document.body.append(d);
    d.showModal();
  });
}

// Dates and times are typed for the place of the LAN party. They are shown as
// typed, whatever time zone the phone is in.
const utc = (s) => new Date(s + (s.length === 10 ? 'T00:00:00Z' : ':00Z'));
const fmt = (o) => new Intl.DateTimeFormat(getLocale(), { ...o, timeZone: 'UTC' });
export const timeOf = (s) => s.slice(11, 16);
export const dayOf = (s) => fmt({ weekday: 'long', day: 'numeric', month: 'long' }).format(utc(s));
export const shortWhen = (s) => fmt({ weekday: 'short' }).format(utc(s)) + ' ' + timeOf(s);
export function dateRange(a, b) {
  if (!a || !b || b < a) return '';
  return fmt({ day: 'numeric', month: 'long', year: 'numeric' }).formatRange(utc(a), utc(b));
}

// clock shows a moment that the server recorded, in the time of this device.
export const clock = (s) => new Intl.DateTimeFormat(getLocale(), { hour: '2-digit', minute: '2-digit' }).format(new Date(s));

const withClan = (clan, name) => (clan ? `[${clan}] ${name}` : name);
export const playerName = (p) => (p.deleted ? t('deletedPlayer') : withClan(p.clan, p.name));
// A team from one clan shows its tag once: [WOLF] Noor + Tank.
export function sideName(side) {
  const clan = side.length > 1 && side.every((p) => !p.deleted && p.clan === side[0].clan) && side[0].clan;
  return clan ? withClan(clan, side.map((p) => p.name).join(' + ')) : side.map(playerName).join(' + ');
}
// face is the photo of a player, or the first letter of the name.
export const face = (p, cls = '', from = '/api/players') => (p.photo
  ? h('img', { class: `face ${cls}`, src: `${from}/${p.id}/photo?v=${p.photo}`, alt: '' })
  : h('span', { class: `face ${cls}`, 'aria-hidden': 'true' }, [...(p.name || '')][0]?.toUpperCase() || '?'));
export const versus = (m) => `${sideName(m.a)} ${t('vs')} ${sideName(m.b)}`;
export const winnerSide = (m) => (m.winner === 'a' ? m.a : m.b);
export const loserSide = (m) => (m.winner === 'a' ? m.b : m.a);
export const hasScore = (m) => m.scoreA + m.scoreB > 0;
export function resultLine(m) {
  const [hi, lo] = [Math.max(m.scoreA, m.scoreB), Math.min(m.scoreA, m.scoreB)];
  return t(hasScore(m) ? 'winsScore' : 'winsFrom', { x: sideName(winnerSide(m)), y: sideName(loserSide(m)), s: `${hi}–${lo}` });
}

// dialog opens a window over the page and gives it back.
export function dialog(label, ...content) {
  const d = h('dialog', { class: 'chat-dialog', 'aria-label': label, onclose: () => d.remove(), onclick: (e) => { if (e.target === d) d.close(); } }, h('div', { class: 'stack' }, ...content));
  document.body.append(d);
  d.showModal();
  return d;
}

// shrink makes a photo smaller on the phone itself, which also removes the
// location.
export async function shrink(file, maxSide) {
  const url = URL.createObjectURL(file);
  const img = new Image();
  try {
    img.src = url;
    await img.decode();
  } catch {
    throw t('err_chat_bad_file');
  } finally {
    URL.revokeObjectURL(url);
  }
  const s = Math.min(1, maxSide / Math.max(img.naturalWidth, img.naturalHeight));
  const c = h('canvas', { width: String(Math.max(1, Math.round(img.naturalWidth * s))), height: String(Math.max(1, Math.round(img.naturalHeight * s))) });
  const g = c.getContext('2d');
  g.fillStyle = '#fff';
  g.fillRect(0, 0, c.width, c.height);
  g.drawImage(img, 0, 0, c.width, c.height);
  const out = await new Promise((resolve) => { c.toBlob(resolve, 'image/jpeg', 0.86); });
  if (!out) throw t('err_chat_bad_file');
  return out;
}
