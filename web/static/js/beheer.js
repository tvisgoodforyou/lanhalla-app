import {
  api, applyBrand, applyTheme, ask, brandVars, colorButtons, colorPicker, COLORS, dateRange, dialog, errorText, getLang, h, icon, isColors, langLabel, LANGS, langSelect, live, loadTexts, logo,
  mount, playerName, resultLine, segmented, setLang, shortWhen, sideName, store, stylePicker, t, themePicker, versus, winnerSide,
} from './common.js';
import { aboutView } from './about.js';
import { rulesView } from './regels.js';
import { createAwards } from './awards.js';
import { backupsView, fromFile } from './backups.js';
import { discordForm, discordSetup } from './discord.js';
import { albumRules, createAlbum } from './album.js';
import { matchLabel } from './toernooi.js';
import { createTournaments } from './toernooi-beheer.js';
import { inGroups, onlyOn, partOn, partsView } from './parts.js';
import { reportsView } from './meldingen.js';
import { createBingoAdmin } from './bingo.js';
import { createQuizAdmin } from './quiz.js';
import { createFood } from './eten.js';
import { createMusic } from './muziek.js';
import { createCosts } from './kosten.js';
import { createEditions } from './edities.js';
import { gamesView } from './games.js';
import { lightsKey, lightsView } from './lichten.js';
import { createPlace } from './kaart.js';
import { createSignups, newSignups } from './inschrijven-beheer.js';
import { createRecapAdmin } from './recap.js';
import { castKey, castView } from './regie.js';
import { firstGuide, startGuide } from './rondleiding.js';
import { createGuesses } from './voorspellen.js';
import { createServers } from './servers.js';
import { createShame } from './shame.js';
import { ssoLinks, ssoLogin, ssoResult, ssoSetup, ssoText } from './sso.js';
import { statusFace, statusLine } from './status.js';
import { onTwitch, watchURL } from './streams.js';
import { createNextGame } from './volgende.js';
import { createTrials, trialsWaiting } from './tijdritten.js';
import { createWheel } from './wiel.js';

const app = document.getElementById('app');
let status = null;
let S = null; // everything the organiser may see
const adminCodes = new Map(); // the same for other admins
const codes = new Map(); // codes made in this window: player id -> { code, qr }
const wheel = createWheel('/api/admin/draws');
const nextgame = createNextGame('/api/admin/nextgame');
const costs = createCosts('/api/admin/costs');
const food = createFood('/api/admin/food', { canSplit: () => partOn(S.org, 'costs'), split: (round) => {
  ui.extra = 'costs';
  drawExtras();
  costs.fromFood(round);
} });
const guesses = createGuesses('/api/admin/guesses');
const music = createMusic('/api/admin/music');
const bingo = createBingoAdmin('/api/admin/bingo', () => S.org.lang);
const quiz = createQuizAdmin('/api/admin/quiz', () => S.org.lang);
const awards = createAwards('/api/admin/awards');
const shame = createShame('/api/admin/shame');
const recap = createRecapAdmin(() => S);
const ui = { group: 'lan', extra: 'wheel', home: '', left: 0, deleted: false, step: 0, view: 'matches', error: '', address: '', copied: '', obsHere: true, byCode: false, adminCode: '', outside: '', ownOpen: false, sso: '', ssoForm: { name: 'google', id: '', secret: '' }, discord: discordForm() }; // step 0 is the management page, or the main menu when there is no LAN party
let draft = null; // what is typed in the wizard

function chooseLang(l) {
  store('lang', l);
  setLang(l);
  render();
}

// ---------- server ----------

async function load() {
  // Only replace the old state when the new one is complete: the page may be
  // drawn again while we wait.
  const next = await api('GET', '/api/admin/status');
  const state = next.loggedIn ? await api('GET', '/api/admin/state') : null;
  if (state?.owner) state.backups = await api('GET', '/api/admin/backups');
  if (state) state.reports = (await api('GET', '/api/admin/reports')).reports;
  status = next;
  S = state;
  if (S) {
    applyBrand(S.org, true);
    if (!store('lang') && S.org.setupDone) setLang(S.org.lang);
    if (!status.here) ui.obsHere = false;
    if (!places().includes(ui.address)) ui.address = (status.here ? places()[0] : S.outsideURL) || '';
    // The very first time there is nothing to pick yet. After that: the main menu.
    if (!S.org.setupDone && !S.org.name && ui.step === 0 && !draft) openWizard(1);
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

// ssoRun starts something with a Google or Discord account.
function ssoRun(fn) {
  ui.sso = '';
  return act(fn);
}

function setError(text) {
  ui.error = text;
  document.querySelectorAll('.error').forEach((box) => { box.textContent = text; });
}
function showError(e) {
  if (e.status === 401 && e.code === 'login' && S) {
    S = null;
    status.loggedIn = false;
    render();
  }
  setError(errorText(e));
}
const errorBox = () => h('p', { class: 'error', role: 'alert' }, ui.error);

// ---------- password ----------

// codeView is the login of the other admins.
function codeView() {
  const input = h('input', {
    id: 'admin-code', class: 'big', value: ui.adminCode, required: true, maxlength: '40', autocomplete: 'off', autocapitalize: 'characters', spellcheck: 'false',
    oninput: (e) => { ui.adminCode = e.target.value; },
  });
  return h('main', { class: 'join' },
    h('div', { class: 'row spread top' }, logo({}), langSelect(getLang(), chooseLang)),
    h('div', {}, 'Lanhalla'),
    h('h1', {}, t('admin')),
    h('form', { class: 'stack', onsubmit: async (e) => {
      e.preventDefault();
      if (await act(() => api('POST', '/api/admin/code', { code: ui.adminCode }))) ui.adminCode = '';
    } },
    h('label', { for: 'admin-code' }, t('adminCode')), input,
    h('button', { class: 'btn primary big' }, t('login')),
    errorBox(),
    ssoLogin(status.sso, true, ssoRun)),
    status.here && h('button', { class: 'btn quiet', onclick: () => { ui.byCode = false; setError(''); render(); } }, t('withPassword')));
}

function passwordView() {
  if (!status.here || (ui.byCode && status.passwordSet)) return codeView();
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
    !first && ui.restored && h('p', { class: 'notice', role: 'status' }, t('backupDone')),
    h('form', { class: 'stack', onsubmit: submit },
      h('label', { for: 'pw' }, t('password')), one,
      first && [h('label', { for: 'pw2' }, t('passwordAgain')), two],
      h('button', { class: 'btn primary big' }, first ? t('next') : t('login')),
      errorBox()),
    !first && h('p', { class: 'small' }, t('forgot')),
    !first && h('button', { class: 'btn quiet', onclick: () => { ui.byCode = true; setError(''); render(); } }, t('withCode')));
}

// ---------- a light Raspberry Pi ----------

// machineView comes before anything else on a Pi that is too light for a part.
function machineView() {
  const answer = (off) => act(() => api('POST', '/api/admin/machine', { off }));
  return h('main', { class: 'join' },
    h('div', { class: 'row spread top' }, logo({}), langSelect(getLang(), chooseLang)),
    h('h1', { tabindex: '-1' }, t('machineTitle')),
    h('p', {}, t('machineIntro', { x: S.machine.model })),
    h('ul', { class: 'plain-list' }, S.machine.heavy.map((name) => h('li', {}, h('div', { class: 'grow' }, h('strong', {}, t(name)), h('div', { class: 'sub' }, t(name === 'cast' ? 'machineCast' : 'machineAlbum')))))),
    h('p', { class: 'sub' }, t('machineLater')),
    errorBox(),
    h('button', { class: 'btn primary big', 'data-k': 'machineoff', onclick: () => answer(true) }, t('machineOff')),
    h('button', { class: 'btn quiet', 'data-k': 'machinekeep', onclick: () => answer(false) }, t('machineKeep')));
}

// ---------- wizard ----------

const STEPS = ['stepStyle', 'stepDate', 'stepGames', 'stepInvite'];
const QUESTIONS = ['qStyle', 'qDate', 'qGames', 'qInvite'];

function openWizard(step) {
  const today = new Date();
  const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  draft = {
    org: { name: S.org.name, lang: S.org.name ? S.org.lang : getLang(), brand: S.org.brand, accent: S.org.accent, plate: S.org.plate },
    edition: S.edition
      ? { name: S.edition.name, from: S.edition.from, to: S.edition.to, place: S.edition.place, pin: S.edition.pin }
      : { name: 'LAN Party ' + today.getFullYear(), from: iso(today), to: iso(new Date(today.getFullYear(), today.getMonth(), today.getDate() + 2)), place: '', pin: null },
    theme: 'light',
  };
  ui.step = step;
}

async function saveStep() {
  if (ui.step === 1) return act(() => api('PUT', '/api/admin/org', draft.org));
  if (ui.step === 2) return act(() => api('PUT', '/api/admin/edition', draft.edition));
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
  draft = null;
  render();
  scrollTo(0, 0);
}

function wizardView() {
  const reached = S.org.setupDone ? 4 : !S.org.name ? 1 : !S.edition ? 2 : 4;
  return h('div', { class: 'wizard' },
    h('nav', { class: 'steps', 'aria-label': t('newLan') },
      !S.org.setupDone && h('button', { 'data-k': 'home', onclick: () => showHome('') }, icon('back'), t('home')),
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
        ui.step > 1 ? h('button', { class: 'btn', onclick: () => go(ui.step - 1) }, t('back')) : h('span'),
        h('div', { class: 'row' },
          S.org.setupDone && ui.step < 4 && h('button', { class: 'btn', onclick: closeWizard }, t('toAdmin')),
          ui.step < 4 ? h('button', { class: 'btn primary', 'data-k': 'next', onclick: () => go(ui.step + 1) }, t('next'))
            : h('button', { class: 'btn primary', onclick: closeWizard }, t('toAdmin'))))),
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
  const chosen = Object.entries(COLORS).find(([, c]) => isColors(o, c));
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
    S.org.logoVersion > 0 && h('button', { class: 'btn small-btn', onclick: () => act(() => api('DELETE', '/api/admin/logo')) }, t('logoRemove'))),
    S.org.logoVersion > 0 && h('div', { class: 'stack' }, h('strong', {}, t('plate')),
      segmented([['none', t('plateNone')], ['light', t('plateLight')], ['dark', t('plateDark')]], o.plate, (v) => { o.plate = v; render(); }, 'plate', t('plate')),
      h('div', { class: 'sub' }, t('plateHint'))),
    h('div', { class: 'row wide' }, color('brand', 'mainColor'), color('accent', 'secondColor')),
    h('div', { class: 'stack' }, h('strong', {}, t('combos')),
      colorButtons((id, c) => isColors(o, c), (id, c) => { [o.brand, o.accent] = c.light; render(); }),
      chosen && h('div', { class: 'sub', role: 'status' }, t('color_' + chosen[0]))),
    h('div', { class: 'sub' }, t('colorHint')),
    S.owner && !S.org.setupDone && h('div', { class: 'row spread' }, h('span', { class: 'sub' }, t('backupHave')), fromFile(backupTools)),
  ];
}

