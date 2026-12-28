// The organiser's side of tournaments: making one, drawing again, and taking
// out someone who stops.
import { api, h, icon, mount, playerName, shortWhen, t } from './common.js';
import { teamName, tournamentView } from './toernooi.js';

const MAX_GROUPS = 8;
const MAX_GROUP_SIZE = 10;

function shuffle(list) {
  for (let i = list.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [list[i], list[j]] = [list[j], list[i]];
  }
  return list;
}

const smallest = (n, groups) => Math.floor(n / groups);
const fits = (n, groups) => groups === 0 || (smallest(n, groups) >= Math.min(3, n) && Math.ceil(n / groups) <= MAX_GROUP_SIZE);
const advanceFor = (n, groups) => (groups === 0 ? 0 : Math.min(2, smallest(n, groups)));
// With a small party everyone plays a few matches before anyone is out.
function advise(n) {
  if (n < 3) return 0;
  const g = n <= 5 ? 1 : n <= 11 ? 2 : n <= 23 ? 4 : 8;
  return fits(n, g) ? g : 0;
}

// How many matches, and in how many rounds.
function measure(n, groups, advance, third) {
  let matches = 0;
  let rounds = 0;
  let left = n;
  if (groups) {
    for (let g = 0; g < groups; g++) {
      const size = Math.floor((n + groups - 1 - g) / groups);
      matches += (size * (size - 1)) / 2;
      rounds = Math.max(rounds, size - 1 + (size % 2));
    }
    left = groups * advance;
  }
  return { matches: matches + left - 1 + (third && left >= 4 ? 1 : 0), rounds: rounds + Math.ceil(Math.log2(left)) };
}

