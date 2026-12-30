import {
  api, applyBrand, applyTheme, clock, colorPicker, dateRange, dayOf, errorText, getLang, h, hasScore, icon, langSelect, live, loadTexts, logo, mount,
  playerName, resultLine, segmented, setLang, shortWhen, sideName, store, stylePicker, t, themePicker, timeOf, versus, winnerSide,
} from './common.js';
import { aboutView } from './about.js';
import { rulesView } from './regels.js';
import { createHonours } from './awards.js';
import { mapLink } from './kaart.js';
import { createAlbum } from './album.js';
import { createBingo } from './bingo.js';
import { createQuiz } from './quiz.js';
import { createChat } from './chat.js';
import { eggList, tellEggs, watchEggs } from './eggs.js';
import { createFood } from './eten.js';
import { createCosts, money } from './kosten.js';
import { createGuesses } from './voorspellen.js';
import { createHall } from './hall.js';
import { createMusic } from './muziek.js';
import { inGroups, onlyOn, partOn } from './parts.js';
import { profileCard } from './profiel.js';
import { createRecap } from './recap.js';
import { pushStop, pushSync, pushView } from './push.js';
import { firstGuide, startGuide } from './rondleiding.js';
import { ssoLinks, ssoLogin, ssoResult, ssoText } from './sso.js';
import { myStatus, statusCard, statusFace } from './status.js';
import { createMyCast } from './regie.js';
import { serverBox, serversFor, serversPage } from './servers.js';
import { streamList } from './streams.js';
import { createNextGame, nextGameCard } from './volgende.js';
import { trialsCard, trialsPage } from './tijdritten.js';
import { fullCard, fullChoice, fullOnTap } from './volledig.js';
import { createWheel } from './wiel.js';
import { champion, inTournament, matchLabel, tournamentView } from './toernooi.js';

const app = document.getElementById('app');
const ui = { tab: 'now', ladder: 0, program: 'matches', tour: 0, deleting: false, error: '', online: true, code: '', sso: '', push: '', unread: 0, clan: null, allStatuses: false };
let pub = null; // what everyone may see
let data = null; // what a logged-in player sees
let shown = '';
let shownPlayer = 0;
let shownOnline = true;
let reconnect = () => {};
const chat = createChat((unread) => { ui.unread = unread; drawUnread(); });
// A photo that is open is one step for the back button of the phone.
const album = createAlbum({ openStep: () => history.pushState({ photo: true }, ''), closeStep: () => history.back() });

const hall = createHall({ matchList, isOn: (part) => partOn(data.org, part), openStep: () => history.pushState({ hall: true }, ''), closeStep: () => history.back() });

const newTools = () => ({ wheel: createWheel('/api/draws'), nextgame: createNextGame('/api/nextgame'), food: createFood('/api/food', { canSplit: () => partOn(data.org, 'costs'), split: splitFood }), costs: createCosts('/api/costs'), music: createMusic('/api/music'), bingo: createBingo('/api/bingo', () => data?.me.id, () => data?.org.lang), guesses: createGuesses('/api/guesses'), quiz: createQuiz('/api/quiz', () => data?.me.id, () => data?.org.lang), honours: createHonours((part) => partOn(data.org, part)), recap: createRecap(() => data?.org) });
let tools = newTools();
const myCast = createMyCast(() => { shown = ''; if (data) render(); });

function chooseLang(l) {
  store('lang', l);
  setLang(l);
  render();
}

function useOrg(org) {
  applyBrand(org, true);
  setLang(store('lang') || org.lang);
  document.title = org.name ? `${org.name} · Lanhalla` : 'Lanhalla';
}

