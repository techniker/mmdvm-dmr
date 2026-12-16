<script lang="ts" module>
  // Time series of the last minutes, one line per series (timeslot). Lines
  // break where there was no traffic; an optional band shows min..max.
  export interface Point {
    t: number; // unix seconds
    v: number;
    lo?: number;
    hi?: number;
  }
  export interface Series {
    key: string;
    label: string;
    cls: string; // colour class: s1 | s2
    points: Point[];
  }
</script>

<script lang="ts">
  interface Props {
    title: string;
    unit: string;
    series: Series[];
    t0: number;
    t1: number;
    min?: number; // fixed lower bound (else from data)
    floorMax?: number; // the y range reaches at least this
    decimals?: number;
    band?: boolean;
    empty?: string;
  }
  let { title, unit, series, t0, t1, min, floorMax, decimals = 0, band = false, empty = 'No traffic in this period.' }: Props =
    $props();

  const H = 170;
  const M = { l: 46, r: 12, t: 10, b: 22 };
  let width = $state(600);
  const W = $derived(Math.max(240, width));
  const pw = $derived(W - M.l - M.r);
  const ph = H - M.t - M.b;

  const all = $derived(series.flatMap((s) => s.points));
  const yDom = $derived.by(() => {
    let lo = Infinity;
    let hi = -Infinity;
    for (const p of all) {
      lo = Math.min(lo, band && p.lo !== undefined ? p.lo : p.v);
      hi = Math.max(hi, band && p.hi !== undefined ? p.hi : p.v);
    }
    if (!isFinite(lo)) {
      lo = min ?? 0;
      hi = floorMax ?? 1;
    }
    if (min !== undefined) lo = min;
    if (floorMax !== undefined) hi = Math.max(hi, floorMax);
    const span = hi - lo || 1;
    if (min === undefined) lo -= span * 0.1;
    hi += span * 0.1;
    return niceDomain(lo, hi);
  });

  function niceDomain(lo: number, hi: number): [number, number, number] {
    const raw = (hi - lo) / 4;
    const mag = 10 ** Math.floor(Math.log10(raw));
    const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? raw;
    return [Math.floor(lo / step) * step, Math.ceil(hi / step) * step, step];
  }
  const ticks = $derived.by(() => {
    const [lo, hi, step] = yDom;
    const out: number[] = [];
    for (let v = lo; v <= hi + step / 2; v += step) out.push(Number(v.toFixed(6)));
    return out;
  });

  const x = (t: number) => M.l + ((t - t0) / Math.max(1, t1 - t0)) * pw;
  const y = (v: number) => M.t + ph - ((v - yDom[0]) / Math.max(1e-9, yDom[1] - yDom[0])) * ph;

  // Runs of consecutive seconds (gaps over 2 s break the line).
  function runs(pts: Point[]): Point[][] {
    const out: Point[][] = [];
    let cur: Point[] = [];
    for (const p of pts) {
      if (p.t < t0 || p.t > t1) continue;
      if (cur.length && p.t - cur[cur.length - 1].t > 2) {
        out.push(cur);
        cur = [];
      }
      cur.push(p);
    }
    if (cur.length) out.push(cur);
    return out;
  }
  const line = (r: Point[]) => r.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join('');
  const area = (r: Point[]) =>
    r.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(p.hi ?? p.v).toFixed(1)}`).join('') +
    [...r].reverse().map((p) => `L${x(p.t).toFixed(1)},${y(p.lo ?? p.v).toFixed(1)}`).join('') +
    'Z';

  const xTicks = $derived.by(() => {
    const span = t1 - t0;
    const step = span > 300 ? 120 : span > 120 ? 60 : 30;
    const out: number[] = [];
    for (let s = 0; s <= span; s += step) out.push(t1 - s);
    return out;
  });
  function rel(t: number): string {
    const d = t1 - t;
    if (d === 0) return 'now';
    return d % 60 === 0 ? `−${d / 60} min` : `−${d} s`;
  }
  const fmt = (v: number) => v.toFixed(decimals);

  // Hover: crosshair at the nearest second with data.
  let hoverT = $state<number | null>(null);
  function move(e: PointerEvent) {
    const r = (e.currentTarget as SVGElement).getBoundingClientRect();
    const px = ((e.clientX - r.left) / r.width) * W;
    if (px < M.l || px > W - M.r) {
      hoverT = null;
      return;
    }
    hoverT = Math.round(t0 + ((px - M.l) / pw) * (t1 - t0));
  }
  const hoverRows = $derived.by(() => {
    if (hoverT === null) return [];
    return series.map((s) => {
      let best: Point | undefined;
      for (const p of s.points) if (Math.abs(p.t - hoverT!) <= 1 && (!best || Math.abs(p.t - hoverT!) < Math.abs(best.t - hoverT!))) best = p;
      return { s, p: best };
    });
  });
  const tipLeft = $derived(hoverT === null ? 0 : x(hoverT) > W - 170 ? x(hoverT) - 168 : x(hoverT) + 10);
</script>

<figure class="chart">
  <figcaption>
    <span class="title">{title} <span class="unit">({unit})</span></span>
    {#if series.length > 1}
      <span class="legend">
        {#each series as s (s.key)}<span class="key"><i class="sw {s.cls}"></i>{s.label}</span>{/each}
      </span>
    {/if}
  </figcaption>
  <div class="plot" bind:clientWidth={width}>
    <svg viewBox="0 0 {W} {H}" width={W} height={H} role="img" aria-label="{title} over the last {Math.round((t1 - t0) / 60)} minutes"
      onpointermove={move} onpointerleave={() => (hoverT = null)}>
      {#each ticks as v (v)}
        <line class="grid" x1={M.l} x2={W - M.r} y1={y(v)} y2={y(v)} />
        <text class="ax" x={M.l - 6} y={y(v) + 4} text-anchor="end">{fmt(v)}</text>
      {/each}
      {#each xTicks as t (t)}
        <text class="ax" x={x(t)} y={H - 6} text-anchor={t === t1 ? 'end' : 'middle'}>{rel(t)}</text>
      {/each}
      {#each series as s (s.key)}
        {#each runs(s.points) as r, i (i)}
          {#if band}<path class="band {s.cls}" d={area(r)} />{/if}
          {#if r.length > 1}
            <path class="ln {s.cls}" d={line(r)} />
          {:else}
            <circle class="dot {s.cls}" cx={x(r[0].t)} cy={y(r[0].v)} r="4" />
          {/if}
        {/each}
      {/each}
      {#if hoverT !== null}
        <line class="cross" x1={x(hoverT)} x2={x(hoverT)} y1={M.t} y2={M.t + ph} />
        {#each hoverRows as h (h.s.key)}
          {#if h.p}<circle class="dot ring {h.s.cls}" cx={x(h.p.t)} cy={y(h.p.v)} r="4" />{/if}
        {/each}
      {/if}
    </svg>
    {#if !all.length}<p class="none muted">{empty}</p>{/if}
    {#if hoverT !== null}
      <div class="tip" style="left:{tipLeft}px">
        <div class="muted">{new Date(hoverT * 1000).toLocaleTimeString()}</div>
        {#each hoverRows as h (h.s.key)}
          <div class="trow"><i class="sw {h.s.cls}"></i>{h.s.label}
            <b class="num">{h.p ? `${fmt(h.p.v)} ${unit}` : '–'}</b>
            {#if h.p && band && h.p.lo !== undefined}<span class="muted num">({fmt(h.p.lo)} … {fmt(h.p.hi ?? h.p.v)})</span>{/if}
          </div>
        {/each}
      </div>
    {/if}
  </div>
</figure>

<style>
  .chart {
    margin: 0;
    --s1: #338ced;
    --s2: #e76624;
  }
  :global([data-theme='light']) .chart {
    --s1: #257de0;
    --s2: #f47230;
  }
  figcaption {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 14px;
    margin-bottom: 4px;
  }
  .title {
    font-weight: 600;
  }
  .legend {
    display: flex;
    gap: 12px;
    font-size: var(--fs-sm);
    color: var(--muted);
  }
  .key {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .sw {
    display: inline-block;
    width: 12px;
    height: 3px;
    border-radius: 2px;
  }
  .sw.s1 {
    background: var(--s1);
  }
  .sw.s2 {
    background: var(--s2);
  }
  .plot {
    position: relative;
    width: 100%;
  }
  svg {
    display: block;
    width: 100%;
    height: auto;
    touch-action: pan-y;
  }
  .grid {
    stroke: var(--line);
    stroke-width: 1;
    opacity: 0.6;
  }
  .ax {
    fill: var(--muted);
    font-size: 11px;
    font-variant-numeric: tabular-nums;
  }
  .unit {
    color: var(--muted);
    font-weight: 400;
    font-size: var(--fs-sm);
  }
  .ln {
    fill: none;
    stroke-width: 2;
    stroke-linejoin: round;
    stroke-linecap: round;
  }
  .ln.s1 {
    stroke: var(--s1);
  }
  .ln.s2 {
    stroke: var(--s2);
  }
  .band {
    opacity: 0.18;
  }
  .band.s1,
  .dot.s1 {
    fill: var(--s1);
  }
  .band.s2,
  .dot.s2 {
    fill: var(--s2);
  }
  .dot.ring {
    stroke: var(--panel);
    stroke-width: 2;
  }
  .cross {
    stroke: var(--muted);
    stroke-width: 1;
    stroke-dasharray: 3 3;
  }
  .none {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    margin: 0;
    font-size: var(--fs-sm);
    pointer-events: none;
  }
  .tip {
    position: absolute;
    top: 8px;
    min-width: 150px;
    padding: 6px 8px;
    background: var(--raised);
    border: 1px solid var(--line);
    border-radius: var(--r-md);
    font-size: var(--fs-sm);
    pointer-events: none;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.25);
  }
  .trow {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .trow b {
    margin-left: auto;
  }
</style>
