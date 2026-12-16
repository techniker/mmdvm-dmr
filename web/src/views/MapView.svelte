<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import LeafletMap from '../components/LeafletMap.svelte';
  import OfflinePlot from '../components/OfflinePlot.svelte';
  import type { Position } from '../lib/types';
  import { api, qs } from '../lib/api';
  import { app, subscribers, openEmergencies, radioLabel, tracks, toast } from '../lib/state.svelte';
  import { ageAlpha, tilesReachable, resetTileProbe, type MapPoint } from '../lib/mapdata';
  import { fmtAge, fmtCoord, fmtTime } from '../lib/format';
  import { route } from '../lib/router.svelte';

  let tiles = $state<'probing' | 'online' | 'offline'>('probing');
  let manualOffline = $state(false);
  let focus = $state<number | null>(null);
  let trackHours = $state(6);
  let showTrack = $state(true);

  let staleCode = $state(false);

  function probeTiles() {
    resetTileProbe();
    void tilesReachable().then((ok) => {
      if (tiles !== 'online' || !ok) tiles = ok ? 'online' : 'offline';
    });
  }
  probeTiles();

  function retryTiles() {
    if (staleCode) {
      location.reload();
      return;
    }
    tiles = 'probing';
    manualOffline = false;
    probeTiles();
  }

  function mapFailed(why: 'tiles' | 'code') {
    if (why === 'code') {
      staleCode = true;
      // Reload once to fetch the current build; a guard stops a reload loop.
      const key = 'dmr.mapReload';
      const last = Number(sessionStorage.getItem(key) ?? 0);
      if (Date.now() - last > 60_000) {
        sessionStorage.setItem(key, String(Date.now()));
        location.reload();
        return;
      }
    }
    tiles = 'offline';
  }

  // While offline, keep checking quietly so the map comes back on its own.
  $effect(() => {
    if (tiles !== 'offline' || staleCode) return;
    const t = setInterval(probeTiles, 30_000);
    const on = () => probeTiles();
    window.addEventListener('online', on);
    return () => {
      clearInterval(t);
      window.removeEventListener('online', on);
    };
  });

  $effect(() => {
    const f = Number(route.query.get('focus'));
    if (f) focus = f;
  });

  const emerg = $derived(openEmergencies());
  const points = $derived.by<MapPoint[]>(() => {
    const out: MapPoint[] = [];
    const now = app.now;
    for (const s of subscribers.values()) {
      const e = emerg.find((x) => x.radio === s.id);
      const pos = e?.position ?? s.position;
      if (!pos) continue;
      out.push({
        id: s.id,
        label: radioLabel(s.id),
        lat: pos.lat,
        lon: pos.lon,
        ts: pos.ts,
        online: s.online,
        emergency: !!e,
        alpha: e ? 1 : ageAlpha(pos.ts, now),
      });
    }
    // Emergencies from radios not in the directory.
    for (const e of emerg) {
      if (e.position && !out.some((p) => p.id === e.radio)) {
        out.push({ id: e.radio, label: e.callsign ?? String(e.radio), lat: e.position.lat, lon: e.position.lon, ts: e.position.ts, online: true, emergency: true, alpha: 1 });
      }
    }
    return out.sort((a, b) => Number(b.emergency) - Number(a.emergency) || b.ts.localeCompare(a.ts));
  });

  // Load the track of the focused radio.
  $effect(() => {
    const id = focus;
    const h = trackHours;
    if (!id) return;
    const since = new Date(Date.now() - h * 3600_000).toISOString();
    api
      .get<Position[]>(`/api/positions${qs({ id, since })}`)
      .then((l) => tracks.set(id, [...l].sort((a, b) => a.ts.localeCompare(b.ts))))
      .catch((e) => toast(`Track not available: ${(e as Error).message}`, 'warn'));
  });

  const track = $derived(focus && showTrack ? (tracks.get(focus) ?? []) : []);
  const useTiles = $derived(tiles === 'online' && !manualOffline);
  const focused = $derived(points.find((p) => p.id === focus));
</script>

