// The album of the LAN party: photos, short videos and memes.
import { api, ApiError, dialog, errorText, getLang, getLocale, h, icon, mount, shrink, t } from './common.js';
import { QUICK } from './emoji.js';

const MAX_SIDE = 2560;
const clock = (s, old) => new Intl.DateTimeFormat(getLocale(), { ...(old ? { day: 'numeric', month: 'long', year: 'numeric' } : { weekday: 'short' }), hour: '2-digit', minute: '2-digit' }).format(new Date(s));
const isVideo = (f) => f.type.startsWith('video/') || /\.(mp4|mov|m4v)$/i.test(f.name);
const wait = (ms) => new Promise((resolve) => { setTimeout(resolve, ms); });

// createAlbum makes the album once, for a player or for the organiser. Uploads
// go on while someone looks at another page.
// With edition, it is the album of an old edition: nothing can be added.
export function createAlbum({ admin = false, edition = 0, openStep = () => {}, closeStep = null } = {}) {
  const el = h('div', { class: 'stack gap album' });
  const base = admin ? '/api/admin/album' : '/api/album';
  const self = { el, player: 0, login, refresh, draw, back };
  let wall = 'photo';
  let list = null; // { items, more, videoMB }
  let reported = [];
  let queue = []; // { file, name, wall, caption, part, error }
  let error = '';
  let viewer = null;

  function login(player) {
    self.player = player;
    list = null;
    queue = [];
    wall = 'photo';
    error = '';
    viewer?.d.close();
    draw();
  }

  const url = (more = '') => `${base}?${edition ? `edition=${edition}&` : ''}${admin ? '' : 'wall=' + wall}${more}`;
  async function refresh() {
    if (!admin && !self.player) return;
    const [who, where] = [self.player, wall];
    try {
      const last = list?.items.at(-1);
      const fresh = await api('GET', url(last ? '&from=' + last.id : ''));
      const flagged = admin && !edition ? (await api('GET', base + '?reported')).items : [];
      if (who !== self.player || where !== wall) return;
      list = fresh;
      reported = flagged;
      error = '';
      viewer?.refresh();
    } catch (e) {
      if (e.status === 401 || e.status === 0) return; // the page itself shows this
      error = errorText(e);
    }
    draw();
  }

  async function older() {
    const where = wall;
    try {
      const r = await api('GET', url('&before=' + list.items.at(-1).id));
      if (where !== wall) return;
      list = { ...r, items: [...list.items, ...r.items] };
    } catch (e) {
      error = errorText(e);
    }
    draw();
  }

  let drawn = '';
  function draw() {
    const key = JSON.stringify([list, reported, wall, error, getLang(), queue.map((q) => [q.name, q.error])]);
    if (key === drawn) return;
    drawn = key;
    mount(el,
      !admin && [walls(), !edition && addButton()],
      error && h('p', { class: 'error', role: 'alert' }, error),
      queue.length > 0 && h('div', { class: 'card stack album-queue' }, queue.map(queueRow)),
      reported.length > 0 && h('section', { class: 'panel stack' }, h('h2', {}, t('albumReports')), grid(reported)),
      list && (list.items.length ? grid(list.items) : h('p', { class: 'card empty sub' }, t(admin || wall === 'photo' ? 'albumEmpty' : 'albumEmptyMeme'))),
      list?.more && h('button', { class: 'btn', 'data-k': 'albummore', onclick: older }, t('albumMore')),
      !admin && list?.items.length > 0 && downloadAll());
  }
  const downloadAll = () => h('a', { class: 'btn', href: '/api/album.zip' + (edition ? '?edition=' + edition : ''), download: true }, icon('download'), t('albumDownloadAll'));

  const walls = () => h('div', { class: 'seg', role: 'group', 'aria-label': t('album') }, [['photo', 'albumPhotos'], ['meme', 'albumMemes']].map(([id, key]) =>
    h('button', { type: 'button', 'data-k': 'wall' + id, 'aria-pressed': String(id === wall), onclick: () => { wall = id; list = null; draw(); refresh(); } }, t(key))));

  function grid(items) {
    return h('ul', { class: 'album-grid' }, items.map((i) => h('li', {}, h('button', {
      'data-k': 'item' + i.id, 'aria-label': t(i.kind === 'video' ? 'albumOpenVideo' : 'albumOpenPhoto', { x: i.name }), onclick: () => view(i, items),
    }, i.thumb ? h('img', { src: `${base}/${i.id}/thumb`, alt: '', loading: 'lazy' }) : h('span', { class: 'album-blank' }),
    i.kind === 'video' && h('span', { class: 'album-play' }, icon('play')),
    (i.reactions.length > 0 || i.comments > 0) && h('span', { class: 'album-counts' },
      i.reactions.length > 0 && `${i.reactions[0].emoji} ${i.reactions.length}`, i.comments > 0 && h('span', {}, icon('chat'), String(i.comments)))))));
  }

  // ---------- adding ----------

  function addButton() {
    const pick = h('input', { type: 'file', accept: list && !list.videoMB ? 'image/*' : 'image/*,video/*', multiple: true, hidden: true, onchange: () => {
      const files = [...pick.files];
      pick.value = '';
      if (files.length) compose(files);
    } });
    return h('div', { class: 'stack' }, h('button', { class: 'btn primary', 'data-k': 'albumadd', onclick: () => pick.click() }, icon('plus'), t(wall === 'photo' ? 'albumAdd' : 'albumAddMeme')), pick);
  }

  // Nothing is sent before the person has seen what they picked and said yes.
  function compose(files) {
    const where = wall;
    const urls = files.map((f) => URL.createObjectURL(f));
    const caption = h('input', { id: 'album-caption', maxlength: '140', autocomplete: 'off' });
    const d = dialog(t('album'), h('h2', {}, t(files.length > 1 ? 'albumPicked' : 'albumPickedOne', { n: files.length })),
      h('div', { class: 'album-picked' }, files.slice(0, 9).map((f, i) => (isVideo(f)
        ? h('video', { src: urls[i] + '#t=0.1', muted: true, playsinline: true, preload: 'metadata' }) : h('img', { src: urls[i], alt: '' })))),
      files.length === 1 && h('div', { class: 'stack field' }, h('label', { for: 'album-caption' }, t('albumCaption')), caption),
      h('p', { class: 'sub' }, t('albumEveryone'), ' ', files.some(isVideo) && list && t('albumVideoMax', { n: list.videoMB })),
      h('div', { class: 'row' }, h('button', { class: 'btn primary', autofocus: true, onclick: () => {
        queue.push(...files.map((file) => ({ file, name: file.name, wall: where, caption: caption.value, part: 0, error: '' })));
        d.close();
        draw();
        work();
      } }, t('albumPost')), h('button', { class: 'btn', onclick: () => d.close() }, t('cancel'))));
    d.addEventListener('close', () => urls.forEach((u) => URL.revokeObjectURL(u)));
  }

  function queueRow(q) {
    if (q.error) {
      return h('div', { class: 'row nowrap' }, h('div', { class: 'grow' }, h('div', { class: 'chat-cut' }, q.name), h('div', { class: 'error', role: 'alert' }, q.error)),
        h('button', { class: 'chat-icon', 'aria-label': t('close'), onclick: () => { queue = queue.filter((x) => x !== q); draw(); } }, icon('close')));
    }
    q.bar = h('progress', { max: '1', 'aria-label': q.name });
    q.bar.value = q.part;
    return h('div', {}, h('div', { class: 'chat-cut' }, q.name), q.bar);
  }

  let busy = false;
  async function work() {
    if (busy) return;
    busy = true;
    for (let q = queue.find((x) => !x.error); q; q = queue.find((x) => !x.error)) {
      try {
        await sendOne(q);
        queue = queue.filter((x) => x !== q);
      } catch (e) {
        q.error = typeof e === 'string' ? e : errorText(e);
      }
      draw();
      if (q.wall === wall) await refresh();
    }
    busy = false;
  }

  async function sendOne(q) {
    const video = isVideo(q.file);
    if (video && list && !list.videoMB) throw new ApiError('album_no_video', 400);
    if (video && list && q.file.size > list.videoMB * 1024 * 1024) throw `${t('err_album_too_big')} ${t('albumVideoMax', { n: list.videoMB })}`;
    // Photos are made smaller here, which also removes the location. For gifs
    // and videos the server does that.
    const body = video || q.file.type === 'image/gif' ? q.file : await shrink(q.file, MAX_SIDE);
    const poster = video ? await still(q.file) : null;
    const { id } = await send(`/api/album?wall=${q.wall}&caption=${encodeURIComponent(q.caption)}`, body, q);
    if (poster) await api('PUT', `/api/album/${id}/poster`, poster).catch(() => {}); // the video itself is there
  }

  async function send(to, body, q) {
    for (let tries = 0; ; tries++) {
      try {
        return await post(to, body, (part) => {
          q.part = part;
          if (q.bar) q.bar.value = part;
        });
      } catch (e) {
        if (e.code !== 'busy' || tries > 20) throw e;
        await wait(3000); // others are sending: wait for a turn
      }
    }
  }

  // ---------- looking at one item ----------

  function back() {
    if (!viewer) return false;
    const { d } = viewer;
    viewer = null; // now, so that a quick second press goes one step further
    d.close();
    return true;
  }

  function view(item, items) {
    const media = h('div', { class: 'album-media' });
    const info = h('div', { class: 'stack' });
    const talk = h('div', { class: 'stack' });
    const write = h('input', { maxlength: '300', autocomplete: 'off', 'aria-label': t('albumComment'), placeholder: t('albumComment') });
    const problem = h('p', { class: 'error', role: 'alert' });
    const close = () => (closeStep ? closeStep() : d.close());
    const move = (n) => {
      const next = items[items.findIndex((x) => x.id === item.id) + n];
      if (next) show(next);
    };
    const act = async (fn) => {
      problem.textContent = '';
      try {
        await fn();
        return true;
      } catch (e) {
        problem.textContent = errorText(e);
        return false;
      }
    };
    const arrow = (n, key, name) => h('button', { class: 'chat-icon', 'aria-label': t(key), onclick: () => move(n) }, icon(name));
    const [before, after] = [arrow(-1, 'albumPrev', 'back'), arrow(1, 'albumNext', 'next')];
    const d = dialog(t('album'),
      h('div', { class: 'row nowrap' }, before, after, h('span', { class: 'grow' }), h('button', { class: 'chat-icon', autofocus: true, 'aria-label': t('close'), onclick: close }, icon('close'))),
      media, info, talk,
      !admin && h('form', { class: 'row nowrap', onsubmit: async (e) => {
        e.preventDefault();
        const text = write.value;
        if (text.trim() && await act(() => api('POST', `${base}/${item.id}/comments`, { text }))) {
          write.value = '';
          load();
        }
      } }, write, h('button', { class: 'chat-icon chat-send', 'aria-label': t('chatSend') }, icon('send'))),
      problem);
    d.classList.add('album-viewer');
    d.addEventListener('cancel', (e) => { e.preventDefault(); close(); });
    d.addEventListener('close', () => { viewer = null; media.replaceChildren(); });
    d.addEventListener('keydown', (e) => {
      if (e.target.closest('input, video')) return;
      if (e.key === 'ArrowLeft') move(-1);
      if (e.key === 'ArrowRight') move(1);
    });
    let from = null;
    media.addEventListener('touchstart', (e) => { from = e.touches.length === 1 && item.kind !== 'video' ? e.touches[0].clientX : null; }, { passive: true });
    media.addEventListener('touchend', (e) => {
      const x = from === null ? 0 : e.changedTouches[0].clientX - from;
      if (Math.abs(x) > 60) move(x > 0 ? -1 : 1);
    });

    let comments = [];
    async function load() {
      const id = item.id;
      try {
        const r = await api('GET', `${base}/${id}`);
        if (id !== item.id || !viewer) return;
        item = r.item;
        comments = r.comments;
        details();
      } catch (e) {
        if (e.status === 404 && id === item.id && viewer) close(); // just deleted
      }
    }
    function show(next) {
      item = next;
      comments = [];
      write.value = '';
      problem.textContent = '';
      const at = items.findIndex((x) => x.id === item.id);
      before.disabled = at <= 0;
      after.disabled = at < 0 || at === items.length - 1;
      const src = `${base}/${item.id}/file`;
      const size = { width: String(item.width), height: String(item.height) };
      mount(media, item.kind === 'video'
        ? h('video', { src, controls: true, playsinline: true, preload: 'metadata', poster: item.thumb ? `${base}/${item.id}/thumb` : undefined, ...size,
          onerror: () => mount(media, h('p', { class: 'notice' }, t('albumNoPlay'))) })
        : h('img', { src, alt: item.caption || t('albumOpenPhoto', { x: item.name }), ...size }));
      details();
      load();
    }
    const react = async (emoji) => { if (await act(() => api('PUT', `${base}/${item.id}/reaction`, { emoji }))) load(); };
    function details() {
      const mine = item.reactions.find((r) => r.playerId === self.player)?.emoji;
      const own = admin || item.playerId === self.player;
      mount(info,
        item.caption && h('p', { class: 'wrap' }, item.caption),
        h('div', { class: 'sub wrap' }, `${item.name} · ${clock(item.created, edition)}`),
        !admin && h('div', { class: 'chat-quick' }, QUICK.map((e) => h('button', { class: 'chat-emoji', 'data-k': 'q' + e, 'aria-pressed': String(e === mine), onclick: () => react(e === mine ? '' : e) }, e))),
        item.reactions.length > 0 && h('div', { class: 'sub wrap' }, item.reactions.map((r) => `${r.emoji} ${r.name}`).join('  ')),
        h('div', { class: 'row' },
          h('a', { class: 'btn small-btn', href: `${base}/${item.id}/file?download`, download: true }, icon('download'), t('albumDownload')),
          admin && item.reports > 0 && h('button', { class: 'btn small-btn', onclick: async () => { if (await act(() => api('DELETE', `${base}/${item.id}/reports`))) load(); } }, t('albumKeep')),
          own && h('button', { class: 'btn danger small-btn', onclick: async () => {
            if (await ask(t('albumDeleteSure')) && await act(() => api('DELETE', `${base}/${item.id}`))) close();
          } }, t('remove')),
          !own && h('button', { class: 'btn small-btn', onclick: async () => {
            if (await ask(t('albumReportSure')) && await act(() => api('POST', `${base}/${item.id}/report`, {}))) dialog(t('albumReport'), h('p', { role: 'status' }, t('albumReported')), h('form', { method: 'dialog' }, h('button', { class: 'btn' }, t('close'))));
          } }, t('albumReport'))));
      mount(talk, comments.map((c) => h('div', { class: 'row nowrap album-comment' }, h('div', { class: 'grow wrap' }, h('strong', {}, c.name), ' ', c.text),
        (own || c.playerId === self.player) && h('button', { class: 'chat-icon', 'aria-label': `${t('albumCommentDelete')}: ${c.text}`, onclick: async () => {
          if (await act(() => api('DELETE', `${base}-comments/${c.id}`))) load();
        } }, icon('trash')))));
    }
    viewer = { d, refresh: load };
    openStep();
    show(item);
  }

  return self;
}

