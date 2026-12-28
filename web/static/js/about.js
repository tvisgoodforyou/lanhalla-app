// About Lanhalla: who made it, and a link to say thanks.
import { h, icon, t } from './common.js';

// A plain link: nothing is loaded from there before a tap.
const COFFEE = 'https://buymeacoffee.com/tvisgood4you';

export function aboutView(version) {
  return h('div', { class: 'about stack gap' },
    h('div', { class: 'stack' }, h('h2', {}, 'Lanhalla'), h('p', {}, t('aboutText')),
      h('div', { class: 'sub' }, t('aboutLicence')), version && h('div', { class: 'sub' }, t('aboutVersion', { x: version }))),
    h('div', { class: 'stack' }, h('div', { class: 'sub' }, t('aboutMaker')), h('div', { class: 'maker', role: 'img', 'aria-label': 'tvisgood4you' })),
    h('div', { class: 'stack' },
      h('a', { class: 'btn coffee', 'data-k': 'coffee', href: COFFEE, target: '_blank', rel: 'noopener noreferrer' }, icon('coffee'), 'Buy me a coffee'),
      h('div', { class: 'sub' }, t('aboutCoffeeHint'))));
}