async function refresh() {
  try {
    data = await api('GET', '/api/me');
    useOrg(data.org);
  } catch (e) {
    if (e.status !== 401) {
      ui.online = false;
      return render();
    }
    data = null;
    try {
      pub = await api('GET', '/api/public');
      useOrg(pub.org);
    } catch {
      ui.online = false;
      return render();
    }
  }
  ui.online = true;
  const who = data ? data.me.id : 0;
  const chatter = who && partOn(data.org, 'chat') ? who : 0;
  if (chatter !== chat.player) chat.login(chatter);
  else chat.refresh();
  if (who !== shownPlayer) {
    shownPlayer = who;
    myCast.stop(); // someone else logged in, or nobody
    album.login(who);
    hall.login(who);
    tools = newTools(); // nothing of the previous player stays behind
    reconnect();
  }
  if (who && ui.tab === 'album') album.refresh();
  if (who && partOn(data.org, 'fame') && (ui.tab === 'fame' || ui.tab === 'profile')) hall.refresh();
  if (data && tools[ui.tab]) tools[ui.tab].refresh();
  // Only draw again when something changed, so that an open menu stays open.
  const next = JSON.stringify(data || pub);
  if (next !== shown) {
    shown = next;
    render();
  }
  if (data?.eggs) tellEggs(data.me.id, data.eggs);
  if (data) pushSync(data.me.id, data.push);
  if (data) firstGuide('player' + data.me.id, guide);
}

async function act(fn) {
  ui.error = '';
  try {
    await fn();
  } catch (e) {
    ui.error = errorText(e);
  }
  shown = '';
  await refresh();
}

async function login(code) {
  ui.error = '';
  ui.sso = '';
  try {
    await api('POST', '/api/login', { code });
    ui.code = '';
    ui.tab = 'now';
  } catch (e) {
    ui.error = errorText(e);
  }
  shown = '';
  await refresh();
}

const changed = () => act(() => {});

// ssoRun starts something with a Google or Discord account.
function ssoRun(fn) {
  ui.sso = '';
  return act(fn);
}

function drawUnread() {
  const badge = document.getElementById('unread');
  if (badge) {
    badge.textContent = ui.unread > 99 ? '99+' : String(ui.unread);
    badge.hidden = !ui.unread;
  }
  document.title = document.title.replace(/^\(\d+\) /, '');
  if (ui.unread) document.title = `(${ui.unread}) ${document.title}`;
}

function render() {
  // The chat draws itself, so that nothing someone is typing gets lost.
  if (data && (!partOn(data.org, ui.tab) || (ui.tab === 'cast' && !data.cast.on) || (ui.tab === 'servers' && !data.servers.length) || (ui.tab === 'trials' && !data.trials.length))) ui.tab = 'now'; // it was just turned off
  if (data && ui.tab === 'chat' && chat.el.isConnected) return chat.online(ui.online);
  // These too: only their lists change by themselves.
  if (data && ui.online === shownOnline && tools[ui.tab]?.el.isConnected) return;
  shownOnline = ui.online;
  if (!data && !pub) return mount(app, h('p', { class: 'notice' }, t('offline')));
  mount(app, data ? appView() : joinView());
  chat.online(ui.online);
  drawUnread();
}

function joinView() {
  const { org, edition } = pub;
  const ready = org.setupDone && edition;
  return h('main', { class: 'join' },
    h('div', { class: 'row spread top' }, logo(org), langSelect(getLang(), chooseLang)),
    h('div', {}, org.name),
    h('h1', {}, ready ? edition.name : 'Lanhalla'),
    ready && h('div', {}, dateRange(edition.from, edition.to), h('br'), edition.place),
    ready
      ? h('form', { class: 'stack push', onsubmit: (e) => { e.preventDefault(); login(ui.code); } },
        h('label', { for: 'code' }, t('code')),
        h('input', {
          id: 'code', 'data-k': 'code', class: 'big', value: ui.code, autocomplete: 'off', autocapitalize: 'characters',
          spellcheck: 'false', maxlength: '40', required: true, oninput: (e) => { ui.code = e.target.value; },
        }),
        h('button', { class: 'btn primary big' }, t('join')),
        h('p', { class: 'error', role: 'alert' }, ui.error || ssoText(ui.sso)),
        ssoLogin(pub.sso, false, ssoRun),
        pub.streams.length > 0 && h('div', { class: 'card public-streams' }, streamList(pub.streams)))
      : h('p', { class: 'push' }, t('notReady')));
}

