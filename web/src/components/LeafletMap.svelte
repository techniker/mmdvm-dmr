<script lang="ts">
  import { onMount } from 'svelte';
  import type * as LType from 'leaflet';
  import type { MapPoint, Track } from '../lib/mapdata';

  let {
    points,
    track = [],
    focus = null,
    onpick,
    onfail,
  }: {
    points: MapPoint[];
    track?: Track;
    focus?: number | null;
    onpick?: (id: number) => void;
    onfail?: (why: 'tiles' | 'code') => void;
  } = $props();

  let el = $state<HTMLDivElement>();
  let L: typeof LType | null = $state(null);
  let map: LType.Map | null = null;
  let layer: LType.LayerGroup | null = null;
  let trackLayer: LType.Polyline | null = null;
  let fitted = false;
  let tileErrors = 0;

  onMount(() => {
    let disposed = false;
    void (async () => {
      try {
        const mod = await import('leaflet');
        await import('leaflet/dist/leaflet.css');
        if (disposed || !el) return;
        const Lm = (mod.default ?? mod) as typeof LType;
        map = Lm.map(el, { zoomControl: true, attributionControl: true, preferCanvas: true }).setView([51, 10], 6);
        const tiles = Lm.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
          maxZoom: 19,
          attribution: '© OpenStreetMap contributors',
        }).addTo(map);
        tiles.on('tileerror', () => {
          if (++tileErrors > 6) onfail?.('tiles');
        });
        tiles.on('tileload', () => (tileErrors = 0));
        layer = Lm.layerGroup().addTo(map);
        L = Lm;
      } catch {
        // The map code itself failed to load: usually a page opened before an
        // update asking for a chunk that no longer exists.
        onfail?.('code');
      }
    })();
    return () => {
      disposed = true;
      map?.remove();
      map = null;
    };
  });

  // Redraw markers whenever data changes.
  $effect(() => {
    const Lm = L;
    if (!Lm || !map || !layer) return;
    layer.clearLayers();
    for (const p of points) {
      if (p.emergency) {
        Lm.marker([p.lat, p.lon], {
          icon: Lm.divIcon({ className: 'emerg-marker', html: '<span></span>', iconSize: [34, 34] }),
          keyboard: false,
          interactive: false,
        }).addTo(layer);
      }
      const m = Lm.circleMarker([p.lat, p.lon], {
        radius: p.id === focus ? 9 : 7,
        weight: p.id === focus ? 3 : 1.5,
        color: p.id === focus ? '#ffffff' : '#0a141b',
        fillColor: p.emergency ? '#ff3b3b' : p.online ? '#4fc98b' : '#6a8191',
        fillOpacity: p.alpha,
        opacity: Math.max(p.alpha, 0.4),
      });
      const label = document.createElement('span'); // Leaflet reads strings as HTML
      label.textContent = p.label;
      m.bindTooltip(label, { permanent: true, direction: 'right', offset: [8, 0], className: 'radio-label', opacity: Math.max(p.alpha, 0.5) });
      m.on('click', () => onpick?.(p.id));
      m.addTo(layer);
    }
    if (!fitted && points.length) {
      fitted = true;
      map.fitBounds(Lm.latLngBounds(points.map((p) => [p.lat, p.lon] as [number, number])).pad(0.2), { maxZoom: 15 });
    }
  });

  $effect(() => {
    const Lm = L;
    if (!Lm || !map) return;
    trackLayer?.remove();
    trackLayer = null;
    if (track.length > 1) {
      trackLayer = Lm.polyline(
        track.map((p) => [p.lat, p.lon] as [number, number]),
        { color: '#45b8f5', weight: 3, opacity: 0.85 },
      ).addTo(map);
    }
  });

  $effect(() => {
    if (!map || focus === null) return;
    const p = points.find((x) => x.id === focus);
    if (p) map.setView([p.lat, p.lon], Math.max(map.getZoom(), 15), { animate: true });
  });
</script>

<div class="lmap" bind:this={el} role="application" aria-label="Map of radio positions"></div>

<style>
  .lmap {
    position: absolute;
    inset: 0;
    background: var(--bg-deep);
  }
  :global(.radio-label) {
    background: var(--panel);
    color: var(--text);
    border: 1px solid var(--line);
    font-weight: 600;
    font-size: 13px;
    padding: 1px 5px;
    box-shadow: none;
  }
  /* Finger-sized zoom buttons. */
  :global(.leaflet-touch .leaflet-bar a),
  :global(.leaflet-bar a) {
    width: 44px;
    height: 44px;
    line-height: 44px;
    font-size: 22px;
  }
  :global(.radio-label::before) {
    display: none;
  }
  :global(.emerg-marker span) {
    display: block;
    width: 34px;
    height: 34px;
    border-radius: 50%;
    border: 3px solid #ff3b3b;
    animation: emring 1s ease-out infinite;
  }
  @keyframes emring {
    from {
      transform: scale(0.6);
      opacity: 1;
    }
    to {
      transform: scale(1.5);
      opacity: 0;
    }
  }
  :global([data-theme='dark']) .lmap :global(.leaflet-tile-pane) {
    filter: brightness(0.75) contrast(1.1) saturate(0.6);
  }
</style>
