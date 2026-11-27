// node --test client/src/utils/publishedAddress.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { addressCard, sayEntry, ADDRESS_TEXTS } from './publishedAddress.js';

const t = (key, english, params) => english.replace(/\{\{(\w+)\}\}/g, (_, n) => params[n]);
const said = (card) => [...card.lines.map((l) => sayEntry(t, l)), ...card.notes.map((n) => sayEntry(t, n.text))].join('\n');
const zero = '0001-01-01T00:00:00Z';

test('nothing managed: no card', () => {
  assert.equal(addressCard(null), null);
  assert.equal(addressCard({ managed: false, address: '203.0.113.7' }), null);
});

test('the router\'s address, a change and a write', () => {
  const card = addressCard({ managed: true, address: '198.51.100.23', source: 'router', previous: '203.0.113.7', changedAt: '2026-11-27T10:00:00Z', lastWrite: '2026-11-27T10:00:30Z', failingSince: zero, shared: false });
  assert.equal(card.severity, 'info');
  const text = said(card);
  assert.match(text, /Published: 198\.51\.100\.23/);
  assert.match(text, /Taken from the router's own address \(UPnP\)/);
  assert.match(text, /Last change: from 203\.0\.113\.7/);
  assert.match(text, /Records last written at 2026-11-27T10:00:30Z/);
  assert.match(text, /Not rewritten: the domain's own name/);
});

test('a lookup that fails and a shared address are warnings', () => {
  const card = addressCard({ managed: true, address: '203.0.113.7', source: 'outside', failingSince: '2026-11-27T10:00:00Z', error: 'no answer', shared: true, routerAddress: '100.64.1.2', changedAt: zero, lastWrite: zero });
  assert.equal(card.severity, 'warning');
  const text = said(card);
  assert.match(text, /cannot be found \(no answer\): the last known one stays published/);
  assert.match(text, /\(100\.64\.1\.2\) is not a public one/);
  assert.doesNotMatch(text, /Last change/);
});

test('no address yet', () => {
  assert.match(said(addressCard({ managed: true, address: '', source: '' })), /No address known yet/);
});

test('every text is in the English translations', () => {
  const en = JSON.parse(readFileSync(new URL('./locales/en/translation.json', import.meta.url), 'utf8'));
  const cards = [
    addressCard({ managed: true, address: 'a', source: 'fixed', previous: 'b', changedAt: '2026-01-01T00:00:00Z', lastWrite: '2026-01-01T00:00:00Z', failingSince: '2026-01-01T00:00:00Z', error: 'x', shared: true, routerAddress: 'r' }),
    addressCard({ managed: true, address: '' }),
  ];
  const all = ADDRESS_TEXTS();
  for (const c of cards) { all.push(c.title, ...c.lines, ...c.notes.map((n) => n.text)); }
  for (const [key, english] of all) assert.equal(en[key], english, key);
});