const TABS = [['now', 'tabNow'], ['ladder', 'tabLadder'], ['program', 'tabProgram'], ['chat', 'tabChat'], ['more', 'tabMore']];
// The pages behind the last tab: [id and icon, title, one line of help].
const MORE = [['album', 'album', 'albumHint'], ['wheel', 'tabWheel', 'wheelHint'], ['nextgame', 'nextgame', 'nextgameHint'], ['food', 'tabFood', 'foodHint'], ['costs', 'costs', 'costsHint'], ['music', 'music', 'musicHint'], ['servers', 'servers', 'serversHint'], ['trials', 'trials', 'trialsHint'], ['bingo', 'bingo', 'bingoHint'], ['guesses', 'guesses', 'guessesHint'], ['quiz', 'quiz', 'quizHint'], ['honours', 'tabAwards', 'awardsHint'], ['recap', 'recap', 'recapHint'], ['fame', 'fame', 'fameHint'], ['cast', 'castMine', 'castMineHint'], ['profile', 'tabProfile', 'profileHint'], ['rules', 'rules', 'rulesHint'], ['about', 'about', 'aboutHint']];
const tabs = () => onlyOn(data.org, TABS);
const more = () => onlyOn(data.org, MORE).filter(([id]) => (id !== 'cast' || data.cast.on) && (id !== 'servers' || data.servers.length > 0) && (id !== 'trials' || data.trials.length > 0));
const inMore = () => MORE.some(([id]) => id === ui.tab);

function show(tab) {
  ui.tab = tab;
  ui.error = '';
  ui.sso = '';
  ui.push = '';
  ui.deleting = false;
  ui.clan = null;
  ui.allStatuses = false;
  tools[tab]?.open();
  if (tab === 'cast') myCast.open();
  if (tab === 'album') album.refresh();
  if (partOn(data.org, 'fame') && (tab === 'fame' || tab === 'profile')) hall.refresh();
  render();
  scrollTo(0, 0);
}
// The back button of the phone goes back to the list of pages.
function openMore(id) {
  history.pushState({ more: id }, '');
  show(id);
}
// From a food order to its costs. The back button then goes to the list of pages.
function splitFood(round) {
  history.replaceState({ more: 'costs' }, '');
  show('costs');
  tools.costs.fromFood(round);
}
addEventListener('popstate', () => { if (data && inMore() && !album.back() && !hall.back()) show('more'); });

function albumView() {
  album.draw();
  return album.el;
}

function fameView() {
  hall.draw();
  return hall.el;
}

// The tour follows the menu: a page that is not there has no step.
const GUIDE = { now: 'guideNow', ladder: 'guideLadder', program: 'guideProgram', chat: 'guideChat', cast: 'guideCast', profile: 'guideProfile' };
function guide() {
  const step = (inMenu) => ([id, title]) => GUIDE[id] && {
    title, text: GUIDE[id], show: () => show(inMenu ? 'more' : id), at: `[data-k="${inMenu ? 'more' : 'tab'}${id}"]`,
  };
  // The pages under More go by group, or the tour would never end.
  const groups = inGroups(more()).filter(([group]) => group !== 'groupYou').map(([group, list]) => ({
    title: group, text: 'guideGroup', fill: { x: list.map(([, title]) => t(title)).join(', ') }, show: () => show('more'), at: `[data-k="${group}"]`,
  }));
  startGuide([{ title: 'guideHello', text: 'guideHelloPlayer', show: () => show('now') }, ...tabs().map(step(false)), ...groups, ...more().map(step(true))].filter(Boolean), () => show('now'));
}

function moreView() {
  return inGroups(more()).map(([group, list]) => [h('h2', { class: 'group-title', 'data-k': group }, t(group)), h('ul', { class: 'more-list card' }, list.map(([id, title, hint]) => h('li', {},
    h('button', { 'data-k': 'more' + id, onclick: () => openMore(id) }, icon(id),
      h('span', { class: 'grow' }, h('strong', {}, t(title)), h('span', { class: 'sub' }, t(hint))), icon('next')))))]);
}

