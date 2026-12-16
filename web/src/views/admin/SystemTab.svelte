<script lang="ts">
  import { onDestroy } from 'svelte';
  import type { SystemStatus } from '../../lib/types';
  import { api } from '../../lib/api';
  import { app, toast } from '../../lib/state.svelte';
  import { fmtUptime } from '../../lib/format';

  let err = $state('');
  async function load() {
    try {
      app.system = await api.get<SystemStatus>('/api/system');
      err = '';
    } catch (e) {
      err = (e as Error).message;
    }
  }
  void load();
  const t = setInterval(load, 10_000);
  onDestroy(() => clearInterval(t));

  const s = $derived(app.system);
  const memPct = $derived(s ? (s.memUsedMb / Math.max(1, s.memTotalMb)) * 100 : 0);

  async function action(kind: 'reboot' | 'restart') {
    const msg =
      kind === 'reboot'
        ? 'Reboot the whole device now? Radio service and this page are down for about a minute.'
        : 'Restart the dispatch service now? Ongoing calls drop.';
    if (!confirm(msg)) return;
    try {
      await api.post(`/api/system/${kind}`);
      toast(kind === 'reboot' ? 'Rebooting. The page reconnects when the device is back.' : 'Restarting the service.', 'info', 8000);
    } catch (e) {
      toast(`Failed: ${(e as Error).message}`, 'error');
    }
  }

  function level(v: number, warn: number, bad: number) {
    return v >= bad ? 'bad' : v >= warn ? 'warn' : 'ok';
  }
</script>

{#if err && !s}
  <div class="empty">System status unavailable: {err}</div>
{:else if s}
  <div class="grid4">
    <div class="panel m">
      <span class="lab">CPU</span>
      <b class="num {level(s.cpuPct, 70, 90)}">{s.cpuPct.toFixed(0)} %</b>
      <span class="gauge"><i class={level(s.cpuPct, 70, 90)} style="width:{s.cpuPct}%"></i></span>
      <span class="muted num">load {s.load.map((l) => l.toFixed(2)).join(' ')}</span>
    </div>
    <div class="panel m">
      <span class="lab">Memory</span>
      <b class="num {level(memPct, 75, 90)}">{s.memUsedMb} / {s.memTotalMb} MB</b>
      <span class="gauge"><i class={level(memPct, 75, 90)} style="width:{memPct}%"></i></span>
    </div>
    {#if s.tempC !== undefined && s.tempC !== null}
      <div class="panel m">
        <span class="lab">SoC temperature</span>
        <b class="num {level(s.tempC, 70, 80)}">{s.tempC.toFixed(1)} °C</b>
        <span class="gauge"><i class={level(s.tempC, 70, 80)} style="width:{Math.min(100, s.tempC)}%"></i></span>
        <span class="muted">throttles at 80 °C</span>
      </div>
    {/if}
    <div class="panel m">
      <span class="lab">Free disk</span>
      <b class="num {s.diskFreeMb < 200 ? 'bad' : s.diskFreeMb < 1000 ? 'warn' : 'ok'}">{s.diskFreeMb >= 1024 ? `${(s.diskFreeMb / 1024).toFixed(1)} GB` : `${s.diskFreeMb} MB`}</b>
    </div>
    <div class="panel m">
      <span class="lab">Uptime</span>
      <b class="num">{fmtUptime(s.uptimeSec)}</b>
      <span class="muted">version {s.version}</span>
    </div>
  </div>
  <section class="panel actions">
    <header><h2>Power</h2></header>
    <div class="row">
      <button onclick={() => action('restart')}>Restart dispatch service</button>
      <button class="danger" onclick={() => action('reboot')}>Reboot device</button>
    </div>
  </section>
{:else}
  <div class="empty">Loading system status</div>
{/if}

<style>
  .grid4 {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: var(--gap);
  }
  .m {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .lab {
    color: var(--muted);
    font-size: var(--fs-sm);
  }
  .m b {
    font-size: var(--fs-xl);
    font-weight: 600;
  }
  .m .muted {
    font-size: var(--fs-xs);
  }
  b.ok {
    color: var(--text);
  }
  b.warn {
    color: var(--warn);
  }
  b.bad {
    color: var(--bad);
  }
  .gauge {
    height: 6px;
    background: var(--bg-deep);
    border-radius: 3px;
    overflow: hidden;
  }
  .gauge i {
    display: block;
    height: 100%;
    background: var(--ok);
  }
  .gauge i.warn {
    background: var(--warn);
  }
  .gauge i.bad {
    background: var(--bad);
  }
  .actions {
    margin-top: var(--gap);
  }
  .row {
    display: flex;
    gap: 10px;
    padding: 12px;
  }
</style>
