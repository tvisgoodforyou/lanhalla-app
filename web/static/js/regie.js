// The game view of the players: sharing a game as a player, and the director for
//  the organisers. The pictures themselves are in spelbeeld.js.
import { api, ask, errorText, getLang, h, icon, playerName, segmented, t } from './common.js';
import { canShare, createSharing, shareView } from './delen.js';
import { heavyNote } from './parts.js';

const secret = (label, value) => h('div', { class: 'stack' }, h('span', { class: 'sub' }, label), h('code', { class: 'secret-line' }, value));
const steps = (keys) => h('ol', { class: 'how' }, keys.map((k) => h('li', {}, t(k))));

// ---------- a player ----------

export function createMyCast(redraw) {
  let info = null; // the key, and whether there is a program to download
  let error = '';
  let busy = false;
  let obs = false;
  let plain = false; // the download, for who does not use the Store
  // The key follows the invite code, so ask for it again each time.
  async function load() {
    busy = true;
    try {
      info = await api('GET', '/api/cast?lang=' + getLang());
      error = '';
    } catch (e) {
      error = errorText(e);
    }
    busy = false;
    redraw();
  }
  const share = createSharing({ changed: redraw, auth: async () => ({ Authorization: 'Bearer ' + (await api('GET', '/api/cast')).key }) });
  const windows = /Windows/.test(navigator.userAgent);

  // From the Microsoft Store there is no warning, so that comes first.
  const download = () => h('div', { class: 'stack' },
    h('div', {}, h('a', { class: info.store ? 'btn' : 'btn primary big', 'data-k': 'castget', href: '/api/cast/program?lang=' + getLang(), download: true }, icon('download'), t('castGet'))),
    h('div', { class: 'sub' }, t('castWarning')), h('div', { class: 'sub' }, t('castKeyHint')));
  const fromStore = () => [
    h('div', { class: 'row' },
      h('a', { class: 'btn primary big', 'data-k': 'castopen', href: info.link }, t('castOpen')),
      h('a', { class: 'btn', 'data-k': 'caststore', href: info.store, target: '_blank', rel: 'noopener noreferrer' }, t('castStore'))),
    info.program && h('details', { open: plain, ontoggle: (e) => { plain = e.target.open; } }, h('summary', {}, t('castNoStore')), download())];
  const program = () => h('section', { class: 'card stack' }, h('h2', {}, t('castHow')), !windows && h('p', { class: 'notice' }, t('castOnPC')),
    steps(info?.store ? ['castStoreStep1', 'castStoreStep2', 'castStep3'] : ['castStep1', 'castStep2', 'castStep3']),
    windows && info && (info.store ? fromStore() : info.program ? download() : h('p', { class: 'notice' }, t('castNoProgram'))));

  return {
    open() { info = null; error = ''; },
    stop: () => share.on && share.stop(),
    view(now) {
      if (!info && !error && !busy) load();
      return [
        error && h('p', { class: 'error', role: 'alert' }, error),
        canShare() ? shareView(share, now.shown)
          : h('section', { class: 'card stack' }, h('div', { class: 'row spread' }, h('h2', {}, t(now.shown ? 'castShown' : now.live ? 'castLive' : 'castNotLive')), h('span', { class: 'tag ' + (now.live ? 'live' : '') }, t(now.live ? 'castTagLive' : 'outsideOff'))),
            h('div', { class: 'sub' }, t(now.live ? 'castLiveElsewhere' : 'castPrivacy'))),
        !canShare() && program(),
        h('section', { class: 'card stack' }, h('h2', {}, t('castFair')), h('div', { class: 'sub' }, t('castFairHint'))),
        info && h('details', { class: 'card stack', open: obs, ontoggle: (e) => { obs = e.target.open; } }, h('summary', {}, t('castObs')),
          h('div', { class: 'stack' }, steps(['castObs1', 'castObs2', 'castObs3']), secret(t('castServer'), `${location.origin}/api/cast/whip`), secret('Bearer Token', info.key))),
      ];
    },
  };
}

// ---------- the organisers ----------

const form = { platform: '', key: '', studio: '' };
const NAMES = { twitch: 'Twitch', youtube: 'YouTube' };
export const castKey = (S) => JSON.stringify([S.cast, S.players, form.platform, form.studio]);

