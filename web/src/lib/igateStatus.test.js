import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile, writeFile, unlink } from 'node:fs/promises';
import { randomUUID } from 'node:crypto';
import { compile } from 'svelte/compiler';
import { render } from 'svelte/server';
import { igateConnectionDetails } from './igateStatus.js';

const active = { connected: true, server: 'noam.aprs2.net:14580', server_name: 'T2EXAMPLE', remote_addr: '[2001:db8::1]:14580', last_connected: '2026-11-29T17:00:00Z' };

test('separates advertised node, configured pool, and IPv6 peer', () => {
  const details = igateConnectionDetails(active);
  assert.equal(details.name, 'T2EXAMPLE');
  assert.equal(details.configured, 'noam.aprs2.net:14580');
  assert.equal(details.peer, '[2001:db8::1]:14580');
  assert(details.since);
});

test('older or incomplete status keeps configured address without invented identity', () => {
  assert.deepEqual(igateConnectionDetails({ connected: true, server: 'pool.example:14580' }), { name: '', configured: 'pool.example:14580', peer: '', since: '' });
  for (const status of [null, undefined, {}, { connected: true, server_name: 42, remote_addr: {}, last_connected: 'invalid' }, { connected: true, last_connected: '0001-01-01T00:00:00Z' }]) {
    assert.deepEqual(igateConnectionDetails(status), { name: '', configured: '', peer: '', since: '' });
  }
});

test('disconnect and unavailable status suppress previous peer and connection time', () => {
  assert.deepEqual(igateConnectionDetails({ ...active, connected: false }), { name: '', configured: active.server, peer: '', since: '' });
  assert.equal(igateConnectionDetails(null).peer, '');
  assert.equal(igateConnectionDetails({ ...active, server_name: 'T2NEXT', remote_addr: '203.0.113.6:14580' }).name, 'T2NEXT');
});

test('actual Svelte detail markup labels fields, escapes text and clears stale identity', async () => {
  const source = new URL('../components/IgateConnectionDetails.svelte', import.meta.url);
  const generated = new URL(`../components/.igate-status-test-${randomUUID()}.mjs`, import.meta.url);
  try {
    const compiled = compile(await readFile(source, 'utf8'), { filename: source.pathname, generate: 'server' });
    await writeFile(generated, compiled.js.code);
    const { default: Component } = await import(generated.href);
    const html = status => render(Component, { props: { status } }).body;
    const connected = html(active);
    assert.match(connected, /<strong[^>]*>T2EXAMPLE<\/strong>/);
    assert.match(connected, /Configured: noam.aprs2.net:14580/);
    assert.match(connected, /Peer: \[2001:db8::1\]:14580/);
    assert.match(connected, /Connected since/);
    const offline = html({ ...active, connected: false });
    assert.match(offline, /Configured:/);
    assert.doesNotMatch(offline, /T2EXAMPLE|Peer:|Connected since/);
    assert.doesNotMatch(html(null), /igate-connection-details/);
    const hostile = html({ connected: true, server_name: '<img src=x onerror=alert(1)>', server: '<script>bad</script>' });
    assert.doesNotMatch(hostile, /<img|<script>/);
    assert.match(hostile, /&lt;img/);
  } finally {
    await unlink(generated).catch(() => {});
  }
});
