export function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

/** mm:ss or h:mm:ss for a duration in milliseconds. */
export function fmtDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) ms = 0;
  const s = Math.floor(ms / 1000);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  return h > 0 ? `${h}:${pad2(m)}:${pad2(sec)}` : `${m}:${pad2(sec)}`;
}

export function fmtUptime(sec: number): string {
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

/** Relative age: "12 s", "4 min", "3 h", "2 d". */
export function fmtAge(ts: string | undefined, now: number): string {
  if (!ts) return '–';
  const t = Date.parse(ts);
  if (Number.isNaN(t)) return '–';
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  return `${Math.floor(s / 86400)} d`;
}

export function ageMs(ts: string | undefined, now: number): number {
  if (!ts) return Infinity;
  const t = Date.parse(ts);
  return Number.isNaN(t) ? Infinity : Math.max(0, now - t);
}

export function fmtTime(ts: string | undefined): string {
  if (!ts) return '–';
  const d = new Date(ts);
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

export function fmtDateTime(ts: string | undefined): string {
  if (!ts) return '–';
  const d = new Date(ts);
  const today = new Date();
  const sameDay = d.toDateString() === today.toDateString();
  const date = `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
  return sameDay ? fmtTime(ts) : `${date} ${fmtTime(ts)}`;
}

export function fmtBer(ber: number | undefined): string {
  return ber === undefined || ber === null ? '–' : `${ber.toFixed(1)} %`;
}

export function fmtRssi(rssi: number | undefined): string {
  return rssi === undefined || rssi === null ? '–' : `${Math.round(rssi)} dBm`;
}

export function fmtCoord(lat: number, lon: number): string {
  const ns = lat >= 0 ? 'N' : 'S';
  const ew = lon >= 0 ? 'E' : 'W';
  return `${Math.abs(lat).toFixed(5)}° ${ns}  ${Math.abs(lon).toFixed(5)}° ${ew}`;
}

export function fmtMHz(hz: number | undefined): string {
  if (!hz) return '–';
  return `${(hz / 1e6).toFixed(4)} MHz`;
}

/** Quality class for BER (%), used for colour hints. */
export function berClass(ber: number | undefined): 'good' | 'fair' | 'poor' | '' {
  if (ber === undefined || ber === null) return '';
  if (ber < 1.5) return 'good';
  if (ber < 4) return 'fair';
  return 'poor';
}

export function rssiClass(rssi: number | undefined): 'good' | 'fair' | 'poor' | '' {
  if (rssi === undefined || rssi === null) return '';
  if (rssi > -90) return 'good';
  if (rssi > -110) return 'fair';
  return 'poor';
}
