// Central reactive application state, fed by REST snapshots and the event WebSocket.
import { SvelteMap } from 'svelte/reactivity';
import { api, wsUrl, setUnauthorizedHandler } from './api';
import type {
  Info,
  Channel,
  Call,
  Emergency,
  Subscriber,
  Position,
  Message,
  Command,
  Peer,
  Talkgroup,
  SystemStatus,
  Role,
  LastHeard,
  PublicStatus,
} from './types';

const RANK: Record<Role, number> = { viewer: 1, dispatcher: 2, admin: 3 };

export const app = $state({
  info: null as Info | null,
  infoError: '' as string,
  now: Date.now(),
  theme: (document.documentElement.dataset.theme as 'dark' | 'light') ?? 'dark',
  events: 'offline' as 'offline' | 'connecting' | 'online',
  uptimeSec: 0,
  stats: { callsToday: 0, activeRadios: 0, peersOnline: 0 } as PublicStatus['stats'],
  system: null as SystemStatus | null,
});

export const channels = new SvelteMap<string, Channel>();
export const emergencies = new SvelteMap<string, Emergency>();
export const subscribers = new SvelteMap<number, Subscriber>();
export const messages = new SvelteMap<string, Message>();
export const commands = new SvelteMap<string, Command>();
export const peers = new SvelteMap<number, Peer>();
export const tracks = new SvelteMap<number, Position[]>();

export const lists = $state({
  lastHeard: [] as LastHeard[],
  talkgroups: [] as Talkgroup[],
  liveCalls: {} as Record<string, Call>,
});

export interface Toast {
  id: number;
  kind: 'info' | 'ok' | 'warn' | 'error';
  text: string;
}
export const toasts = $state<Toast[]>([]);
let toastSeq = 0;
export function toast(text: string, kind: Toast['kind'] = 'info', ms = 4000) {
  const id = ++toastSeq;
  toasts.push({ id, kind, text });
  setTimeout(() => {
    const i = toasts.findIndex((t) => t.id === id);
    if (i >= 0) toasts.splice(i, 1);
  }, ms);
}

// ---- derived helpers ------------------------------------------------------

export function user() {
  return app.info?.user ?? null;
}

export function can(role: Role): boolean {
  const u = app.info?.user;
  return !!u && RANK[u.role] >= RANK[role];
}

export function sortedChannels(): Channel[] {
  return [...channels.values()].sort((a, b) => a.idx - b.idx);
}

export function openEmergencies(): Emergency[] {
  return [...emergencies.values()]
    .filter((e) => e.state !== 'cleared')
    .sort((a, b) => (a.state === b.state ? b.started.localeCompare(a.started) : a.state === 'active' ? -1 : 1));
}

export function radioLabel(id: number, callsign?: string): string {
  const s = subscribers.get(id);
  const cs = callsign || s?.callsign;
  return cs ? `${cs}` : String(id);
}

export function tgName(id: number): string {
  const tg = lists.talkgroups.find((t) => t.id === id);
  return tg ? tg.name : `TG ${id}`;
}

// ---- theme / clock --------------------------------------------------------

export function setTheme(t: 'dark' | 'light') {
  app.theme = t;
  document.documentElement.dataset.theme = t;
  const meta = document.querySelector('meta[name="theme-color"]');
  meta?.setAttribute('content', t === 'dark' ? '#0f1b24' : '#e9eef1');
  try {
    localStorage.setItem('theme', t);
  } catch {
    /* storage unavailable */
  }
}

setInterval(() => (app.now = Date.now()), 250);

// ---- loading --------------------------------------------------------------

export async function loadInfo(): Promise<Info | null> {
  try {
    const info = await api.get<Info>('/api/info');
    app.info = info;
    app.infoError = '';
    return info;
  } catch (e) {
    app.infoError = (e as Error).message || 'Server unreachable';
    return null;
  }
}

setUnauthorizedHandler(() => {
  if (app.info?.user) {
    app.info.user = null;
    toast('Session expired. Sign in again.', 'warn');
  }
});

