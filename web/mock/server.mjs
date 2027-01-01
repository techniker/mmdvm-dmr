// Development backend for the web console. Implements docs/api.md with simulated traffic:
// calls on several channels, synthetic voice audio, moving radios, message delivery,
// commands, occasional emergencies and PTT grant/lease logic.
//
//   node mock/server.mjs                 edge mode on :8787
//   MOCK_MODE=hub node mock/server.mjs   hub mode
//   MOCK_SETUP=1                         start without users (first-run setup; code MOCK-CODE on the hub)
//   MOCK_PUBLIC=0                        public dashboard off
//   MOCK_EMERGENCY_SEC=90                seconds between simulated emergencies (0 = off)
//
// Accounts: admin/admin, disp/disp, view/view.

import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { WebSocketServer } from 'ws';

const PORT = Number(process.env.PORT ?? 8787);
const MODE = process.env.MOCK_MODE === 'hub' ? 'hub' : 'edge';
const EMERGENCY_SEC = Number(process.env.MOCK_EMERGENCY_SEC ?? 90);
const VERSION = '0.1.47';
const DIST = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../dist');

const now = () => Date.now();
const iso = (t = now()) => new Date(t).toISOString();
const rnd = (a, b) => a + Math.random() * (b - a);
const rint = (a, b) => Math.floor(rnd(a, b + 1));
const pick = (arr) => arr[Math.floor(Math.random() * arr.length)];
const uid = (p) => `${p}${Date.now().toString(36)}${crypto.randomBytes(3).toString('hex')}`;
const bootTime = now();

// ---------------------------------------------------------------------------
// Static data. Names, unit labels and IDs are fictional; no real callsigns here,
// because the README screenshots are taken from this server.

const users = new Map(
  process.env.MOCK_SETUP === '1'
    ? []
    : [
        ['admin', { username: 'admin', role: 'admin', password: 'admin' }],
        ['disp', { username: 'disp', role: 'dispatcher', password: 'disp' }],
        ['view', { username: 'view', role: 'viewer', password: 'view' }],
      ],
);
const sessions = new Map(); // sid -> username

const DISPATCHER_ID = 1000;
let talkgroups = [
  { id: 9, name: 'Local', slot: 2, monitored: true },
  { id: 100, name: 'Operations', monitored: true },
  { id: 110, name: 'Logistics', monitored: true },
  { id: 200, name: 'Medical', monitored: true },
  { id: 9999, name: 'All call', monitored: false },
];
const tgName = (id) => talkgroups.find((t) => t.id === id)?.name ?? `TG ${id}`;

const CENTER = { lat: 50.1109, lon: 8.6821 };
const RADIO_SEED = [
  [1001, 'NORTH 1', 'Rike Sommer', 'Team North', 'motorola'],
  [1002, 'NORTH 2', 'Max Fiedler', 'Team North', 'motorola'],
  [1003, 'SOUTH 1', 'Paula Lang', 'Team South', 'hytera'],
  [1004, 'SOUTH 2', 'Tom Becker', 'Team South', 'motorola'],
  [1005, 'MEDIC 1', 'Anna Weiss', 'Medical 1', 'motorola'],
  [1006, 'MEDIC 2', 'Jakob Krause', 'Medical 1', 'generic'],
  [1007, 'LOGI 1', 'Eva Hartmann', 'Logistics', 'hytera'],
  [1008, 'LOGI 2', 'Ben Schulz', 'Logistics', 'motorola'],
  [1009, 'COMMAND', 'Lisa Vogel', 'Command', 'motorola'],
  [1010, 'EAST 1', 'Oliver Roth', 'Team East', 'generic'],
  [1011, 'EAST 2', 'Mia Kraus', 'Team East', 'motorola'],
  [1012, 'WEST 1', 'Nora Busch', 'Team West', 'hytera'],
];

const subscribers = new Map();
const walkers = new Map(); // id -> {lat, lon, heading, speed}
const positions = new Map(); // id -> Position[]

for (const [id, callsign, name, unit, vendor] of RADIO_SEED) {
  const w = {
    lat: CENTER.lat + rnd(-0.04, 0.04),
    lon: CENTER.lon + rnd(-0.06, 0.06),
    heading: rnd(0, 360),
    speed: rnd(2, 30),
  };
  walkers.set(id, w);
  // Six hours of history, one fix every 5 minutes walking backwards.
  const hist = [];
  let { lat, lon, heading } = w;
  for (let i = 1; i <= 72; i++) {
    heading += rnd(-40, 40);
    const d = (w.speed / 3600) * 300 * 0.3;
    lat -= (Math.cos((heading * Math.PI) / 180) * d) / 111.32;
    lon -= (Math.sin((heading * Math.PI) / 180) * d) / (111.32 * Math.cos((lat * Math.PI) / 180));
    hist.unshift({ id, ts: iso(now() - i * 300_000), lat: +lat.toFixed(6), lon: +lon.toFixed(6), source: 'lrrp' });
  }
  const ageMin = id === 1010 ? 95 : id === 1012 ? 30 : rint(0, 8);
  const last = { id, ts: iso(now() - ageMin * 60_000), lat: w.lat, lon: w.lon, speedKmh: +w.speed.toFixed(1), heading: Math.round(w.heading), accuracyM: rint(3, 15), source: vendor === 'hytera' ? 'hytera' : 'lrrp' };
  hist.push(last);
  positions.set(id, hist);
  subscribers.set(id, {
    id,
    callsign,
    name,
    unit,
    vendor,
    notes: id === 1005 ? 'Carries AED kit' : undefined,
    online: ageMin < 60,
    lastSeen: last.ts,
    lastChannel: undefined,
    position: last,
    battery: vendor === 'generic' ? undefined : { percent: rint(12, 100), voltage: +rnd(7.1, 8.3).toFixed(2), ts: iso(now() - rint(1, 20) * 60_000) },
  });
}
// One radio with no position at all.
subscribers.set(1013, { id: 1013, callsign: 'SPARE', name: 'Spare radio', unit: 'Pool', vendor: 'motorola', online: false });

// ---------------------------------------------------------------------------
// Channels / peers

const peers = new Map();
const channels = new Map();
let idx = 0;
function addChannel(id, name, node, slot, online = true) {
  channels.set(id, { id, idx: idx++, name, node, slot, state: 'idle', online, rssi: undefined, ber: undefined });
}
if (MODE === 'edge') {
  addChannel('edge:1', 'TS1 Local', 'DEMO', 1);
  addChannel('edge:2', 'TS2 Ops', 'DEMO', 2);
} else {
  const P = [
    [3101, 'NORTH', '10.66.0.11:62031', true, [1, 2], 438.8],
    [3102, 'SOUTH', '10.66.0.12:62031', true, [2], 439.1],
    [3103, 'WEST', '10.66.0.13:62031', false, [2], 438.6],
    [3104, 'EAST', '10.66.0.14:62031', true, [1, 2], 439.4],
  ];
  for (const [id, cs, addr, online, slots, mhz] of P) {
    peers.set(id, {
      id,
      callsign: cs,
      address: addr,
      online,
      connectedSince: online ? iso(now() - rint(1, 72) * 3600_000) : undefined,
      rxFreq: Math.round(mhz * 1e6),
      txFreq: Math.round(mhz * 1e6),
      slots: slots.length,
      software: 'MMDVM_HS_Hat 1.6.1 / dmr-edge 0.1.43',
      lastPing: iso(now() - (online ? 2000 : 3 * 3600_000)),
    });
    for (const s of slots) addChannel(`${id}:${s}`, `${cs} TS${s}`, cs, s, online);
  }
}

// ---------------------------------------------------------------------------
// Calls, messages, emergencies, commands

