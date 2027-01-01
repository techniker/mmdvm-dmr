import type { Features, Mode } from './types';

export type FieldType = 'text' | 'number' | 'bool' | 'password' | 'select' | 'mhz' | 'numlist';

export interface Field {
  key: string;
  label: string;
  type: FieldType;
  hint?: string;
  unit?: string;
  options?: { value: string | number; label: string }[];
  min?: number;
  max?: number;
  step?: number;
  restart?: boolean;
}

export interface Section {
  key: string;
  title: string;
  intro?: string;
  fields: Field[];
  custom?: 'wifi' | 'peers' | 'profiles' | 'privacy' | 'paging' | 'mqtt' | 'uplink';
  show?: (f: Features) => boolean;
}

const node: Section = {
  key: 'node',
  title: 'Node',
  intro: 'Identity of this hotspot as other stations and the hub see it.',
  fields: [
    { key: 'name', label: 'Display name', type: 'text' },
    { key: 'callsign', label: 'Callsign', type: 'text' },
    { key: 'dmrId', label: 'DMR ID', type: 'number', min: 1, max: 999999999, restart: true, hint: 'Hotspot ID; 9 digits with ESSID suffix allowed.' },
    { key: 'latitude', label: 'Latitude', type: 'number', step: 0.00001, unit: '°' },
    { key: 'longitude', label: 'Longitude', type: 'number', step: 0.00001, unit: '°' },
    { key: 'location', label: 'Location', type: 'text' },
    { key: 'description', label: 'Description', type: 'text' },
  ],
};

const mqtt: Section = {
  key: 'mqtt',
  title: 'MQTT',
  custom: 'mqtt',
  intro:
    'Lets applications exchange text messages with radios, alert and query them, and have text spoken on air. Topics are described in docs/mqtt.md. Whoever may write to these topics on the broker can transmit: use a password and restrict the topics there.',
  fields: [
    { key: 'enabled', label: 'Connect to a broker', type: 'bool' },
    { key: 'broker', label: 'Broker', type: 'text', hint: 'tcp://host:1883, or ssl://host:8883 for an encrypted connection.' },
    { key: 'username', label: 'User name', type: 'text' },
    { key: 'password', label: 'Password', type: 'password' },
    { key: 'topic', label: 'Topic prefix', type: 'text', hint: 'First part of all topics. Give every node its own on a shared broker.' },
    { key: 'tlsInsecure', label: 'Accept any certificate', type: 'bool', hint: 'For brokers with a self-signed certificate. The connection is encrypted, but the broker is not verified.' },
  ],
};