// The box for the place keeps its map while the page is drawn again.
let kept = null;
function placeBox(edition) {
  if (kept?.edition !== edition || kept.lang !== getLang()) kept = { edition, lang: getLang(), el: createPlace(edition, redrawPreview) };
  return kept.el;
}

function dateStep() {
  const e = draft.edition;
  return [
    field('editionName', bound(e, 'name', { maxlength: '40', required: true })),
    h('div', { class: 'row even' }, field('from', bound(e, 'from', { type: 'date' })), field('to', bound(e, 'to', { type: 'date' }))),
    placeBox(e),
  ];
}

const gamesTools = () => ({ S, act, ask, errorBox, clearError: () => setError('') });
const gamesStep = () => gamesView(gamesTools(), true);

function inviteStep() {
  return [h('p', {}, t('inviteHow')), addressPicker(), invites()];
}

// ---------- preview ----------

function preview() {
  const o = { ...S.org, ...draft.org };
  const e = draft.edition;
  const vars = brandVars(o, draft.theme === 'dark');
  return [
    h('strong', {}, t('preview')),
    segmented([['light', t('themeLight')], ['dark', t('themeDark')]], draft.theme, (v) => { draft.theme = v; redrawPreview(); }, 'pv', t('view')),
    h('div', { class: 'mini-phone', 'data-theme': draft.theme, style: vars },
      h('div', { class: 'mini-head' }, logo(o), h('div', {}, o.name), h('div', { class: 'mini-title' }, e.name), h('div', {}, dateRange(e.from, e.to), h('br'), e.place)),
      h('div', { class: 'mini-body' }, h('div', { class: 'mini-card' }, t('matchLive')), S.games.filter((g) => !g.hidden).slice(0, 4).map((g) => h('div', { class: 'mini-line' }, g.name)))),
    h('div', { class: 'stack' }, h('div', {}, t('bigScreen')), h('div', { class: 'mini-screen', style: vars },
      h('div', { class: 'row' }, logo(o), h('strong', {}, t('tabLadder'))),
      h('div', { class: 'mini-row first' }, h('span', {}, '1. Noor'), h('span', {}, '12')), h('div', { class: 'mini-row' }, h('span', {}, '2. Tank'), h('span', {}, '9')))),
  ];
}

// ---------- players and invites ----------

// places lists the addresses for players: on this network, and from home.
const places = () => [...S.addresses, S.outsideURL].filter(Boolean);
const placeURL = (a) => (a.startsWith('https://') ? a + '/' : `http://${a}:${S.port}/`);
const base = () => placeURL(ui.address);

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
  if (!places().length) return h('p', { class: 'notice' }, t('noNetwork'));
  if (places().length === 1) return h('p', { class: 'sub' }, `${t('address')}: `, h('strong', {}, base()));
  return field('address', h('select', {
    id: 'f-address', 'data-k': 'f-address', value: ui.address,
    onchange: async (e) => { ui.address = e.target.value; await act(drawCodes); render(); },
  }, places().map((a) => h('option', { value: a }, a === S.outsideURL ? t('alsoHome', { x: placeURL(a) }) : placeURL(a)))));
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
  const clear = async (p) => {
    if (await ask(t('clearProfileSure', { x: p.name }))) act(() => api('DELETE', `/api/admin/players/${p.id}/profile`));
  };
  const fresh = S.players.filter((p) => codes.has(p.id));
  return h('div', { class: 'stack gap' },
    h('form', { class: 'row end', onsubmit: add }, field('playerName', name), h('button', { class: 'btn primary' }, t('add'))),
    fresh.length > 0 && [
      h('p', { class: 'notice' }, t('codeOnce')),
      h('div', { class: 'cards', id: 'print' }, fresh.map((p) => {
        const c = codes.get(p.id);
        return h('div', { class: 'invite' }, h('strong', {}, p.name),
          c.qr && h('svg', { class: 'qr', viewBox: `-3 -3 ${c.qr.size + 6} ${c.qr.size + 6}`, role: 'img', 'aria-label': t('qrFor', { x: p.name }) }, h('path', { d: c.qr.path })),
          h('div', { class: 'code' }, c.code), places().length > 0 && h('div', { class: 'small' }, base()));
      })),
      h('button', { class: 'btn', onclick: () => print() }, t('print'))],
    S.players.length === 0 ? h('p', { class: 'sub' }, t('noPlayers')) : h('ul', { class: 'plain-list panel' }, S.players.map((p) => h('li', {},
      statusFace(p, S.statuses[p.id], '', '/api/admin/players'), h('span', { class: 'grow' }, playerName(p), S.statuses[p.id] && h('div', {}, statusLine(S.statuses[p.id]))),
      (p.photo || p.clan || S.statuses[p.id]) && h('button', { class: 'btn small-btn', 'data-k': 'clear' + p.id, 'aria-label': `${t('clearProfile')}: ${p.name}`, onclick: () => clear(p) }, t('clearProfile')),
      S.org.setupDone && S.editions.length > 1 && h('button', { class: 'btn small-btn', 'data-k': 'out' + p.id, 'aria-label': `${t('takesNoPart')}: ${p.name}`, onclick: () => editions.takePart(p, false) }, t('takesNoPart')),
      S.owner && h('button', { class: 'btn small-btn', 'data-k': 'renew' + p.id, 'aria-label': `${t('newCode')}: ${p.name}`, onclick: () => renew(p) }, t('newCode')),
      S.owner && trash('del' + p.id, `${t('remove')}: ${p.name}`, () => remove(p))))));
}

