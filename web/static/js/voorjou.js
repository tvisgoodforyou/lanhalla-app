// "For you" on the first page of a player: everything that still waits for this
// player, and what just came out, in one short list. A part that is off sends no
// data (player.go), so it has no line here either.
import { clock, h, icon, store, t } from './common.js';
import { money } from './kosten.js';
import { trialTime } from './tijdritten.js';
import { wonGames } from './volgende.js';

const joins = (data) => data.ladders[0].some((r) => r.id === data.me.id);

// What the player still has to do. It goes away once that is done.
function todo(data) {
  const vote = joins(data) && data.nextgame;
  const refused = (data.myTrials || []).find((x) => x.refused);
  return [
    ...data.food.filter((f) => !data.ordered.includes(f.id)).map((f) => ({ page: 'food', key: 'food' + f.id, title: t('foodNow', { x: f.title }), text: f.endsAt && t('foodUntil', { x: clock(f.endsAt) }) })),
    vote?.state === 'open' && !vote.mine && { page: 'nextgame', title: t(vote.round > 1 ? 'ngAgainNow' : 'ngNow') },
    joins(data) && data.awards?.state === 'voting' && data.awards.todo > 0 && { page: 'honours', title: t('awardNow'), text: t('awardTodo', { n: data.awards.todo }) },
    data.guessTodo > 0 && { page: 'guesses', title: t('guessWho'), text: t('guessNow', { n: data.guessTodo }) },
    refused && { page: 'trials', title: t('trialRefused', { x: trialTime(refused.ms) }) },
    data.costs?.owe > 0 && { page: 'costs', title: t('costYouOwe', { x: money(data.costs.owe, data.costs.currency) }) },
  ].filter(Boolean);
}

function drawTitle(d) {
  if (d.kind === 'lots') return t('fyLot'); // the name itself stays a secret until the player looks
  if (d.kind === 'teams') return t('fyTeam', { x: t('teamNr', { n: d.group }) });
  return d.group ? t('fyYou') : t('fyPicked', { x: d.deleted ? t('deletedPlayer') : d.name });
}

// What came out. It goes away once the player had a look.
function news(data) {
  const vote = data.nextgame;
  return [
    ...(data.draws || []).map((d) => ({ page: 'wheel', key: 'draw' + d.id, title: drawTitle(d), text: d.title || t('tabWheel') })),
    vote?.state === 'closed' && wonGames(vote).length > 0 && { page: 'nextgame', key: `vote${vote.id}.${vote.round}`, title: t('ngWon', { x: wonGames(vote)[0] }) },
    data.awards?.state === 'closed' && data.awards.shown > 0 && { page: 'honours', key: `awards${data.edition.id}.${data.awards.shown}`, title: t('awardWinners') },
    data.recap && { page: 'recap', key: 'recap' + data.edition.id, title: t('recapReady') },
  ].filter(Boolean);
}

const place = (data) => 'seen' + data.me.id;
function seen(data) {
  try {
    return [JSON.parse(store(place(data)))].flat().filter((x) => typeof x === 'string');
  } catch {
    return [];
  }
}

// sawPage remembers on this device that the player opened a page with news. Only
// what is still news is kept, so the list stays short.
export function sawPage(data, page) {
  const all = news(data);
  const fresh = all.filter((x) => x.page === page).map((x) => x.key);
  if (!fresh.length) return;
  const old = seen(data);
  if (fresh.every((k) => old.includes(k))) return;
  store(place(data), JSON.stringify(all.map((x) => x.key).filter((k) => old.includes(k) || fresh.includes(k))));
}

function linesOf(data) {
  const old = seen(data);
  return [...todo(data), ...news(data).filter((x) => !old.includes(x.key))];
}

// waiting is the number on the tab of the first page. Two more things wait there
// outside the list: a quiz that runs, and a result that this player has to confirm.
export function waiting(data) {
  const has = (side) => side.some((p) => p.id === data.me.id);
  const confirm = data.matches.filter((m) => m.status === 'reported' && has(m.reportedBy === 'a' ? m.b : m.a));
  return linesOf(data).length + (data.quiz && joins(data) ? 1 : 0) + confirm.length;
}

// forYou is the card, or nothing when there is nothing to do.
export function forYou(data, open) {
  const lines = linesOf(data);
  return lines.length > 0 && h('section', { class: 'card for-you' }, h('h2', {}, t('forYou')), h('ul', { class: 'more-list' }, lines.map((x) => h('li', {},
    h('button', { 'data-k': 'fy' + (x.key || x.page), onclick: () => open(x.page) }, icon(x.page),
      h('span', { class: 'grow wrap' }, h('strong', {}, x.title), x.text && h('span', { class: 'sub' }, x.text)), icon('next'))))));
}