const calls = []; // newest first
const callAudio = new Map(); // call id -> Int16Array (dispatcher recordings)
function seedCalls() {
  const chs = [...channels.values()].filter((c) => c.online);
  let t = now() - 20 * 3600_000;
  for (let i = 0; i < 60; i++) {
    t += rint(5, 40) * 60_000;
    if (t > now() - 60_000) break;
    const s = pick(RADIO_SEED);
    const ch = pick(chs);
    const tg = pick(talkgroups.slice(0, 4));
    const durationMs = rint(1500, 15000);
    const priv = Math.random() < 0.12;
    calls.unshift({
      id: uid('c'),
      channel: ch.id,
      slot: ch.slot,
      src: s[0],
      srcCallsign: s[1],
      srcName: s[2],
      dst: priv ? DISPATCHER_ID : tg.id,
      dstName: priv ? 'Dispatcher' : tg.name,
      type: priv ? 'private' : 'group',
      emergency: i === 41,
      start: iso(t),
      end: iso(t + durationMs),
      durationMs,
      ber: +rnd(0, 3.5).toFixed(1),
      rssi: rint(-118, -62),
      talkerAlias: Math.random() < 0.4 ? `${s[1]} ${s[2].split(' ')[0]}` : undefined,
      position: Math.random() < 0.3 ? { lat: CENTER.lat + rnd(-0.03, 0.03), lon: CENTER.lon + rnd(-0.05, 0.05), ts: iso(t) } : undefined,
      origin: 'rf',
      tags: i === 41 ? ['incident', 'reviewed'] : Math.random() < 0.1 ? [pick(['training', 'incident', 'logistics'])] : [],
      notes: i === 41 ? 'Fall on stairs, ambulance requested via TG 200.' : undefined,
      hasAudio: true,
    });
  }
}
seedCalls();

const messages = new Map();
function seedMessages() {
  const texts = [
    [1001, 'in', 'Arrived at checkpoint 3'],
    [1001, 'out', 'Copy. Hold position until 14:30'],
    [1001, 'in', 'Holding'],
    [1005, 'in', 'Need 2 more stretchers at gate B'],
    [1005, 'out', 'Logistics is on the way, ETA 5 min'],
    [1007, 'out', 'Please confirm water delivery count'],
    [1007, 'in', '48 crates delivered'],
    [1003, 'out', 'Radio check, reply OK'],
  ];
  let t = now() - 3 * 3600_000;
  for (const [radio, dir, text] of texts) {
    t += rint(4, 20) * 60_000;
    const id = uid('m');
    messages.set(id, {
      id,
      direction: dir,
      src: dir === 'in' ? radio : DISPATCHER_ID,
      dst: dir === 'in' ? DISPATCHER_ID : radio,
      group: false,
      text,
      state: dir === 'in' ? 'received' : radio === 1003 ? 'failed' : 'delivered',
      attempts: radio === 1003 ? 3 : 1,
      ts: iso(t),
      updated: iso(t + 4000),
      dispatcher: dir === 'out' ? 'disp' : undefined,
    });
  }
  const gid = uid('m');
  messages.set(gid, { id: gid, direction: 'out', src: DISPATCHER_ID, dst: 100, group: true, text: 'All teams: briefing at 16:00 at the command post', state: 'sent', attempts: 1, ts: iso(now() - 40 * 60_000), updated: iso(now() - 40 * 60_000), dispatcher: 'admin' });
}
seedMessages();

const emergencies = new Map();
const commands = new Map();
const tracking = new Map(); // radio -> interval handle
const logLines = [];
function log(level, msg) {
  const line = `${iso()} ${level.padEnd(5)} ${msg}`;
  logLines.push(line);
  if (logLines.length > 3000) logLines.shift();
}
log('INFO', `dmr-${MODE} ${VERSION} starting (mock)`);
log('INFO', MODE === 'edge' ? 'modem: MMDVM_HS_Hat v1.6.1 on /dev/ttyAMA0, 433.625 MHz CC1' : 'homebrew: listening on :62031');
log('WARN', 'ntp: clock not yet synchronised, using RTC');

// ---------------------------------------------------------------------------
// Config

const PAGING_FREQS = [
  { name: 'Site paging', frequency: 433_650_000 },
  { name: 'Backup', frequency: 433_675_000 },
];
const PAGERS = [
  { name: 'Medical on call', ric: 120001, kind: 'alpha', function: 3, frequency: 0 },
  { name: 'Technical on call', ric: 120002, kind: 'alpha', function: 3, frequency: 0 },
  { name: 'Gate B', ric: 120010, kind: 'numeric', function: 0, frequency: 433_675_000 },
];
const ANNOUNCE = {
  voice: 'demo-en',
  channel: '',
  id: { enabled: true, intervalMin: 15, text: 'Demo dispatch', dst: 9, group: true, onlyAfterActivity: true },
  clock: { enabled: false, intervalMin: 60, text: 'The time is {time}', dst: 9, group: true },
  events: [
    { id: 'ev1', name: 'Shift change', enabled: true, text: 'Shift change in ten minutes.', voice: '', dst: 100, group: true, repeat: 'daily', time: '13:50', days: [1, 2, 3, 4, 5] },
  ],
};

let config =
  MODE === 'edge'
    ? {
        node: { name: 'DEMO hotspot', callsign: 'DEMO', dmrId: 1900, latitude: CENTER.lat, longitude: CENTER.lon, location: 'Frankfurt am Main', description: 'Event dispatch hotspot' },
        modem: { port: '/dev/ttyAMA0', speed: 115200, rxFrequency: 433625000, txFrequency: 433625000, rxOffset: 0, txOffset: 0, rfLevel: 100, rxLevel: 50, txLevel: 50, colorCode: 1, duplex: true, pocsag: true, rxInvert: false, txInvert: true, pttInvert: false, txDelay: 100 },
        dispatch: { dispatcherId: DISPATCHER_ID, hangTimeMs: 3000, pttTimeoutSec: 120, homeTalkgroup: 0, homeReturnSec: 15, arsEnabled: true, locatePeriodSec: 0, talkgroups: [9, 100, 110, 200], privacyKeys: [] },
        paging: { frequencies: PAGING_FREQS, pagers: PAGERS },
        announce: ANNOUNCE,
        uplink: { enabled: false, address: '10.66.0.1', port: 62031, password: '', options: '' },
        wifi: { networks: [{ ssid: 'EventNet', psk: 'secret123', priority: 10 }], apSsid: 'DMR-Setup', apPsk: 'dmrsetup1', fallbackSec: 30 },
        display: { enabled: true, driver: 'ssd1306', i2cBus: 1, address: 60, rotate: false, dimAfterSec: 60 },
        leds: { enabled: true, hub: 5, rx: 6, tx: 13, alarm: 19 },
        web: { publicDashboard: process.env.MOCK_PUBLIC !== '0' },
        mqtt: { enabled: false, broker: '', username: '', password: '', topic: 'dmr', tlsInsecure: false },
      }
    : {
        node: { name: 'Demo dispatch hub', dispatcherId: DISPATCHER_ID },
        homebrew: { listen: ':62031', password: 'passw0rd', publicAddress: '', peers: [...peers.values()].map((p) => ({ id: p.id, password: '', name: p.callsign })) },
        dispatch: { hangTimeMs: 3000, pttTimeoutSec: 120, homeTalkgroup: 0, homeReturnSec: 15, talkgroups: [9, 100, 110, 200], privacyKeys: [] },
        web: { publicDashboard: process.env.MOCK_PUBLIC !== '0' },
        mqtt: { enabled: false, broker: '', username: '', password: '', topic: 'dmr', tlsInsecure: false },
      };
const hangMs = () => config.dispatch.hangTimeMs ?? 3000;

// ---------------------------------------------------------------------------
// Event fan-out

