// The status that players choose themselves, such as eating or sleeping.
import { api, clock, dialog, errorText, face, h, playerName, t } from './common.js';

// [kind, picture, minutes that are proposed]. The order is also that of the list.
const KINDS = [['available', '🟢', 0], ['gaming', '🎮', 0], ['busy', '⛔', 60], ['eating', '🍕', 60], ['away', '🚶', 60], ['sleeping', '😴', 480]];
const MINUTES = [0, 30, 60, 120, 240, 480];
const FEW = 8; // so many fit on the front page
const picture = (s) => KINDS.find(([k]) => k === s.kind)?.[1] || '';

// statusText is one line, such as: Sleeping until 08:00. Wake me for the final
const what = (s) => (s.until ? t('statusUntil', { x: t('status_' + s.kind), y: clock(s.until) }) : t('status_' + s.kind));
export const statusText = (s) => (s.note ? `${what(s)}. ${s.note}` : what(s));
export const statusLine = (s) => s && h('span', { class: 'sub wrap' }, statusText(s));

// statusShort fits below a small photo.
export const statusShort = (s) => `${picture(s)} ${t('status_' + s.kind)}`;

// statusFace is the face of a player with a small picture of the status.
export const statusFace = (p, s, cls = '', from = undefined) => (s && !p.deleted
  ? h('span', { class: 'face-box' }, face(p, cls, from), h('span', { class: 'face-status', role: 'img', 'aria-label': statusText(s), title: statusText(s) }, picture(s)))
  : face(p, cls, from));

// The window stays open when the page refreshes, and when saving fails.
function chooseStatus(now, saved) {
  let kind = now?.kind || '';
  const note = h('input', { id: 'status-note', maxlength: '40', autocomplete: 'off', value: now?.note || '' });
  const end = h('select', { id: 'status-end' }, MINUTES.map((n) => h('option', { value: String(n) }, t(n === 0 ? 'statusNoEnd' : n < 60 ? 'minutes' : n === 60 ? 'statusHour' : 'statusHours', { n: n < 60 ? n : n / 60 }))));
  const error = h('p', { class: 'error', role: 'alert' });
  const save = h('button', { class: 'btn primary', disabled: !kind }, t('save'));
  const pick = (k, minutes) => {
    kind = k;
    end.value = String(minutes);
    save.disabled = false;
    for (const b of kinds.children) b.setAttribute('aria-pressed', String(b.dataset.kind === k));
  };
  const kinds = h('div', { class: 'status-kinds', role: 'group', 'aria-label': t('status') }, KINDS.map(([k, icon, minutes]) =>
    h('button', { type: 'button', class: 'btn', 'data-kind': k, 'aria-pressed': String(k === kind), onclick: () => pick(k, minutes) }, h('span', { 'aria-hidden': 'true' }, icon), t('status_' + k))));
  // The time that is left is not one of the choices, so propose the usual one.
  if (now?.until) end.value = String(KINDS.find(([k]) => k === kind)?.[2] || 60);
  const send = async (body) => {
    error.textContent = '';
    try {
      await api('PUT', '/api/me/status', body);
    } catch (e) {
      error.textContent = errorText(e);
      return;
    }
    d.close();
    saved();
  };
  const d = dialog(t('statusMine'), h('h2', {}, t('statusMine')), kinds,
    h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); if (kind) send({ kind, note: note.value, minutes: Number(end.value) }); } },
      h('label', { for: 'status-end' }, h('strong', {}, t('statusEnd'))), end,
      h('label', { for: 'status-note' }, h('strong', {}, t('statusNote'))), note,
      h('div', { class: 'sub' }, t('statusWho')), error,
      h('div', { class: 'row even' }, save, h('button', { type: 'button', class: 'btn', onclick: () => d.close() }, t('cancel'))),
      now && h('button', { type: 'button', class: 'btn quiet', onclick: () => send({ kind: '', note: '', minutes: 0 }) }, t('statusClear'))));
}

export function myStatus(me, all, saved) {
  const s = all[me.id];
  return h('div', { class: 'row nowrap' }, statusFace(me, s),
    h('div', { class: 'grow' }, h('strong', {}, t('statusMine')), h('div', {}, statusLine(s) || h('span', { class: 'sub' }, t('statusNone')))),
    h('button', { class: 'btn', 'data-k': 'status', onclick: () => chooseStatus(s, saved) }, t(s ? 'change' : 'statusChoose')));
}

// statusCard shows your own status and that of everyone else who chose one.
// ui.allStatuses is whether a long list is open.
export function statusCard(me, players, all, ui, saved, render) {
  const order = (p) => KINDS.findIndex(([k]) => k === all[p.id].kind);
  const others = players.filter((p) => p.id !== me.id && all[p.id])
    .sort((a, b) => order(a) - order(b) || a.name.localeCompare(b.name));
  const few = ui.allStatuses || others.length <= FEW + 1 ? others : others.slice(0, FEW);
  return h('section', { class: 'gap' }, h('h2', {}, t('statusTitle')), myStatus(me, all, saved),
    others.length > 0 && h('ul', { class: 'status-list' }, few.map((p) => h('li', {}, statusFace(p, all[p.id]),
      h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, playerName(p)), h('div', {}, statusLine(all[p.id])))))),
    few.length < others.length && h('button', { class: 'btn', 'data-k': 'statuses', onclick: () => { ui.allStatuses = true; render(); } }, t('statusAll', { n: others.length })));
}
