<script lang="ts">
  import type { Mode } from '../settings';
  import ModeToggle from './ModeToggle.svelte';

  let { email, name, onSignOut, mode, onModeChange, onOpenUpdates }: {
    email: string;
    name: string;
    onSignOut: () => void;
    mode: Mode;
    onModeChange: (m: Mode) => void;
    onOpenUpdates?: () => void;
  } = $props();

  const displayName = $derived(email || name || 'your Google account');
</script>

<header class="hdr">
  <span class="who" title={displayName}>Signed in as <strong>{displayName}</strong></span>
  <div class="hdr-controls">
    <ModeToggle {mode} {onModeChange} />
    {#if onOpenUpdates}
      <button type="button" class="signout" data-testid="header-updates" onclick={onOpenUpdates}>Updates</button>
    {/if}
    <button type="button" class="signout" onclick={onSignOut}>Sign out</button>
  </div>
</header>

<style>
  .hdr {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    padding: var(--space-sm) var(--space-md);
    border-bottom: 1px solid var(--c-border);
    gap: var(--space-sm) var(--space-md);
  }

  .hdr-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-sm);
  }

  .who {
    color: var(--c-text-muted);
    font-size: 14px;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .signout {
    background: transparent;
    border: 1px solid var(--c-control-border);
    border-radius: 4px;
    padding: 4px var(--space-btn-x);
    cursor: pointer;
    color: var(--c-text);
    font-size: 14px;
    font-family: inherit;
  }

  .signout:hover {
    background: var(--c-tint);
  }

  .signout:focus-visible {
    outline: 2px solid var(--c-accent);
    outline-offset: -2px;
  }
</style>
