// Live audio: RX monitoring, TX capture and the PTT state machine over /api/audio.
import { RX_WORKLET, TX_WORKLET } from './worklets';
import { wsUrl } from '../api';
import { channels, can, toast } from '../state.svelte';

export type PttState = 'idle' | 'requesting' | 'tx' | 'hang';

interface ChannelPrefs {
  monitor: boolean;
  mute: boolean;
  volume: number; // 0 … 1.5
}

const PREFS_KEY = 'audio.prefs.v1';
const TARGET_KEY = 'ptt.target.v1';
const MASTER_KEY = 'audio.master.v1';
const AGC_KEY = 'audio.agc.v1';
const PLAY_KEY = 'audio.play.v1';

/** Which locally originated audio the browser plays back. */
export interface PlayPrefs {
  own: boolean; // this console's own PTT transmissions
  dispatchers: boolean; // other consoles' PTT transmissions
  announcements: boolean; // station ID, time and scheduled/manual announcements
}

// Frame flags set by the server (internal/engine/call.go).
const F_EMERGENCY = 1;
const F_DISPATCHER = 2;
const F_ANNOUNCEMENT = 4;
const F_OWN = 8;

function loadJson<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? { ...fallback, ...JSON.parse(raw) } : fallback;
  } catch {
    return fallback;
  }
}

export const audio = $state({
  supported: typeof AudioContext !== 'undefined' && 'audioWorklet' in AudioContext.prototype,
  secure: window.isSecureContext && !!navigator.mediaDevices?.getUserMedia,
  running: false,
  starting: false,
  // Audio was on and the browser stopped it (suspended or interrupted
  // context, stalled output): nothing is played until it resumes.
  stopped: false,
  // When received audio last had to be dropped because playback is off.
  missedAt: 0,
  link: 'offline' as 'offline' | 'connecting' | 'online',
  prefs: loadJson<Record<string, ChannelPrefs>>(PREFS_KEY, {}),
  master: loadJson(MASTER_KEY, { v: 1 }).v,
  agc: loadJson(AGC_KEY, { on: true }).on,
  play: loadJson<PlayPrefs>(PLAY_KEY, { own: false, dispatchers: true, announcements: true }),
  levels: {} as Record<number, { peak: number; ms: number; playing: boolean }>,
  emergencyFrames: {} as Record<number, number>,
  mic: 'none' as 'none' | 'pending' | 'ready' | 'denied',
  micLevel: 0,
  ptt: {
    state: 'idle' as PttState,
    channel: '' as string,
    since: 0,
    reason: '' as string,
  },
  target: loadJson(TARGET_KEY, { channel: '', dst: 0, group: true }),
  // When the last call from this console was active; 0 = nothing to return from.
  returnFrom: 0,
  hangMs: 3000,
  framesTx: 0,
});

// ---- channel prefs --------------------------------------------------------

export function prefsFor(id: string): ChannelPrefs {
  return audio.prefs[id] ?? { monitor: true, mute: false, volume: 1 };
}

export function setPrefs(id: string, patch: Partial<ChannelPrefs>) {
  audio.prefs[id] = { ...prefsFor(id), ...patch };
  try {
    localStorage.setItem(PREFS_KEY, JSON.stringify(audio.prefs));
  } catch {
    /* ignore */
  }
  applyGains();
  sendListen();
}

export function saveTarget() {
  audio.returnFrom = 0; // a new choice stays until the next call
  try {
    localStorage.setItem(TARGET_KEY, JSON.stringify(audio.target));
  } catch {
    /* ignore */
  }
}

// ---- context / graph ------------------------------------------------------

let ctx: AudioContext | null = null;
let rxNode: AudioWorkletNode | null = null;
let txNode: AudioWorkletNode | null = null;
let master: GainNode | null = null;
let micStream: MediaStream | null = null;
let micSource: MediaStreamAudioSourceNode | null = null;
let workletsLoaded: Promise<void> | null = null;

