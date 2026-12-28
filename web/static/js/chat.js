// Chat between players: one-to-one and in groups.
import { api, dialog, errorText, face, getLang, getLocale, h, icon, mount, playerName, shrink, t } from './common.js';
import { createBuddies } from './buddies.js';
import { statusFace, statusLine, statusText } from './status.js';
import { EMOJI, QUICK } from './emoji.js';
import { canRecord, MAX_SECONDS, record, seconds, stopPlaying, voicePlayer } from './spraak.js';

const MAX_SIDE = 1600;
const desktop = matchMedia('(hover: hover) and (pointer: fine)');
const fmt = (o, d) => new Intl.DateTimeFormat(getLocale(), o).format(d);
const clock = (s) => fmt({ hour: '2-digit', minute: '2-digit' }, new Date(s));
const dayKey = (s) => new Date(s).toDateString();
function dayName(s) {
  const d = new Date(s);
  if (d.toDateString() === new Date().toDateString()) return t('chatToday');
  return fmt({ weekday: 'long', day: 'numeric', month: 'long' }, d);
}

// createChat makes the chat once. It keeps its own elements, so that a refresh
// of the page never wipes out what someone is typing.
export function createChat(onUnread) {
  const el = h('div', { class: 'chat' });
  const self = { el, player: 0, login, refresh, online };
  let list = null; // chats, people and blocked players
  let open = null; // the chat on screen: { id, chat, messages, more, ... }
  let view = 'list'; // list, new, group, buddies, chat or info
  let offline = false;
  let error = '';
  const drafts = new Map();

  function login(player) {
    self.player = player;
    list = open = null;
    view = 'list';
    error = '';
    dropVoice();
    stopPlaying();
    voices.clear();
    drafts.clear();
    setOpen();
    onUnread(0);
    mount(el);
    if (player) refresh();
  }

  function online(on) {
    offline = !on;
    const box = el.querySelector('.chat-offline');
    if (box) box.hidden = on;
  }

  // Only one refresh runs at a time; news in the meantime gives one more.
  let running = false;
  let again = false;
  async function refresh() {
    if (!self.player) return;
    if (running) { again = true; return; }
    running = true;
    do {
      again = false;
      try {
        await load();
      } catch (e) {
        if (e.status !== 401 && e.status !== 0) fail(e);
      }
    } while (again);
    running = false;
  }

  async function load() {
    const who = self.player;
    const fresh = await api('GET', '/api/chats');
    if (who !== self.player) return;
    const changed = JSON.stringify(fresh) !== JSON.stringify(list);
    const alone = list && !list.people.length; // nothing typed yet, so it may be drawn again
    list = fresh;
    onUnread(list.chats.reduce((n, c) => n + c.unread, 0) + (list.buddies?.requests.length || 0));
    if (open) await loadChat();
    if (changed && (view === 'list' || view === 'buddies' || (view === 'info' && open.chat?.kind === 'direct') || !el.firstChild || (alone && (view === 'new' || view === 'group')))) draw();
  }

  async function loadChat() {
    const o = open;
    try {
      const r = await api('GET', `/api/chats/${o.id}${o.messages?.length ? `?from=${o.messages[0].id}` : ''}`);
      if (o !== open) return;
      const members = JSON.stringify([o.chat?.name, o.chat?.ownerId, o.chat?.members.map((m) => m.id)]);
      Object.assign(o, r);
      if (view === 'chat') drawMessages();
      if (view === 'info' && members !== JSON.stringify([o.chat.name, o.chat.ownerId, o.chat.members.map((m) => m.id)])) draw();
      markRead();
    } catch (e) {
      if (e.status !== 404 || o !== open) throw e;
      leaveTo('list'); // removed from the group, or the other person is gone
      fail(e);
    }
  }

  function markRead() {
    const last = open?.messages?.at(-1);
    if (!last || view !== 'chat' || document.visibilityState !== 'visible' || !el.isConnected) return;
    const mine = open.chat.members.find((m) => m.id === self.player);
    if (mine && last.id > mine.readId) api('POST', `/api/chats/${open.id}/read`, { id: last.id }).catch(() => {});
  }
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') refresh(); });

  function fail(e) {
    error = typeof e === 'string' ? e : errorText(e);
    const box = el.querySelector('.chat-error');
    if (box) box.textContent = error;
  }
  async function act(fn) {
    fail('');
    try {
      await fn();
      return true;
    } catch (e) {
      fail(e);
      return false;
    }
  }

  // ---------- moving around ----------

  // The back button of the phone goes one screen back instead of leaving.
  const parent = { new: 'list', group: 'list', buddies: 'list', chat: 'list', info: 'chat' };
  function go(to) {
    view = to;
    history.pushState({ chat: to }, '');
    error = '';
    draw();
  }
  const back = () => history.back();
  addEventListener('popstate', () => { if (parent[view] && self.player) leaveTo(parent[view]); });
  function leaveTo(to) {
    view = to;
    error = '';
    if (to === 'list') open = null;
    draw();
    refresh();
  }
  function setOpen() { document.body.classList.toggle('chat-open', view !== 'list'); }

  async function openChat(id) {
    const from = view;
    open = { id, reply: null, edit: null, file: null };
    view = 'chat';
    if (parent[from] === 'list' && from !== 'chat') history.replaceState({ chat: 'chat' }, '');
    else history.pushState({ chat: 'chat' }, '');
    error = '';
    draw();
    await act(loadChat);
  }

  const personOf = (id) => [list.me, ...list.people].find((p) => p.id === id) || { deleted: true };
  const nameOf = (id) => (id === self.player ? t('chatYou')
    : playerName(personOf(id)));
  const other = (c) => c.members.find((m) => m.id !== self.player);
  const title = (c) => (c.kind === 'group' ? c.name : other(c) ? nameOf(other(c).id) : t('deletedPlayer'));
  const statusOf = (id) => list.statuses[id];
  const isBlocked = (id) => list.blocked.includes(id);

  function noteText(m) {
    const [x, y] = [nameOf(m.playerId), m.aboutId ? nameOf(m.aboutId) : m.text];
    return t({ created: 'chatNoteCreated', added: 'chatNoteAdded', removed: 'chatNoteRemoved', left: 'chatNoteLeft', renamed: 'chatNoteRenamed' }[m.kind], { x, y });
  }
  function shortText(m) {
    if (m.kind && m.kind !== 'message') return noteText(m);
    if (m.deleted) return t('chatDeleted');
    const file = m.file && (m.voice || m.file.seconds ? t('voice') : m.gif || m.file.gif ? 'GIF' : t('chatPhoto'));
    return [file, m.text].filter(Boolean).join(': ');
  }

  // ---------- screens ----------

  function draw() {
    if (view === 'buddies' && list && !list.buddies) view = 'list'; // it was just turned off
    dropVoice();
    stopPlaying();
    setOpen();
    if (!list) return;
    const screen = { list: listView, new: newView, group: groupView, buddies: buddiesView, chat: chatView, info: infoView }[view];
    mount(el, screen(), h('p', { class: 'notice chat-offline', role: 'status', hidden: !offline }, t('offline')));
    if (view === 'chat') drawMessages(true);
  }
  const errorBox = () => h('p', { class: 'error chat-error', role: 'alert' }, error);
  const personFace = (id) => statusFace(personOf(id), statusOf(id), 'chat-face');
  const chatFace = (c) => (c.kind === 'direct' && other(c) ? personFace(other(c).id) : face(c.kind === 'group' ? { name: c.name } : {}, 'chat-face'));
  const head = (name, ...extra) => h('header', { class: 'chat-head' },
    h('button', { class: 'chat-icon', 'data-k': 'back', 'aria-label': t('chatBack'), onclick: back }, icon('back')), h('div', { class: 'grow' }, name), extra);

  function listView() {
    return h('div', { class: 'chat-list' }, errorBox(), buddies.strip(),
      h('div', { class: 'stack' }, h('button', { class: 'btn primary', 'data-k': 'new', onclick: () => go('new') }, t('chatNew')),
        h('button', { class: 'btn', 'data-k': 'group', onclick: () => go('group') }, icon('players'), t('chatNewGroup'))),
      list.chats.length ? h('ul', { class: 'chat-rows' }, list.chats.map((c) => h('li', {},
        h('button', { class: 'chat-row', 'data-k': 'chat' + c.id, onclick: () => openChat(c.id) }, chatFace(c),
          h('span', { class: 'grow' }, h('strong', { class: 'chat-cut' }, title(c)), h('span', { class: 'chat-cut sub' }, c.last ? lastLine(c) : '')),
          h('span', { class: 'chat-side' }, c.last && h('span', { class: 'small' }, dayKey(c.last.created) === new Date().toDateString() ? clock(c.last.created) : fmt({ weekday: 'short' }, new Date(c.last.created))),
            c.unread > 0 && h('span', { class: 'badge', 'aria-label': `${t('chatUnread')}: ${c.unread}` }, String(c.unread)))))))
        : h('p', { class: 'sub' }, t('chatNone')),
      list.secure && h('p', { class: 'small sub wrap' }, t('voiceHttps'), ' ', h('a', { href: list.secure }, list.secure)),
      h('p', { class: 'small sub' }, t('chatWhoReads')));
  }
  function lastLine(c) {
    const who = c.last.kind === 'message' && (c.last.playerId === self.player || c.kind === 'group') ? nameOf(c.last.playerId) + ': ' : '';
    return who + shortText(c.last);
  }

  const chatWith = (id) => act(async () => openChat((await api('POST', '/api/chats/direct', { player: id })).id));
  const buddies = createBuddies({ act, ask, chatWith, isBlocked, nameOf, personFace, personOf, refresh, statusOf, list: () => list, manage: () => go('buddies') });

  function peopleChecks(people, picked) {
    return h('fieldset', {}, h('legend', {}, t('chatWho')), people.map((p) => h('label', { class: 'check' },
      h('input', { type: 'checkbox', onchange: (e) => { if (e.target.checked) picked.add(p.id); else picked.delete(p.id); } }), playerName(p))));
  }

  const reachable = () => list.people.filter((p) => !isBlocked(p.id));

  const buddiesView = () => [head(h('h2', {}, t('buddies'))), h('div', { class: 'chat-page' }, errorBox(), buddies.page())];

  function newView() {
    const people = reachable();
    return [head(h('h2', {}, t('chatNew'))), h('div', { class: 'chat-page' }, errorBox(),
      people.length ? h('ul', { class: 'chat-rows' }, people.map((p) => h('li', {}, h('button', {
        class: 'chat-row', onclick: () => chatWith(p.id),
      }, personFace(p.id), h('span', { class: 'grow' }, h('strong', { class: 'chat-cut' }, playerName(p)), statusLine(statusOf(p.id))))))) : h('p', { class: 'notice' }, t('chatNobody')),
      list.blocked.length > 0 && h('section', { class: 'stack' }, h('h2', {}, t('chatBlocked')), list.blocked.map((id) =>
        h('div', { class: 'row spread' }, nameOf(id), h('button', { class: 'btn small-btn', onclick: () => block(id, false) }, t('chatUnblock'))))))];
  }

  function groupView() {
    const picked = new Set();
    const people = reachable();
    const name = h('input', { id: 'group-name', maxlength: '40', required: true, autocomplete: 'off' });
    const checks = peopleChecks(people, picked);
    const everyone = () => checks.querySelectorAll('input').forEach((x) => { if (!x.checked) x.click(); });
    return [head(h('h2', {}, t('chatNewGroup'))), h('div', { class: 'chat-page' }, errorBox(), people.length
      ? h('form', { class: 'stack', onsubmit: (e) => {
        e.preventDefault();
        act(async () => openChat((await api('POST', '/api/chats/group', { name: name.value, players: [...picked] })).id));
      } }, h('p', { class: 'sub' }, t('chatGroupHint')), h('label', { for: 'group-name' }, t('chatGroupName')), name, checks,
      h('button', { type: 'button', class: 'btn', onclick: everyone }, t('chatEveryone')), h('button', { class: 'btn primary' }, t('chatMakeGroup')))
      : h('p', { class: 'notice' }, t('chatNobody')))];
  }

  async function block(id, on) {
    if (on && !(await ask(t('chatBlockSure', { x: nameOf(id) })))) return;
    if (await act(() => api('PUT', `/api/blocks/${id}`, { on }))) {
      list.blocked = on ? [...list.blocked, id] : list.blocked.filter((x) => x !== id);
      if (view === 'chat' && open?.chat) drawComposer();
      else draw();
    }
  }

  function infoView() {
    const c = open.chat;
    const url = `/api/chats/${c.id}`;
    if (c.kind === 'direct') {
      const o = other(c);
      return [head(h('h2', {}, title(c))), h('div', { class: 'chat-page' }, errorBox(), o && buddies.button(o.id), o && blockButton(o.id))];
    }
    const boss = c.ownerId === self.player;
    const picked = new Set();
    const name = h('input', { id: 'rename', value: c.name, maxlength: '40', required: true, autocomplete: 'off' });
    const others = list.people.filter((p) => !isBlocked(p.id) && !c.members.some((m) => m.id === p.id));
    return [head(h('h2', {}, c.name)), h('div', { class: 'chat-page' }, errorBox(),
      boss && h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); act(() => api('PUT', url + '/name', { name: name.value })); } },
        h('label', { for: 'rename' }, t('chatGroupName')), h('div', { class: 'row' }, h('div', { class: 'grow' }, name), h('button', { class: 'btn' }, t('change')))),
      h('section', { class: 'stack' }, h('h2', {}, t('chatMembers')), h('ul', { class: 'chat-rows' }, c.members.map((m) =>
        h('li', { class: 'chat-row' }, personFace(m.id), h('span', { class: 'grow' }, h('strong', { class: 'wrap' }, nameOf(m.id), m.id === c.ownerId && h('span', { class: 'sub' }, t('chatOwner'))), statusLine(statusOf(m.id))),
          boss && m.id !== self.player && h('button', { class: 'btn danger small-btn', 'aria-label': `${t('chatTakeOut')}: ${nameOf(m.id)}`, onclick: async () => {
            if (await ask(t('chatTakeOutSure', { x: nameOf(m.id) }))) act(() => api('DELETE', `${url}/members/${m.id}`));
          } }, t('chatTakeOut')))))),
      boss && others.length > 0 && h('form', { class: 'stack chat-box', onsubmit: (e) => { e.preventDefault(); act(() => api('POST', url + '/members', { players: [...picked] })); } },
        h('h2', {}, t('chatAddPeople')), h('p', { class: 'sub' }, t('chatAddNote')), peopleChecks(others, picked), h('button', { class: 'btn primary' }, t('chatAdd'))),
      h('button', { class: 'btn danger', onclick: async () => {
        if (await ask(t('chatLeaveSure')) && await act(() => api('DELETE', `${url}/members/${self.player}`))) {
          open = null;
          history.go(-2);
          leaveTo('list');
        }
      } }, t('chatLeave')))];
  }
  const blockButton = (id) => (isBlocked(id)
    ? h('button', { class: 'btn', onclick: () => block(id, false) }, t('chatUnblock'))
    : h('button', { class: 'btn danger', onclick: () => block(id, true) }, t('chatBlock', { x: nameOf(id) })));

  // ---------- one chat ----------

  let box = null; // the scrolling messages
  let titleBox = null;
  let composer = null;
  let input = null;
  let nodes = new Map(); // message id -> { key, node }, so that gifs keep playing
  let drawnKey = '';

  function chatView() {
    nodes = new Map();
    drawnKey = '';
    box = h('div', { class: 'chat-messages', role: 'log', 'aria-label': t('chatMessages'), tabindex: '0' });
    // Stay at the last message when the keyboard of the phone comes up.
    let end = true;
    const scroller = box;
    box.addEventListener('scroll', () => { end = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 80; });
    new ResizeObserver(() => { if (end) scroller.scrollTop = scroller.scrollHeight; }).observe(box);
    titleBox = h('button', { class: 'chat-title', 'data-k': 'info', onclick: () => { if (open.chat) go('info'); } });
    composer = h('div', { class: 'chat-composer' });
    input = h('textarea', {
      rows: '1', maxlength: '2000', 'aria-label': t('chatWrite'), placeholder: t('chatWrite'), 'data-k': 'write',
      oninput: grow,
      onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && desktop.matches) { e.preventDefault(); send(); } },
      onpaste: (e) => {
        const f = [...e.clipboardData.files].find((x) => x.type.startsWith('image/'));
        if (f) { e.preventDefault(); attach(f); }
      },
    });
    input.value = drafts.get(open.id) || '';
    const id = open.id;
    input.addEventListener('input', () => { if (!open?.edit) drafts.set(id, input.value); });
    drawComposer();
    return [head(titleBox), box, errorBox(), composer];
  }
  function grow() {
    drawMic();
    input.style.setProperty('height', 'auto');
    input.style.setProperty('height', Math.min(input.scrollHeight + 4, 150) + 'px');
  }

  function drawMessages(fresh) {
    if (!open?.messages || !box) return;
    const { chat, messages, more } = open;
    mount(titleBox, h('strong', { class: 'chat-cut' }, title(chat)),
      h('span', { class: 'small chat-cut' }, chat.kind === 'group' ? chat.members.map((m) => nameOf(m.id)).join(', ') : statusOf(other(chat)?.id) ? statusText(statusOf(other(chat).id)) : t('chatInfo')));
    const readBy = Math.min(...chat.members.filter((m) => m.id !== self.player).map((m) => m.readId));
    const key = JSON.stringify([messages, more, readBy, list.people, getLang()]);
    if (key === drawnKey) return;
    const atEnd = !drawnKey || fresh || box.scrollHeight - box.scrollTop - box.clientHeight < 80;
    const [top, height, first] = [box.scrollTop, box.scrollHeight, open.first];
    // Drawing the composer again could swallow a key press, so only when needed.
    if (!drawnKey && chat.kind === 'direct' && other(chat) && isBlocked(other(chat).id)) drawComposer();
    drawnKey = key;
    const out = [];
    if (more) out.push(h('button', { class: 'btn small-btn chat-older', onclick: older }, t('chatOlder')));
    let day = '';
    let prev = null;
    const kept = new Map();
    for (const m of messages) {
      if (dayKey(m.created) !== day) {
        day = dayKey(m.created);
        out.push(h('div', { class: 'chat-note' }, dayName(m.created)));
        prev = null;
      }
      const seen = m.playerId === self.player && m.id <= readBy;
      const showName = chat.kind === 'group' && m.playerId !== self.player && prev !== m.playerId;
      const k = JSON.stringify([m, seen, showName, nameOf(m.playerId), m.reply && nameOf(m.reply.playerId)]);
      const old = nodes.get(m.id);
      const node = old?.key === k ? old.node : bubble(m, seen, showName);
      kept.set(m.id, { key: k, node });
      out.push(node);
      prev = m.kind === 'message' ? m.playerId : null;
    }
    nodes = kept;
    box.replaceChildren(...out);
    open.first = messages[0]?.id;
    if (atEnd) toEnd();
    else box.scrollTop = first && open.first < first ? top + box.scrollHeight - height : top;
  }
  const toEnd = () => { box.scrollTop = box.scrollHeight; };

  async function older() {
    const o = open;
    await act(async () => {
      const r = await api('GET', `/api/chats/${o.id}?before=${o.messages[0].id}`);
      if (o !== open) return;
      o.messages = [...r.messages, ...o.messages];
      o.more = r.more;
      drawMessages();
    });
  }

  const picture = (f, alt) => h('img', { src: `/api/files/${f.id}`, width: String(f.width), height: String(f.height), alt });

  // The size is known before the picture is there, so that nothing jumps.
  function thumb(f, alt) {
    const img = picture(f, alt);
    img.style.setProperty('width', Math.round(Math.min(f.width, 260, 320 * f.width / f.height)) + 'px');
    return img;
  }

  function bubble(m, seen, showName) {
    if (m.kind !== 'message') return h('div', { class: 'chat-note' }, noteText(m));
    const mine = m.playerId === self.player;
    const counts = new Map();
    for (const r of m.reactions) counts.set(r.emoji, [...(counts.get(r.emoji) || []), r.playerId]);
    const onlyEmoji = !m.file && !m.deleted && !m.reply && /^(?:\p{Extended_Pictographic}|\p{Emoji_Modifier}|\p{Regional_Indicator}|[\u200d\ufe0f\s]|[\u{e0020}-\u{e007f}]){1,14}$/u.test(m.text);
    return h('div', { class: 'chat-line' + (mine ? ' mine' : '') },
      h('div', { class: 'chat-bubble' + (onlyEmoji ? ' only-emoji' : '') },
        showName && h('strong', { class: 'small' }, nameOf(m.playerId)),
        m.reply && quoteBox(m.reply),
        m.file?.seconds && voiceOf(m.file),
        m.file && !m.file.seconds && h('button', { class: 'chat-photo', 'aria-label': t('chatOpenPhoto'), onclick: () => showPhoto(m.file) }, thumb(m.file, m.file.gif ? 'GIF' : t('chatPhoto'))),
        m.deleted ? h('em', {}, t('chatDeleted')) : m.text && h('div', { class: 'chat-text' }, withLinks(m.text)),
        h('div', { class: 'chat-meta' }, m.edited && !m.deleted && t('chatEdited') + ' ', clock(m.created),
          mine && !m.deleted && h('span', { class: seen ? 'seen' : '', role: 'img', 'aria-label': t(seen ? 'chatSeen' : 'chatSent') }, seen ? ' ✓✓' : ' ✓'))),
      !m.deleted && h('button', { class: 'chat-icon chat-more', 'aria-label': t('chatOptions'), onclick: () => options(m) }, icon('more')),
      counts.size > 0 && h('div', { class: 'chat-reactions' }, [...counts].map(([e, ids]) => h('button', {
        'aria-pressed': String(ids.includes(self.player)), title: ids.map(nameOf).join(', '), 'aria-label': `${e} ${ids.map(nameOf).join(', ')}`,
        onclick: () => react(m, ids.includes(self.player) ? '' : e),
      }, e, ids.length > 1 && ' ' + ids.length))));
  }
  // The same player is used again when a message is drawn again, so that it goes
  // on playing.
  const voices = new Map();
  function voiceOf(f) {
    if (!voices.has(f.id)) voices.set(f.id, voicePlayer(`/api/files/${f.id}`, f.seconds, fail));
    return voices.get(f.id);
  }
  const quoteBox = (q) => h('div', { class: 'chat-quote' }, h('strong', {}, nameOf(q.playerId)), h('div', { class: 'chat-cut' }, shortText(q)));

  // Only http and https become a link, and the text around it stays text.
  function withLinks(text) {
    const out = [];
    let at = 0;
    for (const hit of text.matchAll(/https?:\/\/[^\s<>"]+/gi)) {
      const url = hit[0].replace(/[.,!?;:)\]}'’”]+$/, '');
      out.push(text.slice(at, hit.index), h('a', { href: url, target: '_blank', rel: 'noopener noreferrer' }, url));
      at = hit.index + url.length;
    }
    return [...out, text.slice(at)];
  }

  const react = (m, emoji) => act(() => api('PUT', `/api/messages/${m.id}/reaction`, { emoji }));

  // ---------- dialogs ----------

  function ask(question) {
    return new Promise((resolve) => {
      let yes = false;
      const d = dialog(question, h('p', {}, question), h('div', { class: 'row' },
        h('button', { class: 'btn danger', onclick: () => { yes = true; d.close(); } }, t('yes')),
        h('button', { class: 'btn', autofocus: true, onclick: () => d.close() }, t('cancel'))));
      d.addEventListener('close', () => resolve(yes));
    });
  }
  function showPhoto(f) {
    const d = dialog(t('chatPhoto'), picture(f, f.gif ? 'GIF' : t('chatPhoto')), h('button', { class: 'btn', autofocus: true, onclick: () => d.close() }, t('close')));
    d.classList.add('chat-viewer');
  }
  function options(m) {
    const mine = m.playerId === self.player;
    const now = m.reactions.find((r) => r.playerId === self.player)?.emoji;
    const pick = (e) => { d.close(); react(m, e === now ? '' : e); };
    const item = (key, fn, cls = '') => h('button', { class: 'btn ' + cls, onclick: () => { d.close(); fn(); } }, t(key));
    const all = h('div', { hidden: true }, emojiGrid(pick));
    const d = dialog(t('chatOptions'),
      h('div', { class: 'chat-quick' }, QUICK.map((e) => h('button', { class: 'chat-emoji', 'aria-pressed': String(e === now), onclick: () => pick(e) }, e)),
        h('button', { class: 'chat-emoji', 'aria-label': t('chatMoreEmoji'), onclick: () => { all.hidden = !all.hidden; } }, icon('plus'))), all,
      item('chatReply', () => { open.reply = m; open.edit = null; drawComposer(); input.focus(); }),
      mine && !m.file?.seconds && Date.now() - new Date(m.created) < 14 * 60e3 && item('chatEdit', () => {
        Object.assign(open, { edit: m, reply: null, file: null });
        input.value = m.text;
        drawComposer();
        input.focus();
      }),
      mine && item('chatDeleteMessage', async () => { if (await ask(t('chatDeleteSure'))) act(() => api('DELETE', `/api/messages/${m.id}`)); }, 'danger'),
      !mine && item('chatReport', async () => {
        if (await ask(t('chatReportSure')) && await act(() => api('POST', `/api/messages/${m.id}/report`, {}))) dialog(t('chatReport'), h('p', { role: 'status' }, t('chatReported')), h('form', { method: 'dialog' }, h('button', { class: 'btn' }, t('close'))));
      }, 'danger'),
      !mine && list.people.some((p) => p.id === m.playerId) && h('button', { class: 'btn danger', onclick: () => { d.close(); block(m.playerId, true); } }, t('chatBlock', { x: nameOf(m.playerId) })),
      h('button', { class: 'btn', onclick: () => d.close() }, t('close')));
  }
  const emojiGrid = (pick) => h('div', { class: 'chat-emojis' }, EMOJI.map((e) => h('button', { type: 'button', class: 'chat-emoji', onclick: () => pick(e) }, e)));

  // ---------- writing ----------

  function drawComposer() {
    dropVoice();
    const who = open.chat?.kind === 'direct' && other(open.chat);
    if (who && isBlocked(who.id)) {
      return mount(composer, h('div', { class: 'row spread' }, h('span', { class: 'grow' }, t('chatYouBlocked', { x: nameOf(who.id) })),
        h('button', { class: 'btn small-btn', onclick: () => block(who.id, false) }, t('chatUnblock'))));
    }
    const stop = (label, fn) => h('button', { type: 'button', class: 'chat-icon', 'aria-label': label, onclick: fn }, icon('close'));
    const file = h('input', { type: 'file', accept: 'image/*', hidden: true, onchange: () => { if (file.files[0]) attach(file.files[0]); file.value = ''; } });
    mount(composer,
      open.edit && h('div', { class: 'row' }, h('strong', { class: 'grow' }, t('chatEdit')), stop(t('cancel'), () => { open.edit = null; input.value = drafts.get(open.id) || ''; drawComposer(); })),
      open.reply && h('div', { class: 'row' }, h('div', { class: 'grow' }, quoteBox(open.reply)), stop(t('cancel'), () => { open.reply = null; drawComposer(); })),
      open.file && h('div', { class: 'row' }, h('div', { class: 'grow' }, h('img', { class: 'chat-preview', src: open.file.url, alt: t('chatPhoto') })), stop(t('cancel'), () => { dropFile(); drawComposer(); })),
      open.panel && emojiPanel(),
      h('form', { class: 'chat-write', onsubmit: (e) => { e.preventDefault(); send(); } },
        h('button', { type: 'button', class: 'chat-icon', 'data-k': 'smile', 'aria-expanded': String(Boolean(open.panel)), 'aria-label': t('chatEmojiGif'), onclick: () => { open.panel = open.panel ? '' : 'emoji'; drawComposer(); } }, icon('smile')),
        !open.edit && h('button', { type: 'button', class: 'chat-icon', 'data-k': 'file', 'aria-label': t('chatAddPhoto'), onclick: () => file.click() }, icon('photo')), file,
        input, h('button', { class: 'chat-icon chat-send', 'data-k': 'send', 'aria-label': t('chatSend') }, icon('send')),
        h('button', { type: 'button', class: 'chat-icon chat-send chat-mic', 'data-k': 'mic', 'aria-label': t('voiceRecord'), onclick: startVoice }, icon('mic'))));
    grow();
  }

  // ---------- voice messages ----------

  // The microphone takes the place of the send button while there is nothing to send.
  function drawMic() {
    const mic = composer.querySelector('.chat-mic');
    if (!mic) return;
    mic.hidden = !canRecord() || Boolean(input.value.trim() || open?.file || open?.edit);
    mic.previousSibling.hidden = !mic.hidden;
  }

  let voice = null; // the recording that is going on
  function dropVoice() {
    const v = voice;
    voice = null;
    clearInterval(v?.timer);
    v?.rec?.end();
  }
  async function startVoice() {
    if (voice || sending) return;
    dropVoice();
    stopPlaying();
    fail('');
    const o = open;
    const v = voice = { rec: null, timer: 0 };
    const time = h('strong', { role: 'timer' }, seconds(0));
    const state = h('span', { class: 'grow', role: 'status' }, t('voiceWait'));
    const sendIt = h('button', { type: 'button', class: 'chat-icon chat-send', disabled: true, 'aria-label': t('chatSend'), onclick: () => sendVoice(o, v) }, icon('send'));
    mount(composer, open.reply && quoteBox(open.reply), h('div', { class: 'chat-write chat-recording' },
      h('button', { type: 'button', class: 'chat-icon', 'aria-label': t('voiceDrop'), onclick: () => { drawComposer(); input.focus(); } }, icon('trash')), time, state, sendIt));
    try {
      const rec = await record(() => {
        clearInterval(v.timer);
        composer.classList.remove('live');
        if (voice === v) state.textContent = t('voiceReady');
      });
      if (voice !== v) return rec.end(); // the player went on to something else
      v.rec = rec;
      composer.classList.add('live');
      state.textContent = t('voiceBusy', { x: seconds(MAX_SECONDS) });
      sendIt.disabled = false;
      sendIt.focus();
      v.timer = setInterval(() => {
        time.textContent = seconds(rec.time);
        if (!composer.isConnected) drawComposer(); // another page: stop listening
      }, 200);
    } catch (e) {
      if (voice !== v) return;
      drawComposer();
      fail(e);
    }
  }
  async function sendVoice(o, v) {
    if (sending) return;
    sending = true;
    composer.classList.add('busy');
    const ok = await act(async () => {
      v.file ||= await v.rec.file(); // kept, to try again when the connection fails
      const { id } = await api('POST', '/api/files', v.file);
      await api('POST', `/api/chats/${o.id}/messages`, { text: '', file: id, reply: o.reply?.id || 0 });
    });
    sending = false;
    composer.classList.remove('busy');
    if (ok) await sent(o);
  }
  function dropFile() {
    if (open.file) URL.revokeObjectURL(open.file.url);
    open.file = null;
  }

  function emojiPanel() {
    const insert = (e) => {
      input.setRangeText(e, input.selectionStart, input.selectionEnd, 'end');
      input.dispatchEvent(new Event('input'));
    };
    const tab = (id, name) => h('button', { type: 'button', 'data-k': 'panel' + id, 'aria-pressed': String(open.panel === id), onclick: () => { open.panel = id; drawComposer(); } }, name);
    const body = open.panel === 'emoji' ? emojiGrid(insert) : h('div', { class: 'chat-gifs' });
    if (open.panel === 'gif') loadGifs(body);
    return h('div', { class: 'stack' }, !open.edit && h('div', { class: 'seg' }, tab('emoji', t('chatEmoji')), tab('gif', 'GIF')), body);
  }
  async function loadGifs(body) {
    const o = open;
    const pick = h('input', { type: 'file', accept: 'image/gif', hidden: true, onchange: () => { if (pick.files[0]) attach(pick.files[0]); } });
    await act(async () => {
      const { gifs } = await api('GET', '/api/gifs');
      mount(body, h('button', { type: 'button', class: 'btn small-btn', onclick: () => pick.click() }, t('chatOwnGif')), pick,
        gifs.length ? h('div', { class: 'chat-gif-grid' }, gifs.map((f) => h('button', { type: 'button', 'aria-label': t('chatSendGif'), onclick: async () => {
          const reply = o.reply?.id || 0;
          if (await act(() => api('POST', `/api/chats/${o.id}/messages`, { text: '', file: f.id, reply }))) sent(o);
        } }, picture(f, 'GIF')))) : h('p', { class: 'sub' }, t('chatNoGifs')));
    });
  }

  // Photos are made smaller on the phone, which also removes the location. Gifs
  // go as they are, because a canvas would keep only the first frame.
  async function attach(file) {
    const o = open;
    await act(async () => {
      const blob = file.type === 'image/gif' ? file : await shrink(file, MAX_SIDE);
      if (o !== open) return;
      dropFile();
      o.file = { blob, url: URL.createObjectURL(blob) };
      o.panel = '';
      drawComposer();
      input.focus();
    });
  }
  let sending = false;
  async function send() {
    const o = open;
    const text = input.value;
    if (sending || (!text.trim() && !o.file)) return;
    sending = true;
    composer.classList.add('busy');
    const ok = await act(async () => {
      if (o.edit) return api('PUT', `/api/messages/${o.edit.id}`, { text });
      const file = o.file ? (await api('POST', '/api/files', o.file.blob)).id : 0;
      return api('POST', `/api/chats/${o.id}/messages`, { text, file, reply: o.reply?.id || 0 });
    });
    sending = false;
    composer.classList.remove('busy');
    if (!ok) return;
    if (!o.edit) drafts.delete(o.id);
    if (o === open) input.value = drafts.get(o.id) || '';
    sent(o);
  }
  async function sent(o) {
    if (o !== open) return;
    dropFile();
    Object.assign(o, { reply: null, edit: null, panel: '' });
    drawComposer();
    await refresh();
    if (o === open && view === 'chat') toEnd();
  }

  return self;
}
