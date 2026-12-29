// Asking for music: players ask for songs and vote, and the organiser plays them
// in their own music app. Lanhalla plays nothing and opens no link by itself.
import { api, ask, dialog, errorText, h, icon, mount, playerName, t } from './common.js';

export const songName = (s) => (s.artist ? `${s.artist} – ${s.title}` : s.title);

// The names of the sites in musicSites of music.go, for on a button.
const SITES = [['spotify', 'Spotify'], ['youtu', 'YouTube'], ['apple', 'Apple Music'], ['deezer', 'Deezer'], ['soundcloud', 'SoundCloud'], ['tidal', 'Tidal']];
const siteOf = (link) => SITES.find(([part]) => new URL(link).hostname.includes(part))?.[1];

export function createMusic(url) {
  const organiser = url.includes('/admin/');
  const problems = h('p', { class: 'tool-error card', role: 'alert', hidden: true });
  const news = h('p', { class: 'notice', role: 'status', hidden: true });
  const list = h('div', { class: 'stack gap' });
  const start = h('div', {});
  const jam = h('div', {});
  const el = h('div', { class: 'tools' }, problems, news, jam, start, list);
  let data = null;
  let busy = false;

  const say = (box, text) => { box.textContent = text; box.hidden = !text; };

  async function refresh() {
    try {
      const next = await api('GET', url);
      const changed = JSON.stringify(next) !== JSON.stringify(data);
      data = next;
      if (!start.firstChild) drawStart(false);
      if (changed) drawList();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  // send does one change at a time and gives the answer, or nothing when it failed.
  async function send(f) {
    if (busy) return undefined;
    busy = true;
    say(problems, '');
    say(news, '');
    let answer;
    try {
      answer = await f();
    } catch (e) {
      say(problems, errorText(e));
    }
    busy = false;
    await refresh();
    return answer;
  }

  function draw() {
    if (!data) return;
    drawStart(false); // the language may have changed
    drawList();
  }

  function open() {
    say(problems, '');
    say(news, '');
    draw();
    refresh();
  }

  function drawStart(asking) {
    if (!asking) return mount(start, h('div', { class: 'card' }, h('button', { class: 'btn primary big wide-btn', 'data-k': 'm-new', onclick: () => { drawStart(true); start.querySelector('input').focus(); } }, icon('plus'), t('musicAsk'))));
    const field = (key, box, hint) => h('div', { class: 'stack field' }, h('label', { for: box.id }, t(key)), box, hint && h('div', { class: 'sub' }, t(hint)));
    const title = h('input', { id: 'm-title', maxlength: '80', required: true, autocomplete: 'off' });
    const artist = h('input', { id: 'm-artist', maxlength: '60', autocomplete: 'off' });
    const link = h('input', { id: 'm-link', maxlength: '300', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', inputmode: 'url' });
    return mount(start, h('form', { class: 'card stack gap', onsubmit: async (e) => {
      e.preventDefault();
      const done = await send(() => api('POST', url, { title: title.value, artist: artist.value, link: link.value }));
      if (!done) return;
      drawStart(false);
      if (done.already) say(news, t(organiser ? 'musicAlreadyAdmin' : 'musicAlready'));
    } }, h('h2', {}, t('musicAsk')),
    field('musicTitle', title), field('musicArtist', artist), field('musicLink', link, 'musicLinkHint'),
    !organiser && h('div', { class: 'sub' }, t('musicLimit', { n: data.max })),
    h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'm-send' }, t('musicSend')), h('button', { class: 'btn', type: 'button', onclick: () => drawStart(false) }, t('cancel')))));
  }

  // drawJam shows the shared queue of Spotify: a button for players, and the
  // steps for the organiser.
  function drawJam() {
    const go = data.jam && h('a', { class: 'btn primary' + (organiser ? '' : ' big wide-btn'), 'data-k': 'm-jam', href: data.jam, target: '_blank', rel: 'noopener noreferrer' }, t('jamOpen'));
    jam.hidden = !organiser && !go;
    if (jam.hidden) return jam.replaceChildren();
    return mount(jam, h('section', { class: 'card stack' }, h('h2', {}, 'Spotify Jam'),
      h('div', { class: 'sub' }, t(!organiser ? 'jamHint' : go ? 'jamOn' : 'jamOff')),
      organiser && !go ? h('button', { class: 'btn primary', 'data-k': 'm-jamset', onclick: setJam }, t('jamSet')) : h('div', { class: organiser ? 'row' : undefined }, go,
        organiser && h('button', { class: 'btn', 'data-k': 'm-jamend', onclick: () => send(() => api('PUT', `${url}/jam`, { link: '' })) }, t('jamEnd')))));
  }

  function setJam() {
    const link = h('input', { id: 'm-jamlink', maxlength: '600', required: true, autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false' });
    const problem = h('p', { class: 'tool-error', role: 'alert' });
    const d = dialog(t('jamSet'), h('form', { class: 'stack gap', onsubmit: async (e) => {
      e.preventDefault();
      problem.textContent = '';
      try {
        await api('PUT', `${url}/jam`, { link: link.value });
      } catch (err) {
        problem.textContent = errorText(err);
        return;
      }
      d.close();
      refresh();
    } }, h('h2', {}, t('jamSet')), h('ol', { class: 'jam-steps' }, ['jamStep1', 'jamStep2', 'jamStep3'].map((x) => h('li', {}, t(x)))),
    h('div', { class: 'stack field' }, h('label', { for: link.id }, t('jamLink')), link), problem,
    h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'm-jamsave' }, t('save')), h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
    link.focus();
  }

  // links open the song in the music app of the organiser, or look for it there.
  function links(s) {
    const go = (key, x, href) => h('a', { class: 'btn small-btn', 'data-k': `m-${x}${s.id}`, href, target: '_blank', rel: 'noopener noreferrer', 'aria-label': `${t(key, { x })}: ${songName(s)}` }, t(key, { x }));
    if (s.link) return go('musicOpen', siteOf(s.link), s.link);
    const words = encodeURIComponent(`${s.artist} ${s.title}`.trim());
    return [go('musicSearch', 'Spotify', `https://open.spotify.com/search/${words}`), go('musicSearch', 'YouTube', `https://www.youtube.com/results?search_query=${words}`)];
  }

  function row(s) {
    const state = (to, key, cls = '') => h('button', { class: 'btn small-btn ' + cls, 'data-k': `m-${to}${s.id}`, 'aria-label': `${t(key)}: ${songName(s)}`, onclick: () => send(() => api('PUT', `${url}/${s.id}/state`, { state: to })) }, t(key));
    const votes = s.state === 'wait' && (organiser
      ? h('span', { class: 'song-votes', 'aria-label': t('musicVotes', { n: s.votes }) }, icon('buddies'), String(s.votes))
      : h('button', { class: 'chip song-votes', 'data-k': 'm-vote' + s.id, 'aria-pressed': String(s.voted), 'aria-label': `${t('musicVote', { x: songName(s) })}. ${t('musicVotes', { n: s.votes })}`,
        onclick: () => send(() => api('PUT', `${url}/${s.id}/vote`, { on: !s.voted })) }, icon('buddies'), String(s.votes)));
    return h('li', { class: 'song' }, votes,
      h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, s.title), s.artist && h('div', { class: 'wrap' }, s.artist),
        h('div', { class: 'sub wrap' }, t('musicBy', { x: s.by ? playerName(s.by) : t('organiser') }))),
      s.mine && h('button', { class: 'btn quiet square', 'data-k': 'm-del' + s.id, title: t('remove'), 'aria-label': `${t('remove')}: ${songName(s)}`,
        onclick: async () => { if (await ask(t('musicDeleteSure', { x: songName(s) }))) send(() => api('DELETE', `${url}/${s.id}`)); } }, icon('trash')),
      organiser && h('div', { class: 'row song-tools' },
        s.state !== 'done' && links(s),
        s.state === 'wait' && state('now', 'musicPlay', 'primary'),
        s.state === 'now' && state('done', 'musicDone', 'primary'),
        s.state !== 'wait' && state('wait', 'musicAgain')));
  }

  function drawList() {
    drawJam();
    const [now, wait, done] = ['now', 'wait', 'done'].map((x) => data.songs.filter((s) => s.state === x));
    const part = (key, songs) => songs.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t(key)), h('ul', { class: 'plain-list' }, songs.map(row)));
    mount(list, organiser && h('div', { class: 'card stack' }, h('div', { class: 'sub' }, t('musicHow')), h('div', { class: 'notice' }, t('musicCast'))),
      part('musicNowTitle', now),
      wait.length ? part('musicNext', wait) : h('p', { class: 'card sub' }, t('musicNone')),
      part('musicPlayed', done));
  }

  return { el, refresh, draw, open };
}
