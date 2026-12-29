// The games of the LAN party: adding, renaming, hiding and deleting. Every
// change is saved at once. The wizard and the settings show the same list.
import { api, dialog, h, icon, t } from './common.js';

const IDEAS = [['Rocket League', 'solo'], ['Counter-Strike 2', 'team'], ['Age of Empires II', 'team'], ['EA Sports FC', 'solo'], ['Mario Kart', 'solo']];
const same = (a, b) => a.trim().toLowerCase() === b.trim().toLowerCase();
const modes = (value, attrs) => h('select', attrs, ['solo', 'team'].map((m) => h('option', { value: m, selected: m === value }, t(m))));

const typed = { name: '', mode: 'solo' }; // what is typed for a new game stays while the list changes

// gamesView draws the list. tools are the state S, act, ask and errorBox of the
// management page.
export function gamesView({ S, act, ask, errorBox, clearError }, ideas) {
  const url = (g) => '/api/admin/games/' + g.id;
  const count = (g) => ({ matches: S.matches.filter((m) => m.gameId === g.id).length, tournaments: S.tournaments.filter((x) => x.gameId === g.id).length, trials: S.gameTrials?.[g.id] || 0 });
  const usage = (n) => [n.matches && t(n.matches === 1 ? 'gameMatch' : 'gameMatches', { n: n.matches }), n.tournaments && t(n.tournaments === 1 ? 'gameTour' : 'gameTours', { n: n.tournaments }), n.trials && t(n.trials === 1 ? 'gameTrial' : 'gameTrials', { n: n.trials })].filter(Boolean).join(', ');
  const hasServer = (g) => S.servers?.some((s) => s.gameId === g.id);
  const add = (name, mode) => act(() => api('POST', '/api/admin/games', { name, mode }));
  const save = (g, change) => act(() => api('PUT', url(g), { name: g.name, mode: g.mode, hidden: g.hidden, ...change }));
  const cancel = (d) => h('button', { class: 'btn', type: 'button', onclick: () => d().close() }, t('cancel'));

  const edit = (g) => {
    clearError();
    const used = count(g).matches + count(g).tournaments > 0;
    const name = h('input', { id: 'g-name', maxlength: '32', required: true, autocomplete: 'off', value: g.name });
    const mode = modes(g.mode, { id: 'g-mode', disabled: used });
    const d = dialog(t('change'), h('form', { class: 'stack gap', onsubmit: async (e) => {
      e.preventDefault();
      if (await save(g, { name: name.value, mode: mode.value })) d.close();
    } }, h('h2', {}, t('gameEdit')),
    h('div', { class: 'stack' }, h('label', { for: 'g-name' }, t('gameName')), name),
    h('div', { class: 'stack' }, h('label', { for: 'g-mode' }, t('mode')), mode, used && h('div', { class: 'sub' }, t('gameModeFixed'))),
    errorBox(),
    h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'gsave' }, t('save')), cancel(() => d))));
    name.select();
  };

  const remove = async (g) => {
    clearError();
    const n = count(g);
    if (!usage(n)) {
      if (await ask([t('gameDeleteSure', { x: g.name }), hasServer(g) && t('serversGoToo')].filter(Boolean).join(' '))) act(() => api('DELETE', url(g), n));
      return;
    }
    const run = async (fn) => { if (await fn()) d.close(); };
    const d = dialog(t('gameDelete', { x: g.name }), h('h2', { class: 'wrap' }, t('gameDelete', { x: g.name })), h('p', {}, t('gameHas', { x: usage(n) })),
      !g.hidden && h('div', { class: 'stack' }, h('div', { class: 'sub' }, t('gameHideHint')), h('div', {}, h('button', { class: 'btn primary', 'data-k': 'ghide', onclick: () => run(() => save(g, { hidden: true })) }, t('gameHide')))),
      S.owner ? h('div', { class: 'stack' }, h('div', { class: 'sub' }, t('gameEraseHint', { x: usage(n) }), hasServer(g) && ` ${t('serversGoToo')}`), h('div', {}, h('button', { class: 'btn danger', 'data-k': 'gerase', onclick: () => run(() => act(() => api('DELETE', url(g), n))) }, t('gameErase'))))
        : h('div', { class: 'sub' }, t('gameEraseOwner')),
      errorBox(), h('div', { class: 'row' }, cancel(() => d)));
  };

  const list = S.games.length > 0 && h('ul', { class: 'plain-list' }, S.games.map((g) => h('li', {},
    h('div', { class: 'grow' }, g.name, h('div', { class: 'sub' }, [t(g.mode), usage(count(g)), g.hidden && t('gameHidden')].filter(Boolean).join(', '))),
    g.hidden && h('button', { class: 'btn small-btn', 'data-k': 'gshow' + g.id, 'aria-label': `${t('gameShow')}: ${g.name}`, onclick: () => save(g, { hidden: false }) }, t('gameShow')),
    h('button', { class: 'btn small-btn', 'data-k': 'gedit' + g.id, 'aria-label': `${t('change')}: ${g.name}`, onclick: () => edit(g) }, t('change')),
    h('button', { class: 'btn quiet square', 'data-k': 'gdel' + g.id, 'aria-label': `${t('remove')}: ${g.name}`, title: t('remove'), onclick: () => remove(g) }, icon('trash')))));
  const left = ideas ? IDEAS.filter(([name]) => !S.games.some((g) => same(g.name, name))) : [];
  return [
    list,
    left.length > 0 && h('div', { class: 'stack' }, S.games.length > 0 && h('strong', {}, t('gameIdeas')), h('div', { class: 'games' }, left.map(([name, mode], i) =>
      h('button', { class: 'game', type: 'button', 'data-k': 'idea' + i, onclick: () => add(name, mode) }, h('strong', {}, name), h('span', {}, t(mode)))))),
    h('form', { class: 'row end', onsubmit: async (e) => {
      e.preventDefault();
      if (typed.name.trim() && await add(typed.name, typed.mode)) {
        typed.name = '';
        const input = document.getElementById('f-new');
        if (input) input.value = '';
      }
    } },
    h('div', { class: 'stack field' }, h('label', { for: 'f-new' }, t('addGame')), h('input', { id: 'f-new', 'data-k': 'f-new', maxlength: '32', autocomplete: 'off', value: typed.name, oninput: (e) => { typed.name = e.target.value; } })),
    h('div', { class: 'stack field' }, h('label', { for: 'f-mode' }, t('mode')), modes(typed.mode, { id: 'f-mode', 'data-k': 'f-mode', onchange: (e) => { typed.mode = e.target.value; } })),
    h('button', { class: 'btn', 'data-k': 'gadd' }, t('add'))),
  ];
}