function putChannels(list: Channel[]) {
  const seen = new Set<string>();
  for (const c of list) {
    channels.set(c.id, c);
    seen.add(c.id);
  }
  for (const id of [...channels.keys()]) if (!seen.has(id)) channels.delete(id);
}

/** Public snapshot: works anonymously when publicDashboard is on. */
export async function loadPublic(): Promise<boolean> {
  try {
    const st = await api.get<PublicStatus>('/api/public/status');
    putChannels(st.channels);
    lists.lastHeard = st.lastHeard;
    app.stats = st.stats;
    app.uptimeSec = st.uptimeSec;
    return true;
  } catch {
    return false;
  }
}

/** Authenticated snapshot for viewers and above. */
export async function loadAll() {
  if (!can('viewer')) return;
  const info = app.info!;
  const jobs: Promise<unknown>[] = [
    api.get<Channel[]>('/api/channels').then(putChannels),
    api.get<Emergency[]>('/api/emergencies?active=1').then((l) => {
      emergencies.clear();
      for (const e of l) emergencies.set(e.id, e);
    }),
    api.get<Subscriber[]>('/api/subscribers').then((l) => {
      subscribers.clear();
      for (const s of l) subscribers.set(s.id, s);
    }),
    api.get<Message[]>('/api/messages?limit=300').then((l) => {
      messages.clear();
      for (const m of l) messages.set(m.id, m);
    }),
    api.get<Command[]>('/api/commands?limit=50').then((l) => {
      commands.clear();
      for (const c of l) commands.set(c.id, c);
    }),
    api.get<Talkgroup[]>('/api/talkgroups').then((l) => (lists.talkgroups = l)),
  ];
  if (info.mode === 'hub' || info.features.peers) {
    jobs.push(
      api.get<Peer[]>('/api/peers').then((l) => {
        peers.clear();
        for (const p of l) peers.set(p.id, p);
      }),
    );
  }
  const results = await Promise.allSettled(jobs);
  const failed = results.filter((r) => r.status === 'rejected').length;
  if (failed) toast(`${failed} data source(s) failed to load`, 'warn');
  if (!lists.lastHeard.length) {
    try {
      const calls = await api.get<Call[]>('/api/calls?limit=25');
      lists.lastHeard = calls.map(callToHeard);
    } catch {
      /* optional */
    }
  }
}

function callToHeard(c: Call): LastHeard {
  return {
    id: c.id,
    src: c.src,
    callsign: c.srcCallsign,
    dst: c.dst,
    dstName: c.dstName,
    type: c.type,
    channel: c.channel,
    start: c.start,
    durationMs: c.durationMs,
    ber: c.ber,
    origin: c.origin,
  };
}

// ---- event WebSocket ------------------------------------------------------

type Listener = (type: string, data: unknown) => void;
const listeners = new Set<Listener>();
export function onEvent(fn: Listener): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

let ws: WebSocket | null = null;
let wsWanted = false;
let backoff = 1000;
let reconnectTimer: ReturnType<typeof setTimeout> | null = null;

export function connectEvents() {
  wsWanted = true;
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return;
  app.events = 'connecting';
  const sock = new WebSocket(wsUrl('/api/ws'));
  ws = sock;
  sock.onopen = () => {
    backoff = 1000;
    app.events = 'online';
  };
  sock.onmessage = (ev) => {
    if (typeof ev.data !== 'string') return;
    try {
      const msg = JSON.parse(ev.data) as { type: string; data: unknown };
      handleEvent(msg.type, msg.data);
    } catch {
      /* ignore malformed frame */
    }
  };
  sock.onclose = () => {
    if (ws !== sock) return;
    ws = null;
    app.events = 'offline';
    if (wsWanted) {
      reconnectTimer = setTimeout(() => {
        connectEvents();
        // Re-sync after an outage so we do not miss state changes.
        if (can('viewer')) void loadAll();
        else void loadPublic();
      }, backoff);
      backoff = Math.min(backoff * 2, 15000);
    }
  };
  sock.onerror = () => sock.close();
}

