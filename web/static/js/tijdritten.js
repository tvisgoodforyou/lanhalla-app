// Time trials: everyone plays the same course and the fastest time counts. A
// time that a player sends in counts once the organiser approved it.
import { api, clock, dialog, errorText, face, h, icon, mount, playerName, shrink, t } from './common.js';

const two = (n) => String(n).padStart(2, '0');
// trialTime writes a time the way games do: 1:02.345.
export function trialTime(ms) {
  const [hours, min, sec] = [Math.floor(ms / 3600000), Math.floor(ms / 60000) % 60, Math.floor(ms / 1000) % 60];
  return `${hours ? `${hours}:${two(min)}` : min}:${two(sec)}.${String(ms % 1000).padStart(3, '0')}`;
}

// timeInput has a box for the minutes, the seconds and what comes after the
// point. Below it stands how the time is understood. best is there to notice a
// typing mistake.
function timeInput(best = 0) {
  const shown = h('div', { class: 'sub', role: 'status' });
  const box = (key, max) => h('input', { id: 'tt-' + key, inputmode: 'numeric', maxlength: String(max), autocomplete: 'off', placeholder: '0'.repeat(Math.min(max, 3)), oninput: (e) => {
    const only = e.target.value.replace(/\D/g, '');
    if (only !== e.target.value) e.target.value = only;
    draw();
  } });
  const [min, sec, part] = [box('min', 4), box('sec', 2), box('part', 3)];
  min.placeholder = '0';
  // value is 0 as long as there is no valid time.
  const value = () => (Number(sec.value) > 59 ? 0 : Number(min.value) * 60000 + Number(sec.value) * 1000 + Number(part.value.padEnd(3, '0')));
  function draw() {
    const ms = value();
    shown.textContent = !ms ? '' : `${t('trialIs', { x: trialTime(ms) })}${best && ms < best * 0.8 ? ` ${t('trialFar', { x: trialTime(best) })}` : ''}`;
  }
  const field = (key, input) => h('div', { class: 'stack' }, h('label', { for: input.id }, t(key)), input);
  return { value, focus: () => min.focus(), el: h('div', { class: 'stack' }, h('div', { class: 'trial-input' }, field('trialMin', min), h('span', {}, ':'), field('trialSec', sec), h('span', {}, '.'), field('trialPart', part)), shown) };
}

// form is a window with fields. send returns once the server said yes.
function form(title, fields, button, send) {
  const problem = h('p', { class: 'error', role: 'alert' });
  const yes = h('button', { class: 'btn primary', 'data-k': 'tt-send' }, button);
  const d = dialog(title, h('form', { class: 'stack gap', oninput: () => { problem.textContent = ''; }, onsubmit: async (e) => {
    e.preventDefault();
    if (yes.disabled) return;
    yes.disabled = true;
    problem.textContent = '';
    try {
      await send();
      d.close();
    } catch (err) {
      problem.textContent = typeof err === 'string' ? err : errorText(err);
    }
    yes.disabled = false;
  } }, h('h2', { class: 'wrap' }, title), fields, problem,
  h('div', { class: 'row' }, yes, h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, t('cancel')))));
  return d;
}

const needTime = (time) => {
  if (!time.value()) throw t('err_trial_time');
  return time.value();
};

// trialStanding is the list of approved times.
export const trialStanding = (trial, { me = 0, photos, remove } = {}) => (trial.times.length
  ? h('ol', { class: 'ladder' }, trial.times.map((x) => h('li', { class: x.player.id === me ? 'me' : undefined },
    h('span', { class: 'pos' }, String(x.pos)), face(x.player, '', photos), h('span', { class: 'grow' }, playerName(x.player)), h('strong', {}, trialTime(x.ms)),
    remove && h('button', { class: 'btn quiet square', 'data-k': 'ttdel' + x.id, title: t('remove'), 'aria-label': `${t('remove')}: ${playerName(x.player)}, ${trialTime(x.ms)}`, onclick: () => remove(x) }, icon('trash')))))
  : h('p', { class: 'sub' }, t('trialNone')));

// trialTitle is for an old edition, where every trial is over.
export const trialTitle = (trial) => h('div', {}, h('h2', { class: 'wrap' }, trial.track), h('div', { class: 'sub wrap' }, [trial.game, trial.note].filter(Boolean).join('. ')));

const about = (trial) => [
  h('div', { class: 'row spread' }, h('h2', { class: 'grow wrap' }, trial.track), h('span', { class: 'tag' + (trial.closed ? '' : ' live') }, t(trial.closed ? 'trialClosed' : 'trialOpen'))),
  h('div', { class: 'sub wrap' }, [trial.game, trial.note].filter(Boolean).join('. ')),
  trial.ladder && h('div', { class: 'sub' }, t('trialLadderNote')),
];

