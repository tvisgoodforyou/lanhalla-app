// The quiz: questions on the big screen, answers on the phone. The server says
// what the right answer is only once a question is closed.
import { api, ask, errorText, face, h, icon, mount, playerName, segmented, t } from './common.js';

const LETTERS = ['A', 'B', 'C', 'D'];

// countdown shows how much time is left. When it is over it asks the server for
// the answer, and keeps asking while the server cannot be reached.
function countdown(refresh) {
  const number = h('strong');
  const bar = h('span');
  let end = 0;
  let total = 1;
  let timer = 0;
  const tick = () => {
    const left = Math.max(0, end - Date.now());
    number.textContent = String(Math.ceil(left / 1000));
    bar.style.setProperty('width', `${Math.min(100, (left / total) * 100)}%`);
    timer = left > 0 ? setTimeout(tick, 100) : setTimeout(() => { timer = setTimeout(tick, 2000); refresh(); }, 100);
  };
  return {
    el: h('div', { class: 'quiz-clock', role: 'timer' }, h('div', { class: 'quiz-bar' }, bar), number),
    set(quiz) {
      clearTimeout(timer);
      if (quiz?.phase !== 'question') return;
      end = Date.now() + quiz.question.left;
      total = quiz.question.total;
      tick();
    },
  };
}

// The time that is left differs every time, and is no reason to draw again.
const same = (data) => JSON.stringify(data, (key, value) => (key === 'left' ? undefined : value));

function standingList(rows, me = 0, from = '/api/players') {
  if (!rows.length) return h('p', { class: 'sub' }, t('quizNobody'));
  return h('ol', { class: 'ladder' }, rows.map((r) => h('li', { class: r.player.id === me ? 'me' : undefined },
    h('span', { class: 'pos' }, String(r.pos)), face(r.player, '', from), h('span', { class: 'grow' }, playerName(r.player)), h('strong', {}, String(r.points)))));
}

// ---------- the page of a player ----------

export function createQuiz(url, me, orgLang) {
  const el = h('div', { class: 'tools' });
  let data = null;
  let shown = '';
  let error = '';
  let asked = 0; // only the last request counts: an older answer can come in later
  const clock = countdown(() => refresh());

  async function refresh() {
    const mine = ++asked;
    try {
      const next = await api('GET', url);
      if (mine !== asked) return;
      data = next;
      clock.set(data);
    } catch (e) {
      if (mine !== asked || (e.status !== 401 && e.code !== 'no_edition')) return;
      data = null;
      clock.set(null);
    }
    if (same(data) === shown) return;
    if (data?.question?.id !== JSON.parse(shown || 'null')?.question?.id) error = '';
    shown = same(data);
    draw();
  }

  async function choose(choice) {
    const { question } = data;
    error = '';
    data.mine = choice; // show it at once
    draw();
    try {
      await api('PUT', url + '/answer', { question: question.id, choice });
    } catch (e) {
      error = errorText(e);
    }
    shown = '';
    await refresh();
  }

  function options() {
    const { question: q, phase, mine } = data;
    return h('div', { class: 'quiz-options', lang: orgLang() }, q.options.map((text, i) => {
      if (phase === 'question') {
        return h('button', { type: 'button', class: 'quiz-option', 'data-k': `q${q.id}-${i}`, 'aria-pressed': String(mine === i), onclick: () => choose(i) },
          h('span', { class: 'quiz-letter' }, LETTERS[i]), h('span', { class: 'grow' }, text));
      }
      const notes = [i === q.answer && t('quizRightAnswer'), i === mine && t('quizYours')].filter(Boolean).join(' · ');
      return h('div', { class: 'quiz-option' + (i === q.answer ? ' good' : i === mine ? ' mine' : ' out') },
        h('span', { class: 'quiz-letter' }, LETTERS[i]), h('span', { class: 'grow' }, text, notes && h('span', { class: 'quiz-note' }, notes)), h('strong', {}, String(q.counts[i])));
    }));
  }

  function draw() {
    const phase = data?.phase || '';
    if (!phase) return mount(el, h('div', { class: 'card empty' }, t('quizNone')));
    if (phase === 'wait') return mount(el, h('div', { class: 'card stack' }, h('h2', { role: 'status' }, t('quizWait')), h('p', { class: 'sub' }, t('quizWaitHint'))));
    const q = data.question;
    const result = phase === 'answer' && (data.mine === null ? t('quizMissed') : data.mine === q.answer ? t('quizRight', { n: q.points }) : t('quizWrong'));
    mount(el,
      q && h('section', { class: 'card stack' },
        h('div', { class: 'eyebrow' }, t('quizNumber', { n: data.number, m: data.of })),
        phase === 'question' && clock.el,
        h('h2', { class: 'wrap', lang: orgLang() }, q.text),
        result && h('p', { class: 'quiz-result', role: 'status' }, result),
        options(),
        phase === 'question' && h('p', { class: 'sub', role: 'status' }, t(data.mine === null ? 'quizPick' : 'quizMayChange')),
        error && h('p', { class: 'error', role: 'alert' }, error)),
      phase !== 'question' && h('section', { class: 'card stack' }, h('h2', {}, t(phase === 'done' ? 'quizFinal' : 'quizStanding')), standingList(data.standing, me())));
  }

  return { el, refresh, draw, open: () => { error = ''; draw(); refresh(); } };
}

