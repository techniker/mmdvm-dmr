<script lang="ts">
  // Hotspot: connects to a hub with the code shown there.
  import { api } from '../lib/api';
  import { toast } from '../lib/state.svelte';

  let { onPaired }: { onPaired: (uplink: Record<string, unknown>) => void } = $props();

  let address = $state('');
  let code = $state('');
  let busy = $state(false);
  let error = $state('');

  async function pair() {
    if (busy || !address.trim() || !code.trim()) return;
    busy = true;
    error = '';
    try {
      const r = await api.post<{ hub: string; uplink: Record<string, unknown> }>('/api/uplink/pair', { address: address.trim(), code: code.trim() });
      code = '';
      toast(`Paired with ${r.hub || address}. The hotspot is connecting.`, 'ok');
      onPaired(r.uplink);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  function enter(ev: KeyboardEvent) {
    if (ev.key !== 'Enter') return;
    ev.preventDefault();
    void pair();
  }
</script>

<div>
  <h3>Pair with a hub</h3>
  <p class="muted">On the hub, choose <b>Settings → Homebrew master → Pair a hotspot</b> and enter the code here. This fills in the settings above.</p>
  <div class="row">
    <label class="field"><span>Web address of the hub</span>
      <input bind:value={address} onkeydown={enter} placeholder="hub.example.org" autocapitalize="none" autocomplete="off" spellcheck="false" disabled={busy} /></label>
    <label class="field"><span>Code</span>
      <input bind:value={code} onkeydown={enter} placeholder="XXXX-XXXX" autocapitalize="characters" autocomplete="off" spellcheck="false" maxlength="12" disabled={busy} /></label>
    <button class="small" type="button" onclick={pair} disabled={busy || !address.trim() || !code.trim()}>{busy ? 'Pairing' : 'Pair'}</button>
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</div>

<style>
  h3 {
    margin: 0 0 4px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 10px;
  }
  .field {
    flex: 1 1 180px;
  }
  p {
    margin: 0;
  }
  .error {
    color: var(--bad);
    font-weight: 600;
    margin-top: 8px;
  }
</style>