// After a backup is put back its own passwords count, so the organiser logs in
// again.
const backupTools = {
  act, ask,
  restored() {
    codes.clear();
    draft = null;
    ui.home = '';
    ui.step = 0;
    ui.view = 'matches';
    ui.restored = true;
    render();
  },
};

// openAbout shows who made Lanhalla.
function openAbout() {
  const d = dialog(t('about'), aboutView(S.version), h('div', { class: 'row' }, h('button', { class: 'btn', 'data-k': 'aboutclose', onclick: () => d.close() }, t('close'))));
}

function openRules() {
  const d = dialog(t('rules'), h('h2', {}, t('rules')), rulesView(), h('div', { class: 'row' }, h('button', { class: 'btn', 'data-k': 'rulesclose', onclick: () => d.close() }, t('close'))));
}

// quit stops the program itself, after a yes. The page stays behind to say so.
async function quit() {
  if (!(await ask(t('quitSure')))) return;
  setError('');
  try {
    await api('POST', '/api/admin/quit', {});
    ui.stopped = true;
    render();
  } catch (e) {
    showError(e);
  }
}

const stoppedView = () => h('main', { class: 'join' }, h('div', { class: 'row top' }, logo({})), h('h1', {}, t('quitDone')), h('p', {}, t('quitDoneHint')));

