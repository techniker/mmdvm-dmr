export type Role = 'viewer' | 'dispatcher' | 'admin';
export type Mode = 'edge' | 'hub';

export interface User {
  username: string;
  role: Role;
  /** Factory password still in use: only POST /api/password is allowed. */
  mustChangePassword?: boolean;
}

export interface Features {
  vocoder?: boolean;
  wifi?: boolean;
  rf?: boolean;
  peers?: boolean;
  uplink?: boolean;
  [k: string]: boolean | undefined;
}

export interface Info {
  mode: Mode;
  name: string;
  version: string;
  setupRequired: boolean;
  setupCode?: boolean; // the first account needs the code from the log
  publicDashboard: boolean;
  features: Features;
  user: User | null;
  home?: { talkgroup: number; afterSec: number }; // talk target after a call; talkgroup 0 = off
}

export type ChannelState = 'idle' | 'rx' | 'tx' | 'hang';
export type CallType = 'group' | 'private';

export interface ChannelCall {
  callId: string;
  src: number;
  srcCallsign?: string;
  dst: number;
  type: CallType;
  emergency: boolean;
  start: string;
  talkerAlias?: string;
}

export interface Channel {
  id: string;
  idx: number;
  name: string;
  node: string;
  slot: 1 | 2;
  state: ChannelState;
  owner?: string;
  call?: ChannelCall;
  rssi?: number;
  ber?: number;
  online: boolean;
}

export interface Call {
  id: string;
  channel: string;
  slot: 1 | 2;
  src: number;
  srcCallsign?: string;
  srcName?: string;
  dst: number;
  dstName?: string;
  type: CallType;
  emergency: boolean;
  start: string;
  end?: string;
  durationMs: number;
  ber?: number;
  rssi?: number;
  talkerAlias?: string;
  position?: { lat: number; lon: number; ts: string };
  origin: 'rf' | 'network' | 'dispatcher';
  dispatcher?: string;
  tags: string[];
  notes?: string;
  hasAudio: boolean;
  /** Remote monitor call; only administrators receive it. */
  restricted?: boolean;
}

export interface LastHeard {
  id?: string;
  src: number;
  callsign?: string;
  dst: number;
  dstName?: string;
  type: CallType;
  channel: string;
  start: string;
  durationMs: number;
  ber?: number;
  origin?: Call['origin'];
}

export interface PublicStatus {
  name: string;
  mode: Mode;
  uptimeSec: number;
  channels: Channel[];
  lastHeard: LastHeard[];
  stats: { callsToday: number; activeRadios: number; peersOnline?: number };
}

export interface Position {
  id: number;
  ts: string;
  lat: number;
  lon: number;
  alt?: number;
  speedKmh?: number;
  heading?: number;
  accuracyM?: number;
  source: 'lrrp' | 'embedded' | 'hytera' | 'manual';
}

export interface Subscriber {
  id: number;
  callsign?: string;
  name?: string;
  unit?: string;
  notes?: string;
  vendor?: 'motorola' | 'hytera' | 'generic';
  online: boolean;
  lastSeen?: string;
  lastChannel?: string;
  position?: Position;
  /** The radio confirmed being disabled over the air. */
  inhibited?: boolean;
  battery?: { percent?: number; voltage?: number; tempC?: number; status?: string; serial?: string; ts: string };
}

export type MessageState = 'queued' | 'sent' | 'delivered' | 'failed' | 'received';

export interface Message {
  kind?: 'alert';
  id: string;
  direction: 'in' | 'out';
  src: number;
  dst: number;
  group: boolean;
  text: string;
  state: MessageState;
  attempts: number;
  ts: string;
  updated: string;
  dispatcher?: string;
}

export interface Emergency {
  id: string;
  radio: number;
  callsign?: string;
  channel: string;
  state: 'active' | 'acked' | 'cleared';
  kind: 'alarm' | 'call';
  started: string;
  ackedAt?: string;
  ackedBy?: string;
  clearedAt?: string;
  clearedBy?: string;
  position?: Position;
}

export type CommandType = 'radio_check' | 'locate' | 'locate_periodic' | 'locate_stop' | 'battery' | 'call_alert' | 'inhibit' | 'uninhibit' | 'remote_monitor';

export interface Command {
  id: string;
  type: CommandType;
  target: number;
  state: 'pending' | 'sent' | 'acked' | 'failed' | 'timeout';
  result?: unknown;
  ts: string;
  updated: string;
  dispatcher: string;
}

export interface Talkgroup {
  id: number;
  name: string;
  slot?: number;
  monitored: boolean;
}

export interface Peer {
  id: number;
  callsign: string;
  address: string;
  online: boolean;
  connectedSince?: string;
  rxFreq?: number;
  txFreq?: number;
  slots?: number;
  software?: string;
  lastPing?: string;
}

export interface SystemStatus {
  cpuPct: number;
  memUsedMb: number;
  memTotalMb: number;
  tempC?: number;
  uptimeSec: number;
  diskFreeMb: number;
  load: number[];
  version: string;
}

export interface WifiNetwork {
  ssid: string;
  signal: number;
  security: string;
}

export interface WifiStatus {
  mode: 'client' | 'ap' | 'lan' | 'unknown';
  ssid: string;
  ip: string;
  signal?: number;
}

export interface UserRecord {
  username: string;
  role: Role;
}
