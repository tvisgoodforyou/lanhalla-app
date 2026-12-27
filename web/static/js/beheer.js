import {
  api, applyBrand, applyTheme, brandVars, dateRange, errorText, getLang, getTheme, h, langLabel, LANGS, langSelect, live, loadTexts, logo,
  mount, playerName, resultLine, segmented, setLang, setTheme, shortWhen, sideName, store, t, versus, winnerSide,
} from './common.js';
import { reportsView } from './meldingen.js';
import { watchURL } from './streams.js';

const app = document.getElementById('app');
let status = null;
let S = null; // everything the organiser may see
const codes = new Map(); // codes made in this window: player id -> { code, qr }
const ui = { step: 0, error: '', address: '', copied: '', obsHere: true }; // step 0 is the management page
let draft = null; // what is typed in the wizard

const COMBOS = [['#1f3fd1', '#ffd23f'], ['#b8202c', '#16181d'], ['#0b6b4f', '#ff9f43'], ['#6b2a86', '#5fe0d0'], ['#16181d', '#ff7ab0']];
const IDEAS = [['Rocket League', 'solo'], ['Counter-Strike 2', 'team'], ['Age of Empires II', 'team'], ['EA Sports FC', 'solo'], ['Mario Kart', 'solo']];

function chooseLang(l) {
  store('lang', l);
  setLang(l);
  render();
}

// ---------- server ----------

async function load() {
  status = await api('GET', '/api/admin/status');
  S = null;
  if (status.loggedIn) {
    S = await api('GET', '/api/admin/state');
    S.reports = (await api('GET', '/api/admin/reports')).reports;
    applyBrand(S.org);
    if (!store('lang') && S.org.setupDone) setLang(S.org.lang);
    if (!S.addresses.includes(ui.address)) ui.address = S.addresses[0] || '';
    if (!S.org.setupDone && ui.step === 0) openWizard(1);
  }
}

async function refresh() {
  try {
    const before = JSON.stringify([status, S]);
    await load();
    if (JSON.stringify([status, S]) !== before) update();
  } catch (e) {
    showError(e);
  }
}

// act runs one change and shows what went wrong, if anything. The page itself
// follows from the fresh state.
async function act(fn) {
  setError('');
  try {
    await fn();
    await load();
    update();
    return true;
  } catch (e) {
    showError(e);
    return false;
  }
}

function setError(text) {
  ui.error = text;
  const box = document.getElementById('error');
  if (box) box.textContent = text;
}
function showError(e) {
  if (e.status === 401 && e.code === 'login' && S) {
    S = null;
    status.loggedIn = false;
    render();
  }
  setError(errorText(e));
}
const errorBox = () => h('p', { id: 'error', class: 'error', role: 'alert' }, ui.error);

// ---------- password ----------

function passwordView() {
  const first = !status.passwordSet;
  const one = h('input', { id: 'pw', type: 'password', required: true, minlength: first ? '10' : undefined, maxlength: '200', autocomplete: first ? 'new-password' : 'current-password' });
  const two = h('input', { id: 'pw2', type: 'password', required: true, maxlength: '200', autocomplete: 'new-password' });
  const submit = async (e) => {
    e.preventDefault();
    if (first && one.value !== two.value) return setError(t('passwordDiffer'));
    await act(() => api('POST', first ? '/api/admin/password' : '/api/admin/login', { password: one.value }));
  };
  return h('main', { class: 'join' },
    h('div', { class: 'row spread top' }, logo({}), langSelect(getLang(), chooseLang)),
    h('div', {}, 'Lanhalla'),
    h('h1', {}, first ? t('choosePassword') : t('admin')),
    first && h('p', {}, t('passwordWhy')),
    h('form', { class: 'stack', onsubmit: submit },
      h('label', { for: 'pw' }, t('password')), one,
      first && [h('label', { for: 'pw2' }, t('passwordAgain')), two],
      h('button', { class: 'btn accent big' }, first ? t('next') : t('login')),
      errorBox()),
    !first && h('p', { class: 'small' }, t('forgot')));
}

// ---------- wizard ----------

const STEPS = ['stepStyle', 'stepDate', 'stepGames', 'stepInvite'];
const QUESTIONS = ['qStyle', 'qDate', 'qGames', 'qInvite'];

