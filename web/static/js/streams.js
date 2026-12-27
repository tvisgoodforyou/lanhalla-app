// Streams on YouTube: a link that always works, and a small player on request.
import { h, t } from './common.js';

export const watchURL = (s) => 'https://www.youtube.com/watch?v=' + s.videoId;

// Nothing is loaded from YouTube until someone asks for it.
let panel = null;
function closePlayer() {
  panel?.remove();
  panel = null;
}
function openPlayer(s) {
  closePlayer();
  const close = h('button', { class: 'btn line small-btn', onclick: closePlayer }, t('close'));
  panel = h('section', { class: 'player', role: 'dialog', 'aria-label': s.title, onkeydown: (e) => { if (e.key === 'Escape') closePlayer(); } },
    h('div', { class: 'row spread' }, h('strong', { class: 'grow wrap' }, s.title), close),
    // YouTube refuses to play when it cannot see which address shows the video.
    h('iframe', {
      src: `https://www.youtube-nocookie.com/embed/${s.videoId}?autoplay=1&playsinline=1`, title: s.title,
      allow: 'autoplay; encrypted-media; fullscreen; picture-in-picture', allowfullscreen: true, referrerpolicy: 'strict-origin-when-cross-origin',
    }),
    h('div', { class: 'small' }, t('playerHelp'), ' ', youtubeLink(s, '')));
  document.body.append(panel);
  close.focus();
}
const youtubeLink = (s, cls) => h('a', { class: cls, href: watchURL(s), target: '_blank', rel: 'noopener' }, t('openYoutube'));

export function streamList(streams) {
  return streams.map((s) => h('div', { class: 'stack stream' }, h('strong', { class: 'wrap' }, s.title),
    h('div', { class: 'row' }, h('button', { class: 'btn dark', 'data-k': 'watch' + s.id, onclick: () => openPlayer(s) }, t('watchHere')), youtubeLink(s, 'btn line')),
    h('a', { class: 'small wrap', href: watchURL(s), target: '_blank', rel: 'noopener' }, watchURL(s)),
    s.visibility === 'link' && h('div', { class: 'sub' }, t('linkOnlyNote'))));
}
