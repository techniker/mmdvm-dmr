<script lang="ts">
  // Map fallback without tiles: an equirectangular plot of fixes on a metric grid.
  import type { MapPoint, Track } from '../lib/mapdata';

  let {
    points,
    track = [],
    focus = null,
    onpick,
  }: { points: MapPoint[]; track?: Track; focus?: number | null; onpick?: (id: number) => void } = $props();

  let canvas = $state<HTMLCanvasElement>();
  let wrap = $state<HTMLDivElement>();
  let size = $state({ w: 600, h: 400 });
  let hits: { id: number; x: number; y: number }[] = [];

  $effect(() => {
    if (!wrap) return;
    const ro = new ResizeObserver(([e]) => {
      size = { w: Math.max(200, e.contentRect.width), h: Math.max(200, e.contentRect.height) };
    });
    ro.observe(wrap);
    return () => ro.disconnect();
  });

  function css(name: string) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || '#888';
  }

  $effect(() => {
    if (!canvas) return;
    const { w, h } = size;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    const g = canvas.getContext('2d')!;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);

    const all = [...points.map((p) => [p.lat, p.lon]), ...track.map((p) => [p.lat, p.lon])];
    const colText = css('--text');
    const colMuted = css('--muted');
    const colLine = css('--line-soft');
    const colOk = css('--ok');
    const colFaint = css('--faint');
    const colEm = css('--emerg');
    const colTx = css('--tx');
    if (!all.length) {
      g.fillStyle = colMuted;
      g.font = '14px system-ui';
      g.textAlign = 'center';
      g.fillText('No positions reported yet', w / 2, h / 2);
      return;
    }
    let minLat = Math.min(...all.map((a) => a[0]));
    let maxLat = Math.max(...all.map((a) => a[0]));
    let minLon = Math.min(...all.map((a) => a[1]));
    let maxLon = Math.max(...all.map((a) => a[1]));
    const midLat = (minLat + maxLat) / 2;
    const kx = Math.cos((midLat * Math.PI) / 180);
    // Pad to at least ~1 km so a single point is not a degenerate box.
    const padLat = Math.max((maxLat - minLat) * 0.12, 0.005);
    const padLon = Math.max((maxLon - minLon) * 0.12, 0.005 / kx);
    minLat -= padLat;
    maxLat += padLat;
    minLon -= padLon;
    maxLon += padLon;
    const spanX = (maxLon - minLon) * kx;
    const spanY = maxLat - minLat;
    const scale = Math.min((w - 40) / spanX, (h - 40) / spanY);
    const ox = (w - spanX * scale) / 2;
    const oy = (h - spanY * scale) / 2;
    const X = (lon: number) => ox + (lon - minLon) * kx * scale;
    const Y = (lat: number) => h - oy - (lat - minLat) * scale;

    // Grid with a km scale (1 deg lat ≈ 111.32 km).
    const kmPerPx = 111.32 / scale;
    const steps = [0.1, 0.2, 0.5, 1, 2, 5, 10, 20, 50, 100, 200, 500];
    const stepKm = steps.find((s) => s / kmPerPx >= 70) ?? 1000;
    const stepPx = stepKm / kmPerPx;
    g.strokeStyle = colLine;
    g.lineWidth = 1;
    g.beginPath();
    for (let x = ox % stepPx; x < w; x += stepPx) {
      g.moveTo(x, 0);
      g.lineTo(x, h);
    }
    for (let y = h - (oy % stepPx); y > 0; y -= stepPx) {
      g.moveTo(0, y);
      g.lineTo(w, y);
    }
    g.stroke();
    g.fillStyle = colMuted;
    g.font = '11px system-ui';
    g.textAlign = 'left';
    g.fillText(`grid ${stepKm} km`, 10, h - 10);
    g.fillText('N ↑', w - 34, 18);

    if (track.length > 1) {
      g.strokeStyle = colTx;
      g.lineWidth = 2;
      g.beginPath();
      track.forEach((p, i) => (i ? g.lineTo(X(p.lon), Y(p.lat)) : g.moveTo(X(p.lon), Y(p.lat))));
      g.stroke();
    }

    hits = [];
    for (const p of points) {
      const x = X(p.lon);
      const y = Y(p.lat);
      hits.push({ id: p.id, x, y });
      g.globalAlpha = p.alpha;
      if (p.emergency) {
        g.strokeStyle = colEm;
        g.lineWidth = 3;
        g.beginPath();
        g.arc(x, y, 14, 0, Math.PI * 2);
        g.stroke();
      }
      g.fillStyle = p.emergency ? colEm : p.online ? colOk : colFaint;
      g.beginPath();
      g.arc(x, y, p.id === focus ? 8 : 6, 0, Math.PI * 2);
      g.fill();
      if (p.id === focus) {
        g.strokeStyle = colText;
        g.lineWidth = 2;
        g.stroke();
      }
      g.fillStyle = colText;
      g.font = '600 12px system-ui';
      g.fillText(p.label, x + 10, y + 4);
      g.globalAlpha = 1;
    }
  });

  function click(e: MouseEvent) {
    const r = canvas!.getBoundingClientRect();
    const x = e.clientX - r.left;
    const y = e.clientY - r.top;
    let best: { id: number; d: number } | null = null;
    for (const hp of hits) {
      const d = Math.hypot(hp.x - x, hp.y - y);
      if (d < 18 && (!best || d < best.d)) best = { id: hp.id, d };
    }
    if (best) onpick?.(best.id);
  }
</script>

<div class="plot" bind:this={wrap}>
  <canvas
    bind:this={canvas}
    style="width:{size.w}px;height:{size.h}px"
    onclick={click}
    aria-label="Position plot without map tiles. Use the list for exact coordinates."
  ></canvas>
</div>

<style>
  .plot {
    position: absolute;
    inset: 0;
    background: var(--bg-deep);
  }
  canvas {
    display: block;
    cursor: crosshair;
  }
</style>
