// The Random Wheel: pick someone, make teams or draw secret names. The server
// draws; the wheel only shows what came out.
import { api, clock, errorText, getLocale, h, mount, segmented, t, ask, icon } from './common.js';

const KINDS = ['pick', 'teams', 'lots'];
const SPIN = 4500;

// ---------- the wheel itself ----------

const at = (angle, r) => {
  const a = (angle * Math.PI) / 180;
  return `${(Math.sin(a) * r).toFixed(2)} ${(-Math.cos(a) * r).toFixed(2)}`;
};

export function spinningWheel(names) {
  const n = names.length;
  const step = 360 / n;
  const size = Math.min(11, 240 / n);
  const room = Math.floor(62 / (size * 0.56));
  const rotor = h('g', { class: 'wheel-rotor' }, names.map((name, i) => {
    // Three colours in turn, and never the same one twice in a row.
    const color = i === n - 1 && n % 3 === 1 ? 1 : i % 3;
    const letters = [...name];
    return h('g', { class: 'wheel-part c' + color },
      h('path', { d: `M0 0L${at(i * step, 96)}A96 96 0 ${step > 180 ? 1 : 0} 1 ${at((i + 1) * step, 96)}Z` }),
      h('text', { x: '90', y: '0', 'font-size': size.toFixed(2), transform: `rotate(${((i + 0.5) * step - 90).toFixed(2)})` },
        letters.length > room ? letters.slice(0, room - 1).join('') + '…' : name));
  }));
  const el = h('svg', { class: 'wheel', viewBox: '-100 -100 200 200', 'aria-hidden': 'true' }, rotor,
    h('path', { class: 'wheel-hub', d: 'M-11 0a11 11 0 1 0 22 0a11 11 0 1 0-22 0z' }), h('path', { class: 'wheel-pointer', d: 'M-8-100H8L0-80z' }));
  // spin turns the wheel until this name is under the pointer.
  function spin(winner) {
    const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
    const nudge = (Math.random() - 0.5) * step * 0.7;
    rotor.getBoundingClientRect(); // so that the browser sees where it starts
    rotor.style.transition = calm ? 'none' : `transform ${SPIN}ms cubic-bezier(.12, .7, .1, 1)`;
    rotor.style.transform = `rotate(${360 * 6 - (winner + 0.5) * step + nudge}deg)`;
    return new Promise((done) => { setTimeout(done, calm ? 0 : SPIN); });
  }
  return { el, spin };
}

const entryName = (e) => (e.deleted ? t('deletedPlayer') : e.name);

export function teamList(d) {
  const teams = new Map();
  for (const e of d.entries) teams.set(e.group, [...(teams.get(e.group) || []), entryName(e)]);
  return h('div', { class: 'teams' }, [...teams].sort((a, b) => a[0] - b[0]).map(([nr, names]) =>
    h('div', { class: 'team' }, h('strong', {}, t('teamNr', { n: nr })), names.map((x) => h('div', { class: 'wrap' }, x)))));
}

// ---------- the page ----------

