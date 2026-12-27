// Ordering food and drinks together: someone starts an order, everyone adds
// what they want, and one list comes out.
import { api, ask, clock, errorText, h, icon, mount, segmented, t } from './common.js';

const MAX = 20; // of one thing
const same = (a, b) => a.toLowerCase() === b.toLowerCase();

// split opens the page with the costs, for one order.
export function createFood(url, { canSplit, split }) {
  const organiser = url.includes('/admin/');
  const start = h('div', {});
  const list = h('div', { class: 'stack gap' });
  const problems = h('div', {});
  const el = h('div', { class: 'tools' }, problems, list, start);
  const cards = new Map(); // one per order; they stay in place, so nothing you are typing gets lost
  let data = null;
  let making = false;
  let by = 'item';
  let error = '';

  // Changes go to the server one by one. News that comes in while one is on
  // its way would show old numbers, so that waits.
  let waiting = 0;
  let queue = Promise.resolve();
  function send(f) {
    waiting += 1;
    error = '';
    const job = queue.then(f).then(() => true, (e) => { error = errorText(e); return false; }).then(async (ok) => {
      waiting -= 1;
      if (!waiting) await refresh(true);
      return ok;
    });
    queue = job;
    return job;
  }

  async function refresh(always) {
    if (waiting) return;
    try {
      const next = await api('GET', url);
      if (waiting) return;
      const news = JSON.stringify(next) !== JSON.stringify(data);
      data = next;
      if (news || always === true) drawList();
      if (!start.firstChild) drawStart();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  function draw() {
    if (!data) return;
    cards.clear(); // the language may have changed
    drawStart();
    drawList();
  }

  function open() {
    error = '';
    making = false;
    draw();
    refresh();
  }

  function drawStart() {
    if (!making) {
      return mount(start, h('button', { class: 'btn primary big wide-btn', 'data-k': 'f-new', onclick: () => { making = true; drawStart(); start.querySelector('input').focus(); } }, icon('plus'), t('foodNew')));
    }
    const title = h('input', { id: 'f-title', maxlength: '40', required: true, autocomplete: 'off' });
    const minutes = h('select', { id: 'f-minutes', value: '30' }, [15, 30, 45, 60, 120].map((n) => h('option', { value: String(n) }, t('minutes', { n }))), h('option', { value: '0' }, t('foodNoEnd')));
    const menu = h('textarea', { id: 'f-menu', rows: '5', maxlength: '4000' });
    const problem = h('p', { class: 'tool-error', role: 'alert' });
    const stop = () => { making = false; drawStart(); };
    mount(start, h('form', { class: 'card stack gap', onsubmit: async (e) => {
      e.preventDefault();
      if (waiting) return;
      problem.textContent = '';
      if (await send(() => api('POST', url, { title: title.value, minutes: Number(minutes.value), menu: menu.value.split('\n').filter((x) => x.trim()) }))) return stop();
      problem.textContent = error;
      error = '';
      drawList();
    } },
    h('h2', {}, t('foodNew')),
    h('div', { class: 'stack field' }, h('label', { for: 'f-title' }, t('foodTitle')), title),
    h('div', { class: 'stack field' }, h('label', { for: 'f-minutes' }, t('foodEnds')), minutes),
    h('div', { class: 'stack field' }, h('label', { for: 'f-menu' }, t('foodMenu')), menu, h('div', { class: 'sub' }, t('foodMenuHint'))),
    problem,
    h('div', { class: 'row' }, h('button', { class: 'btn primary' }, t('foodStart')), h('button', { class: 'btn', type: 'button', onclick: stop }, t('cancel')))));
    start.scrollIntoView({ block: 'start' });
  }

  // set changes the number on screen right away, so that tapping feels direct.
  function set(r, item, qty) {
    const mine = r.lines.find((l) => l.playerId === data.me && same(l.item, item));
    if (mine) mine.qty = qty;
    else r.lines.push({ player: '', playerId: data.me, item, qty });
    send(() => api('PUT', `${url}/${r.id}/line`, { item, qty }));
    drawList();
  }

  function myOrder(r) {
    const mine = r.lines.filter((l) => l.playerId === data.me);
    const items = [...r.menu, ...mine.map((l) => l.item).filter((x) => !r.menu.some((m) => same(m, x)))];
    const count = (item) => mine.find((l) => same(l.item, item))?.qty || 0;
    return [h('strong', {}, t('foodMine')),
      items.length > 0 && h('ul', { class: 'plain-list food-items' }, items.map((item) => {
        const n = count(item);
        return h('li', { class: n ? 'chosen' : undefined }, h('span', { class: 'grow wrap' }, item), h('div', { class: 'stepper' },
          h('button', { class: 'btn square', 'data-k': `f${r.id}-${item}`, 'aria-label': t('minus', { x: item }), disabled: n === 0, onclick: () => set(r, item, n - 1) }, '−'),
          h('span', { class: 'count' }, String(n)),
          h('button', { class: 'btn square', 'data-k': `f${r.id}+${item}`, 'aria-label': t('plus', { x: item }), disabled: n >= MAX, onclick: () => set(r, item, n + 1) }, '+')));
      }))];
  }

  function ownForm(r) {
    const own = h('input', { id: 'f-own' + r.id, maxlength: '60', autocomplete: 'off' });
    return h('form', { class: 'row end', onsubmit: (e) => {
      e.preventDefault();
      const item = own.value.trim().replace(/\s+/g, ' ');
      const now = data.rounds.find((x) => x.id === r.id);
      if (!item || !now) return;
      own.value = '';
      const line = now.lines.find((l) => l.playerId === data.me && same(l.item, item));
      set(now, item, Math.min(MAX, (line?.qty || 0) + 1));
    } }, h('div', { class: 'stack field' }, h('label', { for: own.id }, t(r.menu.length ? 'foodElse' : 'foodWhat')), own), h('button', { class: 'btn' }, t('add')));
  }

  // together adds everything up, per dish or per person.
  function together(r) {
    const lines = r.lines.filter((l) => l.qty > 0 && l.player); // a new line of your own has no name yet
    if (!lines.length) return h('p', { class: 'sub' }, t('foodEmpty'));
    const groups = new Map();
    for (const l of lines) {
      const key = by === 'item' ? l.item.toLowerCase() : l.playerId;
      const g = groups.get(key) || { name: by === 'item' ? l.item : l.player, total: 0, parts: [] };
      g.total += l.qty;
      g.parts.push(by === 'item' ? (l.qty > 1 ? `${l.player} (${l.qty})` : l.player) : `${l.qty}× ${l.item}`);
      groups.set(key, g);
    }
    return h('ul', { class: 'plain-list' }, [...groups.values()].sort((a, b) => a.name.localeCompare(b.name)).map((g) => h('li', {},
      by === 'item' && h('strong', { class: 'food-total' }, `${g.total}×`),
      h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, g.name), h('div', { class: 'sub wrap' }, g.parts.join(', '))))));
  }

  function newCard(r) {
    const [head, mine, all, cost, foot] = [h('div', { class: 'row spread' }), h('div', { class: 'stack' }), h('div', { class: 'stack' }), h('div', {}), h('div', { class: 'row' })];
    const order = h('div', { class: 'stack' }, mine, ownForm(r));
    return { el: h('section', { class: 'card stack gap' }, head, order, all, cost, foot), head, order, mine, all, cost, foot };
  }

  function drawCard(c, r) {
    const who = r.by ? (r.by.deleted ? t('deletedPlayer') : r.by.name) : t('organiser');
    mount(c.head, h('div', { class: 'grow' }, h('h2', {}, r.title), h('div', { class: 'sub' }, t('foodBy', { x: who }), r.open && r.endsAt && `. ${t('foodUntil', { x: clock(r.endsAt) })}`)),
      h('span', { class: 'tag ' + (r.open ? 'live' : '') }, t(r.open ? 'foodOpen' : 'foodClosed')));
    c.order.hidden = !r.open || organiser;
    if (!c.order.hidden) mount(c.mine, myOrder(r));
    mount(c.all, h('strong', {}, t('foodTogether')),
      r.lines.length > 0 && segmented([['item', t('foodByItem')], ['person', t('foodByPerson')]], by, (v) => { by = v; drawList(); }, 'f-by' + r.id, t('view')),
      together(r));
    const took = organiser || r.mine || r.lines.some((l) => l.playerId === data.me && l.qty > 0);
    mount(c.cost, r.split ? h('span', { class: 'sub' }, t('costFoodDone')) : h('button', { class: 'btn', 'data-k': 'f-cost' + r.id, onclick: () => split(r) }, icon('costs'), t('costFood')));
    c.cost.hidden = !canSplit() || r.open || !r.lines.length || !took;
    c.foot.hidden = !r.mine;
    if (!r.mine) return;
    mount(c.foot, h('button', { class: 'btn', 'data-k': 'f-open' + r.id, onclick: () => send(() => api('PUT', `${url}/${r.id}/open`, { open: !r.open })) }, t(r.open ? 'foodClose' : 'foodReopen')), h('span', { class: 'grow' }),
      h('button', { class: 'btn quiet square', 'data-k': 'f-del' + r.id, 'aria-label': `${t('remove')}: ${r.title}`, onclick: async () => {
        if (await ask(t('foodDeleteSure', { x: r.title }))) send(() => api('DELETE', `${url}/${r.id}`));
      } }, icon('trash')));
  }

  function drawList() {
    mount(problems, error && h('p', { class: 'tool-error card', role: 'alert' }, error));
    problems.hidden = !error;
    for (const id of cards.keys()) if (!data.rounds.some((r) => r.id === id)) cards.delete(id);
    const want = data.rounds.map((r) => {
      if (!cards.has(r.id)) cards.set(r.id, newCard(r));
      const c = cards.get(r.id);
      drawCard(c, r);
      return c.el;
    });
    if (!want.length) want.push(h('p', { class: 'card sub' }, t('foodNone')));
    if (want.length !== list.children.length || want.some((x, i) => x !== list.children[i])) list.replaceChildren(...want);
  }

  return { el, refresh, draw, open };
}
