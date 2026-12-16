<script lang="ts">
  import { onDestroy } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import LiveChart, { type Series } from '../../components/LiveChart.svelte';
  import { api } from '../../lib/api';

  interface Sample {
    t: number;
    slot: 1 | 2;
    voice: number;
    data: number;
    lost: number;
    rssi?: number;
    rssiMin?: number;
    rssiMax?: number;
    ber?: number;
    direct: number;
    ms: number;
  }
  interface Live {
    now: number;
    online: boolean;
    firmware?: string;
    protocol?: number;
    slot1Firmware: boolean;
    warning?: string;
    mode: string;
    tx: boolean;
    carrier: boolean;
    lockout: boolean;
    bufferSpace: [number, number];
    queue: [number, number];
    faults: string[];
    lastStatus?: string;
    rxFrequency: number;
    txFrequency: number;
    rxOffset: number;
    txOffset: number;
    colorCode: number;
    duplex: boolean;
    slots: number[];
    txSync: string;
    radiosDirect: Record<string, boolean>;
    totals: Record<string, { voice: number; data: number; lost: number }>;
    countingSince?: string;
    noiseSyncs: number;
    samples: Sample[];
  }

  let live = $state<Live | null>(null);
  let err = $state('');
  let windowSec = $state(300);
  // Seconds keyed "t:slot"; the newest seconds are fetched again on every
  // poll because the current second is still filling.
  let samples = $state<Record<string, Sample>>({});
  let lastT = 0;

  async function poll() {
    try {
      const l = await api.get<Live>(`/api/modem/live?since=${lastT ? lastT - 3 : 0}`);
      const next = { ...samples };
      for (const s of l.samples) next[`${s.t}:${s.slot}`] = s;
      const cut = l.now - 600;
      for (const k of Object.keys(next)) if (next[k].t < cut) delete next[k];
      samples = next;
      lastT = l.now;
      live = l;
      err = '';
    } catch (e) {
      err = (e as Error).message;
    }
  }
  void poll();
  const timer = setInterval(poll, 1000);
  onDestroy(() => clearInterval(timer));

  const list = $derived(Object.values(samples).sort((a, b) => a.t - b.t || a.slot - b.slot));
  const t1 = $derived(live?.now ?? Math.floor(Date.now() / 1000));
  const t0 = $derived(t1 - windowSec);
  const slotsShown = $derived.by(() => {
    const set = new Set<number>(live?.slots ?? [2]);
    for (const s of list) if (s.t >= t0) set.add(s.slot);
    return [...set].sort();
  });
  function seriesOf(pick: (s: Sample) => { v: number; lo?: number; hi?: number } | null): Series[] {
    return slotsShown.map((slot) => ({
      key: String(slot),
      label: `TS${slot}${live && !live.slots.includes(slot) ? ' (not enabled)' : ''}`,
      cls: `s${slot}`,
      points: list
        .filter((s) => s.slot === slot && s.t >= t0)
        .map((s) => {
          const p = pick(s);
          return p ? { t: s.t, ...p } : null;
        })
        .filter((p) => p !== null),
    }));
  }
  const signal = $derived(seriesOf((s) => (s.rssi === undefined ? null : { v: s.rssi, lo: s.rssiMin, hi: s.rssiMax })));
  const errors = $derived(seriesOf((s) => (s.ber === undefined ? null : { v: s.ber })));
  const activity = $derived(seriesOf((s) => ({ v: s.voice + s.data })));
  const recent = $derived(list.filter((s) => s.t >= t0).slice(-15).reverse());

  function mhz(hz: number): string {
    return (hz / 1e6).toFixed(6).replace(/0{1,3}$/, '');
  }
  const hz = (v: number) => `${v > 0 ? '+' : ''}${v} Hz`;
  function age(iso?: string): string {
    if (!iso) return '–';
    const d = Math.max(0, Math.round((Date.now() - Date.parse(iso)) / 1000));
    return d < 2 ? 'just now' : `${d} s ago`;
  }
  const syncName = (s: Sample) => (s.direct && s.ms ? 'mixed' : s.direct ? 'direct' : s.ms ? 'MS' : '–');
</script>

