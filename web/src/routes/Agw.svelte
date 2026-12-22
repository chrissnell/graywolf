<script>
  import { onMount } from 'svelte';
  import { Button, Input, Select, Toggle, Box } from '@chrissnell/chonky-ui';
  import { api } from '../lib/api.js';
  import { toasts } from '../lib/stores.js';
  import { channelsStore, start as startChannels } from '../lib/stores/channels.svelte.js';
  import PageHeader from '../components/PageHeader.svelte';
  import FormField from '../components/FormField.svelte';

  // AGWPE clients address radio ports 0-3.
  const MAX_PORTS = 4;

  // ports[N] describes AGW port N. The API carries it as two parallel
  // lists: a comma-separated callsigns string and a channel ID array.
  let form = $state({
    listen_addr: '0.0.0.0:8000',
    ports: [{ callsign: 'N0CALL', channel: 0 }],
    enabled: false,
  });
  let loading = $state(false);

  function channelOptions(selected) {
    const options = [
      { value: 0, label: 'Not assigned' },
      ...channelsStore.list.map((c) => ({
        value: c.id,
        label: c.mode === 'aprs' ? `${c.name} (APRS only)` : c.name,
      })),
    ];
    if (!options.some((o) => o.value === selected)) {
      options.push({ value: selected, label: `Channel ${selected} (not found)` });
    }
    return options;
  }

  function addPort() {
    form.ports.push({ callsign: form.ports.at(-1)?.callsign ?? 'N0CALL', channel: 0 });
  }

  onMount(async () => {
    startChannels();
    // GET /agw always returns 200 with defaults on a fresh install; the
    // DTO constructor seeds non-empty defaults for listen_addr and
    // callsigns server-side, so no UI-side || fallback is needed.
    const data = await api.get('/agw');
    form = {
      listen_addr: data.listen_addr,
      ports: data.callsigns.split(',').map((callsign, i) => ({
        callsign: callsign.trim(),
        channel: data.channels[i] ?? 0,
      })),
      enabled: data.enabled,
    };
  });

  async function handleSave(e) {
    e.preventDefault();
    loading = true;
    try {
      await api.put('/agw', {
        listen_addr: form.listen_addr,
        callsigns: form.ports.map((p) => p.callsign.trim()).join(','),
        channels: form.ports.map((p) => p.channel),
        enabled: form.enabled,
      });
      toasts.success('AGW config saved');
    } catch (err) {
      toasts.error(err.message);
    } finally {
      loading = false;
    }
  }
</script>

<PageHeader title="AGW Interface" subtitle="AGWPE-compatible interface configuration" />

<Box>
  <form onsubmit={handleSave}>
    <Toggle bind:checked={form.enabled} label="Enable AGW interface" />
    <div style="margin-top: 16px;">
      <FormField label="Listen Address" id="agw-addr">
        <Input id="agw-addr" bind:value={form.listen_addr} placeholder="0.0.0.0:8000" />
      </FormField>
      {#each form.ports as port, i}
        <div class="port-row">
          <FormField label={`Port ${i} callsign`} id={`agw-call-${i}`}>
            <Input id={`agw-call-${i}`} bind:value={port.callsign} placeholder="N0CALL" />
          </FormField>
          <FormField label={`Port ${i} channel`} id={`agw-channel-${i}`}>
            <Select
              id={`agw-channel-${i}`}
              value={port.channel}
              onValueChange={(v) => { port.channel = Number(v); }}
              options={channelOptions(port.channel)}
              aria-label={`Port ${i} channel`}
            />
          </FormField>
        </div>
      {/each}
    </div>
    <div class="port-actions">
      <Button type="button" onclick={addPort} disabled={form.ports.length >= MAX_PORTS}>Add port</Button>
      <Button type="button" onclick={() => form.ports.pop()} disabled={form.ports.length <= 1}>Remove last port</Button>
    </div>
    <p class="hint">
      Set your client's radio port to the port number shown here (Pat calls it
      radio_port). Connected mode needs a channel whose mode is Packet or
      APRS + Packet.
    </p>
    <div class="form-actions">
      <Button variant="primary" type="submit" disabled={loading}>
        {loading ? 'Saving...' : 'Save'}
      </Button>
    </div>
  </form>
</Box>

<style>
  .port-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
  .port-actions { display: flex; gap: 8px; }
  .form-actions { display: flex; justify-content: flex-end; margin-top: 16px; }
  .hint { font-size: 12px; color: var(--text-muted); margin: 4px 0 0; }
</style>
