<script lang="ts">
  import { onDestroy } from 'svelte';
  import { api } from '../../lib/api';

  let lines = $state<string[]>([]);
  let count = $state(200);
  let filter = $state('');
  let follow = $state(true);
  let err = $state('');
  let box = $state<HTMLElement>();

  async function load() {
    try {
      lines = await api.get<string[]>(`/api/log?lines=${count}`);
      err = '';
      if (follow && box) requestAnimationFrame(() => box && (box.scrollTop = box.scrollHeight));
    } catch (e) {
      err = (e as Error).message;
    }
  }
  void load();
  const t = setInterval(() => follow && load(), 5000);
  onDestroy(() => clearInterval(t));

  const shown = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    return q ? lines.filter((l) => l.toLowerCase().includes(q)) : lines;
  });
  function cls(l: string) {
    if (/\b(error|err|fatal|panic)\b/i.test(l)) return 'e';
    if (/\b(warn|warning)\b/i.test(l)) return 'w';
    if (/\bemergency\b/i.test(l)) return 'x';
    return '';
  }
</script>

<section class="panel log">
  <header>
    <h2>Log</h2>
    <input type="search" bind:value={filter} placeholder="Filter lines" aria-label="Filter log lines" />
    <select bind:value={count} onchange={load} aria-label="Number of lines">
      <option value={100}>100 lines</option>
      <option value={200}>200 lines</option>
      <option value={500}>500 lines</option>
      <option value={2000}>2000 lines</option>
    </select>
    <label class="f"><input type="checkbox" bind:checked={follow} /> Follow</label>
    <button class="small" onclick={load}>Refresh</button>
  </header>
  {#if err}<p class="err">Log unavailable: {err}</p>{/if}
  <!-- Scrollable region: focusable so keyboard users can scroll it. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <pre bind:this={box} tabindex="0" aria-label="Log output">{#each shown as l, i (i)}<span class={cls(l)}>{l}</span>
{/each}</pre>
</section>

<style>
  .log {
    display: flex;
    flex-direction: column;
    height: calc(100vh - 190px);
    min-height: 360px;
  }
  .f {
    display: flex;
    gap: 5px;
    align-items: center;
    font-size: var(--fs-xs);
  }
  pre {
    flex: 1;
    margin: 0;
    overflow: auto;
    padding: 10px 12px;
    font-family: ui-monospace, 'SF Mono', Menlo, Consolas, monospace;
    font-size: 13px;
    line-height: 1.5;
    background: var(--bg-deep);
    border-radius: 0 0 var(--r-md) var(--r-md);
  }
  .e {
    color: var(--bad);
  }
  .w {
    color: var(--warn);
  }
  .x {
    color: var(--emerg);
    font-weight: 700;
  }
  .err {
    color: var(--bad);
    padding: 0 12px;
  }
</style>