const eventClients = new Set(); // {ws, user}
const audioClients = new Set(); // {ws, user, listen:Set, ptt:{channel, lastPing, start}|null}

const PUBLIC_EVENTS = new Set(['channel', 'call_start', 'call_end']);
function emit(type, data) {
  const msg = JSON.stringify({ type, data });
  for (const c of eventClients) {
    if (c.ws.readyState !== 1) continue;
    if (!c.user && !PUBLIC_EVENTS.has(type)) continue;
    if (type === 'system' && c.user?.role !== 'admin') continue;
    c.ws.send(msg);
  }
}

// Public Channel shape only; internal simulation fields stay on the server.
function chanSnapshot(c) {
  const { id, idx, name, node, slot, state, owner, call, rssi, ber, online } = c;
  return { id, idx, name, node, slot, state, owner, call, rssi, ber, online };
}
const emitChannel = (c) => emit('channel', chanSnapshot(c));

// ---------------------------------------------------------------------------
// Synthetic voice

function makeVoice() {
  return {
    f0: rnd(95, 210),
    phase: 0,
    t: 0,
    sylRate: rnd(3, 5),
    vowel: Math.random(),
    seed: Math.random() * 1000,
  };
}
const FORMANTS = [
  [730, 1090], [530, 1840], [270, 2290], [570, 840], [440, 1020], [660, 1720], [300, 870],
];
function synthFrame(v, n = 160, gain = 0.32) {
  const out = new Int16Array(n);
  for (let i = 0; i < n; i++) {
    v.t += 1 / 8000;
    const syl = (v.t * v.sylRate + v.seed) % 1;
    const sylIdx = Math.floor(v.t * v.sylRate + v.seed);
    if (sylIdx !== v.lastSyl) {
      v.lastSyl = sylIdx;
      v.formant = FORMANTS[(sylIdx * 7 + Math.floor(v.seed)) % FORMANTS.length];
      v.pause = Math.random() < 0.18;
      v.f0t = v.f0 * rnd(0.85, 1.2);
    }
    const env = v.pause ? 0 : Math.sin(Math.PI * syl) ** 1.5;
    const f0 = (v.f0cur = (v.f0cur ?? v.f0) + ((v.f0t ?? v.f0) - (v.f0cur ?? v.f0)) * 0.002);
    v.phase += f0 / 8000;
    if (v.phase > 1) v.phase -= 1;
    const [F1, F2] = v.formant ?? FORMANTS[0];
    let s = 0;
    const K = Math.min(28, Math.floor(3600 / f0));
    for (let k = 1; k <= K; k++) {
      const f = k * f0;
      const w = 1 / (1 + ((f - F1) / 120) ** 2) + 0.6 / (1 + ((f - F2) / 180) ** 2) + 0.04;
      s += (w * Math.sin(2 * Math.PI * k * v.phase)) / Math.sqrt(k);
    }
    const noise = (Math.random() * 2 - 1) * 0.01;
    out[i] = Math.max(-32768, Math.min(32767, Math.round((s * 0.22 * env * gain + noise) * 32767)));
  }
  return out;
}

function wav(pcm) {
  const buf = Buffer.alloc(44 + pcm.length * 2);
  buf.write('RIFF', 0);
  buf.writeUInt32LE(36 + pcm.length * 2, 4);
  buf.write('WAVE', 8);
  buf.write('fmt ', 12);
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20);
  buf.writeUInt16LE(1, 22);
  buf.writeUInt32LE(8000, 24);
  buf.writeUInt32LE(16000, 28);
  buf.writeUInt16LE(2, 32);
  buf.writeUInt16LE(16, 34);
  buf.write('data', 36);
  buf.writeUInt32LE(pcm.length * 2, 40);
  for (let i = 0; i < pcm.length; i++) buf.writeInt16LE(pcm[i], 44 + i * 2);
  return buf;
}

// ---------------------------------------------------------------------------
// Call lifecycle

function startCall(ch, { src, dst, type, emergency = false, origin = 'rf', dispatcher } = {}) {
  const sub = subscribers.get(src);
  const call = {
    id: uid('c'),
    channel: ch.id,
    slot: ch.slot,
    src,
    srcCallsign: origin === 'dispatcher' ? 'DISPATCH' : sub?.callsign,
    srcName: origin === 'dispatcher' ? dispatcher : sub?.name,
    dst,
    dstName: type === 'group' ? tgName(dst) : subscribers.get(dst)?.callsign ?? (dst === DISPATCHER_ID ? 'Dispatcher' : undefined),
    type,
    emergency,
    start: iso(),
    durationMs: 0,
    origin,
    dispatcher,
    tags: emergency ? ['emergency'] : [],
    hasAudio: true,
    talkerAlias: origin === 'rf' && sub && Math.random() < 0.6 ? `${sub.callsign} ${sub.name?.split(' ')[0] ?? ''}`.trim() : undefined,
  };
  ch.currentCall = call;
  ch.state = origin === 'dispatcher' ? 'tx' : 'rx';
  ch.call = { callId: call.id, src, srcCallsign: call.srcCallsign, dst, type, emergency, start: call.start, talkerAlias: call.talkerAlias };
  if (origin === 'rf') {
    ch.synth = makeVoice();
    ch.rssi = rint(-115, -60);
    ch.ber = +rnd(0, 2.5).toFixed(1);
    call.rssi = ch.rssi;
    call.ber = ch.ber;
  } else {
    ch.rssi = undefined;
    ch.ber = undefined;
  }
  clearTimeout(ch.hangTimer);
  emitChannel(ch);
  emit('call_start', call);
  log('INFO', `call start ${ch.id} ${src} -> ${type === 'group' ? 'TG' : ''}${dst}${emergency ? ' EMERGENCY' : ''}`);
  if (sub) {
    sub.lastSeen = call.start;
    sub.lastChannel = ch.id;
    if (!sub.online) sub.online = true;
    emit('subscriber', sub);
  }
  return call;
}

function endCall(ch) {
  const call = ch.currentCall;
  if (!call) return;
  call.end = iso();
  call.durationMs = Date.parse(call.end) - Date.parse(call.start);
  if (call.origin === 'rf') {
    call.ber = ch.ber;
    call.rssi = ch.rssi;
    const p = subscribers.get(call.src)?.position;
    if (p && Math.random() < 0.5) call.position = { lat: p.lat, lon: p.lon, ts: p.ts };
  }
  if (call.origin === 'dispatcher' && ch.txPcm) {
    callAudio.set(call.id, Int16Array.from(ch.txPcm.flatMap((f) => Array.from(f))));
    ch.txPcm = null;
  }
  calls.unshift(call);
  if (calls.length > 2000) calls.pop();
  ch.currentCall = null;
  ch.synth = null;
  ch.state = 'hang';
  emitChannel(ch);
  emit('call_end', call);
  log('INFO', `call end ${ch.id} ${call.src} ${(call.durationMs / 1000).toFixed(1)}s`);
  ch.hangTimer = setTimeout(() => {
    if (ch.state !== 'hang') return;
    ch.state = 'idle';
    ch.owner = undefined;
    ch.call = undefined;
    emitChannel(ch);
  }, call.origin === 'dispatcher' ? hangMs() : 1500);
}

// Random traffic.
setInterval(() => {
  for (const ch of channels.values()) {
    if (!ch.online || ch.state !== 'idle') continue;
    if (Math.random() > 0.05) continue;
    const [src] = pick(RADIO_SEED);
    const priv = Math.random() < 0.1;
    const dst = priv ? DISPATCHER_ID : pick(talkgroups.slice(0, 4)).id;
    startCall(ch, { src, dst, type: priv ? 'private' : 'group' });
    ch.endAt = now() + rint(2500, 14000);
  }
  for (const ch of channels.values()) {
    if (ch.state === 'rx' && ch.currentCall?.origin === 'rf') {
      if (now() >= ch.endAt) endCall(ch);
      else if (Math.random() < 0.5) {
        ch.ber = Math.max(0, +(ch.ber + rnd(-0.4, 0.5)).toFixed(1));
        ch.rssi = Math.round(ch.rssi + rnd(-3, 3));
        ch.currentCall.ber = ch.ber;
        ch.currentCall.rssi = ch.rssi;
        emitChannel(ch);
        emit('call_update', ch.currentCall);
      }
    }
  }
}, 1000);

