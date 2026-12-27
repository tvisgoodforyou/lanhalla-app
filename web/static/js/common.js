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
const SVG = new Set(['svg', 'path']);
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
export function live(refresh, onState = () => {}, onChat = () => {}) {
  let timer = 0;
  let es = null;
  const connect = () => {
    es?.close();
    es = new EventSource('/api/events');
    es.onopen = () => onState(true);
    es.onerror = () => onState(false);
    es.onmessage = () => {
      clearTimeout(timer);
      timer = setTimeout(refresh, 60);
    };
    es.addEventListener('chat', onChat);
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
export function brandVars(org) {
  const readable = (bg, ink) => (contrast(org.brand, bg) >= 4.5 ? org.brand : ink);
  return {
    '--brand': org.brand,
    '--on-brand': textOn(org.brand),
    '--accent': org.accent,
    '--on-accent': textOn(org.accent),
    '--brand-on-light': readable('#f3f4f1', '#16181d'),
  };
}
export function applyBrand(org) {
  for (const [k, v] of Object.entries(brandVars(org))) document.documentElement.style.setProperty(k, v);
}

const darkQuery = matchMedia('(prefers-color-scheme: dark)');
export const getTheme = () => store('theme') || 'auto';
export function setTheme(v) {
  store('theme', v);
  applyTheme();
}
export function applyTheme() {
  const v = getTheme();
  document.documentElement.dataset.theme = v === 'auto' ? (darkQuery.matches ? 'dark' : 'light') : v;
}
darkQuery.addEventListener('change', applyTheme);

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

export function langSelect(value, onchange, attrs = {}) {
  return h('select', { 'aria-label': t('lang'), 'data-k': 'lang', ...attrs, value, onchange: (e) => onchange(e.target.value) },
    LANGS.map((l) => h('option', { value: l }, langLabel(l))));
}

export function segmented(options, value, pick, key, label) {
  return h('div', { class: 'seg', role: 'group', 'aria-label': label }, options.map(([v, name]) =>
    h('button', { type: 'button', 'data-k': key + v, 'aria-pressed': String(v === value), onclick: () => pick(v) }, name)));
}

// Dates and times are typed for the place of the LAN party. They are shown as
// typed, whatever time zone the phone is in.
const utc = (s) => new Date(s + (s.length === 10 ? 'T00:00:00Z' : ':00Z'));
const fmt = (o) => new Intl.DateTimeFormat(lang, { ...o, timeZone: 'UTC' });
export const timeOf = (s) => s.slice(11, 16);
export const dayOf = (s) => fmt({ weekday: 'long', day: 'numeric', month: 'long' }).format(utc(s));
export const shortWhen = (s) => fmt({ weekday: 'short' }).format(utc(s)) + ' ' + timeOf(s);
export function dateRange(a, b) {
  if (!a || !b || b < a) return '';
  return fmt({ day: 'numeric', month: 'long', year: 'numeric' }).formatRange(utc(a), utc(b));
}

export const playerName = (p) => (p.deleted ? t('deletedPlayer') : p.name);
export const sideName = (side) => side.map(playerName).join(' + ');
export const versus = (m) => `${sideName(m.a)} ${t('vs')} ${sideName(m.b)}`;
export const winnerSide = (m) => (m.winner === 'a' ? m.a : m.b);
export const loserSide = (m) => (m.winner === 'a' ? m.b : m.a);
export const hasScore = (m) => m.scoreA + m.scoreB > 0;
export function resultLine(m) {
  const [hi, lo] = [Math.max(m.scoreA, m.scoreB), Math.min(m.scoreA, m.scoreB)];
  return t(hasScore(m) ? 'winsScore' : 'winsFrom', { x: sideName(winnerSide(m)), y: sideName(loserSide(m)), s: `${hi}–${lo}` });
}