// ---------- the big screen ----------

export function createQuizScreen(refresh) {
  const root = h('div', { class: 'cover quiz-cover' });
  const clock = countdown(refresh);
  let quiz = null;
  let before = ''; // the phase that was shown last
  let hide = 0; // when the final standing goes away
  const on = () => root.isConnected;

  function standing(rows) {
    return rows.length ? h('ol', { class: 'quiz-rows' }, rows.slice(0, 10).map((r) => h('li', { class: r.pos === 1 ? 'first' : undefined },
      h('span', { class: 'pos' }, String(r.pos)), h('span', { class: 'grow cut' }, playerName(r.player)), h('span', {}, String(r.points))))) : h('p', {}, t('quizNobody'));
  }

  function show(next) {
    if (next !== quiz) clock.set(next); // the screen also draws again without news
    quiz = next || null;
    const phase = quiz?.phase || '';
    // The final standing stays for a minute, and not after opening the screen again.
    if (phase === 'done' && before && before !== 'done') hide = Date.now() + 60000;
    before = phase || 'none';
    if (!phase || (phase === 'done' && Date.now() >= hide)) return root.remove();
    const q = quiz.question;
    if (q) {
      mount(root, h('div', { class: 'quiz-top' }, h('span', {}, t('quizNumber', { n: quiz.number, m: quiz.of })), h('span', {}, t('quizAnswers', { n: quiz.answered }))),
        phase === 'question' ? clock.el : h('div', { class: 'quiz-clock' }, h('strong', { class: 'grow' }, t('quizRightAnswer'))),
        h('h1', {}, q.text),
        h('div', { class: 'quiz-options' }, q.options.map((text, i) => h('div', { class: 'quiz-option' + (phase === 'question' ? '' : i === q.answer ? ' good' : ' out') },
          h('span', { class: 'quiz-letter' }, LETTERS[i]), h('span', { class: 'grow' }, text), phase === 'answer' && h('strong', {}, String(q.counts[i]))))));
    } else if (phase === 'wait') {
      mount(root, icon('quiz'), h('h1', {}, t('quizWait')), h('p', {}, t('quizWaitHint')));
    } else {
      mount(root, h('h1', {}, t(phase === 'done' ? 'quizFinal' : 'quizStanding')), standing(quiz.standing));
    }
    if (!on()) document.body.append(root);
  }

  // Players answer without telling the other pages, so look how many there are.
  setInterval(() => {
    if (on() && (quiz.phase === 'question' || (quiz.phase === 'done' && Date.now() >= hide))) refresh();
  }, 2000);
  return { root, show, on };
}

// ---------- the organiser ----------

const emptyForm = () => ({ id: 0, text: '', options: ['', '', '', ''], answer: 0 });

