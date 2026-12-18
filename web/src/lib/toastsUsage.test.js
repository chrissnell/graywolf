import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const src = fileURLToPath(new URL('..', import.meta.url));

// Calling a method the toast store does not have throws at runtime, which
// leaves forms open after a successful send. The build does not catch it.
test('every toasts.<method>() call exists on the toast store', () => {
  const store = readFileSync(join(src, 'lib', 'stores.js'), 'utf8');
  const body = store.match(/export const toasts = \{([\s\S]*?)\n\};/)[1];
  const known = new Set([...body.matchAll(/^\s*(\w+)\s*[:,]/gm)].map((m) => m[1]));

  const bad = [];
  for (const name of readdirSync(src, { recursive: true })) {
    if (!/\.(svelte|js|ts)$/.test(name) || name.endsWith('.test.js')) continue;
    const text = readFileSync(join(src, name), 'utf8');
    for (const m of text.matchAll(/\btoasts\.(\w+)\(/g)) {
      if (!known.has(m[1])) bad.push(`${name}: toasts.${m[1]}`);
    }
  }
  assert.deepEqual(bad, []);
});
