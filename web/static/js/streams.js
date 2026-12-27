// Streams on YouTube and Twitch: a link that always works, small players on
// request, and the streams that the organiser puts on the big screen.
import { h, t } from './common.js';

export const onTwitch = (s) => s.platform !== 'youtube';
export const watchURL = (s) => ({ youtube: 'https://www.youtube.com/watch?v=', twitch: 'https://www.twitch.tv/', twitch_video: 'https://www.twitch.tv/videos/' })[s.platform] + s.videoId;
const outLink = (s, cls) => h('a', { class: cls, href: watchURL(s), target: '_blank', rel: 'noopener' }, t(onTwitch(s) ? 'openTwitch' : 'openYoutube'));

// Twitch only plays inside a page with https, or on localhost. It refuses an
// address such as 192.168.1.20, so there the link is all there is.
const playsHere = (s) => !onTwitch(s) || location.protocol === 'https:' || ['localhost', '127.0.0.1'].includes(location.hostname);

function embedURL(s, muted, autoplay) {
  if (!onTwitch(s)) return `https://www.youtube-nocookie.com/embed/${s.videoId}?autoplay=${autoplay ? 1 : 0}&mute=${muted ? 1 : 0}&playsinline=1`;
  const what = s.platform === 'twitch' ? 'channel=' + s.videoId : 'video=v' + s.videoId;
  return `https://player.twitch.tv/?${what}&parent=${location.hostname}&muted=${muted}&autoplay=${autoplay}`;
}

// Twitch wants at least 400 by 300. In a smaller place the player keeps that
// size and is scaled down.
const sizes = new ResizeObserver((all) => all.forEach(({ target: frame }) => {
  const { clientWidth: w, clientHeight: ht, firstChild: player } = frame;
  if (!w || !ht) return;
  const scale = Math.min(1, w / 400, ht / 300);
  Object.assign(player.style, { width: `${w / scale}px`, height: `${ht / scale}px`, transform: `scale(${scale})` });
}));
function playerFrame(s, muted, autoplay) {
  // YouTube refuses to play when it cannot see which address shows the video.
  const frame = h('div', { class: 'frame' }, h('iframe', {
    src: embedURL(s, muted, autoplay), title: s.title,
    allow: 'autoplay; encrypted-media; fullscreen; picture-in-picture', allowfullscreen: true, referrerpolicy: 'strict-origin-when-cross-origin',
  }));
  sizes.observe(frame);
  return frame;
}

// YouTube allows only one of its players on a page to start by itself.
const youtubeIn = (box) => box.querySelector('[data-on="youtube"]');

// Nothing is loaded from YouTube or Twitch until someone asks for it. A player
// that is open stays as it is when another one comes next to it.
let panel = null;
function closePlayer() {
  panel?.remove();
  panel = null;
}
function openPlayers(streams, all) {
  if (!panel) {
    panel = h('section', { class: 'player', role: 'dialog', 'aria-label': t('streams'), onkeydown: (e) => { if (e.key === 'Escape') closePlayer(); } },
      h('div', { class: 'row spread' }, h('strong', { class: 'grow' }, t('streams')), h('button', { class: 'btn small-btn', onclick: closePlayer }, t('close'))),
      h('div', { class: 'small player-help' }), h('div', { class: 'tiles' }));
    document.body.append(panel);
  }
  const box = panel.querySelector('.tiles');
  for (const s of streams) {
    if (box.querySelector(`[data-stream="${s.id}"]`)) continue;
    const tile = h('div', { class: 'tile', 'data-stream': s.id, 'data-on': s.platform },
      h('div', { class: 'row spread' }, h('strong', { class: 'grow wrap' }, s.title), outLink(s, 'small'),
        h('button', { class: 'btn small-btn', 'aria-label': `${t('close')}: ${s.title}`, onclick: () => { tile.remove(); if (box.children.length) help(); else closePlayer(); } }, '×')),
      playerFrame(s, box.children.length > 0, !(all && !onTwitch(s) && youtubeIn(box))));
    box.append(tile);
  }
  const help = () => { panel.querySelector('.player-help').textContent = (box.children.length > 1 ? t('watchSound') + ' ' : '') + t('playerHelp'); };
  help();
  panel.querySelector('button').focus();
}

export function streamList(streams) {
  const here = streams.filter(playsHere);
  return [here.length > 1 && h('button', { class: 'btn', 'data-k': 'watchall', onclick: () => openPlayers(here, true) }, t('watchAll')),
    streams.map((s) => h('div', { class: 'stack stream' }, h('strong', { class: 'wrap' }, s.title),
      h('div', { class: 'row' }, playsHere(s) && h('button', { class: 'btn primary', 'data-k': 'watch' + s.id, onclick: () => openPlayers([s]) }, t('watchHere')), outLink(s, playsHere(s) ? 'btn' : 'btn primary')),
      !playsHere(s) && h('div', { class: 'sub' }, t('twitchPlayer')),
      h('a', { class: 'small wrap', href: watchURL(s), target: '_blank', rel: 'noopener' }, watchURL(s)),
      s.visibility === 'link' && !onTwitch(s) && h('div', { class: 'sub' }, t('linkOnlyNote'))))];
}

// ---------- the big screen ----------

let wall = null;
function placeWall() {
  if (!wall) return;
  const ticker = document.querySelector('.ticker'); // an announcement stays readable
  wall.style.setProperty('bottom', (ticker ? innerHeight - ticker.getBoundingClientRect().top : 0) + 'px');
}
window.addEventListener('resize', placeWall);

// showWall keeps the players that stay: drawing them again would start them again.
export function showWall(streams) {
  if (!streams.length) {
    wall?.remove();
    wall = null;
    delete document.body.dataset.wall;
    return;
  }
  if (!wall) {
    wall = h('div', { class: 'wall' });
    document.body.append(wall);
  }
  document.body.dataset.wall = streams.length;
  for (const el of [...wall.children]) if (!streams.some((s) => String(s.id) === el.dataset.stream)) el.remove();
  for (const s of streams) {
    if (wall.querySelector(`[data-stream="${s.id}"]`)) continue;
    // Browsers only start a silent player by themselves.
    wall.append(h('div', { class: 'tile', 'data-stream': s.id, 'data-on': s.platform }, h('div', { class: 'cut' }, s.title),
      playsHere(s) ? playerFrame(s, true, onTwitch(s) || !youtubeIn(wall)) : h('div', { class: 'frame' }, h('p', {}, t('twitchScreen')))));
  }
  placeWall();
}