// 20 ms audio clock, catch-up based so frames are evenly paced.
let audioNext = now();
setInterval(() => {
  const t = now();
  let n = 0;
  while (audioNext <= t && n < 5) {
    audioNext += 20;
    n++;
    for (const ch of channels.values()) {
      if (ch.state !== 'rx' || !ch.synth) continue;
      const pcm = synthFrame(ch.synth);
      const frame = Buffer.alloc(4 + 320);
      frame.writeUInt16LE(ch.idx, 0);
      frame.writeUInt16LE(ch.call?.emergency ? 1 : 0, 2);
      Buffer.from(pcm.buffer).copy(frame, 4);
      for (const c of audioClients) if (c.listen.has(ch.idx) && c.ws.readyState === 1) c.ws.send(frame);
    }
  }
  if (t - audioNext > 200) audioNext = t;
}, 10);

// ---------------------------------------------------------------------------
// Positions

function pushPosition(id, p) {
  const list = positions.get(id) ?? [];
  list.push(p);
  if (list.length > 3000) list.shift();
  positions.set(id, list);
  const s = subscribers.get(id);
  if (s) {
    s.position = p;
    s.lastSeen = p.ts;
    emit('subscriber', s);
  }
  emit('position', p);
}
function stepRadio(id, seconds = 4) {
  const w = walkers.get(id);
  if (!w) return;
  w.heading += rnd(-25, 25);
  const d = (w.speed / 3600) * seconds;
  w.lat += (Math.cos((w.heading * Math.PI) / 180) * d) / 111.32;
  w.lon += (Math.sin((w.heading * Math.PI) / 180) * d) / (111.32 * Math.cos((w.lat * Math.PI) / 180));
  if (Math.abs(w.lat - CENTER.lat) > 0.06 || Math.abs(w.lon - CENTER.lon) > 0.09) w.heading += 180;
  const s = subscribers.get(id);
  pushPosition(id, {
    id,
    ts: iso(),
    lat: +w.lat.toFixed(6),
    lon: +w.lon.toFixed(6),
    speedKmh: +w.speed.toFixed(1),
    heading: Math.round(((w.heading % 360) + 360) % 360),
    accuracyM: rint(3, 12),
    source: s?.vendor === 'hytera' ? 'hytera' : 'lrrp',
  });
}
setInterval(() => {
  const movers = RADIO_SEED.filter(([id]) => id !== 1010 && id !== 1012);
  for (let i = 0; i < 2; i++) stepRadio(pick(movers)[0], 20);
  // Battery drain now and then.
  if (Math.random() < 0.2) {
    const s = subscribers.get(pick(RADIO_SEED)[0]);
    if (s?.battery?.percent !== undefined) {
      s.battery = { ...s.battery, percent: Math.max(3, s.battery.percent - 1), ts: iso() };
      emit('subscriber', s);
    }
  }
}, 3000);

// ---------------------------------------------------------------------------
// Messages

function setMsg(m, patch) {
  Object.assign(m, patch, { updated: iso() });
  emit('message', m);
}
function deliver(m) {
  setTimeout(() => {
    setMsg(m, { state: 'sent' });
    const tryDeliver = () => {
      setTimeout(() => {
        if (m.group) return; // group messages are unconfirmed
        if (subscribers.get(m.dst)?.online === false || Math.random() < 0.15) {
          if (m.attempts >= 3) return setMsg(m, { state: 'failed' });
          setMsg(m, { attempts: m.attempts + 1, state: 'queued' });
          setTimeout(() => {
            setMsg(m, { state: 'sent' });
            tryDeliver();
          }, 1200);
        } else setMsg(m, { state: 'delivered' });
      }, rint(1500, 3500));
    };
    tryDeliver();
  }, 800);
}
const INBOUND = ['On scene', 'Requesting callback', 'All clear at sector 2', 'Battery low, swapping', 'Need water at gate A', 'Patient handed over', 'En route to command post'];
setInterval(() => {
  if (Math.random() > 0.5) return;
  const [src] = pick(RADIO_SEED);
  const group = Math.random() < 0.15;
  const id = uid('m');
  const m = { id, direction: 'in', src, dst: group ? 100 : DISPATCHER_ID, group, text: pick(INBOUND), state: 'received', attempts: 1, ts: iso(), updated: iso() };
  messages.set(id, m);
  emit('message', m);
  log('INFO', `tms: message from ${src}`);
}, 30000);

// ---------------------------------------------------------------------------
// Emergencies

function raiseEmergency() {
  const [radio, callsign] = pick(RADIO_SEED.filter(([id]) => ![...emergencies.values()].some((e) => e.radio === id && e.state !== 'cleared')));
  const kind = Math.random() < 0.5 ? 'call' : 'alarm';
  const free = [...channels.values()].filter((c) => c.online && c.state === 'idle');
  const ch = free.length ? pick(free) : [...channels.values()][0];
  const e = {
    id: uid('e'),
    radio,
    callsign,
    channel: ch.id,
    state: 'active',
    kind,
    started: iso(),
    position: subscribers.get(radio)?.position,
  };
  emergencies.set(e.id, e);
  emit('emergency', e);
  log('WARN', `EMERGENCY ${kind} from ${radio} (${callsign}) on ${ch.id}`);
  if (kind === 'call' && ch.state === 'idle') {
    startCall(ch, { src: radio, dst: 200, type: 'group', emergency: true });
    ch.endAt = now() + 9000;
  }
  stepRadio(radio, 2);
}
if (EMERGENCY_SEC > 0) {
  setTimeout(function loop() {
    if ([...emergencies.values()].filter((e) => e.state !== 'cleared').length < 2) raiseEmergency();
    setTimeout(loop, EMERGENCY_SEC * 1000 * rnd(0.7, 1.3));
  }, 25_000);
}

// ---------------------------------------------------------------------------
// Commands

function setCmd(c, patch) {
  Object.assign(c, patch, { updated: iso() });
  emit('command', c);
}
const ADMIN_COMMANDS = ['inhibit', 'uninhibit', 'remote_monitor'];
const COMMAND_TYPES = ['radio_check', 'locate', 'locate_periodic', 'locate_stop', 'battery', 'call_alert', ...ADMIN_COMMANDS];
function runCommand(c, params) {
  setTimeout(() => setCmd(c, { state: 'sent' }), 400);
  const sub = subscribers.get(c.target);
  const fails = !sub?.online || Math.random() < 0.08;
  setTimeout(() => {
    if (fails) return setCmd(c, { state: 'timeout' });
    switch (c.type) {
      case 'radio_check':
        setCmd(c, { state: 'acked', result: { rssi: rint(-110, -70) } });
        break;
      case 'battery':
      case 'call_alert':
      case 'remote_monitor':
        setCmd(c, { state: 'acked' });
        break;
      case 'inhibit':
      case 'uninhibit':
        sub.inhibited = c.type === 'inhibit';
        emit('subscriber', sub);
        setCmd(c, { state: 'acked' });
        break;
      case 'locate':
        stepRadio(c.target, 5);
        setCmd(c, { state: 'acked', result: { position: subscribers.get(c.target)?.position } });
        break;
      case 'locate_periodic': {
        clearInterval(tracking.get(c.target));
        const sec = Math.max(5, Number(params?.intervalSec ?? 60) / 6);
        tracking.set(c.target, setInterval(() => stepRadio(c.target, sec), sec * 1000));
        setCmd(c, { state: 'acked' });
        break;
      }
      case 'locate_stop':
        clearInterval(tracking.get(c.target));
        tracking.delete(c.target);
        setCmd(c, { state: 'acked' });
        break;
    }
  }, rint(1200, 3500));
}

