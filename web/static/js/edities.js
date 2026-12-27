// The editions in the settings: starting the next one, looking back, and
// deleting one. Only the main organiser can start and delete.
import { api, dateRange, dialog, face, h, icon, playerName, t } from './common.js';
import { createPlace } from './kaart.js';
import { createHall } from './hall.js';

const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
const same = (x) => x.trim().replace(/\s+/g, ' ').toLowerCase();

// nextName counts on: "LAN Party 2027" becomes "LAN Party 2028", "Club 4"
// becomes "Club 5".
export const nextName = (name) => (/\d+/.test(name) ? name.replace(/(\d+)(?!.*\d)/, (n) => String(Number(n) + 1)) : `${name} 2`).slice(0, 40);

// createEditions gives the panel. tools are get (the state), act, errorBox and
// clearError of the management page, and matchList to show old matches.
export function createEditions({ get, isOn, act, errorBox, clearError, matchList }) {
  const hall = createHall({ admin: true, matchList, isOn });

  function field(id, key, input) {
    return h('div', { class: 'stack field' }, h('label', { for: id }, t(key)), input);
  }

  function start() {
    clearError();
    const S = get();
    const now = S.edition;
    const long = Math.round((Date.parse(now.to) - Date.parse(now.from)) / 864e5);
    const from = new Date();
    const name = h('input', { id: 'e-name', maxlength: '40', required: true, autocomplete: 'off', value: nextName(now.name) });
    const first = h('input', { id: 'e-from', type: 'date', required: true, value: iso(from) });
    const last = h('input', { id: 'e-to', type: 'date', required: true, value: iso(new Date(from.getFullYear(), from.getMonth(), from.getDate() + long)) });
    first.addEventListener('change', () => { if (first.value > last.value) last.value = first.value; });
    const where = { place: now.place, pin: now.pin };
    const people = [...S.players, ...S.absent];
    const who = h('fieldset', {}, h('legend', {}, t('editionWho')), people.map((p) => h('label', { class: 'check' },
      h('input', { type: 'checkbox', value: String(p.id), checked: S.players.includes(p) }), playerName(p))));
    const left = S.matches.filter((m) => m.status !== 'done').length;
    const yes = h('button', { class: 'btn primary', form: 'e-form', 'data-k': 'estart' }, t('editionStart'));
    // The box for the place has a form of its own, so it cannot be inside this one.
    const form = h('form', { id: 'e-form', class: 'stack gap', onsubmit: async (e) => {
      e.preventDefault();
      yes.disabled = true;
      const players = [...who.querySelectorAll('input:checked')].map((x) => Number(x.value));
      if (await act(() => api('POST', '/api/admin/editions', { after: now.id, name: name.value, from: first.value, to: last.value, ...where, players }))) d.close();
      yes.disabled = false;
    } }, field('e-name', 'editionName', name), h('div', { class: 'row even' }, field('e-from', 'from', first), field('e-to', 'to', last)));
    const d = h('dialog', { class: 'sheet', onclose: () => d.remove() }, h('div', { class: 'stack gap' },
      h('h2', {}, t('editionNew')), h('p', {}, t('editionNewHint', { x: now.name })),
      left > 0 && h('p', { class: 'notice' }, t('editionOpen', { n: left })),
      form, createPlace(where, () => {}), people.length > 0 && who, errorBox(),
      h('div', { class: 'row' }, yes, h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
    document.body.append(d);
    d.showModal();
    name.select();
  }

  // look opens an old edition in a window over the settings.
  function look(e) {
    const v = hall.view(e, () => d.close());
    const d = h('dialog', { class: 'sheet', 'aria-label': e.name, onclose: () => d.remove() }, v.el);
    document.body.append(d);
    d.showModal();
  }

  function remove(e) {
    clearError();
    const input = h('input', { id: 'e-wipe', autocomplete: 'off', maxlength: '60', oninput: () => { yes.disabled = same(input.value) !== same(e.name); } });
    const yes = h('button', { class: 'btn danger', disabled: true, 'data-k': 'ewipe' }, t('deleteLanYes'));
    const d = h('dialog', { onclose: () => d.remove() }, h('form', { class: 'stack gap', onsubmit: async (x) => {
      x.preventDefault();
      if (yes.disabled) return;
      yes.disabled = true;
      if (await act(() => api('DELETE', '/api/admin/editions/' + e.id, { name: input.value }))) d.close();
      else yes.disabled = false;
    } }, h('h2', {}, t('editionDelete')), h('p', {}, t('editionDeleteWarn'), ' ', e.active && t('editionDeleteBack')), e.debts > 0 && h('p', { class: 'notice' }, t('editionDebts', { n: e.debts })),
    h('div', { class: 'stack' }, h('label', { for: 'e-wipe' }, t('editionDeleteType')), h('strong', { class: 'wrap' }, e.name), input),
    errorBox(), h('div', { class: 'row' }, yes, h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
    document.body.append(d);
    d.showModal();
  }

  // panel draws the list. editions come along with the state of the page.
  function panel() {
    const { editions, owner } = get();
    return [h('div', { class: 'row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('editions')), h('div', { class: 'sub' }, t('editionsHint'))),
      owner && h('button', { class: 'btn primary', 'data-k': 'enew', onclick: start }, icon('plus'), t('editionNew'))),
    h('ul', { class: 'plain-list' }, editions.map((e) => h('li', {},
      h('div', { class: 'grow' }, e.name, h('div', { class: 'sub' }, dateRange(e.from, e.to))),
      e.active ? h('span', { class: 'tag' }, t('fameNow')) : h('button', { class: 'btn small-btn', 'data-k': 'elook' + e.id, 'aria-label': `${t('fameOpen')}: ${e.name}`, onclick: () => look(e) }, t('fameOpen')),
      owner && editions.length > 1 && h('button', { class: 'btn quiet square', 'data-k': 'edel' + e.id, 'aria-label': `${t('remove')}: ${e.name}`, title: t('remove'), onclick: () => remove(e) }, icon('trash')))))];
  }

  // absentView lists who belongs to the organisation but does not take part.
  function absentView() {
    const { absent } = get();
    return absent.length > 0 && h('div', { class: 'stack' }, h('h2', {}, t('absent')), h('ul', { class: 'plain-list panel' }, absent.map((p) => h('li', {},
      face(p, '', '/api/admin/players'), h('span', { class: 'grow' }, playerName(p)),
      h('button', { class: 'btn small-btn', 'data-k': 'join' + p.id, 'aria-label': `${t('takePart')}: ${p.name}`, onclick: () => takePart(p, true) }, t('takePart'))))));
  }
  const takePart = (p, on) => act(() => api('PUT', `/api/admin/players/${p.id}/takes-part`, { on }));

  return { panel, absentView, takePart };
}