<div class="mapview">
  <aside class="side panel" aria-label="Positions">
    <header>
      <h2>Positions</h2>
      <span class="muted num">{points.length}</span>
    </header>
    <div class="opts">
      <label><input type="checkbox" bind:checked={showTrack} /> Track of selected</label>
      <select bind:value={trackHours} aria-label="Track length">
        <option value={1}>1 h</option>
        <option value={6}>6 h</option>
        <option value={24}>24 h</option>
      </select>
    </div>
    <ul>
      {#each points as p (p.id)}
        <li>
          <button class="ghost" class:sel={p.id === focus} class:em={p.emergency} onclick={() => (focus = p.id)} style="--a:{p.alpha}">
            <i class="dot" class:on={p.online}></i>
            <span class="lbl">
              <strong>{p.label}</strong>
              {#if p.emergency}<span class="chip emerg">Emergency</span>{/if}
              <span class="muted num age">{fmtAge(p.ts, app.now)}</span>
            </span>
            <span class="num coord">{fmtCoord(p.lat, p.lon)}</span>
          </button>
        </li>
      {:else}
        <li class="empty">No radio has reported a position yet. Use Locate in the console to request one.</li>
      {/each}
    </ul>
  </aside>

  <section class="stage panel" aria-label="Map">
    <div class="toolbar">
      {#if tiles === 'probing'}
        <span class="muted">Checking map tile access</span>
      {:else if tiles === 'offline'}
        {#if staleCode}
          <span class="chip warn">The map was updated: reload the page to show tiles</span>
          <button class="small" onclick={retryTiles}><Icon name="refresh" size={18} /> Reload</button>
        {:else}
          <span class="chip warn">Map tiles not reachable: showing a plot without them</span>
          <button class="small" onclick={retryTiles}><Icon name="refresh" size={18} /> Retry tiles</button>
        {/if}
      {:else}
        <button class="small" aria-pressed={manualOffline} onclick={() => (manualOffline = !manualOffline)}>Plot without tiles</button>
      {/if}
      {#if focused}
        <span class="focus">
          <strong>{focused.label}</strong>
          <span class="num">{fmtCoord(focused.lat, focused.lon)}</span>
          <span class="muted">fix at {fmtTime(focused.ts)}, {track.length} track points</span>
          <button class="small ghost" onclick={() => (focus = null)} aria-label="Clear selection"><Icon name="x" size={18} /></button>
        </span>
      {/if}
    </div>
    <div class="canvas">
      {#if tiles === 'probing'}
        <div class="empty">Loading map</div>
      {:else if useTiles}
        <LeafletMap {points} {track} {focus} onpick={(id) => (focus = id)} onfail={mapFailed} />
      {:else}
        <OfflinePlot {points} {track} {focus} onpick={(id) => (focus = id)} />
      {/if}
    </div>
  </section>
</div>

<style>
  .mapview {
    display: grid;
    grid-template-columns: 300px minmax(0, 1fr);
    gap: var(--gap);
    padding: var(--gap);
    height: 100%;
    min-height: 480px;
  }
  .side {
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .opts {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 6px 12px;
    border-bottom: 1px solid var(--line-soft);
    font-size: var(--fs-xs);
  }
  .opts label {
    display: flex;
    gap: 5px;
    align-items: center;
    font-size: var(--fs-xs);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    overflow: auto;
    flex: 1;
  }
  li button {
    width: 100%;
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 2px 8px;
    text-align: left;
    padding: 7px 12px;
    border-radius: 0;
    border-bottom: 1px solid var(--line-soft);
    font-weight: 400;
    opacity: max(var(--a), 0.55);
  }
  li button.sel {
    background: var(--tx-bg);
    opacity: 1;
  }
  li button.em {
    opacity: 1;
    box-shadow: inset 4px 0 0 var(--emerg);
  }
  .lbl {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  .age {
    margin-left: auto;
    font-size: var(--fs-xs);
  }
  .coord {
    grid-column: 2;
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .stage {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow: hidden;
  }
  .toolbar {
    display: flex;
    gap: 10px;
    align-items: center;
    padding: 6px 10px;
    border-bottom: 1px solid var(--line-soft);
    min-height: 40px;
    font-size: var(--fs-sm);
    flex-wrap: wrap;
  }
  .focus {
    margin-left: auto;
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .canvas {
    position: relative;
    flex: 1;
    min-height: 360px;
  }
  @media (max-width: 900px) {
    .mapview {
      grid-template-columns: 1fr;
      grid-template-rows: 260px minmax(420px, 1fr);
      height: auto;
    }
  }
</style>
