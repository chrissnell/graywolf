<script>
  import { igateConnectionDetails } from '../lib/igateStatus.js';

  let { status } = $props();
  const details = $derived(igateConnectionDetails(status));
</script>

{#if details.name || details.configured || details.peer || details.since}
  <div class="connection-details" data-testid="igate-connection-details">
    {#if details.name}<strong class="server-name">{details.name}</strong>{/if}
    {#if details.configured}<span>Configured: {details.configured}</span>{/if}
    {#if details.peer}<span>Peer: {details.peer}</span>{/if}
    {#if details.since}<span>Connected since {details.since}</span>{/if}
  </div>
{/if}

<style>
  .connection-details {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--text-secondary);
  }
  .server-name {
    color: var(--text-primary);
    font-size: 14px;
    font-weight: 600;
  }
</style>
