// The light show: connecting the lamps, choosing which ones take part, and
// stopping. Only the main organiser sets it up; every admin can stop it.
import { api, ask, h, segmented, t } from './common.js';

const KINDS = { hue: 'Philips Hue', ikea: 'IKEA', homeassistant: 'Home Assistant' };
const GOOGLE = 'google'; // only an explanation: Google lets no program on a PC control lamps
const MOMENTS = [['champion', 'lightsChampion', 'lightsChampionHint'], ['result', 'lightsResult', 'lightsResultHint'], ['started', 'lightsStarted', 'lightsStartedHint']];
const WAIT = 60; // seconds to press the button on the box
const MAX = 20;

// What is typed or loaded stays while the page is redrawn.
const form = { kind: 'hue', host: '', key: '', left: 0, hosts: [], lamps: null, problem: '', loading: false };
const pause = (ms) => new Promise((r) => { setTimeout(r, ms); });

export const lightsKey = (S) => JSON.stringify([S.lights, form.kind, form.left, form.hosts, form.lamps, form.problem, form.loading]);

export function lightsView({ S, act, redraw }) {
  const now = S.lights;
  const tag = h('span', { class: 'tag ' + (now.on ? 'live' : '') }, t(now.on ? 'outsideOn' : 'outsideOff'));
  const head = [h('div', { class: 'row spread' }, h('h2', {}, t('lights')), tag), h('div', { class: 'sub' }, t('lightsHint'))];
  const stop = (now.on || now.busy) && h('div', { class: 'stack' },
    h('div', {}, h('button', { class: 'btn danger', 'data-k': 'lstop', onclick: () => act(() => api('POST', '/api/admin/lights/stop', {})) }, t('lightsStop'))),
    h('div', { class: 'sub' }, t('lightsStopHint')));
  if (!S.owner) return [head, stop];
  if (!now.kind) return [head, ...connectView(act, redraw)];

  const lamps = form.lamps;
  if (!lamps && !form.loading && !form.problem) load(redraw);
  const save = (change) => act(() => api('PUT', '/api/admin/lights', { on: now.on, lamps: now.lamps, moments: now.moments, ...change }));
  const choose = (list) => save({ lamps: list, on: now.on && list.length > 0 });
  const problem = now.problem || form.problem;
  return [head,
    problem && h('p', { class: 'notice', role: 'alert' }, t('err_' + problem)),
    stop,
    h('div', { class: 'stack' }, h('div', { class: 'row spread' }, h('strong', {}, t('lightsWhich')),
      h('button', { class: 'btn small-btn', 'data-k': 'lload', disabled: form.loading, onclick: () => load(redraw) }, t('lightsReload'))),
    h('div', { class: 'sub', role: 'status' }, form.loading ? t('lightsLoading') : t('lightsCount', { n: now.lamps.length, x: MAX })),
    lamps && (lamps.length ? rooms(lamps).map(([room, list]) => roomView(room, list, now.lamps, choose)) : h('p', { class: 'notice' }, t('lightsNoLamps')))),
    h('div', { class: 'stack' }, h('strong', {}, t('lightsWhen')), h('ul', { class: 'plain-list' }, MOMENTS.map(([name, title, hint]) => h('li', {},
      h('div', { class: 'grow' }, t(title), h('div', { class: 'sub' }, t(hint))),
      h('div', { class: 'row' }, h('button', { class: 'btn small-btn', 'data-k': 'ltry' + name, disabled: now.busy || !now.lamps.length, 'aria-label': `${t('lightsTry')}: ${t(title)}`, onclick: () => act(() => api('POST', '/api/admin/lights/test', { show: name })) }, t('lightsTry')),
        toggle('lwhen' + name, t(title), now.moments[name], () => save({ moments: { ...now.moments, [name]: !now.moments[name] } }))))))),
    h('div', { class: 'sub' }, t('lightsSafe')),
    h('div', { class: 'row' },
      !now.on && h('button', { class: 'btn primary', 'data-k': 'lon', disabled: !now.lamps.length, onclick: () => save({ on: true }) }, t('turnOn')),
      h('button', { class: 'btn', 'data-k': 'loff', onclick: async () => {
        if (await ask(t('lightsForgetSure', { x: KINDS[now.kind] })) && await act(() => api('DELETE', '/api/admin/lights'))) Object.assign(form, { lamps: null, problem: '' });
      } }, t('lightsForget', { x: KINDS[now.kind] })))];
}

const toggle = (key, label, on, onclick) => h('button', { class: 'switch', type: 'button', role: 'switch', 'data-k': key, 'aria-checked': String(on), 'aria-label': label, onclick });

function rooms(lamps) {
  const by = new Map();
  for (const l of lamps) by.set(l.room, [...(by.get(l.room) || []), l]);
  return [...by].sort(([a], [b]) => (a === '') - (b === '') || a.localeCompare(b));
}

