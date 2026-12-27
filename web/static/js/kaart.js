// Choosing where the LAN party is: type it, search for it or tap on the map.
// Typing alone sends nothing. Our own server asks OpenStreetMap, and only after
// someone presses the search button or opens the map.
import { api, errorText, getLang, h, icon, mount, t } from './common.js';

const SIZE = 256; // of one square of the map
const MAX_ZOOM = 19;
const MAX_LAT = 85.0511;
const START = { lat: 50, lon: 8, zoom: 4 }; // Europe

// Where a spot is on the flat map, as a number between 0 and 1, and back.
const toX = (lon) => (lon + 180) / 360;
const toY = (lat) => (1 - Math.asinh(Math.tan(lat * Math.PI / 180)) / Math.PI) / 2;
const toLon = (x) => x * 360 - 180;
const toLat = (y) => Math.atan(Math.sinh(Math.PI * (1 - 2 * y))) * 180 / Math.PI;
const between = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

export const mapLink = (pin) => `https://www.openstreetmap.org/?mlat=${pin.lat}&mlon=${pin.lon}#map=17/${pin.lat}/${pin.lon}`;

// createPlace makes the box for the place. It stays the same element while the
// page around it is drawn again. It changes edition.place and edition.pin.
export function createPlace(edition, changed) {
  let map = null;
  let results = null; // null: not searched yet
  let near = ''; // the address of the pin
  let filled = ''; // what we typed for the organiser, which may be replaced
  let busy = false;
  let problem = '';
  let asked = 0;

  const input = h('input', {
    id: 'f-place', 'data-k': 'f-place', maxlength: '80', value: edition.place, autocomplete: 'off',
    oninput: () => { edition.place = input.value; changed(); },
  });
  const below = h('div', { class: 'stack' });
  const el = h('div', { class: 'stack field' }, h('label', { for: 'f-place' }, t('location')),
    h('form', { class: 'row nowrap', onsubmit: search }, h('div', { class: 'grow' }, input),
      h('button', { class: 'btn', 'data-k': 'mapsearch' }, icon('search'), t('mapSearch'))),
    below);

  function write(text) {
    input.value = edition.place = filled = text;
    changed();
  }

  // Only the last question counts, when answers arrive in another order.
  async function look(url, body) {
    const mine = ++asked;
    busy = true;
    problem = '';
    draw();
    let places = null;
    try {
      ({ places } = await api('POST', url, { ...body, lang: getLang() }));
    } catch (e) {
      if (mine === asked) problem = errorText(e);
    }
    if (mine !== asked) return null;
    busy = false;
    return places;
  }

  async function search(e) {
    e.preventDefault();
    const text = input.value.trim();
    if (!text) return input.focus();
    results = null;
    const places = await look('/api/admin/map/search', { text });
    if (places) results = places;
    draw();
  }

  function choose(p) {
    asked++;
    busy = false;
    results = null;
    near = '';
    write(p.name);
    edition.pin = { lat: p.lat, lon: p.lon };
    open();
    map.go(p.lat, p.lon, p.zoom);
    draw();
  }

  async function tapped(pin) {
    edition.pin = pin;
    results = null;
    near = '';
    map.redraw();
    const places = await look('/api/admin/map/name', { pin });
    // Text that someone typed is never replaced without asking.
    if (places?.length) {
      if (!input.value.trim() || input.value === filled) write(places[0].name);
      else if (input.value !== places[0].name) near = places[0].name;
    }
    draw();
  }

  function open() {
    map ||= createMap(() => edition.pin, tapped);
  }

  function draw() {
    mount(below,
      h('p', { class: 'error', role: 'alert' }, problem),
      busy && h('div', { class: 'sub', role: 'status' }, t('mapBusy')),
      results && (results.length
        ? h('ul', { class: 'map-results', 'aria-label': t('mapResults') }, results.map((p, i) => h('li', {},
          h('button', { type: 'button', 'data-k': 'place' + i, onclick: () => choose(p) }, icon('pin'),
            h('span', { class: 'grow' }, h('strong', {}, p.name), p.full !== p.name && h('span', { class: 'sub' }, p.full))))))
        : h('div', { class: 'sub', role: 'status' }, t('mapNothing'))),
      !map && h('button', { type: 'button', class: 'btn map-open', 'data-k': 'mapopen', onclick: () => {
        open();
        if (edition.pin) map.go(edition.pin.lat, edition.pin.lon, 16);
        draw();
      } }, icon('pin'), t(edition.pin ? 'mapShow' : 'mapPick')),
      map && [h('div', { class: 'sub' }, t('mapHow')), map.el],
      near && h('button', { type: 'button', class: 'btn map-open', 'data-k': 'mapnear', onclick: () => { write(near); near = ''; draw(); } }, t('mapUse', { x: near })),
      edition.pin && h('div', { class: 'row spread' }, h('span', { class: 'sub grow' }, t('mapWho')),
        h('button', { type: 'button', class: 'btn small-btn', 'data-k': 'mapremove', onclick: () => { asked++; busy = false; edition.pin = null; near = ''; map?.redraw(); draw(); } }, t('mapRemove'))),
      h('div', { class: 'sub' }, t('mapPrivacy')));
  }

  draw();
  return el;
}

