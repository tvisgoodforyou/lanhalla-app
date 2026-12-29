// The guided tour: one card per step, with the button it is about lit up.
// The tour itself opens the right page. It never changes anything.
import { h, mount, store, t } from './common.js';

// A step is { title, text, fill, show, at }: fill is for the blanks in the text,
// show opens the page of the step, and at
// is the selector of what lights up. Without at, the card stands in the middle.
let open = false;

export function startGuide(steps, done = () => {}) {
  if (open || !steps.length) return;
  open = true;
  let n = 0;
  let last = '';
  const spot = h('div', { class: 'guide-spot', 'aria-hidden': 'true' });
  const card = h('div', { class: 'guide-card stack' });
  const dialog = h('dialog', { class: 'guide', 'aria-labelledby': 'guide-title', 'aria-describedby': 'guide-text' }, spot, card);
  const target = () => (steps[n].at ? [...document.querySelectorAll(steps[n].at)].find((el) => el.getClientRects().length) : null);

  // place follows the button, also when the page behind is drawn again.
  const place = () => {
    const r = target()?.getBoundingClientRect();
    const box = card.getBoundingClientRect();
    const now = JSON.stringify([n, r, box.width, box.height, innerWidth, innerHeight]);
    if (now === last) return;
    last = now;
    const small = innerHeight <= 660;
    const gap = small ? 9 : 14;
    const edge = small ? 6 : 12;
    const fit = (v, size, room) => Math.max(edge, Math.min(v, room - size - edge));
    spot.classList.toggle('none', !r);
    if (!r) {
      card.style.left = `${fit((innerWidth - box.width) / 2, box.width, innerWidth)}px`;
      card.style.top = `${fit((innerHeight - box.height) / 2, box.height, innerHeight)}px`;
      return;
    }
    const pad = 6;
    Object.assign(spot.style, { left: `${r.left - pad}px`, top: `${r.top - pad}px`, width: `${r.width + 2 * pad}px`, height: `${r.height + 2 * pad}px` });
    const below = innerHeight - r.bottom;
    const top = below >= box.height + gap + edge || below > r.top ? r.bottom + gap : r.top - gap - box.height;
    card.style.top = `${fit(top, box.height, innerHeight)}px`;
    card.style.left = `${fit(r.left + r.width / 2 - box.width / 2, box.width, innerWidth)}px`;
  };

  const go = (to) => {
    n = to;
    const s = steps[n];
    const final = n === steps.length - 1;
    s.show?.();
    mount(card,
      h('div', { class: 'row spread' }, h('span', { class: 'sub' }, t('guideStep', { n: n + 1, m: steps.length })),
        !final && h('button', { class: 'btn quiet small-btn', type: 'button', onclick: () => dialog.close() }, t('guideSkip'))),
      h('h2', { id: 'guide-title', tabindex: '-1' }, t(s.title)),
      h('p', { id: 'guide-text' }, t(s.text, s.fill)),
      h('div', { class: 'row spread' },
        n > 0 ? h('button', { class: 'btn', type: 'button', onclick: () => go(n - 1) }, t('back')) : h('span'),
        h('button', { class: 'btn primary', type: 'button', onclick: () => (final ? dialog.close() : go(n + 1)) }, t(final ? 'guideDone' : 'next'))));
    target()?.scrollIntoView({ block: 'center' });
    place();
    card.querySelector('h2').focus({ preventScroll: true }); // so that a screen reader starts with the new step
  };

  document.body.append(dialog);
  dialog.showModal();
  go(0);
  const timer = setInterval(place, 100);
  addEventListener('resize', place);
  dialog.addEventListener('close', () => {
    clearInterval(timer);
    removeEventListener('resize', place);
    dialog.remove();
    open = false;
    done();
  });
}

// firstGuide starts the tour once on this device. A browser that refuses to
// remember that never gets the tour by itself, or it would come back each time.
export function firstGuide(who, start) {
  if (store('guide.' + who)) return;
  store('guide.' + who, '1');
  if (store('guide.' + who)) start();
}
