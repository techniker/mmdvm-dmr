<script lang="ts">
  // Hub: shows a code with which a hotspot connects itself.
  import { onDestroy } from 'svelte';
  import { api } from '../lib/api';
  import { toast } from '../lib/state.svelte';

  let { onPaired }: { onPaired: (id: number) => void } = $props();

  interface Status {
    code?: string;
    expires?: string;
    paired?: { id: number; name: string };
  }
  let offer = $state<Status | null>(null);
  let busy = $state(false);
  let now = $state(Date.now());
  const left = $derived(offer?.expires ? Math.max(0, Math.round((Date.parse(offer.expires) - now) / 1000)) : 0);

  async function start() {
    busy = true;
    try {
      offer = await api.post<Status>('/api/pairing');
      now = Date.now();
    } catch (e) {
      toast(`No pairing code: ${(e as Error).message}`, 'error');
    } finally {
      busy = false;
    }
  }

  async function cancel() {
    offer = null;
    await api.del('/api/pairing').catch(() => {});
  }

  let asking = false;
  const timer = setInterval(async () => {
    now = Date.now();
    const code = offer?.code;
    if (!code || asking) return;
    asking = true;
    try {
      const s = await api.get<Status>('/api/pairing');
      if (offer?.code !== code) return; // cancelled or replaced meanwhile
      if (s.paired) {
        offer = null;
        toast(`${s.paired.name || s.paired.id} is paired`, 'ok');
        onPaired(s.paired.id);
      } else if (s.code !== code) {
        offer = null;
        toast('The pairing code is no longer valid', 'warn');
      }
    } catch {
      /* next try in two seconds */
    } finally {
      asking = false;
    }
  }, 2000);
  onDestroy(() => clearInterval(timer));
</script>

{#if offer?.code}
  <div class="offer" role="status">
    <strong class="code">{offer.code}</strong>
    <p>
      On the hotspot, open <b>Settings → Hub uplink</b> and enter <b>{location.host}</b> and this code.
      It works once. Time left: {Math.floor(left / 60)}:{String(left % 60).padStart(2, '0')}
    </p>
    <button class="small" type="button" onclick={cancel}>Cancel</button>
  </div>
{:else}
  <button class="small" type="button" onclick={start} disabled={busy}>Pair a hotspot</button>
{/if}

<style>
  .offer {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px 16px;
    padding: 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-md);
  }
  .code {
    font-family: var(--mono, monospace);
    font-size: 1.6rem;
    letter-spacing: 0.06em;
    user-select: all;
  }
  p {
    margin: 0;
    flex: 1 1 240px;
  }
</style>
