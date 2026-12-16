<script lang="ts">
  import type { Field } from '../lib/configSchema';

  let { field, obj }: { field: Field; obj: Record<string, unknown> } = $props();
  const id = $derived(`cf-${field.key}-${Math.random().toString(36).slice(2, 7)}`);

  function num(e: Event) {
    const v = (e.currentTarget as HTMLInputElement).value;
    obj[field.key] = v === '' ? 0 : Number(v);
  }
  function mhz(e: Event) {
    const v = Number((e.currentTarget as HTMLInputElement).value);
    obj[field.key] = Number.isFinite(v) ? Math.round(v * 1e6) : 0;
  }
  function numlist(e: Event) {
    obj[field.key] = (e.currentTarget as HTMLInputElement).value
      .split(/[\s,;]+/)
      .map((s) => Number(s))
      .filter((n) => Number.isFinite(n) && n > 0);
  }
  function sel(e: Event) {
    const raw = (e.currentTarget as HTMLSelectElement).value;
    const opt = field.options?.find((o) => String(o.value) === raw);
    obj[field.key] = opt ? opt.value : raw;
  }
</script>

{#if field.type === 'bool'}
  <label class="bool">
    <input type="checkbox" checked={!!obj[field.key]} onchange={(e) => (obj[field.key] = (e.currentTarget as HTMLInputElement).checked)} />
    <span>{field.label}{#if field.restart}<em title="Needs a restart"> (restart)</em>{/if}</span>
    {#if field.hint}<small>{field.hint}</small>{/if}
  </label>
{:else}
  <div class="field">
    <label for={id}>{field.label}{#if field.unit}<span class="unit"> ({field.unit})</span>{/if}{#if field.restart}<em title="Needs a restart"> (restart)</em>{/if}</label>
    {#if field.type === 'select'}
      <select {id} value={String(obj[field.key] ?? '')} onchange={sel}>
        {#each field.options ?? [] as o (o.value)}<option value={String(o.value)}>{o.label}</option>{/each}
      </select>
    {:else if field.type === 'number'}
      <input {id} type="number" value={obj[field.key] as number} min={field.min} max={field.max} step={field.step ?? 1} oninput={num} />
    {:else if field.type === 'mhz'}
      <input {id} type="number" step="0.000025" value={((obj[field.key] as number) || 0) / 1e6} oninput={mhz} />
    {:else if field.type === 'numlist'}
      <input {id} value={Array.isArray(obj[field.key]) ? (obj[field.key] as unknown[]).join(', ') : ''} onchange={numlist} />
    {:else if field.type === 'password'}
      <input {id} type="password" autocomplete="new-password" value={(obj[field.key] as string) ?? ''} oninput={(e) => (obj[field.key] = (e.currentTarget as HTMLInputElement).value)} />
    {:else}
      <input {id} value={(obj[field.key] as string) ?? ''} oninput={(e) => (obj[field.key] = (e.currentTarget as HTMLInputElement).value)} spellcheck="false" />
    {/if}
    {#if field.hint}<small>{field.hint}</small>{/if}
  </div>
{/if}

<style>
  .field label {
    color: var(--muted);
    font-size: var(--fs-xs);
  }
  .unit,
  em {
    color: var(--faint);
    font-style: normal;
    margin-left: 4px;
  }
  .bool {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 2px 8px;
    align-items: center;
    align-self: end;
    min-height: var(--hit);
  }
  .bool small {
    grid-column: 2;
    color: var(--faint);
    font-size: var(--fs-xs);
  }
</style>
