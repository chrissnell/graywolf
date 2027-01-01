<script>
  // Pick list of the operator's own canned messages, shown above the
  // compose box. The list lives on the server so every browser and phone
  // sees the same one. Picking fills the box; it never transmits.

  import { onMount } from 'svelte';
  import { Icon } from '@chrissnell/chonky-ui';
  import { getCannedMessages, putCannedMessages } from '../../api/messages.js';
  import { toasts } from '../../lib/stores.js';

  /** @type {{ draft?: string, onPick: (text: string) => void, onClose: () => void }} */
  let { draft = '', onPick, onClose } = $props();

  let items = $state([]);
  // Editing is off until the list has loaded, so a failed load can't be
  // followed by a save that replaces the real list with an empty one.
  let loaded = $state(false);
  let saving = $state(false);
  let editing = $state(false);
  let entry = $state('');

  onMount(async () => {
    // Offer whatever is already typed as the next message to save.
    entry = draft.trim();
    try {
      items = (await getCannedMessages())?.messages ?? [];
      loaded = true;
      editing = items.length === 0;
    } catch {
      toasts.error("Couldn't load canned messages.");
      onClose();
    }
  });

  async function save(next) {
    saving = true;
    try {
      items = (await putCannedMessages(next))?.messages ?? next;
      return true;
    } catch (e) {
      toasts.error(`Couldn't save canned messages: ${e?.message ?? 'failed'}`);
      return false;
    } finally {
      saving = false;
    }
  }

  async function add(e) {
    e.preventDefault();
    const text = entry.trim();
    if (!text || saving) return;
    if (await save([...items, text])) entry = '';
  }

  function remove(i) {
    if (!saving) save(items.filter((_, n) => n !== i));
  }
</script>

<div class="canned" role="group" aria-label="Canned messages" data-testid="canned-panel">
  <div class="head">
    <span class="title">Canned messages</span>
    <button type="button" class="link" onclick={() => (editing = !editing)} disabled={!loaded}>
      {editing ? 'Done' : 'Edit'}
    </button>
    <button type="button" class="icon" onclick={onClose} aria-label="Close canned messages">
      <Icon name="x" size="sm" />
    </button>
  </div>

  <ul class="items">
    {#each items as text, i}
      <li>
        <button type="button" class="pick" onclick={() => onPick(text)}>{text}</button>
        {#if editing}
          <button type="button" class="icon" onclick={() => remove(i)} disabled={saving} aria-label={`Delete "${text}"`}>
            <Icon name="x" size="sm" />
          </button>
        {/if}
      </li>
    {/each}
  </ul>

  {#if editing}
    <form class="add" onsubmit={add}>
      <input
        class="entry"
        type="text"
        maxlength="200"
        placeholder="New canned message"
        aria-label="New canned message"
        bind:value={entry}
      />
      <button type="submit" class="link" disabled={!loaded || saving || !entry.trim()}>Add</button>
    </form>
  {/if}
</div>

<style>
  .canned {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-bottom: 8px;
    font-family: var(--font-mono);
    font-size: 14px;
  }
  .head { display: flex; align-items: center; gap: 8px; }
  .title {
    flex: 1 1 auto;
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 1px;
    text-transform: uppercase;
    color: var(--color-text-dim);
  }
  .items {
    list-style: none;
    margin: 0;
    padding: 0;
    max-height: 30vh;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  li { display: flex; align-items: center; gap: 4px; }
  .pick, .entry {
    flex: 1 1 auto;
    min-width: 0;
    padding: 8px 10px;
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: var(--radius);
    color: var(--color-text);
    font: inherit;
  }
  .pick { text-align: left; cursor: pointer; overflow-wrap: anywhere; }
  .pick:hover { border-color: var(--color-primary); }
  .add { display: flex; gap: 8px; }
  .link, .icon {
    flex: 0 0 auto;
    background: transparent;
    border: none;
    color: var(--color-primary);
    cursor: pointer;
    padding: 6px;
    font: inherit;
    display: inline-flex;
  }
  .icon { color: var(--color-text-muted); }
  .link:disabled, .icon:disabled { opacity: 0.4; cursor: not-allowed; }
</style>