function ask(question) {
  return new Promise((resolve) => {
    let yes = false;
    const d = dialog(question, h('p', {}, question), h('div', { class: 'row' },
      h('button', { class: 'btn danger', onclick: () => { yes = true; d.close(); } }, t('yes')),
      h('button', { class: 'btn', autofocus: true, onclick: () => d.close() }, t('cancel'))));
    d.addEventListener('close', () => resolve(yes));
  });
}

// post is like api, but it can tell how far a large file is.
function post(url, body, progress) {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('POST', url);
    x.upload.onprogress = (e) => { if (e.lengthComputable) progress(e.loaded / e.total); };
    x.onerror = () => reject(new ApiError('network', 0));
    x.onload = () => {
      let data = {};
      try { data = JSON.parse(x.responseText); } catch { /* the status says enough */ }
      if (x.status === 200) resolve(data);
      else reject(new ApiError(data.error || 'server', x.status));
    };
    x.send(body);
  });
}

// still takes one image from a video for the overview. Not every phone can, and
// then the overview simply shows a play sign.
async function still(file) {
  const v = h('video', { muted: true, playsinline: true, preload: 'auto' });
  v.muted = true;
  const url = URL.createObjectURL(file);
  const when = (name) => Promise.race([new Promise((resolve, reject) => {
    v.addEventListener(name, resolve, { once: true });
    v.addEventListener('error', reject, { once: true });
  }), wait(8000).then(() => { throw new Error('slow'); })]);
  try {
    const ready = when('loadeddata');
    v.src = url;
    v.load();
    await ready;
    const sought = when('seeked');
    v.currentTime = Math.min(1, (v.duration || 0) / 3);
    await sought;
    const s = Math.min(1, 960 / Math.max(v.videoWidth, v.videoHeight));
    const c = h('canvas', { width: String(Math.max(1, Math.round(v.videoWidth * s))), height: String(Math.max(1, Math.round(v.videoHeight * s))) });
    c.getContext('2d').drawImage(v, 0, 0, c.width, c.height);
    return await new Promise((resolve) => { c.toBlob(resolve, 'image/jpeg', 0.85); });
  } catch {
    return null;
  } finally {
    v.removeAttribute('src');
    v.load();
    URL.revokeObjectURL(url);
  }
}

