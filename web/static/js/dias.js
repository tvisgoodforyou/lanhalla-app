// Photos and videos of the album on the big screen, now and then for a moment.
import { api, h } from './common.js';

const BOARD = 25e3; // how long the ladder stays before the next photo
const PHOTO = 8e3;
const VIDEO = 20e3; // a longer video is cut off here
const wait = (ms) => new Promise((resolve) => { setTimeout(resolve, ms); });

export function startSlides(token) {
  let items = [];
  let now = null; // { id, el, stop }
  const seen = new Set();

  async function refresh() {
    try {
      items = (await api('GET', '/api/screen/album', undefined, { Authorization: 'Bearer ' + token })).items;
    } catch (e) {
      if (e.status) items = [];
      return;
    }
    if (now && !items.some((i) => i.id === now.id)) now.stop(); // deleted or reported
  }

  // New ones first. After that any other one, but not the same twice in a row.
  let last = 0;
  function pick() {
    const fresh = items.find((i) => !seen.has(i.id));
    if (fresh) return fresh;
    const rest = items.filter((i) => i.id !== last);
    return (rest.length ? rest : items)[Math.floor(Math.random() * (rest.length || items.length))];
  }

  async function show(item) {
    seen.add(item.id);
    last = item.id;
    const video = item.kind === 'video';
    const media = h(video ? 'video' : 'img', video ? { src: item.src, playsinline: true, preload: 'auto' } : { src: item.src, alt: '' });
    if (video) media.muted = true; // browsers only start a silent video by themselves
    const ready = video ? new Promise((resolve, reject) => { media.oncanplay = resolve; media.onerror = reject; }) : media.decode();
    try {
      await Promise.race([ready, wait(10e3).then(() => { throw new Error('slow'); })]);
      if (video) await media.play();
    } catch {
      return; // this screen cannot show it
    }
    if (!items.some((i) => i.id === item.id)) return;
    const el = h('figure', { class: 'slide' }, media, h('figcaption', {}, h('strong', {}, item.name), item.caption && h('span', { class: 'cut' }, item.caption)));
    const ticker = document.querySelector('.ticker'); // an announcement stays readable
    if (ticker) el.style.setProperty('bottom', innerHeight - ticker.getBoundingClientRect().top + 'px');
    await new Promise((stop) => {
      now = { id: item.id, el, stop };
      document.body.append(el);
      if (video) media.onended = stop;
      setTimeout(stop, video ? VIDEO : PHOTO);
    });
    now = null;
    el.remove();
    if (video) media.removeAttribute('src');
  }

  (async () => {
    await refresh();
    for (;;) {
      await wait(BOARD);
      if (items.length && !document.querySelector('.wall, .recap-cover')) await show(pick());
    }
  })();
  return refresh;
}
