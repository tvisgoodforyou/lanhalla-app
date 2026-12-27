// Pages for OBS Studio: /obs/ladder, /obs/match, /obs/straks, and /obs/spel with
// the game view. They have no background, so the game stays visible. When the
// connection drops they keep what they show: an error does not belong in a stream.
import { api, applyBrand, errorText, h, hasScore, live, loadTexts, logo, mount, playerName, setLang, sideName, t, timeOf, versus } from './common.js';
import { createGameView } from './spelbeeld.js';

const app = document.getElementById('app');
const view = location.pathname.split('/').pop();
const token = location.hash.slice(1);

const playing = (m) => m.status === 'live' || m.status === 'reported';

// The organiser can pick a match. Otherwise it is the first one being played.
// A picked match that is over stays, with its result, until the next starts.
function streamMatch(matches) {
  const picked = matches.find((m) => m.onStream);
  if (picked && playing(picked)) return picked;
  return matches.find(playing) || (picked && picked.status === 'done' ? picked : null);
}

const game = view === 'spel' && createGameView({ token, sound: true });

const views = {
  ladder({ ladders }) {
    const rows = ladders[0].slice(0, 5);
    return rows.length > 0 && h('div', { class: 'obs-ladder' }, h('div', { class: 'obs-title' }, t('tabLadder')),
      rows.map((r) => h('div', { class: 'obs-row' + (r.pos === 1 && r.points > 0 ? ' first' : '') }, h('span', { class: 'cut' }, `${r.pos}. ${playerName(r)}`), h('span', {}, String(r.points)))));
  },
  match({ matches }) {
    const m = streamMatch(matches);
    if (!m) return null;
    const over = m.status === 'done';
    const side = (names, key) => h('div', { class: 'obs-side ' + key }, h('span', { class: 'cut' }, sideName(names)));
    const middle = hasScore(m) ? `${m.scoreA} – ${m.scoreB}` : over ? '' : t('vs');
    return h('div', { class: 'obs-match' }, h('div', { class: 'obs-duel' }, side(m.a, 'a'), middle && h('div', { class: 'obs-score' }, middle), side(m.b, 'b')),
      over && h('div', { class: 'obs-winner cut' }, t('wins', { x: sideName(m.winner === 'a' ? m.a : m.b) })));
  },
  spel({ cast }) {
    game.show(cast.shown);
    return null;
  },
  straks({ org, edition, matches }) {
    const next = matches.find((m) => m.status === 'planned');
    const text = edition.announcement || (next && t('nextAt', { t: timeOf(next.startsAt), x: versus(next) }));
    return text && h('div', { class: 'obs-ticker' }, h('div', { class: 'obs-ed' }, logo(org), edition.name), h('div', { class: 'cut' }, text));
  },
};

async function refresh() {
  try {
    const data = await api('GET', '/api/screen', undefined, { Authorization: 'Bearer ' + token });
    applyBrand(data.org);
    setLang(data.org.lang);
    mount(app, data.edition && views[view](data));
  } catch (e) {
    if (e.status === 401) mount(app, h('p', { class: 'notice' }, errorText(e)));
  }
}

await loadTexts();
await refresh();
live(refresh);
