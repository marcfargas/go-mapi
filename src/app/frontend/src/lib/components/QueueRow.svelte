<script lang="ts">
  import type { EmailWithId } from '../queue';
  import type { ErrorCategory } from '../settings';
  import AutoDraftErrorBadge from './AutoDraftErrorBadge.svelte';

  let {
    item,
    state = 'idle',
    authenticated = true,
    errorCategory,
    errorReason,
    onCreateDraft,
    onDismiss,
  }: {
    item: EmailWithId;
    state?: 'idle' | 'in-flight' | 'drafted-flash' | 'error';
    authenticated?: boolean;
    errorCategory?: ErrorCategory;
    /** QUICK-260423-tk6: raw Go error text, surfaced by AutoDraftErrorBadge. */
    errorReason?: string;
    onCreateDraft: (id: string) => void;
    onDismiss: (id: string) => void;
  } = $props();

  const msg = $derived(item.message);

  const sender = $derived.by(() => {
    const to = msg?.recipients?.to;
    if (to && to.length > 0) {
      const first = to[0].name || to[0].address;
      if (first) {
        return to.length > 1 ? `To: ${first} (+${to.length - 1})` : `To: ${first}`;
      }
    }
    if (msg?.from?.name || msg?.from?.address) {
      return msg.from.name || msg.from.address;
    }
    if (msg?.originApp) {
      return msg.originApp;
    }
    return '(no recipient)';
  });
  const subject = $derived(msg?.subject || '(no subject)');
  const attachCount = $derived(msg?.attachments?.length ?? 0);
  const tsDisplay = $derived(formatTs(msg?.timestamp));

  const createLabel = $derived(state === 'in-flight' ? 'Creating…' : 'Create draft');
  const buttonsDisabled = $derived(state === 'in-flight' || !authenticated);
  const disabledTitle = $derived(!authenticated ? 'Sign in first' : '');

  function formatTs(iso?: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (isNaN(d.getTime())) return '';
    const now = new Date();
    const sameDay = d.toDateString() === now.toDateString();
    if (sameDay) {
      return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
    }
    return d.toLocaleDateString([], { month: 'short', day: 'numeric' });
  }
</script>

<li
  class="queue-row"
  class:queue-row--flash={state === 'drafted-flash'}
  class:queue-row--error={state === 'error'}
  class:queue-row--inflight={state === 'in-flight'}
  tabindex="0"
  data-testid="queue-row"
  data-email-id={item.id}
>
  <span class="sender">{sender}</span>
  <span class="subject">
    {#if state === 'drafted-flash'}
      <span class="drafted-label">✓ Drafted</span>
    {:else}
      {subject}{#if attachCount > 0}<span class="attach"> 📎 {attachCount}</span>{/if}
    {/if}
  </span>
  <span class="ts">{tsDisplay}</span>
  <span class="actions">
    <button
      type="button"
      class="btn btn--primary"
      disabled={buttonsDisabled}
      title={disabledTitle}
      data-testid="queue-row-create-draft"
      onclick={() => onCreateDraft(item.id)}
    >{createLabel}</button>
    <button
      type="button"
      class="btn btn--ghost"
      disabled={buttonsDisabled}
      title={disabledTitle}
      data-testid="queue-row-dismiss"
      onclick={() => onDismiss(item.id)}
    >Dismiss</button>
  </span>
  {#if state === 'error' && errorCategory}
    <AutoDraftErrorBadge category={errorCategory} reason={errorReason} />
  {/if}
</li>

<style>
  .queue-row {
    position: relative;
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 2fr) auto auto;
    gap: var(--space-md);
    align-items: center;
    padding: var(--space-sm) var(--space-md);
    border-bottom: 1px solid var(--c-border);
    background: var(--c-surface);
    transition: background-color 150ms ease-in, opacity 300ms ease-out;
    list-style: none;
  }

  @media (max-width: 560px) {
    .queue-row {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 4px var(--space-sm);
    }

    .queue-row .subject {
      grid-column: 1 / -1;
    }

    .queue-row .actions {
      grid-column: 1 / -1;
      justify-self: end;
    }
  }

  .queue-row:hover:not(.queue-row--flash):not(.queue-row--error) {
    background: var(--c-surface-alt);
  }

  .queue-row:focus-visible {
    outline: 2px solid var(--c-accent);
    outline-offset: -2px;
  }

  .queue-row--inflight {
    opacity: 0.7;
  }

  .queue-row--error {
    background: var(--c-elevated);
    box-shadow: inset 4px 0 var(--c-destructive);
  }

  .queue-row--flash {
    background: var(--c-surface-alt);
    box-shadow: inset 4px 0 var(--c-success-text);
    transition: background-color 300ms ease-in, opacity 300ms ease-out 1200ms;
  }

  .sender {
    font-weight: 600;
    color: var(--c-text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .subject {
    color: var(--c-text-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .drafted-label {
    color: var(--c-success-text);
    font-size: 11px;
    font-weight: 600;
  }

  .attach {
    font-size: 12px;
    color: var(--c-text-muted);
  }

  .ts {
    font-size: 12px;
    color: var(--c-text-muted);
    text-align: right;
  }

  .actions {
    display: inline-flex;
    gap: var(--space-sm);
  }

  .btn {
    padding: 4px var(--space-btn-x);
    min-height: 28px;
    font-size: 14px;
    font-weight: 600;
    font-family: inherit;
    border-radius: 4px;
    cursor: pointer;
  }

  .btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .btn--primary {
    background: var(--c-accent);
    color: var(--c-on-accent);
    border: none;
  }

  .btn--primary:hover:not(:disabled) {
    background: var(--c-accent-hover);
  }

  .btn--ghost {
    background: transparent;
    color: var(--c-destructive);
    border: 1px solid var(--c-destructive);
  }

  .btn--ghost:hover:not(:disabled) {
    background: var(--c-destructive);
    color: var(--c-on-destructive);
  }
</style>