function openWizard(step) {
  const today = new Date();
  const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  const known = S.edition ? S.games : [];
  draft = {
    org: { name: S.org.name, lang: S.org.name ? S.org.lang : getLang(), brand: S.org.brand, accent: S.org.accent, plate: S.org.plate },
    edition: S.edition
      ? { name: S.edition.name, from: S.edition.from, to: S.edition.to, place: S.edition.place }
      : { name: 'LAN Party ' + today.getFullYear(), from: iso(today), to: iso(new Date(today.getFullYear(), today.getMonth(), today.getDate() + 2)), place: '' },
    games: [
      ...known.map((g) => ({ ...g, on: true })),
      ...IDEAS.filter(([n]) => !known.some((g) => g.name.toLowerCase() === n.toLowerCase())).map(([name, mode]) => ({ id: 0, name, mode, on: false })),
    ],
    newGame: '',
    newMode: 'solo',
    theme: 'light',
  };
  ui.step = step;
}

async function saveStep() {
  if (ui.step === 1) return act(() => api('PUT', '/api/admin/org', draft.org));
  if (ui.step === 2) return act(() => api('PUT', '/api/admin/edition', draft.edition));
  if (ui.step === 3) {
    const games = draft.games.filter((g) => g.on).map(({ id, name, mode }) => ({ id, name, mode }));
    const ok = await act(() => api('PUT', '/api/admin/games', { games }));
    if (ok) openWizard(3); // new games now have an ID
    return ok;
  }
  return true;
}

async function go(step) {
  if (step === ui.step) return;
  // Going back never loses typed text: the draft stays until the wizard closes.
  if (step > ui.step && !(await saveStep())) return;
  ui.step = step;
  setError('');
  render();
  scrollTo(0, 0);
  app.querySelector('h1')?.focus();
}

async function closeWizard() {
  if (!(await saveStep())) return;
  if (!(await act(() => api('POST', '/api/admin/setup-done', {})))) return;
  ui.step = 0;
  render();
  scrollTo(0, 0);
}

function wizardView() {
  const reached = S.org.setupDone ? 4 : !S.org.name ? 1 : !S.edition ? 2 : 4;
  return h('div', { class: 'wizard' },
    h('nav', { class: 'steps', 'aria-label': t('newLan') },
      h('strong', {}, S.org.setupDone ? t('settings') : t('newLan')),
      STEPS.map((key, i) => h('button', {
        'data-k': 'step' + i, 'aria-current': ui.step === i + 1 ? 'step' : undefined,
        disabled: i + 1 > Math.max(reached, ui.step), onclick: () => go(i + 1),
      }, h('span', { class: 'nr', 'aria-hidden': 'true' }, String(i + 1)), t(key))),
      h('div', { class: 'push' }, langSelect(getLang(), chooseLang))),
    h('main', { class: 'step' },
      h('h1', { tabindex: '-1' }, t(QUESTIONS[ui.step - 1])),
      [styleStep, dateStep, gamesStep, inviteStep][ui.step - 1](),
      errorBox(),
      h('div', { class: 'row spread push' },
        ui.step > 1 ? h('button', { class: 'btn line', onclick: () => go(ui.step - 1) }, t('back')) : h('span'),
        h('div', { class: 'row' },
          S.org.setupDone && ui.step < 4 && h('button', { class: 'btn line', onclick: closeWizard }, t('toAdmin')),
          ui.step < 4 ? h('button', { class: 'btn brand', 'data-k': 'next', onclick: () => go(ui.step + 1) }, t('next'))
            : h('button', { class: 'btn brand', onclick: closeWizard }, t('toAdmin'))))),
    h('aside', { class: 'preview', id: 'preview' }, preview()));
}

const redrawPreview = () => mount(document.getElementById('preview'), preview());

function field(key, input, hint) {
  return h('div', { class: 'stack field' }, h('label', { for: input.id }, t(key)), input, hint && h('div', { class: 'sub' }, hint));
}
function bound(obj, key, attrs) {
  return h('input', { id: 'f-' + key, 'data-k': 'f-' + key, ...attrs, value: obj[key], oninput: (e) => { obj[key] = e.target.value; redrawPreview(); } });
}