const edge: Section[] = [
  node,
  {
    key: 'modem',
    title: 'Modem and RF',
    intro: 'Settings for the MMDVM hat. Wrong frequencies or levels can disturb other users. Changes restart the modem.',
    show: (f) => f.rf !== false,
    custom: 'profiles',
    fields: [
      { key: 'port', label: 'Serial port', type: 'text', restart: true },
      {
        key: 'speed',
        label: 'Baud rate',
        type: 'select',
        options: [57600, 115200, 230400, 460800].map((v) => ({ value: v, label: String(v) })),
        restart: true,
      },
      { key: 'rxFrequency', label: 'RX frequency', type: 'mhz', unit: 'MHz', restart: true },
      { key: 'txFrequency', label: 'TX frequency', type: 'mhz', unit: 'MHz', restart: true },
      { key: 'rxOffset', label: 'RX offset', type: 'number', unit: 'Hz' },
      {
        key: 'autoTune',
        label: 'Tune RX offset automatically',
        type: 'bool',
        hint: 'Finds the RX offset with the lowest bit error rate from received calls and retunes between calls.',
      },
      {
        key: 'autoTuneTx',
        label: 'TX offset follows',
        type: 'bool',
        hint: 'Moves the TX offset by the same amount (the hat oscillator error is the same both ways).',
      },
      { key: 'txOffset', label: 'TX offset', type: 'number', unit: 'Hz' },
      { key: 'colorCode', label: 'Color code', type: 'number', min: 0, max: 15 },
      { key: 'rfLevel', label: 'RF level', type: 'number', min: 0, max: 100, unit: '%' },
      { key: 'rxLevel', label: 'RX level', type: 'number', min: 0, max: 100, unit: '%' },
      { key: 'txLevel', label: 'TX level', type: 'number', min: 0, max: 100, unit: '%' },
      { key: 'txDelay', label: 'TX delay', type: 'number', unit: 'ms' },
      {
        key: 'txSync',
        label: 'TX sync pattern',
        type: 'select',
        options: [
          { value: 'auto', label: 'Automatic (follow the radios)' },
          { value: 'ms', label: 'MS sync (radios in repeater mode)' },
          { value: 'direct', label: 'Direct mode (DCDM)' },
        ],
      },
      {
        key: 'slots',
        label: 'Timeslots (simplex)',
        type: 'select',
        restart: true,
        options: [
          { value: '2', label: 'Timeslot 2' },
          { value: '1', label: 'Timeslot 1 (direct mode)' },
          { value: 'both', label: 'Both, one at a time (direct mode)' },
        ],
        hint: 'For radios in Dual Capacity Direct Mode: the timeslot set on their channel. Timeslot 1 needs the -ts1 hat firmware to be received. Ignored on a duplex hat.',
      },
      {
        key: 'pocsag',
        label: 'Paging (POCSAG)',
        type: 'bool',
        restart: true,
        hint: 'Sends pages to POCSAG pagers (1200 bit/s, transmit only). DMR pauses for about a second or two per page. Frequencies and pagers are set under Paging (POCSAG) below. Only on frequencies you are licensed to page on.',
      },
      { key: 'duplex', label: 'Duplex hat (both timeslots)', type: 'bool', restart: true },
      { key: 'rxInvert', label: 'Invert RX', type: 'bool' },
      { key: 'txInvert', label: 'Invert TX', type: 'bool' },
      { key: 'pttInvert', label: 'Invert PTT', type: 'bool' },
      { key: 'resetPin', label: 'Hat reset GPIO (NRST, -1 = off)', type: 'number', min: -1, max: 27, restart: true },
      { key: 'bootPin', label: 'Hat BOOT0 GPIO (-1 = off)', type: 'number', min: -1, max: 27, restart: true },
    ],
  },
  {
    key: 'paging',
    title: 'Paging (POCSAG)',
    intro: 'Frequencies operators may page on, and the pagers they can pick by name. Paging is switched on under Modem and RF.',
    show: (f) => f.rf !== false,
    custom: 'paging',
    fields: [],
  },
  {
    key: 'dispatch',
    title: 'Dispatch',
    custom: 'privacy',
    fields: [
      { key: 'dispatcherId', label: 'Dispatcher DMR ID', type: 'number', hint: 'Radios send ARS and text messages to this ID.' },
      { key: 'hangTimeMs', label: 'Hang time', type: 'number', unit: 'ms' },
      { key: 'pttTimeoutSec', label: 'Transmit time limit', type: 'number', unit: 's' },
      { key: 'homeTalkgroup', label: 'Home talkgroup', type: 'number', min: 0, max: 16777215, hint: 'After a call the talk target of the console returns to this talkgroup. 0 keeps the last target.' },
      { key: 'homeReturnSec', label: 'Return after', type: 'number', min: 0, max: 3600, unit: 's', hint: 'Counted from the moment the channel is free; every answer starts it again.' },
      { key: 'arsEnabled', label: 'Accept ARS registrations', type: 'bool' },
      { key: 'locatePeriodSec', label: 'Default tracking interval', type: 'number', unit: 's', hint: '0 turns automatic tracking off.' },
      { key: 'retentionDays', label: 'Keep recordings', type: 'number', unit: 'days', hint: '0 keeps them forever.' },
      { key: 'batteryPollMin', label: 'Battery query interval', type: 'number', unit: 'min', hint: 'Motorola IMPRES batteries over the air (UDP 4012). 0 turns it off.' },
      { key: 'dataPreambleMs', label: 'Data preamble', type: 'number', unit: 'ms', hint: 'Wakes radios in battery-save mode before data. 120–360 ms is enough unless radios scan (then ~960 ms).' },
      { key: 'emergencyAutoAck', label: 'Acknowledge emergency alarms on air', type: 'bool', hint: 'When an operator presses Acknowledge, the radio receives the on-air acknowledgement and stops repeating its alarm. Turn off if a supervisor radio on the same group acknowledges alarms.' },
      { key: 'remoteMonitorFrame', label: 'Remote monitor frame', type: 'text', hint: 'Signalling frame that opens a radio\'s microphone: 8 hex digits, then TTTTTT (target) and SSSSSS (sender) in the order the radios use. Send a remote monitor request from a radio and look for "unknown signalling" in the log. Empty turns the function off.' },
      {
        key: 'basicPrivacyKey',
        label: 'Basic Privacy key',
        type: 'number',
        min: 0,
        max: 255,
        restart: true,
        hint: 'Motorola Basic Privacy key number (1–255) as programmed in the radios; 0 = off. Calls sent with Basic Privacy are decrypted. Enhanced Privacy keys are entered below. AES is recognised and tagged, not decrypted.',
      },
      { key: 'basicPrivacyTx', label: 'Send with Basic Privacy', type: 'bool', restart: true, hint: 'Encrypt console and announcement voice with the key above. Radios without that key hear nothing.' },
    ],
  },
  {
    key: 'uplink',
    title: 'Hub uplink',
    intro: 'Connection to a central hub over the Homebrew protocol. Use it only inside the VPN tunnel.',
    show: (f) => f.uplink !== false,
    custom: 'uplink',
    fields: [
      { key: 'enabled', label: 'Connect to hub', type: 'bool' },
      { key: 'address', label: 'Hub address', type: 'text' },
      { key: 'port', label: 'Port', type: 'number' },
      { key: 'password', label: 'Password', type: 'password' },
      { key: 'options', label: 'Options string', type: 'text' },
    ],
  },
  {
    key: 'wifi',
    title: 'Wi-Fi',
    intro: 'Known networks, tried in priority order. Without a known network the node opens its own access point.',
    show: (f) => f.wifi !== false,
    custom: 'wifi',
    fields: [
      { key: 'apSsid', label: 'Access point name', type: 'text' },
      { key: 'apPsk', label: 'Access point password', type: 'password', hint: 'At least 8 characters. Empty: a random one, shown on the display.' },
      { key: 'fallbackSec', label: 'Open access point after', type: 'number', unit: 's' },
      { key: 'country', label: 'Regulatory country', type: 'text', hint: 'Two letters, e.g. DE.' },
    ],
  },
  {
    key: 'analog',
    title: 'Analog radio',
    intro:
      'An FM radio connected through a USB sound card: radio speaker to the sound card input, sound card output to the radio microphone, push-to-talk through a transistor or optocoupler on a GPIO. It appears on the console as its own channel; received audio is recorded and logged like DMR calls.',
    fields: [
      { key: 'enabled', label: 'Analog channel enabled', type: 'bool', restart: true },
      { key: 'name', label: 'Channel name', type: 'text', restart: true },
      { key: 'device', label: 'Sound card', type: 'text', restart: true, hint: 'ALSA device, e.g. plughw:1,0 (see arecord -l).' },
      { key: 'playbackDevice', label: 'Sound card output', type: 'text', restart: true, hint: 'Only if the radio microphone is on another device; empty = same as above.' },
      { key: 'pttPin', label: 'PTT GPIO', type: 'number', min: -1, max: 27, restart: true, hint: 'BCM number keying the radio; -1 if the radio keys on VOX.' },
      { key: 'pttInvert', label: 'Invert PTT', type: 'bool', restart: true },
      {
        key: 'squelch',
        label: 'Squelch',
        type: 'select',
        restart: true,
        options: [
          { value: 'vox', label: 'Audio level (VOX)' },
          { value: 'cos', label: 'Carrier output of the radio (COS)' },
        ],
      },
      { key: 'voxLevel', label: 'VOX level', type: 'number', unit: 'dBFS', restart: true, hint: 'Reception opens above this audio level, e.g. -40.' },
      { key: 'cosPin', label: 'COS GPIO', type: 'number', min: -1, max: 27, restart: true },
      { key: 'cosInvert', label: 'Invert COS', type: 'bool', restart: true },
      { key: 'hangMs', label: 'Squelch hang', type: 'number', unit: 'ms', restart: true, hint: 'Keeps one reception open through short pauses.' },
      { key: 'rxGain', label: 'Receive gain', type: 'number', unit: 'dB', restart: true },
      { key: 'txGain', label: 'Transmit gain', type: 'number', unit: 'dB', restart: true },
      { key: 'txDelayMs', label: 'TX delay', type: 'number', unit: 'ms', restart: true, hint: 'Keyed before the audio starts, so the first syllable is not cut.' },
      { key: 'tailMs', label: 'TX tail', type: 'number', unit: 'ms', restart: true },
      { key: 'radioId', label: 'Logged as radio ID', type: 'number', restart: true, hint: 'Analog receptions appear in the call log from this ID…' },
      { key: 'talkgroup', label: 'Logged to talkgroup', type: 'number', restart: true, hint: '…to this talkgroup.' },
    ],
  },
  {
    key: 'display',
    title: 'Display',
    fields: [
      { key: 'enabled', label: 'Display enabled', type: 'bool' },
      {
        key: 'driver',
        label: 'Driver',
        type: 'select',
        options: ['ssd1306', 'sh1106'].map((v) => ({ value: v, label: v.toUpperCase() })),
      },
      { key: 'i2cBus', label: 'I²C bus', type: 'number' },
      { key: 'address', label: 'I²C address', type: 'number', hint: 'Decimal; 60 = 0x3C.' },
      { key: 'rotate', label: 'Rotate 180°', type: 'bool' },
      { key: 'sleepAfterSec', label: 'Screen off after', type: 'number', unit: 's', min: 0, hint: 'Display sleeps when nothing changed for this long and wakes on any new status. 0 keeps it on.' },
    ],
  },
  {
    key: 'leds',
    title: 'Status LEDs',
    intro: 'BCM GPIO numbers for each LED.',
    fields: [
      { key: 'enabled', label: 'LEDs enabled', type: 'bool' },
      { key: 'hub', label: 'Hub link LED', type: 'number' },
      { key: 'rx', label: 'RF receive LED', type: 'number' },
      { key: 'tx', label: 'RF transmit LED', type: 'number' },
      { key: 'alarm', label: 'Alarm LED', type: 'number' },
    ],
  },
  mqtt,
  {
    key: 'web',
    title: 'Web access',
    fields: [{ key: 'publicDashboard', label: 'Public status page without sign-in', type: 'bool' }],
  },
];

