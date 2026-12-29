import { api, applyBrand, applyTheme, clock, errorText, h, hasScore, icon, live, loadTexts, logo, mount, playerName, resultLine, setLang, sideName, t, timeOf, versus } from './common.js';
import { awardName, winnerNames } from './awards.js';
import { startSlides } from './dias.js';
import { songName } from './muziek.js';
import { createQuizScreen } from './quiz.js';
import { createRecapShow } from './recap.js';
import { createGameView } from './spelbeeld.js';
import { showWall } from './streams.js';
import { nextGameCover, nextGameLine } from './volgende.js';
import { trialScreen } from './tijdritten.js';
import { teamList, spinningWheel } from './wiel.js';
import { bracket, champion, groupTable } from './toernooi.js';

const app = document.getElementById('app');
const token = location.hash.slice(1);
const game = createGameView({ token, onChange: () => render() });
const quiz = createQuizScreen(() => refresh());
const recap = createRecapShow();
let online = true;
let data = null;
let seen = -1; // the last draw that was shown; -1 until the first answer
let bingoSeen = null; // when the last bingo was that was shown
let seenAward = null; // when the last award was shown; null until the first answer
let seenVote = null; // the same for the vote on the next game
let page = 0; // the left half takes turns: the ladder, then each tournament

async function refresh() {
  try {
    data = await api('GET', '/api/screen', undefined, { Authorization: 'Bearer ' + token });
    online = true;
    setLang(data.org.lang);
    recap.show(data.org, data.recap);
    if (data.edition) quiz.show(data.quiz);
    game.show(data.edition && data.cast.onScreen && !recap.on() && !quiz.on() ? data.cast.shown : []);
    const id = data.draw?.id || 0;
    if (seen >= 0 && id > seen) showDraw(data.draw);
    seen = Math.max(seen, id);
    const won = data.bingo?.bingo || '';
    if (bingoSeen !== null && won > bingoSeen) showBingo(data.bingo.player);
    bingoSeen = bingoSeen > won ? bingoSeen : won;
    const shown = data.award?.shown || '';
    if (seenAward !== null && shown > seenAward) showAward(data.award);
    seenAward = shown;
    const vote = data.nextgame?.changed || '';
    if (seenVote !== null && vote > seenVote) showVote(data.nextgame);
    seenVote = vote;
  } catch (e) {
    if (e.status === 401) {
      data = null;
      quiz.show(null);
      recap.show();
      game.show([]);
      showWall([]);
      return mount(app, h('p', { class: 'notice' }, errorText(e)));
    }
    online = false;
  }
  render();
}

// pages are what the left half can show. A tournament shows its groups while
// they are being played, and then the knock-out.
function pages() {
  const out = [{ title: t('tabLadder'), view: ladderRows }];
  // Without clan tags: the columns are narrow, and the names must fit.
  const tours = data.tournaments.map((x) => ({ ...x, teams: x.teams.map((team) => ({ ...team, players: team.players.map((p) => ({ ...p, clan: '' })) })) }));
  for (const tour of tours.filter((x) => !x.finished)) {
    if (tour.groups.some((g) => !g.done)) {
      const fit = tour.groups.some((g) => g.rows.length > 5) ? 2 : 4;
      for (let i = 0; i < tour.groups.length; i += fit) {
        out.push({ title: tour.name, view: () => h('div', { class: 'tour-groups' }, tour.groups.slice(i, i + fit).map((g) => groupTable(tour, g))) });
      }
    } else out.push({ title: tour.name, view: () => bracket(tour, 0, 8) });
  }
  for (const x of data.trials.filter((y) => !y.closed && y.times.length > 0)) out.push({ title: x.track, view: () => trialScreen(x) });
  // The last tournament that ended stays, with its winner.
  const over = tours.find((x) => x.finished);
  if (over && out.length === 1) out.push({ title: over.name, view: () => [champion(over), bracket(over, 0, 8)] });
  if (data.guesses?.ranking.length) out.push({ title: t('guessRanking'), view: guessRows });
  const ridden = data.trials.find((x) => x.closed && x.times.length > 0); // the one that closed last
  if (ridden && out.length === 1) out.push({ title: ridden.track, view: () => trialScreen(ridden) });
  return out;
}