export function getContext(): AudioContext | null {
  if (!ctx && typeof AudioContext !== 'undefined') {
    ctx = new AudioContext({ latencyHint: 'interactive' });
    // "running" means live audio is playing: the context runs and the RX
    // mixer exists. The context alone also runs for alarm tones.
    ctx.onstatechange = () => {
      const run = ctx?.state === 'running' && !!rxNode;
      if (!run && audio.running) lostAudio(`context ${ctx?.state}`);
      if (run) audio.stopped = false;
      audio.running = run;
    };
  }
  return ctx;
}

function loadWorklets(c: AudioContext): Promise<void> {
  if (!workletsLoaded) {
    const add = (src: string) => {
      const url = URL.createObjectURL(new Blob([src], { type: 'application/javascript' }));
      return c.audioWorklet.addModule(url).finally(() => URL.revokeObjectURL(url));
    };
    workletsLoaded = Promise.all([add(RX_WORKLET), add(TX_WORKLET)]).then(() => undefined);
  }
  return workletsLoaded;
}

let starting: Promise<boolean> | null = null;

/** Must be called from a user gesture (browser autoplay policy). */
export function startAudio(): Promise<boolean> {
  if (!starting) starting = doStartAudio().finally(() => (starting = null));
  return starting;
}

async function doStartAudio(): Promise<boolean> {
  if (!audio.supported) {
    toast('This browser has no AudioWorklet support. Live audio is unavailable.', 'error');
    return false;
  }
  if (audio.running && rxNode) return true;
  audio.starting = true;
  try {
    const c = getContext()!;
    await c.resume();
    await loadWorklets(c);
    if (!rxNode) {
      rxNode = new AudioWorkletNode(c, 'dmr-rx', {
        numberOfInputs: 0,
        numberOfOutputs: 1,
        outputChannelCount: [1],
        processorOptions: { targetMs: 80, agc: audio.agc },
      });
      // Master volume is applied inside the mixer, before its limiter, so
      // settings above 100 % get louder without clipping.
      master = c.createGain();
      master.gain.value = 1;
      rxNode.connect(master).connect(c.destination);
      rxNode.port.postMessage({ t: 'master', v: audio.master });
      rxNode.port.onmessage = (e) => {
        if (e.data.t === 'levels') {
          audio.levels = e.data.lv;
          lastLevels = performance.now();
        }
      };
      rxNode.onprocessorerror = () => {
        dropRx();
        lostAudio('playback processor failed');
      };
      lastLevels = performance.now();
    }
    audio.running = c.state === 'running';
    if (audio.running) audio.stopped = false;
    applyGains();
    sendListen();
    return audio.running;
  } catch (e) {
    toast(`Audio could not start: ${(e as Error).message}`, 'error');
    return false;
  } finally {
    audio.starting = false;
  }
}

export function setMaster(v: number) {
  audio.master = v;
  rxNode?.port.postMessage({ t: 'master', v });
  try { localStorage.setItem(MASTER_KEY, JSON.stringify({ v })); } catch { /* private mode */ }
}

/** Voice leveling (AGC + limiter) for live monitoring. */
export function setAgc(on: boolean) {
  audio.agc = on;
  rxNode?.port.postMessage({ t: 'agc', on });
  try { localStorage.setItem(AGC_KEY, JSON.stringify({ on })); } catch { /* private mode */ }
}

export function setPlay(patch: Partial<PlayPrefs>) {
  audio.play = { ...audio.play, ...patch };
  try { localStorage.setItem(PLAY_KEY, JSON.stringify(audio.play)); } catch { /* private mode */ }
}

/** Whether a frame with these flags is played under the current preferences. */
function playable(flags: number): boolean {
  if (flags & F_EMERGENCY) return true;
  if (flags & F_ANNOUNCEMENT) return audio.play.announcements;
  if (flags & F_OWN) return audio.play.own;
  if (flags & F_DISPATCHER) return audio.play.dispatchers;
  return true;
}

function applyGains() {
  if (!rxNode) return;
  for (const ch of channels.values()) {
    const p = prefsFor(ch.id);
    const g = !p.monitor || p.mute ? 0 : p.volume;
    rxNode.port.postMessage({ t: 'gain', idx: ch.idx, gain: g });
  }
}