// createMap is a small map: drag, zoom and tap. onTap gets the chosen spot.
function createMap(getPin, onTap) {
  let zoom = START.zoom;
  let x = toX(START.lon);
  let y = toY(START.lat);
  const shown = new Map(); // the squares on the page, by name
  const fingers = new Map();
  let moved = 0;
  let spread = 0;
  let lastWheel = 0;

  const squares = h('div', { class: 'map-squares' });
  const marker = h('div', { class: 'map-pin', hidden: true }, icon('pin'));
  const note = h('div', { class: 'map-note', role: 'status', hidden: true }, t('err_map_offline'));
  const button = (name, label, step) => h('button', { type: 'button', class: 'btn square', 'data-k': 'map' + name, 'aria-label': t(label), onclick: () => zoomBy(step) }, name === 'in' ? '+' : '−');
  const el = h('div', {
    class: 'map', tabindex: '0', role: 'group', 'aria-label': t('mapKeys'), 'data-k': 'map',
    onpointerdown: down, onpointermove: move, onpointerup: up, onpointercancel: up, onkeydown: key,
  }, squares, marker, h('div', { class: 'map-cross', 'aria-hidden': 'true' }), note,
  h('div', { class: 'map-zoom' }, button('in', 'mapIn', 1), button('out', 'mapOut', -1)),
  h('a', { class: 'map-credit', href: 'https://www.openstreetmap.org/copyright', target: '_blank', rel: 'noopener noreferrer' }, t('mapCredit')));
  el.addEventListener('wheel', wheel, { passive: false });
  new ResizeObserver(redraw).observe(el);

  function redraw() {
    const { clientWidth: w, clientHeight: tall } = el;
    if (!w || !tall) return;
    const n = 2 ** zoom;
    const all = n * SIZE;
    y = between(y, 0, 1);
    x -= Math.floor(x);
    const left = Math.round(x * all - w / 2);
    const top = Math.round(y * all - tall / 2);
    const keep = new Set();
    for (let row = Math.max(0, Math.floor(top / SIZE)); row <= Math.min(n - 1, Math.floor((top + tall - 1) / SIZE)); row++) {
      for (let col = Math.floor(left / SIZE); col <= Math.floor((left + w - 1) / SIZE); col++) {
        const id = `${zoom}/${col}/${row}`;
        keep.add(id);
        let img = shown.get(id);
        if (!img) {
          img = h('img', {
            src: `/api/admin/map/${zoom}/${((col % n) + n) % n}/${row}`, alt: '', draggable: 'false',
            onload: () => { note.hidden = true; },
            onerror: () => { img.remove(); shown.delete(id); note.hidden = false; }, // tried again when the map moves
          });
          shown.set(id, img);
          squares.append(img);
        }
        img.style.left = col * SIZE - left + 'px';
        img.style.top = row * SIZE - top + 'px';
      }
    }
    for (const [id, img] of shown) {
      if (!keep.has(id)) {
        shown.delete(id);
        img.remove();
      }
    }
    const pin = getPin();
    marker.hidden = !pin;
    if (pin) {
      // The world goes round: show the pin on the side that is in sight.
      const off = toX(pin.lon) - x;
      marker.style.left = (off - Math.round(off)) * all + w / 2 + 'px';
      marker.style.top = toY(pin.lat) * all - top + 'px';
    }
  }

  // zoomBy keeps the spot under the mouse or fingers in its place.
  function zoomBy(step, dx = 0, dy = 0) {
    const next = between(zoom + step, 2, MAX_ZOOM);
    if (next === zoom) return;
    const f = 1 / (2 ** zoom * SIZE) - 1 / (2 ** next * SIZE);
    x += dx * f;
    y += dy * f;
    zoom = next;
    redraw();
  }
  function pan(dx, dy) {
    x += dx / (2 ** zoom * SIZE);
    y += dy / (2 ** zoom * SIZE);
    redraw();
  }
  const fromMiddle = (e) => {
    const box = el.getBoundingClientRect();
    return [e.clientX - box.left - el.clientLeft - el.clientWidth / 2, e.clientY - box.top - el.clientTop - el.clientHeight / 2];
  };
  function tap(dx, dy) {
    const all = 2 ** zoom * SIZE;
    const across = x + dx / all;
    const round = (v) => Math.round(v * 1e5) / 1e5;
    onTap({ lat: round(between(toLat(between(y + dy / all, 0, 1)), -MAX_LAT, MAX_LAT)), lon: round(toLon(across - Math.floor(across))) });
  }

  const distance = () => {
    const [a, b] = [...fingers.values()];
    return Math.hypot(a[0] - b[0], a[1] - b[1]);
  };
  function down(e) {
    if (e.button || e.target.closest('button, a')) return;
    if (!fingers.size) moved = 0;
    fingers.set(e.pointerId, fromMiddle(e));
    el.setPointerCapture(e.pointerId);
    if (fingers.size === 2) {
      moved = Infinity; // not a tap any more
      spread = distance();
    }
  }
  function move(e) {
    const was = fingers.get(e.pointerId);
    if (!was) return;
    const now = fromMiddle(e);
    fingers.set(e.pointerId, now);
    if (fingers.size === 1) {
      moved += Math.hypot(now[0] - was[0], now[1] - was[1]);
      if (moved > 6) pan(was[0] - now[0], was[1] - now[1]);
    } else if (fingers.size === 2) {
      const [a, b] = [...fingers.values()];
      const grown = distance() / spread;
      if (grown > 1.5 || grown < 0.67) {
        zoomBy(grown > 1 ? 1 : -1, (a[0] + b[0]) / 2, (a[1] + b[1]) / 2);
        spread = distance();
      }
    }
  }
  function up(e) {
    if (!fingers.delete(e.pointerId)) return;
    if (e.type === 'pointerup' && !fingers.size && moved <= 6) tap(...fromMiddle(e));
  }
  function wheel(e) {
    e.preventDefault();
    if (!e.deltaY || e.timeStamp - lastWheel < 180) return;
    lastWheel = e.timeStamp;
    zoomBy(e.deltaY < 0 ? 1 : -1, ...fromMiddle(e));
  }
  function key(e) {
    if (e.target !== el || e.ctrlKey || e.metaKey || e.altKey) return;
    const doing = {
      ArrowLeft: () => pan(-80, 0), ArrowRight: () => pan(80, 0), ArrowUp: () => pan(0, -80), ArrowDown: () => pan(0, 80),
      '+': () => zoomBy(1), '=': () => zoomBy(1), '-': () => zoomBy(-1), Enter: () => tap(0, 0),
    }[e.key];
    if (!doing) return;
    e.preventDefault();
    doing();
  }

  return {
    el, redraw,
    go(lat, lon, z) { [x, y, zoom] = [toX(lon), toY(lat), z]; redraw(); },
  };
}
