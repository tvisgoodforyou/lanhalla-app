// LAN Bingo: everyone has their own card with funny tasks. Someone else has to
// have seen it. The organiser picks the tasks.
import { api, ask, clock, dialog, errorText, face, getLocale, h, icon, LANGS, mount, playerName, segmented, t } from './common.js';

const when = (s) => `${new Intl.DateTimeFormat(getLocale(), { weekday: 'short' }).format(new Date(s))} ${clock(s)}`;

function standingList(rows, size, me = 0) {
  return h('ol', { class: 'ladder' }, rows.map((r) => h('li', { class: r.player.id === me ? 'me' : undefined },
    face(r.player, '', me ? '/api/players' : '/api/admin/players'), h('span', { class: 'grow' }, playerName(r.player)),
    r.bingo && h('span', { class: 'tag live' }, t(r.full ? 'bingoFull' : 'bingoWon')),
    h('strong', { 'aria-label': t('bingoDone', { n: r.done, m: size * size }) }, `${r.done}/${size * size}`))));
}

// keeper loads the data, and draws only when something changed.
function keeper(url, draw) {
  const k = { data: null, shown: '', error: '' };
  k.refresh = async () => {
    try {
      k.data = await api('GET', url);
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') k.data = null;
    }
    const next = JSON.stringify(k.data);
    if (next === k.shown) return;
    k.shown = next;
    draw();
  };
  // run does something on the server and tells if it worked.
  k.run = async (method, path, body) => {
    k.error = '';
    try {
      await api(method, url + path, body);
    } catch (e) {
      k.error = errorText(e);
    }
    k.shown = '';
    await k.refresh();
    return !k.error;
  };
  return k;
}

// ---------- the card of a player ----------

export function createBingo(url, me, orgLang) {
  const el = h('div', { class: 'tools' });
  const k = keeper(url, draw);
  let witness = 0; // stays chosen: often the person next to you

  function openCell(cell) {
    const people = k.data.people;
    if (!people.some((p) => p.id === witness)) witness = 0;
    const error = h('p', { class: 'error', role: 'alert' });
    const go = async (path, body) => {
      if (await k.run('POST', path, body)) return d.close();
      error.textContent = k.error;
      k.error = '';
      draw();
    };
    const pick = h('select', { id: 'b-witness', value: String(witness || ''), onchange: () => { witness = Number(pick.value); yes.disabled = !witness; } },
      h('option', { value: '' }, t('choose')), people.map((p) => h('option', { value: String(p.id) }, playerName(p))));
    const yes = h('button', { class: 'btn primary', type: 'button', disabled: !witness, onclick: () => go('/mark', { task: cell.task, witness }) }, t('bingoYes'));
    const d = dialog(t('bingo'), h('h2', {}, cell.text),
      cell.marked ? h('p', { class: 'sub' }, `${when(cell.marked)}. ${t('bingoSeenBy', { x: cell.witness ? playerName(cell.witness) : '' })}`)
        : people.length ? h('div', { class: 'stack field' }, h('label', { for: 'b-witness' }, t('bingoWho')), pick) : h('p', {}, t('bingoAlone')),
      error,
      h('div', { class: 'row even' },
        cell.marked ? h('button', { class: 'btn danger', type: 'button', onclick: () => go('/undo', { player: me(), task: cell.task }) }, t('bingoNotDone')) : people.length > 0 && yes,
        h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('close'))));
  }

  function draw() {
    const { data } = k;
    if (!data) return mount(el, k.error && h('p', { class: 'error' }, k.error));
    if (!data.running || !data.card.length) return mount(el, h('div', { class: 'card empty' }, t('bingoNotYet')));
    const mine = data.standing.find((r) => r.player.id === me());
    mount(el,
      h('section', { class: 'card stack' },
        mine?.bingo ? h('div', { class: 'bingo-won', role: 'status' }, t(mine.full ? 'bingoFull' : 'bingoWon')) : h('p', { class: 'sub' }, t('bingoHow')),
        h('div', { class: 'bingo-card s' + data.size, lang: orgLang() }, data.card.map((c) => h('button', {
          type: 'button', class: 'bingo-cell' + (c.line ? ' line' : ''), 'data-k': 'b' + c.task, 'aria-pressed': String(!!c.marked), onclick: () => openCell(c),
        }, h('span', {}, c.text))))),
      k.error && h('p', { class: 'error', role: 'alert' }, k.error),
      data.seen.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('bingoYouSaw')), h('ul', { class: 'plain-list' }, data.seen.slice(0, 20).map((x) => h('li', {},
        h('div', { class: 'grow wrap' }, h('div', {}, x.text), h('div', { class: 'sub' }, `${playerName(x.player)} · ${when(x.marked)}`)),
        h('button', { class: 'btn small-btn', 'data-k': `bs${x.player.id}-${x.task}`, onclick: () => k.run('POST', '/undo', { player: x.player.id, task: x.task }) }, t('bingoNotSeen')))))),
      h('section', { class: 'card stack' }, h('h2', {}, t('bingoStanding')), standingList(data.standing, data.size, me())));
  }

  return { el, refresh: k.refresh, draw, open: () => { k.error = ''; draw(); k.refresh(); } };
}

// ---------- the organiser ----------

