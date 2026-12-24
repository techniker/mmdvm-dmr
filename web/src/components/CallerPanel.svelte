<script lang="ts">
  import Icon from './Icon.svelte';
  import RadioActions from './RadioActions.svelte';
  import { app, channels, lists, subscribers, radioLabel, tgName } from '../lib/state.svelte';
  import { fmtDuration, fmtBer, fmtRssi, berClass, rssiClass, fmtAge, fmtCoord, fmtTime, ageMs } from '../lib/format';
  import { navigate } from '../lib/router.svelte';

  // selected: a radio picked by the operator; it stays, whoever calls meanwhile.
  let {
    channelId,
    selected,
    onmessage,
    onclose,
  }: { channelId: string; selected?: number; onmessage?: (id: number) => void; onclose?: () => void } = $props();

  const picked = $derived(selected !== undefined);
  const talking = $derived(picked ? [...channels.values()].find((c) => c.state !== 'idle' && c.call?.src === selected) : undefined);
  const recent = $derived(lists.lastHeard.find((h) => h.origin !== 'dispatcher' && (picked ? h.src === selected : h.channel === channelId)));
  const ch = $derived(picked ? talking : channels.get(channelId));
  const live = $derived(ch?.call && ch.state !== 'idle' ? ch.call : undefined);
  const full = $derived(picked && !ch ? undefined : lists.liveCalls[ch?.id ?? channelId]);
  const radio = $derived(selected ?? live?.src ?? recent?.src);
  const sub = $derived(radio !== undefined ? subscribers.get(radio) : undefined);
  const pos = $derived(sub?.position ?? (full?.position ? { ...full.position, id: radio ?? 0, source: 'embedded' as const } : undefined));
  // On a small screen the panel may be scrolled out of sight when a radio is picked.
  let panel = $state<HTMLElement>();
  $effect(() => {
    if (picked && selected) panel?.scrollIntoView({ block: 'start' });
  });
  const posAge = $derived(pos ? ageMs(pos.ts, app.now) : Infinity);
</script>