// deleteLan erases the whole LAN party, after its name has been typed.
function deleteLan() {
  setError('');
  const same = (x) => x.trim().replace(/\s+/g, ' ').toLowerCase();
  const { name } = S.edition;
  const input = h('input', { id: 'wipe-name', autocomplete: 'off', maxlength: '60', oninput: () => { yes.disabled = same(input.value) !== same(name); } });
  const yes = h('button', { class: 'btn danger', disabled: true }, t('deleteLanYes'));
  const d = h('dialog', { onclose: () => d.remove() }, h('form', { class: 'stack gap', onsubmit: async (e) => {
    e.preventDefault();
    if (yes.disabled) return;
    yes.disabled = true;
    if (await act(() => api('DELETE', '/api/admin/party', { name: input.value }))) {
      codes.clear();
      draft = null;
      ui.view = 'matches';
      ui.home = '';
      ui.deleted = true;
      d.close();
      render();
      scrollTo(0, 0);
    } else {
      yes.disabled = false;
    }
  } },
  h('h2', {}, t(S.editions.length > 1 ? 'deleteAll' : 'deleteLan')), S.editions.length > 1 && h('p', { class: 'notice' }, t('deleteAllCount', { n: S.editions.length })), h('p', {}, t('deleteLanWarn')),
  h('div', { class: 'stack' }, h('label', { for: 'wipe-name' }, t('deleteLanType')), h('strong', { class: 'wrap' }, name), input),
  errorBox(),
  h('div', { class: 'row' }, yes, h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
  document.body.append(d);
  d.showModal();
}

// startOver erases everything, after the name of the organisation has been typed.
// Lanhalla then starts again by itself, like the very first time.
function startOver() {
  setError('');
  const same = (x) => x.trim().replace(/\s+/g, ' ').toLowerCase();
  const { name } = S.org;
  let busy = false;
  const check = () => { yes.disabled = busy || same(input.value) !== same(name); };
  const input = h('input', { id: 'over-name', autocomplete: 'off', maxlength: '60', oninput: check });
  const yes = h('button', { class: 'btn danger', disabled: true, 'data-k': 'over-yes' }, t('startOverYes'));
  const cancel = h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel'));
  const backup = h('button', { class: 'btn', type: 'button', 'data-k': 'over-backup', onclick: async () => {
    busy = backup.disabled = true;
    check();
    if (await act(() => api('POST', '/api/admin/backups', {}))) {
      const last = S.backups.items[0];
      h('a', { href: '/api/admin/backups/' + last.name, download: last.name }).click();
    }
    busy = backup.disabled = false;
    check();
  } }, t('startOverBackup'));
  const d = h('dialog', { onclose: () => d.remove() }, h('form', { class: 'stack gap', onsubmit: async (e) => {
    e.preventDefault();
    if (yes.disabled) return;
    busy = yes.disabled = backup.disabled = true;
    setError('');
    try {
      const { backupsLeft } = await api('DELETE', '/api/admin/everything', { name: input.value });
      ui.stopped = 'over';
      ui.over = 'startOverBusy';
      d.close();
      render();
      await overAgain(backupsLeft);
    } catch (x) {
      showError(x);
      busy = backup.disabled = false;
      check();
    }
  } },
  h('h2', {}, t('startOver')), h('p', {}, t('startOverWarn')),
  S.edition && h('div', { class: 'stack' }, h('p', {}, t('startOverKeep')), h('div', { class: 'row' }, backup)),
  h('div', { class: 'stack' }, h('label', { for: 'over-name' }, t('startOverType')), h('strong', { class: 'wrap' }, name), input),
  errorBox(),
  h('div', { class: 'row' }, yes, cancel)));
  document.body.append(d);
  d.showModal();
}

// overAgain waits until the new, empty Lanhalla answers.
async function overAgain(backupsLeft) {
  for (let i = 0; ; i++) {
    await new Promise((r) => { setTimeout(r, 500); });
    const now = await api('GET', '/api/admin/status').catch(() => null);
    if (now?.passwordSet === false) break;
    if (i === 60 && ui.over !== 'startOverSlow') { ui.over = 'startOverSlow'; render(); }
  }
  if (!backupsLeft) return location.reload();
  ui.over = 'startOverDone';
  ui.overLeft = true;
  render();
}

const overView = () => h('main', { class: 'join' }, h('div', { class: 'row top' }, logo({})), h('h1', {}, t('startOver')), h('p', { role: 'status' }, t(ui.over)),
  ui.overLeft && h('p', { class: 'notice', role: 'alert' }, t('err_backup_left')),
  ui.overLeft && h('div', { class: 'row' }, h('button', { class: 'btn primary', onclick: () => location.reload() }, t('startOverGo'))));

// ---------- main menu, as long as there is no LAN party ----------

function showHome(page) {
  if (ui.step) ui.left = ui.step; // what was typed in the wizard stays
  ui.step = 0;
  ui.home = page;
  ui.deleted = false;
  setError('');
  render();
  scrollTo(0, 0);
  app.querySelector('h1')?.focus();
}

function startWizard() {
  ui.deleted = false;
  if (draft) ui.step = ui.left || 1;
  else openWizard(1);
  setError('');
  render();
  scrollTo(0, 0);
}

function homeView() {
  const top = h('div', { class: 'row spread' }, ui.home ? h('button', { class: 'btn quiet', 'data-k': 'homeback', onclick: () => showHome('') }, icon('back'), t('home')) : logo(S.org), langSelect(getLang(), chooseLang));
  if (ui.home) {
    board = settingsBoard();
    drawSettings(true);
    return h('main', { class: 'home' }, top, h('h1', { tabindex: '-1' }, t('settings')), errorBox(), board.settings);
  }
  const file = S.owner && fromFile(backupTools);
  const items = [
    ['new', 'plus', draft || S.edition ? 'homeGoOn' : 'newLan', 'homeNewHint', startWizard],
    S.owner && ['backup', 'restore', 'homeBackup', 'homeBackupHint', () => file.querySelector('button').click()],
    ['settings', 'settings', 'settings', S.owner ? 'homeSettingsHint' : 'homePrefsHint', () => showHome('settings')],
    ['about', 'about', 'about', 'aboutHint', openAbout],
    S.owner && ['quit', 'power', 'quit', 'quitHint', quit],
    ['logout', 'logout', 'logout', '', () => act(() => api('POST', '/api/admin/logout', {}))],
  ].filter(Boolean);
  return h('main', { class: 'home' }, top,
    h('div', {}, h('h1', { class: 'wrap', tabindex: '-1' }, S.org.name || 'Lanhalla'), h('p', { class: 'sub', role: 'status' }, t(ui.deleted ? 'homeDeleted' : 'homeNone'))),
    errorBox(),
    h('ul', { class: 'more-list panel' }, items.map(([id, sign, title, hint, onclick]) => h('li', {}, h('button', { 'data-k': 'home' + id, onclick }, icon(sign),
      h('span', { class: 'grow' }, h('strong', {}, t(title)), hint && h('span', { class: 'sub' }, t(hint))), icon('next'))))),
    file && h('div', { hidden: true }, file));
}

// ---------- management page ----------

const album = createAlbum({ admin: true });
let board = null; // the parts of the management page that are redrawn separately

const VIEWS = [['matches', 'matches'], ['tournaments', 'tournaments'], ['players', 'players'], ['album', 'album'], ['extras', 'extras'], ['show', 'navShow'], ['settings', 'settings']];

// The tools on the page Extra's: [name of the part, title, what to show].
const EXTRAS = [['wheel', 'tabWheel', () => wheel.el], ['nextgame', 'nextgame', () => nextgame.el], ['food', 'tabFood', () => food.el], ['costs', 'costs', () => costs.el], ['music', 'music', () => music.el], ['servers', 'servers', () => servers.el], ['trials', 'trials', () => trials.el], ['bingo', 'bingo', () => bingo.el], ['guesses', 'guesses', () => guesses.el], ['quiz', 'quiz', () => quiz.el], ['awards', 'tabAwards', () => awards.el], ['shame', 'shame', () => shame.el], ['recap', 'recap', () => recap.el]];
const extras = () => onlyOn(S.org, EXTRAS);
const views = () => onlyOn(S.org, VIEWS).filter(([id]) => id !== 'extras' || extras().length > 0);

function refreshExtras() {
  extras().forEach(([id]) => ({ wheel, nextgame, food, costs, music, servers, trials, bingo, guesses, quiz, awards, shame, recap })[id].refresh());
}

function drawExtras() {
  const list = extras();
  if (!list.length) return;
  const now = list.find(([id]) => id === ui.extra) || list[0];
  const groups = inGroups(list);
  const group = groups.find(([, lines]) => lines.includes(now));
  const label = (title, lines) => t(title) + (lines.some(([id]) => id === 'trials') && trialsWaiting(S) ? ` (${trialsWaiting(S)})` : '');
  const pick = (id) => { ui.extra = id; drawExtras(); };
  const chooser = list.length > 1 && h('div', { class: 'stack' },
    groups.length > 1 && segmented(groups.map(([title, lines]) => [lines[0][0], label(title, lines)]), group[1][0][0], pick, 'extragroup', t('extras')),
    group[1].length > 1 && segmented(group[1].map((x) => [x[0], label(x[1], [x])]), now[0], pick, 'extra', t(group[0])));
  mount(board.extras, chooser, now[2]());
}

const servers = createServers({ get: () => S, act, ask, errorBox, clearError: () => setError('') });

const trials = createTrials({ get: () => S, act, ask });

const editions = createEditions({ get: () => S, isOn: (part) => partOn(S.org, part), act, errorBox, clearError: () => setError(''), matchList: (list) => h('div', { class: 'panel list' }, list.map((m) => h('article', {},
  h('div', { class: 'time' }, shortWhen(m.startsAt)), h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, m.status === 'done' ? resultLine(m) : versus(m)), h('div', { class: 'sub' }, matchInfo(m)))))) });

const signups = createSignups({ get: () => S, act, setError, makeCode, copyButton, root: () => (S.outsideURL ? `${S.outsideURL}/` : ui.address && base()) });

const box = (cls = 'stack') => h('section', { class: cls });
const settingsBoard = () => ({ settings: box('stack gap'), games: box('panel stack'), editions: box('panel stack'), parts: box('panel stack'), prefs: box('panel stack'), admins: box('panel stack'), outside: box('panel stack'), sso: box('panel stack'), discord: box('panel stack'), lights: box('panel stack'), backups: box('panel stack') });
const line = (title, hint, key, label, onclick, cls = '') => h('section', { class: 'panel row spread' },
  h('div', { class: 'grow' }, h('h2', {}, t(title)), h('div', { class: 'sub' }, t(hint))), h('button', { class: 'btn ' + cls, 'data-k': key, onclick }, t(label)));

// The settings in groups: [name, title, panels]. A group without panels is not shown.
const settingsGroups = () => {
  const party = S.org.setupDone;
  return [
    ['lan', 'groupLan', [
      party && line('editLan', 'editLanHint', 'edit', 'change', () => { openWizard(1); setError(''); render(); }, 'primary'),
      party && board.editions, party && board.games, board.parts,
      party && S.owner && line(S.editions.length > 1 ? 'deleteAll' : 'deleteLan', S.editions.length > 1 ? 'deleteAllHint' : 'deleteLanHint', 'wipe', 'remove', deleteLan, 'danger')]],
    ['access', 'groupAccess', [S.owner && board.admins, S.owner && board.outside, (S.owner || Object.keys(S.sso || {}).length > 0) && board.sso]],
    ['links', 'groupLinks', [S.owner && board.discord, (S.owner || S.lights.on || S.lights.busy) && board.lights]],
    ['general', 'groupGeneral', [board.prefs, S.owner && board.backups,
      party && line('guide', 'guideHint', 'guide', 'guideStart', guide),
      party && S.owner && line('quit', 'quitHint', 'quit', 'quitYes', quit),
      party && line('rules', 'rulesHint', 'rules', 'aboutOpen', openRules),
      party && line('about', 'aboutHint', 'about', 'aboutOpen', openAbout),
      S.owner && S.org.name && line('startOver', 'startOverHint', 'over', 'startOverYes', startOver, 'danger')]],
  ].map(([id, title, panels]) => [id, title, panels.filter(Boolean)]).filter(([, , panels]) => panels.length > 0);
};

function drawGroups() {
  const list = settingsGroups();
  const now = list.find(([id]) => id === ui.group) || list[0];
  mount(board.settings, segmented(list.map(([id, title]) => [id, t(title)]), now[0], (id) => { ui.group = id; drawGroups(); }, 'group', t('settings')), now[2]);
}

function adminView() {
  board = {
    side: h('nav', { class: 'side', 'aria-label': t('menu') }), matches: box('stack gap'), form: h('dialog', { class: 'sheet' }), ladder: box('panel'), ann: box('panel stack'),
    players: box('stack gap'), streams: box(), cast: box('panel stack'), streamForm: box('panel stack'), obs: box('panel stack'), screen: box('panel stack'), ...settingsBoard(), extras: box('stack gap'), reports: box('stack chat-reports'), albumRules: box('panel stack'),
    tour: createTournaments({ get: () => S, serverLine: (x) => partOn(S.org, 'servers') && servers.forTournament(x), act, ask, errorBox, clearError: () => setError(''), firstTime }),
  };
  const page = (id, title, action, ...content) => h('div', { class: 'view', 'data-view': id, hidden: ui.view !== id },
    h('header', { class: 'head' }, h('h1', {}, t(title)), action), content);
  const add = h('button', { class: 'btn primary', 'data-k': 'new', onclick: () => { setError(''); board.form.showModal(); } }, icon('plus'), t('newMatch'));
  const root = h('div', { class: 'manage' }, board.side, h('main', { class: 'main' }, errorBox(),
    page('matches', 'matches', add, board.reports, h('div', { class: 'cols' }, board.matches, h('div', { class: 'stack gap' }, board.ann, board.ladder))),
    page('tournaments', 'tournaments', h('button', { class: 'btn primary', 'data-k': 'newtour', onclick: () => board.tour.open() }, icon('plus'), t('tourNew')), board.tour.list),
    page('players', 'players', null, h('div', { class: 'stack gap' }, signups.el, board.players)),
    page('album', 'album', null, h('div', { class: 'cols' }, album.el, board.albumRules)),
    page('extras', 'extras', null, h('div', { class: 'narrow' }, board.extras)),
    page('show', 'navShow', null, h('div', { class: 'cols half' }, h('div', { class: 'stack gap' }, board.cast, board.streams, board.streamForm), h('div', { class: 'stack gap' }, board.obs, board.screen))),
    page('settings', 'settings', null, h('div', { class: 'narrow' }, board.settings))), board.form, board.tour.form);
  drawBoard(true);
  return root;
}

// The tour starts with what an organiser needs first. A page or a button that
// is not there has no step.
function guide() {
  const nav = (id, text) => views().filter((v) => v[0] === id).map(([, title]) => ({ title, text, show: () => showView(id), at: `[data-k="nav${id}"]` }));
  startGuide([
    { title: 'guideHello', text: 'guideHelloAdmin', show: () => showView('matches') },
    ...nav('players', 'guidePlayers'),
    { title: 'newMatch', text: 'guideMatch', show: () => showView('matches'), at: '[data-k="new"]' },
    ...nav('matches', 'guideResults'),
    { title: 'announcement', text: 'guideAnn', show: () => showView('matches'), at: '[data-k="ann"]' },
    ...nav('tournaments', 'guideTournaments'), ...nav('album', 'guideAlbumAdmin'), ...nav('extras', 'guideDraws'), ...nav('show', 'guideShow'),
    { title: 'bigScreen', text: 'guideScreen', at: '[data-k="screen"]' },
    ...nav('settings', S.owner ? 'guideSettingsOwner' : 'guideSettings'),
  ], () => showView('matches'));
}

function showView(id) {
  ui.view = id;
  setError('');
  document.querySelectorAll('.view').forEach((v) => { v.hidden = v.dataset.view !== id; });
  drawBoard(false);
  scrollTo(0, 0);
}

// drawBoard refreshes the lists. The forms are only rebuilt when their choices
// change, so a refresh never wipes out what someone is typing.
let formKey = '';
let gamesKey = '';
let playersKey = '';
let adminsKey = '';
let backupsKey = '';
let ssoKey = '';
let discordKey = '';
let shownCast = '';
let shownLights = ''; // what the panel of the light show was drawn for
function drawBoard(all) {
  drawSettings(all);
  if (!board.side) return; // the settings in the main menu
  if (!views().some(([id]) => id === ui.view)) return showView('settings'); // it was just turned off
  mount(board.side, h('div', { class: 'who' }, logo(S.org), h('div', { class: 'grow' }, h('div', { class: 'over' }, S.org.name), h('strong', { class: 'wrap' }, S.edition.name))),
    h('div', { class: 'nav' }, views().map(([id, key]) => h('button', { 'data-k': 'nav' + id, 'aria-current': ui.view === id ? 'page' : undefined, onclick: () => showView(id) }, icon(id), h('span', {}, t(key)), id === 'matches' && S.reports.length > 0 && h('span', { class: 'badge', 'aria-label': `${t('chatReports')}: ${S.reports.length}` }, String(S.reports.length)), id === 'album' && S.album.reports > 0 && h('span', { class: 'badge', 'aria-label': `${t('albumReports')}: ${S.album.reports}` }, String(S.album.reports)), id === 'extras' && trialsWaiting(S) > 0 && h('span', { class: 'badge', 'aria-label': t('trialToCheck', { n: trialsWaiting(S) }) }, String(trialsWaiting(S))), id === 'players' && newSignups(S) > 0 && h('span', { class: 'badge', 'aria-label': t('suAsking', { n: newSignups(S) }) }, String(newSignups(S)))))),
    h('div', { class: 'nav foot' },
      h('a', { 'data-k': 'screen', href: '/scherm#' + S.screenToken, target: '_blank', rel: 'noopener', title: t('bigScreen'), 'aria-label': t('bigScreen') }, icon('screen'), h('span', {}, t('bigScreen'))),
      S.owner && h('button', { 'data-k': 'stop', title: t('quit'), 'aria-label': t('quit'), onclick: quit }, icon('power'), h('span', {}, t('quit'))),
      h('button', { 'data-k': 'logout', title: t('logout'), 'aria-label': t('logout'), onclick: () => act(() => api('POST', '/api/admin/logout', {})) }, icon('logout'), h('span', {}, t('logout')))));
  mount(board.reports, reportsView(S.reports, act, ask));
  board.reports.hidden = !S.reports.length;
  if (all) [wheel, nextgame, food, costs, music, bingo, guesses, quiz, awards, shame, recap].forEach((x) => x.draw());
  if (all) refreshExtras();
  servers.draw();
  trials.draw();
  drawExtras();
  mount(board.matches, matchesView());
  board.tour.draw();
  mount(board.ladder, ladderView());
  mount(board.albumRules, albumRules(S.album, act));
  if (ui.view === 'album') album.refresh();
  drawCast(all);
  mount(board.streams, streamsView());
  mount(board.obs, obsView());
  mount(board.screen, screenView());
  const gk = JSON.stringify([S.games, S.matches.map((m) => m.gameId), S.tournaments.map((x) => x.gameId), S.gameTrials, getLang()]);
  if (all || gk !== gamesKey) mount(board.games, h('h2', {}, t('games')), gamesView(gamesTools(), false));
  gamesKey = gk;
  mount(board.editions, editions.panel());
  const fk = JSON.stringify([S.games, S.players, getLang()]);
  if (all || fk !== formKey) mount(board.form, matchForm());
  formKey = fk;
  const pk = JSON.stringify([S.players, S.absent, S.editions.length, places(), ui.address, [...codes], getLang()]);
  if (all || pk !== playersKey) mount(board.players, addressPicker(), invites(), editions.absentView());
  playersKey = pk;
  signups.draw(all);
  if (all) {
    mount(board.ann, announcementView());
    mount(board.streamForm, streamForm());
  }
  const now = document.getElementById('ann-now');
  if (now) now.textContent = S.edition.announcement ? t('shownNow', { x: S.edition.announcement }) : t('annHint');
  const discord = document.getElementById('ann-discord');
  if (discord) discord.hidden = !S.discordAnnouncements;
}

function drawSettings(all) {
  drawGroups();
  mount(board.parts, partsView(S.org, act, S.machine));
  const bk = JSON.stringify([S.backups, getLang()]);
  if (S.owner && (all || bk !== backupsKey)) {
    const open = board.backups.querySelector('details')?.open;
    mount(board.backups, backupsView(S.backups, backupTools));
    board.backups.querySelector('details').open = Boolean(open);
  }
  backupsKey = bk;
  const ak = JSON.stringify([S.owner, S.admins, S.outside, S.quick, S.outsideURL, ui.copied, [...adminCodes], getLang()]);
  if (S.owner && (all || ak !== adminsKey)) {
    mount(board.admins, adminsView());
    mount(board.outside, outsideView());
  }
  adminsKey = ak;
  const sk = JSON.stringify([S.ssoKeys, S.sso, S.outside, S.outsideTemporary, ui.ssoForm.name, ui.sso, ui.copied, getLang()]);
  if (all || sk !== ssoKey) mount(board.sso, S.owner ? ssoOwnerView() : [ui.sso && h('p', { class: 'notice', role: 'status' }, ssoText(ui.sso)), ssoLinks(S.sso || {}, true, ssoRun)]);
  ssoKey = sk;
  const dk = JSON.stringify([S.discord, ui.discord.replace, getLang()]);
  if (S.owner && (all || dk !== discordKey)) mount(board.discord, discordSetup({ now: S.discord, form: ui.discord, act, redraw: () => drawBoard(false), runTest }));
  discordKey = dk;
  drawLights(all);
  if (all) {
    mount(board.prefs, h('h2', {}, t('view')), field('lang', langSelect(getLang(), chooseLang, { id: 'p-lang' })),
      h('div', { class: 'stack' }, h('strong', {}, t('style')), stylePicker(render), h('div', { class: 'sub' }, t('styleHint'))),
      h('div', { class: 'stack' }, h('strong', {}, t('brightness')), themePicker(render)),
      colorPicker(S.org, render), h('div', { class: 'sub' }, t('colorsHint')));
  }
}

function drawCast(all) {
  const key = castKey(S) + getLang();
  if (all || key !== shownCast) mount(board.cast, castView({ S, act, here: status.here, redraw: () => S && board?.cast && drawCast(false) }));
  shownCast = key;
}

function drawLights(all) {
  const key = lightsKey(S) + getLang();
  if (all || key !== shownLights) mount(board.lights, lightsView({ S, act, redraw: () => S && board?.lights && drawLights(false) }));
  shownLights = key;
}

const trash = (key, label, onclick) => h('button', { class: 'btn quiet square', 'data-k': key, 'aria-label': label, title: label, onclick }, icon('trash'));

function matchesView() {
  if (!S.matches.length) return h('p', { class: 'panel sub' }, t('noMatches'));
  const group = (key, list, draw, wrap) => list.length > 0 && h('div', { class: 'stack' }, h('h2', {}, t(key)), wrap ? h('div', { class: 'panel list' }, list.map(draw)) : list.map(draw));
  const by = (...st) => S.matches.filter((m) => st.includes(m.status));
  return [
    group('stLive', by('reported', 'live'), liveMatch, false),
    group('stPlanned', by('planned'), plannedMatch, true),
    group('stDone', by('done').sort((a, b) => (a.finishedAt < b.finishedAt ? 1 : -1)), doneMatch, true),
  ];
}

const matchURL = (m) => `/api/admin/matches/${m.id}`;
// A match in a tournament belongs to its schedule and cannot be removed alone.
const removeMatch = (m) => !m.tournamentId && trash('mdel' + m.id, `${t('remove')}: ${versus(m)}`, async () => { if (await ask(t('removeMatchSure'))) act(() => api('DELETE', matchURL(m))); });
const matchInfo = (m) => [m.game, t('bestOf', { n: m.bestOf }), matchLabel(m)].filter(Boolean).join(', ');

function plannedMatch(m) {
  return h('article', {}, h('div', { class: 'time' }, shortWhen(m.startsAt)), h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, versus(m)), h('div', { class: 'sub' }, matchInfo(m))),
    h('button', { class: 'btn small-btn', 'data-k': 'mstart' + m.id, onclick: () => act(() => api('POST', matchURL(m) + '/start', {})) }, t('start')), removeMatch(m));
}

