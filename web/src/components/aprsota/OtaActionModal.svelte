<script>
  import { untrack } from 'svelte';
  import { Modal, Button, Input } from '@chrissnell/chonky-ui';
  import {
    MAX_APRS_TEXT,
    buildHostCommand,
    buildChaseCommand,
    buildQslCommand,
    buildDoneCommand,
    buildPlanCommand,
    buildBlastCommand,
    loadSavedMessage,
    saveMessage,
  } from '../../lib/aprsOtaHelpers.js';

  let {
    open = $bindable(false),
    mode = 'HOST', // 'HOST' | 'CHASE' | 'QSL' | 'DONE' | 'PLAN' | 'BLAST'
    target = '',
    defaultVia = 'is_fallback',
    sending = false,
    onsubmit,
  } = $props();

  let text = $state('');
  let planWhen = $state('');
  let via = $state('is_fallback');
  let saved = $state(null);

  // Reset the form only when the window opens. Everything else is read
  // untracked: the page reloads its snapshot every 10 s, and tracking
  // defaultVia would wipe what the operator is typing on each reload.
  $effect(() => {
    if (!open) return;
    untrack(() => {
      saved = loadSavedMessage(mode);
      text = saved ?? (mode === 'QSL' ? '73' : '');
      planWhen = '';
      via = defaultVia || 'is_fallback';
    });
  });

  const rfOnly = $derived(mode === 'HOST' || mode === 'QSL');

  const title = $derived.by(() => {
    switch (mode) {
      case 'HOST': return 'Host an Op';
      case 'CHASE': return `Chase ${target}`;
      case 'QSL': return `QSL ${target}`;
      case 'DONE': return 'End Op (DONE)';
      case 'PLAN': return 'Plan an Op';
      case 'BLAST': return target ? `Blast ${target}` : 'Blast Op';
      default: return 'Send Command';
    }
  });

  const hint = $derived.by(() => {
    switch (mode) {
      case 'HOST': return 'Optional description or POTA/SOTA ref (e.g. POTA US-0072 Oak Mtn)';
      case 'CHASE': return 'Message to host (e.g. 599 from EM63)';
      case 'QSL': return 'QSL note to chaser (e.g. 73 thanks!)';
      case 'DONE': return 'Optional signoff message';
      case 'PLAN': return 'Description (e.g. POTA US-0072)';
      case 'BLAST': return 'Message to all participants on this op';
      default: return '';
    }
  });

  const commandPreview = $derived.by(() => {
    switch (mode) {
      case 'HOST': return buildHostCommand(text);
      case 'CHASE': return buildChaseCommand(target, text);
      case 'QSL': return buildQslCommand(target, text);
      case 'DONE': return buildDoneCommand(text);
      case 'PLAN': return buildPlanCommand(planWhen, text);
      case 'BLAST': return buildBlastCommand(text, target);
      default: return text.trim();
    }
  });

  const len = $derived(commandPreview.length);
  const over = $derived(len > MAX_APRS_TEXT);
  const canSubmit = $derived.by(() => {
    if (sending || over || !commandPreview) return false;
    if (mode === 'PLAN' && !planWhen.trim()) return false;
    if (mode === 'BLAST' && !text.trim()) return false;
    return true;
  });

  function saveDefault() {
    saved = saveMessage(mode, text);
  }

  function clearDefault() {
    saved = saveMessage(mode, '');
  }

  function submit() {
    if (!canSubmit) return;
    onsubmit?.({ text: commandPreview, via: rfOnly ? 'rf_only' : via });
  }
</script>

<Modal bind:open onClose={() => { open = false; }}>
  <Modal.Header>
    <h3 class="ota-modal-title">{title}</h3>
  </Modal.Header>
  <Modal.Body>
  <div class="ota-modal-body">
    {#if mode === 'PLAN'}
      <label class="ota-field">
        <span class="ota-label">Start time in UTC, no spaces (up to 7 days ahead)</span>
        <Input bind:value={planWhen} placeholder="e.g. 2026-12-05T18:30Z" />
      </label>
    {/if}

    <label class="ota-field">
      <span class="ota-label">{mode === 'HOST' || mode === 'DONE' ? 'Description / Signoff' : 'Message'}</span>
      <Input
        bind:value={text}
        placeholder={hint}
        onkeydown={(e) => { if (e.key === 'Enter') submit(); }}
      />
    </label>

    <div class="ota-saved-row">
      <Button size="sm" onclick={saveDefault} disabled={!text.trim() || text.trim() === saved}>
        {text.trim() && text.trim() === saved ? 'Saved as default' : 'Save as default'}
      </Button>
      {#if saved}
        <Button size="sm" variant="ghost" onclick={clearDefault}>Clear saved</Button>
      {/if}
    </div>

    <div class="ota-preview-row">
      <code class="ota-preview-cmd">{commandPreview}</code>
      <span class="ota-count" class:over={over}>{len} / {MAX_APRS_TEXT}</span>
    </div>

    {#if rfOnly}
      <p class="ota-note">
        <strong>RF required:</strong> Per aprsota.org rule #3, <code>{mode}</code> is always sent over radio (RF).
        {#if mode === 'HOST'}
          You will also be asked to transmit a confirming RF position beacon within 5 minutes.
        {/if}
      </p>
    {:else}
      <label class="ota-field">
        <span class="ota-label">Transport</span>
        <select class="ota-select" bind:value={via}>
          <option value="is_fallback">Auto (RF, IS fallback)</option>
          <option value="rf_only">RF only</option>
          <option value="is_only">APRS-IS only</option>
          <option value="both">Both RF &amp; APRS-IS</option>
        </select>
      </label>
      {#if mode === 'CHASE'}
        <p class="ota-note">
          After <code>CHASE</code>, the bot asks for a confirming position beacon within 5 minutes.
        </p>
      {/if}
    {/if}

    <div class="ota-modal-actions">
      <Button onclick={() => { open = false; }} disabled={sending}>Cancel</Button>
      <Button variant="primary" onclick={submit} disabled={!canSubmit}>
        {sending ? 'Sending…' : `Send ${mode}`}
      </Button>
    </div>
  </div>
  </Modal.Body>
</Modal>

<style>
  .ota-modal-title {
    margin: 0;
    font-size: 14px;
    font-weight: 600;
  }
  .ota-modal-body {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .ota-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .ota-label {
    font-size: 12px;
    color: var(--text-secondary);
  }
  .ota-select {
    background: var(--bg-tertiary);
    color: var(--text-primary);
    border: 1px solid var(--border-color);
    border-radius: 6px;
    padding: 8px 10px;
    font-size: 13px;
  }
  .ota-saved-row {
    display: flex;
    gap: 8px;
  }
  .ota-preview-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 6px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
  }
  .ota-preview-cmd {
    font-size: 12px;
    color: var(--text-primary);
    word-break: break-all;
  }
  .ota-count {
    font-size: 12px;
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .ota-count.over {
    color: var(--error);
    font-weight: 700;
  }
  .ota-note {
    font-size: 12px;
    color: var(--text-secondary);
    line-height: 1.4;
  }
  .ota-modal-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 4px;
  }
</style>