export function disconnectEvents() {
  wsWanted = false;
  if (reconnectTimer) clearTimeout(reconnectTimer);
  ws?.close();
  ws = null;
  app.events = 'offline';
}

function handleEvent(type: string, data: unknown) {
  switch (type) {
    case 'hello': {
      const d = data as { channels?: Channel[] };
      if (d.channels) putChannels(d.channels);
      break;
    }
    case 'channel': {
      const c = data as Channel;
      channels.set(c.id, c);
      break;
    }
    case 'call_start':
    case 'call_update': {
      const c = data as Call;
      lists.liveCalls[c.channel] = c;
      break;
    }
    case 'call_end': {
      const c = data as Call;
      delete lists.liveCalls[c.channel];
      const lh = callToHeard(c);
      lists.lastHeard = [lh, ...lists.lastHeard.filter((x) => x.start !== lh.start || x.src !== lh.src || x.channel !== lh.channel)].slice(0, 50);
      app.stats.callsToday += 1;
      break;
    }
    case 'message': {
      const m = data as Message;
      const isNew = !messages.has(m.id);
      messages.set(m.id, m);
      if (isNew && m.direction === 'in') {
        const s = subscribers.get(m.src);
        const who = s?.callsign || s?.name || m.src;
        if (m.kind === 'alert') toast(`Call alert from ${who}`, 'warn', 8000);
        else toast(`Message from ${who}: ${m.text.length > 80 ? m.text.slice(0, 80) + '…' : m.text}`, 'info', 10000);
      }
      break;
    }
    case 'emergency': {
      const e = data as Emergency;
      emergencies.set(e.id, e);
      break;
    }
    case 'position': {
      const p = data as Position;
      const s = subscribers.get(p.id);
      if (s) subscribers.set(p.id, { ...s, position: p, lastSeen: p.ts });
      const t = tracks.get(p.id);
      if (t) tracks.set(p.id, [...t, p].slice(-2000));
      break;
    }
    case 'subscriber': {
      const s = data as Subscriber;
      subscribers.set(s.id, s);
      break;
    }
    case 'command': {
      const c = data as Command;
      commands.set(c.id, c);
      break;
    }
    case 'peer': {
      const p = data as Peer;
      peers.set(p.id, p);
      break;
    }
    case 'system': {
      app.system = data as SystemStatus;
      break;
    }
    case 'settings': {
      void loadInfo();
      if (can('viewer')) api.get<Talkgroup[]>('/api/talkgroups').then((l) => (lists.talkgroups = l)).catch(() => {});
      break;
    }
    case 'subscribers_deleted': {
      for (const id of data as number[]) {
        subscribers.delete(id);
        tracks.delete(id);
      }
      break;
    }
    case 'messages_deleted': {
      const d = data as { ids?: string[]; peer?: number; group?: boolean };
      if (d.ids) for (const id of d.ids) messages.delete(id);
      if (d.peer) {
        for (const m of [...messages.values()]) {
          if (messagePeer(m) === d.peer && !!m.group === !!d.group) messages.delete(m.id);
        }
      }
      break;
    }
    case 'recordings_deleted': {
      const gone = new Set(data as string[]);
      lists.lastHeard = lists.lastHeard.map((x) => (x.id && gone.has(x.id) ? { ...x, hasAudio: false } : x));
      break;
    }
    case 'calls_deleted': {
      const gone = new Set(data as string[]);
      lists.lastHeard = lists.lastHeard.filter((x) => !x.id || !gone.has(x.id));
      for (const [ch, c] of Object.entries(lists.liveCalls)) if (gone.has(c.id)) delete lists.liveCalls[ch];
      break;
    }
  }
  for (const fn of listeners) fn(type, data);
}

/** The radio or talkgroup a message belongs to (its thread). */
export function messagePeer(m: Message): number {
  return m.direction === 'in' && !m.group ? m.src : m.dst;
}

export function chanName(id: string | undefined): string {
  if (!id) return '–';
  return channels.get(id)?.name ?? id;
}
