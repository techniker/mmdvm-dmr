<script lang="ts">
  import ChannelTile from '../components/ChannelTile.svelte';
  import { app, can, chanName, lists, peers, sortedChannels, radioLabel, subscribers } from '../lib/state.svelte';
  import { fmtDuration, fmtDateTime, fmtBer, berClass, fmtUptime, fmtAge, fmtMHz } from '../lib/format';

  const chans = $derived(sortedChannels());
  const busy = $derived(chans.filter((c) => c.state === 'rx' || c.state === 'tx').length);
  const isHub = $derived(app.info?.mode === 'hub');

  // Hotspots: from /api/peers when signed in, otherwise grouped from channels.
  const hotspots = $derived.by(() => {
    if (peers.size) return [...peers.values()].sort((a, b) => Number(b.online) - Number(a.online) || a.callsign.localeCompare(b.callsign));
    const by = new Map<string, { node: string; online: boolean; slots: number }>();
    for (const c of chans) {
      const h = by.get(c.node) ?? { node: c.node, online: false, slots: 0 };
      h.online ||= c.online;
      h.slots++;
      by.set(c.node, h);
    }
    return [...by.values()];
  });
  const online = $derived(
    peers.size ? [...peers.values()].filter((p) => p.online).length : (app.stats.peersOnline ?? hotspots.filter((h) => 'node' in h && h.online).length),
  );
</script>

<div class="view">
  <div class="stats" aria-label="Summary">
    <div class="stat"><b class="num">{busy}</b><span>of {chans.length} channels busy</span></div>
    <div class="stat"><b class="num">{app.stats.callsToday}</b><span>calls today</span></div>
    <div class="stat"><b class="num">{app.stats.activeRadios}</b><span>radios active</span></div>
    {#if isHub}
      <div class="stat"><b class="num">{online}</b><span>hotspots online</span></div>
    {/if}
    {#if app.uptimeSec}
      <div class="stat"><b class="num">{fmtUptime(app.uptimeSec)}</b><span>uptime</span></div>
    {/if}
    {#if !can('viewer')}
      <p class="public muted">Public view. <a href="#/login">Sign in</a> to listen, dispatch and see positions.</p>
    {/if}
  </div>

  <section aria-label="Channels" class="tiles">
    {#each chans as ch (ch.id)}
      <ChannelTile {ch} />
    {:else}
      <div class="empty panel">No channels reported yet. The modem or the hub link may still be starting.</div>
    {/each}
  </section>

  <div class="lower" class:hub={isHub}>
    <section class="panel">
      <header><h2>Last heard</h2></header>
      <div class="scroll">
        <table class="grid">
          <thead>
            <tr>
              <th>Time</th>
              <th>Radio</th>
              <th>Target</th>
              <th>Channel</th>
              <th>Duration</th>
              <th>BER</th>
            </tr>
          </thead>
          <tbody>
            {#each lists.lastHeard.slice(0, 25) as h (`${h.start}:${h.src}:${h.channel}`)}
              <tr>
                <td class="num">{fmtDateTime(h.start)}</td>
                <td>
                  <strong>{radioLabel(h.src, h.callsign)}</strong>
                  <span class="num muted">{h.src}</span>
                  {#if subscribers.get(h.src)?.name}<span class="muted"> {subscribers.get(h.src)?.name}</span>{/if}
                </td>
                <td>{h.dstName ?? (h.type === 'group' ? `TG ${h.dst}` : radioLabel(h.dst))}</td>
                <td class="muted">{chanName(h.channel)}</td>
                <td class="num">{fmtDuration(h.durationMs)}</td>
                <td class="num q-{berClass(h.ber)}">{fmtBer(h.ber)}</td>
              </tr>
            {:else}
              <tr><td colspan="6" class="empty">No calls heard yet.</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
    </section>

    {#if isHub}
      <section class="panel">
        <header><h2>Hotspots</h2><span class="muted num">{online} online</span></header>
        <ul class="hotspots">
          {#each hotspots as h ('id' in h ? h.id : h.node)}
            <li>
              <i class="dot" class:on={h.online}></i>
              {#if 'id' in h}
                <div>
                  <strong>{h.callsign}</strong> <span class="num muted">{h.id}</span>
                  <div class="muted small">
                    {h.online ? `up ${fmtAge(h.connectedSince, app.now)}` : `offline, last ping ${fmtAge(h.lastPing, app.now)} ago`}
                    {#if h.txFreq} · {fmtMHz(h.txFreq)}{/if}
                  </div>
                </div>
              {:else}
                <div>
                  <strong>{h.node}</strong>
                  <div class="muted small">{h.slots} slot{h.slots > 1 ? 's' : ''}, {h.online ? 'online' : 'offline'}</div>
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  </div>
</div>

<style>
  .stats {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 6px 28px;
    padding: 4px 2px;
  }
  .stat {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .stat b {
    font-size: var(--fs-xl);
    font-weight: 600;
  }
  .stat span {
    color: var(--muted);
    font-size: var(--fs-sm);
  }
  .public {
    margin: 0 0 0 auto;
    font-size: var(--fs-sm);
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(250px, 1fr));
    gap: var(--gap);
  }
  .lower {
    display: grid;
    gap: var(--gap);
    grid-template-columns: 1fr;
    min-height: 0;
  }
  .lower.hub {
    grid-template-columns: minmax(0, 1fr) 300px;
  }
  .lower .scroll {
    max-height: 520px;
  }
  .hotspots {
    list-style: none;
    margin: 0;
    padding: 4px 0;
  }
  .hotspots li {
    display: flex;
    gap: 10px;
    align-items: baseline;
    padding: 7px 12px;
    border-bottom: 1px solid var(--line-soft);
  }
  .small {
    font-size: var(--fs-xs);
  }
  @media (max-width: 1000px) {
    .lower.hub {
      grid-template-columns: 1fr;
    }
  }
</style>
