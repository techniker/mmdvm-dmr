<script lang="ts">
  import ConfigTab from './admin/ConfigTab.svelte';
  import UsersTab from './admin/UsersTab.svelte';
  import TalkgroupsTab from './admin/TalkgroupsTab.svelte';
  import PeersTab from './admin/PeersTab.svelte';
  import SystemTab from './admin/SystemTab.svelte';
  import LogTab from './admin/LogTab.svelte';
  import ModemTab from './admin/ModemTab.svelte';
  import { app } from '../lib/state.svelte';
  import { route } from '../lib/router.svelte';

  const tabs = $derived(
    [
      { key: 'config', label: 'Settings' },
      { key: 'modem', label: 'Modem', show: app.info?.mode === 'edge' },
      { key: 'users', label: 'Users' },
      { key: 'talkgroups', label: 'Talkgroups' },
      { key: 'peers', label: 'Hotspots', show: app.info?.mode === 'hub' || !!app.info?.features.peers },
      { key: 'system', label: 'System' },
      { key: 'log', label: 'Log' },
    ].filter((t) => t.show !== false),
  );
  const tab = $derived(tabs.some((t) => t.key === route.parts[1]) ? route.parts[1] : 'config');
</script>

<div class="view">
  <div class="view-head">
    <h1>Administration</h1>
  </div>
  <nav class="tabs" aria-label="Administration sections">
    {#each tabs as t (t.key)}
      <a href="#/admin/{t.key}" class:active={tab === t.key} aria-current={tab === t.key ? 'page' : undefined}>{t.label}</a>
    {/each}
  </nav>
  <div>
    {#if tab === 'config'}<ConfigTab />
    {:else if tab === 'users'}<UsersTab />
    {:else if tab === 'talkgroups'}<TalkgroupsTab />
    {:else if tab === 'peers'}<PeersTab />
    {:else if tab === 'modem'}<ModemTab />
    {:else if tab === 'system'}<SystemTab />
    {:else if tab === 'log'}<LogTab />
    {/if}
  </div>
</div>

<style>
  .tabs {
    display: flex;
    gap: 2px;
    border-bottom: 1px solid var(--line);
    overflow-x: auto;
    overflow-y: hidden;
  }
  .tabs a {
    padding: 8px 14px;
    color: var(--muted);
    text-decoration: none;
    font-weight: 600;
    font-size: var(--fs-sm);
    border-bottom: 3px solid transparent;
    margin-bottom: -1px;
    white-space: nowrap;
  }
  .tabs a:hover {
    color: var(--text);
  }
  .tabs a.active {
    color: var(--text);
    border-bottom-color: var(--rx);
  }
</style>