function styleStep() {
  const o = draft.org;
  const color = (key, label) => h('div', { class: 'stack' }, h('label', { for: 'f-' + key }, t(label)),
    h('div', { class: 'row' }, bound(o, key, { type: 'color' })));
  const pick = async (e) => {
    const file = e.target.files[0];
    if (!file) return;
    if (file.size > 5 * 1024 * 1024) return setError(t('err_bad_image'));
    await act(() => api('PUT', '/api/admin/logo', file));
  };
  return [
    field('orgName', bound(o, 'name', { maxlength: '40', required: true })),
    field('defaultLang', h('select', { id: 'f-lang', 'data-k': 'f-lang', value: o.lang, onchange: (e) => { o.lang = e.target.value; } },
      LANGS.map((l) => h('option', { value: l }, langLabel(l)))), t('langHint')),
    h('div', { class: 'stack' }, h('label', { for: 'f-logo' }, t('logo')), h('div', { class: 'row' }, h('div', { class: 'logo-box' }, logo({ ...S.org, plate: o.plate })),
      h('div', { class: 'stack grow' }, h('div', { class: 'sub' }, t('logoPick')),
        h('input', { id: 'f-logo', 'data-k': 'f-logo', type: 'file', accept: 'image/png,image/jpeg,image/webp', onchange: pick }))),
    S.org.logoVersion > 0 && h('button', { class: 'btn line small-btn', onclick: () => act(() => api('DELETE', '/api/admin/logo')) }, t('logoRemove'))),
    S.org.logoVersion > 0 && h('div', { class: 'stack' }, h('strong', {}, t('plate')),
      segmented([['none', t('plateNone')], ['light', t('plateLight')], ['dark', t('plateDark')]], o.plate, (v) => { o.plate = v; render(); }, 'plate', t('plate')),
      h('div', { class: 'sub' }, t('plateHint'))),
    h('div', { class: 'row wide' }, color('brand', 'mainColor'), color('accent', 'secondColor')),
    h('div', { class: 'stack' }, h('strong', {}, t('combos')), h('div', { class: 'row' }, COMBOS.map(([b, a]) => h('button', {
      class: 'combo', 'data-k': 'c' + b, 'aria-label': `${b} ${a}`, 'aria-pressed': String(o.brand === b && o.accent === a),
      onclick: () => { o.brand = b; o.accent = a; render(); },
    }, h('span', { style: { background: b } }), h('span', { style: { background: a } }))))),
    h('div', { class: 'sub' }, t('colorHint')),
  ];
}

function dateStep() {
  const e = draft.edition;
  return [
    field('editionName', bound(e, 'name', { maxlength: '40', required: true })),
    h('div', { class: 'row even' }, field('from', bound(e, 'from', { type: 'date' })), field('to', bound(e, 'to', { type: 'date' }))),
    field('location', bound(e, 'place', { maxlength: '80' })),
  ];
}

function gamesStep() {
  const used = new Set(S.matches.map((m) => m.gameId));
  const add = (e) => {
    e.preventDefault();
    const name = draft.newGame.trim();
    if (!name) return;
    if (draft.games.some((g) => g.name.toLowerCase() === name.toLowerCase())) return setError(t('err_name_taken'));
    draft.games.push({ id: 0, name, mode: draft.newMode, on: true });
    draft.newGame = '';
    setError('');
    render();
  };
  const modes = () => [h('option', { value: 'solo' }, t('solo')), h('option', { value: 'team' }, t('team'))];
  return [
    h('div', { class: 'games' }, draft.games.map((g, i) => h('button', {
      class: 'game', 'data-k': 'g' + i, 'aria-pressed': String(g.on), disabled: used.has(g.id),
      onclick: () => { g.on = !g.on; render(); },
    }, h('strong', {}, g.name), h('span', {}, t(g.mode))))),
    used.size > 0 && h('div', { class: 'sub' }, t('gameUsedHint')),
    h('form', { class: 'row end', onsubmit: add },
      field('addGame', h('input', { id: 'f-new', 'data-k': 'f-new', maxlength: '32', value: draft.newGame, oninput: (e) => { draft.newGame = e.target.value; } })),
      field('mode', h('select', { id: 'f-mode', value: draft.newMode, onchange: (e) => { draft.newMode = e.target.value; } }, modes())),
      h('button', { class: 'btn line' }, t('add'))),
  ];
}

