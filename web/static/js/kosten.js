// Sharing costs: someone notes what they paid and for whom, and everyone sees
// who still owes what to whom. Lanhalla only keeps count; it moves no money.
import { api, ask, errorText, getLang, getLocale, h, icon, mount, segmented, t } from './common.js';

const CURRENCIES = ['EUR', 'GBP', 'CHF', 'USD'];
export const money = (cents, currency) => new Intl.NumberFormat(getLocale(), { style: 'currency', currency }).format(cents / 100);

// toCents reads a typed amount, with a comma or a point. Something unclear,
// such as 1.250, gives 0 instead of a guess.
export function toCents(text) {
  const m = /^(\d{1,5})(?:[.,](\d{1,2}))?$/.exec(text.trim());
  return m ? Number(m[1]) * 100 + Number((m[2] || '').padEnd(2, '0')) : 0;
}
const typed = (cents) => (cents / 100).toFixed(2).replace('.', getLang() === 'en' ? '.' : ',');

export function createCosts(url) {
  const organiser = url.includes('/admin/');
  const problems = h('div', {});
  const debts = h('section', { class: 'card stack' });
  const start = h('div', {});
  const list = h('div', { class: 'stack gap' });
  const el = h('div', { class: 'tools' }, problems, debts, start, list);
  let data = null;
  let busy = false;
  let error = '';
  let form = null; // what is typed for a new or changed cost

  const cash = (cents) => money(cents, data.currency);
  const person = (id) => data.people.find((p) => p.id === id);
  const nameOf = (id) => {
    const p = person(id);
    return !p || p.deleted ? t('deletedPlayer') : p.name;
  };
  const oldEdition = (x) => x.edition !== data.edition && t('costFrom', { x: data.editions[x.edition] });

  async function refresh(always) {
    if (busy) return;
    try {
      const next = await api('GET', url);
      if (busy) return;
      const news = JSON.stringify(next) !== JSON.stringify(data);
      data = next;
      if (news || always === true) drawLists();
      if (!start.firstChild) drawForm();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  // send runs one change at a time, so that a double tap does nothing twice.
  async function send(f) {
    if (busy) return false;
    busy = true;
    error = '';
    try {
      await f();
    } catch (e) {
      error = errorText(e);
    }
    busy = false;
    const ok = !error;
    await refresh(true);
    return ok;
  }

  function draw() {
    if (!data) return;
    drawForm();
    drawLists();
  }

  function open() {
    error = '';
    form = null;
    draw();
    refresh();
  }

  // ---------- who owes whom ----------

  function debtLine(d) {
    const text = d.from === data.me ? t('costYouPay', { x: nameOf(d.to) }) : d.to === data.me ? t('costPaysYou', { x: nameOf(d.from) }) : t('costPays', { x: nameOf(d.from), y: nameOf(d.to) });
    return h('li', { class: 'debt' },
      h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, text), oldEdition(d) && h('div', { class: 'sub wrap' }, oldEdition(d))),
      h('strong', { class: 'cash' }, cash(d.cents)),
      (organiser || d.to === data.me) && h('button', {
        class: 'btn', 'data-k': `c-paid${d.edition}-${d.from}-${d.to}`, 'aria-label': `${t('costPaid')}: ${text}, ${cash(d.cents)}`,
        onclick: () => send(() => api('POST', url + '/paid', { edition: d.edition, from: d.from, to: d.to, cents: d.cents })),
      }, t('costPaid')));
  }

  function drawDebts() {
    const wasOpen = debts.querySelector('details')?.open;
    mount(debts, h('h2', {}, t('costOpen')),
      data.open.length ? h('ul', { class: 'plain-list' }, data.open.map(debtLine)) : h('p', { class: 'sub' }, t(data.costs.length ? 'costSettled' : 'costNothing')),
      data.open.length > 0 && h('p', { class: 'sub' }, t(organiser ? 'costHintAdmin' : 'costHint')),
      data.paid.length > 0 && h('details', { open: wasOpen }, h('summary', { 'data-k': 'c-done' }, t('costDone', { n: data.paid.length })), h('div', {}, h('ul', { class: 'plain-list' }, data.paid.map((p) => h('li', {},
        h('div', { class: 'grow' }, h('span', { class: 'wrap' }, t('costWasPaid', { x: nameOf(p.from), y: nameOf(p.to) })), oldEdition(p) && h('div', { class: 'sub wrap' }, oldEdition(p))),
        h('span', { class: 'cash' }, cash(p.cents)),
        (organiser || p.to === data.me) && h('button', { class: 'btn small-btn', 'data-k': 'c-undo' + p.id, onclick: () => send(() => api('DELETE', `${url}/paid/${p.id}`)) }, t('costUndo'))))))));
  }

  // ---------- a new or changed cost ----------

  function begin(f) {
    error = '';
    form = { id: 0, title: '', amount: '', payer: data.me, equal: true, food: 0, on: new Set(), own: new Map(), notes: new Map(), ...f };
    drawForm();
    drawLists();
    start.scrollIntoView({ block: 'start' });
    start.querySelector(form.title ? '#c-amount' : '#c-title').focus({ preventScroll: true });
  }
  const here = () => data.people.filter((p) => p.here);
  const beginNew = () => begin({ on: new Set(here().map((p) => p.id)) });
  const beginChange = (x) => begin({
    id: x.id, title: x.title, amount: typed(x.cents), payer: x.payer, equal: x.equal,
    on: new Set(x.shares.map((s) => s.id)), own: new Map(x.equal ? [] : x.shares.map((s) => [s.id, typed(s.cents)])),
  });

  // fromFood starts a cost for a food order, for everyone who ordered.
  async function fromFood(round) {
    await refresh();
    if (!data) return;
    const notes = new Map();
    for (const l of round.lines.filter((x) => x.qty > 0)) notes.set(l.playerId, [...(notes.get(l.playerId) || []), `${l.qty}× ${l.item}`]);
    begin({ title: round.title, food: round.id, notes, on: new Set(here().filter((p) => notes.has(p.id)).map((p) => p.id)) });
  }

  function drawForm() {
    if (!form) return mount(start, h('button', { class: 'btn primary big wide-btn', 'data-k': 'c-new', onclick: beginNew }, icon('plus'), t('costNew')));
    const f = form;
    const people = data.people.filter((p) => p.here || f.on.has(p.id) || p.id === f.payer);
    const chosen = () => people.filter((p) => f.on.has(p.id));
    const label = (p) => (p.deleted ? t('deletedPlayer') : p.name);
    const title = h('input', { id: 'c-title', 'data-k': 'c-title', maxlength: '60', required: true, autocomplete: 'off', value: f.title, oninput: (e) => { f.title = e.target.value; } });
    const amount = h('input', { id: 'c-amount', 'data-k': 'c-amount', inputmode: 'decimal', maxlength: '8', required: true, autocomplete: 'off', placeholder: typed(0), value: f.amount, oninput: (e) => { f.amount = e.target.value; count(); } });
    const sum = h('p', { class: 'sub', role: 'status' });
    const problem = h('p', { class: 'tool-error', role: 'alert' });
    const rest = h('button', { class: 'btn', type: 'button', 'data-k': 'c-rest', onclick: spread }, t('costSpread'));
    const inputs = new Map();
    const left = () => toCents(f.amount) - chosen().reduce((n, p) => n + toCents(f.own.get(p.id) || ''), 0);

    function count() {
      const total = toCents(f.amount);
      const n = f.on.size;
      if (f.equal) sum.textContent = n && total ? t('costEach', { n, x: cash(Math.round(total / n)) }) : '';
      else sum.textContent = !total ? '' : left() > 0 ? t('costLeft', { x: cash(left()) }) : left() < 0 ? t('costOver', { x: cash(-left()) }) : t('costFits');
      rest.disabled = !n || left() < n;
    }
    // spread adds what is left to everyone, such as the delivery costs.
    function spread() {
      const who = chosen();
      const extra = left();
      who.forEach((p, i) => {
        const cents = toCents(f.own.get(p.id) || '') + Math.floor(extra / who.length) + (i < extra % who.length ? 1 : 0);
        f.own.set(p.id, typed(cents));
        inputs.get(p.id).value = typed(cents);
      });
      count();
    }
    const choose = (ids) => { f.on = new Set(ids); drawForm(); };
    const all = here().every((p) => f.on.has(p.id));
    const stop = () => { form = null; drawForm(); };
    const own = (p) => {
      const input = h('input', { id: 'c-own' + p.id, 'data-k': 'c-own' + p.id, class: 'cash', inputmode: 'decimal', maxlength: '8', autocomplete: 'off', placeholder: typed(0), value: f.own.get(p.id) || '', oninput: (e) => { f.own.set(p.id, e.target.value); count(); } });
      inputs.set(p.id, input);
      return h('li', { class: 'own-share' }, h('div', { class: 'grow' }, h('label', { class: 'wrap', for: input.id }, label(p)), f.notes.has(p.id) && h('div', { class: 'sub wrap' }, f.notes.get(p.id).join(', '))), input);
    };
    async function save(e) {
      e.preventDefault();
      const cents = toCents(f.amount);
      problem.textContent = '';
      if (!cents) { problem.textContent = t('err_cost_amount'); return amount.focus(); }
      const body = { title: f.title, cents, payer: f.payer, equal: f.equal, food: f.food, shares: chosen().map((p) => ({ id: p.id, cents: f.equal ? 0 : toCents(f.own.get(p.id) || '') })) };
      if (await send(() => (f.id ? api('PUT', `${url}/${f.id}`, body) : api('POST', url, body)))) return stop();
      problem.textContent = error;
      error = '';
      drawLists();
    }
    mount(start, h('form', { class: 'card stack gap', onsubmit: save },
      h('h2', {}, t(f.id ? 'costChange' : 'costNew')),
      h('div', { class: 'stack field' }, h('label', { for: 'c-title' }, t('costTitle')), title),
      h('div', { class: 'stack field' }, h('label', { for: 'c-amount' }, `${t('costAmount')} (${data.currency})`), amount),
      organiser && h('div', { class: 'stack field' }, h('label', { for: 'c-payer' }, t('costPayer')),
        h('select', { id: 'c-payer', 'data-k': 'c-payer', required: true, value: f.payer ? String(f.payer) : '', onchange: (e) => { f.payer = Number(e.target.value); } }, h('option', { value: '' }, t('costPick')), people.map((p) => h('option', { value: String(p.id) }, label(p))))),
      h('div', { class: 'stack' }, h('div', { class: 'row spread' }, h('strong', {}, t('costFor')), h('button', { class: 'btn small-btn', type: 'button', 'data-k': 'c-all', onclick: () => choose(all ? [] : here().map((p) => p.id)) }, t(all ? 'costNobody' : 'costAll'))),
        h('div', { class: 'chips' }, people.map((p) => h('button', {
          type: 'button', class: 'chip', 'data-k': 'c-on' + p.id, 'aria-pressed': String(f.on.has(p.id)),
          onclick: () => choose(f.on.has(p.id) ? [...f.on].filter((id) => id !== p.id) : [...f.on, p.id]),
        }, label(p))))),
      h('div', { class: 'stack' }, segmented([['equal', t('costEqual')], ['own', t('costOwn')]], f.equal ? 'equal' : 'own', (v) => { f.equal = v === 'equal'; drawForm(); }, 'c-how', t('costHow')),
        !f.equal && h('ul', { class: 'plain-list' }, chosen().map(own)), sum, !f.equal && h('div', {}, rest)),
      problem,
      h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'c-save' }, t('save')), h('button', { class: 'btn', type: 'button', onclick: stop }, t('cancel')))));
    count();
  }

  // ---------- all costs ----------

  function costCard(x) {
    const mine = x.shares.find((s) => s.id === data.me);
    const parts = x.equal ? x.shares.map((s) => nameOf(s.id)) : x.shares.map((s) => `${nameOf(s.id)} ${cash(s.cents)}`);
    return h('li', { class: 'cost' },
      h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, x.title),
        h('div', { class: 'sub wrap' }, t('costBy', { x: x.payer === data.me ? t('costYou') : nameOf(x.payer) }), oldEdition(x) && `. ${oldEdition(x)}`),
        h('div', { class: 'sub wrap' }, `${t('costShared', { n: x.shares.length })}: ${parts.join(', ')}`),
        mine && h('div', { class: 'wrap' }, t('costYourPart', { x: cash(mine.cents) }))),
      h('strong', { class: 'cash' }, cash(x.cents)),
      x.mine && h('div', { class: 'row cost-tools' },
        h('button', { class: 'btn small-btn', 'data-k': 'c-edit' + x.id, 'aria-label': `${t('change')}: ${x.title}`, onclick: () => beginChange(x) }, t('change')),
        h('button', { class: 'btn quiet square', 'data-k': 'c-del' + x.id, 'aria-label': `${t('remove')}: ${x.title}`, onclick: async () => {
          if (!(await ask(t('costDeleteSure', { x: x.title })))) return;
          if (form?.id === x.id) { form = null; drawForm(); }
          send(() => api('DELETE', `${url}/${x.id}`));
        } }, icon('trash'))));
  }

  function drawLists() {
    mount(problems, error && h('p', { class: 'tool-error card', role: 'alert' }, error));
    problems.hidden = !error;
    drawDebts();
    mount(list,
      data.costs.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('costList')), h('ul', { class: 'plain-list' }, data.costs.map(costCard))),
      organiser && h('div', { class: 'stack field' }, h('label', { for: 'c-currency' }, t('costCurrency')), h('select', {
        id: 'c-currency', 'data-k': 'c-currency', value: data.currency, onchange: (e) => { const currency = e.target.value; send(() => api('PUT', url + '/currency', { currency })).then(() => drawForm()); },
      }, CURRENCIES.map((c) => h('option', { value: c }, `${c} (${money(100, c)})`)))));
  }

  return { el, refresh, draw, open, fromFood };
}
