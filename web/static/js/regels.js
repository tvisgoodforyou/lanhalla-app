// The house rules: what people may put in Lanhalla, and how to report something.
import { h, t } from './common.js';

export function rulesView() {
  return h('div', { class: 'stack gap' },
    h('div', { class: 'stack' }, h('p', {}, t('rulesFor')), h('ul', { class: 'how' }, ['rule1', 'rule2', 'rule3', 'rule4', 'rule5'].map((k) => h('li', {}, t(k))))),
    h('div', { class: 'stack' }, h('h2', {}, t('rulesReport')), h('p', {}, t('rulesReportHow'))),
    h('div', { class: 'sub' }, t('rulesWho')));
}
