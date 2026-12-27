// The page to sign up before the LAN party. It opens with the link of the
// organiser (#k=…), with someone's own link (#t=…), or for a player who is
// logged in. This device remembers the own links, for at most five people.
import { api, applyBrand, applyTheme, ask, dateRange, dayOf, errorText, getLang, h, langSelect, loadTexts, logo, mount, setLang, store, t } from './common.js';

const MAX = 5;
const app = document.getElementById('app');
const hash = new URLSearchParams(location.hash.slice(1));
const key = hash.get('k') || '';
const fresh = () => ({ name: '', days: null, games: '', note: '' });
const ui = { error: '', copied: -1, more: false, busy: false, draft: fresh(), claimed: null };
let info = null;
let shown = '';

function readTokens() {
  try {
    const list = JSON.parse(store('signups') || '[]');
    return Array.isArray(list) ? list.filter((x) => typeof x === 'string').slice(0, MAX) : [];
  } catch {
    return [];
  }
}
let tokens = readTokens();
function keep(list) {
  tokens = [...new Set(list)].slice(0, MAX);
  store('signups', JSON.stringify(tokens));
}
if (hash.get('t')) keep([hash.get('t'), ...tokens]);

async function load() {
  try {
    info = await api('POST', '/api/signup/look', { key, tokens });
    // Links that are of no use any more: picked up, withdrawn or long ago.
    const good = info.mine.filter((x) => x.token >= 0).map((x) => tokens[x.token]);
    if (info.edition && good.length !== tokens.length) {
      keep(good);
      info.mine.filter((x) => x.token >= 0).forEach((x, i) => { x.token = i; });
    }
    applyBrand(info.org, true);
    setLang(store('lang') || info.org.lang);
    if (ui.offline) ui.error = '';
    ui.offline = false;
  } catch (e) {
    ui.offline = true;
    ui.error = errorText(e);
  }
  const next = JSON.stringify([info, ui.error]);
  if (next !== shown) render();
  shown = next;
}

async function act(fn) {
  if (ui.busy) return;
  ui.busy = true;
  ui.error = '';
  try {
    await fn();
  } catch (e) {
    ui.error = errorText(e);
  }
  ui.busy = false;
  shown = '';
  await load();
}

const send = (asMe) => act(async () => {
  const d = ui.draft;
  const { token } = await api('POST', '/api/signup', { key, asMe, name: asMe ? '' : d.name, days: d.days || info.days || [], games: d.games, note: d.note });
  if (token) keep([token, ...tokens]);
  ui.draft = fresh();
  ui.more = false;
  scrollTo(0, 0);
});

const claim = (x) => act(async () => {
  ui.claimed = { ...await api('POST', '/api/signup/claim', { token: tokens[x.token] }), name: x.name };
  keep(tokens.filter((_, i) => i !== x.token));
  scrollTo(0, 0);
});

const withdraw = async (x) => {
  if (await ask(t('suWithdrawSure', { x: x.name }))) act(() => api('POST', '/api/signup/withdraw', { token: x.token < 0 ? '' : tokens[x.token] }));
};

async function copy(x) {
  const link = `${location.origin}/inschrijven#t=${tokens[x.token]}`;
  try {
    await navigator.clipboard.writeText(link);
    ui.copied = x.token;
    render();
  } catch {
    prompt(t('copy'), link); // the browser refuses: let the person copy it
  }
}

const TEXT = { new: 'suNew', waiting: 'suWaiting', approved: 'suApproved', refused: 'suRefused' };

function mineCard(x) {
  const own = x.token >= 0;
  return h('section', { class: 'card stack' }, h('h2', { class: 'wrap' }, x.name), h('p', { role: 'status' }, t(TEXT[x.status])),
    x.status === 'approved' && (own
      ? h('button', { class: 'btn primary big', 'data-k': 'claim' + x.token, onclick: () => claim(x) }, t('suClaim'))
      : h('a', { class: 'btn primary big', href: '/' }, t('suOpen'))),
    x.status !== 'approved' && h('div', { class: 'row' },
      own && x.status !== 'refused' && h('button', { class: 'btn', 'data-k': 'copy' + x.token, onclick: () => copy(x) }, t(ui.copied === x.token ? 'copied' : 'suMyLink')),
      h('button', { class: 'btn quiet', 'data-k': 'withdraw' + x.token, onclick: () => withdraw(x) }, t(x.status === 'refused' ? 'remove' : 'suWithdraw'))),
    own && ['new', 'waiting'].includes(x.status) && h('p', { class: 'sub' }, t('suKeep')));
}