// ---------- organiser ----------

export function albumRules(data, act) {
  const { rules, count, used } = data;
  const save = (change) => act(() => api('PUT', '/api/admin/album-rules', { ...rules, ...change }));
  const choice = (id, key, values, value, name, change, hint) => h('div', { class: 'stack field' }, h('label', { for: id }, t(key)),
    h('select', { id, 'data-k': id, value: String(value), onchange: (e) => save({ [change]: Number(e.target.value) }) },
      [...new Set([...values, value])].sort((a, b) => a - b).map((v) => h('option', { value: String(v) }, name(v)))), hint && h('div', { class: 'sub' }, hint));
  const gb = new Intl.NumberFormat(getLocale(), { maximumFractionDigits: 1 }).format(used / 2 ** 30);
  return [h('h2', {}, t('settings')),
    h('div', { class: 'sub' }, t('albumUsed', { n: count, x: gb, y: rules.totalGB })),
    choice('al-video', 'albumMaxVideo', [0, 25, 50, 100, 250, 500], rules.videoMB, (v) => (v ? `${v} MB` : t('albumNoVideos')), 'videoMB', t('albumMaxVideoHint')),
    choice('al-total', 'albumMaxTotal', [2, 5, 10, 25, 50, 100], rules.totalGB, (v) => `${v} GB`, 'totalGB', t('albumMaxTotalHint')),
    h('label', { class: 'check' }, h('input', { type: 'checkbox', 'data-k': 'al-screen', checked: rules.screen, onchange: (e) => save({ screen: e.target.checked }) }), t('albumOnScreen')),
    count > 0 && h('a', { class: 'btn', href: '/api/admin/album.zip', download: true }, icon('download'), t('albumDownloadAll'))];
}
