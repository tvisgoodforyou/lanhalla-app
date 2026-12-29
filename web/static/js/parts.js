// The parts that an organisation can turn off. The names are those of parts.go.
import { api, h, icon, t } from './common.js';

// [name, title, one line of help]
const PARTS = [['tournaments', 'tournaments', 'partTournaments'], ['chat', 'tabChat', 'partChat'], ['buddies', 'buddies', 'partBuddies'], ['album', 'album', 'albumHint'], ['wheel', 'tabWheel', 'wheelHint'], ['nextgame', 'nextgame', 'nextgameHint'], ['food', 'tabFood', 'foodHint'], ['costs', 'costs', 'costsHint'], ['bingo', 'bingo', 'bingoHint'], ['guesses', 'guesses', 'guessesHint'], ['quiz', 'quiz', 'quizHint'], ['eggs', 'eggs', 'partEggs'], ['awards', 'tabAwards', 'partAwards'], ['shame', 'shame', 'partShame'], ['fame', 'fame', 'fameHint'], ['push', 'push', 'partPush'], ['servers', 'servers', 'serversHint'], ['music', 'music', 'musicHint'], ['trials', 'trials', 'trialsHint'], ['recap', 'recap', 'recapHint']];
// A page with more than one part is there as long as one of them is on.
const PAGES = { honours: ['awards', 'shame'] };

export const partOn = (org, name) => (PAGES[name] || [name]).some((x) => !org.off.includes(x));
// onlyOn drops the menu lines of parts that are off. A line starts with its name.
export const onlyOn = (org, lines) => lines.filter(([name]) => partOn(org, name));

// heavyNote warns at what is too much for the Raspberry Pi that Lanhalla runs on.
export const heavyNote = (machine, name) => machine.heavy.includes(name) && h('div', { class: 'sub' }, t('machineHeavy', { x: machine.model }));

// The same groups are on every list of parts, so that a long list stays clear.
// What is in none of them comes last, under the last title.
const GROUPS = [
  ['groupPlay', ['tournaments', 'nextgame', 'servers', 'trials', 'guesses']],
  ['groupTogether', ['chat', 'buddies', 'album', 'food', 'costs', 'music', 'push']],
  ['groupFun', ['wheel', 'quiz', 'bingo', 'eggs']],
  ['groupBack', ['honours', 'awards', 'shame', 'recap', 'fame']],
  ['groupYou', []],
];
// inGroups gives [title, lines] for each group that has lines.
export const inGroups = (lines) => {
  const of = (name) => (GROUPS.find(([, names]) => names.includes(name)) || GROUPS.at(-1))[0];
  return GROUPS.map(([title]) => [title, lines.filter(([name]) => of(name) === title)]).filter(([, list]) => list.length);
};

export function partsView(org, act, machine) {
  const flip = (name) => act(() => api('PUT', '/api/admin/parts', { off: partOn(org, name) ? [...org.off, name] : org.off.filter((x) => x !== name) }));
  return [h('h2', {}, t('parts')), h('div', { class: 'sub' }, t('partsHint')),
    inGroups(PARTS).map(([group, list]) => [h('h3', { class: 'group-title' }, t(group)), h('ul', { class: 'plain-list' }, list.map(([name, title, hint]) => h('li', {}, icon(name),
      h('div', { class: 'grow' }, t(title), h('div', { class: 'sub' }, t(hint)), heavyNote(machine, name)),
      h('button', { class: 'switch', type: 'button', role: 'switch', 'data-k': 'part' + name, 'aria-checked': String(partOn(org, name)), 'aria-label': t(title), onclick: () => flip(name) }))))])];
}