// ---------------------------------------------------------------------------
// System

function systemStatus() {
  const total = MODE === 'edge' ? 427 : 7953;
  return {
    cpuPct: +rnd(8, MODE === 'edge' ? 45 : 20).toFixed(1),
    memUsedMb: Math.round(total * rnd(0.35, 0.55)),
    memTotalMb: total,
    tempC: MODE === 'edge' ? +rnd(48, 63).toFixed(1) : undefined,
    uptimeSec: Math.round((now() - bootTime) / 1000) + 86400 * 3 + 7200,
    diskFreeMb: MODE === 'edge' ? 11234 : 182400,
    load: [rnd(0.1, 1.2), rnd(0.1, 1), rnd(0.1, 0.8)].map((x) => +x.toFixed(2)),
    version: VERSION,
  };
}
setInterval(() => emit('system', systemStatus()), 10_000);
setInterval(() => {
  for (const p of peers.values()) if (p.online) p.lastPing = iso();
}, 5000);

// ---------------------------------------------------------------------------
// PTT

function pttEnd(client, reason) {
  const p = client.ptt;
  if (!p) return;
  client.ptt = null;
  const ch = channels.get(p.channel);
  if (ch && ch.state === 'tx' && ch.owner === client.user.username) endCall(ch);
  if (client.ws.readyState === 1) client.ws.send(JSON.stringify({ type: 'ptt_ended', reason }));
  log('INFO', `ptt ${reason} by ${client.user.username} on ${p.channel}`);
}

function pttRequest(client, msg) {
  if (!['dispatcher', 'admin'].includes(client.user.role)) {
    return client.ws.send(JSON.stringify({ type: 'ptt_denied', reason: 'role too low' }));
  }
  const ch = channels.get(msg.channel);
  if (!ch || !ch.online) return client.ws.send(JSON.stringify({ type: 'ptt_denied', reason: 'channel offline' }));
  const mine = ch.owner === client.user.username;
  if (ch.state === 'rx' || (ch.state === 'tx' && !mine) || (ch.state === 'hang' && ch.owner && !mine) || (ch.state === 'hang' && !ch.owner)) {
    return client.ws.send(JSON.stringify({ type: 'ptt_denied', reason: 'channel busy' }));
  }
  if (client.ptt) pttEnd(client, 'released');
  const dst = Number(msg.dst);
  ch.owner = client.user.username;
  startCall(ch, { src: config.node.dispatcherId ?? config.dispatch.dispatcherId ?? DISPATCHER_ID, dst, type: msg.group ? 'group' : 'private', origin: 'dispatcher', dispatcher: client.user.username });
  ch.owner = client.user.username;
  ch.txPcm = [];
  emitChannel(ch);
  client.ptt = { channel: ch.id, lastPing: now(), start: now() };
  client.ws.send(JSON.stringify({ type: 'ptt_granted', channel: ch.id }));
  log('INFO', `ptt granted to ${client.user.username} on ${ch.id} -> ${dst}`);
}

setInterval(() => {
  for (const c of audioClients) {
    if (!c.ptt) continue;
    if (now() - c.ptt.lastPing > 1500) pttEnd(c, 'timeout');
    else if (now() - c.ptt.start > (config.dispatch.pttTimeoutSec ?? 120) * 1000) pttEnd(c, 'timeout');
  }
}, 250);

// ---------------------------------------------------------------------------
// HTTP

function parseCookies(req) {
  const out = {};
  for (const part of (req.headers.cookie ?? '').split(';')) {
    const [k, ...v] = part.trim().split('=');
    if (k) out[k] = decodeURIComponent(v.join('='));
  }
  return out;
}
function sessionUser(req) {
  const sid = parseCookies(req).sid;
  const name = sid && sessions.get(sid);
  const u = name && users.get(name);
  return u ? { username: u.username, role: u.role } : null;
}
const RANK = { viewer: 1, dispatcher: 2, admin: 3 };

function send(res, status, body, headers = {}) {
  const data = body === undefined ? '' : JSON.stringify(body);
  res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', ...headers });
  res.end(data);
}
const err = (res, status, msg) => send(res, status, { error: msg });

async function readBody(req) {
  const chunks = [];
  for await (const c of req) chunks.push(c);
  if (!chunks.length) return {};
  try {
    return JSON.parse(Buffer.concat(chunks).toString('utf8'));
  } catch {
    return null;
  }
}

function login(res, username) {
  const sid = crypto.randomBytes(18).toString('hex');
  sessions.set(sid, username);
  return { 'Set-Cookie': `sid=${sid}; HttpOnly; SameSite=Strict; Path=/` };
}

const routes = [];
const route = (method, pattern, role, fn) => routes.push({ method, re: new RegExp(`^${pattern}$`), role, fn });

route('GET', '/api/info', null, (req, res, { user }) =>
  send(res, 200, {
    mode: MODE,
    name: config.node.name,
    version: VERSION,
    setupRequired: users.size === 0,
    setupCode: MODE === 'hub' && users.size === 0,
    publicDashboard: !!config.web.publicDashboard,
    features: MODE === 'edge' ? { vocoder: true, wifi: true, rf: true, pocsag: true, peers: false, uplink: true } : { vocoder: true, wifi: false, rf: false, peers: true, uplink: false },
    user,
    home: { talkgroup: user ? config.dispatch.homeTalkgroup : 0, afterSec: config.dispatch.homeReturnSec },
  }),
);
route('GET', '/api/mqtt', 'admin', (req, res) => send(res, 200, { enabled: config.mqtt.enabled, connected: config.mqtt.enabled }));
route('POST', '/api/setup', null, async (req, res) => {
  if (users.size) return err(res, 409, 'setup already done');
  const b = await readBody(req);
  if (MODE === 'hub' && b?.code !== 'MOCK-CODE') return err(res, 403, 'wrong setup code; the current one is in the log of the hub');
  if (!b?.username || !b?.password) return err(res, 400, 'username and password required');
  users.set(b.username, { username: b.username, role: 'admin', password: b.password });
  log('INFO', `setup: created admin ${b.username}`);
  send(res, 200, { username: b.username, role: 'admin' }, login(res, b.username));
});
route('POST', '/api/login', null, async (req, res) => {
  const b = await readBody(req);
  const u = b && users.get(b.username);
  if (!u || u.password !== b.password) {
    log('WARN', `login failed for ${b?.username}`);
    return err(res, 401, 'Wrong username or password');
  }
  log('INFO', `login ${u.username}`);
  send(res, 200, { username: u.username, role: u.role }, login(res, u.username));
});
route('POST', '/api/logout', null, (req, res) => {
  const sid = parseCookies(req).sid;
  if (sid) sessions.delete(sid);
  send(res, 200, {}, { 'Set-Cookie': 'sid=; HttpOnly; SameSite=Strict; Path=/; Max-Age=0' });
});

route('GET', '/api/public/status', 'public', (req, res) => {
  const today = new Date();
  today.setHours(0, 0, 0, 0);
  const seen = new Set(calls.filter((c) => Date.parse(c.start) > now() - 3600_000).map((c) => c.src));
  send(res, 200, {
    name: config.node.name,
    mode: MODE,
    uptimeSec: systemStatus().uptimeSec,
    channels: [...channels.values()].map(chanSnapshot),
    lastHeard: calls.slice(0, 20).map((c) => ({ src: c.src, callsign: c.srcCallsign, dst: c.dst, dstName: c.dstName, type: c.type, channel: c.channel, start: c.start, durationMs: c.durationMs, ber: c.ber })),
    stats: {
      callsToday: calls.filter((c) => Date.parse(c.start) >= today.getTime()).length,
      activeRadios: Math.max(seen.size, [...subscribers.values()].filter((s) => s.online).length),
      peersOnline: MODE === 'hub' ? [...peers.values()].filter((p) => p.online).length : undefined,
    },
  });
});