function inviteStep() {
  return [h('p', {}, t('inviteHow')), addressPicker(), invites()];
}

// ---------- preview ----------

function preview() {
  const o = { ...S.org, ...draft.org };
  const e = draft.edition;
  const vars = brandVars(o);
  return [
    h('strong', {}, t('preview')),
    segmented([['light', t('themeLight')], ['dark', t('themeDark')]], draft.theme, (v) => { draft.theme = v; redrawPreview(); }, 'pv', t('view')),
    h('div', { class: 'mini-phone', 'data-theme': draft.theme, style: vars },
      h('div', { class: 'mini-head' }, logo(o), h('div', {}, o.name), h('div', { class: 'mini-title' }, e.name), h('div', {}, dateRange(e.from, e.to), h('br'), e.place)),
      h('div', { class: 'mini-body' }, h('div', { class: 'mini-card' }, t('matchLive')), draft.games.filter((g) => g.on).slice(0, 4).map((g) => h('div', { class: 'mini-line' }, g.name)))),
    h('div', { class: 'stack' }, h('div', {}, t('bigScreen')), h('div', { class: 'mini-screen', style: vars },
      h('div', { class: 'row' }, logo(o), h('strong', {}, t('tabLadder'))),
      h('div', { class: 'mini-row first' }, h('span', {}, '1. Noor'), h('span', {}, '12')), h('div', { class: 'mini-row' }, h('span', {}, '2. Tank'), h('span', {}, '9')))),
  ];
}

// ---------- players and invites ----------

const base = () => `http://${ui.address}:${S.port}/`;

async function makeCode(result) {
  codes.set(result.id, { code: result.code, address: '', qr: null });
  await drawCodes();
}

// drawCodes makes the QR codes for the chosen address.
async function drawCodes() {
  for (const c of codes.values()) {
    if (ui.address && c.address !== ui.address) {
      c.qr = await api('POST', '/api/admin/qr', { text: `${base()}#code=${c.code}` });
      c.address = ui.address;
    }
  }
}

function addressPicker() {
  if (!S.addresses.length) return h('p', { class: 'notice' }, t('noNetwork'));
  if (S.addresses.length === 1) return h('p', { class: 'sub' }, `${t('address')}: `, h('strong', {}, base()));
  return field('address', h('select', {
    id: 'f-address', 'data-k': 'f-address', value: ui.address,
    onchange: async (e) => { ui.address = e.target.value; await act(drawCodes); render(); },
  }, S.addresses.map((a) => h('option', { value: a }, `http://${a}:${S.port}/`))));
}

function invites() {
  const name = h('input', { id: 'f-player', 'data-k': 'f-player', maxlength: '24', required: true, autocomplete: 'off' });
  const add = async (e) => {
    e.preventDefault();
    const ok = await act(async () => makeCode(await api('POST', '/api/admin/players', { name: name.value })));
    const field = document.getElementById('f-player');
    if (ok && field) field.value = '';
    field?.focus();
  };
  const renew = async (p) => {
    if (await ask(t('newCodeSure', { x: p.name }))) act(async () => makeCode(await api('POST', `/api/admin/players/${p.id}/code`, {})));
  };
  const remove = async (p) => {
    if (!(await ask(t('removePlayerSure', { x: p.name })))) return;
    codes.delete(p.id);
    act(() => api('DELETE', `/api/admin/players/${p.id}`));
  };
  const fresh = S.players.filter((p) => codes.has(p.id));
  return h('div', { class: 'stack gap' },
    h('form', { class: 'row end', onsubmit: add }, field('playerName', name), h('button', { class: 'btn dark' }, t('add'))),
    fresh.length > 0 && [
      h('p', { class: 'notice' }, t('codeOnce')),
      h('div', { class: 'cards', id: 'print' }, fresh.map((p) => {
        const c = codes.get(p.id);
        return h('div', { class: 'invite' }, h('strong', {}, p.name),
          c.qr && h('svg', { class: 'qr', viewBox: `-3 -3 ${c.qr.size + 6} ${c.qr.size + 6}`, role: 'img', 'aria-label': t('qrFor', { x: p.name }) }, h('path', { d: c.qr.path })),
          h('div', { class: 'code' }, c.code), S.addresses.length > 0 && h('div', { class: 'small' }, base()));
      })),
      h('button', { class: 'btn line', onclick: () => print() }, t('print'))],
    S.players.length === 0 ? h('p', { class: 'sub' }, t('noPlayers')) : h('ul', { class: 'plain-list' }, S.players.map((p) => h('li', {},
      h('span', { class: 'grow' }, p.name),
      h('button', { class: 'btn line small-btn', 'data-k': 'renew' + p.id, 'aria-label': `${t('newCode')}: ${p.name}`, onclick: () => renew(p) }, t('newCode')),
      h('button', { class: 'btn danger small-btn', 'data-k': 'del' + p.id, 'aria-label': `${t('remove')}: ${p.name}`, onclick: () => remove(p) }, t('remove'))))));
}