export function createQuizAdmin(url, orgLang) {
  const control = h('section', { class: 'panel stack gap' });
  const list = h('section', { class: 'panel stack' });
  const el = h('div', { class: 'stack gap' }, control, list);
  const clock = countdown(() => refresh());
  let data = null;
  let shown = '';
  let shownList = '';
  let error = '';
  let seconds = 20;
  let form = emptyForm();
  let open = false; // the list of questions, while the quiz runs
  let asked = 0;

  async function refresh() {
    const mine = ++asked;
    try {
      const next = await api('GET', url);
      if (mine !== asked) return;
      data = next;
      clock.set(data.quiz);
    } catch (e) {
      if (mine !== asked || (e.status !== 401 && e.code !== 'no_edition')) return;
      data = null;
      clock.set(null);
    }
    if (same(data) === shown) return;
    shown = same(data);
    draw();
  }

  async function run(method, path, body) {
    error = '';
    try {
      await api(method, url + path, body);
    } catch (e) {
      error = errorText(e);
    }
    shown = '';
    await refresh();
    return !error;
  }
  const move = (what) => run('PUT', '', { do: what, question: data.quiz.current, seconds });

  async function saveForm(e) {
    e.preventDefault();
    // An answer that was left empty in between does not count.
    const filled = form.options.map((text, i) => ({ text: text.trim(), right: i === form.answer })).filter((x) => x.text);
    const answer = filled.findIndex((x) => x.right);
    if (answer < 0 || filled.length < 2) {
      error = t('quizFormHint');
      return drawControl();
    }
    const body = { text: form.text, options: filled.map((x) => x.text), answer };
    if (await (form.id ? run('PUT', '/questions/' + form.id, body) : run('POST', '/questions', body))) {
      form = emptyForm();
      drawList(true);
    }
  }

  function drawControl() {
    const { quiz, questions } = data;
    const left = questions.filter((q) => !q.asked).length;
    const on = quiz.phase && quiz.phase !== 'done';
    const q = quiz.question;
    const times = h('div', { class: 'stack' }, h('strong', {}, t('quizTime')),
      segmented([10, 20, 30, 60].map((n) => [n, t('quizSeconds', { n })]), seconds, (v) => { seconds = v; drawControl(); }, 'qtime', t('quizTime')));
    const button = (what, label, cls = '', extra = {}) => h('button', { class: 'btn ' + cls, type: 'button', 'data-k': 'q' + what, onclick: () => move(what), ...extra }, t(label));
    mount(control,
      h('div', { class: 'stack' }, h('h2', {}, t('quiz')), h('p', { class: 'sub' }, t('quizHowAdmin'))),
      error && h('p', { class: 'error', role: 'alert' }, error),
      quiz.phase === 'wait' && h('strong', { role: 'status' }, t('quizWait')),
      q && h('div', { class: 'stack' }, h('div', { class: 'row spread' }, h('span', { class: 'eyebrow' }, t('quizNumber', { n: quiz.number, m: quiz.of })), h('span', { class: 'sub' }, t('quizAnswers', { n: quiz.answered }))),
        quiz.phase === 'question' && clock.el, h('strong', { class: 'wrap' }, q.text),
        quiz.phase === 'answer' && h('div', { role: 'status' }, `${t('quizRightAnswer')}: ${q.options[q.answer]}`)),
      quiz.phase !== 'question' && times,
      !quiz.phase || quiz.phase === 'done' ? h('div', { class: 'stack' }, h('div', { class: 'sub' }, t('quizReadyToAsk', { n: left })),
        h('button', { class: 'btn primary', type: 'button', 'data-k': 'qstart', disabled: !left, onclick: async () => { if (!quiz.standing.length || await ask(t('quizStartSure'))) move('start'); } }, t('quizStart')),
        !left && questions.length > 0 && h('button', { class: 'btn', type: 'button', 'data-k': 'qagain', onclick: () => run('POST', '/again', {}) }, t('quizAgain'))) : null,
      on && !left && quiz.phase !== 'question' && h('p', { class: 'sub' }, t('quizNoMore')),
      on && h('div', { class: 'row' },
        quiz.phase === 'question' ? button('close', 'quizClose', 'primary') : left > 0 && button('next', quiz.number ? 'quizNext' : 'quizFirst', 'primary'),
        quiz.phase === 'answer' && button('standing', 'quizShowStanding'),
        quiz.phase !== 'question' && button('stop', 'quizStop', '', { onclick: async () => { if (await ask(t('quizStopSure'))) move('stop'); } })),
      quiz.standing.length > 0 && h('div', { class: 'stack' }, h('h2', {}, t(quiz.phase === 'done' ? 'quizFinal' : 'quizStanding')), standingList(quiz.standing, 0, '/api/admin/players')));
  }

  function drawList(always = false) {
    const { quiz, questions } = data;
    const on = !!quiz.phase && quiz.phase !== 'done';
    const now = JSON.stringify([on, questions]);
    if (!always && now === shownList) return; // so that nothing disturbs someone who is typing
    shownList = now;
    const title = `${t('quizQuestions')} (${questions.length})`;
    const content = [
      h('form', { class: 'stack', onsubmit: saveForm },
        h('div', { class: 'stack field' }, h('label', { for: 'q-text' }, t(form.id ? 'quizEdit' : 'quizNew')),
          h('input', { id: 'q-text', 'data-k': 'q-text', maxlength: '160', autocomplete: 'off', required: true, value: form.text, oninput: (e) => { form.text = e.target.value; } })),
        h('p', { class: 'sub' }, t('quizFormHint')),
        form.options.map((text, i) => h('div', { class: 'quiz-edit' },
          h('input', { type: 'radio', name: 'q-right', 'data-k': 'q-right' + i, 'aria-label': t('quizIsRight', { x: LETTERS[i] }), title: t('quizIsRight', { x: LETTERS[i] }), checked: form.answer === i, onchange: () => { form.answer = i; } }),
          h('span', { class: 'quiz-letter', 'aria-hidden': 'true' }, LETTERS[i]),
          h('input', { class: 'grow', 'data-k': 'q-opt' + i, 'aria-label': t('quizOption', { x: LETTERS[i] }), maxlength: '60', autocomplete: 'off', required: i < 2, value: text, oninput: (e) => { form.options[i] = e.target.value; } }))),
        h('div', { class: 'row' }, h('button', { class: 'btn primary', 'data-k': 'q-save' }, t(form.id ? 'save' : 'add')),
          form.id > 0 && h('button', { class: 'btn', type: 'button', onclick: () => { form = emptyForm(); drawList(true); } }, t('cancel')))),
      questions.length < 10 && h('button', { class: 'btn', type: 'button', 'data-k': 'qready', onclick: () => run('POST', '/ready', {}) }, t('quizReady')),
      h('ul', { class: 'plain-list' }, questions.map((q) => h('li', {},
        h('div', { class: 'grow wrap', lang: orgLang() }, h('div', {}, q.text), h('div', { class: 'sub' }, `${t('quizRightAnswer')}: ${q.options[q.answer]}`), q.asked && h('span', { class: 'tag' }, t('quizAsked'))),
        !(on && q.asked) && [h('button', { class: 'btn small-btn', type: 'button', 'data-k': 'qe' + q.id, 'aria-label': `${t('change')}: ${q.text}`, onclick: () => {
          form = { id: q.id, text: q.text, options: LETTERS.map((_, i) => q.options[i] || ''), answer: q.answer };
          drawList(true);
          list.querySelector('#q-text').focus();
        } }, t('change')),
        h('button', { class: 'btn quiet square', type: 'button', 'data-k': 'qd' + q.id, 'aria-label': `${t('remove')}: ${q.text}`, onclick: () => { if (form.id === q.id) form = emptyForm(); run('DELETE', '/questions/' + q.id); } }, icon('trash'))])))];
    mount(list, on
      ? h('details', { open, ontoggle: (e) => { open = e.target.open; } }, h('summary', {}, title), h('div', { class: 'stack' }, h('p', { class: 'sub' }, t('quizSpoiler')), content))
      : [h('h2', {}, title), content]);
  }

  function draw() {
    if (!data) return mount(control, error && h('p', { class: 'error' }, error));
    drawControl();
    drawList();
  }

  setInterval(() => { if (data?.quiz.phase === 'question' && el.isConnected) refresh(); }, 2000);
  return { el, refresh, draw: () => { shownList = ''; draw(); } };
}
