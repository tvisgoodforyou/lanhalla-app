// Back-ups: making one, putting one back, and a second place to keep them.
import { api, dayOf, h, t, timeOf } from './common.js';

const when = (s) => `${dayOf(s)}, ${timeOf(s)}`;
function size(n) {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)} GB`;
  return n >= 1e6 ? `${Math.round(n / 1e6)} MB` : `${Math.max(1, Math.round(n / 1e3))} kB`;
}

// fromFile is a button that reads a backup from a file, shows what is in it and
// puts it back after a yes.
export function fromFile({ act, ask, restored }) {
  const input = h('input', { type: 'file', accept: '.zip', hidden: true, 'data-k': 'bk-input', onchange: async () => {
    const file = input.files[0];
    if (!file) return;
    let found;
    button.disabled = true;
    const ok = await act(async () => { found = await api('PUT', '/api/admin/backup-upload', file); });
    button.disabled = false;
    input.value = '';
    if (!ok || !(await ask(t('backupSure', { x: found.party || '?', n: found.players, d: when(found.created) })))) return;
    if (await act(() => api('POST', '/api/admin/backup-upload/restore', {}))) restored();
  } });
  const button = h('button', { class: 'btn', type: 'button', 'data-k': 'bk-file', onclick: () => input.click() }, t('backupFromFile'));
  return h('div', {}, button, input);
}

export function backupsView(data, tools) {
  const { act, ask, restored } = tools;
  const put = async (x) => {
    if (await ask(t('backupBackSure', { d: when(x.created) })) && await act(() => api('POST', `/api/admin/backups/${x.name}/restore`, {}))) restored();
  };
  const make = async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    await act(() => api('POST', '/api/admin/backups', {}));
    b.disabled = false;
  };
  const dir = h('input', { id: 'bk-dir', value: data.dir, maxlength: '200', autocomplete: 'off', spellcheck: 'false', placeholder: 'E:\\Lanhalla' });
  const last = data.items[0];
  return [
    h('div', { class: 'row spread' }, h('div', { class: 'grow' }, h('h2', {}, t('backups')),
      h('div', { class: 'sub', role: 'status' }, last ? t('backupLast', { d: when(last.created) }) : t('backupNone'))),
    h('button', { class: 'btn primary', 'data-k': 'bk-make', onclick: make }, t('backupMake'))),
    data.problem && h('p', { class: 'notice', role: 'alert' }, t('err_' + data.problem)),
    h('p', { class: 'sub' }, t('backupHint')),
    h('details', {}, h('summary', { 'data-k': 'bk-more' }, t('backupMore')), h('div', { class: 'stack gap' },
      data.items.length > 0 && h('ul', { class: 'plain-list' }, data.items.map((x) => h('li', {},
        h('span', { class: 'grow' }, when(x.created), h('div', { class: 'sub' }, size(x.size))),
        h('a', { class: 'btn small-btn', href: '/api/admin/backups/' + x.name, download: x.name, 'data-k': 'dl' + x.name, 'aria-label': `${t('download')}: ${when(x.created)}` }, t('download')),
        h('button', { class: 'btn small-btn', 'data-k': 'put' + x.name, 'aria-label': `${t('backupBack')}: ${when(x.created)}`, onclick: () => put(x) }, t('backupBack'))))),
      h('div', { class: 'stack' }, h('strong', {}, t('backupElsewhere')), h('div', { class: 'row' }, fromFile(tools))),
      h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); act(() => api('PUT', '/api/admin/backup-folder', { dir: dir.value })); } },
        h('label', { for: 'bk-dir' }, t('backupDir')), h('div', { class: 'row' }, h('div', { class: 'grow' }, dir), h('button', { class: 'btn' }, t('save'))),
        h('div', { class: 'sub' }, t('backupDirHint'))))),
  ];
}
