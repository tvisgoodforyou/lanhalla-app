// Predictions: say who wins a match, for points in a ranking of its own. Only
// for fun: nothing can be put in, won or lost.
import { api, errorText, face, h, icon, mount, playerName, resultLine, shortWhen, sideName, t } from './common.js';
import { matchLabel } from './toernooi.js';

const FIRST = 8; // a big tournament has many matches; the rest is behind a button

export function createGuesses(url) {
  const organiser = url.includes('/admin/');
  const problem = h('p', { class: 'tool-error', role: 'alert' });
  const body = h('div', { class: 'stack gap' });
  const el = h('div', { class: 'tools' }, problem, body);
  let data = null;
  let all = false;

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

  async function choose(m, side) {
    problem.textContent = '';
    try {
      await api('PUT', `${url}/${m.id}`, { side: m.mine === side ? '' : side });
    } catch (e) {
      problem.textContent = errorText(e);
      problem.scrollIntoView({ block: 'center' });
    }
    await refresh();
  }

  function open() {
    problem.textContent = '';
    all = false;
    draw();
    refresh();
  }

  const about = (m) => h('div', { class: 'sub wrap' }, [shortWhen(m.startsAt), m.game, m.tournamentId > 0 && matchLabel(m)].filter(Boolean).join(' · '));
  const side = (m, x) => h('button', { class: 'btn', type: 'button', 'data-k': `g${m.id}${x}`, 'aria-pressed': String(m.mine === x), onclick: () => choose(m, x) },
    m.mine === x && icon('check'), h('span', { class: 'wrap' }, sideName(m[x])));
  const pair = (m) => h('strong', { class: 'wrap' }, `${sideName(m.a)} ${t('vs')} ${sideName(m.b)}`);

  const openRow = (m) => h('li', {}, h('div', { class: 'grow stack tight' }, about(m),
    organiser ? pair(m) : h('div', { class: 'row even guess-pick', role: 'group', 'aria-label': t('guessWho') }, side(m, 'a'), side(m, 'b')),
    m.count > 0 && h('span', { class: 'sub' }, t('guessCount', { n: m.count }))));

  const busyRow = (m) => h('li', {}, h('div', { class: 'grow stack tight' }, about(m), pair(m),
    m.count > 0 && h('span', { class: 'sub wrap' }, t('guessSplit', { a: m.forA, x: sideName(m.a), b: m.forB, y: sideName(m.b) })),
    m.mine && h('span', { class: 'wrap' }, t('guessYours', { x: sideName(m[m.mine]) }))));

  const doneRow = (m) => h('li', {}, h('div', { class: 'grow stack tight' }, h('span', { class: 'wrap' }, resultLine(m)),
    h('span', { class: 'sub wrap' }, t('guessYours', { x: sideName(m[m.mine]) }))),
  m.walkover ? h('span', { class: 'sub' }, t('guessVoid')) : h('strong', { class: m.mine === m.winner ? 'guess-right' : 'sub' }, t(m.mine === m.winner ? 'guessRight' : 'guessWrong')));

  function draw() {
    if (!data) return;
    const { open: next, busy, done, ranking } = data;
    mount(body,
      h('section', { class: 'card stack' }, h('h2', {}, t('guessWho')), h('p', { class: 'sub' }, t(organiser ? 'guessRulesAdmin' : 'guessRules')),
        !organiser && !data.in ? h('p', {}, t('err_guess_not_in'))
          : next.length ? h('ul', { class: 'plain-list' }, (all ? next : next.slice(0, FIRST)).map(openRow)) : h('p', {}, t('guessNone')),
        !all && next.length > FIRST && h('button', { class: 'btn', 'data-k': 'g-all', onclick: () => { all = true; draw(); } }, t('guessMore', { n: next.length }))),
      busy.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('guessBusy')), h('ul', { class: 'plain-list' }, busy.map(busyRow))),
      h('section', { class: 'card stack' }, h('h2', {}, t('guessRanking')), ranking.length
        ? h('ol', { class: 'ladder' }, ranking.map((r) => h('li', { class: r.id === data.me ? 'me' : undefined }, h('span', { class: 'pos' }, String(r.pos)),
          face(r, '', organiser ? '/api/admin/players' : undefined),
          h('span', { class: 'grow stack tight' }, h('span', {}, playerName(r)), h('span', { class: 'sub' }, t('guessScore', { n: r.right, m: r.of }))), h('strong', {}, String(r.right)))))
        : h('p', { class: 'sub' }, t('guessNoRanking'))),
      done.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('guessMine')), h('ul', { class: 'plain-list' }, done.map(doneRow))));
  }

  return { el, refresh, draw, open };
}
