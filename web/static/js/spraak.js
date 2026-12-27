// Voice messages: recording and playing.
import { ApiError, h, icon, t } from './common.js';

const RATE = 16000;
export const MAX_SECONDS = 120;
export const canRecord = () => location.protocol === 'https:' && Boolean(navigator.mediaDevices?.getUserMedia) && 'AudioWorkletNode' in window;
export const seconds = (n) => `${Math.floor(n / 60)}:${String(Math.floor(n % 60)).padStart(2, '0')}`;

// record starts right away. onEnd is called when the time is up, or when
// something else takes the microphone.
export async function record(onEnd) {
  const ctx = new AudioContext(); // before any waiting, or an iPhone keeps it silent
  let stream = null;
  const parts = [];
  let length = 0;
  let ended = false;
  const end = () => {
    if (ended) return;
    ended = true;
    document.removeEventListener('visibilitychange', hidden);
    stream?.getTracks().forEach((x) => x.stop()); // the light of the microphone goes out
    ctx.close().catch(() => {});
    onEnd();
  };
  const hidden = () => { if (document.visibilityState !== 'visible') end(); };
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
    await ctx.audioWorklet.addModule('/static/js/opname.js');
    await ctx.resume();
  } catch (e) {
    onEnd = () => {};
    end();
    throw new ApiError(e.name === 'NotAllowedError' ? 'voice_denied' : 'voice_mic', 0);
  }
  const node = new AudioWorkletNode(ctx, 'opname', { numberOfOutputs: 0, channelCount: 1, channelCountMode: 'explicit' });
  node.port.onmessage = (e) => {
    if (ended) return;
    parts.push(e.data);
    length += e.data.length;
    if (length >= MAX_SECONDS * ctx.sampleRate) end();
  };
  ctx.createMediaStreamSource(stream).connect(node);
  stream.getTracks()[0].addEventListener('ended', end);
  document.addEventListener('visibilitychange', hidden);
  const rate = ctx.sampleRate;
  return {
    end,
    get time() { return Math.min(MAX_SECONDS, length / rate); },
    // file makes the recording smaller and plain, so that every phone can play it.
    async file() {
      end();
      if (length < rate / 2) throw new ApiError('voice_short', 0);
      const small = new OfflineAudioContext(1, Math.min(MAX_SECONDS * RATE, Math.ceil(length / rate * RATE)), RATE);
      const buffer = small.createBuffer(1, length, rate);
      let at = 0;
      for (const p of parts) {
        buffer.copyToChannel(p, 0, at);
        at += p.length;
      }
      const source = small.createBufferSource();
      source.buffer = buffer;
      source.connect(small.destination);
      source.start();
      return wav((await small.startRendering()).getChannelData(0));
    },
  };
}

function wav(samples) {
  const v = new DataView(new ArrayBuffer(44 + samples.length * 2));
  const word = (at, s) => [...s].forEach((c, i) => v.setUint8(at + i, c.charCodeAt(0)));
  word(0, 'RIFF');
  v.setUint32(4, 36 + samples.length * 2, true);
  word(8, 'WAVEfmt ');
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true);
  v.setUint16(22, 1, true);
  v.setUint32(24, RATE, true);
  v.setUint32(28, RATE * 2, true);
  v.setUint16(32, 2, true);
  v.setUint16(34, 16, true);
  word(36, 'data');
  v.setUint32(40, samples.length * 2, true);
  samples.forEach((s, i) => v.setInt16(44 + i * 2, Math.max(-1, Math.min(1, s)) * 32767, true));
  return new Blob([v], { type: 'audio/wav' });
}

// Only one message plays at a time.
let playing = null;
export function stopPlaying() { playing?.pause(); }

// voicePlayer is a play button with a line that shows how far it is.
export function voicePlayer(src, length, onFail = () => {}) {
  const audio = new Audio();
  audio.preload = 'none';
  audio.src = src;
  const button = h('button', { type: 'button', class: 'chat-icon' });
  const line = h('input', { type: 'range', min: '0', max: String(length), step: '0.1', value: '0', 'aria-label': t('voice') });
  const time = h('span', { class: 'small' });
  const show = () => {
    const on = !audio.paused;
    button.replaceChildren(icon(on ? 'pause' : 'play'));
    button.setAttribute('aria-label', t(on ? 'voicePause' : 'voicePlay'));
    line.value = String(audio.currentTime);
    line.setAttribute('aria-valuetext', seconds(audio.currentTime));
    time.textContent = seconds(on || audio.currentTime ? audio.currentTime : length);
  };
  button.addEventListener('click', async () => {
    if (!audio.paused) return audio.pause();
    if (playing !== audio) stopPlaying();
    playing = audio;
    try {
      await audio.play();
    } catch (e) {
      if (e.name !== 'AbortError') onFail(new ApiError('voice_play', 0));
    }
  });
  line.addEventListener('input', () => { audio.currentTime = Number(line.value); });
  audio.addEventListener('ended', () => { audio.currentTime = 0; });
  for (const e of ['play', 'pause', 'timeupdate', 'seeked']) audio.addEventListener(e, show);
  show();
  return h('div', { class: 'voice' }, button, line, time);
}
