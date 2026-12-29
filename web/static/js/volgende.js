// The next game: the organiser starts a vote, everyone chooses on their own
// phone, and the big screen shows what won. Only the server counts and draws.
import { api, ask, clock, errorText, h, icon, mount, t } from './common.js';
import { spinningWheel } from './wiel.js';

export const wonGames = (v) => v.options.filter((o) => o.won).map((o) => o.name);
// The games that tied, also after chance picked one of them.
const tied = (v) => v.options.filter((o) => o.votes > 0 && o.votes === v.options[0].votes);

// voteBars shows how many votes every game got.
function voteBars(v) {
  const all = v.options.reduce((n, o) => n + o.votes, 0) || 1;
  return h('ul', { class: 'vote-bars' }, v.options.map((o) => h('li', { class: o.won ? 'won' : undefined },
    h('div', { class: 'row spread' }, h('span', { class: 'grow wrap' }, o.name), h('span', { class: 'vote-n' }, String(o.votes))),
    h('div', { class: 'vote-bar', style: { '--part': `${(o.votes / all) * 100}%` } }))));
}

export function createNextGame(url) {
  const organiser = url.includes('/admin/');
  const problem = h('p', { class: 'tool-error', role: 'alert' });
  const now = h('div', { class: 'stack gap' });
  const log = h('div', { class: 'stack gap' });
  const el = h('div', { class: 'tools' }, h('section', { class: 'card stack gap' }, problem, now), log);
  const off = new Set(); // games that the organiser leaves out
  let data = null;

  async function refresh() {
    try {
      const next = await api('GET', url);
      if (JSON.stringify(data) === JSON.stringify(next)) return;
      data = next;
      draw();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  // send does one change and then shows how things stand, also after a mistake.
  async function send(method, path, body) {
    problem.textContent = '';
    try {
      await api(method, url + path, body);
    } catch (e) {
      problem.textContent = errorText(e);
    }
    data = await api('GET', url).catch(() => data);
    draw();
  }

  const result = (v) => {
    const [name] = wonGames(v);
    return [name ? h('div', { class: 'wheel-result', role: 'status' }, name) : h('p', { class: 'sub', role: 'status' }, t('awardNoVotes')),
      v.lot && h('p', { class: 'sub' }, t('ngByChance')), name && voteBars(v)];
  };

  const cancel = (v) => h('button', { class: 'btn quiet', 'data-k': 'ng-cancel', onclick: async () => { if (await ask(t('ngCancelSure'))) send('DELETE', '/' + v.id); } }, t('ngCancel'));

  function openView(v) {
    const count = h('p', { class: 'sub', role: 'status' }, t('awardVoters', { n: v.voters, m: data.people }));
    const title = h('h2', {}, t(v.round > 1 ? 'ngAgainNow' : 'ngNow'));
    if (organiser) {
      return [title, count, h('ul', { class: 'plain-list' }, v.options.map((o) => h('li', {}, o.name))), h('p', { class: 'sub' }, t('ngHidden')),
        h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'ng-stop', onclick: () => send('POST', `/${v.id}/stop`, {}) }, t('ngStop')), cancel(v))];
    }
    return [title, h('p', { class: 'sub' }, t('ngHow')), h('div', { class: 'stack' }, v.options.map((o) => h('button', {
      class: 'btn vote-game', 'data-k': 'ng' + o.id, 'aria-pressed': String(o.id === v.mine), onclick: () => send('PUT', `/${v.id}/vote`, { option: o.id === v.mine ? 0 : o.id }),
    }, h('span', { class: 'grow wrap' }, o.name), o.id === v.mine && h('span', { class: 'sub' }, t('ngMine'))))), count];
  }

  const tieView = (v) => [h('h2', {}, t('ngTie')), h('p', { class: organiser ? undefined : 'sub', role: 'status' }, t(organiser ? 'ngTieHow' : 'ngTieWait')), voteBars(v),
    organiser && h('div', { class: 'row' },
      h('button', { class: 'btn primary', 'data-k': 'ng-chance', onclick: () => send('POST', `/${v.id}/settle`, { how: 'chance' }) }, icon('wheel'), t('ngChance')),
      h('button', { class: 'btn', 'data-k': 'ng-again', onclick: () => send('POST', `/${v.id}/settle`, { how: 'again' }) }, t('ngAgain')), cancel(v))];

  function startView() {
    if (data.games.length < 2) return h('p', { class: 'sub' }, t('err_nextgame_few'));
    const picked = data.games.filter((g) => !off.has(g.id));
    return h('div', { class: 'stack gap' }, h('p', { class: 'sub' }, t('ngPick')), h('div', { class: 'chips' }, data.games.map((g) => h('button', {
      class: 'chip', type: 'button', 'data-k': 'ng-g' + g.id, 'aria-pressed': String(!off.has(g.id)), onclick: () => { if (!off.delete(g.id)) off.add(g.id); draw(); },
    }, g.name))),
    h('button', { class: 'btn primary big', 'data-k': 'ng-go', disabled: picked.length < 2, onclick: () => send('POST', '', { games: picked.map((g) => g.id) }) }, t('awardStart')));
  }

  function draw() {
    if (!data) return;
    const last = data.votes[0];
    const busy = last && last.state !== 'closed' && last;
    const done = data.votes.filter((v) => v !== busy);
    if (busy) mount(now, busy.state === 'open' ? openView(busy) : tieView(busy));
    else mount(now, last ? [h('h2', {}, t('ngLast')), result(done.shift())] : !organiser && h('p', { class: 'sub' }, t('ngNone')), organiser && startView());
    mount(log, done.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('ngBefore')), h('ul', { class: 'plain-list' }, done.map((v) => h('li', {},
      h('span', { class: 'sub' }, clock(v.changed)), h('span', { class: 'grow wrap' }, wonGames(v)[0] || t('awardNoVotes')),
      organiser && h('button', { class: 'btn quiet square', 'data-k': 'ng-del' + v.id, 'aria-label': `${t('remove')}: ${wonGames(v)[0] || t('awardNoVotes')}`, onclick: () => send('DELETE', '/' + v.id) }, icon('trash')))))));
  }

  function open() {
    problem.textContent = '';
    draw();
    refresh();
  }

  return { el, refresh, draw, open };
}

