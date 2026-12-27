// The game view of the players, for the big screen and for OBS: one player on
// the whole screen, or two next to each other. New players are connected first
// and only shown once their picture moves, so there is no black gap.
import { h, playerName } from './common.js';

const PATIENCE = 8000; // how long a picture may take to arrive

// createGameView returns show(players), which tells whether a player is on now.
export function createGameView({ token, sound = false, onChange = () => {} }) {
  const root = h('div', { class: 'gameview' });
  document.body.append(root);
  const views = new Map(); // by player
  let wanted = [];
  let onScreen = [];

  function open(player) {
    const pc = new RTCPeerConnection();
    const video = h('video', { autoplay: true, playsinline: true, muted: true });
    video.muted = true;
    const name = h('div', { class: 'gameview-name cut' }, playerName(player));
    const view = { id: player.id, pc, video, name, box: h('div', { class: 'gameview-tile' }, video, name), started: Date.now(), moving: false, failed: false };
    const stream = new MediaStream();
    pc.ontrack = (e) => {
      stream.addTrack(e.track);
      video.srcObject = stream;
    };
    pc.addTransceiver('video', { direction: 'recvonly' });
    if (sound) pc.addTransceiver('audio', { direction: 'recvonly' });
    video.requestVideoFrameCallback(() => {
      view.moving = true;
      arrange();
    });
    views.set(player.id, view);
    root.append(view.box);
    connect(view).catch(() => { view.failed = true; });
  }

  async function connect({ pc, id }) {
    await pc.setLocalDescription();
    // No outside server is asked, so finding the addresses takes a moment at most.
    if (pc.iceGatheringState !== 'complete') {
      await new Promise((done) => {
        pc.onicegatheringstatechange = () => pc.iceGatheringState === 'complete' && done();
        setTimeout(done, 1000);
      });
    }
    const res = await fetch(`/api/screen/cast/${id}`, { method: 'POST', headers: { 'Content-Type': 'application/sdp', Authorization: 'Bearer ' + token }, body: pc.localDescription.sdp });
    if (!res.ok) throw new Error(String(res.status));
    await pc.setRemoteDescription({ type: 'answer', sdp: await res.text() });
  }

  function close(view) {
    view.pc.close();
    view.box.remove();
    views.delete(view.id);
  }

  const broken = (v) => v.failed || ['failed', 'closed'].includes(v.pc.connectionState) || (!v.moving && Date.now() - v.started > PATIENCE);

  function arrange() {
    for (const p of wanted) if (views.has(p.id)) views.get(p.id).name.textContent = playerName(p);
    const ready = wanted.map((p) => p.id).filter((id) => views.get(id)?.moving);
    // Keep the old picture until every new one is there, unless it is gone.
    if (ready.length === wanted.length || !onScreen.some((id) => views.has(id))) onScreen = ready;
    onScreen = onScreen.filter((id) => views.has(id));
    for (const v of [...views.values()]) {
      const place = onScreen.indexOf(v.id);
      if (place < 0 && !wanted.some((p) => p.id === v.id)) {
        close(v);
        continue;
      }
      v.box.classList.toggle('on', place >= 0);
      v.box.classList.toggle('half', onScreen.length === 2);
      v.box.classList.toggle('second', place === 1);
      // Two games at once is noise: only the left one has sound.
      const quiet = !sound || place !== 0;
      if (v.video.muted !== quiet) {
        v.video.muted = quiet;
        // A normal browser may refuse sound until someone clicks; OBS does not.
        if (!quiet) v.video.play().catch(() => { v.video.muted = true; v.video.play().catch(() => {}); });
      }
    }
    // It stays in the page: a video that is not drawn at all never starts.
    if (root.classList.contains('on') !== onScreen.length > 0) {
      root.classList.toggle('on');
      onChange();
    }
  }

  function step() {
    for (const v of [...views.values()]) if (broken(v)) close(v);
    for (const p of wanted) if (!views.has(p.id)) open(p);
    arrange();
  }
  setInterval(() => { if (wanted.length || views.size) step(); }, 1000);

  return {
    root,
    on: () => onScreen.length > 0,
    show(players) {
      wanted = players;
      step();
    },
  };
}