// ---- audio WebSocket ------------------------------------------------------

let sock: WebSocket | null = null;
let wanted = false;
let backoff = 1000;
let lastListen = '';

export function connectAudio() {
  if (!can('viewer')) return;
  wanted = true;
  if (sock && (sock.readyState === WebSocket.OPEN || sock.readyState === WebSocket.CONNECTING)) return;
  audio.link = 'connecting';
  const s = new WebSocket(wsUrl('/api/audio'));
  s.binaryType = 'arraybuffer';
  sock = s;
  s.onopen = () => {
    backoff = 1000;
    audio.link = 'online';
    lastListen = '';
    sendListen();
  };
  s.onmessage = (ev) => {
    if (typeof ev.data === 'string') onControl(ev.data);
    else onFrame(ev.data as ArrayBuffer);
  };
  s.onclose = () => {
    if (sock !== s) return;
    sock = null;
    audio.link = 'offline';
    linkLost();
    if (wanted) {
      setTimeout(connectAudio, backoff);
      backoff = Math.min(backoff * 2, 15000);
    }
  };
  s.onerror = () => s.close();
}

export function disconnectAudio() {
  wanted = false;
  sock?.close();
  sock = null;
  audio.link = 'offline';
}

function send(obj: unknown) {
  if (sock?.readyState === WebSocket.OPEN) sock.send(JSON.stringify(obj));
}

/** Tell the server which channel indices to stream. Nothing while audio is not started. */
export function sendListen() {
  const idx = audio.running
    ? [...channels.values()].filter((c) => prefsFor(c.id).monitor).map((c) => c.idx).sort((a, b) => a - b)
    : [];
  const key = idx.join(',');
  if (key === lastListen || sock?.readyState !== WebSocket.OPEN) return;
  lastListen = key;
  send({ type: 'listen', channels: idx });
}

function onFrame(buf: ArrayBuffer) {
  if (buf.byteLength < 4 + 320) return;
  const dv = new DataView(buf);
  const idx = dv.getUint16(0, true);
  const flags = dv.getUint16(2, true);
  if (flags & F_EMERGENCY) audio.emergencyFrames[idx] = Date.now();
  if (!playable(flags)) return;
  if (!rxNode || !audio.running) {
    // Audio for this browser that cannot be played: say so loudly.
    if (Date.now() - audio.missedAt > 500) audio.missedAt = Date.now();
    return;
  }
  const n = (buf.byteLength - 4) >> 1;
  const pcm = new Float32Array(n);
  for (let i = 0; i < n; i++) pcm[i] = dv.getInt16(4 + i * 2, true) / 32768;
  rxNode.port.postMessage({ t: 'pcm', idx, pcm }, [pcm.buffer]);
}

// ---- PTT state machine ----------------------------------------------------
//
//   IDLE --press--> REQUESTING --ptt_granted--> TX --release--> HANG --channel idle/timer--> IDLE
//                     |  release / denied / timeout -> IDLE     ^ press in HANG re-requests
//   WS loss, blur, tab hidden: release immediately.

let pressed = false;
let pingTimer: ReturnType<typeof setInterval> | null = null;
let requestTimer: ReturnType<typeof setTimeout> | null = null;
let hangTimer: ReturnType<typeof setTimeout> | null = null;

function setPtt(state: PttState, reason = '') {
  if (audio.ptt.state === 'tx' && state !== 'tx') audio.returnFrom = Date.now();
  audio.ptt.state = state;
  audio.ptt.since = Date.now();
  audio.ptt.reason = reason;
  txNode?.port.postMessage({ t: 'active', on: state === 'tx' });
  if (state !== 'tx' && pingTimer) {
    clearInterval(pingTimer);
    pingTimer = null;
  }
  if (state !== 'requesting' && requestTimer) {
    clearTimeout(requestTimer);
    requestTimer = null;
  }
  if (state !== 'hang' && hangTimer) {
    clearTimeout(hangTimer);
    hangTimer = null;
  }
}