<section bind:this={panel} class="caller panel" aria-label={picked ? 'Selected radio' : 'Current caller'} class:live={!!live} class:emergency={live?.emergency}>
  <header>
    <div class="what">
      <span class="lbl">{#if picked}Selected radio{live ? `, talking now on ${ch?.name ?? '–'}` : ''}{:else}{live ? (ch?.state === 'tx' ? 'Dispatcher on air' : 'Talking now') : 'Last caller'} on {ch?.name ?? '–'}{/if}</span>
      {#if radio !== undefined}
        <div class="id">
          <strong>{radioLabel(radio, sub?.callsign ?? live?.srcCallsign ?? recent?.callsign)}</strong>
          {#if radioLabel(radio, sub?.callsign ?? live?.srcCallsign ?? recent?.callsign) !== String(radio)}<span class="num">{radio}</span>{/if}
          {#if sub}<span class="presence"><i class="dot" class:on={sub.online}></i>{sub.online ? 'registered' : 'not registered'}</span>{/if}
        </div>
      {/if}
    </div>
    {#if live}<span class="chip {ch?.state === 'tx' ? 'tx' : 'rx'}">{ch?.state === 'tx' ? 'TX' : 'RX'} {fmtDuration(app.now - Date.parse(live.start))}</span>{/if}
    {#if live?.emergency}<span class="chip emerg">Emergency</span>{/if}
    {#if picked}<button class="small ghost" onclick={() => onclose?.()} title="Go back to the last caller"><Icon name="x" size={18} />Show last caller</button>{/if}
  </header>
  {#if radio !== undefined}
    <div class="body">
      <dl>
        <!-- Only facts that are known, to keep the box short. -->
        {#if sub?.name ?? full?.srcName}<div><dt>Name</dt><dd>{sub?.name ?? full?.srcName}</dd></div>{/if}
        {#if sub?.unit}<div><dt>Unit</dt><dd>{sub.unit}</dd></div>{/if}
        {#if live?.talkerAlias ?? full?.talkerAlias}<div><dt>Talker alias</dt><dd>{live?.talkerAlias ?? full?.talkerAlias}</dd></div>{/if}
        <div>
          <dt>Target</dt>
          <dd>
            {#if live}{live.type === 'group' ? tgName(live.dst) : `Private ${radioLabel(live.dst)}`}
            {:else if recent}{recent.dstName ?? (recent.type === 'group' ? tgName(recent.dst) : radioLabel(recent.dst))}{:else}–{/if}
          </dd>
        </div>
        <div><dt>BER</dt><dd class="num q-{berClass(live ? ch?.ber : recent?.ber)}">{fmtBer(live ? ch?.ber : recent?.ber)}</dd></div>
        {#if live && ch?.rssi !== undefined}<div><dt>RSSI</dt><dd class="num q-{rssiClass(ch?.rssi)}">{fmtRssi(ch?.rssi)}</dd></div>{/if}
        {#if pos}
        <div class="wide">
          <dt>Last position</dt>
          <dd>
            {#if pos}
              <span class="num">{fmtCoord(pos.lat, pos.lon)}</span>
              <span class="age" class:stale={posAge > 15 * 60_000}>{fmtAge(pos.ts, app.now)} old ({fmtTime(pos.ts)})</span>
              <button class="small ghost" onclick={() => navigate(`/map?focus=${radio}`)}><Icon name="pin" size={18} />Map</button>
            {/if}
          </dd>
        </div>
        {/if}
        {#if sub?.battery}
        <div>
          <dt>Battery</dt>
          <dd class="num">
            {#if sub?.battery}
              <Icon name="battery" size={18} />
              {sub.battery.percent !== undefined ? `${sub.battery.percent} %` : ''}
              {sub.battery.voltage !== undefined ? `${sub.battery.voltage.toFixed(2)} V` : ''}
              {sub.battery.status && sub.battery.status !== 'ok' ? sub.battery.status : ''}
            {/if}
          </dd>
        </div>
        {/if}
        <div><dt>Last call</dt><dd class="num">{recent ? `${fmtTime(recent.start)}, ${fmtDuration(recent.durationMs)}` : '–'}</dd></div>
      </dl>
      <!-- Our own transmission: there is no radio to act on. -->
      {#if picked || !live || ch?.state !== 'tx'}<RadioActions {radio} {onmessage} />{/if}
    </div>
  {:else}
    <div class="empty">No calls on this channel yet. Caller details appear here when a radio keys up.</div>
  {/if}
</section>

<style>
  .caller.live {
    border-color: var(--rx);
  }
  .caller.emergency {
    border-color: var(--emerg);
    box-shadow: 0 0 0 2px var(--emerg);
  }
  .body {
    padding: 8px 14px 10px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  header {
    min-height: 0 !important;
    padding: 8px 14px !important;
  }
  .what {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .lbl {
    font-size: var(--fs-sm);
    color: var(--muted);
    font-weight: 600;
  }
  .id {
    display: flex;
    align-items: baseline;
    gap: 10px;
    flex-wrap: wrap;
  }
  .id strong {
    font-family: var(--font-din);
    font-size: 2.2rem;
    line-height: 1;
  }
  .id .num {
    font-size: var(--fs-lg);
    color: var(--muted);
  }
  .presence {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: var(--fs-sm);
    color: var(--muted);
  }
  dl {
    margin: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(130px, 1fr));
    gap: 6px 16px;
  }
  dl .wide {
    grid-column: span 2;
  }
  dt {
    font-size: var(--fs-sm);
    color: var(--muted);
  }
  dd {
    margin: 0;
    font-size: var(--fs-md);
    font-weight: 600;
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .age {
    font-weight: 400;
    color: var(--muted);
  }
  .age.stale {
    color: var(--warn);
  }

</style>