export function castView({ S, act, redraw, here }) {
  const now = S.cast;
  const head = [h('div', { class: 'row spread' }, h('h2', {}, t('cast')), h('span', { class: 'tag ' + (now.on ? 'live' : '') }, t(now.on ? 'outsideOn' : 'outsideOff'))), h('div', { class: 'sub' }, t('castHint')), heavyNote(S.machine, 'cast')];
  const flip = (on) => act(() => api('PUT', '/api/admin/cast', { on }));
  if (!now.on) {
    return [head, S.owner && !now.ready && h('p', { class: 'notice' }, t('err_cast_missing')),
      S.owner ? h('div', {}, h('button', { class: 'btn primary', 'data-k': 'caston', disabled: !now.ready, onclick: () => flip(true) }, t('turnOn'))) : h('div', { class: 'sub' }, t('castOwner'))];
  }
  const direct = (change) => act(() => api('PUT', '/api/admin/cast/director', { pins: now.pins, two: now.two, seconds: now.seconds, onScreen: now.onScreen, ...change }));
  const pin = (id) => {
    if (now.pins.includes(id)) return direct({ pins: now.pins.filter((x) => x !== id) });
    return direct({ pins: now.two ? [...now.pins, id].slice(-2) : [id] });
  };
  const people = S.players.filter((p) => now.online.includes(p.id) || now.pins.includes(p.id));
  const toggle = (key, title, hint, on, onclick) => h('li', {}, h('div', { class: 'grow' }, t(title), h('div', { class: 'sub' }, t(hint))),
    h('button', { class: 'switch', type: 'button', role: 'switch', 'data-k': key, 'aria-checked': String(on), 'aria-label': t(title), onclick }));
  return [head,
    now.problem ? h('p', { class: 'notice', role: 'alert' }, t('err_' + now.problem)) : !now.running && h('p', { class: 'notice', role: 'status' }, t('castStarting')),
    segmented([[false, t('castOne')], [true, t('castTwo')]], now.two, (two) => direct({ two, pins: two ? now.pins : now.pins.slice(0, 1) }), 'casttwo', t('castLayout')),
    h('div', { class: 'stack' }, h('strong', {}, t('castWho')), h('div', { class: 'sub' }, t(now.pins.length ? 'castPinned' : 'castAuto')),
      people.length ? h('ul', { class: 'plain-list' }, people.map((p) => h('li', {},
        h('div', { class: 'grow' }, playerName(p), h('div', { class: 'sub' }, t(!now.online.includes(p.id) ? 'castGone' : now.shown.includes(p.id) ? 'castNow' : 'castReady'))),
        h('button', { class: 'btn small-btn ' + (now.pins.includes(p.id) ? 'on' : ''), 'data-k': 'castpin' + p.id, 'aria-pressed': String(now.pins.includes(p.id)), 'aria-label': `${t('castPin')}: ${playerName(p)}`, onclick: () => pin(p.id) }, t('castPin')))))
        : h('p', { class: 'notice' }, t('castNobody')),
      now.pins.length > 0 && h('div', {}, h('button', { class: 'btn small-btn', 'data-k': 'castauto', onclick: () => direct({ pins: [] }) }, t('castBackAuto')))),
    h('div', { class: 'stack field' }, h('label', { for: 'cast-sec' }, t('castTurn')), h('select', { id: 'cast-sec', 'data-k': 'castsec', value: String(now.seconds), onchange: (e) => direct({ seconds: Number(e.target.value) }) },
      [...new Set([10, 20, 30, 60, 120, now.seconds])].sort((a, b) => a - b).map((n) => h('option', { value: String(n) }, t('castSeconds', { n }))))),
    h('ul', { class: 'plain-list' }, toggle('castscreen', 'castScreen', 'castScreenHint', now.onScreen, () => direct({ onScreen: !now.onScreen }))),
    S.owner && broadcast(now, act, redraw, here),
    h('div', { class: 'sub' }, t('castDelay')),
    S.owner && h('div', {}, h('button', { class: 'btn', 'data-k': 'castoff', onclick: async () => { if (!now.online.length || await ask(t('castOffSure'))) flip(false); } }, t('turnOff')))];
}

// The broadcast: OBS on this PC sends once, and it goes to every platform with a key.
function broadcast(now, act, redraw, here) {
  const line = ({ name, set, state }) => h('li', {}, h('div', { class: 'grow' }, NAMES[name],
    h('div', { class: 'sub' }, t(!set ? 'castKeyNone' : state === 'forwarding' ? 'castSending' : state === 'error' ? 'castSendError' : 'castKeySet'))),
  h('div', { class: 'row' }, h('button', { class: 'btn small-btn', 'data-k': 'castkey' + name, 'aria-label': `${t(set ? 'change' : 'castKeyAdd')}: ${NAMES[name]}`, onclick: () => { form.platform = form.platform === name ? '' : name; form.key = ''; redraw(); } }, t(set ? 'change' : 'castKeyAdd')),
    set && h('button', { class: 'btn small-btn', 'data-k': 'castkeydel' + name, 'aria-label': `${t('remove')}: ${NAMES[name]}`, onclick: async () => { if (await ask(t('castKeyDelSure', { x: NAMES[name] }))) act(() => api('DELETE', '/api/admin/cast/keys/' + name)); } }, t('remove'))));
  return h('div', { class: 'stack' }, h('strong', {}, t('castOut')), h('div', { class: 'sub' }, t('castOutHint')),
    h('ul', { class: 'plain-list' }, now.targets.map(line)),
    form.platform && h('form', { class: 'stack', onsubmit: async (e) => {
      e.preventDefault();
      if (await act(() => api('PUT', '/api/admin/cast/keys/' + form.platform, { key: form.key }))) {
        Object.assign(form, { platform: '', key: '' });
        redraw();
      }
    } }, h('div', { class: 'stack field' }, h('label', { for: 'cast-key' }, t('castKey', { x: NAMES[form.platform] })),
      h('input', { id: 'cast-key', 'data-k': 'cast-key', type: 'password', required: true, maxlength: '200', autocomplete: 'new-password', autocapitalize: 'none', spellcheck: 'false', value: form.key, oninput: (e) => { form.key = e.target.value; } }),
      h('div', { class: 'sub' }, t('castKeySecret'))), h('div', {}, h('button', { class: 'btn primary', 'data-k': 'castkeysave' }, t('save')))),
    now.targets.some((x) => x.set) && (form.studio
      ? [steps(['castOut1', 'castOut2', 'castOut3']), secret(t('castServer'), form.studio)]
      : here && h('div', {}, h('button', { class: 'btn small-btn', 'data-k': 'caststudio', onclick: () => act(async () => { form.studio = (await api('GET', '/api/admin/cast/studio')).server; redraw(); }) }, t('castStudio')))));
}