// ---------- players ----------

function sendWindow(trial, changed) {
  const time = timeInput(trial.times[0]?.ms);
  const photo = h('input', { type: 'file', id: 'tt-photo', accept: 'image/*', required: trial.needPhoto });
  form(trial.track, [
    time.el,
    h('div', { class: 'stack' }, h('label', { for: 'tt-photo' }, t(trial.needPhoto ? 'trialPhotoMust' : 'trialPhotoMay')), photo, h('div', { class: 'sub' }, t('trialPhotoHint'))),
  ], t('trialSend'), async () => {
    const ms = needTime(time);
    await api('POST', `/api/trials/${trial.id}/time?ms=${ms}`, photo.files[0] ? await shrink(photo.files[0], 1280) : undefined);
    await changed();
  });
  time.focus();
}

// trialsPage is the page of a player. act does something and shows an error.
export function trialsPage(data, act) {
  const joins = data.ladders[0].some((r) => r.id === data.me.id);
  return data.trials.map((x) => {
    const ask = data.myTrials.find((a) => a.trial === x.id);
    const drop = (key) => h('button', { class: 'btn small-btn', 'data-k': 'ttdrop' + x.id, onclick: () => act(() => api('DELETE', `/api/trials/${x.id}/time`)) }, t(key));
    return h('section', { class: 'card' }, about(x), trialStanding(x, { me: data.me.id }),
      ask && h('div', { class: 'notice row spread' }, h('span', { class: 'grow' }, t(ask.refused ? 'trialRefused' : 'trialWaits', { x: trialTime(ask.ms) })), drop(ask.refused ? 'close' : 'trialTakeBack')),
      !x.closed && joins && h('button', { class: 'btn primary', 'data-k': 'ttnew' + x.id, onclick: () => sendWindow(x, () => act(() => {})) }, t('trialNew')));
  });
}

// trialsCard points at the open trials on the first page.
export function trialsCard(data, open) {
  const list = data.trials.filter((x) => !x.closed);
  if (!list.length) return null;
  const best = list.length === 1 && list[0].times[0];
  return h('div', { class: 'card row spread' }, h('div', { class: 'grow' },
    h('h2', {}, list.length === 1 ? t('trialNow', { x: list[0].track }) : t('trialsNow', { n: list.length })),
    list.length === 1 && h('div', { class: 'sub wrap' }, best ? t('trialBest', { x: playerName(best.player), y: trialTime(best.ms) }) : list[0].game)),
  h('button', { class: 'btn primary', 'data-k': 'trials', onclick: open }, t('trialSee')));
}

// ---------- the big screen ----------

export const trialScreen = (trial) => (trial.times.length ? h('ol', { class: 'rows' }, trial.times.slice(0, 10).map((x) => h('li', { class: x.pos === 1 ? 'first' : undefined },
  h('span', { class: 'pos' }, String(x.pos)), h('span', { class: 'grow cut' }, playerName(x.player)), h('span', {}, trialTime(x.ms))))) : h('p', {}, t('trialNone')));

// ---------- the organiser ----------

export const trialsWaiting = (S) => S.trialsWaiting?.length || 0;

