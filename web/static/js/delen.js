// Sharing the window of a game with the server of this LAN party, for a page on
// the PC itself or over https. The player picks the window in the browser.
import { h, t } from './common.js';

const WIDTH = 1920;
const HEIGHT = 1080;
const FPS = 60;
const BITS = 8e6;
const AGAIN = 3000; // after the connection was lost

export const canShare = () => window.isSecureContext && Boolean(navigator.mediaDevices?.getDisplayMedia);

// createSharing keeps one shared window. auth gives extra headers.
export function createSharing({ auth = async () => ({}), changed }) {
  const video = h('video', { class: 'share-preview', autoplay: true, playsinline: true, muted: true });
  video.muted = true;
  const s = { on: false, live: false, error: '', video, start, stop };
  let stream = null;
  let pc = null;
  let session = '';
  let timer = 0;

  async function start() {
    s.error = '';
    let picked;
    try {
      // The whole screen is not offered: it would show messages and passwords.
      picked = await navigator.mediaDevices.getDisplayMedia({
        video: { displaySurface: 'window', width: { max: WIDTH }, height: { max: HEIGHT }, frameRate: { ideal: FPS, max: FPS }, cursor: 'always' },
        audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: false },
        monitorTypeSurfaces: 'exclude', selfBrowserSurface: 'exclude', surfaceSwitching: 'exclude', systemAudio: 'exclude', windowAudio: 'window',
      });
    } catch (e) {
      if (e.name !== 'NotAllowedError') s.error = 'share_failed'; // otherwise the player pressed cancel
      return changed();
    }
    const [track] = picked.getVideoTracks();
    if (track.getSettings().displaySurface !== 'window') {
      picked.getTracks().forEach((x) => x.stop());
      s.error = 'share_window';
      return changed();
    }
    stream?.getTracks().forEach((x) => x.stop());
    stream = picked;
    track.contentHint = 'motion';
    track.onended = () => { if (stream === picked) stop(); }; // the game was closed, or the button of the browser
    video.srcObject = new MediaStream([track]);
    s.on = true;
    changed();
    connect();
  }

  async function connect() {
    clearTimeout(timer);
    drop();
    const mine = new RTCPeerConnection();
    pc = mine;
    const lost = (code) => {
      if (pc !== mine) return;
      s.live = false;
      s.error = code;
      drop();
      timer = setTimeout(connect, AGAIN);
      changed();
    };
    mine.onconnectionstatechange = () => {
      if (pc !== mine) return;
      if (mine.connectionState === 'connected') {
        s.live = true;
        s.error = '';
        changed();
      } else if (mine.connectionState === 'failed') lost('share_network');
    };
    try {
      for (const track of stream.getTracks()) {
        const way = mine.addTransceiver(track, { direction: 'sendonly', streams: [stream], sendEncodings: track.kind === 'video' ? [{ maxBitrate: BITS, maxFramerate: FPS }] : [{ maxBitrate: 160e3 }] });
        if (track.kind !== 'video') continue;
        // The video card can make H.264, which costs the game the least.
        const all = RTCRtpSender.getCapabilities('video').codecs;
        const h264 = all.filter((c) => c.mimeType === 'video/H264');
        if (h264.length) way.setCodecPreferences([...h264, ...all.filter((c) => c.mimeType === 'video/rtx')]);
      }
      await mine.setLocalDescription();
      if (mine.iceGatheringState !== 'complete') {
        await new Promise((done) => {
          mine.onicegatheringstatechange = () => mine.iceGatheringState === 'complete' && done();
          setTimeout(done, 1000);
        });
      }
      const res = await fetch('/api/cast/whip', { method: 'POST', headers: { 'Content-Type': 'application/sdp', ...await auth() }, body: mine.localDescription.sdp });
      if (!res.ok) {
        const { error } = await res.json().catch(() => ({}));
        if (pc === mine && (res.status === 401 || res.status === 404)) { // trying again does not help
          stop();
          s.error = res.status === 401 ? 'share_old' : 'share_off';
          return changed();
        }
        return lost(error || 'network');
      }
      const place = res.headers.get('Location') || '';
      const sdp = await res.text();
      if (pc !== mine) return end(place); // stopped while we waited
      session = place;
      await mine.setRemoteDescription({ type: 'answer', sdp });
    } catch {
      lost('network');
    }
  }

  // end tells the server at once; without it, the server notices in seconds.
  async function end(place) {
    if (place) fetch(place, { method: 'DELETE', headers: await auth(), keepalive: true }).catch(() => {});
  }
  function drop() {
    pc?.close();
    pc = null;
    end(session);
    session = '';
  }
  function stop() {
    clearTimeout(timer);
    stream?.getTracks().forEach((x) => x.stop());
    stream = null;
    video.srcObject = null;
    drop();
    s.on = s.live = false;
    s.error = '';
    changed();
  }
  addEventListener('pagehide', () => { if (s.on) stop(); });
  return s;
}

// shareView is the same in Lanhalla and in the small program.
export function shareView(s, shown) {
  return h('section', { class: 'card stack' },
    h('div', { class: 'row spread' }, h('h2', { role: 'status' }, t(!s.on ? 'castNotLive' : !s.live ? 'castConnecting' : shown ? 'castShown' : 'castLive')), h('span', { class: 'tag ' + (s.live ? 'live' : '') }, t(s.live ? 'castTagLive' : 'outsideOff'))),
    s.error && h('p', { class: 'error', role: 'alert' }, t('err_' + s.error)),
    s.on && s.video,
    h('div', { class: 'sub' }, t(s.on ? 'castLiveHint' : 'castPrivacy')),
    h('div', { class: 'row' }, s.on
      ? [h('button', { class: 'btn danger', 'data-k': 'sharestop', onclick: s.stop }, t('castStop')), h('button', { class: 'btn', 'data-k': 'sharestart', onclick: s.start }, t('castOther'))]
      : h('button', { class: 'btn primary big', 'data-k': 'sharestart', onclick: s.start }, t('castStart'))),
    !s.on && h('div', { class: 'sub' }, t('castPick')));
}