route('GET', '/api/channels', 'viewer', (req, res) => send(res, 200, [...channels.values()].map(chanSnapshot)));

route('GET', '/api/calls', 'viewer', (req, res, { q }) => {
  let list = calls;
  const src = q.get('src'), dst = q.get('dst'), tag = q.get('tag'), text = (q.get('q') ?? '').toLowerCase();
  if (src) list = list.filter((c) => String(c.src).includes(src));
  if (dst) list = list.filter((c) => String(c.dst) === dst);
  if (tag) list = list.filter((c) => c.tags.includes(tag.toLowerCase()));
  if (text) list = list.filter((c) => [c.srcCallsign, c.srcName, c.dstName, c.notes, c.talkerAlias, ...c.tags].filter(Boolean).join(' ').toLowerCase().includes(text));
  const before = q.get('before');
  if (before) {
    const i = list.findIndex((c) => c.id === before);
    list = i >= 0 ? list.slice(i + 1) : list;
  }
  send(res, 200, list.slice(0, Math.min(500, Number(q.get('limit') ?? 50))));
});
route('GET', '/api/calls/([^/]+)/audio\\.wav', 'viewer', (req, res, { m }) => {
  const c = calls.find((x) => x.id === m[1]);
  if (!c) return err(res, 404, 'no such call');
  let pcm = callAudio.get(c.id);
  if (!pcm) {
    const v = makeVoice();
    const frames = Math.min(1500, Math.ceil(c.durationMs / 20));
    pcm = new Int16Array(frames * 160);
    for (let i = 0; i < frames; i++) pcm.set(synthFrame(v), i * 160);
  }
  const body = wav(pcm);
  res.writeHead(200, { 'Content-Type': 'audio/wav', 'Content-Length': body.length, 'Cache-Control': 'private, max-age=3600' });
  res.end(body);
});
route('GET', '/api/calls/count', 'admin', (req, res) => send(res, 200, { calls: calls.length, recordings: calls.filter((c) => c.hasAudio).length }));
route('POST', '/api/calls/delete-all', 'admin', async (req, res) => {
  const b = await readBody(req);
  if (b?.confirm !== 'DELETE' || typeof b.keepCalls !== 'boolean') return err(res, 400, 'confirm must be "DELETE" and keepCalls must be set');
  const gone = calls.filter((c) => c.end && (!b.keepCalls || c.hasAudio)).map((c) => c.id);
  if (b.keepCalls) calls.forEach((c) => { if (c.end) c.hasAudio = false; });
  else calls.splice(0, calls.length, ...calls.filter((c) => !c.end));
  emit(b.keepCalls ? 'recordings_deleted' : 'calls_deleted', gone);
  send(res, 200, { deleted: gone.length });
});
route('GET', '/api/calls/([^/]+)', 'viewer', (req, res, { m }) => {
  const c = calls.find((x) => x.id === m[1]);
  c ? send(res, 200, c) : err(res, 404, 'no such call');
});
route('PUT', '/api/calls/([^/]+)', 'dispatcher', async (req, res, { m }) => {
  const c = calls.find((x) => x.id === m[1]);
  if (!c) return err(res, 404, 'no such call');
  const b = await readBody(req);
  if (Array.isArray(b?.tags)) c.tags = b.tags.map(String);
  if (typeof b?.notes === 'string') c.notes = b.notes;
  send(res, 200, c);
});

route('GET', '/api/subscribers', 'viewer', (req, res) => send(res, 200, [...subscribers.values()]));
route('PUT', '/api/subscribers/(\\d+)', 'dispatcher', async (req, res, { m }) => {
  const id = Number(m[1]);
  const b = await readBody(req);
  const s = subscribers.get(id) ?? { id, online: false };
  for (const k of ['callsign', 'name', 'unit', 'notes']) if (typeof b?.[k] === 'string') s[k] = b[k] || undefined;
  subscribers.set(id, s);
  emit('subscriber', s);
  send(res, 200, s);
});

route('GET', '/api/positions', 'viewer', (req, res, { q }) => {
  const id = Number(q.get('id'));
  const since = q.get('since') ? Date.parse(q.get('since')) : 0;
  const all = id ? positions.get(id) ?? [] : [...positions.values()].flat();
  send(res, 200, all.filter((p) => Date.parse(p.ts) >= since));
});

route('GET', '/api/messages', 'viewer', (req, res, { q }) => {
  let list = [...messages.values()];
  const peer = q.get('peer');
  if (peer) {
    const pid = Number(peer);
    const group = q.get('group') === 'true';
    list = list.filter((m) => m.group === group && (group ? m.dst === pid : m.src === pid || m.dst === pid));
  }
  list.sort((a, b) => b.ts.localeCompare(a.ts));
  send(res, 200, list.slice(0, Number(q.get('limit') ?? 100)));
});
route('POST', '/api/messages', 'dispatcher', async (req, res, { user }) => {
  const b = await readBody(req);
  if (!b?.dst || !b?.text) return err(res, 400, 'dst and text required');
  const id = uid('m');
  const m = { id, direction: 'out', src: DISPATCHER_ID, dst: Number(b.dst), group: !!b.group, text: String(b.text).slice(0, 280), state: 'queued', attempts: 1, ts: iso(), updated: iso(), dispatcher: user.username };
  messages.set(id, m);
  emit('message', m);
  deliver(m);
  send(res, 200, m);
});

route('GET', '/api/emergencies', 'viewer', (req, res, { q }) => {
  let list = [...emergencies.values()];
  if (q.get('active') === '1') list = list.filter((e) => e.state !== 'cleared');
  send(res, 200, list);
});
route('POST', '/api/emergencies/([^/]+)/(ack|clear)', 'dispatcher', (req, res, { m, user }) => {
  const e = emergencies.get(m[1]);
  if (!e) return err(res, 404, 'no such emergency');
  if (m[2] === 'ack') Object.assign(e, { state: e.state === 'cleared' ? 'cleared' : 'acked', ackedAt: iso(), ackedBy: user.username });
  else Object.assign(e, { state: 'cleared', clearedAt: iso(), clearedBy: user.username });
  log('INFO', `emergency ${e.id} ${m[2]} by ${user.username}`);
  emit('emergency', e);
  send(res, 200, e);
});

route('GET', '/api/commands', 'viewer', (req, res, { q }) =>
  send(res, 200, [...commands.values()].sort((a, b) => b.ts.localeCompare(a.ts)).slice(0, Number(q.get('limit') ?? 50))),
);
route('POST', '/api/commands', 'dispatcher', async (req, res, { user }) => {
  const b = await readBody(req);
  if (!COMMAND_TYPES.includes(b?.type) || !b?.target) return err(res, 400, 'bad command');
  if (ADMIN_COMMANDS.includes(b.type) && user.role !== 'admin') return err(res, 403, 'insufficient role');
  if (b.type === 'remote_monitor' && !config.dispatch.remoteMonitorFrame) return err(res, 400, 'no remote monitor frame configured (Settings, Dispatch)');
  const c = { id: uid('k'), type: b.type, target: Number(b.target), state: 'pending', ts: iso(), updated: iso(), dispatcher: user.username };
  commands.set(c.id, c);
  emit('command', c);
  runCommand(c, b.params);
  send(res, 200, c);
});

