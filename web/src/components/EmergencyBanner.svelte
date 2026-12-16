<script lang="ts">
  import Icon from './Icon.svelte';
  import type { Emergency } from '../lib/types';
  import { app, can, chanName, emergencies, subscribers, toast } from '../lib/state.svelte';
  import { api } from '../lib/api';
  import { fmtAge, fmtTime } from '../lib/format';
  import { navigate } from '../lib/router.svelte';
  import { alarm, silenceAlarm } from '../lib/audio/engine.svelte';

  let { list }: { list: Emergency[] } = $props();
  let busy = $state<string | null>(null);

  async function act(e: Emergency, what: 'ack' | 'clear') {
    busy = e.id + what;
    try {
      const r = await api.post<Emergency>(`/api/emergencies/${e.id}/${what}`);
      emergencies.set(r.id, r);
      toast(what === 'ack' ? `Emergency from ${label(e)} acknowledged` : `Emergency from ${label(e)} cleared`, 'ok');
    } catch (err) {
      toast(`Could not ${what === 'ack' ? 'acknowledge' : 'clear'}: ${(err as Error).message}`, 'error');
    } finally {
      busy = null;
    }
  }

  function label(e: Emergency) {
    return e.callsign || subscribers.get(e.radio)?.callsign || String(e.radio);
  }

  const active = $derived(list.some((e) => e.state === 'active'));
</script>

<section class="banner" class:active aria-live="assertive" aria-label="Emergencies">
  {#each list as e (e.id)}
    {@const s = subscribers.get(e.radio)}
    <div class="row" class:acked={e.state === 'acked'}>
      <span class="flag"><Icon name="alert" size={20} /> {e.state === 'active' ? 'Emergency' : 'Acknowledged'}</span>
      <span class="who">
        <strong>{label(e)}</strong>
        <span class="num">{e.radio}</span>
        {#if s?.name}<span>{s.name}</span>{/if}
        {#if s?.unit}<span>{s.unit}</span>{/if}
      </span>
      <span class="meta">
        {e.kind === 'call' ? 'Emergency call' : 'Alarm'} on {chanName(e.channel)}, since {fmtTime(e.started)}
        ({fmtAge(e.started, app.now)})
        {#if e.state === 'acked' && e.ackedBy}, acknowledged by {e.ackedBy}{/if}
      </span>
      <span class="actions">
        {#if e.position || s?.position}
          <button onclick={() => navigate(`/map?focus=${e.radio}`)}><Icon name="pin" size={20} /> Show on map</button>
        {/if}
        {#if can('dispatcher')}
          {#if e.state === 'active'}
            <button class="ack" disabled={busy !== null} onclick={() => act(e, 'ack')}>
              <Icon name="check" size={20} /> Acknowledge
            </button>
          {/if}
          <button class="clear" disabled={busy !== null} onclick={() => act(e, 'clear')}>
            <Icon name="x" size={20} /> Clear
          </button>
        {/if}
      </span>
    </div>
  {/each}
  {#if active}
    <div class="sound">
      {#if alarm.blocked}
        <span>Alarm sound is blocked by the browser. Click anywhere to enable it.</span>
      {/if}
      <button class="small ghost" onclick={() => silenceAlarm(!alarm.silenced)} aria-pressed={alarm.silenced}>
        <Icon name={alarm.silenced ? 'belloff' : 'bell'} size={18} />
        {alarm.silenced ? 'Alarm sound off' : 'Silence alarm here'}
      </button>
    </div>
  {/if}
</section>

<style>
  .banner {
    grid-area: banner;
    position: sticky;
    top: 0;
    z-index: 1500;
    background: var(--emerg-deep);
    color: var(--emerg-text);
    border-bottom: 3px solid var(--emerg);
  }
  .banner.active {
    animation: pulse 1.1s ease-in-out infinite;
  }
  @keyframes pulse {
    0%,
    100% {
      background: var(--emerg-deep);
    }
    50% {
      background: var(--emerg);
    }
  }
  .row {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 8px 14px;
    flex-wrap: wrap;
  }
  .row + .row {
    border-top: 1px solid rgba(255, 255, 255, 0.25);
  }
  .row.acked {
    background: rgba(0, 0, 0, 0.25);
  }
  .flag {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-family: var(--font-din);
    font-size: var(--fs-lg);
    font-weight: 700;
  }
  .who {
    display: flex;
    gap: 8px;
    align-items: baseline;
    font-size: var(--fs-md);
  }
  .who strong {
    font-family: var(--font-din);
    font-size: var(--fs-xl);
  }
  .meta {
    flex: 1;
    font-size: var(--fs-sm);
    min-width: 200px;
  }
  .actions {
    display: flex;
    gap: 8px;
  }
  .actions button {
    background: rgba(0, 0, 0, 0.3);
    color: #fff;
    border-color: rgba(255, 255, 255, 0.6);
    min-height: 36px;
  }
  .actions button:hover:not(:disabled) {
    background: rgba(0, 0, 0, 0.5);
  }
  .actions .ack {
    background: #fff;
    color: #8c0a1f;
    border-color: #fff;
  }
  .actions .ack:hover:not(:disabled) {
    background: #ffe3e3;
  }
  .sound {
    display: flex;
    justify-content: flex-end;
    align-items: center;
    gap: 10px;
    padding: 0 14px 6px;
    font-size: var(--fs-xs);
  }
  .sound button {
    color: #fff;
  }
  :global(.banner :focus-visible) {
    outline-color: #fff !important;
  }
</style>
