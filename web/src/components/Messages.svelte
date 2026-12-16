<script lang="ts">
  import Icon from './Icon.svelte';
  import type { Message } from '../lib/types';
  import { api } from '../lib/api';
  import { app, can, messages, radioLabel, tgName, toast, subscribers } from '../lib/state.svelte';
  import { fmtAge, fmtTime } from '../lib/format';

  let { thread = $bindable(null) }: { thread: { peer: number; group: boolean } | null } = $props();

  interface Thread {
    key: string;
    peer: number;
    group: boolean;
    last: Message;
    unread: number;
    failed: number;
  }

  const MAX = 140;
  let text = $state('');
  let sending = $state(false);
  let newTarget = $state<number | null>(null);
  let newGroup = $state(false);
  let seen = $state<Record<string, string>>({});
  let listEl = $state<HTMLElement>();

  function keyOf(m: Message) {
    const peer = m.group ? m.dst : m.direction === 'out' ? m.dst : m.src;
    return { key: `${m.group ? 'g' : 'r'}:${peer}`, peer };
  }

  const threads = $derived.by(() => {
    const map = new Map<string, Thread>();
    for (const m of messages.values()) {
      const { key, peer } = keyOf(m);
      let t = map.get(key);
      if (!t) {
        t = { key, peer, group: m.group, last: m, unread: 0, failed: 0 };
        map.set(key, t);
      }
      if (m.ts > t.last.ts) t.last = m;
      if (m.direction === 'in' && m.ts > (seen[key] ?? '')) t.unread++;
      if (m.state === 'failed') t.failed++;
    }
    return [...map.values()].sort((a, b) => b.last.ts.localeCompare(a.last.ts));
  });

  const curKey = $derived(thread ? `${thread.group ? 'g' : 'r'}:${thread.peer}` : '');
  const conv = $derived(
    thread ? [...messages.values()].filter((m) => keyOf(m).key === curKey).sort((a, b) => a.ts.localeCompare(b.ts)) : [],
  );

  // Fetch full history when a thread opens; mark as read.
  $effect(() => {
    const t = thread;
    if (!t) return;
    void api
      .get<Message[]>(`/api/messages?peer=${t.peer}&group=${t.group}&limit=100`)
      .then((l) => l.forEach((m) => messages.set(m.id, m)))
      .catch(() => {});
  });
  $effect(() => {
    if (curKey && conv.length) seen[curKey] = conv[conv.length - 1].ts;
  });
  $effect(() => {
    void conv.length;
    if (listEl) requestAnimationFrame(() => listEl && (listEl.scrollTop = listEl.scrollHeight));
  });

  async function send(ev?: Event) {
    ev?.preventDefault();
    if (!thread || !text.trim()) return;
    sending = true;
    try {
      const m = await api.post<Message>('/api/messages', { dst: thread.peer, group: thread.group, text: text.trim() });
      messages.set(m.id, m);
      text = '';
    } catch (e) {
      toast(`Message not sent: ${(e as Error).message}`, 'error');
    } finally {
      sending = false;
    }
  }

  async function deleteThread(t: { peer: number; group: boolean }) {
    if (!confirm(`Delete the whole conversation with ${name(t)}? This cannot be undone.`)) return;
    try {
      const r = await api.post<{ deleted: number }>('/api/messages/delete', { peer: t.peer, group: t.group });
      const key = `${t.group ? 'g' : 'r'}:${t.peer}`;
      for (const m of [...messages.values()]) if (keyOf(m).key === key) messages.delete(m.id);
      if (thread && thread.peer === t.peer && thread.group === t.group) thread = null;
      toast(`${r.deleted} message${r.deleted === 1 ? '' : 's'} deleted`, 'ok');
    } catch (e) {
      toast(`Not deleted: ${(e as Error).message}`, 'error');
    }
  }

  async function deleteMessage(m: Message) {
    if (!confirm('Delete this message?')) return;
    try {
      await api.post('/api/messages/delete', { ids: [m.id] });
      messages.delete(m.id);
    } catch (e) {
      toast(`Not deleted: ${(e as Error).message}`, 'error');
    }
  }

  function startNew(ev: Event) {
    ev.preventDefault();
    if (!newTarget) return;
    thread = { peer: newTarget, group: newGroup };
    newTarget = null;
  }

  function name(t: { peer: number; group: boolean }) {
    return t.group ? tgName(t.peer) : radioLabel(t.peer);
  }

  const STATE_CLS: Record<string, string> = { queued: '', sent: 'tx', delivered: 'ok', failed: 'bad', received: '' };
</script>