route('GET', '/api/talkgroups', 'viewer', (req, res) => send(res, 200, talkgroups));
route('PUT', '/api/talkgroups', 'admin', async (req, res) => {
  const b = await readBody(req);
  if (!Array.isArray(b)) return err(res, 400, 'array expected');
  talkgroups = b.map((t) => ({ id: Number(t.id), name: String(t.name ?? ''), slot: t.slot ? Number(t.slot) : undefined, monitored: !!t.monitored }));
  emit('settings', null);
  send(res, 200, talkgroups);
});

route('GET', '/api/peers', 'viewer', (req, res) => (MODE === 'hub' ? send(res, 200, [...peers.values()]) : err(res, 404, 'not available on edge')));

// Pairing. On the hub a pretend hotspot uses the code after eight seconds; the
// hotspot accepts every code except ones that start with X.
let pairing = {};
route('GET', '/api/pairing', 'admin', (req, res) => send(res, 200, pairing));
route('DELETE', '/api/pairing', 'admin', (req, res) => { pairing = {}; send(res, 200, { ok: true }); });
route('POST', '/api/pairing', 'admin', (req, res) => {
  const offer = { code: 'K7QM-4XPD', expires: iso(now() + 600e3) };
  pairing = offer;
  setTimeout(() => {
    if (pairing !== offer) return;
    config.homebrew.peers = [...config.homebrew.peers.filter((p) => p.id !== 1099), { id: 1099, name: 'DEMO99', password: 'ABCDEFGHJKLMNPQRSTUVWXYZ' }];
    pairing = { paired: { id: 1099, name: 'DEMO99' } };
  }, 8000);
  send(res, 200, offer);
});
route('POST', '/api/uplink/pair', 'admin', async (req, res) => {
  const b = await readBody(req);
  if (MODE !== 'edge') return err(res, 404, 'not available on hub');
  if (!b?.code || /^x/i.test(b.code)) return err(res, 400, 'the hub refused: the code is wrong or has expired');
  config.uplink = { ...config.uplink, enabled: true, address: b.address, port: 62031, password: 'ABCDEFGHJKLMNPQRSTUVWXYZ' };
  send(res, 200, { hub: 'Demo dispatch hub', uplink: config.uplink });
});

route('GET', '/api/config', 'admin', (req, res) => send(res, 200, config));
route('PUT', '/api/config', 'admin', async (req, res) => {
  const b = await readBody(req);
  if (!b || typeof b !== 'object') return err(res, 400, 'object expected');
  const restartRequired = (b.modem && JSON.stringify(b.modem) !== JSON.stringify(config.modem)) || (b.node && b.node.dmrId !== config.node?.dmrId) || (b.homebrew && b.homebrew.listen !== config.homebrew?.listen);
  const merge = (o, p) => { for (const [k, v] of Object.entries(p)) o[k] = v && typeof v === 'object' && !Array.isArray(v) && o[k] && typeof o[k] === 'object' ? merge({ ...o[k] }, v) : v; return o; };
  config = merge({ ...config }, b);
  log('INFO', 'config saved');
  emit('settings', null);
  send(res, 200, restartRequired ? { ...config, restartRequired: true } : config);
});

route('GET', '/api/users', 'admin', (req, res) => send(res, 200, [...users.values()].map(({ username, role }) => ({ username, role }))));
route('POST', '/api/users', 'admin', async (req, res) => {
  const b = await readBody(req);
  if (!b?.username || !b?.password) return err(res, 400, 'username and password required');
  if (users.has(b.username)) return err(res, 409, 'user exists');
  users.set(b.username, { username: b.username, role: RANK[b.role] ? b.role : 'viewer', password: b.password });
  send(res, 200, { username: b.username, role: users.get(b.username).role });
});
route('PUT', '/api/users/([^/]+)', 'admin', async (req, res, { m }) => {
  const u = users.get(decodeURIComponent(m[1]));
  if (!u) return err(res, 404, 'no such user');
  const b = await readBody(req);
  if (b?.role && RANK[b.role]) u.role = b.role;
  if (b?.password) u.password = b.password;
  send(res, 200, { username: u.username, role: u.role });
});
route('DELETE', '/api/users/([^/]+)', 'admin', (req, res, { m, user }) => {
  const name = decodeURIComponent(m[1]);
  if (name === user.username) return err(res, 400, 'cannot delete yourself');
  users.delete(name) ? send(res, 200, {}) : err(res, 404, 'no such user');
});

route('GET', '/api/system', 'admin', (req, res) => send(res, 200, systemStatus()));
route('POST', '/api/system/(reboot|restart)', 'admin', (req, res, { m }) => {
  log('WARN', `system ${m[1]} requested (ignored by mock)`);
  send(res, 200, {});
});
route('GET', '/api/wifi/scan', 'admin', (req, res) => {
  if (MODE !== 'edge') return err(res, 404, 'not available on hub');
  setTimeout(
    () =>
      send(res, 200, [
        { ssid: 'EventNet', signal: 78, security: 'WPA2' },
        { ssid: 'FRITZ!Box 7590 XY', signal: 54, security: 'WPA2' },
        { ssid: 'Telekom_FON', signal: 41, security: '' },
        { ssid: 'Stage-Crew', signal: 33, security: 'WPA3' },
        { ssid: 'DIRECT-42-Printer', signal: 18, security: 'WPA2' },
      ]),
    900,
  );
});
route('GET', '/api/wifi/status', 'admin', (req, res) =>
  MODE === 'edge' ? send(res, 200, { mode: 'client', ssid: 'EventNet', ip: '192.168.178.47', signal: 78 }) : err(res, 404, 'not available on hub'),
);

// Modem tab: one sample per second and slot, with ten minutes of history.
const modemSamples = [];
const modemTotals = { 1: { voice: 0, data: 0, lost: 0 }, 2: { voice: 0, data: 0, lost: 0 } };
function modemSample(t, slot, rssi, ber) {
  const s = { t, slot, voice: rint(16, 17), data: 0, lost: 0, rssi, rssiMin: rssi - rint(1, 4), rssiMax: rssi + rint(1, 4), ber, direct: 0, ms: 17 };
  modemTotals[slot].voice += s.voice;
  modemSamples.push(s);
}
if (MODE === 'edge') {
  const t1 = Math.floor(now() / 1000);
  for (let t = t1 - 600; t < t1; ) {
    const slot = rint(1, 2);
    let rssi = rint(-105, -65);
    let ber = rnd(0.1, 2);
    for (const end = Math.min(t1, t + rint(4, 16)); t < end; t++) {
      rssi = Math.max(-118, Math.min(-55, rssi + rint(-3, 3)));
      ber = Math.max(0, ber + rnd(-0.3, 0.3));
      modemSample(t, slot, rssi, +ber.toFixed(2));
    }
    t += rint(3, 20);
  }
  setInterval(() => {
    const t = Math.floor(now() / 1000);
    for (const c of channels.values()) if (c.state === 'rx') modemSample(t, c.slot, c.rssi, c.ber);
    while (modemSamples.length && modemSamples[0].t < t - 600) modemSamples.shift();
  }, 1000);
}
route('GET', '/api/modem/live', 'admin', (req, res, { q }) => {
  if (MODE !== 'edge') return err(res, 404, 'not available on hub');
  const m = config.modem;
  const since = Number(q.get('since') ?? 0);
  const states = [...channels.values()].map((c) => c.state);
  send(res, 200, {
    now: Math.floor(now() / 1000), online: true, firmware: 'MMDVM_HS_Hat-v1.5.2 (demo)', protocol: 1, slot1Firmware: true,
    mode: 'DMR', tx: states.includes('tx'), carrier: states.includes('rx'), lockout: false, bufferSpace: [10, 10], queue: [0, 0], faults: [],
    lastStatus: iso(), rxFrequency: m.rxFrequency, txFrequency: m.txFrequency, rxOffset: m.rxOffset, txOffset: m.txOffset, colorCode: m.colorCode,
    duplex: m.duplex, slots: [1, 2], txSync: 'BS', radiosDirect: { 1: false, 2: false }, totals: modemTotals, countingSince: iso(bootTime - 600_000), noiseSyncs: 3,
    samples: modemSamples.filter((s) => s.t > since),
  });
});
route('GET', '/api/modem/autotune', 'admin', (req, res) =>
  MODE === 'edge' ? send(res, 200, { enabled: false, followTx: false, state: 'off', bestOffset: 0, liveOffset: 0, step: 0, offsets: [], history: [] }) : err(res, 404, 'not available on hub'),
);

