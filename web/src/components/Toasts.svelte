<script lang="ts">
  import { toasts } from '../lib/state.svelte';
</script>

<div class="toasts" role="status" aria-live="polite">
  {#each toasts as t (t.id)}
    <div class="toast {t.kind}">{t.text}</div>
  {/each}
</div>

<style>
  .toasts {
    position: fixed;
    right: 16px;
    bottom: 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    z-index: 2000;
    pointer-events: none;
  }
  .toast {
    background: var(--raised);
    border: 1px solid var(--line);
    border-left: 4px solid var(--tx);
    border-radius: var(--r-md);
    padding: 10px 14px;
    font-size: var(--fs-sm);
    box-shadow: var(--shadow);
    max-width: 380px;
  }
  .toast.ok {
    border-left-color: var(--ok);
  }
  .toast.warn {
    border-left-color: var(--warn);
  }
  .toast.error {
    border-left-color: var(--bad);
  }
</style>