async function ensureMic(): Promise<boolean> {
  if (audio.mic === 'ready' && txNode) return true;
  if (!audio.secure) {
    toast('Microphone needs a secure (HTTPS) connection.', 'error');
    return false;
  }
  if (!(await startAudio())) return false;
  audio.mic = 'pending';
  try {
    micStream = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
    });
    const c = getContext()!;
    micSource = c.createMediaStreamSource(micStream);
    txNode = new AudioWorkletNode(c, 'dmr-tx', { numberOfInputs: 1, numberOfOutputs: 0 });
    txNode.port.onmessage = (e) => {
      const m = e.data;
      if (m.t === 'frame') {
        if (audio.ptt.state === 'tx' && sock?.readyState === WebSocket.OPEN) {
          sock.send(m.pcm);
          audio.framesTx++;
        }
      } else if (m.t === 'level') audio.micLevel = m.peak;
    };
    micSource.connect(txNode);
    audio.mic = 'ready';
    return true;
  } catch (e) {
    audio.mic = 'denied';
    toast(`Microphone unavailable: ${(e as Error).message}`, 'error');
    return false;
  }
}

export async function pttDown() {
  if (pressed) return;
  if (!can('dispatcher')) return;
  const st = audio.ptt.state;
  if (st === 'requesting' || st === 'tx') return;
  if (!audio.target.channel || !audio.target.dst) {
    toast('Choose a channel and a target first.', 'warn');
    return;
  }
  pressed = true;
  if (audio.link !== 'online') {
    pressed = false;
    toast('Audio link is down. Cannot transmit.', 'error');
    return;
  }
  setPtt('requesting');
  audio.ptt.channel = audio.target.channel;
  const ok = await ensureMic();
  if (!ok || !pressed) {
    pressed = false;
    setPtt('idle');
    return;
  }
  send({ type: 'ptt_request', channel: audio.target.channel, dst: audio.target.dst, group: audio.target.group });
  requestTimer = setTimeout(() => {
    if (audio.ptt.state === 'requesting') {
      send({ type: 'ptt_release' });
      pressed = false;
      setPtt('idle', 'No answer from server');
      toast('PTT request timed out.', 'warn');
    }
  }, 4000);
}

export function pttUp() {
  if (!pressed && audio.ptt.state !== 'tx' && audio.ptt.state !== 'requesting') return;
  pressed = false;
  const st = audio.ptt.state;
  if (st === 'requesting') {
    send({ type: 'ptt_release' });
    setPtt('idle');
  } else if (st === 'tx') {
    send({ type: 'ptt_release' });
    enterHang();
  }
}

function enterHang() {
  setPtt('hang');
  hangTimer = setTimeout(() => {
    if (audio.ptt.state === 'hang') setPtt('idle');
  }, audio.hangMs + 500);
}

function onControl(raw: string) {
  let m: { type: string; channel?: string; reason?: string };
  try {
    m = JSON.parse(raw);
  } catch {
    return;
  }
  switch (m.type) {
    case 'ptt_granted':
      if (!pressed) {
        // Released while the request was in flight.
        send({ type: 'ptt_release' });
        setPtt('idle');
        return;
      }
      if (m.channel) audio.ptt.channel = m.channel;
      setPtt('tx');
      audio.framesTx = 0;
      pingTimer = setInterval(() => send({ type: 'ping' }), 500);
      break;
    case 'ptt_denied':
      pressed = false;
      setPtt('idle', m.reason ?? 'denied');
      toast(`Transmit denied: ${m.reason ?? 'no reason given'}`, 'warn');
      break;
    case 'ptt_ended':
      pressed = false;
      if (m.reason === 'released') {
        if (audio.ptt.state === 'tx') enterHang();
      } else {
        setPtt('idle', m.reason ?? '');
        toast(m.reason === 'timeout' ? 'Transmission ended: time limit reached.' : `Transmission ended: ${m.reason}`, 'warn');
      }
      break;
  }
}

/** Called by the UI whenever a channel object changes, to leave HANG early. */
export function observeChannel(id: string, state: string) {
  if (audio.ptt.state === 'hang' && id === audio.ptt.channel && state === 'idle') setPtt('idle');
}