function guessRows() {
  return h('ol', { class: 'rows' }, data.guesses.ranking.map((r) => h('li', { class: r.pos === 1 && r.right > 0 ? 'first' : undefined },
    h('span', { class: 'pos' }, String(r.pos)), h('span', { class: 'grow cut' }, playerName(r)), h('span', {}, String(r.right)))));
}

// guessLine shows what was predicted for a match that is being played.
function guessLine(m) {
  const split = data.guesses?.busy[m.id];
  return split && h('div', { class: 'guess-line' }, t('guessSplit', { a: split[0], x: sideName(m.a), b: split[1], y: sideName(m.b) }));
}

function ladderRows() {
  const rows = data.ladders[0].slice(0, 10);
  return rows.length ? h('ol', { class: 'rows' }, rows.map((r) => h('li', { class: r.pos === 1 && r.points > 0 ? 'first' : undefined },
    h('span', { class: 'pos' }, String(r.pos)), h('span', { class: 'grow cut' }, playerName(r)), h('span', {}, String(r.points))))) : h('p', {}, t('noPlayers'));
}

function render() {
  if (!data) return;
  if (!data.edition) {
    quiz.show(null);
    game.show([]);
    return showWall([]);
  }
  const { org, edition, matches } = data;
  applyBrand(org);
  setLang(org.lang);
  const all = pages();
  const left = all[page % all.length];
  const playing = matches.filter((m) => m.status === 'live' || m.status === 'reported').slice(0, 2);
  const next = matches.filter((m) => m.status === 'planned').slice(0, 3);
  const turns = playing.length > 1 && next.length > 0; // no room for the Jam and what comes next at once
  const last = matches.filter((m) => m.status === 'done').sort((a, b) => (a.finishedAt < b.finishedAt ? 1 : -1)).slice(0, 3);
  const news = [nextGameLine(data.nextgame), ...data.food.slice(0, 2).map((f) => t('foodNow', { x: f.title }) + (f.endsAt ? `. ${t('foodUntil', { x: clock(f.endsAt) })}` : '')), data.song && t('musicNow', { x: songName(data.song) })].filter(Boolean);
  // The announcement always stays. Of the rest at most two at a time, in turns, so that the ladder keeps its room.
  const turn = news.length > 2 ? [news[page % news.length], news[(page + 1) % news.length]] : news;
  const bottom = online ? [edition.announcement, ...turn].filter(Boolean) : [t('offline')];
  mount(app, h('div', { class: 'screen' },
    h('div', { class: 'halves' },
      h('section', { class: 'left' },
        h('div', { class: 'row' }, logo(org), h('div', {}, h('div', { class: 'ed' }, edition.name), h('h1', { class: all.indexOf(left) ? 'cut tour-title' : 'cut' }, left.title))),
        left.view()),
      h('section', { class: 'right' },
        playing.length ? playing.map((m) => h('div', { class: 'playing' }, h('div', { class: 'cap' }, t('nowPlaying', { x: m.game })),
          h('div', { class: 'duel' }, h('span', { class: 'cut' }, sideName(m.a)),
            h('span', { class: 'score' }, hasScore(m) ? `${m.scoreA} – ${m.scoreB}` : t('vs')), h('span', { class: 'cut end' }, sideName(m.b))), guessLine(m)))
          : h('div', { class: 'cap' }, t('nothingLive')),
        data.jam && !(turns && page % 2) && h('div', { class: 'jam' }, h('svg', { class: 'qr', viewBox: `-3 -3 ${data.jam.size + 6} ${data.jam.size + 6}`, role: 'img', 'aria-label': 'Spotify Jam' }, h('path', { d: data.jam.path })),
          h('div', {}, h('h2', {}, 'Spotify Jam'), h('div', {}, t('jamScan')))),
        next.length > 0 && !(turns && data.jam && !(page % 2)) && h('div', {}, h('h2', {}, t('upNext')), next.map((m) => h('div', { class: 'next' }, h('strong', {}, timeOf(m.startsAt)), h('span', { class: 'cut' }, versus(m))))),
        last.length > 0 && h('div', {}, h('h2', {}, t('justHappened')), last.map((m) => h('div', { class: 'last cut' }, resultLine(m)))))),
    bottom.length > 0 && h('div', { class: 'ticker', role: 'status' }, bottom.map((x) => h('div', {}, x)))));
  // What does not fit goes, from the bottom up: the results first, then what comes next.
  const right = app.querySelector('.right');
  while (right.scrollHeight > right.clientHeight + 1 && right.children.length > 1) {
    const box = right.lastElementChild;
    if (box.children.length > 2 && !box.classList.contains('playing')) box.lastElementChild.remove();
    else box.remove();
  }
  // Nothing may lie on top of a player of YouTube or Twitch, so those make room.
  quiz.show(data.quiz);
  showWall(game.on() || quiz.on() || recap.on() ? [] : data.streams);
  document.body.toggleAttribute('data-game', game.on());
  const ticker = document.querySelector('.ticker'); // an announcement stays readable
  for (const x of [game.root, quiz.root]) x.style.setProperty('bottom', (ticker ? innerHeight - ticker.getBoundingClientRect().top : 0) + 'px');
}