// ask shows a question with yes and cancel, and resolves to true or false.
function ask(question) {
  return new Promise((resolve) => {
    const d = h('dialog', { onclose: () => { d.remove(); resolve(d.returnValue === 'yes'); } },
      h('form', { method: 'dialog', class: 'stack' }, h('p', {}, question), h('div', { class: 'row' },
        h('button', { class: 'btn danger', value: 'yes', type: 'submit' }, t('yes')),
        h('button', { class: 'btn line', type: 'submit', autofocus: true }, t('cancel')))));
    d.querySelector('.danger').value = 'yes';
    document.body.append(d);
    d.showModal();
  });
}

// ---------- management page ----------

let board = null; // the parts of the management page that are redrawn separately

function adminView() {
  board = {
    head: h('header', { class: 'bar wide-bar' }), matches: h('section', { class: 'stack gap' }), form: h('section', { class: 'panel stack' }),
    ladder: h('section'), ann: h('section', { class: 'stack' }), players: h('section', { class: 'stack' }), streams: h('section', { class: 'stack' }), streamForm: h('section', { class: 'stack' }), obs: h('section', { class: 'stack' }), screen: h('section', { class: 'stack' }), prefs: h('section', { class: 'stack' }), reports: h('section', { class: 'stack' }),
  };
  const page = h('div', { class: 'manage' }, board.head, errorBox(), h('main', { class: 'columns' },
    h('div', { class: 'col big-col' }, board.reports, board.matches, board.form, board.ladder),
    h('div', { class: 'col' }, board.ann, h('div', { class: 'stack gap' }, board.streams, board.streamForm), board.obs, board.screen, board.players, board.prefs)));
  drawBoard(true);
  return page;
}

// drawBoard refreshes the lists. The forms are only rebuilt when their choices
// change, so a refresh never wipes out what someone is typing.
let formKey = '';
let playersKey = '';
function drawBoard(all) {
  mount(board.head, logo(S.org), h('div', { class: 'grow' }, h('div', {}, S.org.name), h('h1', {}, S.edition.name)),
    h('a', { class: 'btn accent', href: '/scherm#' + S.screenToken, target: '_blank', rel: 'noopener' }, t('openScreen')),
    h('button', { class: 'btn on-brand', 'data-k': 'settings', onclick: () => { openWizard(1); setError(''); render(); } }, t('settings')),
    h('button', { class: 'btn on-brand', 'data-k': 'logout', onclick: () => act(() => api('POST', '/api/admin/logout', {})) }, t('logout')));
  mount(board.reports, reportsView(S.reports, act, ask));
  board.reports.style.setProperty('display', S.reports.length ? '' : 'none');
  mount(board.matches, matchesView());
  mount(board.ladder, ladderView());
  mount(board.streams, streamsView());
  mount(board.obs, obsView());
  mount(board.screen, screenView());
  const fk = JSON.stringify([S.games, S.players, getLang()]);
  if (all || fk !== formKey) mount(board.form, matchForm());
  formKey = fk;
  const pk = JSON.stringify([S.players, S.addresses, ui.address, [...codes], getLang()]);
  if (all || pk !== playersKey) mount(board.players, h('h2', {}, t('players')), addressPicker(), invites());
  playersKey = pk;
  if (all) {
    mount(board.ann, announcementView());
    mount(board.streamForm, streamForm());
    mount(board.prefs, h('h2', {}, t('view')), langSelect(getLang(), chooseLang),
      segmented([['auto', t('themeAuto')], ['light', t('themeLight')], ['dark', t('themeDark')]], getTheme(), (v) => { setTheme(v); render(); }, 'theme', t('view')),
      h('div', { class: 'sub' }, 'Lanhalla ' + S.version));
  }
  const now = document.getElementById('ann-now');
  if (now) now.textContent = S.edition.announcement ? t('shownNow', { x: S.edition.announcement }) : t('annHint');
}

