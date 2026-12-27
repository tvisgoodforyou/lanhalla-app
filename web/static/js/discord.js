// Posting results and announcements in a Discord channel: the setup for the
// main organiser. The link of the webhook is a secret and never comes back.
import { api, ask, h, t } from './common.js';

const KINDS = [['results', 'discordResults'], ['champions', 'discordChampions'], ['announcements', 'discordAnn']];
export const discordForm = () => ({ url: '', replace: false, results: true, champions: true, announcements: false });

// discordSetup draws the panel. form keeps what is typed while the panel is redrawn.
export function discordSetup({ now, form, act, redraw, runTest }) {
  const head = [h('div', { class: 'row spread' }, h('h2', {}, t('discordTitle')), h('span', { class: 'tag ' + (now.on ? 'live' : '') }, t(now.on ? 'outsideOn' : 'outsideOff'))),
    h('div', { class: 'sub' }, t('discordHint'))];
  const save = (change) => act(() => api('PUT', '/api/admin/discord', { url: '', results: now.results, champions: now.champions, announcements: now.announcements, ...change }));
  const kinds = (from, change) => h('div', { class: 'stack', role: 'group', 'aria-label': t('discordWhat') }, h('strong', {}, t('discordWhat')),
    KINDS.map(([k, label]) => h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': 'dc-' + k, checked: from[k], onchange: (e) => change(k, e.target.checked) }), t(label))),
    h('div', { class: 'sub' }, t('discordAnnHint')));
  const link = h('div', { class: 'stack field' }, h('label', { for: 'dc-url' }, t('discordLink')),
    h('input', { id: 'dc-url', 'data-k': 'dc-url', type: 'password', required: true, maxlength: '400', autocomplete: 'new-password', autocapitalize: 'none', spellcheck: 'false', value: form.url, oninput: (e) => { form.url = e.target.value; } }),
    h('div', { class: 'sub' }, t('discordSecret')));
  const steps = h('ol', { class: 'how' }, ['discordStep1', 'discordStep2', 'discordStep3'].map((k) => h('li', {}, t(k))));
  const submit = (change) => async (e) => {
    e.preventDefault();
    if (await save({ url: form.url, ...change() })) Object.assign(form, discordForm());
  };
  if (!now.on) {
    return [head, steps, h('form', { class: 'stack', onsubmit: submit(() => ({ results: form.results, champions: form.champions, announcements: form.announcements })) },
      link, kinds(form, (k, on) => { form[k] = on; }), h('div', {}, h('button', { class: 'btn primary', 'data-k': 'dc-save' }, t('turnOn'))))];
  }
  const result = h('div', { class: 'sub', role: 'status' });
  return [head, now.problem && h('p', { class: 'notice', role: 'status' }, t('err_' + now.problem)), kinds(now, (k, on) => save({ [k]: on })),
    h('div', { class: 'row' },
      h('button', { class: 'btn', 'data-k': 'dc-test', onclick: (e) => runTest(e.target, result, '/api/admin/discord/test', 'discordOk') }, t('discordTest')),
      h('button', { class: 'btn', 'data-k': 'dc-replace', 'aria-expanded': String(form.replace), onclick: () => { form.replace = !form.replace; form.url = ''; redraw(); } }, t('discordReplace')),
      h('button', { class: 'btn', 'data-k': 'dc-off', onclick: async () => { if (await ask(t('discordOffSure'))) act(() => api('DELETE', '/api/admin/discord')); } }, t('turnOff'))),
    result,
    form.replace && h('form', { class: 'stack', onsubmit: submit(() => ({})) }, steps, link, h('div', {}, h('button', { class: 'btn primary', 'data-k': 'dc-save' }, t('save'))))];
}