function appView() {
  const views = { now: nowView, ladder: ladderView, program: programView, chat: () => chat.el, more: moreView, album: albumView, wheel: () => tools.wheel.el, nextgame: () => tools.nextgame.el, food: () => tools.food.el, costs: () => tools.costs.el, music: () => tools.music.el, servers: () => serversPage(data.servers), trials: () => trialsPage(data, act), fame: fameView, cast: () => myCast.view(data.cast), bingo: () => tools.bingo.el, guesses: () => tools.guesses.el, quiz: () => tools.quiz.el, honours: () => tools.honours.el, recap: () => tools.recap.el, profile: profileView, rules: () => h('div', { class: 'card' }, rulesView()), about: () => h('div', { class: 'card' }, aboutView()) };
  return h('div', { class: 'phone' },
    h('header', { class: 'bar' }, inMore() ? h('button', { class: 'bar-back', 'data-k': 'barback', 'aria-label': t('chatBack'), onclick: () => history.back() }, icon('back')) : logo(data.org),
      h('div', { class: 'grow' }, h('div', { class: 'over' }, data.edition.name), h('h1', {}, t([...TABS, ...MORE].find((x) => x[0] === ui.tab)[1])))),
    h('main', { class: 'content' },
      !ui.online && h('p', { class: 'notice', role: 'status' }, t('offline')),
      ui.error && h('p', { class: 'error', role: 'alert' }, ui.error),
      views[ui.tab]()),
    h('nav', { class: 'tabs', 'aria-label': t('menu') }, tabs().map(([id, key]) =>
      h('button', {
        'data-k': 'tab' + id, 'aria-current': ui.tab === id || (id === 'more' && inMore()) ? 'page' : undefined, onclick: () => show(id),
      }, icon(id), h('span', {}, t(key)), id === 'chat' && h('span', { id: 'unread', class: 'badge', 'aria-label': t('chatNews'), role: 'status', hidden: true })))));
}

function showTournament(id) {
  ui.tab = 'program';
  ui.program = 'tournaments';
  ui.tour = id;
  render();
  scrollTo(0, 0);
}

const mySide = (m) => (m.a.some((p) => p.id === data.me.id) ? 'a' : m.b.some((p) => p.id === data.me.id) ? 'b' : '');