function matchesView() {
  const order = { reported: 0, live: 1, planned: 2, done: 3 };
  const list = [...S.matches].sort((a, b) => order[a.status] - order[b.status] || (a.status === 'done' ? (a.finishedAt < b.finishedAt ? 1 : -1) : 0));
  return [h('h2', {}, t('matches')), list.length ? list.map(matchRow) : h('p', { class: 'sub' }, t('noMatches'))];
}

function matchRow(m) {
  const url = `/api/admin/matches/${m.id}`;
  const btn = (key, cls, fn, k) => h('button', { class: 'btn ' + cls, 'data-k': k + m.id, onclick: fn }, t(key));
  const remove = btn('remove', 'danger small-btn', async () => { if (await ask(t('removeMatchSure'))) act(() => api('DELETE', url)); }, 'mdel');
  const head = h('div', { class: 'row spread' }, h('strong', { class: 'wrap grow' }, versus(m)),
    h('span', { class: 'tag ' + m.status }, t({ planned: 'stPlanned', live: 'stLive', reported: 'stReported', done: 'stDone' }[m.status])));
  const info = h('div', { class: 'sub' }, `${m.game}, ${t('bestOf', { n: m.bestOf })}, ${shortWhen(m.startsAt)}`);
  if (m.status === 'planned') {
    return h('article', { class: 'panel stack' }, head, info, h('div', { class: 'row' }, btn('start', 'brand', () => act(() => api('POST', url + '/start', {})), 'mstart'), remove));
  }
  if (m.status === 'done') {
    return h('article', { class: 'panel stack' }, head, info, h('div', {}, resultLine(m)),
      h('div', { class: 'row' }, btn('reopen', 'line small-btn', () => act(() => api('POST', url + '/reopen', {})), 'mre'), m.onStream && obsPick(m), remove));
  }
  const need = Math.floor(m.bestOf / 2) + 1;
  const score = (a, b) => act(() => api('PUT', url + '/score', { a, b }));
  const side = (names, key, value, set) => {
    const name = sideName(names);
    return h('div', { class: 'stack grow' }, h('strong', { class: 'wrap' }, name), h('div', { class: 'row' },
      h('button', { class: 'btn line step-btn', 'data-k': `m${m.id}${key}-`, 'aria-label': t('minus', { x: name }), disabled: value === 0, onclick: () => set(value - 1) }, '−'),
      h('span', { class: 'count' }, String(value)),
      h('button', { class: 'btn line step-btn', 'data-k': `m${m.id}${key}+`, 'aria-label': t('plus', { x: name }), disabled: value === need, onclick: () => set(value + 1) }, '+')));
  };
  return h('article', { class: 'panel stack live' }, head, info,
    h('div', { class: 'row even' }, side(m.a, 'a', m.scoreA, (v) => score(v, m.scoreB)), side(m.b, 'b', m.scoreB, (v) => score(m.scoreA, v))),
    m.status === 'reported' ? h('strong', {}, t('reported', { x: sideName(winnerSide(m)) })) : h('div', { class: 'sub' }, t('bestScoreHint', { n: need })),
    h('div', { class: 'row' }, btn('confirmResult', 'brand', () => act(() => api('POST', url + '/confirm', {})), 'mok'), obsPick(m), remove));
}

// obsPick chooses which match the stream shows when several are being played.
function obsPick(m) {
  return h('button', {
    class: 'btn small-btn ' + (m.onStream ? 'dark' : 'line'), 'data-k': 'mobs' + m.id, 'aria-pressed': String(m.onStream),
    onclick: () => act(() => api('PUT', `/api/admin/matches/${m.id}/on-stream`, { on: !m.onStream })),
  }, t(m.onStream ? 'inObs' : 'showInObs'));
}