function roomView(room, list, chosen, choose) {
  const ids = list.map((l) => l.id);
  const all = ids.every((id) => chosen.includes(id));
  const without = chosen.filter((id) => !ids.includes(id));
  return h('div', {}, h('div', { class: 'row spread' }, h('span', { class: 'over' }, room || t('lightsNoRoom')),
    h('button', { class: 'btn small-btn', 'data-k': 'lroom' + room, 'aria-label': `${room || t('lightsNoRoom')}: ${t(all ? 'lightsNone' : 'lightsAll')}`, onclick: () => choose(all ? without : [...without, ...ids]) }, t(all ? 'lightsNone' : 'lightsAll'))),
  h('ul', { class: 'plain-list' }, list.map((l) => h('li', {}, h('div', { class: 'grow' }, l.name, !l.color && h('div', { class: 'sub' }, t('lightsWhite'))),
    toggle('lamp' + l.id, l.name, chosen.includes(l.id), () => choose(chosen.includes(l.id) ? chosen.filter((id) => id !== l.id) : [...chosen, l.id]))))));
}

async function load(redraw) {
  form.loading = true;
  form.problem = '';
  setTimeout(redraw);
  try {
    form.lamps = (await api('GET', '/api/admin/lights/lamps')).lamps;
  } catch (e) {
    form.problem = e.code || 'server';
  }
  form.loading = false;
  redraw();
}

function connectView(act, redraw) {
  const choose = (v) => { Object.assign(form, { kind: v, host: '', key: '', left: 0, hosts: [], problem: '' }); redraw(); };
  const pick = segmented([...Object.entries(KINDS), [GOOGLE, 'Google Home']], form.kind, choose, 'lkind', t('lightsBox'));
  if (form.kind === GOOGLE) {
    return [pick, h('div', { class: 'sub' }, t('lightsGoogle')),
      h('ul', { class: 'plain-list' }, Object.entries(KINDS).map(([kind, name]) => h('li', {}, h('div', { class: 'grow' }, t('lightsGoogle_' + kind)),
        h('button', { class: 'btn small-btn', type: 'button', 'data-k': 'lgo' + kind, onclick: () => choose(kind) }, t('lightsGoogleGo', { x: name })))))];
  }
  const ha = form.kind === 'homeassistant';
  const input = (key, label, attrs) => h('div', { class: 'stack field' }, h('label', { for: 'l-' + key }, t(label)),
    h('input', { id: 'l-' + key, 'data-k': 'l-' + key, required: true, autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', disabled: form.left > 0, ...attrs, value: form[key], oninput: (e) => { form[key] = e.target.value; } }));
  // The box gives its key only after someone pressed the button on it, so keep
  // asking for a while.
  const connect = async () => {
    const mine = { kind: form.kind, host: form.host, key: form.key };
    const end = Date.now() + WAIT * 1000;
    form.problem = '';
    form.left = WAIT;
    redraw();
    while (form.left > 0) {
      try {
        await api('POST', '/api/admin/lights/connect', mine);
        Object.assign(form, { host: '', key: '', left: 0, hosts: [], lamps: null });
        await act(async () => {});
        return;
      } catch (e) {
        if (e.code !== 'lights_button') {
          form.problem = e.code || 'server';
          form.left = 0;
          break;
        }
      }
      if (!form.left) return; // stopped by the organiser
      form.left = Math.max(0, Math.round((end - Date.now()) / 1000));
      if (!form.left) form.problem = 'lights_button';
      redraw();
      await pause(2000);
    }
    redraw();
  };
  const find = (e) => {
    e.target.disabled = true;
    act(async () => {
      const { hosts } = await api('POST', '/api/admin/lights/find', {});
      form.hosts = hosts;
      form.host = hosts[0];
      redraw();
    }).finally(() => { e.target.disabled = false; });
  };
  return [pick, h('div', { class: 'sub' }, t('lightsBox_' + form.kind)),
    form.problem && h('p', { class: 'notice', role: 'alert' }, t('err_' + form.problem)),
    h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); if (!form.left) connect(); } },
      input('host', 'lightsAddress', { maxlength: '60', placeholder: ha ? '192.168.1.20:8123' : '192.168.1.20' }),
      form.hosts.length > 1 && h('div', { class: 'row' }, form.hosts.map((x) => h('button', { class: 'btn small-btn', type: 'button', 'data-k': 'lh' + x, onclick: () => { form.host = x; redraw(); } }, x))),
      form.kind === 'hue' && !form.left && h('div', { class: 'stack' }, h('div', {}, h('button', { class: 'btn', type: 'button', 'data-k': 'lfind', onclick: find }, t('lightsFind'))), h('div', { class: 'sub' }, t('lightsFindHint'))),
      ha && input('key', 'lightsToken', { type: 'password', autocomplete: 'new-password', maxlength: '1000' }),
      form.left > 0 && !ha && h('p', { class: 'notice', role: 'status' }, t('lightsPress')),
      form.left > 0 && !ha && h('div', { class: 'sub' }, t('lightsLeft', { n: form.left })),
      h('div', { class: 'row' }, form.left > 0
        ? h('button', { class: 'btn', type: 'button', 'data-k': 'lcancel', onclick: () => { form.left = 0; redraw(); } }, t('cancel'))
        : h('button', { class: 'btn primary', 'data-k': 'lconnect' }, t('lightsConnect'))))];
}