// createTournaments makes the page and the form. get() gives the fresh state,
// act() runs a change on the server, ask() asks if someone is sure, and
// serverLine() draws the game servers of a tournament.
export function createTournaments({ get, serverLine, act, ask, errorBox, clearError, firstTime }) {
  const list = h('section', { class: 'stack gap' });
  const form = h('dialog', { class: 'sheet' });
  const stopping = new Set(); // tournaments of which the list of teams is open
  let d = null; // what is chosen in the form

  function open() {
    const S = get();
    d = {
      name: t('tourName'), gameId: S.games.find((g) => !g.hidden)?.id, on: new Set(S.players.map((p) => p.id)), team: new Map(), size: 2,
      groups: null, bestOfGroup: 1, bestOf: 3, third: true, startsAt: firstTime(), minutes: 30, more: false,
    };
    drawTeams();
    clearError();
    drawForm();
    form.showModal();
  }

  const isTeam = () => get().games.find((g) => g.id === d.gameId)?.mode === 'team';
  const joined = () => get().players.filter((p) => d.on.has(p.id));
  const teamCount = () => Math.max(2, Math.floor(joined().length / d.size));
  function drawTeams() {
    d.team.clear();
    shuffle(joined()).forEach((p, i) => d.team.set(p.id, (i % teamCount()) + 1));
  }
  function teams() {
    if (!isTeam()) return joined().map((p) => [p.id]);
    const out = new Map();
    for (const p of joined()) {
      const nr = d.team.get(p.id);
      out.set(nr, [...(out.get(nr) || []), p.id]);
    }
    return [...out.values()];
  }

  function field(key, input, hint) {
    return h('div', { class: 'stack field' }, h('label', { for: input.id }, t(key)), input, hint && h('div', { class: 'sub' }, hint));
  }
  const choose = (key, value, options, set) => h('select', { id: 't-' + key, 'data-k': 't-' + key, value: String(value), onchange: (e) => { set(Number(e.target.value)); drawForm(); } },
    options.map(([v, name]) => h('option', { value: String(v) }, name)));

  function playerPick() {
    const S = get();
    const team = isTeam();
    const last = Math.max(teamCount(), ...joined().map((p) => d.team.get(p.id) || 1));
    return h('fieldset', {}, h('legend', {}, t('tourWho', { n: joined().length })),
      team && h('div', { class: 'row end' }, field('tourSize', choose('size', d.size, [2, 3, 4, 5, 6].map((n) => [n, String(n)]), (v) => { d.size = v; drawTeams(); })),
        h('button', { class: 'btn', type: 'button', 'data-k': 't-draw', onclick: () => { drawTeams(); drawForm(); } }, t('tourDrawTeams'))),
      h('div', { class: 'tour-players' }, S.players.map((p) => h('div', { class: 'row' },
        h('label', { class: 'check grow' }, h('input', { type: 'checkbox', 'data-k': 't-p' + p.id, checked: d.on.has(p.id), onchange: (e) => {
          if (e.target.checked) d.on.add(p.id); else d.on.delete(p.id);
          if (team) drawTeams();
          drawForm();
        } }), playerName(p)),
        team && d.on.has(p.id) && h('select', { 'data-k': 't-t' + p.id, 'aria-label': t('tourTeamOf', { x: p.name }), value: String(d.team.get(p.id)), onchange: (e) => { d.team.set(p.id, Number(e.target.value)); drawForm(); } },
          Array.from({ length: last }, (_, i) => h('option', { value: String(i + 1) }, t('tourTeam', { n: i + 1 }))))))));
  }

  function drawForm() {
    const S = get();
    if (!d) return;
    const close = h('button', { class: 'btn', type: 'button', onclick: () => form.close() }, t('cancel'));
    const games = S.games.filter((g) => !g.hidden);
    if (!games.length || S.players.length < 2) {
      return mount(form, h('div', { class: 'stack gap' }, h('h2', {}, t('tourNew')), h('p', {}, games.length ? t('qInvite') : t('qGames')), close));
    }
    if (!games.some((g) => g.id === d.gameId)) d.gameId = games[0].id;
    for (const id of d.on) if (!S.players.some((p) => p.id === id)) d.on.delete(id);

    const chosen = teams();
    const n = chosen.length;
    if (d.groups !== null && !fits(n, d.groups)) d.groups = null;
    const groups = d.groups ?? advise(n);
    const advance = advanceFor(n, groups);
    const formats = [[0, t('tourKnockout')]];
    for (let g = 1; g <= MAX_GROUPS; g++) if (n >= 3 && fits(n, g)) formats.push([g, g === 1 ? t('tourOneGroup') : t('tourGroupsKo', { n: g })]);
    const size = n >= 2 && measure(n, groups, advance, d.third);
    const bests = [1, 3, 5, 7].map((x) => [x, t('bestOf', { n: x })]);
    const text = (key, attrs) => h('input', { id: 't-' + key, 'data-k': 't-' + key, ...attrs, value: d[key], oninput: (e) => { d[key] = e.target.value; } });
    const hours = size && Math.round((size.rounds * d.minutes) / 30) / 2;

    mount(form, h('form', { class: 'stack gap', onsubmit: async (e) => {
      e.preventDefault();
      if (await act(() => api('POST', '/api/admin/tournaments', {
        name: d.name, gameId: d.gameId, teams: chosen, groups, advance, bestOfGroup: d.bestOfGroup, bestOf: d.bestOf, third: d.third, startsAt: d.startsAt, minutes: d.minutes,
      }))) form.close();
    } },
    h('h2', {}, t('tourNew')),
    h('div', { class: 'row even' }, field('tourNameLabel', text('name', { maxlength: '40', required: true, autocomplete: 'off' })),
      field('game', choose('game', d.gameId, games.map((g) => [g.id, `${g.name} (${t(g.mode)})`]), (v) => { d.gameId = v; drawTeams(); }))),
    playerPick(),
    h('div', { class: 'row even' }, field('tourFormat', choose('groups', groups, formats, (v) => { d.groups = v; })), field('when', text('startsAt', { type: 'datetime-local', required: true }))),
    h('details', { class: 'tour-more', open: d.more, ontoggle: (e) => { d.more = e.target.open; } }, h('summary', {}, t('tourMore')), h('div', { class: 'stack' },
      h('div', { class: 'row even' },
        groups > 0 && field('tourBestGroup', choose('bestOfGroup', d.bestOfGroup, bests, (v) => { d.bestOfGroup = v; })),
        field('tourBestKo', choose('bestOf', d.bestOf, bests, (v) => { d.bestOf = v; })),
        field('tourMinutes', choose('minutes', d.minutes, [15, 20, 30, 45, 60, 90, 120].map((x) => [x, String(x)]), (v) => { d.minutes = v; }))),
      h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': 't-third', checked: d.third, onchange: (e) => { d.third = e.target.checked; drawForm(); } }), t('tourThirdPick')))),
    h('p', { class: 'notice', role: 'status' }, size ? t('tourSummary', { t: n, m: size.matches, u: hours.toLocaleString(document.documentElement.lang) }) : t('err_tour_teams')),
    errorBox(),
    h('div', { class: 'row' }, h('button', { class: 'btn primary', disabled: !size }, t('tourCreate')), close)));
  }

  function one(tour) {
    const url = `/api/admin/tournaments/${tour.id}`;
    const active = tour.teams.filter((x) => !x.out);
    return h('article', { class: 'panel stack gap' },
      h('div', { class: 'row spread' }, h('div', { class: 'grow' }, h('h2', {}, tour.name), h('div', { class: 'sub' }, `${tour.game}, ${shortWhen(tour.startsAt)}`)),
        h('div', { class: 'row' },
          !tour.started && active.length === tour.teams.length && h('button', { class: 'btn small-btn', 'data-k': 'tdraw' + tour.id, onclick: () => act(() => api('POST', url + '/draw', {})) }, t('tourRedraw')),
          h('button', { class: 'btn quiet square', 'data-k': 'tdel' + tour.id, title: t('remove'), 'aria-label': `${t('remove')}: ${tour.name}`,
            onclick: async () => { if (await ask([t('tourRemoveSure', { x: tour.name }), get().servers.some((s) => s.tournamentId === tour.id) && t('serversGoToo')].filter(Boolean).join(' '))) act(() => api('DELETE', url)); } }, icon('trash')))),
      !tour.finished && serverLine(tour),
      tournamentView(tour),
      !tour.finished && h('details', { class: 'tour-more', open: stopping.has(tour.id), ontoggle: (e) => { if (e.target.open) stopping.add(tour.id); else stopping.delete(tour.id); } },
        h('summary', {}, t('tourStop')), h('p', { class: 'sub' }, t('tourStopHint')),
        h('ul', { class: 'plain-list' }, active.map((x) => h('li', {}, h('span', { class: 'grow' }, teamName(x)),
          h('button', { class: 'btn small-btn', 'data-k': 'tout' + x.id, 'aria-label': `${t('tourStops')}: ${teamName(x)}`,
            onclick: async () => { if (await ask(t('tourStopSure', { x: teamName(x) }))) act(() => api('POST', `${url}/teams/${x.id}/withdraw`, {})); } }, t('tourStops')))))));
  }

  // The form is only drawn again when its choices change, so that nothing
  // someone is typing gets lost.
  let formKey = '';
  function draw() {
    const S = get();
    mount(list, S.tournaments.length ? [h('p', { class: 'sub' }, t('tourHow')), S.tournaments.map(one)]
      : h('div', { class: 'panel stack' }, h('strong', {}, t('tourNone')), h('p', { class: 'sub' }, t('tourWhat'))));
    const key = JSON.stringify([S.games, S.players]);
    if (key !== formKey && form.open) drawForm();
    formKey = key;
  }

  return { list, form, open, draw };
}
