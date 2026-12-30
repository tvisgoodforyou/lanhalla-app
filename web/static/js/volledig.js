// Full screen on a phone: Lanhalla without the address bar of the browser.
import { h, store, t } from './common.js';

const phone = matchMedia('(pointer: coarse)').matches;
const installed = navigator.standalone === true || matchMedia('(display-mode: standalone)').matches;
// An iPhone only does this from the Home Screen. The property is there on
// iPhone and iPad alone, once a computer is left out.
const apple = phone && navigator.standalone === false;
const able = phone && !installed && !apple && document.fullscreenEnabled;
const wanted = () => store('full') !== 'off';

// A browser refuses this without a tap. It can refuse anyway: then the page
// simply stays as it is.
const enter = () => document.documentElement.requestFullscreen().catch(() => {});

// In full screen the keyboard of Android lies over the page, and the browser
// does not tell. Leaving when the keyboard already opens is too late: a real
// phone still hid the text. So a page with a text field is never in full screen.
const TEXT = 'textarea, input:not([type=checkbox], [type=radio], [type=file], [type=range], [type=color])';
const canType = () => [...document.querySelectorAll(TEXT)].some((el) => el.getClientRects().length);

let leaving = false;
async function leaveToType() {
  if (leaving || document.fullscreenElement !== document.documentElement || !canType()) return;
  leaving = true;
  // A field can get the focus the moment it appears. Then the keyboard waits
  // until the page has its normal size again.
  const field = document.activeElement?.matches(TEXT) && document.activeElement;
  if (field) field.blur();
  await document.exitFullscreen().catch(() => {});
  if (field) {
    await new Promise((resolve) => { setTimeout(resolve, 400); });
    if (field.isConnected && document.activeElement === document.body) field.focus();
  }
  leaving = false;
}

// fullOnTap goes to full screen with the first tap. The back button of the
// phone leaves it, and the next tap returns to it. This listens last, because
// one tap allows one thing: a button that opens the camera goes first.
export function fullOnTap() {
  if (!able) return;
  document.addEventListener('click', (e) => {
    if (wanted() && !leaving && !document.fullscreenElement && !canType() && !e.target.closest('input, select, textarea, label, a')) enter();
  });
  document.addEventListener('focusin', leaveToType);
  document.addEventListener('fullscreenchange', leaveToType); // the field was faster
  new MutationObserver(leaveToType).observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ['hidden', 'open'] });
}

const steps = () => h('ol', { class: 'how' }, h('li', {}, t('pushIphone1')), h('li', {}, t('pushIphone2')));
// A temporary address is gone tomorrow, so it is not worth an icon.
const canKeep = () => apple && !location.hostname.endsWith('.trycloudflare.com');

// fullCard tells it once on an iPhone, until someone closes it.
export function fullCard(redraw) {
  if (!canKeep() || store('fullcard') === 'off') return null;
  return h('section', { class: 'card stack' }, h('h2', {}, t('full')), h('p', {}, t('fullIphone')), steps(),
    h('button', { class: 'btn', 'data-k': 'fullcard', onclick: () => { store('fullcard', 'off'); redraw(); } }, t('fullClose')));
}

// fullChoice is the part of the profile about full screen.
export function fullChoice() {
  if (canKeep()) return h('section', { class: 'stack' }, h('h2', {}, t('full')), h('p', {}, t('fullIphone')), steps());
  if (!able) return null;
  return h('section', { class: 'stack' }, h('h2', {}, t('full')),
    h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': 'full', checked: wanted(), onchange: (e) => {
      store('full', e.target.checked ? 'on' : 'off');
    } }), t('fullOn')),
    h('p', { class: 'sub' }, t('fullHint')));
}