function nowView() {
  const mine = data.matches.filter((m) => mySide(m) && m.status !== 'done');
  const m = mine.find((x) => x.status !== 'planned') || mine[0];
  return [
    data.signup
      ? h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('suNotYou'))), h('a', { class: 'btn primary', 'data-k': 'signup', href: '/inschrijven' }, t('suGo')))
      : !data.ladders[0].some((r) => r.id === data.me.id) && h('p', { class: 'notice' }, t('notTakingPart')),
    data.quiz && h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('quizOn'))),
      h('button', { class: 'btn primary', 'data-k': 'quiz', onclick: () => openMore('quiz') }, t('quizJoin'))),
    m ? matchCard(m) : h('div', { class: 'card empty' }, t('noMatch')),
    fullCard(render),
    data.food.map((f) => h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('foodNow', { x: f.title })), f.endsAt && h('div', { class: 'sub' }, t('foodUntil', { x: clock(f.endsAt) }))),
      h('button', { class: 'btn primary', 'data-k': 'food' + f.id, onclick: () => openMore('food') }, t('foodJoin')))),
    data.costs?.owe > 0 && h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('costYouOwe', { x: money(data.costs.owe, data.costs.currency) }))),
      h('button', { class: 'btn', 'data-k': 'owe', onclick: () => openMore('costs') }, t('costShow'))),
    nextGameCard(data.nextgame, () => openMore('nextgame')),
    data.recap && h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('recapReady'))),
      h('button', { class: 'btn primary', 'data-k': 'recap', onclick: () => openMore('recap') }, t('recapLook'))),
    awardsCard(),
    statusCard(data.me, data.ladders[0], data.statuses, ui, changed, render),
    data.bingo && h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('bingo')), h('div', { class: 'sub' }, t('bingoNow', { n: data.bingo.done, m: data.bingo.of }))),
      h('button', { class: 'btn primary', 'data-k': 'bingo', onclick: () => openMore('bingo') }, t('bingoOpen'))),
    data.guessTodo > 0 && h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('guessWho')), h('div', { class: 'sub' }, t('guessNow', { n: data.guessTodo }))),
      h('button', { class: 'btn primary', 'data-k': 'guesses', onclick: () => openMore('guesses') }, t('guessGo'))),
    trialsCard(data, () => openMore('trials')),
    data.tournaments.filter((x) => !x.finished).map((x) => h('section', {}, h('h2', {}, x.name),
      champion(x) || h('div', { class: 'sub' }, inTournament(x, data.me.id) ? t('tourYouPlay') : x.game),
      h('button', { class: 'btn', 'data-k': 'tour' + x.id, onclick: () => showTournament(x.id) }, icon('tournaments'), t('tourShow')))),
    data.edition.announcement && h('section', {}, h('h2', {}, t('announcement')), h('p', { class: 'wrap' }, data.edition.announcement)),
    partOn(data.org, 'album') && data.album.last.length > 0 && h('section', {}, h('h2', {}, t('albumLatest')),
      h('button', { class: 'album-strip', 'data-k': 'strip', 'aria-label': t('album'), onclick: () => openMore('album') }, data.album.last.map((i) =>
        h('span', {}, h('img', { src: `/api/album/${i.id}/thumb`, alt: '' }), i.kind === 'video' && h('span', { class: 'album-play' }, icon('play')))))),
    data.streams.length > 0 && h('section', { class: 'gap' }, h('h2', {}, t(data.streams.length > 1 ? 'streams' : 'stream')), streamList(data.streams)),
  ];
}

// awardsCard calls for a vote, and later for a look at the winners.
function awardsCard() {
  const { state, todo, shown } = data.awards || {};
  const [title, text, button] = state === 'voting' && todo > 0 ? ['awardNow', t('awardTodo', { n: todo }), 'awardGo'] : state === 'closed' && shown > 0 ? ['awardWinners', '', 'awardSee'] : [];
  return title && h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', {}, t(title)), text && h('div', { class: 'sub' }, text)),
    h('button', { class: 'btn primary', 'data-k': 'awards', onclick: () => openMore('honours') }, t(button)));
}

function matchCard(m) {
  const post = (what, body = {}) => act(() => api('POST', `/api/matches/${m.id}/${what}`, body));
  const side = mySide(m);
  let action;
  if (m.status === 'planned') {
    action = h('button', { class: 'btn primary', onclick: () => post('start') }, t('start'));
  } else if (m.status === 'live') {
    action = [h('strong', {}, t('whoWon')), h('div', { class: 'row even' },
      h('button', { class: 'btn primary', onclick: () => post('report', { winner: 'a' }) }, sideName(m.a)),
      h('button', { class: 'btn primary', onclick: () => post('report', { winner: 'b' }) }, sideName(m.b)))];
  } else {
    const line = h('strong', {}, t('reported', { x: sideName(winnerSide(m)) }));
    action = m.reportedBy === side
      ? [line, h('div', {}, t('waitConfirm')), h('button', { class: 'btn', onclick: () => post('withdraw') }, t('change'))]
      : [line, h('div', {}, t('isRight')), h('div', { class: 'row even' },
        h('button', { class: 'btn primary', onclick: () => post('confirm') }, t('right')),
        h('button', { class: 'btn', onclick: () => post('dispute') }, t('wrong')))];
  }
  const half = (side) => h('div', { class: 'wrap' }, h('div', { class: 'faces' }, side.map((p) => statusFace(p, data.statuses[p.id]))), sideName(side));
  return h('section', { class: 'card match-card ' + m.status },
    h('div', { class: 'eyebrow' }, m.status === 'planned' ? t('matchNext', { x: shortWhen(m.startsAt) }) : t('matchLive')),
    h('div', { class: 'faceoff' + ([...m.a, ...m.b].some((p) => p.clan) || m.a.length > 1 ? ' long' : '') }, half(m.a),
      h('span', { class: 'mid' }, hasScore(m) ? `${m.scoreA} – ${m.scoreB}` : t('vs')), half(m.b)),
    h('div', { class: 'meta' }, `${m.game}, ${t(m.mode)}, ${t('bestOf', { n: m.bestOf })}`),
    m.tournamentId > 0 && h('div', { class: 'meta' }, matchLabel(m)),
    serverBox(serversFor(data.servers, m)),
    h('div', { class: 'stack' }, action));
}

