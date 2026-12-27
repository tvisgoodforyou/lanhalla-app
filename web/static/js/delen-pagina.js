// The page of the small program that players download to show their game.
import { api, applyTheme, getLang, h, langSelect, loadTexts, mount, setLang, t } from './common.js';
import { canShare, createSharing, shareView } from './delen.js';

const app = document.getElementById('app');
const share = createSharing({ changed: draw });
let ticket = null;

function draw() {
  document.title = (share.live ? '● ' + t('castTagLive') + ' · ' : '') + t('castMine');
  mount(app, h('div', { class: 'phone share-page' },
    h('header', { class: 'bar' }, h('div', { class: 'grow' }, h('div', { class: 'over' }, ticket.name), h('h1', {}, t('castMine')))),
    h('main', { class: 'content' },
      canShare() ? shareView(share, false) : h('p', { class: 'notice' }, t('castBrowser')),
      h('section', { class: 'card stack' }, h('div', { class: 'sub' }, t('castFairHint')), h('div', { class: 'sub' }, t('castCloseHint', { x: ticket.server }))),
      langSelect(getLang(), (l) => { setLang(l); draw(); }))));
}

applyTheme();
await loadTexts();
ticket = await api('GET', '/ticket');
setLang(ticket.lang);
draw();
new EventSource('/open'); // the program stops when this page is closed