// nextGameCard calls for a vote on the first page of a player, and then shows
// the result for a while.
export function nextGameCard(v, open) {
  if (!v || (v.state === 'closed' && !wonGames(v).length)) return null;
  const [title, text] = v.state === 'closed' ? [t('ngWon', { x: wonGames(v)[0] }), ''] : v.state === 'tie' ? [t('ngTie'), t('ngTieWait')] : [t(v.round > 1 ? 'ngAgainNow' : 'ngNow'), v.mine ? t('ngVoted') : ''];
  const todo = v.state === 'open' && !v.mine;
  return h('div', { class: 'card row spread' }, h('div', { class: 'grow' }, h('h2', { class: 'wrap' }, title), text && h('div', { class: 'sub' }, text)),
    h('button', { class: todo ? 'btn primary' : 'btn', 'data-k': 'nextgame', onclick: open }, t(todo ? 'awardGo' : 'awardSee')));
}

// The big screen: a line at the bottom as long as the vote is not over, and the
// whole screen for a moment when something happens.
export const nextGameLine = (v) => (v?.state === 'open' ? `${t('ngPhone')} ${t('ngCount', { n: v.voters })}` : v?.state === 'tie' && t('ngTie') + ' ' + wonGames(v).join(', '));

// nextGameCover gives what covers the screen and for how long, or nothing.
export function nextGameCover(v) {
  const box = (...content) => h('div', { class: 'cover vote-cover', role: 'status' }, content);
  const names = (list) => h('div', { class: 'teams' }, list.map((o) => h('div', { class: 'team' }, h('strong', { class: 'wrap' }, o.name))));
  if (v.state === 'open') return [box(h('h1', {}, t(v.round > 1 ? 'ngAgainNow' : 'ngNow')), names(v.options), h('p', {}, t('ngPhone'))), 15000];
  if (v.state === 'tie') return [box(h('h1', {}, t('ngTie')), names(v.options.filter((o) => o.won))), 15000];
  const [name] = wonGames(v);
  if (!name) return null;
  if (!v.lot) return [box(h('h1', {}, t('ngLast')), h('div', { class: 'cover-result' }, name), voteBars({ options: v.options.slice(0, 5) })), 30000];
  const list = tied(v);
  const wheel = spinningWheel(list.map((o) => o.name));
  const result = h('div', { class: 'cover-result' }, '');
  return [box(h('h1', {}, t('ngLast')), wheel.el, result), 25000, () => wheel.spin(list.findIndex((o) => o.won)).then(() => { result.textContent = name; })];
}
