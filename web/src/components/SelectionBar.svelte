<script lang="ts">
  import Icon from './Icon.svelte';

  let {
    count,
    total,
    noun,
    busy = false,
    onall,
    onclear,
    ondelete,
  }: {
    count: number;
    total: number;
    noun: string;
    busy?: boolean;
    onall: () => void;
    onclear: () => void;
    ondelete: () => void;
  } = $props();
</script>

<div class="selbar" role="toolbar" aria-label="Selection">
  <span class="count"><strong class="num">{count}</strong> {noun}{count === 1 ? '' : 's'} selected</span>
  {#if count < total}
    <button class="ghost" onclick={onall}>Select all {total}</button>
  {/if}
  <button class="ghost" onclick={onclear}>Clear</button>
  <span class="spacer"></span>
  <button class="danger" onclick={ondelete} disabled={busy || count === 0}>
    <Icon name="trash" size={18} />{busy ? 'Deleting' : `Delete ${count}`}
  </button>
</div>

<style>
  .selbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--tx-bg);
    border-bottom: 1px solid var(--tx);
  }
  .count {
    font-size: var(--fs-md);
  }
  .spacer {
    flex: 1;
  }
</style>