function doneMatch(m) {
  return h('article', {}, h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, resultLine(m)), h('div', { class: 'sub' }, matchInfo(m))),
    m.onStream && obsPick(m),
    !m.walkover && h('button', { class: 'btn small-btn', 'data-k': 'mre' + m.id, onclick: () => act(() => api('POST', matchURL(m) + '/reopen', {})) }, t('reopen')), removeMatch(m));
}

function liveMatch(m) {
  const need = Math.floor(m.bestOf / 2) + 1;
  const score = (a, b) => act(() => api('PUT', matchURL(m) + '/score', { a, b }));
  const side = (names, key, value, set) => {
    const name = sideName(names);
    return h('div', { class: 'score-side ' + key }, h('strong', { class: 'wrap' }, name), h('div', { class: 'stepper' },
      h('button', { class: 'btn square', 'data-k': `m${m.id}${key}-`, 'aria-label': t('minus', { x: name }), disabled: value === 0, onclick: () => set(value - 1) }, '−'),
      h('span', { class: 'count' }, String(value)),
      h('button', { class: 'btn square', 'data-k': `m${m.id}${key}+`, 'aria-label': t('plus', { x: name }), disabled: value === need, onclick: () => set(value + 1) }, '+')));
  };
  return h('article', { class: 'panel live-match' },
    h('div', { class: 'row spread' }, h('span', { class: 'sub' }, matchInfo(m)), h('span', { class: 'tag ' + m.status }, t(m.status === 'live' ? 'stLive' : 'stReported'))),
    h('div', { class: 'scoreboard' }, side(m.a, 'a', m.scoreA, (v) => score(v, m.scoreB)), side(m.b, 'b', m.scoreB, (v) => score(m.scoreA, v))),
    m.status === 'reported' ? h('strong', {}, t('reported', { x: sideName(winnerSide(m)) })) : h('div', { class: 'sub' }, t('bestScoreHint', { n: need })),
    h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'mok' + m.id, onclick: () => act(() => api('POST', matchURL(m) + '/confirm', {})) }, t('confirmResult')),
      obsPick(m), h('span', { class: 'grow' }), removeMatch(m)));
}