function claimedCard() {
  const { code, name, loggedIn } = ui.claimed;
  return h('section', { class: 'card stack' }, h('h2', { class: 'wrap' }, t('suCodeOf', { x: name })), h('div', { class: 'code signup-code' }, code), h('p', {}, t('suCodeKeep')),
    loggedIn && h('a', { class: 'btn primary big', href: '/' }, t('suOpen')));
}

function formView(asMe) {
  const d = ui.draft;
  const text = (name, label, max, attrs = {}) => h('div', { class: 'stack field' }, h('label', { for: 'f-' + name }, t(label)),
    h('input', { id: 'f-' + name, 'data-k': 'f-' + name, maxlength: String(max), autocomplete: 'off', value: d[name], oninput: (e) => { d[name] = e.target.value; }, ...attrs }));
  const picked = () => d.days || info.days;
  return h('form', { class: 'card stack', onsubmit: (e) => { e.preventDefault(); send(asMe); } },
    h('h2', { class: 'wrap' }, asMe ? t('suAsMe', { x: info.me.name }) : t('suTitle')),
    info.full && h('p', { class: 'notice' }, t('suFull')),
    !asMe && text('name', 'suName', 24, { required: true }),
    info.ask.days && h('fieldset', {}, h('legend', {}, t('suDays')), info.days.map((day) => h('label', { class: 'check' },
      h('input', { type: 'checkbox', 'data-k': 'd' + day, checked: picked().includes(day), onchange: (e) => { d.days = e.target.checked ? [...picked(), day] : picked().filter((x) => x !== day); } }), dayOf(day)))),
    info.ask.games && text('games', 'suGames', 120),
    info.ask.note && text('note', 'suNote', 200),
    h('p', { class: 'sub' }, t('suPrivacy')),
    h('button', { class: 'btn primary big', 'data-k': 'send' }, t('suSend')),
    h('p', { class: 'sub' }, t('suUntil', { x: dayOf(info.until) })));
}

function content() {
  const { mine, me, open } = info;
  const out = [ui.claimed && claimedCard(), mine.map(mineCard)];
  const asMe = Boolean(me) && !me.joined && !mine.some((x) => x.token < 0);
  const other = open && info.key && tokens.length < MAX;
  if (open && asMe) out.push(formView(true));
  else if (other && (ui.more || (!mine.length && !me && !ui.claimed))) out.push(formView(false));
  else {
    if (me?.joined && !ui.claimed && !mine.some((x) => x.token < 0)) out.push(h('section', { class: 'card stack' }, h('p', {}, t('suJoined', { x: me.name })), h('a', { class: 'btn primary', href: '/' }, t('suOpen'))));
    if (other) out.push(h('button', { class: 'btn', 'data-k': 'more', onclick: () => { ui.more = true; render(); } }, t('suMore')));
    else if (!mine.length && !me?.joined && !ui.claimed) out.push(h('p', { class: 'card' }, t('suClosed')), h('a', { class: 'btn', href: '/' }, t('suHaveCode')));
  }
  return out;
}

function render() {
  if (!info) return mount(app, h('p', { class: 'notice' }, ui.error));
  const { org, edition } = info;
  document.title = `${t('suPage')} · ${org.name || 'Lanhalla'}`;
  mount(app, h('main', { class: 'join signup' },
    h('div', { class: 'row spread top' }, logo(org), langSelect(getLang(), (l) => { store('lang', l); setLang(l); render(); })),
    h('div', {}, org.name), h('h1', {}, edition ? edition.name : t('suPage')), edition && h('div', {}, dateRange(edition.from, edition.to)),
    h('p', { class: 'error', role: 'alert' }, ui.error), content()));
}

applyTheme();
await loadTexts();
setLang(store('lang') || (navigator.language || '').slice(0, 2));
await load();
// Look whether there is an answer, but only while someone is watching.
const look = () => { if (!document.hidden && !ui.busy) load(); };
setInterval(() => { if (ui.offline || info?.mine.length) look(); }, 30000);
document.addEventListener('visibilitychange', look);
addEventListener('hashchange', () => location.reload());
