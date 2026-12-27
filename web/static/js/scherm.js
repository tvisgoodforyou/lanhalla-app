import { api, applyBrand, applyTheme, errorText, h, hasScore, live, loadTexts, logo, mount, resultLine, setLang, sideName, t, timeOf, versus } from './common.js';
import { startSlides } from './dias.js';

const app = document.getElementById('app');
const token = location.hash.slice(1);
let online = true;
let data = null;

async function refresh() {
  try {
    data = await api('GET', '/api/screen', undefined, { Authorization: 'Bearer ' + token });
    online = true;
  } catch (e) {
    if (e.status === 401) {
      data = null;
      return mount(app, h('p', { class: 'notice' }, errorText(e)));
    }
    online = false;
  }
  render();
}

function render() {
  if (!data || !data.edition) return;
  const { org, edition, matches } = data;
  applyBrand(org);
  setLang(org.lang);
  const rows = data.ladders[0].slice(0, 10);
  const playing = matches.filter((m) => m.status === 'live' || m.status === 'reported').slice(0, 2);
  const next = matches.filter((m) => m.status === 'planned').slice(0, 3);
  const last = matches.filter((m) => m.status === 'done').sort((a, b) => (a.finishedAt < b.finishedAt ? 1 : -1)).slice(0, 3);
  const bottom = online ? edition.announcement : t('offline');
  mount(app, h('div', { class: 'screen' },
    h('div', { class: 'halves' },
      h('section', { class: 'left' },
        h('div', { class: 'row' }, logo(org), h('div', {}, h('div', { class: 'ed' }, edition.name), h('h1', {}, t('tabLadder')))),
        rows.length ? h('ol', { class: 'rows' }, rows.map((r) => h('li', { class: r.pos === 1 && r.points > 0 ? 'first' : undefined },
          h('span', { class: 'pos' }, String(r.pos)), h('span', { class: 'grow cut' }, r.name), h('span', {}, String(r.points))))) : h('p', {}, t('noPlayers'))),
      h('section', { class: 'right' },
        playing.length ? playing.map((m) => h('div', { class: 'playing' }, h('div', { class: 'cap' }, t('nowPlaying', { x: m.game })),
          h('div', { class: 'duel' }, h('span', { class: 'cut' }, sideName(m.a)),
            h('span', { class: 'score' }, hasScore(m) ? `${m.scoreA} – ${m.scoreB}` : t('vs')), h('span', { class: 'cut end' }, sideName(m.b)))))
          : h('div', { class: 'cap' }, t('nothingLive')),
        next.length > 0 && h('div', {}, h('h2', {}, t('upNext')), next.map((m) => h('div', { class: 'next' }, h('strong', {}, timeOf(m.startsAt)), h('span', { class: 'cut' }, versus(m))))),
        last.length > 0 && h('div', {}, h('h2', {}, t('justHappened')), last.map((m) => h('div', { class: 'last cut' }, resultLine(m)))))),
    bottom && h('div', { class: 'ticker', role: 'status' }, bottom)));
}

applyTheme();
await loadTexts();
await refresh();
const slides = startSlides(token);
live(() => { refresh(); slides(); }, (on) => {
  if (on !== online) {
    online = on;
    render();
  }
});
