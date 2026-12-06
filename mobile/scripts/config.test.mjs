import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const read = (path) => JSON.parse(readFileSync(new URL(path, import.meta.url), 'utf8'));

test('the iOS web view does not scroll or rubber-band; the app scrolls inside its own box', () => {
  assert.equal(read('../capacitor.config.json').ios.scrollEnabled, false);
});

test('the user agent names the app version', () => {
  assert.equal(read('../capacitor.config.json').appendUserAgent, `AgentTeamsApp/${read('../package.json').version}`);
});
