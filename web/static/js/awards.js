// LAN Party Awards: everyone votes at the end of the weekend, and then the
// organiser shows the winners one by one.
import { api, ask, errorText, face, h, icon, mount, playerName, segmented, t } from './common.js';
import { createShame } from './shame.js';

export const awardName = (x) => (x.preset ? t('award_' + x.preset) : x.title);
export const winnerNames = (x) => (x.winners.length ? x.winners.map(playerName).join(', ') : t('awardNoVotes'));

export function createAwards(url) {
  const organiser = url.includes('/admin/');
  const list = h('div', { class: 'stack gap' });
  const form = h('div', { class: 'stack gap' }); // apart, so that nothing you are typing gets lost
  const problem = h('p', { class: 'tool-error', role: 'alert' });
  const el = h('div', { class: 'tools' }, h('section', { class: 'card stack gap' }, problem, list, form));
  let data = null;

  async function refresh() {
    try {
      const next = await api('GET', url);
      const old = data;
      data = next;
      if (JSON.stringify(old) === JSON.stringify(next)) return;
      drawList();
      if (old?.state !== next.state || String(old?.awards.map((x) => x.preset)) !== String(next.awards.map((x) => x.preset))) drawForm();
    } catch (e) {
      if (e.status === 401 || e.code === 'no_edition') data = null;
    }
  }

  // send does one change and then shows how things stand, also after a mistake.
  async function send(method, path, body) {
    problem.textContent = '';
    let ok = true;
    try {
      await api(method, url + path, body);
    } catch (e) {
      problem.textContent = errorText(e);
      ok = false;
    }
    data = await api('GET', url).catch(() => data);
    draw();
    return ok;
  }
  const move = async (state, question) => {
    if (!question || await ask(t(question))) send('PUT', '/state', { state });
  };

  function draw() {
    if (!data) return;
    drawList();
    drawForm();
  }

  function open() {
    problem.textContent = '';
    draw();
    refresh();
  }

  const winners = (x) => h('div', { class: 'award-winner' }, x.winners.map((p) => (p.deleted ? null : face(p, '', organiser ? '/api/admin/players' : undefined))),
    h('strong', { class: 'grow wrap' }, winnerNames(x)));

  function voteRow(x) {
    const id = 'award' + x.id;
    return h('li', {}, h('div', { class: 'stack field grow' }, h('label', { for: id }, awardName(x)),
      h('select', { id, 'data-k': id, value: data.people.some((p) => p.id === x.mine) ? String(x.mine) : '0', onchange: (e) => send('PUT', `/${x.id}/vote`, { player: Number(e.target.value) }) },
        h('option', { value: '0' }, t('awardPick')),
        data.people.filter((p) => p.id !== data.me).map((p) => h('option', { value: String(p.id) }, playerName(p))))));
  }

  function row(x) {
    if (!organiser && data.state === 'voting') return voteRow(x);
    return h('li', {}, h('div', { class: 'grow stack tight' }, h('span', { class: 'wrap' }, awardName(x)),
      x.shown ? winners(x) : data.state === 'closed' && !organiser && h('span', { class: 'sub' }, t('awardSecret'))),
    organiser && data.state === 'closed' && !x.shown && h('button', { class: 'btn primary small-btn', 'data-k': 'a-show' + x.id, 'aria-label': `${t('awardShow')}: ${awardName(x)}`, onclick: () => send('POST', `/${x.id}/show`, {}) }, t('awardShow')),
    organiser && data.state !== 'closed' && h('button', { class: 'btn quiet square', 'data-k': 'a-del' + x.id, 'aria-label': `${t('remove')}: ${awardName(x)}`, onclick: async () => {
      if (data.state === 'draft' || await ask(t('awardDeleteSure', { x: awardName(x) }))) send('DELETE', '/' + x.id);
    } }, icon('trash')));
  }

  function status() {
    if (!organiser) {
      if (!data.awards.length) return t('awardNone');
      if (data.state === 'draft') return t('awardSoon');
      return data.state === 'voting' ? t('awardVoteHint') : '';
    }
    if (data.state === 'draft') return t('awardDraftHint');
    if (data.state === 'voting') return t('awardVoters', { n: data.voters, m: data.people.length });
    return data.awards.some((x) => !x.shown) ? t('awardShowHint') : t('awardAllShown');
  }

  function drawList() {
    if (!data) return;
    const text = status();
    mount(list, text && h('p', { class: 'sub', role: 'status' }, text),
      data.awards.length > 0 && h('ul', { class: 'plain-list awards' }, data.awards.map(row)));
  }

  function drawForm() {
    if (!data) return;
    if (!organiser) return mount(form);
    if (data.state === 'closed') return mount(form, h('div', {}, h('button', { class: 'btn', 'data-k': 'a-again', onclick: () => move('draft', 'awardAgainSure') }, icon('restore'), t('awardAgain'))));
    const left = data.presets.filter((p) => !data.awards.some((x) => x.preset === p));
    const old = form.querySelector('#a-title');
    const title = h('input', { id: 'a-title', 'data-k': 'a-title', maxlength: '60', autocomplete: 'off', required: true, value: old ? old.value : '' });
    mount(form,
      left.length > 0 && h('div', { class: 'stack' }, h('strong', {}, t('awardIdeas')), h('div', { class: 'chips' }, left.map((p) =>
        h('button', { class: 'chip', type: 'button', 'data-k': 'a-p' + p, onclick: () => send('POST', '', { preset: p, title: '' }) }, icon('plus'), t('award_' + p))))),
      h('form', { class: 'row end', onsubmit: async (e) => {
        e.preventDefault();
        const typed = title.value;
        title.value = '';
        if (!(await send('POST', '', { preset: '', title: typed }))) form.querySelector('#a-title').value = typed;
      } }, h('div', { class: 'stack field' }, h('label', { for: 'a-title' }, t('awardOwn')), title), h('button', { class: 'btn' }, t('add'))),
      data.state === 'draft'
        ? h('button', { class: 'btn primary big', 'data-k': 'a-go', disabled: !data.awards.length, onclick: () => move('voting') }, t('awardStart'))
        : h('button', { class: 'btn primary big', 'data-k': 'a-stop', onclick: () => move('closed', 'awardStopSure') }, t('awardStop')));
  }

  return { el, refresh, draw, open };
}

// createHonours is the page of a player: the awards, and the Wall of Shame next
// to it. isOn tells which of the two the organisation uses.
export function createHonours(isOn) {
  const parts = { awards: createAwards('/api/awards'), shame: createShame('/api/shame') };
  const TITLES = [['awards', 'tabAwards'], ['shame', 'shame']];
  let now = 'awards';
  let used = '';
  const head = h('div', {});
  const body = h('div', {});
  const el = h('div', { class: 'tools' }, head, body);
  const list = () => TITLES.filter(([id]) => isOn(id));
  function show(id) {
    const on = list();
    used = String(on);
    if (!on.length) return;
    now = isOn(id) ? id : on[0][0];
    mount(head, on.length > 1
      ? segmented(on.map(([x, title]) => [x, t(title)]), now, show, 'honours', t('tabAwards'))
      : h('div', { class: 'card' }, h('h2', {}, t(on[0][1]))));
    if (parts[now].el.parentNode !== body) mount(body, parts[now].el);
    parts[now].open();
  }
  return { el, refresh: () => (String(list()) === used ? parts[now].refresh() : show(now)), open: () => show('awards') };
}