{#if err && !live}
  <div class="empty">Modem status unavailable: {err}</div>
{:else if live}
  {#if live.warning}<p class="warnline"><Icon name="alert" size={18} /> {live.warning}</p>{/if}
  {#if live.faults.length}<p class="warnline bad"><Icon name="alert" size={18} /> Modem reports: {live.faults.join(', ')}</p>{/if}
  <div class="cards">
    <div class="panel m">
      <span class="lab">Modem</span>
      <b class:bad={!live.online}><i class="dot" class:on={live.online}></i>{live.online ? 'Online' : 'Offline'}</b>
      <span class="muted">mode {live.mode}{live.tx ? ' · transmitting' : ''}{live.carrier ? ' · carrier' : ''}{live.lockout ? ' · lockout' : ''}</span>
      <span class="muted">status {age(live.lastStatus)}</span>
    </div>
    <div class="panel m">
      <span class="lab">Frequency (live)</span>
      <b class="num">{mhz(live.rxFrequency)} MHz</b>
      <span class="muted num">RX offset {hz(live.rxOffset)} · TX {mhz(live.txFrequency)} MHz ({hz(live.txOffset)})</span>
      <span class="muted">colour code {live.colorCode}</span>
    </div>
    <div class="panel m">
      <span class="lab">Timeslots</span>
      <b>{live.duplex ? 'Duplex, TS1 + TS2' : live.slots.map((s) => `TS${s}`).join(' + ')}</b>
      <span class="muted">TX sync {live.txSync}{['1', '2'].filter((k) => live!.radiosDirect[k]).length ? ` · radios in direct mode on ${['1', '2'].filter((k) => live!.radiosDirect[k]).map((k) => `TS${k}`).join(', ')}` : ''}</span>
    </div>
    <div class="panel m">
      <span class="lab">TX buffer</span>
      <b class="num">{live.duplex ? `${live.bufferSpace[0]} / ${live.bufferSpace[1]}` : live.bufferSpace[1]} free</b>
      <span class="muted num">queued in the node: {live.duplex ? `${live.queue[0]} / ${live.queue[1]}` : live.queue[0] + live.queue[1]} bursts</span>
    </div>
    <div class="panel m wide">
      <span class="lab">Firmware</span>
      <b class="fw">{live.firmware ?? '–'}</b>
      <span class="muted">{live.slot1Firmware ? 'Receives direct-mode timeslot 1 and 2' : 'Receives direct-mode timeslot 2 only'} · protocol {live.protocol ?? '–'}</span>
    </div>
  </div>

  <section class="panel charts">
    <header class="chead">
      <h2>Reception</h2>
      <label class="win">Period
        <select bind:value={windowSec}>
          <option value={120}>2 minutes</option>
          <option value={300}>5 minutes</option>
          <option value={600}>10 minutes</option>
        </select>
      </label>
    </header>
    <p class="muted small note">
      The hat reports signal strength (RSSI) per burst, no signal-to-noise ratio. The bit error rate of the voice frames is the
      quality measure: below 1 % is very good, above 5 % audio breaks up, around 15 % nothing decodes.
    </p>
    <LiveChart title="Signal strength" unit="dBm" series={signal} {t0} {t1} band empty="No signal received in this period." />
    <LiveChart title="Bit error rate (voice)" unit="%" series={errors} {t0} {t1} min={0} floorMax={5} decimals={1} empty="No voice received in this period." />
    <LiveChart title="Bursts received per second" unit="/s" series={activity} {t0} {t1} min={0} floorMax={20} />
  </section>

  <section class="panel">
    <header class="chead"><h2>Recent seconds with traffic</h2></header>
    {#if recent.length}
      <div class="scroll">
        <table class="grid">
          <thead><tr><th>Time</th><th>Slot</th><th>Voice</th><th>Data</th><th>Signal (min … max)</th><th>BER</th><th>Sync</th><th>Sync lost</th></tr></thead>
          <tbody>
            {#each recent as s (`${s.t}:${s.slot}`)}
              <tr>
                <td class="num">{new Date(s.t * 1000).toLocaleTimeString()}</td>
                <td><i class="sw s{s.slot}"></i>TS{s.slot}</td>
                <td class="num">{s.voice}</td>
                <td class="num">{s.data}</td>
                <td class="num">{s.rssi === undefined ? '–' : `${s.rssi.toFixed(0)} dBm (${s.rssiMin?.toFixed(0)} … ${s.rssiMax?.toFixed(0)})`}</td>
                <td class="num">{s.ber === undefined ? '–' : `${s.ber.toFixed(2)} %`}</td>
                <td>{syncName(s)}</td>
                <td class="num">{s.lost || ''}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="muted small pad">Nothing received in this period.</p>
    {/if}
    <p class="muted small pad">
      Since {live.countingSince ? new Date(live.countingSince).toLocaleString() : 'start'}:
      {#each Object.entries(live.totals) as [slot, t] (slot)}
        <span class="tot">TS{slot}: {t.voice} voice, {t.data} data bursts, {t.lost} lost syncs</span>
      {/each}
      <span class="tot" title="Voice sync matched on noise for a moment; the hat then passes 13 frames of noise. Dropped, not shown as calls.">{live.noiseSyncs} false syncs on noise dropped</span>
    </p>
  </section>
{:else}
  <div class="empty">Loading modem status</div>
{/if}

<style>
  .cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: var(--gap);
    margin-bottom: var(--gap);
  }
  .m {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .m.wide {
    grid-column: span 2;
  }
  @media (max-width: 560px) {
    .m.wide {
      grid-column: auto;
    }
  }
  .lab {
    color: var(--muted);
    font-size: var(--fs-sm);
  }
  .m b {
    font-size: var(--fs-lg);
    font-weight: 600;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .m b.fw {
    font-size: var(--fs-md, 1rem);
    overflow-wrap: anywhere;
  }
  .m b.bad {
    color: var(--bad);
  }
  .m .muted {
    font-size: var(--fs-xs);
  }
  .dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--bad);
  }
  .dot.on {
    background: var(--ok);
  }
  .charts {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 18px;
    margin-bottom: var(--gap);
  }
  .chead {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .chead h2 {
    margin: 0;
    font-size: var(--fs-lg);
  }
  section > .chead {
    padding: 12px 14px 0;
  }
  .charts > .chead {
    padding: 0;
  }
  .win {
    margin-left: auto;
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: var(--fs-sm);
  }
  .note {
    margin: -8px 0 0;
  }
  .scroll {
    overflow-x: auto;
    padding: 8px 14px;
  }
  .pad {
    padding: 0 14px 12px;
    margin: 0;
  }
  .tot {
    margin-right: 14px;
  }
  .sw {
    display: inline-block;
    width: 10px;
    height: 10px;
    border-radius: 2px;
    margin-right: 6px;
    vertical-align: -1px;
    --s1: #338ced;
    --s2: #e76624;
  }
  :global([data-theme='light']) .sw {
    --s1: #257de0;
    --s2: #f47230;
  }
  .sw.s1 {
    background: var(--s1);
  }
  .sw.s2 {
    background: var(--s2);
  }
  .warnline {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--warn);
    margin: 0 0 var(--gap);
  }
  .warnline.bad {
    color: var(--bad);
  }
</style>
