import type { Position } from './types';

export interface MapPoint {
  id: number;
  label: string;
  lat: number;
  lon: number;
  ts: string;
  online: boolean;
  emergency: boolean;
  /** 0.2 … 1, by age of the fix */
  alpha: number;
}

/** Opacity for a fix: full for 5 min, fading to 0.25 at 2 h, 0.2 beyond. */
export function ageAlpha(ts: string, now: number): number {
  const age = now - Date.parse(ts);
  if (!(age >= 0)) return 1;
  const m = age / 60_000;
  if (m <= 5) return 1;
  if (m >= 120) return 0.2;
  return 1 - ((m - 5) / 115) * 0.75;
}

let probe: Promise<boolean> | null = null;

/** Checks once whether OSM tiles can be fetched (the edge node often runs as an offline AP). */
export function tilesReachable(): Promise<boolean> {
  if (!probe) {
    probe = new Promise((resolve) => {
      if (!navigator.onLine) return resolve(false);
      const img = new Image();
      const t = setTimeout(() => {
        img.src = '';
        resolve(false);
      }, 6000);
      img.onload = () => {
        clearTimeout(t);
        resolve(true);
      };
      img.onerror = () => {
        clearTimeout(t);
        resolve(false);
      };
      img.referrerPolicy = 'no-referrer';
      img.src = `https://tile.openstreetmap.org/0/0/0.png?probe=${Date.now() % 1000}`;
    });
  }
  return probe;
}

export function resetTileProbe() {
  probe = null;
}

export type Track = Position[];
