// The Hall of Fame: every edition with its champions, and the scores of all
// editions together. An old edition opens as a page to look at.
import { api, dateRange, dialog, errorText, face, getLang, h, icon, mount, playerName, segmented, t } from './common.js';
import { createAlbum } from './album.js';
import { trialStanding, trialTitle } from './tijdritten.js';
import { inTournament, tournamentView } from './toernooi.js';

const many = (n, one, more) => t(n === 1 ? one : more, { n });
const honourName = (x) => (x.kind === 'badge' ? many(x.count, 'fameBadge', 'fameBadges') : x.title || t(x.code));

// createHall is for a player or, with admin, for the organiser. matchList draws
// the matches of one edition the way the page does that.
export function createHall({ admin = false, matchList, isOn = () => true, openStep = () => {}, closeStep = null } = {}) {
  const base = admin ? '/api/admin' : '/api';
  const photos = admin ? '/api/admin/players' : '/api/players';
  const el = h('div', { class: 'stack gap fame' });
  const history = h('div', { class: 'stack fame-mine' }); // for the profile page
  const self = { el, history, player: 0, login, refresh, draw, back, view };
  let data = null;
  let error = '';
  let open = null; // the edition someone is looking at

  function login(player) {
    self.player = player;
    data = null;
    open = null;
    error = '';
    draw();
  }

  async function refresh() {
    const who = self.player;
    try {
      const next = await api('GET', base + '/hall');
      if (who !== self.player) return;
      data = next;
      error = '';
    } catch (e) {
      if (e.status === 401 || e.status === 0) return; // the page itself shows this
      error = errorText(e);
    }
    open?.refresh();
    draw();
  }

  let drawn = '';
  function draw() {
    const key = JSON.stringify([data, error, open?.edition.id, getLang()]);
    if (key === drawn) return;
    drawn = key;
    mount(history, mine());
    if (open) return mount(el, open.el);
    mount(el, error && h('p', { class: 'error', role: 'alert' }, error), data && [
      data.editions.map(card),
      data.players.length > 0 && h('section', { class: 'stack' }, h('h2', {}, t('fameAllTime')), h('ol', { class: 'ladder fame-all' }, data.players.map(allTimeRow))),
    ]);
  }

  // ---------- the list ----------

  function winners(e) {
    return [
      e.champions.length > 0 && h('div', { class: 'fame-champion' }, h('div', { class: 'faces' }, e.champions.map((p) => face(p, '', photos))),
        h('div', { class: 'grow' }, h('div', { class: 'sub' }, t(e.champions.length > 1 ? 'fameChampions' : 'fameChampion')), h('strong', { class: 'wrap' }, e.champions.map(playerName).join(', ')))),
      !e.champions.length && h('p', { class: 'sub' }, t(e.over ? 'fameNone' : 'fameNotYet')),
      e.cups.length + e.honours.some((x) => x.kind === 'award') > 0 && h('dl', { class: 'fame-list' },
        e.cups.map((c) => h('div', {}, h('dt', {}, c.name), h('dd', {}, c.winners.map(playerName).join(' + ')))),
        e.honours.filter((x) => x.kind === 'award').map((x) => h('div', {}, h('dt', {}, honourName(x)), h('dd', {}, playerName(x.player))))),
    ];
  }

  function card(e) {
    return h('section', { class: 'card stack' },
      h('div', { class: 'row spread' }, h('h2', { class: 'wrap' }, e.name), e.active && h('span', { class: 'tag' }, t('fameNow'))),
      h('div', { class: 'sub wrap' }, [dateRange(e.from, e.to), e.place].filter(Boolean).join(' · ')),
      winners(e),
      (e.matches > 0 || e.photos > 0) && h('div', { class: 'sub' }, [e.matches && many(e.matches, 'gameMatch', 'gameMatches'), e.photos && many(e.photos, 'famePhoto', 'famePhotos')].filter(Boolean).join(', ')),
      !e.active && h('button', { class: 'btn', 'data-k': 'fame' + e.id, 'aria-label': `${t('fameOpen')}: ${e.name}`, onclick: () => show(e) }, t('fameOpen')));
  }

  function allTimeRow(r) {
    const extra = [many(r.editions, 'fameEdition', 'fameEditions'), r.titles && t('fameTitles', { n: r.titles }), r.cups && t('fameCups', { n: r.cups })].filter(Boolean).join(', ');
    return h('li', { class: r.id === self.player ? 'me' : undefined }, h('button', { 'data-k': 'who' + r.id, onclick: () => person(r) },
      h('span', { class: 'pos' }, String(r.pos)), face(r, '', photos), h('span', { class: 'grow' }, playerName(r), h('span', { class: 'sub' }, extra)), h('strong', {}, String(r.points))));
  }

  // ---------- one player ----------

  function yearsOf(id) {
    return data.editions.map((e) => {
      const row = e.ladder.find((r) => r.id === id);
      if (!row) return null;
      const won = [
        e.champions.some((p) => p.id === id) && t('fameChampion'),
        ...e.cups.filter((c) => c.winners.some((p) => p.id === id)).map((c) => t('fameCupWon', { x: c.name })),
        ...e.honours.filter((x) => x.player.id === id).map(honourName),
      ].filter(Boolean);
      return h('li', {}, h('div', { class: 'grow' }, e.name,
        h('div', { class: 'sub' }, row.played ? t('famePlace', { n: row.pos, p: row.points }) : t('fameNotPlayed')),
        won.length > 0 && h('div', { class: 'fame-won' }, won.map((x) => h('span', { class: 'tag' }, x)))));
    }).filter(Boolean);
  }

  function mine() {
    const list = data && self.player ? yearsOf(self.player) : [];
    return list.length > 0 && [h('strong', {}, t('fameMine')), h('ul', { class: 'plain-list' }, list)];
  }

  function person(r) {
    const d = dialog(playerName(r), h('div', { class: 'row nowrap' }, face(r, '', photos), h('h2', { class: 'grow wrap' }, playerName(r))),
      h('ul', { class: 'plain-list' }, yearsOf(r.id)), h('button', { class: 'btn', autofocus: true, onclick: () => d.close() }, t('close')));
  }

  // ---------- one edition ----------

  function show(e) {
    open = view(e, () => (closeStep ? closeStep() : back()));
    openStep();
    draw();
    scrollTo(0, 0);
  }

  // back goes one step back: out of a photo, or out of the edition.
  function back() {
    if (!open) return false;
    if (open.back()) return true;
    open = null;
    draw();
    scrollTo(0, 0);
    return true;
  }

  // view makes the page of one edition. The organiser sees it in a window.
  function view(e, close) {
    const box = h('div', { class: 'stack gap' });
    const album = createAlbum({ admin, edition: e.id, openStep, closeStep });
    album.player = self.player;
    const v = { el: box, edition: e, refresh: load, back: () => album.back() };
    let results = null;
    let problem = '';
    let tab = 'ladder';
    let game = 0;
    let before = '';
    let gone = false;
    async function load() {
      try {
        results = await api('GET', `${base}/editions/${e.id}`);
        problem = '';
      } catch (err) {
        if (err.status === 401) return;
        if (err.status === 404) { if (!gone) close(); gone = true; return; } // just deleted
        problem = errorText(err);
      }
      if (tab === 'album' && isOn('album')) album.refresh();
      const key = JSON.stringify([results, problem, getLang()]);
      if (key !== before) paint();
      before = key;
    }
    function paint() {
      const r = results;
      const tabs = r && [['ladder', 'tabLadder'], r.matches.length > 0 && ['matches', 'matches'], r.tournaments.length > 0 && isOn('tournaments') && ['tournaments', 'tournaments'], r.trials.length > 0 && ['trials', 'trials'], r.photos > 0 && isOn('album') && ['album', 'album']].filter(Boolean);
      if (r && !tabs.some(([id]) => id === tab)) tab = 'ladder'; // it was just turned off
      const parts = { ladder: ladders, matches: () => matchList(r.matches), tournaments: tours, trials: () => r.trials.map((x) => h('section', { class: 'tour' }, trialTitle(x), trialStanding(x, { me: self.player, photos }))), album: () => { album.draw(); return album.el; } };
      mount(box,
        h('div', { class: admin ? 'row nowrap' : 'card' }, admin && h('button', { class: 'chat-icon', 'data-k': 'fameback', 'aria-label': t('back'), onclick: close }, icon('back')),
          h('div', { class: 'grow' }, h('h2', { class: 'wrap' }, e.name), h('div', { class: 'sub wrap' }, [dateRange(e.from, e.to), e.place].filter(Boolean).join(' · ')))),
        problem && h('p', { class: 'error', role: 'alert' }, problem),
        r && [
          tabs.length > 1 && segmented(tabs.map(([id, key]) => [id, t(key)]), tab, (id) => { tab = id; if (id === 'album') album.refresh(); paint(); }, 'fametab', e.name),
          h('div', { class: 'stack gap' }, parts[tab]())]);
    }
    function ladders() {
      const games = results.games.filter((g) => results.matches.some((m) => m.gameId === g.id));
      return [
        games.length > 1 && h('select', { 'aria-label': t('chooseLadder'), 'data-k': 'fameladder', value: String(game), onchange: (x) => { game = Number(x.target.value); paint(); } },
          h('option', { value: '0' }, t('allGames')), games.map((g) => h('option', { value: String(g.id) }, g.name))),
        h('ol', { class: 'ladder' }, results.ladders[game].map((x) => h('li', { class: x.id === self.player ? 'me' : undefined },
          h('span', { class: 'pos' }, String(x.pos)), face(x, '', photos), h('span', { class: 'grow' }, playerName(x)), h('strong', {}, String(x.points))))),
      ];
    }
    const tours = () => results.tournaments.map((x) => h('section', { class: 'tour' }, h('div', {}, h('h2', { class: 'wrap' }, x.name), h('div', { class: 'sub' }, x.game)),
      tournamentView(x, inTournament(x, self.player) ? self.player : 0)));
    paint();
    load();
    return v;
  }

  return self;
}