// showDraw covers the screen for a moment with a new draw by the organiser.
let cover = null;
function showDraw(d) {
  cover?.remove();
  const title = d.title || t('kind_' + d.kind);
  const box = h('div', { class: 'cover', role: 'status' }, h('h1', {}, title));
  cover = box;
  document.body.append(box);
  let wait = 20000;
  if (d.kind === 'pick') {
    const wheel = spinningWheel(d.entries.map((e) => e.name));
    const result = h('div', { class: 'cover-result' }, '');
    box.append(wheel.el, result);
    wheel.spin(d.entries.findIndex((e) => e.group === 1)).then(() => { result.textContent = d.entries.find((e) => e.group === 1).name; });
  } else if (d.kind === 'teams') {
    box.append(teamList(d));
    wait = 30000;
  } else {
    box.append(h('p', {}, t('lotsReady')));
  }
  setTimeout(() => box.remove(), wait);
}

function showBingo(player) {
  cover?.remove();
  const box = h('div', { class: 'cover', role: 'status' }, h('div', { class: 'cover-bingo' }, t('bingoWon')), h('h1', {}, playerName(player)));
  cover = box;
  document.body.append(box);
  setTimeout(() => box.remove(), 12000);
}

// showAward keeps everyone waiting for a moment before the winner appears.
function showAward(x) {
  cover?.remove();
  const result = h('div', { class: 'cover-result' }, '…');
  const box = h('div', { class: 'cover award-cover', role: 'status' }, icon('awards'), h('h1', {}, awardName(x)), result);
  cover = box;
  document.body.append(box);
  setTimeout(() => {
    result.textContent = winnerNames(x);
    box.classList.add('won');
  }, 4000);
  setTimeout(() => box.remove(), 30000);
}

function showVote(v) {
  const [box, wait, start] = nextGameCover(v) || [];
  if (!box) return;
  cover?.remove();
  cover = box;
  document.body.append(box);
  start?.();
  setTimeout(() => box.remove(), wait);
}

applyTheme();
await loadTexts();
await refresh();
setInterval(() => { page++; render(); }, 20000);
const slides = startSlides(token);
live(() => { refresh(); slides(); }, (on) => {
  if (on !== online) {
    online = on;
    render();
  }
});
