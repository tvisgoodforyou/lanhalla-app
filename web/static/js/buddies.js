// Buddies: players who said yes to each other. They are part of the chat, which
// keeps the list and the screens.
import { api, h, icon, t } from './common.js';
import { statusLine, statusShort } from './status.js';

export function createBuddies({ act, ask, chatWith, isBlocked, list, manage, nameOf, personFace, personOf, refresh, statusOf }) {
  const set = (id, on) => act(async () => {
    await api('PUT', `/api/buddies/${id}`, { on });
    await refresh();
  });
  async function end(id) {
    if (await ask(t('buddyEndSure', { x: nameOf(id) }))) set(id, false);
  }
  const small = (key, fn, cls = '') => (id) => h('button', { class: `btn small-btn ${cls}`, 'data-k': key + id, 'aria-label': `${t(key)}: ${nameOf(id)}`, onclick: () => fn(id) }, t(key));
  const yes = small('buddyYes', (id) => set(id, true), 'primary');
  const no = small('buddyNo', (id) => set(id, false));
  const row = (buttons, line) => (id) => h('li', { class: 'chat-row buddy-row' }, personFace(id),
    h('span', { class: 'grow' }, h('strong', { class: 'wrap' }, nameOf(id)), line ? h('span', { class: 'sub' }, t(line)) : statusLine(statusOf(id))),
    h('span', { class: 'row' }, buttons.map((b) => b(id))));
  const requestRow = row([yes, no], 'buddyAsks');

  // strip stands above the chats: one tap opens the chat with a buddy.
  function strip() {
    if (!list().buddies || !list().people.length) return null;
    const { buddies, requests } = list().buddies;
    return h('section', { class: 'stack' },
      h('div', { class: 'row spread' }, h('h2', {}, t('buddies')), h('button', { class: 'btn small-btn', 'data-k': 'buddies', onclick: manage }, icon(buddies.length ? 'players' : 'plus'), t(buddies.length ? 'buddyManage' : 'buddyFind'))),
      requests.length > 0 && h('ul', { class: 'chat-rows' }, requests.map(requestRow)),
      buddies.length > 0 && h('ul', { class: 'buddy-strip' }, buddies.map((id) => h('li', {},
        h('button', { 'data-k': 'buddy' + id, 'aria-label': t('buddyMessage', { x: nameOf(id) }), onclick: () => chatWith(id) },
          personFace(id), h('strong', { class: 'chat-cut' }, personOf(id).name), statusOf(id) && h('span', { class: 'sub chat-cut' }, statusShort(statusOf(id))))))));
  }

  // page lists everyone, with what you can do.
  function page() {
    const { people, buddies: { buddies, asked, requests } } = list();
    const known = new Set([...buddies, ...asked, ...requests]);
    const others = people.map((p) => p.id).filter((id) => !known.has(id) && !isBlocked(id));
    const part = (title, ids, line) => ids.length > 0 && h('section', { class: 'stack' }, h('h2', {}, t(title)), h('ul', { class: 'chat-rows' }, ids.map(line)));
    return [h('p', { class: 'sub' }, t('buddyHint')),
      part('buddyRequests', requests, requestRow),
      part('buddyMine', buddies, row([small('buddyEnd', end)])),
      part('buddyAsked', asked, row([small('buddyTakeBack', (id) => set(id, false))])),
      part('buddyOthers', others, row([small('buddyAsk', (id) => set(id, true), 'primary')]))];
  }

  // button is for the options of a chat with one player.
  function button(id) {
    if (!list().buddies || isBlocked(id) || personOf(id).deleted) return null;
    const { buddies, asked, requests } = list().buddies;
    if (requests.includes(id)) return h('div', { class: 'row' }, h('span', { class: 'grow' }, `${nameOf(id)} ${t('buddyAsks')}`), yes(id), no(id));
    const [key, fn] = buddies.includes(id) ? ['buddyEndLong', () => end(id)] : asked.includes(id) ? ['buddyTakeBackLong', () => set(id, false)] : ['buddyAskLong', () => set(id, true)];
    return h('button', { class: 'btn', 'data-k': 'buddybtn', onclick: fn }, t(key));
  }

  return { strip, page, button };
}
