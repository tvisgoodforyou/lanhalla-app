// The parts that an organisation can turn off. The names are those of parts.go.
import { api, h, icon, t } from './common.js';

// [name, title, one line of help]
const PARTS = [['tournaments', 'tournaments', 'partTournaments'], ['chat', 'tabChat', 'partChat'], ['album', 'album', 'albumHint'], ['wheel', 'tabWheel', 'wheelHint'], ['food', 'tabFood', 'foodHint'], ['costs', 'costs', 'costsHint'], ['fame', 'fame', 'fameHint'], ['bingo', 'bingo', 'bingoHint'], ['eggs', 'eggs', 'partEggs']];

export const partOn = (org, name) => !org.off.includes(name);
// onlyOn drops the menu lines of parts that are off. A line starts with its name.
export const onlyOn = (org, lines) => lines.filter(([name]) => partOn(org, name));

export function partsView(org, act) {
  const flip = (name) => act(() => api('PUT', '/api/admin/parts', { off: partOn(org, name) ? [...org.off, name] : org.off.filter((x) => x !== name) }));
  return [h('h2', {}, t('parts')), h('div', { class: 'sub' }, t('partsHint')),
    h('ul', { class: 'plain-list' }, PARTS.map(([name, title, hint]) => h('li', {}, icon(name),
      h('div', { class: 'grow' }, t(title), h('div', { class: 'sub' }, t(hint))),
      h('button', { class: 'switch', type: 'button', role: 'switch', 'data-k': 'part' + name, 'aria-checked': String(partOn(org, name)), 'aria-label': t(title), onclick: () => flip(name) }))))];
}
