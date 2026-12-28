// Chat messages that players have reported, on the management page.
import { api, getLocale, h, t } from './common.js';

const when = (s) => new Intl.DateTimeFormat(getLocale(), { weekday: 'short', hour: '2-digit', minute: '2-digit' }).format(new Date(s));
const opened = new Set(); // pictures stay closed until the organiser asks

export function reportsView(reports, act, ask) {
  const name = (x) => x || t('deletedPlayer');
  const url = (r) => `/api/admin/reports/${r.id}`;
  return [h('h2', {}, t('chatReports')), reports.map((r) => h('div', { class: 'panel stack' },
    h('div', { class: 'sub' }, t('chatReportLine', { x: name(r.reporter), y: name(r.author) }), ' · ', when(r.created)),
    r.text && h('p', { class: 'wrap chat-report-text' }, r.text),
    r.voice && h('audio', { controls: true, preload: 'none', src: url(r) + '/file', 'aria-label': t('voice') }),
    r.file && !r.voice && (opened.has(r.id)
      ? h('img', { class: 'chat-report-img', src: url(r) + '/file', alt: t('chatPhoto') })
      : h('button', { class: 'btn small-btn', 'data-k': 'img' + r.id, onclick: (e) => {
        opened.add(r.id);
        e.target.replaceWith(h('img', { class: 'chat-report-img', src: url(r) + '/file', alt: t('chatPhoto') }));
      } }, t('chatShowPhoto'))),
    h('div', { class: 'row' },
      r.gone ? h('span', { class: 'sub' }, t('chatDeleted'))
        : h('button', { class: 'btn danger small-btn', 'data-k': 'rdel' + r.id, onclick: async () => {
          if (await ask(t('chatDeleteSure'))) act(() => api('DELETE', url(r) + '/message'));
        } }, t('chatDeleteMessage')),
      h('button', { class: 'btn small-btn', 'data-k': 'rok' + r.id, onclick: () => act(() => api('DELETE', url(r))) }, t('chatReportDone')))))];
}
