// The Wall of Shame: funny records and blunders. Whoever it is about can take
// it away, or stay off the wall.
import { api, ask, errorText, face, getLang, h, icon, mount, playerName, t } from './common.js';

const when = (s) => new Intl.DateTimeFormat(getLang(), { weekday: 'short', hour: '2-digit', minute: '2-digit' }).format(new Date(s));

export function createShame(url) {
  const organiser = url.includes('/admin/');
  const photos = organiser ? '/api/admin/players' : undefined;
  const form = h('div', {}); // apart, so that nothing you are typing gets lost
  const list = h('div', { class: 'stack gap' });
  const foot = h('div', {});
  const problem = h('p', { class: 'tool-error', role: 'alert' });
  const el = h('div', { class: 'tools' }, h('section', { class: 'card stack gap' }, form, problem), list, foot);
  let data = null;

  async function refresh() {
    try {
      const next = await api('GET', url);
      const old = data;
      data = next;
      if (JSON.stringify(old) === JSON.stringify(next)) return;
      if (JSON.stringify(old?.people) !== JSON.stringify(next.people)) drawForm();
      drawList();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  async function send(method, path, body) {
    problem.textContent = '';
    let ok = true;
    try {
      await api(method, url + path, body);
    } catch (e) {
      problem.textContent = errorText(e);
      problem.scrollIntoView({ block: 'center' });
      ok = false;
    }
    await refresh();
    if (!ok) drawList(); // put a switch back that did not work
    return ok;
  }

  function draw() {
    if (!data) return;
    drawForm();
    drawList();
  }

  function open() {
    problem.textContent = '';
    draw();
    refresh();
  }

  function drawForm() {
    const old = { who: form.querySelector('select')?.value, text: form.querySelector('textarea')?.value };
    const who = h('select', { id: 's-who', 'data-k': 's-who', required: true, value: data.people.some((p) => String(p.id) === old.who) ? old.who : '' },
      h('option', { value: '' }, t('awardPick')), data.people.map((p) => h('option', { value: String(p.id) }, playerName(p))));
    const text = h('textarea', { id: 's-text', 'data-k': 's-text', rows: '2', maxlength: '140', required: true, value: old.text || '' });
    mount(form, h('form', { class: 'stack gap', onsubmit: async (e) => {
      e.preventDefault();
      const button = e.target.querySelector('.primary');
      if (button.disabled) return;
      button.disabled = true;
      if (await send('POST', '', { about: Number(who.value), text: text.value })) {
        // The form may have been drawn again in the meantime.
        form.querySelectorAll('select, textarea').forEach((x) => { x.value = ''; });
      }
      button.disabled = false;
    } },
    organiser && h('h2', {}, t('shame')),
    h('p', { class: 'sub' }, t('shameHint')),
    h('div', { class: 'stack field' }, h('label', { for: 's-who' }, t('shameWho')), who),
    h('div', { class: 'stack field' }, h('label', { for: 's-text' }, t('shameWhat')), text),
    h('button', { class: 'btn primary' }, t('shameAdd'))));
  }

  const mayDelete = (x) => organiser || x.about.id === data.me || x.by?.id === data.me;

  function postRow(x) {
    return h('li', {}, face(x.about, '', photos), h('div', { class: 'grow stack tight' },
      h('strong', { class: 'wrap' }, playerName(x.about)), h('span', { class: 'wrap' }, x.text),
      h('span', { class: 'sub wrap' }, `${t('shameBy', { x: x.by ? playerName(x.by) : t('organiser') })} · ${when(x.created)}`),
      h('div', { class: 'row' },
        organiser ? x.laughs > 0 && h('span', { class: 'sub' }, `😂 ${x.laughs}`)
          : h('button', { class: 'chip laugh', type: 'button', 'data-k': 's-l' + x.id, 'aria-pressed': String(x.mine), 'aria-label': `${t('shameLaugh')}: ${x.laughs}`, onclick: () => send('PUT', `/${x.id}/laugh`, { on: !x.mine }) }, '😂', x.laughs > 0 && h('span', {}, String(x.laughs))))),
    mayDelete(x) && h('button', { class: 'btn quiet square', 'data-k': 's-del' + x.id, 'aria-label': `${t('remove')}: ${x.text}`, onclick: async () => {
      if (await ask(t('shameDeleteSure'))) send('DELETE', '/' + x.id);
    } }, icon('trash')));
  }

  function drawList() {
    mount(list,
      data.stats.length > 0 && h('section', { class: 'card stack' }, h('h2', {}, t('shameStats')), h('ul', { class: 'plain-list' }, data.stats.map((s) =>
        h('li', {}, h('div', { class: 'grow stack tight' }, h('strong', {}, t('shame_' + s.kind)), h('span', { class: 'wrap' }, s.players.map(playerName).join(', '))),
          h('span', { class: 'sub' }, t('shameN_' + s.kind, { n: s.n })))))),
      h('section', { class: 'card stack' }, h('h2', {}, t('shamePosts')), data.posts.length
        ? h('ul', { class: 'plain-list shame' }, data.posts.map(postRow))
        : h('p', { class: 'sub' }, t('shameEmpty'))));
    mount(foot, !organiser && h('section', { class: 'card stack' },
      h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': 's-off', checked: data.off, onchange: (e) => send('PUT', '/off', { on: e.target.checked }) }), t('shameOff')),
      h('p', { class: 'sub' }, t('shameOffHint'))));
  }

  return { el, refresh, draw, open };
}
