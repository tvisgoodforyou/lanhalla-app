// The part of the profile that others see: the photo and the clan tag.
import { api, ApiError, face, h, playerName, t } from './common.js';

const SIZE = 640;

// square keeps the middle of a photo and makes it small on the phone itself.
// That also turns it the right way up and removes the location.
async function square(file) {
  const url = URL.createObjectURL(file);
  const img = new Image();
  try {
    img.src = url;
    await img.decode();
  } catch {
    throw new ApiError('bad_photo', 0);
  } finally {
    URL.revokeObjectURL(url);
  }
  const from = Math.min(img.naturalWidth, img.naturalHeight);
  const size = String(Math.min(SIZE, from));
  const c = h('canvas', { width: size, height: size });
  const g = c.getContext('2d');
  g.fillStyle = '#fff';
  g.fillRect(0, 0, c.width, c.height);
  g.drawImage(img, (img.naturalWidth - from) / 2, (img.naturalHeight - from) / 2, from, from, 0, 0, c.width, c.height);
  const out = await new Promise((resolve) => { c.toBlob(resolve, 'image/jpeg', 0.9); });
  if (!out) throw new ApiError('bad_photo', 0);
  return out;
}

// ui.clan is what someone is typing, so that a refresh does not wipe it out.
export function profileCard(me, ui, act) {
  const file = h('input', { type: 'file', accept: 'image/*', hidden: true, onchange: () => {
    const f = file.files[0];
    if (f) act(async () => api('PUT', '/api/me/photo', await square(f)));
  } });
  const save = (e) => {
    e.preventDefault();
    act(async () => {
      await api('PUT', '/api/me/clan', { clan: ui.clan ?? me.clan ?? '' });
      ui.clan = null;
    });
  };
  return h('section', {},
    h('div', { class: 'row' }, face(me, 'avatar'),
      h('div', { class: 'grow' }, h('h2', {}, playerName(me)), h('div', { class: 'sub' }, t('since', { y: me.since })))),
    h('div', { class: 'row' }, file,
      h('button', { class: 'btn', 'data-k': 'photo', onclick: () => file.click() }, t(me.photo ? 'photoChange' : 'photoAdd')),
      me.photo && h('button', { class: 'btn quiet', 'data-k': 'photo-off', onclick: () => act(() => api('DELETE', '/api/me/photo')) }, t('photoDelete'))),
    h('form', { class: 'stack', onsubmit: save },
      h('label', { for: 'clan' }, h('strong', {}, t('clan'))),
      h('div', { class: 'row nowrap' },
        h('input', { id: 'clan', 'data-k': 'clan', value: ui.clan ?? me.clan ?? '', maxlength: '8', autocomplete: 'off', spellcheck: 'false', 'aria-describedby': 'clan-hint', oninput: (e) => { ui.clan = e.target.value; } }),
        h('button', { class: 'btn', 'data-k': 'clan-save' }, t('save'))),
      h('div', { class: 'sub', id: 'clan-hint' }, t('clanHint', { x: me.name }))),
    h('p', { class: 'sub' }, t('photoWho')));
}
