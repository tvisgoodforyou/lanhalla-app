// Notifications on a locked phone. Every player turns them on per device.
import { api, ApiError, getLang, h, t } from './common.js';

const KINDS = ['direct', 'groups', 'matches', 'news'];
const able = () => isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
// Only Safari on an iPhone or iPad has this property. There it is false until
// the page is opened from the home screen.
const needsHomeScreen = () => navigator.standalone === false && !('PushManager' in window);

const encode = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const decode = (s) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));

async function current() {
  return (await (await navigator.serviceWorker.getRegistration('/'))?.pushManager.getSubscription()) || null;
}
const sameKey = (sub, key) => sub.options.applicationServerKey && encode(sub.options.applicationServerKey) === key;

async function subscribe(key) {
  await navigator.serviceWorker.register('/sw.js', { scope: '/' });
  const reg = await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub, key)) {
    await sub.unsubscribe();
    sub = null;
  }
  return sub || reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: decode(key) });
}
const save = (sub, choice) => api('PUT', '/api/push', {
  ...choice, lang: getLang(), endpoint: sub.endpoint, key: encode(sub.getKey('p256dh')), auth: encode(sub.getKey('auth')),
});

async function turnOn(push, choice) {
  // The question has to come right after the tap, before anything else.
  if (await Notification.requestPermission() !== 'granted') throw new ApiError('push_denied', 0);
  let sub;
  try {
    sub = await subscribe(push.key);
  } catch (e) {
    console.error(e);
    throw new ApiError('push_browser', 0);
  }
  await save(sub, choice);
}

export async function pushStop() {
  if (!able()) return;
  try {
    await (await current())?.unsubscribe();
  } catch { /* the server forgets this device anyway */ }
}

// pushSync repairs what changed since the last visit: another player on this
// device, another language, or a browser that got a new address.
let synced = '';
export async function pushSync(player, push) {
  if (!push?.key || !able()) return;
  const now = JSON.stringify([player, push, getLang()]);
  if (now === synced) return;
  synced = now;
  try {
    const sub = await current();
    if (!push.on) {
      await sub?.unsubscribe();
    } else if (Notification.permission !== 'granted') {
      await api('DELETE', '/api/push');
    } else if (!sub || !sameKey(sub, push.key) || push.on.lang !== getLang()) {
      await save(await subscribe(push.key), push.on);
    }
  } catch (e) {
    console.error(e);
  }
}

// pushView is the part of the profile about notifications. ui.push is a short
// message after the test.
export function pushView(push, ui, act) {
  if (!push?.url) return null; // the organiser has not turned this on
  const box = (...content) => h('section', { class: 'stack push' }, h('h2', {}, t('push')), content);
  if (!push.key) return box(h('p', { class: 'sub' }, t('pushHttps')), h('a', { href: push.url, class: 'wrap' }, push.url));
  if (needsHomeScreen()) {
    return box(h('p', {}, t('pushIphone')), h('ol', { class: 'how' }, ['pushIphone1', 'pushIphone2', 'pushIphone3'].map((k) => h('li', {}, t(k)))));
  }
  if (!able()) return box(h('p', { class: 'sub' }, t('err_push_browser')));
  if (!push.on) {
    const all = Object.fromEntries(KINDS.map((k) => [k, true]));
    return box(h('p', { class: 'sub' }, t('pushHint')),
      Notification.permission === 'denied' ? h('p', { class: 'notice' }, t('err_push_denied'))
        : h('button', { class: 'btn primary', 'data-k': 'pushon', onclick: () => act(() => turnOn(push, all)) }, t('pushOn')),
      h('p', { class: 'sub' }, t('pushSees')));
  }
  const change = (k, on) => act(async () => save(await subscribe(push.key), { ...push.on, [k]: on }));
  return box(
    h('fieldset', {}, h('legend', {}, t('pushWhat')), KINDS.map((k) => h('label', { class: 'check' },
      h('input', { type: 'checkbox', 'data-k': 'push' + k, checked: push.on[k], onchange: (e) => change(k, e.target.checked) }), t('push_' + k)))),
    h('div', { class: 'row' },
      h('button', { class: 'btn', 'data-k': 'pushtest', onclick: () => { ui.push = ''; act(async () => { await api('POST', '/api/push/test', {}); ui.push = 'pushTested'; }); } }, t('pushTry')),
      h('button', { class: 'btn', 'data-k': 'pushoff', onclick: () => { ui.push = ''; act(async () => { await api('DELETE', '/api/push'); await pushStop(); }); } }, t('pushOff'))),
    h('p', { class: 'sub' }, t('pushQuiet')),
    ui.push && h('p', { class: 'notice', role: 'status' }, t(ui.push)),
    h('p', { class: 'sub' }, t('pushSees')));
}