function linkLost() {
  const st = audio.ptt.state;
  pressed = false;
  if (st === 'tx' || st === 'requesting') {
    setPtt('idle', 'link lost');
    toast('Audio link lost. Transmission stopped.', 'error');
  } else if (st === 'hang') setPtt('idle');
}

// Safety releases: never leave a carrier up when focus or visibility is lost.
window.addEventListener('blur', () => pttUp());
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState !== 'visible') pttUp();
});
window.addEventListener('pagehide', () => pttUp());

// ---- emergency alarm ------------------------------------------------------

let alarmTimer: ReturnType<typeof setInterval> | null = null;
export const alarm = $state({ sounding: false, silenced: false, blocked: false });

function alarmBurst() {
  const c = getContext();
  if (!c) return;
  if (c.state !== 'running') {
    alarm.blocked = true;
    void c.resume().then(() => (alarm.blocked = c.state !== 'running'));
    return;
  }
  alarm.blocked = false;
  const t0 = c.currentTime + 0.02;
  const osc = c.createOscillator();
  const lp = c.createBiquadFilter();
  const g = c.createGain();
  osc.type = 'square';
  lp.type = 'lowpass';
  lp.frequency.value = 3000;
  // Two-tone warble, distinct from any voice or talk-permit tone.
  for (let i = 0; i < 10; i++) osc.frequency.setValueAtTime(i % 2 ? 1450 : 980, t0 + i * 0.12);
  g.gain.setValueAtTime(0, t0);
  g.gain.linearRampToValueAtTime(0.22, t0 + 0.02);
  g.gain.setValueAtTime(0.22, t0 + 1.18);
  g.gain.linearRampToValueAtTime(0, t0 + 1.2);
  osc.connect(lp).connect(g).connect(c.destination);
  osc.start(t0);
  osc.stop(t0 + 1.22);
}

export function setAlarm(on: boolean) {
  const should = on && !alarm.silenced;
  if (should && !alarmTimer) {
    alarmBurst();
    alarmTimer = setInterval(alarmBurst, 2200);
  } else if (!should && alarmTimer) {
    clearInterval(alarmTimer);
    alarmTimer = null;
  }
  alarm.sounding = should;
}

export function silenceAlarm(v: boolean) {
  alarm.silenced = v;
}

// ---- lost audio -------------------------------------------------------------
//
// Browsers can stop audio at any time: a suspended or "interrupted" context
// (background tab, output device change, Safari interruptions) or a failed
// playback processor. Then: try to resume at once, resume on the next click
// or key press, and show it (audio.stopped) until playback runs again.

let lastLevels = 0;

function dropRx() {
  try {
    rxNode?.disconnect();
    master?.disconnect();
  } catch {
    /* already gone */
  }
  rxNode = null;
  master = null;
}

function lostAudio(why: string) {
  if (!audio.stopped) console.warn('audio stopped:', why);
  audio.running = false;
  audio.stopped = true;
  armUnlock();
  void ctx?.resume().catch(() => undefined);
}

// The playback processor reports levels about every 20 ms; silence from it
// while the context runs means output is stalled: rebuild it.
setInterval(() => {
  if (audio.running && rxNode && performance.now() - lastLevels > 3000) {
    dropRx();
    lostAudio('playback processor stalled');
    void startAudio();
  }
}, 1000);

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible' && audio.stopped) void startAudio();
});

let armed = false;
function armUnlock() {
  if (armed) return;
  armed = true;
  window.addEventListener('pointerdown', unlockOnce, true);
  window.addEventListener('keydown', unlockOnce, true);
}

/**
 * Browsers allow sound only after a user gesture. The first click, tap or
 * key press anywhere starts live audio (and unlocks alarm tones), so a radio
 * that calls before anybody pressed Start audio or PTT is still heard.
 */
function unlockOnce() {
  armed = false;
  window.removeEventListener('pointerdown', unlockOnce, true);
  window.removeEventListener('keydown', unlockOnce, true);
  const c = getContext();
  if (!c) return;
  const done = () => (alarm.blocked = c.state !== 'running');
  if (audio.supported) void startAudio().then(done);
  else void c.resume().then(done);
}
armUnlock();