// obsPick chooses which match the stream shows when several are being played.
function obsPick(m) {
  return h('button', {
    class: 'btn small-btn ' + (m.onStream ? 'on' : ''), 'data-k': 'mobs' + m.id, 'aria-pressed': String(m.onStream),
    onclick: () => act(() => api('PUT', `/api/admin/matches/${m.id}/on-stream`, { on: !m.onStream })),
  }, t(m.onStream ? 'inObs' : 'showInObs'));
}

// firstTime is a sensible time for something new: now, or else the first evening.
function firstTime() {
  const d = new Date();
  const soon = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  const isoToday = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  const day = isoToday >= S.edition.from && isoToday <= S.edition.to ? isoToday : S.edition.from;
  return `${day}T${day === isoToday ? soon : '20:00'}`;
}

function matchForm() {
  const games = S.games.filter((g) => !g.hidden);
  if (!games.length || S.players.length < 2) return h('form', { method: 'dialog', class: 'stack gap' }, h('h2', {}, t('newMatch')), h('p', {}, games.length ? t('qInvite') : t('qGames')), h('button', { class: 'btn' }, t('close')));
  const game = h('select', { id: 'm-game', onchange: () => drawSides() }, games.map((g) => h('option', { value: String(g.id) }, `${g.name} (${t(g.mode)})`)));
  const best = h('select', { id: 'm-best', value: '3' }, [1, 3, 5, 7].map((n) => h('option', { value: String(n) }, t('bestOf', { n }))));
  const when = h('input', { id: 'm-when', type: 'datetime-local', required: true, value: firstTime() });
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
    if (ok) { drawSides(); board.form.close(); }
  } },
  h('h2', {}, t('newMatch')),
  h('div', { class: 'row even' }, field('game', game), field('bestOfLabel', best), field('when', when)),
  sides, errorBox(),
  h('div', { class: 'row' }, h('button', { class: 'btn primary' }, t('add')), h('button', { class: 'btn', type: 'button', onclick: () => board.form.close() }, t('cancel'))));
}