<section class="msgs panel" aria-label="Messages">
  <header>
    <h2>Messages</h2>
    {#if thread}
      <button class="small ghost" onclick={() => (thread = null)}>All threads</button>
    {/if}
  </header>

  {#if !thread}
    <form class="new" onsubmit={startNew}>
      <input type="number" placeholder="Radio or TG ID" bind:value={newTarget} aria-label="New message target ID" min="1" list="msg-ids" />
      <datalist id="msg-ids">
        {#each [...subscribers.values()] as s (s.id)}<option value={s.id}>{s.callsign ?? ''}</option>{/each}
      </datalist>
      <label class="grp"><input type="checkbox" bind:checked={newGroup} /> Group</label>
      <button class="small" type="submit" disabled={!newTarget || !can('dispatcher')}><Icon name="plus" size={18} />New</button>
    </form>
    <ul class="threads">
      {#each threads as t (t.key)}
        <li class="trow">
          <button class="ghost open" onclick={() => (thread = { peer: t.peer, group: t.group })}>
            <span class="tname">
              <strong>{name(t)}</strong>
              {#if t.group}<span class="chip">group</span>{/if}
              {#if t.unread}<span class="chip rx">{t.unread} new</span>{/if}
              {#if t.failed}<span class="chip bad">{t.failed} failed</span>{/if}
              <span class="when muted num">{fmtAge(t.last.ts, app.now)}</span>
            </span>
            <span class="preview muted">{t.last.direction === 'out' ? 'You: ' : ''}{t.last.text}</span>
          </button>
          {#if can('dispatcher')}
            <button class="ghost del" onclick={() => deleteThread(t)} aria-label="Delete conversation with {name(t)}" title="Delete conversation">
              <Icon name="trash" size={18} />
            </button>
          {/if}
        </li>
      {:else}
        <li class="empty">No messages yet. Start one with a radio or talkgroup ID above.</li>
      {/each}
    </ul>
  {:else}
    <div class="convhead">
      <strong>{name(thread)}</strong>
      <span class="num muted">{thread.peer}</span>
      {#if thread.group}<span class="chip">group</span>{/if}
      {#if can('dispatcher') && conv.length}
        <button class="small danger thdel" onclick={() => thread && deleteThread(thread)}><Icon name="trash" size={18} />Delete thread</button>
      {/if}
    </div>
    <ol class="conv" bind:this={listEl} aria-live="polite">
      {#each conv as m (m.id)}
        <li class="m {m.direction}">
          <div class="bubble" class:alert={m.kind === 'alert'}>{#if m.kind === 'alert'}🔔 {/if}{m.text}</div>
          <div class="meta">
            <span class="num">{fmtTime(m.ts)}</span>
            {#if m.direction === 'out'}
              <span class="chip {STATE_CLS[m.state]}">{m.state}{m.attempts > 1 ? ` (${m.attempts} tries)` : ''}</span>
              {#if m.dispatcher}<span class="muted">{m.dispatcher}</span>{/if}
            {:else if thread.group}
              <span class="muted">{radioLabel(m.src)}</span>
            {/if}
            {#if can('dispatcher')}
              <button class="ghost mdel" onclick={() => deleteMessage(m)} aria-label="Delete message" title="Delete message"><Icon name="trash" size={16} /></button>
            {/if}
          </div>
        </li>
      {:else}
        <li class="empty">No messages in this thread yet.</li>
      {/each}
    </ol>
    <form class="compose" onsubmit={send}>
      <textarea
        bind:value={text}
        maxlength={MAX}
        rows="2"
        placeholder={can('dispatcher') ? `Text to ${name(thread)}` : 'Dispatcher role required'}
        aria-label="Message text"
        disabled={!can('dispatcher')}
        onkeydown={(e) => {
          if (e.key === 'Enter' && !e.shiftKey) send(e);
        }}
      ></textarea>
      <div class="row">
        <span class="muted num">{text.length}/{MAX}</span>
        <button class="primary small" type="submit" disabled={sending || !text.trim() || !can('dispatcher')}>
          <Icon name="send" size={18} /> Send
        </button>
      </div>
    </form>
  {/if}
</section>

<style>
  .msgs {
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .new {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--line-soft);
    align-items: center;
  }
  .new input[type='number'] {
    flex: 1 1 150px;
  }
  .grp {
    display: flex;
    gap: 8px;
    align-items: center;
    font-size: var(--fs-sm);
  }
  .threads {
    list-style: none;
    margin: 0;
    padding: 0;
    overflow: auto;
    flex: 1;
  }
  .trow {
    display: flex;
    align-items: stretch;
    border-bottom: 1px solid var(--line-soft);
  }
  .trow .del {
    flex: none;
    border-radius: 0;
    color: var(--muted);
    width: 52px;
  }
  .trow .del:hover:not(:disabled) {
    color: var(--bad);
  }
  .threads button.open {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: stretch;
    text-align: left;
    border-radius: 0;
    padding: 10px 12px;
    font-weight: 400;
  }
  .tname {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .when {
    margin-left: auto;
    font-size: var(--fs-xs);
  }
  .preview {
    font-size: var(--fs-xs);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .thdel {
    margin-left: auto;
  }
  .mdel {
    min-height: 36px;
    min-width: 36px;
    padding: 4px;
    color: var(--faint);
  }
  .mdel:hover:not(:disabled) {
    color: var(--bad);
  }
  .convhead {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--line-soft);
  }
  .convhead strong {
    font-family: var(--font-din);
    font-size: var(--fs-lg);
  }
  .conv {
    list-style: none;
    margin: 0;
    padding: 10px 12px;
    overflow: auto;
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-height: 120px;
  }
  .m {
    display: flex;
    flex-direction: column;
    max-width: 85%;
    gap: 3px;
  }
  .m.out {
    align-self: flex-end;
    align-items: flex-end;
  }
  .bubble {
    padding: 7px 10px;
    border-radius: var(--r-md);
    background: var(--raised);
    border: 1px solid var(--line-soft);
    font-size: var(--fs-sm);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .m.out .bubble {
    background: var(--tx-bg);
    border-color: color-mix(in srgb, var(--tx) 40%, transparent);
  }
  .meta {
    display: flex;
    gap: 6px;
    align-items: center;
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .compose {
    border-top: 1px solid var(--line-soft);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .compose textarea {
    resize: none;
    width: 100%;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: var(--fs-xs);
  }
  .bubble.alert {
    font-weight: 600;
    border: 1px solid var(--warn, #e0a030);
  }
</style>