const hub: Section[] = [
  {
    key: 'node',
    title: 'Hub',
    fields: [
      { key: 'name', label: 'Display name', type: 'text' },
      { key: 'dispatcherId', label: 'Dispatcher DMR ID', type: 'number' },
    ],
  },
  {
    key: 'homebrew',
    title: 'Homebrew master',
    intro: 'Hotspots connect here. The protocol is unencrypted; expose it only inside the VPN.',
    custom: 'peers',
    fields: [
      { key: 'listen', label: 'Listen address', type: 'text', hint: 'For example :62031', restart: true },
      { key: 'password', label: 'Default password', type: 'password', hint: 'For hotspots without a password of their own. Empty: only listed hotspots may connect.' },
      { key: 'publicAddress', label: 'Address for hotspots', type: 'text', hint: 'What paired hotspots connect to, for example the VPN address, with :port if it differs. Empty: the address of this web page.' },
    ],
  },
  {
    key: 'dispatch',
    title: 'Dispatch',
    fields: [
      { key: 'hangTimeMs', label: 'Hang time', type: 'number', unit: 'ms' },
      { key: 'pttTimeoutSec', label: 'Transmit time limit', type: 'number', unit: 's' },
      { key: 'homeTalkgroup', label: 'Home talkgroup', type: 'number', min: 0, max: 16777215, hint: 'After a call the talk target of the console returns to this talkgroup. 0 keeps the last target.' },
      { key: 'homeReturnSec', label: 'Return after', type: 'number', min: 0, max: 3600, unit: 's', hint: 'Counted from the moment the channel is free; every answer starts it again.' },
      { key: 'bridge', label: 'Bridge group calls between hotspots', type: 'bool' },
      { key: 'arsEnabled', label: 'Accept ARS registrations', type: 'bool' },
      { key: 'locatePeriodSec', label: 'Default tracking interval', type: 'number', unit: 's', hint: '0 turns automatic tracking off.' },
      { key: 'retentionDays', label: 'Keep recordings', type: 'number', unit: 'days', hint: '0 keeps them forever.' },
      { key: 'batteryPollMin', label: 'Battery query interval', type: 'number', unit: 'min', hint: 'Motorola IMPRES batteries over the air (UDP 4012). 0 turns it off.' },
      { key: 'dataPreambleMs', label: 'Data preamble', type: 'number', unit: 'ms', hint: 'Wakes radios in battery-save mode before data. 120–360 ms is enough unless radios scan (then ~960 ms).' },
      { key: 'emergencyAutoAck', label: 'Acknowledge emergency alarms on air', type: 'bool', hint: 'Acts as the acknowledging supervisor so radios stop repeating the alarm. Turn off if a supervisor radio on the same group does this.' },
      { key: 'remoteMonitorFrame', label: 'Remote monitor frame', type: 'text', hint: 'Signalling frame that opens a radio\'s microphone: 8 hex digits, then TTTTTT (target) and SSSSSS (sender) in the order the radios use. Send a remote monitor request from a radio and look for "unknown signalling" in the log. Empty turns the function off.' },
    ],
  },
  mqtt,
  {
    key: 'web',
    title: 'Web access',
    fields: [{ key: 'publicDashboard', label: 'Public status page without sign-in', type: 'bool' }],
  },
];

export function sectionsFor(mode: Mode, features: Features): Section[] {
  return (mode === 'hub' ? hub : edge).filter((s) => !s.show || s.show(features));
}