function ladderView() {
  const rows = S.ladders[0];
  return [h('h2', {}, t('tabLadder')), rows.length ? h('div', { class: 'scroll' }, h('table', {},
    h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, t('place')), h('th', { scope: 'col' }, t('player')), ['played', 'won', 'points'].map((k) => h('th', { scope: 'col', class: 'num' }, t(k))))),
    h('tbody', {}, rows.map((r) => h('tr', {}, h('td', {}, String(r.pos)), h('th', { scope: 'row' }, playerName(r)), h('td', { class: 'num' }, String(r.played)), h('td', { class: 'num' }, String(r.won)), h('td', { class: 'num' }, h('strong', {}, String(r.points)))))))) : h('p', { class: 'sub' }, t('noPlayers'))];
}

// ---------- other admins, and joining from home ----------

const fold = (e) => e.replace(/^https:\/\//i, '').replace(/\/$/, '');

function adminsView() {
  const name = h('input', { id: 'f-admin', 'data-k': 'f-admin', maxlength: '24', required: true, autocomplete: 'off' });
  const keep = async (r) => {
    const link = S.outsideURL && `${S.outsideURL}/beheer#code=${r.code}`;
    adminCodes.set(r.id, { code: r.code, link, qr: link ? await api('POST', '/api/admin/qr', { text: link }) : null });
  };
  const add = async (e) => {
    e.preventDefault();
    await act(async () => keep(await api('POST', '/api/admin/admins', { name: name.value })));
  };
  const renew = async (p) => {
    if (await ask(t('newCodeSure', { x: p.name }))) act(async () => keep(await api('POST', `/api/admin/admins/${p.id}/code`, {})));
  };
  const remove = async (p) => {
    if (!(await ask(t('removeAdminSure', { x: p.name })))) return;
    adminCodes.delete(p.id);
    act(() => api('DELETE', `/api/admin/admins/${p.id}`));
  };
  return [h('h2', {}, t('admins')), h('div', { class: 'sub' }, t('adminsHint')),
    !S.outsideURL && h('p', { class: 'notice' }, t('adminsHere')),
    S.admins.length > 0 && h('ul', { class: 'plain-list' }, S.admins.map((p) => {
      const c = adminCodes.get(p.id);
      return h('li', {}, h('span', { class: 'grow' }, p.name),
        h('button', { class: 'btn small-btn', 'data-k': 'arenew' + p.id, 'aria-label': `${t('newCode')}: ${p.name}`, onclick: () => renew(p) }, t('newCode')),
        trash('adel' + p.id, `${t('remove')}: ${p.name}`, () => remove(p)),
        c && h('div', { class: 'admin-code' }, h('p', { class: 'notice' }, t('adminCodeOnce', { x: p.name })),
          h('div', { class: 'invite' }, h('strong', {}, p.name),
            c.qr && c.link === `${S.outsideURL}/beheer#code=${c.code}` && h('svg', { class: 'qr', viewBox: `-3 -3 ${c.qr.size + 6} ${c.qr.size + 6}`, role: 'img', 'aria-label': t('qrFor', { x: p.name }) }, h('path', { d: c.qr.path })),
            h('div', { class: 'code' }, c.code), h('div', { class: 'small' }, S.outsideURL ? `${S.outsideURL}/beheer` : `http://localhost:${S.port}/beheer`))));
    })),
    h('form', { class: 'row end', onsubmit: add }, field('adminName', name), h('button', { class: 'btn' }, t('add')))];
}

// runTest lets the server try a connection and shows how it went.
async function runTest(button, result, url, ok) {
  setError('');
  button.disabled = true;
  result.textContent = t('outsideTesting');
  try {
    await api('POST', url, {});
    result.textContent = t(ok);
  } catch (err) {
    result.textContent = errorText(err);
  }
  button.disabled = false;
}

const ssoOwnerView = () => ssoSetup({ keys: S.ssoKeys, base: S.outsideTemporary ? '' : S.outsideURL, form: ui.ssoForm, act, redraw: () => drawBoard(false), copyButton, runTest });

// outsideView offers two ways, one at a time: a temporary address with one
// button, and the own domain.
function outsideView() {
  const own = S.outside.on;
  const { state, problem } = S.quick;
  const on = own || state === 'on';
  return [h('div', { class: 'row spread' }, h('h2', {}, t('outside')), h('span', { class: 'tag ' + (on ? 'live' : '') }, t(on ? 'outsideOn' : state === 'off' ? 'outsideOff' : 'quickStarting'))),
    h('div', { class: 'sub' }, t('outsideHint')),
    h('div', { class: 'sub' }, t('outsideReads')),
    !own && quickView(state, problem),
    own ? ownView() : state === 'off' && h('details', { open: ui.ownOpen, ontoggle: (e) => { ui.ownOpen = e.target.open; } },
      h('summary', { 'data-k': 'own-more' }, t('outsideOwn')), h('div', { class: 'stack' }, ownView()))];
}

function quickView(state, problem) {
  const set = (on) => act(() => api('PUT', '/api/admin/outside/quick', { on }));
  const result = h('div', { class: 'sub', role: 'status' });
  if (state === 'off') {
    return h('div', { class: 'stack' }, h('strong', {}, t('quick')), h('div', { class: 'sub' }, t('quickHint')),
      h('div', { class: 'sub' }, t('quickTerms'), ' ', h('a', { href: 'https://www.cloudflare.com/website-terms/', target: '_blank', rel: 'noopener' }, 'cloudflare.com/website-terms')),
      problem && h('p', { class: 'notice', role: 'alert' }, t('err_' + problem)),
      h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'quick', onclick: () => set(true) }, t('quickStart'))));
  }
  const stop = h('button', { class: 'btn', 'data-k': 'quick', onclick: () => set(false) }, t('turnOff'));
  if (state !== 'on') return h('div', { class: 'stack' }, h('p', { role: 'status' }, t(state === 'waiting' ? 'quickWaiting' : 'quickBusy')), h('div', { class: 'row' }, stop));
  return h('div', { class: 'stack' }, h('code', { class: 'wrap' }, S.outsideURL), h('div', {}, copyButton(S.outsideURL, t('outsideHost'))),
    h('div', { class: 'sub' }, t('quickNext')), h('p', { class: 'notice' }, t('quickEnds')),
    h('div', { class: 'row' }, stop, h('button', { class: 'btn', type: 'button', 'data-k': 'qtest', onclick: (e) => runTest(e.target, result, '/api/admin/outside/test', 'outsideOk') }, t('outsideTest'))), result);
}

