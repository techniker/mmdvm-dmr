<script lang="ts">
  import { app, peers } from '../../lib/state.svelte';
  import { fmtAge, fmtMHz } from '../../lib/format';
  const list = $derived([...peers.values()].sort((a, b) => Number(b.online) - Number(a.online) || a.id - b.id));
</script>

<section class="panel">
  <header><h2>Connected hotspots</h2><span class="muted num">{list.filter((p) => p.online).length} of {list.length} online</span></header>
  <div class="scroll">
    <table class="grid">
      <thead>
        <tr><th></th><th>ID</th><th>Callsign</th><th>Address</th><th>Connected</th><th>RX / TX</th><th>Slots</th><th>Software</th><th>Last ping</th></tr>
      </thead>
      <tbody>
        {#each list as p (p.id)}
          <tr>
            <td><i class="dot" class:on={p.online}></i></td>
            <td class="num">{p.id}</td>
            <td><strong>{p.callsign}</strong></td>
            <td class="num muted">{p.address}</td>
            <td class="num">{p.online && p.connectedSince ? fmtAge(p.connectedSince, app.now) : '–'}</td>
            <td class="num">{fmtMHz(p.rxFreq)} / {fmtMHz(p.txFreq)}</td>
            <td class="num">{p.slots ?? '–'}</td>
            <td class="muted">{p.software ?? ''}</td>
            <td class="num">{p.lastPing ? `${fmtAge(p.lastPing, app.now)} ago` : '–'}</td>
          </tr>
        {:else}
          <tr><td colspan="9" class="empty">No hotspot has connected yet. Add allowed hotspots under Settings.</td></tr>
        {/each}
      </tbody>
    </table>
  </div>
</section>