function matchForm() {
  if (!S.games.length || S.players.length < 2) return h('div', { class: 'sub' }, `${t('newMatch')}: ${S.games.length ? t('noPlayers') : t('qGames')}`);
  const game = h('select', { id: 'm-game', onchange: () => drawSides() }, S.games.map((g) => h('option', { value: String(g.id) }, `${g.name} (${t(g.mode)})`)));
  const best = h('select', { id: 'm-best', value: '3' }, [1, 3, 5, 7].map((n) => h('option', { value: String(n) }, t('bestOf', { n }))));
  const d = new Date();
  const soon = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  const isoToday = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  const day = isoToday >= S.edition.from && isoToday <= S.edition.to ? isoToday : S.edition.from;
  const when = h('input', { id: 'm-when', type: 'datetime-local', required: true, value: `${day}T${day === isoToday ? soon : '20:00'}` });
  const sides = h('div', { class: 'row even top-align' });
  const pick = (key, side) => {
    const team = S.games.find((g) => String(g.id) === game.value).mode === 'team';
    if (!team) {
      return field(key, h('select', { id: 'm-' + side, 'data-side': side, value: String(S.players[side === 'a' ? 0 : 1].id) },
        S.players.map((p) => h('option', { value: String(p.id) }, playerName(p)))));
    }
    return h('fieldset', { 'data-side': side }, h('legend', {}, t(key)), S.players.map((p) => h('label', { class: 'check' },
      h('input', { type: 'checkbox', value: String(p.id), onchange: (e) => {
        // A player is on one side only.
        if (e.target.checked) sides.querySelectorAll(`input[value="${p.id}"]`).forEach((x) => { if (x !== e.target) x.checked = false; });
      } }), p.name)));
  };
  const drawSides = () => sides.replaceChildren(pick('sideA', 'a'), pick('sideB', 'b'));
  const chosen = (side) => {
    const el = sides.querySelector(`[data-side="${side}"]`);
    return el.tagName === 'SELECT' ? [Number(el.value)] : [...el.querySelectorAll('input:checked')].map((x) => Number(x.value));
  };
  drawSides();
  return h('form', { class: 'stack gap', onsubmit: async (e) => {
    e.preventDefault();
    const ok = await act(() => api('POST', '/api/admin/matches', { gameId: Number(game.value), bestOf: Number(best.value), startsAt: when.value, a: chosen('a'), b: chosen('b') }));
    if (ok) drawSides();
  } },
  h('h2', {}, t('newMatch')),
  h('div', { class: 'row even' }, field('game', game), field('bestOfLabel', best), field('when', when)),
  sides,
  h('button', { class: 'btn dark' }, t('add')));
}

function ladderView() {
  const rows = S.ladders[0];
  return [h('h2', {}, t('tabLadder')), rows.length ? h('div', { class: 'scroll' }, h('table', {},
    h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, t('place')), h('th', { scope: 'col' }, t('player')), ['played', 'won', 'points'].map((k) => h('th', { scope: 'col', class: 'num' }, t(k))))),
    h('tbody', {}, rows.map((r) => h('tr', {}, h('td', {}, String(r.pos)), h('th', { scope: 'row' }, r.name), h('td', { class: 'num' }, String(r.played)), h('td', { class: 'num' }, String(r.won)), h('td', { class: 'num' }, h('strong', {}, String(r.points)))))))) : h('p', { class: 'sub' }, t('noPlayers'))];
}

function announcementView() {
  const input = h('input', { id: 'ann', maxlength: '120', autocomplete: 'off' });
  const send = async (text) => { if (await act(() => api('PUT', '/api/admin/announcement', { text }))) input.value = ''; };
  return [h('h2', {}, h('label', { for: 'ann' }, t('announcement'))),
    h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); if (input.value.trim()) send(input.value); } }, input,
      h('div', { class: 'row' }, h('button', { class: 'btn dark' }, t('sendAll')), h('button', { class: 'btn line', type: 'button', onclick: () => send('') }, t('clear')))),
    h('div', { class: 'sub wrap', id: 'ann-now', role: 'status' }, '')];
}

const visibilities = () => [['link', t('visLink')], ['public', t('visPublic')]];