function ownView() {
  const { on, host } = S.outside;
  const input = h('input', {
    id: 'f-host', 'data-k': 'f-host', maxlength: '260', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', placeholder: 'lan.example.com', disabled: on,
    value: on ? host : ui.outside || host, oninput: (e) => { ui.outside = e.target.value; },
  });
  const result = h('div', { class: 'sub', role: 'status' });
  const save = (next) => act(() => api('PUT', '/api/admin/outside', { on: next, host: fold(input.value.trim()) }));
  return [!on && h('div', { class: 'sub' }, t('outsideNeeds')),
    !on && h('ol', { class: 'how' }, h('li', {}, h('a', { href: 'https://dash.cloudflare.com', target: '_blank', rel: 'noopener' }, 'dash.cloudflare.com'), h('div', {}, t('outsideDomain'))),
      h('li', {}, t('outsideTunnel')), h('li', {}, t('outsideStep', { x: `http://127.0.0.1:${S.outsidePort}` })), h('li', {}, t('outsideLast'))),
    h('div', { class: 'sub' }, t('outsideMore')),
    h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); save(!on); } }, field('outsideHost', input),
      h('div', { class: 'row' }, h('button', { class: 'btn' + (on ? '' : ' primary'), 'data-k': 'outside' }, t(on ? 'turnOff' : 'turnOn')),
        on && h('button', { class: 'btn', type: 'button', 'data-k': 'otest', onclick: (e) => runTest(e.target, result, '/api/admin/outside/test', 'outsideOk') }, t('outsideTest'))), result)];
}

function announcementView() {
  const input = h('input', { id: 'ann', 'data-k': 'ann', maxlength: '120', autocomplete: 'off' });
  const send = async (text) => { if (await act(() => api('PUT', '/api/admin/announcement', { text }))) input.value = ''; };
  return [h('h2', {}, h('label', { for: 'ann' }, t('announcement'))),
    h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); if (input.value.trim()) send(input.value); } }, input,
      h('div', { class: 'row' }, h('button', { class: 'btn primary' }, t('sendAll')), h('button', { class: 'btn', type: 'button', onclick: () => send('') }, t('clear')))),
    h('p', { class: 'notice', id: 'ann-discord', hidden: true }, t('discordAnnNow')),
    h('div', { class: 'sub wrap', id: 'ann-now', role: 'status' }, '')];
}

const visibilities = () => [['link', t('visLink')], ['public', t('visPublic')]];

function streamsView() {
  const url = (s) => `/api/admin/streams/${s.id}`;
  return [S.streams.length > 0 && h('p', { class: 'sub' }, t('streamScreenHint')), S.streams.map((s) => h('div', { class: 'panel stack' },
    h('div', { class: 'row spread' }, h('strong', { class: 'wrap grow' }, s.title), trash('sdel' + s.id, `${t('remove')}: ${s.title}`, async () => {
      if (await ask(t('removeStreamSure', { x: s.title }))) act(() => api('DELETE', url(s)));
    })),
    h('a', { class: 'small wrap', href: watchURL(s), target: '_blank', rel: 'noopener' }, watchURL(s)),
    segmented(visibilities(), s.visibility, (v) => act(() => api('PUT', url(s), { visibility: v })), `vis${s.id}`, `${t('whoSees')} ${s.title}`),
    onTwitch(s) && h('div', { class: 'sub' }, t('twitchNote')),
    h('button', { class: 'btn small-btn ' + (s.onScreen ? 'on' : ''), 'data-k': 'son' + s.id, 'aria-pressed': String(s.onScreen),
      onclick: () => act(() => api('PUT', url(s) + '/on-screen', { on: !s.onScreen })) }, icon('screen'), t(s.onScreen ? 'streamScreenOn' : 'streamScreen'))))];
}

function streamForm() {
  const title = h('input', { id: 's-title', maxlength: '40', required: true, autocomplete: 'off', value: S.edition.name.slice(0, 40) });
  const link = h('input', { id: 's-link', maxlength: '300', required: true, autocomplete: 'off', placeholder: 'https://twitch.tv/…' });
  const vis = h('select', { id: 's-vis', value: 'link' }, visibilities().map(([v, name]) => h('option', { value: v }, name)));
  return h('form', { class: 'stack', onsubmit: async (e) => {
    e.preventDefault();
    if (await act(() => api('POST', '/api/admin/streams', { title: title.value, link: link.value, visibility: vis.value }))) link.value = '';
  } }, field('streamTitle', title), field('streamLink', link), field('whoSees', vis, t('streamHint')), h('button', { class: 'btn primary' }, t('add')));
}

function obsView() {
  const root = ui.obsHere ? `http://localhost:${S.port}/` : base();
  return [h('h2', {}, t('obsTitle')), h('div', { class: 'sub' }, t('obsHow')),
    status.here && h('strong', {}, t('obsWhere')),
    status.here && segmented([[true, t('obsHere')], [false, t('obsOther')]], ui.obsHere, (v) => { ui.obsHere = v; mount(board.obs, obsView()); }, 'obs', t('obsWhere')),
    h('ul', { class: 'plain-list' }, [['ladder', 'obsLadder'], ['match', 'obsMatch'], ['straks', 'obsNext'], ...(S.cast.on ? [['spel', 'obsGame']] : [])].map(([view, key]) =>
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
  return h('button', { class: 'btn small-btn', 'data-k': 'copy' + link, 'aria-label': `${t('copy')}: ${name}`, disabled, onclick: copy }, ui.copied === link ? t('copied') : t('copy'));
}

function screenView() {
  return [h('h2', {}, t('screenElsewhere')), h('div', { class: 'sub' }, t('screenHint')), h('div', { class: 'row' },
    copyButton(`${base()}scherm#${S.screenToken}`, t('bigScreen'), !ui.address),
    h('button', { class: 'btn small-btn', 'data-k': 'relink', onclick: () => act(() => api('POST', '/api/admin/screen-link', {})) }, t('renewLink'))), h('div', { class: 'sub' }, t('renewNote'))];
}

// ---------- drawing ----------

let drawn = '';
function wanted() {
  if (!S) return 'login' + status.passwordSet;
  if (S.owner && S.machine.ask) return 'machine';
  if (ui.step) return 'wizard';
  return S.org.setupDone ? 'manage' : 'home' + ui.home;
}
function render() {
  board = null;
  document.title = 'Lanhalla · ' + t('admin');
  if (ui.stopped) return mount(app, ui.stopped === 'over' ? overView() : stoppedView());
  drawn = wanted();
  mount(app, !S ? passwordView() : drawn === 'machine' ? machineView() : ui.step ? wizardView() : S.org.setupDone ? adminView() : homeView());
  if (drawn === 'manage') firstGuide('admin', guide);
}
// update is the gentle version of render, for a change that came in by itself.
function update() {
  if (ui.stopped) return;
  const want = wanted();
  if (want !== drawn || want === 'wizard' || want === 'home') render();
  else if (board) drawBoard(false);
}

applyTheme();
await loadTexts();
setLang(store('lang') || (navigator.language || '').slice(0, 2));
const given = new URLSearchParams(location.hash.slice(1)).get('code');
if (given) {
  // Out of the address bar at once, so that it is not in the history.
  history.replaceState(null, '', '/beheer');
  ui.adminCode = given;
  ui.byCode = true;
}
ui.sso = ssoResult();
if (ui.sso) Object.assign(ui, { view: 'settings', group: 'access' });
try {
  await load();
  if (!S) ui.error = ssoText(ui.sso);
  render();
} catch (e) {
  mount(app, h('p', { class: 'notice' }, errorText(e)));
}
live(() => {
  if (ui.stopped === 'over') return; // overAgain looks by itself
  if (ui.stopped) return location.reload(); // Lanhalla was started again
  if (status) refresh();
  if (S?.edition) refreshExtras();
}, undefined, undefined, true);