// POCSAG paging
const pages = [
  { id: 'p3', at: iso(now() - 6 * 60_000), ric: 120001, kind: 'alpha', function: 3, text: 'Medical team to gate B', user: 'disp', status: 'sent', batches: 2, frequency: 433_650_000, freqName: 'Site paging', pager: 'Medical on call' },
  { id: 'p2', at: iso(now() - 48 * 60_000), ric: 120010, kind: 'numeric', function: 0, text: '112', user: 'disp', status: 'sent', batches: 1, frequency: 433_675_000, freqName: 'Backup', pager: 'Gate B' },
  { id: 'p1', at: iso(now() - 95 * 60_000), ric: 120002, kind: 'alpha', function: 3, text: 'Generator 2: low fuel', user: 'admin', status: 'sent', batches: 2, frequency: 433_650_000, freqName: 'Site paging', pager: 'Technical on call' },
];
route('GET', '/api/pocsag/setup', 'viewer', (req, res) => send(res, 200, { enabled: MODE === 'edge', frequencies: config.paging?.frequencies ?? [], pagers: config.paging?.pagers ?? [] }));
route('GET', '/api/pocsag/pages', 'viewer', (req, res) => send(res, 200, pages));
route('POST', '/api/pocsag/pages', 'dispatcher', async (req, res, { user }) => {
  const b = await readBody(req);
  if (MODE !== 'edge' || !Number.isInteger(b?.ric)) return err(res, 400, 'bad page');
  const f = config.paging.frequencies.find((x) => x.frequency === b.frequency) ?? config.paging.frequencies[0];
  const p = { id: uid('p'), at: iso(), ric: b.ric, kind: b.kind, function: b.function, text: b.text ?? '', user: user.username, status: 'sent', batches: 1, frequency: f?.frequency, freqName: f?.name, pager: config.paging.pagers.find((x) => x.ric === b.ric)?.name };
  pages.unshift(p);
  send(res, 200, p);
});

// Announcements (listing only; nothing is played)
route('GET', '/api/announce', 'viewer', (req, res) =>
  send(res, 200, {
    voices: [{ id: 'demo-en', name: 'Demo voice', engine: 'piper', lang: 'en' }],
    files: [
      { id: 'f1', name: 'Welcome', durationMs: 6200, created: iso(now() - 86400_000) },
      { id: 'f2', name: 'Evacuation drill', durationMs: 11800, created: iso(now() - 3 * 86400_000) },
    ],
    vocoder: true,
    active: [],
  }),
);
route('GET', '/api/log', 'admin', (req, res, { q }) => send(res, 200, logLines.slice(-Number(q.get('lines') ?? 200))));

const MIME = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2', '.json': 'application/json' };
function serveStatic(req, res, pathname) {
  let file = path.join(DIST, pathname === '/' ? 'index.html' : pathname);
  if (!file.startsWith(DIST) || !fs.existsSync(file) || fs.statSync(file).isDirectory()) file = path.join(DIST, 'index.html');
  if (!fs.existsSync(file)) {
    res.writeHead(404, { 'Content-Type': 'text/plain' });
    return res.end('Mock API only. Run "npm run dev" (Vite on :5173) or build first to serve dist/.');
  }
  res.writeHead(200, { 'Content-Type': MIME[path.extname(file)] ?? 'application/octet-stream' });
  fs.createReadStream(file).pipe(res);
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://localhost');
  if (!url.pathname.startsWith('/api/')) return serveStatic(req, res, url.pathname);
  const user = sessionUser(req);
  for (const r of routes) {
    if (r.method !== req.method) continue;
    const m = url.pathname.match(r.re);
    if (!m) continue;
    if (r.role === 'public') {
      if (!user && !config.web.publicDashboard) return err(res, 401, 'not logged in');
    } else if (r.role) {
      if (!user) return err(res, 401, 'not logged in');
      if (RANK[user.role] < RANK[r.role]) return err(res, 403, 'role too low');
    }
    try {
      return await r.fn(req, res, { m, q: url.searchParams, user });
    } catch (e) {
      console.error(e);
      return err(res, 500, String(e.message ?? e));
    }
  }
  err(res, 404, 'not found');
});

// ---------------------------------------------------------------------------
// WebSockets

const wssEvents = new WebSocketServer({ noServer: true });
const wssAudio = new WebSocketServer({ noServer: true });

server.on('upgrade', (req, socket, head) => {
  const { pathname } = new URL(req.url, 'http://localhost');
  const user = sessionUser(req);
  const reject = (code, text) => {
    socket.write(`HTTP/1.1 ${code} ${text}\r\nConnection: close\r\n\r\n`);
    socket.destroy();
  };
  if (pathname === '/api/ws') {
    if (!user && !config.web.publicDashboard) return reject(401, 'Unauthorized');
    wssEvents.handleUpgrade(req, socket, head, (ws) => {
      const c = { ws, user };
      eventClients.add(c);
      ws.send(JSON.stringify({ type: 'hello', data: { channels: [...channels.values()].map(chanSnapshot) } }));
      ws.on('close', () => eventClients.delete(c));
      ws.on('error', () => {});
    });
  } else if (pathname === '/api/audio') {
    if (!user) return reject(401, 'Unauthorized');
    wssAudio.handleUpgrade(req, socket, head, (ws) => {
      const c = { ws, user, listen: new Set(), ptt: null };
      audioClients.add(c);
      ws.on('message', (data, isBinary) => {
        if (isBinary) {
          if (!c.ptt) return;
          const ch = channels.get(c.ptt.channel);
          if (!ch || data.length !== 320) return;
          const pcm = new Int16Array(new Uint8Array(data).buffer.slice(0));
          if (ch.txPcm && ch.txPcm.length < 3000) ch.txPcm.push(pcm);
          // Relay to other monitoring consoles.
          const frame = Buffer.alloc(324);
          frame.writeUInt16LE(ch.idx, 0);
          frame.writeUInt16LE(0, 2);
          Buffer.from(data).copy(frame, 4);
          for (const o of audioClients) if (o !== c && o.listen.has(ch.idx) && o.ws.readyState === 1) o.ws.send(frame);
          return;
        }
        let msg;
        try {
          msg = JSON.parse(data.toString());
        } catch {
          return;
        }
        switch (msg.type) {
          case 'listen':
            c.listen = new Set((msg.channels ?? []).map(Number));
            break;
          case 'ptt_request':
            pttRequest(c, msg);
            break;
          case 'ptt_release':
            if (c.ptt) pttEnd(c, 'released');
            break;
          case 'ping':
            if (c.ptt) c.ptt.lastPing = now();
            break;
        }
      });
      ws.on('close', () => {
        if (c.ptt) pttEnd(c, 'released');
        audioClients.delete(c);
      });
      ws.on('error', () => {});
    });
  } else reject(404, 'Not Found');
});

server.listen(PORT, () => {
  console.log(`mock dmr-${MODE} API on http://127.0.0.1:${PORT}  (accounts: admin/admin, disp/disp, view/view)`);
});
