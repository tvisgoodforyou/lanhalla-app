// Logging in with Google or Discord, for players and for other admins. Someone
// first logs in with a code and links the account; after that it is enough.
import { api, ask, h, t } from './common.js';

const NAMES = { google: 'Google', discord: 'Discord' };
const RESULTS = ['linked', 'unknown', 'taken', 'cancelled', 'failed'];

// ssoResult reads how it went, after coming back from Google or Discord.
export function ssoResult() {
  const word = new URLSearchParams(location.hash.slice(1)).get('sso');
  if (word === null) return '';
  history.replaceState(null, '', location.pathname);
  return RESULTS.includes(word) ? word : '';
}

export const ssoText = (word) => (word ? t('sso_' + word) : '');

async function go(name, admin, link) {
  const { url } = await api('POST', `/api/sso/${name}/start`, { admin, link });
  location.assign(url);
}

// ssoLogin are the buttons below the field for the code.
export function ssoLogin(names, admin, run) {
  return names.length > 0 && h('div', { class: 'stack' },
    names.map((n) => h('button', { class: 'btn', type: 'button', 'data-k': 'sso' + n, onclick: () => run(() => go(n, admin, false)) }, t('ssoWith', { x: NAMES[n] }))),
    h('div', { class: 'sub' }, t('ssoFirst')));
}

// ssoLinks is where someone who is logged in links or unlinks an account.
export function ssoLinks(links, admin, run) {
  const names = Object.keys(NAMES).filter((n) => n in links);
  return names.length > 0 && h('div', { class: 'stack' }, h('strong', {}, t('ssoFaster')), h('div', { class: 'sub' }, t('ssoLinkHint')),
    h('div', { class: 'row' }, names.map((n) => h('button', { class: 'btn', 'data-k': 'link' + n, onclick: async () => {
      if (!links[n]) run(() => go(n, admin, true));
      else if (await ask(t('ssoUnlinkSure', { x: NAMES[n] }))) run(() => api('DELETE', `/api/${admin ? 'admin/' : ''}me/sso/${n}`));
    } }, t(links[n] ? 'ssoUnlink' : 'ssoLink', { x: NAMES[n] })))));
}

// The setup for the main organiser: what to do at Google or Discord, step by step.
const GUIDE = {
  google: { url: 'https://console.cloud.google.com/auth/clients', steps: ['ssoGoogle1', 'ssoGoogle2', 'ssoGoogle3'], after: 'ssoGoogleAfter' },
  discord: { url: 'https://discord.com/developers/applications', steps: ['ssoDiscord1', 'ssoDiscord2', 'ssoDiscord3'], after: 'ssoDiscordAfter' },
};

// ssoSetup draws the panel. form keeps what is typed while the panel is redrawn.
export function ssoSetup({ keys, base, form, act, redraw, copyButton, runTest }) {
  const name = form.name;
  const set = keys[name] !== '';
  const { url, steps, after } = GUIDE[name];
  const redirect = `${base}/api/sso/${name}/callback`;
  const tag = (n) => h('span', { class: 'tag ' + (keys[n] ? 'live' : '') }, `${NAMES[n]}: ${t(keys[n] ? 'outsideOn' : 'outsideOff')}`);
  const input = (key, label, attrs) => h('div', { class: 'stack field' }, h('label', { for: 'sso-' + key }, t(label)),
    h('input', { id: 'sso-' + key, 'data-k': 'sso-' + key, required: true, maxlength: '250', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', ...attrs, value: form[key], oninput: (e) => { form[key] = e.target.value; } }));
  const head = [h('div', { class: 'row spread' }, h('h2', {}, t('ssoTitle')), h('div', { class: 'row' }, Object.keys(NAMES).map(tag))), h('div', { class: 'sub' }, t('ssoHint'))];
  if (!base) return [head, h('p', { class: 'notice' }, t('ssoNeedsOutside'))];
  const pick = h('div', { class: 'seg', role: 'group', 'aria-label': t('ssoTitle') }, Object.entries(NAMES).map(([n, label]) =>
    h('button', { type: 'button', 'data-k': 'ssopick' + n, 'aria-pressed': String(n === name), onclick: () => { Object.assign(form, { name: n, id: '', secret: '' }); redraw(); } }, label)));
  const address = h('div', { class: 'stack' }, h('strong', {}, t('ssoRedirect')), h('code', { class: 'wrap' }, redirect), h('div', {}, copyButton(redirect, t('ssoRedirect'))));
  if (set) {
    const result = h('div', { class: 'sub', role: 'status' });
    return [head, pick, address, h('div', { class: 'sub wrap' }, `${t('ssoID')}: ${keys[name]}`),
      h('div', { class: 'row' },
        h('button', { class: 'btn', 'data-k': 'ssotest', onclick: (e) => runTest(e.target, result, `/api/admin/sso/${name}/test`, 'ssoOk') }, t('ssoTest')),
        h('button', { class: 'btn', 'data-k': 'ssooff', onclick: async () => { if (await ask(t('ssoOffSure', { x: NAMES[name] }))) act(() => api('DELETE', '/api/admin/sso/' + name)); } }, t('turnOff'))),
      result, h('div', { class: 'sub' }, t(after))];
  }
  return [head, pick,
    h('ol', { class: 'how' }, h('li', {}, h('a', { href: url, target: '_blank', rel: 'noopener' }, url.slice(8)), h('div', {}, t(steps[0]))), h('li', {}, t(steps[1])),
      h('li', {}, address), h('li', {}, t(steps[2]))),
    h('form', { class: 'stack', onsubmit: async (e) => {
      e.preventDefault();
      if (await act(() => api('PUT', '/api/admin/sso/' + name, { id: form.id, secret: form.secret }))) Object.assign(form, { id: '', secret: '' });
    } }, input('id', 'ssoID'), input('secret', 'ssoSecret', { type: 'password', autocomplete: 'new-password' }), h('div', { class: 'sub' }, t('ssoSecretHint')),
    h('div', {}, h('button', { class: 'btn primary', 'data-k': 'ssosave' }, t('turnOn'))))];
}