function streamsView() {
  const url = (s) => `/api/admin/streams/${s.id}`;
  return [h('h2', {}, t('streams')), S.streams.map((s) => h('div', { class: 'panel stack' },
    h('strong', { class: 'wrap' }, s.title),
    h('a', { class: 'small wrap', href: watchURL(s), target: '_blank', rel: 'noopener' }, watchURL(s)),
    segmented(visibilities(), s.visibility, (v) => act(() => api('PUT', url(s), { visibility: v })), `vis${s.id}`, `${t('whoSees')} ${s.title}`),
    h('button', { class: 'btn danger small-btn', 'data-k': 'sdel' + s.id, onclick: async () => {
      if (await ask(t('removeStreamSure', { x: s.title }))) act(() => api('DELETE', url(s)));
    } }, t('remove'))))];
}

function streamForm() {
  const title = h('input', { id: 's-title', maxlength: '40', required: true, autocomplete: 'off', value: S.edition.name.slice(0, 40) });
  const link = h('input', { id: 's-link', maxlength: '300', required: true, autocomplete: 'off', placeholder: 'https://youtu.be/…' });
  const vis = h('select', { id: 's-vis', value: 'link' }, visibilities().map(([v, name]) => h('option', { value: v }, name)));
  return h('form', { class: 'stack', onsubmit: async (e) => {
    e.preventDefault();
    if (await act(() => api('POST', '/api/admin/streams', { title: title.value, link: link.value, visibility: vis.value }))) link.value = '';
  } }, field('streamTitle', title), field('streamLink', link), field('whoSees', vis, t('streamHint')), h('button', { class: 'btn dark' }, t('add')));
}

function obsView() {
  const root = ui.obsHere ? `http://localhost:${S.port}/` : base();
  return [h('h2', {}, t('obsTitle')), h('div', { class: 'sub' }, t('obsHow')),
    h('strong', {}, t('obsWhere')),
    segmented([[true, t('obsHere')], [false, t('obsOther')]], ui.obsHere, (v) => { ui.obsHere = v; mount(board.obs, obsView()); }, 'obs', t('obsWhere')),
    h('ul', { class: 'plain-list' }, [['ladder', 'obsLadder'], ['match', 'obsMatch'], ['straks', 'obsNext']].map(([view, key]) =>
      h('li', {}, h('span', { class: 'grow' }, t(key)), copyButton(`${root}obs/${view}#${S.screenToken}`, t(key), !ui.obsHere && !ui.address))))];
}

function copyButton(link, name, disabled) {
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(link);
      ui.copied = link;
    } catch {
      prompt(t('copy'), link); // the browser refuses: let the person copy it
    }
    if (board) drawBoard(false);
  };
  return h('button', { class: 'btn line small-btn', 'data-k': 'copy' + link, 'aria-label': `${t('copy')}: ${name}`, disabled, onclick: copy }, ui.copied === link ? t('copied') : t('copy'));
}

function screenView() {
  return [h('h2', {}, t('screenElsewhere')), h('div', { class: 'sub' }, t('screenHint')), h('div', { class: 'row' },
    copyButton(`${base()}scherm#${S.screenToken}`, t('bigScreen'), !ui.address),
    h('button', { class: 'btn line small-btn', 'data-k': 'relink', onclick: () => act(() => api('POST', '/api/admin/screen-link', {})) }, t('renewLink'))), h('div', { class: 'sub' }, t('renewNote'))];
}

// ---------- drawing ----------

let drawn = '';
function render() {
  board = null;
  document.title = 'Lanhalla · ' + t('admin');
  drawn = !S ? 'login' + status.passwordSet : ui.step ? 'wizard' : 'manage';
  mount(app, !S ? passwordView() : ui.step ? wizardView() : adminView());
}
// update is the gentle version of render, for a change that came in by itself.
function update() {
  const want = !S ? 'login' + status.passwordSet : ui.step ? 'wizard' : 'manage';
  if (want !== drawn || want === 'wizard') render();
  else if (board) drawBoard(false);
}

applyTheme();
await loadTexts();
setLang(store('lang') || (navigator.language || '').slice(0, 2));
try {
  await load();
  render();
} catch (e) {
  mount(app, h('p', { class: 'notice' }, errorText(e)));
}
live(() => { if (status) refresh(); });