function ladderView() {
  if (!data.ladders[ui.ladder]) ui.ladder = 0;
  const rows = data.ladders[ui.ladder];
  const game = data.games.find((g) => g.id === ui.ladder);
  return [
    h('select', { 'aria-label': t('chooseLadder'), 'data-k': 'ladder', value: String(ui.ladder), onchange: (e) => { ui.ladder = Number(e.target.value); render(); } },
      h('option', { value: '0' }, t('allGames')), data.games.map((g) => h('option', { value: String(g.id) }, g.name))),
    h('ol', { class: 'ladder' }, rows.map((r) => h('li', { class: r.id === data.me.id ? 'me' : undefined },
      h('span', { class: 'pos' }, String(r.pos)), statusFace(r, data.statuses[r.id]), h('span', { class: 'grow' }, playerName(r)), h('strong', {}, String(r.points))))),
    h('p', { class: 'sub' }, t('pointsNote'), data.trialPoints && ` ${t('trialPointsNote')}`),
    game && serverBox(serversFor(data.servers, { gameId: game.id })),
  ];
}

function programView() {
  return [whereCard(), programList()];
}

// whereCard is for who still has to get here, so it is not on the first page.
function whereCard() {
  const { pin, place } = data.edition;
  return pin && h('ul', { class: 'more-list card' }, h('li', {},
    h('a', { 'data-k': 'where', href: mapLink(pin), target: '_blank', rel: 'noopener noreferrer' }, icon('pin'),
      h('span', { class: 'grow' }, h('strong', { class: 'wrap' }, place || t('location')), h('span', { class: 'sub' }, t('mapLink'))), icon('next'))));
}

function programList() {
  if (!data.tournaments.length) return matchList(data.matches);
  const seg = segmented([['matches', t('matches')], ['tournaments', t('tournaments')]], ui.program, (v) => { ui.program = v; render(); }, 'prog', t('tabProgram'));
  if (ui.program === 'matches') return [seg, matchList(data.matches)];
  const tour = data.tournaments.find((x) => x.id === ui.tour) || data.tournaments[0];
  return [seg,
    data.tournaments.length > 1 && h('select', { 'aria-label': t('tournaments'), 'data-k': 'tour', value: String(tour.id), onchange: (e) => { ui.tour = Number(e.target.value); render(); } },
      data.tournaments.map((x) => h('option', { value: String(x.id) }, x.name))),
    h('section', { class: 'tour' }, h('h2', {}, tour.name), h('div', { class: 'sub' }, `${tour.game}, ${shortWhen(tour.startsAt)}`),
      inTournament(tour, data.me.id) && !tour.finished && serverBox(serversFor(data.servers, { gameId: tour.gameId, tournamentId: tour.id })), tournamentView(tour, data.me.id))];
}

function matchList(matches) {
  if (!matches.length) return h('p', {}, t('noMatches'));
  return [...groupByDay(matches)].map(([day, list]) => h('section', {}, h('h2', {}, dayOf(day)), list.map((m) =>
    h('div', { class: 'entry' }, h('strong', { class: 'time' }, timeOf(m.startsAt)), h('div', { class: 'grow' },
      h('strong', { class: 'wrap' }, versus(m)),
      h('div', { class: 'sub' }, m.game, m.status === 'done' ? `. ${resultLine(m)}` : m.status === 'planned' ? '' : `. ${t(m.status === 'live' ? 'stLive' : 'stReported')}`),
      m.tournamentId > 0 && h('div', { class: 'sub' }, matchLabel(m)))))));
}

