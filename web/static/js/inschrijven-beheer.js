// Signing up before the LAN party, on the page with players: who asks to join,
// the link to share, and loading a list from an online form.
import { api, ask, dayOf, dialog, getLang, h, icon, mount, t } from './common.js';
import { decodeCSV, guessColumns, parseCSV } from './csv.js';

const COLUMNS = [['name', 'suName'], ['days', 'suColDays'], ['games', 'suColGames'], ['note', 'suColNote']];
const MAX_ROWS = 200;

// Days are dates from the page, or whatever was typed in a list.
const daysText = (days) => (/^\d{4}-\d\d-\d\d(,\d{4}-\d\d-\d\d)*$/.test(days) ? days.split(',').map(dayOf).join(', ') : days);

export const newSignups = (S) => (S.signup?.list || []).filter((x) => x.status === 'new').length;

// createSignups gives the panel. tools are get (the state), act, setError,
// makeCode (shows a code to hand out), copyButton and root (the address that
// people can open).
export function createSignups({ get, act, setError, makeCode, copyButton, root }) {
  const top = h('div', { class: 'stack' });
  const lists = h('div', { class: 'stack' });
  const settings = h('div', { class: 'stack' });
  const loader = h('div', { class: 'stack' });
  const settingsBox = h('details', {}, h('summary', {}), settings);
  const loadBox = h('details', {}, h('summary', {}), loader);
  const el = h('section', { class: 'panel stack' }, top, lists, settingsBox, loadBox);
  let left = 0; // how many could not be approved together
  let file = null; // the list that was picked: { rows, columns }
  let loaded = null; // how loading went
  let drawnFor = '';

  const link = () => `${root()}inschrijven#k=${get().signup.set.key}`;

  async function approve(ids) {
    await act(async () => {
      const got = await api('POST', '/api/admin/signup/approve', { ids });
      left = got.left;
      for (const c of got.codes) await makeCode(c);
    });
  }
  const change = (x, method, what = '', body = undefined) => { left = 0; return act(() => api(method, `/api/admin/signups/${x.id}${what}`, body)); };

  async function showQR() {
    setError('');
    const text = link();
    await act(async () => {
      const qr = await api('POST', '/api/admin/qr', { text });
      const d = dialog(t('suQR'), h('h2', {}, t('suQR')), h('div', { class: 'invite' },
        h('svg', { class: 'qr', viewBox: `-3 -3 ${qr.size + 6} ${qr.size + 6}`, role: 'img', 'aria-label': t('suQR') }, h('path', { d: qr.path }))),
      h('div', { class: 'small wrap' }, text), h('button', { class: 'btn', onclick: () => d.close() }, t('close')));
    });
  }

  function rename(x) {
    setError('');
    const input = h('input', { id: 'su-rename', maxlength: '24', required: true, autocomplete: 'off', value: x.name });
    const d = dialog(t('suRename'), h('h2', {}, t('suRename')), h('form', { class: 'stack', onsubmit: async (e) => {
      e.preventDefault();
      if (await change(x, 'PUT', '', { name: input.value })) d.close();
    } }, h('label', { for: 'su-rename' }, t('playerName')), input, h('p', { class: 'error', role: 'alert' }),
    h('div', { class: 'row' }, h('button', { class: 'btn primary' }, t('save')), h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
    input.select();
  }

  const about = (x) => [
    (x.days || x.games) && h('div', { class: 'sub wrap' }, [daysText(x.days), x.games].filter(Boolean).join(' · ')),
    x.note && h('div', { class: 'sub wrap' }, h('strong', {}, t('suColNote')), ': ', x.note),
  ];

  function person(x) {
    const nameTaken = x.taken && x.via === 'link';
    return h('li', {}, h('div', { class: 'grow' }, h('span', { class: 'wrap' }, x.name), ' ',
      x.status === 'waiting' && h('span', { class: 'tag' }, t('suTagWaiting')), x.via !== 'link' && (x.via === 'player' || x.taken) && h('span', { class: 'tag' }, t('suTagKnown')),
      about(x)),
    nameTaken
      ? h('button', { class: 'btn small-btn', 'data-k': 'suname' + x.id, 'aria-label': `${t('suRename')}: ${x.name}`, onclick: () => rename(x) }, t('suRename'))
      : h('button', { class: 'btn primary small-btn', 'data-k': 'suok' + x.id, 'aria-label': `${t('suApprove')}: ${x.name}`, onclick: () => approve([x.id]) }, t('suApprove')),
    h('button', { class: 'btn small-btn', 'data-k': 'suno' + x.id, 'aria-label': `${t('suRefuse')}: ${x.name}`, onclick: async () => { if (await ask(t('suRefuseSure', { x: x.name }))) change(x, 'POST', '/refuse', {}); } }, t('suRefuse')),
    nameTaken && h('p', { class: 'notice' }, t('err_signup_name')));
  }

  function drawTop() {
    const { signup, outsideURL, outsideTemporary } = get();
    const { takes, over, set } = signup;
    mount(top, h('div', { class: 'row spread' }, h('h2', {}, t('suPanel')), h('span', { class: 'tag ' + (takes ? 'live' : '') }, t(takes ? 'suIsOpen' : 'suIsClosed'))),
      h('div', { class: 'sub' }, over ? t('err_signup_over') : takes ? t('suOpenUntil', { x: dayOf(set.until) }) : t('suHint')),
      takes && h('div', { class: 'row' }, copyButton(link(), t('suPanel'), !root()),
        h('button', { class: 'btn small-btn', 'data-k': 'suqr', disabled: !root(), onclick: showQR }, t('suQR')),
        h('button', { class: 'btn small-btn', 'data-k': 'sukey', onclick: async () => { if (await ask(t('suNewLinkSure'))) act(() => api('POST', '/api/admin/signup/key', {})); } }, t('renewLink'))),
      takes && !outsideURL && h('p', { class: 'notice' }, t('suLocal')),
      takes && outsideTemporary && h('p', { class: 'notice' }, t('suTemporary')));
  }

  function drawLists() {
    const { list } = get().signup;
    const by = (...st) => list.filter((x) => st.includes(x.status));
    const [asking, yes, no] = [by('new', 'waiting'), by('approved'), by('refused')];
    const ready = asking.filter((x) => x.status === 'new' && !(x.taken && x.via === 'link'));
    const open = [...lists.querySelectorAll('details[open]')].map((d) => d.dataset.k);
    const more = (key, title, rows, draw) => rows.length > 0 && h('details', { 'data-k': key, open: open.includes(key) }, h('summary', {}, t(title, { n: rows.length })), h('ul', { class: 'plain-list' }, rows.map(draw)));
    mount(lists, left > 0 && h('p', { class: 'notice', role: 'status' }, t('suLeft', { n: left })),
      asking.length > 0 && [h('div', { class: 'row spread' }, h('strong', {}, t('suAsking', { n: asking.length })),
        ready.length > 1 && h('button', { class: 'btn small-btn', 'data-k': 'suall', onclick: () => approve(ready.map((x) => x.id)) }, t('suApproveAll', { n: ready.length }))),
      h('ul', { class: 'plain-list' }, asking.map(person))],
      more('suyes', 'suYesList', yes, (x) => h('li', {}, h('div', { class: 'grow' }, x.name, about(x), x.collect && h('div', { class: 'sub' }, t('suNotYet'))))),
      more('suno', 'suNoList', no, (x) => h('li', {}, h('span', { class: 'grow' }, x.name),
        h('button', { class: 'btn small-btn', 'data-k': 'suok' + x.id, onclick: () => approve([x.id]) }, t('suStill')),
        h('button', { class: 'btn quiet square', 'data-k': 'sudel' + x.id, 'aria-label': `${t('remove')}: ${x.name}`, title: t('remove'), onclick: () => change(x, 'DELETE') }, icon('trash')))));
  }

  function drawSettings() {
    const { signup, edition } = get();
    const { set, days, over } = signup;
    const until = h('input', { id: 'su-until', type: 'date', required: true, value: set.until, max: edition.to });
    const places = h('input', { id: 'su-places', type: 'number', min: '0', max: '200', inputmode: 'numeric', value: set.places ? String(set.places) : '', placeholder: t('suNoLimit') });
    const check = (key, title) => h('label', { class: 'check' }, h('input', { type: 'checkbox', id: 'su-' + key, checked: set.ask[key] }), t(title));
    const save = (open) => act(() => api('PUT', '/api/admin/signup', { open, until: until.value, places: Number(places.value) || 0,
      ask: Object.fromEntries(['days', 'games', 'note'].map((k) => [k, Boolean(document.getElementById('su-' + k)?.checked)])) }));
    const field = (label, input) => h('div', { class: 'stack field' }, h('label', { for: input.id }, t(label)), input);
    settingsBox.querySelector('summary').textContent = t('settings');
    mount(settings, h('form', { class: 'stack', onsubmit: (e) => { e.preventDefault(); save(true); } },
      h('div', { class: 'row even' }, field('suLastDay', until), field('suPlaces', places)),
      h('fieldset', {}, h('legend', {}, t('suAskFor')), days && check('days', 'suColDays'), check('games', 'suColGames'), check('note', 'suColNote')),
      h('div', { class: 'sub' }, t('suErase')),
      h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'suopen', disabled: over }, t(set.open ? 'save' : 'suTurnOn')),
        set.open && h('button', { class: 'btn', type: 'button', 'data-k': 'suclose', onclick: () => save(false) }, t('suTurnOff')))));
  }

  async function pick(e) {
    const f = e.target.files[0];
    if (!f) return;
    setError('');
    loaded = null;
    file = null;
    const text = f.size <= 2e6 ? decodeCSV(new Uint8Array(await f.arrayBuffer())) : '';
    const rows = parseCSV(text);
    if (rows.length < 2) setError(t('suBadFile'));
    else file = { rows, columns: guessColumns(rows) };
    drawLoader();
  }

  function drawLoader() {
    loadBox.querySelector('summary').textContent = t('suLoad');
    const cell = (row, what) => (file.columns[what] < 0 ? '' : row[file.columns[what]] || '');
    const body = file?.rows.slice(1).filter((r) => cell(r, 'name')) || [];
    const send = () => act(async () => {
      loaded = { added: 0, skipped: 0 };
      for (let i = 0; i < body.length; i += MAX_ROWS) {
        const got = await api('POST', '/api/admin/signup/list', { rows: body.slice(i, i + MAX_ROWS).map((r) => Object.fromEntries(COLUMNS.map(([what]) => [what, cell(r, what)]))) });
        loaded.added += got.added;
        loaded.skipped += got.skipped;
      }
      file = null;
      drawLoader();
    });
    mount(loader, h('div', { class: 'sub' }, t('suLoadHow')),
      h('div', { class: 'stack' }, h('label', { for: 'su-file' }, t('suFile')), h('input', { id: 'su-file', 'data-k': 'su-file', type: 'file', accept: '.csv,.tsv,.txt,text/csv', disabled: get().signup.over, onchange: pick })),
      file && [h('div', { class: 'row even' }, COLUMNS.map(([what, title]) => h('div', { class: 'stack field' }, h('label', { for: 'su-col-' + what }, t(title)),
        h('select', { id: 'su-col-' + what, 'data-k': 'su-col-' + what, value: String(file.columns[what]), onchange: (e) => { file.columns[what] = Number(e.target.value); drawLoader(); } },
          h('option', { value: '-1' }, t('suNoColumn')), file.rows[0].map((x, i) => h('option', { value: String(i) }, x || String(i + 1))))))),
      h('div', { class: 'sub' }, t('suOnlyThese')),
      body.length > 0 && h('div', { class: 'scroll' }, h('table', {}, h('thead', {}, h('tr', {}, COLUMNS.map(([, title]) => h('th', { scope: 'col' }, t(title))))),
        h('tbody', {}, body.slice(0, 5).map((r) => h('tr', {}, COLUMNS.map(([what]) => h('td', { class: 'wrap' }, cell(r, what)))))))),
      h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'suload', disabled: !body.length, onclick: send }, t('suLoadGo', { n: body.length })))],
      loaded && h('p', { class: 'notice', role: 'status' }, t('suLoaded', { n: loaded.added, m: loaded.skipped })));
  }

  // draw leaves the forms alone unless their own settings changed, so that a
  // refresh never wipes out what someone is filling in.
  function draw(all) {
    const S = get();
    el.hidden = !S.signup;
    if (!S.signup) return;
    drawTop();
    drawLists();
    const { set, days, over } = S.signup;
    const now = JSON.stringify([set, days, over, S.edition.id, getLang()]);
    if (all || now !== drawnFor) {
      drawSettings();
      drawLoader();
    }
    drawnFor = now;
  }

  return { el, draw };
}