export function createTrials({ get, act, ask }) {
  const el = h('div', { class: 'stack gap' });
  const photos = '/api/admin/players';
  const url = (x) => '/api/admin/trials/' + x.id;
  const answer = (x, what) => act(() => api('POST', `/api/admin/trial-times/${x.id}/${what}`, {}));
  // done refreshes the page after a window did its work.
  const done = () => act(() => {});

  function edit(x) {
    const games = get().games.filter((g) => !g.hidden || g.id === x?.gameId);
    const game = h('select', { id: 'tt-game', required: true, value: String(x?.gameId || games[0]?.id) }, games.map((g) => h('option', { value: String(g.id) }, g.name)));
    const track = h('input', { id: 'tt-track', maxlength: '60', required: true, autocomplete: 'off', value: x?.track || '' });
    const note = h('input', { id: 'tt-note', maxlength: '200', autocomplete: 'off', value: x?.note || '' });
    const needPhoto = h('input', { type: 'checkbox', checked: x?.needPhoto });
    const ladder = h('input', { type: 'checkbox', checked: x?.ladder });
    const field = (key, input) => h('div', { class: 'stack' }, h('label', { for: input.id }, t(key)), input);
    form(t(x ? 'trialEdit' : 'trialAdd'), [
      field('game', game), field('trialTrack', track), field('trialNote', note),
      h('div', { class: 'stack' }, h('label', { class: 'check' }, needPhoto, t('trialNeedPhoto')), h('label', { class: 'check' }, ladder, t('trialLadder')), h('div', { class: 'sub' }, t('trialLadderHint'))),
    ], t('save'), async () => {
      const body = { gameId: Number(game.value), track: track.value, note: note.value, needPhoto: needPhoto.checked, ladder: ladder.checked };
      await (x ? api('PUT', url(x), body) : api('POST', '/api/admin/trials', body));
      await done();
    });
    track.focus();
  }

  function addTime(x) {
    const who = h('select', { id: 'tt-who', required: true, value: '' }, h('option', { value: '' }, t('choose')), get().players.map((p) => h('option', { value: String(p.id) }, playerName(p))));
    const time = timeInput(x.times[0]?.ms);
    form(x.track, [h('div', { class: 'stack' }, h('label', { for: 'tt-who' }, t('trialWho')), who), time.el, h('div', { class: 'sub' }, t('trialAddHint'))], t('save'), async () => {
      await api('POST', url(x) + '/times', { player: Number(who.value), ms: needTime(time) });
      await done();
    });
  }

  function showPhoto(a) {
    const d = dialog(t('chatPhoto'), h('h2', { class: 'wrap' }, `${playerName(a.player)}: ${trialTime(a.ms)}`),
      h('img', { class: 'trial-photo', src: `/api/admin/trial-times/${a.id}/photo`, alt: t('chatPhoto') }),
      h('button', { class: 'btn', autofocus: true, onclick: () => d.close() }, t('close')));
  }

  function waitingRow(a, trials) {
    const x = trials.find((y) => y.id === a.trial);
    const old = x.times.find((y) => y.player.id === a.player.id);
    const label = (key) => `${t(key)}: ${playerName(a.player)}, ${trialTime(a.ms)}`;
    return h('li', {}, face(a.player, '', photos), h('div', { class: 'grow' }, h('strong', { class: 'wrap' }, `${playerName(a.player)}: ${trialTime(a.ms)}`),
      h('div', { class: 'sub wrap' }, [x.track, old ? t('trialBefore', { x: trialTime(old.ms) }) : '', clock(a.created), a.photo ? '' : t('trialNoPhoto')].filter(Boolean).join(' · '))),
    a.photo && h('button', { class: 'btn small-btn', 'data-k': 'ttphoto' + a.id, 'aria-label': label('chatPhoto'), onclick: () => showPhoto(a) }, icon('photo'), t('chatPhoto')),
    h('button', { class: 'btn small-btn primary', 'data-k': 'ttyes' + a.id, 'aria-label': label('trialApprove'), onclick: () => answer(a, 'approve') }, t('trialApprove')),
    h('button', { class: 'btn small-btn', 'data-k': 'ttno' + a.id, 'aria-label': label('trialRefuse'), onclick: () => answer(a, 'refuse') }, t('trialRefuse')));
  }

  function draw() {
    const { games, trials, trialsWaiting: waiting = [], owner } = get();
    const remove = async (row) => { if (await ask(t('trialTimeSure', { x: playerName(row.player), y: trialTime(row.ms) }))) act(() => api('DELETE', '/api/admin/trial-times/' + row.id)); };
    const erase = async (x) => { if (await ask(t('trialDeleteSure', { x: x.track }))) act(() => api('DELETE', url(x))); };
    mount(el,
      h('section', { class: 'panel stack' }, h('div', { class: 'row spread' }, h('h2', {}, t('trials')),
        games.some((g) => !g.hidden) && h('button', { class: 'btn primary', 'data-k': 'ttadd', onclick: () => edit() }, icon('plus'), t('trialAdd'))),
      h('div', { class: 'sub' }, t(games.length ? 'trialsHow' : 'qGames'))),
      waiting.length > 0 && h('section', { class: 'panel stack' }, h('h2', {}, t('trialToCheck', { n: waiting.length })), h('ul', { class: 'plain-list' }, waiting.map((a) => waitingRow(a, trials)))),
      trials.map((x) => h('section', { class: 'panel stack' }, about(x), trialStanding(x, { photos, remove }),
        h('div', { class: 'row' },
          h('button', { class: 'btn small-btn', 'data-k': 'tttime' + x.id, onclick: () => addTime(x) }, icon('plus'), t('trialAddTime')),
          h('button', { class: 'btn small-btn', 'data-k': 'ttclose' + x.id, onclick: () => act(() => api('PUT', url(x) + '/closed', { on: !x.closed })) }, t(x.closed ? 'trialReopen' : 'trialClose')),
          h('button', { class: 'btn small-btn', 'data-k': 'ttedit' + x.id, 'aria-label': `${t('change')}: ${x.track}`, onclick: () => edit(x) }, t('change')),
          (owner || !x.times.length) && h('button', { class: 'btn quiet square', 'data-k': 'tterase' + x.id, title: t('remove'), 'aria-label': `${t('remove')}: ${x.track}`, onclick: () => erase(x) }, icon('trash'))))));
  }

  return { el, draw, refresh: () => {} };
}
