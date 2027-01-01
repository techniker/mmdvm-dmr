<script lang="ts">
  // Deletes every recording. Guarded: the word has to be typed.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { toast } from '../lib/state.svelte';

  let { onclose, ondone }: { onclose: () => void; ondone: () => void } = $props();

  let dialog: HTMLDialogElement;
  let count = $state<{ calls: number; recordings: number } | null>(null);
  let failed = $state('');
  let keepCalls = $state(true);
  let word = $state('');
  let busy = $state(false);
  const n = $derived(count ? (keepCalls ? count.recordings : count.calls) : 0);
  const ready = $derived(n > 0 && word.trim() === 'DELETE' && !busy);

  onMount(() => {
    dialog.showModal();
    api.get<{ calls: number; recordings: number }>('/api/calls/count').then(
      (c) => (count = c),
      (e) => (failed = (e as Error).message),
    );
  });

  async function run(ev: Event) {
    ev.preventDefault();
    if (!ready) return;
    busy = true;
    try {
      const r = await api.post<{ deleted: number }>('/api/calls/delete-all', { confirm: 'DELETE', keepCalls });
      toast(`${r.deleted} ${keepCalls ? 'recording' : 'call'}${r.deleted === 1 ? '' : 's'} deleted`, 'ok');
      ondone();
      dialog.close();
    } catch (e) {
      toast(`Not everything was deleted: ${(e as Error).message}`, 'error');
      busy = false;
      ondone(); // some may be gone
    }
  }
</script>

<dialog bind:this={dialog} {onclose} oncancel={(e) => busy && e.preventDefault()} aria-labelledby="delall">
  <form onsubmit={run}>
    <h2 id="delall">Delete all recordings</h2>
    {#if failed}
      <p class="warn">Could not count the recordings: {failed}</p>
    {:else}
      <label class="opt"><input type="radio" name="what" checked={keepCalls} onchange={() => (keepCalls = true)} />
        <span>Recordings only{count ? ` (${count.recordings})` : ''}<small>The call list stays, with tags and notes.</small></span></label>
      <label class="opt"><input type="radio" name="what" checked={!keepCalls} onchange={() => (keepCalls = false)} />
        <span>Recordings and the whole call list{count ? ` (${count.calls})` : ''}<small>Tags and notes are lost too.</small></span></label>
      <p>This covers all calls, not only the ones shown or filtered. It cannot be undone. Calls in progress are kept.</p>
      {#if count && !n}<p class="muted">There is nothing to delete.</p>{/if}
      <label class="field"><span>Type DELETE to confirm</span>
        <input bind:value={word} autocomplete="off" autocapitalize="characters" spellcheck="false" disabled={busy} /></label>
    {/if}
    <div class="actions">
      <button type="button" onclick={() => dialog.close()} disabled={busy}>Cancel</button>
      <button type="submit" class="danger" disabled={!ready}><Icon name="trash" size={18} />
        {busy ? 'Deleting' : `Delete ${n} ${keepCalls ? 'recording' : 'call'}${n === 1 ? '' : 's'}`}</button>
    </div>
  </form>
</dialog>

<style>
  dialog {
    width: min(480px, calc(100vw - 24px));
    padding: 18px;
    color: inherit;
    background: var(--panel);
    border: 1px solid var(--line);
    border-radius: var(--r-md);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.6);
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  h2,
  p {
    margin: 0;
  }
  .opt {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    cursor: pointer;
  }
  .opt span {
    display: flex;
    flex-direction: column;
  }
  small {
    color: var(--muted);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