function groupByDay(list) {
  const out = new Map();
  for (const m of list) {
    const k = m.startsAt.slice(0, 10);
    out.set(k, [...(out.get(k) || []), m]);
  }
  return out;
}

function fameHistory() {
  hall.draw();
  return hall.history;
}

function profileView() {
  const row = data.ladders[0].find((r) => r.id === data.me.id) || { points: 0, played: 0, won: 0 };
  const num = (n, key) => h('div', {}, h('div', { class: 'number' }, String(n)), t(key));
  return [
    profileCard(data.me, ui, act),
    h('section', {}, myStatus(data.me, data.statuses, changed)),
    ui.sso && h('p', { class: 'notice', role: 'status' }, ssoText(ui.sso)),
    h('div', { class: 'row wide' }, num(row.points, 'points'), num(row.played, 'played'), num(row.won, 'won')),
    partOn(data.org, 'fame') && fameHistory(),
    data.eggs && eggList(data.eggs),
    ssoLinks(data.sso, false, ssoRun),
    pushView(data.push, ui, act),
    fullChoice(),
    h('label', { class: 'row spread' }, h('strong', {}, t('lang')), langSelect(getLang(), chooseLang)),
    h('div', { class: 'stack' }, h('strong', {}, t('style')), stylePicker(render)),
    h('div', { class: 'stack' }, h('strong', {}, t('brightness')), themePicker(render)),
    colorPicker(data.org, render),
    h('button', { class: 'btn', 'data-k': 'guide', onclick: guide }, t('guideStart')),
    h('button', { class: 'btn', onclick: () => act(async () => { await pushStop(); await api('POST', '/api/logout', {}); }) }, t('logout')),
    ui.deleting
      ? h('div', { class: 'stack danger-box', role: 'alert' }, h('div', {}, t('deleteMeSure')), data.costs && data.costs.owe + data.costs.get > 0 && h('strong', {}, t('costLeave')), h('div', { class: 'row even' },
        h('button', { class: 'btn danger', onclick: () => { ui.deleting = false; act(async () => { await pushStop(); await api('DELETE', '/api/me'); }); } }, t('deleteYes')),
        h('button', { class: 'btn', onclick: () => { ui.deleting = false; render(); } }, t('cancel'))))
      : h('button', { class: 'btn danger', onclick: () => { ui.deleting = true; render(); } }, t('deleteMe')),
  ];
}

// A notification opens the page it is about.
function openFrom(hash) {
  const tab = new URLSearchParams(hash.replace(/^#/, '')).get('open');
  if (!tab) return;
  if (location.hash) history.replaceState(null, '', '/');
  if (data && ['now', 'chat'].includes(tab)) show(tab);
}
addEventListener('hashchange', () => openFrom(location.hash));
navigator.serviceWorker?.addEventListener('message', (e) => openFrom(String(e.data?.hash || '')));

applyTheme();
fullOnTap();
await loadTexts();
setLang(store('lang') || (navigator.language || '').slice(0, 2));
// A QR code opens the page with the code behind a #. Browsers never send that
// part over the network, and we remove it from the address right away.
const code = new URLSearchParams(location.hash.slice(1)).get('code');
if (code) {
  history.replaceState(null, '', '/');
  await login(code);
} else {
  ui.sso = ssoResult();
  if (ui.sso) ui.tab = 'profile';
  await refresh();
  if (!data) ui.tab = 'now';
  openFrom(location.hash);
}
reconnect = live(refresh, (on) => {
  if (ui.online !== on) {
    ui.online = on;
    render();
  }
}, () => chat.refresh(), true);
watchEggs(() => !!data?.eggs, refresh);
