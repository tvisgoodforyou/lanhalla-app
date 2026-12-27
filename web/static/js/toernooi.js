// Tournaments as everyone sees them: the group tables and the knock-out.
import { h, playerName, shortWhen, t } from './common.js';

export const groupLetter = (nr) => String.fromCharCode(64 + nr);
const teamOf = (tour, id) => tour.teams.find((x) => x.id === id);
export const teamName = (team) => team.players.map(playerName).join(' + ');
const nameOf = (tour, id) => teamName(teamOf(tour, id));
export const inTournament = (tour, playerId) => tour.teams.some((x) => x.players.some((p) => p.id === playerId));

export function roundName(teams) {
  if (teams === 2) return t('tourFinal');
  if (teams === 4) return t('tourSemi');
  if (teams === 8) return t('tourQuarter');
  return t('tourLast', { n: teams });
}

// matchLabel says where a match belongs: "Winter Cup, group A".
export function matchLabel(m) {
  if (!m.tournamentId) return '';
  const part = m.stage === 'group' ? t('tourGroup', { x: groupLetter(m.group) }) : m.stage === 'third' ? t('tourThird') : roundName(m.round);
  return `${m.tournament}, ${part}${m.walkover ? ` (${t('tourWalkover')})` : ''}`;
}

const mine = (tour, id, me) => me && id && teamOf(tour, id).players.some((p) => p.id === me);

export function groupTable(tour, g, me) {
  return h('div', { class: 'tour-group' }, h('h3', {}, t('tourGroup', { x: groupLetter(g.nr) })), h('table', {},
    h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, '#'), h('th', { scope: 'col' }, t('player')),
      ['played', 'won'].map((k) => h('th', { scope: 'col', class: 'num' }, t(k))), h('th', { scope: 'col', class: 'num', title: t('tourDiff'), 'aria-label': t('tourDiff') }, '+/−'))),
    h('tbody', {}, g.rows.map((r) => h('tr', { class: [r.through && 'through', mine(tour, r.team, me) && 'me', teamOf(tour, r.team).out && 'out'].filter(Boolean).join(' ') },
      h('td', {}, String(r.pos)), h('th', { scope: 'row' }, nameOf(tour, r.team)),
      h('td', { class: 'num' }, String(r.played)), h('td', { class: 'num' }, String(r.won)), h('td', { class: 'num' }, r.diff > 0 ? '+' + r.diff : String(r.diff)))))));
}

function placeName(tour, p) {
  if (p.team) return nameOf(tour, p.team);
  if (p.group) return t('tourFrom', { n: p.pos, x: groupLetter(p.group) });
  return t('tourOpen');
}

function nodeView(tour, n, me) {
  if (n.a.bye || n.b.bye) return h('div', { class: 'tour-node bye' });
  const over = n.status === 'done';
  const side = (key, p, score) => h('div', { class: ['tour-side', !p.team && 'open', over && (n.winner === key ? 'winner' : 'loser'), mine(tour, p.team, me) && 'me'].filter(Boolean).join(' ') },
    h('span', { class: 'grow cut' }, placeName(tour, p)), n.scoreA + n.scoreB > 0 ? h('span', {}, String(score)) : over && n.winner === key && h('span', { 'aria-label': t('won') }, '✓'));
  const line = n.walkover ? t('tourWalkover') : n.status === 'live' ? t('stLive') : n.status === 'reported' ? t('stReported') : over ? '' : shortWhen(n.startsAt);
  return h('div', { class: 'tour-node ' + n.status }, side('a', n.a, n.scoreA), side('b', n.b, n.scoreB), line && h('div', { class: 'tour-when' }, line));
}

// bracket shows the knock-out, from the round with at most `from` teams.
export function bracket(tour, me, from = Infinity) {
  const rounds = tour.rounds.filter((r) => r.teams <= from);
  return h('div', { class: 'tour-bracket' }, rounds.map((r) => h('div', { class: 'tour-round' }, h('h3', {}, roundName(r.teams)),
    h('div', { class: 'tour-nodes' }, r.nodes.map((n) => nodeView(tour, n, me))),
    r.teams === 2 && tour.third && h('div', { class: 'tour-third' }, h('h3', {}, t('tourThird')), nodeView(tour, tour.third, me)))));
}

export const champion = (tour) => tour.champion !== 0 && h('p', { class: 'tour-champion' }, t('tourChampion', { x: nameOf(tour, tour.champion) }));

export function tournamentView(tour, me) {
  return [
    champion(tour),
    tour.groups.length > 0 && h('div', { class: 'stack' }, h('div', { class: 'tour-groups' }, tour.groups.map((g) => groupTable(tour, g, me))),
      h('p', { class: 'sub small' }, t('tourRules', { n: tour.advance }))),
    bracket(tour, me),
  ];
}