export function createWheel(url) {
  const organiser = url.includes('/admin/');
  const head = h('div', { class: 'stack' });
  const stage = h('div', { class: 'wheel-stage' });
  const form = h('div', { class: 'stack gap' });
  const log = h('div', { class: 'stack gap' });
  const el = h('div', { class: 'tools' }, h('section', { class: 'card stack gap' }, head, stage, form), log);
  const off = new Set(); // players who do not take part
  let kind = 'pick';
  let title = '';
  let typed = '';
  let options = [];
  let teams = 2;
  let data = null;
  let busy = false;
  let error = '';
  let result = null; // the draw that was just made here
  let peek = 0; // the secret draw whose name is visible

  const people = () => data.people.filter((p) => !off.has(p.id));
  const names = () => [...people().map((p) => p.name), ...(kind === 'lots' ? [] : options)];

  async function refresh() {
    if (busy) return; // do not give away the result while the wheel turns
    try {
      const next = await api('GET', url);
      if (busy) return;
      const old = data;
      data = next;
      if (JSON.stringify(old?.people) !== JSON.stringify(next.people)) {
        result = null;
        drawForm();
      }
      if (JSON.stringify(old?.draws) !== JSON.stringify(next.draws)) drawLog();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  function draw() {
    if (!data || busy) return;
    drawForm();
    drawLog();
  }

  function open() {
    peek = 0;
    result = null;
    error = '';
    draw();
    refresh();
  }

  // change runs after every choice on the form.
  function change(f) {
    f();
    error = '';
    result = null;
    drawForm();
  }

  function addOption() {
    const x = typed.trim().replace(/\s+/g, ' ');
    if (!x) return;
    change(() => {
      if (!options.some((o) => o.toLowerCase() === x.toLowerCase())) options = [...options, x];
      typed = '';
    });
  }

  async function go() {
    if (busy) return;
    addOption();
    busy = true;
    error = '';
    const list = names();
    drawForm();
    try {
      const r = await api('POST', url, { kind, title, players: people().map((p) => p.id), options: kind === 'lots' ? [] : options, teams: kind === 'teams' ? teams : 0 });
      if (kind === 'pick') {
        const wheel = spinningWheel(list);
        mount(stage, wheel.el);
        wheel.el.scrollIntoView({ block: 'center' });
        await wheel.spin(r.winner);
      }
      data = await api('GET', url);
      result = data.draws.find((d) => d.id === r.id) || null;
      if (result) title = '';
    } catch (e) {
      error = errorText(e);
    }
    busy = false;
    drawForm();
    drawLog();
    if (result && kind !== 'pick') head.scrollIntoView({ block: 'center' });
  }

  function drawStage() {
    if (result?.kind === 'pick' && stage.querySelector('.wheel-rotor[style]')) {
      // The wheel stays as it stopped.
      if (!stage.querySelector('.wheel-result')) stage.append(h('div', { class: 'wheel-result', role: 'status' }, winnerOf(result)));
    } else if (kind === 'pick') {
      const list = names();
      mount(stage, list.length > 1 && spinningWheel(list).el);
    } else {
      mount(stage, result && h('div', { class: 'stack', role: 'status' }, result.kind === 'teams' ? teamList(result) : lotText(result)));
    }
  }

  function drawForm() {
    if (!data) return;
    if (!busy) drawStage();
    const list = names();
    teams = Math.max(2, Math.min(teams, 20, list.length));
    mount(head,
      segmented(KINDS.map((k) => [k, t('kind_' + k)]), kind, (k) => { if (!busy) change(() => { kind = k; }); }, 'kind', t('tabWheel')),
      h('p', { class: 'sub' }, t('help_' + kind)));
    mount(form,
      h('button', { class: 'btn primary big', 'data-k': 'w-go', disabled: busy || list.length < (kind === 'lots' ? 3 : 2), onclick: go }, t('go_' + kind)),
      error && h('p', { class: 'tool-error', role: 'alert' }, error),
      h('div', { class: 'stack field' }, h('label', { for: 'w-title' }, t('drawTitle')),
        h('input', { id: 'w-title', 'data-k': 'w-title', maxlength: '60', autocomplete: 'off', value: title, oninput: (e) => { title = e.target.value; } })),
      h('div', { class: 'stack' }, h('div', { class: 'row spread' }, h('strong', {}, `${t('whoJoins')} (${list.length})`),
        data.people.length > 0 && h('button', { class: 'btn small-btn', 'data-k': 'w-all', disabled: busy, onclick: () => change(() => {
          const all = people().length === data.people.length;
          off.clear();
          if (all) data.people.forEach((p) => off.add(p.id));
        }) }, t(people().length === data.people.length ? 'nobody' : 'everybody'))),
      h('div', { class: 'chips' },
        data.people.map((p) => h('button', { class: 'chip', type: 'button', 'data-k': 'w-p' + p.id, disabled: busy, 'aria-pressed': String(!off.has(p.id)), onclick: () => change(() => { if (!off.delete(p.id)) off.add(p.id); }) }, p.name)),
        kind !== 'lots' && options.map((o) => h('button', { class: 'chip', type: 'button', 'data-k': 'w-o' + o, disabled: busy, 'aria-pressed': 'true', 'aria-label': `${t('remove')}: ${o}`, onclick: () => change(() => { options = options.filter((x) => x !== o); }) }, o, icon('close'))))),
      kind !== 'lots' && h('form', { class: 'row end', onsubmit: (e) => { e.preventDefault(); addOption(); } },
        h('div', { class: 'stack field' }, h('label', { for: 'w-option' }, t('ownOption')),
          h('input', { id: 'w-option', 'data-k': 'w-option', maxlength: '40', autocomplete: 'off', value: typed, oninput: (e) => { typed = e.target.value; } })),
        h('button', { class: 'btn', disabled: busy }, t('add'))),
      kind === 'teams' && h('div', { class: 'row spread' }, h('strong', {}, t('howManyTeams')), h('div', { class: 'stepper' },
        h('button', { class: 'btn square', type: 'button', 'data-k': 'w-t-', 'aria-label': t('minus', { x: t('team') }), disabled: busy || teams <= 2, onclick: () => change(() => { teams -= 1; }) }, '−'),
        h('span', { class: 'count' }, String(teams)),
        h('button', { class: 'btn square', type: 'button', 'data-k': 'w-t+', 'aria-label': t('plus', { x: t('team') }), disabled: busy || teams >= Math.min(20, list.length), onclick: () => change(() => { teams += 1; }) }, '+'))));
  }

  const winnerOf = (d) => entryName(d.entries.find((e) => e.group === 1));
  const lotText = (d) => [h('strong', {}, t('lotsReady')), !d.you && !organiser && h('div', { class: 'sub' }, t('lotsNotYou'))];

  function drawLog() {
    if (!data) return;
    const when = (d) => `${new Intl.DateTimeFormat(getLocale(), { weekday: 'short' }).format(new Date(d.created))} ${clock(d.created)}`;
    const info = (d) => [when(d), d.by ? entryName(d.by) : t('organiser')].join(' · ');
    const remove = (d) => organiser && h('button', { class: 'btn quiet square', 'data-k': 'w-del' + d.id, 'aria-label': `${t('remove')}: ${d.title || t('kind_' + d.kind)}`, onclick: async () => {
      if (!(await ask(t('drawDeleteSure')))) return;
      try {
        await api('DELETE', `${url}/${d.id}`);
      } catch (e) {
        error = errorText(e);
        drawForm();
      }
      refresh();
    } }, icon('trash'));
    const row = (d, ...content) => h('li', {}, h('div', { class: 'grow stack tight' }, d.title && h('span', { class: 'wrap' }, d.title), content, h('span', { class: 'sub' }, info(d))), remove(d));
    const lots = data.draws.filter((d) => d.kind === 'lots');
    const rest = data.draws.filter((d) => d.kind !== 'lots').slice(0, 10);
    mount(log,
      lots.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('kind_lots')), h('ul', { class: 'plain-list' }, lots.map((d) => row(d,
        h('span', { class: 'sub wrap' }, d.entries.map(entryName).join(', ')),
        d.you && (peek === d.id
          ? h('strong', { class: 'lot', role: 'status' }, t('youGot', { x: entryName(d.you) }))
          : h('div', {}, h('button', { class: 'btn small-btn', 'data-k': 'w-peek' + d.id, onclick: () => { peek = d.id; drawLog(); } }, t('showLot')))))))),
      rest.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('lastDraws')), h('ul', { class: 'plain-list' }, rest.map((d) => row(d,
        d.kind === 'pick' ? [h('strong', { class: 'wrap' }, winnerOf(d)), h('span', { class: 'sub wrap' }, t('pickedFrom', { x: d.entries.map(entryName).join(', ') }))] : teamList(d))))));
  }

  return { el, refresh, draw, open };
}
