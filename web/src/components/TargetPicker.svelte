<script lang="ts">
  // Talkgroup from the list, any other talkgroup, or a single radio.
  import { lists } from '../lib/state.svelte';

  let { group = $bindable(), dst = $bindable() }: { group: boolean; dst: number } = $props();

  let other = $state(false); // entering an ID that is not in the list
  const listed = $derived(lists.talkgroups.some((t) => t.id === dst));

  function pick(e: Event) {
    const v = (e.currentTarget as HTMLSelectElement).value;
    other = v === 'other';
    if (!other) dst = Number(v);
  }
</script>

<div class="seg" role="group" aria-label="Call type">
  <button class:on={group} aria-pressed={group} onclick={() => (group = true)}>Talkgroup</button>
  <button class:on={!group} aria-pressed={!group} onclick={() => (group = false)}>Private</button>
</div>
{#if group && lists.talkgroups.length}
  <label>Talkgroup
    <select value={other ? 'other' : String(dst || '')} onchange={pick}>
      {#if !dst && !other}<option value="">Choose</option>{/if}
      {#each lists.talkgroups as t (t.id)}<option value={String(t.id)}>{t.name || 'TG'} ({t.id})</option>{/each}
      {#if dst && !listed && !other}<option value={String(dst)}>TG {dst} (not in the list)</option>{/if}
      <option value="other">Other ID</option>
    </select>
  </label>
{/if}
{#if !group || other || !lists.talkgroups.length}
  <label>{group ? 'Talkgroup' : 'Radio'} ID
    <input type="number" min="1" max="16777215" bind:value={dst} />
  </label>
{/if}

<style>
  .seg { display: flex; }
  .seg button { border-radius: 0; }
  .seg button:first-child { border-radius: var(--r-md) 0 0 var(--r-md); }
  .seg button:last-child { border-radius: 0 var(--r-md) var(--r-md) 0; border-left: none; }
  .seg button.on { background: var(--tx-bg); color: var(--tx); border-color: var(--tx); }
  label { display: flex; flex-direction: column; gap: 4px; font-size: var(--fs-sm); }
  input {
    width: 130px;
  }
</style>
