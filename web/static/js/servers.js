// The servers where games are played. Only text that the organiser typed: Lanhalla
// never connects to a server, and an address is never a link.
import { api, dialog, h, icon, mount, t } from './common.js';

// serversFor gives the servers of a match: those of its tournament, or else
// those of the game.
export function serversFor(servers, { gameId, tournamentId }) {
  const own = tournamentId ? servers.filter((s) => s.tournamentId === tournamentId) : [];
  return own.length ? own : servers.filter((s) => s.gameId === gameId && !s.tournamentId);
}

// A password shows after a tap, so that it is not on a photo or in a stream by
// accident.
const open = new Set();
function password(s) {
  const box = h('span', { class: 'server-pw' });
  const draw = () => mount(box, open.has(s.id) ? h('strong', { class: 'server-text' }, s.password)
    : h('button', { type: 'button', class: 'btn small-btn', 'data-k': 'spw' + s.id, 'aria-label': `${t('serverPwShow')}: ${s.name}`, onclick: () => { open.add(s.id); draw(); } }, t('serverPwShow')));
  draw();
  return box;
}
const details = (s) => h('dl', { class: 'server-info' },
  h('div', {}, h('dt', {}, t('serverAddress')), h('dd', { class: 'server-text' }, s.address)),
  s.password && h('div', {}, h('dt', {}, t('password')), h('dd', {}, password(s))),
  s.note && h('div', {}, h('dt', {}, t('serverNote')), h('dd', {}, s.note)));

// serverBox is what a player sees with a match, a tournament or a ladder.
export const serverBox = (list) => list.length > 0 && h('div', { class: 'server-box stack' }, list.map((s) => h('div', {}, h('strong', { class: 'wrap' }, s.name), details(s))));

// serversPage lists all servers of a player, by game.
export function serversPage(servers) {
  if (!servers.length) return h('p', { class: 'card sub' }, t('serversNone'));
  return [...new Set(servers.map((s) => s.gameId))].map((id) => {
    const list = servers.filter((s) => s.gameId === id);
    return h('section', { class: 'card stack' }, h('h2', { class: 'wrap' }, list[0].game), list.map((s) => h('div', { class: 'server-box' },
      h('strong', { class: 'wrap' }, s.name), s.tournamentId > 0 && h('div', { class: 'sub' }, `${t('serverTour')}: ${s.tournament}`), details(s))));
  });
}

// createServers is the side of the organiser: the list, and the window to add
// or change one.
export function createServers({ get, act, ask, errorBox, clearError }) {
  const el = h('section', { class: 'panel stack' });
  const url = (s) => '/api/admin/servers/' + s.id;

  // edit opens the window. preset says what a new server is for.
  function edit(s, preset) {
    clearError();
    const S = get();
    const now = s || preset || {};
    const games = S.games.filter((g) => !g.hidden || g.id === now.gameId);
    const place = h('select', { id: 'sv-for', required: true, value: now.tournamentId ? 't' + now.tournamentId : 'g' + (now.gameId || games[0]?.id) },
      h('optgroup', { label: t('serverAll') }, games.map((g) => h('option', { value: 'g' + g.id }, g.name))),
      S.tournaments.length > 0 && h('optgroup', { label: t('serverOnly') }, S.tournaments.map((x) => h('option', { value: 't' + x.id }, `${x.name} (${x.game})`))));
    const input = (key, max, more = {}) => h('input', { id: 'sv-' + key, maxlength: String(max), autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', value: s?.[key] || '', ...more });
    const name = input('name', 40, { required: true, placeholder: 'Server 1' });
    const address = input('address', 120, { required: true, placeholder: '192.168.1.50:27015' });
    const pw = input('password', 64);
    const note = input('note', 200, { spellcheck: undefined, autocapitalize: undefined });
    const field = (key, box, hint) => h('div', { class: 'stack field' }, h('label', { for: box.id }, t(key)), box, hint && h('div', { class: 'sub' }, t(hint)));
    const d = dialog(t(s ? 'serverEdit' : 'serverNew'), h('form', { class: 'stack gap', onsubmit: async (e) => {
      e.preventDefault();
      const id = Number(place.value.slice(1));
      const tour = place.value[0] === 't';
      const body = { gameId: tour ? 0 : id, tournamentId: tour ? id : 0, name: name.value, address: address.value, password: pw.value, note: note.value };
      if (await act(() => (s ? api('PUT', url(s), body) : api('POST', '/api/admin/servers', body)))) d.close();
    } }, h('h2', {}, t(s ? 'serverEdit' : 'serverNew')),
    field('serverFor', place, 'serverForHint'), field('serverName', name), field('serverAddress', address, 'serverAddressHint'),
    field('serverPw', pw, 'serverPwHint'), field('serverNoteField', note), errorBox(),
    h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'svsave' }, t('save')), h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
    name.focus();
  }

  function draw() {
    const { games, servers } = get();
    mount(el, h('div', { class: 'row spread' }, h('h2', {}, t('servers')),
      games.some((g) => !g.hidden) && h('button', { class: 'btn primary', 'data-k': 'svnew', onclick: () => edit() }, icon('plus'), t('serverNew'))),
    h('div', { class: 'sub' }, t(games.length ? 'serversHow' : 'qGames')),
    servers.length > 0 && h('ul', { class: 'plain-list' }, servers.map((s) => h('li', {},
      h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, s.name), h('div', { class: 'sub' }, s.game, s.tournamentId > 0 && `, ${t('serverTour')}: ${s.tournament}`), details(s)),
      h('button', { class: 'btn small-btn', 'data-k': 'svedit' + s.id, 'aria-label': `${t('change')}: ${s.name}`, onclick: () => edit(s) }, t('change')),
      h('button', { class: 'btn quiet square', 'data-k': 'svdel' + s.id, title: t('remove'), 'aria-label': `${t('remove')}: ${s.name}`,
        onclick: async () => { if (await ask(t('serverDeleteSure', { x: s.name }))) act(() => api('DELETE', url(s))); } }, icon('trash'))))));
  }

  // forTournament is the line in a tournament of the management page.
  const forTournament = (tour) => {
    const own = get().servers.filter((s) => s.tournamentId === tour.id);
    return h('div', { class: 'row' }, own.length > 0 && h('span', { class: 'sub wrap' }, `${t('servers')}: ${own.map((s) => s.name).join(', ')}`),
      h('button', { class: 'btn small-btn', 'data-k': 'svtour' + tour.id, 'aria-label': `${t('serverNew')}: ${tour.name}`, onclick: () => edit(null, { tournamentId: tour.id }) }, icon('servers'), t('serverNew')));
  };

  return { el, draw, refresh: () => {}, forTournament };
}