export function createBingoAdmin(url, orgLang) {
  const control = h('section', { class: 'panel stack gap' });
  const list = h('section', { class: 'panel stack' });
  const el = h('div', { class: 'stack gap' }, control, list);
  const k = keeper(url, draw);
  let size = 0;
  let typed = '';
  let open = false; // the list of tasks, while the bingo runs
  let editing = null; // { id, text }

  async function addReady() {
    let rows;
    try {
      rows = await (await fetch('/static/bingo.json')).json();
    } catch (e) {
      k.error = errorText(e);
      return draw();
    }
    const n = LANGS.indexOf(orgLang());
    k.run('POST', '/tasks', { texts: rows.map((r) => r[n < 0 ? 0 : n]) });
  }

  async function add(e) {
    e.preventDefault();
    if (await k.run('POST', '/tasks', { texts: [typed] })) {
      typed = '';
      draw();
    }
  }

  async function saveTask(e) {
    e.preventDefault();
    if (await k.run('PUT', '/tasks/' + editing.id, { text: editing.text })) {
      editing = null;
      draw();
    }
  }

  function draw() {
    const { data } = k;
    if (!data) return mount(control, k.error && h('p', { class: 'error' }, k.error));
    const now = data.running ? data.size : size || data.size;
    const few = data.tasks.length < now * now;
    mount(control,
      h('div', { class: 'stack' }, h('h2', {}, t('bingo')), h('p', { class: 'sub' }, t('bingoHowAdmin'))),
      k.error && h('p', { class: 'error', role: 'alert' }, k.error),
      !data.running && h('div', { class: 'stack' }, h('strong', {}, t('bingoSize')),
        segmented([[3, '3 × 3'], [4, '4 × 4']], now, (v) => { size = v; draw(); }, 'bsize', t('bingoSize')),
        few && h('p', { class: 'sub' }, t('bingoNeed', { n: now * now, m: data.tasks.length }))),
      data.running
        ? h('button', { class: 'btn', 'data-k': 'bstop', onclick: async () => { if (await ask(t('bingoStopSure'))) k.run('PUT', '', { size: now, running: false }); } }, t('bingoStop'))
        : h('button', { class: 'btn primary', 'data-k': 'bstart', disabled: few, onclick: () => k.run('PUT', '', { size: now, running: true }) }, t('bingoStart')),
      data.running && h('div', { class: 'stack' }, h('h2', {}, t('bingoStanding')), data.standing.length ? standingList(data.standing, data.size) : h('p', { class: 'sub' }, t('bingoNobody'))),
      data.ticks.length > 0 && h('div', { class: 'stack' }, h('h2', {}, t('bingoTicks')), h('ul', { class: 'plain-list' }, data.ticks.slice(0, 30).map((x) => h('li', {},
        h('div', { class: 'grow wrap' }, h('div', {}, `${playerName(x.player)}: ${x.text}`),
          h('div', { class: 'sub' }, `${when(x.marked)}. ${t('bingoSeenBy', { x: x.witness ? playerName(x.witness) : '' })}`)),
        h('button', { class: 'btn quiet square', 'data-k': `bt${x.player.id}-${x.task}`, 'aria-label': `${t('bingoTakeBack')}: ${x.text}`, title: t('bingoTakeBack'), onclick: () => k.run('POST', '/undo', { player: x.player.id, task: x.task }) }, icon('close')))))));
    const title = `${t('bingoTasks')} (${data.tasks.length})`;
    const tasks = [
      h('form', { class: 'row end', onsubmit: add },
        h('div', { class: 'stack field' }, h('label', { for: 'b-new' }, t('bingoNew')),
          h('input', { id: 'b-new', 'data-k': 'b-new', maxlength: '80', autocomplete: 'off', required: true, value: typed, oninput: (e) => { typed = e.target.value; } })),
        h('button', { class: 'btn' }, t('add'))),
      data.tasks.length < 16 && h('button', { class: 'btn' + (data.tasks.length ? '' : ' primary'), 'data-k': 'bready', onclick: addReady }, t('bingoReady')),
      h('ul', { class: 'plain-list' }, data.tasks.map((x) => h('li', {}, editing?.id === x.id
        ? h('form', { class: 'row grow', onsubmit: saveTask },
          h('input', { class: 'grow', 'data-k': 'b-edit', 'aria-label': t('bingoTask'), maxlength: '80', autocomplete: 'off', required: true, value: editing.text, oninput: (e) => { editing.text = e.target.value; } }),
          h('button', { class: 'btn small-btn primary' }, t('save')),
          h('button', { class: 'btn small-btn', type: 'button', onclick: () => { editing = null; draw(); } }, t('cancel')))
        : [h('span', { class: 'grow wrap' }, x.text),
          h('button', { class: 'btn small-btn', 'data-k': 'be' + x.id, 'aria-label': `${t('change')}: ${x.text}`, onclick: () => { editing = { id: x.id, text: x.text }; draw(); list.querySelector('[data-k="b-edit"]').focus(); } }, t('change')),
          h('button', { class: 'btn quiet square', 'data-k': 'bd' + x.id, 'aria-label': `${t('remove')}: ${x.text}`, onclick: () => k.run('DELETE', '/tasks/' + x.id) }, icon('trash'))])))];
    mount(list, data.running
      ? h('details', { open, ontoggle: (e) => { open = e.target.open; } }, h('summary', {}, title), h('div', { class: 'stack' }, tasks))
      : [h('h2', {}, title), tasks]);
  }

  return { el, refresh: k.refresh, draw };
}
