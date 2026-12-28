// SPOILERS: this file holds the hidden features. Whoever wants to find them
// during the LAN party should stop reading here.
import { api, clock, getLang, getLocale, h, LANGS, t } from './common.js';

const say = (row) => row[LANGS.indexOf(getLang())];
const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;
const day = (s) => new Intl.DateTimeFormat(getLocale(), { day: 'numeric', month: 'short' }).format(new Date(s));

// ---------- in the profile ----------

export function eggList(eggs) {
  return h('section', { class: 'card' }, h('div', { class: 'row spread' }, h('h2', {}, t('eggs')), h('strong', {}, `${eggs.found.length}/${eggs.total}`)),
    eggs.found.length
      ? h('ul', { class: 'plain-list' }, eggs.found.map((x) => h('li', { class: 'egg' }, h('span', { class: 'egg-icon', 'aria-hidden': 'true' }, x.icon),
        h('div', { class: 'grow' }, h('strong', {}, say(x.title)), h('div', { class: 'sub' }, say(x.text)), h('div', { class: 'sub' }, `${x.edition}, ${day(x.earned)} ${clock(x.earned)}`)))))
      : h('p', { class: 'sub' }, t('eggsNone')));
}

// ---------- telling what is new ----------

const told = new Set();
let queue = Promise.resolve();
const wait = (ms) => new Promise((done) => { setTimeout(done, ms); });

export function tellEggs(player, eggs) {
  const fresh = eggs.found.filter((x) => x.fresh && !told.has(player + x.key));
  if (!fresh.length) return;
  for (const x of fresh) {
    told.add(player + x.key);
    queue = queue.then(async () => {
      const box = h('div', { class: 'egg-toast', role: 'status' }, h('span', { class: 'egg-icon', 'aria-hidden': 'true' }, x.icon),
        h('div', { class: 'grow' }, h('div', { class: 'sub' }, t('eggFound')), h('strong', {}, say(x.title)), h('div', {}, say(x.text))));
      box.addEventListener('click', () => box.remove());
      document.body.append(box);
      await wait(6000);
      box.remove();
    });
  }
  api('POST', '/api/eggs/seen', { keys: fresh.map((x) => x.key) }).catch(() => { /* it is told once more next time */ });
}

// ---------- the hidden features ----------

const CODE = ['up', 'up', 'down', 'down', 'left', 'right', 'left', 'right'];

function spinLogo() {
  if (calm()) return;
  document.querySelector('.bar .logo')?.animate([{ transform: 'none' }, { transform: 'rotate(1080deg) scale(1.7)', offset: 0.7 }, { transform: 'rotate(1080deg)' }], { duration: 1600, easing: 'ease-in-out' });
}

function sailShip() {
  if (document.querySelector('.egg-ship')) return;
  const ship = h('svg', { class: 'egg-ship', viewBox: '0 0 200 150', 'aria-hidden': 'true' },
    h('path', { class: 'mast', d: 'M97 14h6v92h-6z' }),
    h('path', { class: 'sail', d: 'M50 22c30 8 70 8 100 0 6 22 6 42 0 62-30 8-70 8-100 0-6-20-6-40 0-62z' }),
    h('path', { class: 'stripe', d: 'M68 26c6 1 11 2 16 2v61c-5 0-10-1-16-2zM116 28c5 0 10-1 16-2v61c-6 1-11 2-16 2z' }),
    h('path', { class: 'hull', d: 'M22 60c-12-2-14-20 0-22-4 6 2 10 6 14 8 10 6 28 18 38 30 12 78 12 108 0 12-10 10-28 18-38 4-4 10-8 6-14 14 2 12 20 0 22-2 30-12 60-32 66-26 6-66 6-92 0-20-6-30-36-32-66z' }),
    h('path', { class: 'shield', d: 'M58 110a8 8 0 1 0 16 0a8 8 0 1 0-16 0zM82 113a8 8 0 1 0 16 0a8 8 0 1 0-16 0zM106 113a8 8 0 1 0 16 0a8 8 0 1 0-16 0zM130 110a8 8 0 1 0 16 0a8 8 0 1 0-16 0z' }));
  document.body.append(ship);
  if (calm()) {
    ship.style.left = 'calc(50vw - 110px)';
    setTimeout(() => ship.remove(), 3000);
    return;
  }
  const far = innerWidth + 260;
  const steps = Array.from({ length: 13 }, (_, i) => ({ transform: `translate(${(far * i) / 12}px, ${i % 2 ? -14 : 0}px) rotate(${i % 2 ? -4 : 4}deg)` }));
  ship.animate(steps, { duration: 7000 }).onfinish = () => ship.remove();
}

let retro = 0;
function goRetro() {
  clearTimeout(retro);
  document.documentElement.dataset.retro = '';
  retro = setTimeout(() => { delete document.documentElement.dataset.retro; }, 20000);
}

// watchEggs waits for the hidden features. active() tells if they are on and
// someone is logged in, and after() runs once the server knows.
export function watchEggs(active, after) {
  const found = (key, show) => {
    if (!active()) return;
    show();
    api('POST', '/api/eggs', { key }).then(after, () => { /* it was only a joke */ });
  };
  const taps = (selector, times, done) => {
    let at = [];
    addEventListener('click', (e) => {
      if (!e.target.closest?.(selector)) return;
      at = [...at.filter((x) => e.timeStamp - x < 4000), e.timeStamp];
      if (at.length < times) return;
      at = [];
      done();
    });
  };
  taps('.bar .logo', 7, () => found('logo', spinLogo));
  taps('.maker', 5, () => found('ship', sailShip));

  let typed = [];
  const step = (dir) => {
    typed = [...typed, dir].slice(-CODE.length);
    if (typed.join() !== CODE.join()) return;
    typed = [];
    found('retro', goRetro);
  };
  addEventListener('keydown', (e) => {
    if (e.key.startsWith('Arrow') && !e.target.closest?.('input, textarea, select')) step(e.key.slice(5).toLowerCase());
  });
  let from = null;
  addEventListener('touchstart', (e) => { from = e.touches.length === 1 ? e.touches[0] : null; }, { passive: true });
  addEventListener('touchend', (e) => {
    if (!from) return;
    const x = e.changedTouches[0].clientX - from.clientX;
    const y = e.changedTouches[0].clientY - from.clientY;
    from = null;
    if (Math.max(Math.abs(x), Math.abs(y)) < 40) return;
    step(Math.abs(x) > Math.abs(y) ? (x > 0 ? 'right' : 'left') : (y > 0 ? 'down' : 'up'));
  }, { passive: true });
}
