import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  AUTH_MODES, DEFAULT_UPDATE_HOUR, DEVICE_KINDS, TRAFFIC_MODES, bytesText, formOf, forwardText, hourText, isIPv4, packageText, lockLabel, problemsOf, settingsOf, stateOf,
} from './vpn.js';

const good = { port: '40123', hostname: 'vpn.example.org', subnet: '10.8.0.0/24', home: '192.168.1.0/24', dns: '192.168.1.1', upnp: true };

test('a proposal becomes the form and comes back as the same settings', () => {
  const s = { Port: 40123, Hostname: 'vpn.example.org', Subnet: '10.8.0.0/24', Home: ['192.168.1.0/24'], DNS: ['192.168.1.1'], UPnP: true, UpdateHour: 2 };
  assert.deepEqual(settingsOf(formOf(s)), s);
  assert.deepEqual(problemsOf(formOf(s)), {});
});

test('the checks the server makes again', () => {
  const bad = (change) => Object.keys(problemsOf({ ...good, ...change }));
  assert.deepEqual(bad({ port: '1194' }), ['port']);
  assert.deepEqual(bad({ port: '80' }), ['port']);
  assert.deepEqual(bad({ port: 'x' }), ['port']);
  assert.deepEqual(bad({ hostname: 'vpn example.org' }), ['hostname']);
  assert.deepEqual(bad({ hostname: 'vpn.example.org\nscript-security 3' }), ['hostname']);
  assert.deepEqual(bad({ hostname: '203.0.113.7' }), []);
  assert.deepEqual(bad({ subnet: '8.8.8.0/24' }), ['subnet']);
  assert.deepEqual(bad({ subnet: '10.8.0.5/24' }), ['subnet']);
  assert.deepEqual(bad({ subnet: '10.8.0.0/16' }), ['subnet']);
  assert.deepEqual(bad({ home: '10.0.0.0/8' }), ['home']);
  assert.deepEqual(bad({ home: '192.168.1.0/24, 192.168.2.0/24' }), []);
  assert.deepEqual(bad({ dns: '1.1.1.1, 8.8.8.8, 9.9.9.9, 1.0.0.1' }), ['dns']);
  assert.deepEqual(bad({ dns: '' }), []);
});

test('addresses and byte counts', () => {
  assert.ok(isIPv4('10.0.0.1'));
  assert.ok(!isIPv4('10.0.0.256'));
  assert.ok(!isIPv4('010.0.0.1'));
  assert.equal(bytesText(0), '0 B');
  assert.equal(bytesText(1536), '1.5 KiB');
  assert.equal(bytesText(50 * 1024 * 1024), '50 MiB');
});

test('the state in one word', () => {
  assert.equal(stateOf(null), 'loading');
  assert.equal(stateOf({ Installed: false }), 'notInstalled');
  assert.equal(stateOf({ Installed: true, Container: { Exists: false } }), 'missing');
  assert.equal(stateOf({ Installed: true, Container: { Exists: true, Running: false } }), 'stopped');
  assert.equal(stateOf({ Installed: true, Container: { Exists: true, Running: true }, Managed: false }), 'starting');
  assert.equal(stateOf({ Installed: true, Container: { Exists: true, Running: true }, Managed: true }), 'running');
  assert.deepEqual(lockLabel('client:phone-1', [{ ID: 'phone-1', Name: 'Phone' }]).slice(0, 1), ['vpn.lock.client']);
});

test('every text of the page and of this module is in the English translation file, word for word', () => {
  const en = JSON.parse(readFileSync(new URL('./locales/en/translation.json', import.meta.url), 'utf8'));
  const pairs = [];
  for (const group of [AUTH_MODES, DEVICE_KINDS, TRAFFIC_MODES]) {
    for (const mode of Object.values(group)) pairs.push(mode.label, mode.help);
  }
  const page = readFileSync(new URL('../pages/vpn/index.jsx', import.meta.url), 'utf8')
    + readFileSync(new URL('./vpn.js', import.meta.url), 'utf8');
  for (const m of page.matchAll(/\['(vpn\.[A-Za-z0-9.]+)', '((?:[^'\\]|\\.)*)'/g)) pairs.push([m[1], m[2].replace(/\\'/g, "'")]);
  for (const m of page.matchAll(/t\('(vpn\.[A-Za-z0-9.]+)', '((?:[^'\\]|\\.)*)'/g)) pairs.push([m[1], m[2].replace(/\\'/g, "'")]);
  assert.ok(pairs.length > 40, 'only ' + pairs.length + ' texts found');
  for (const [key, english] of pairs) {
    assert.equal(en[key], english, key);
  }
});

test('the forward to make by hand names the compatibility port when asked (plan 57)', () => {
  const s = { Port: 40123, CompatPort: 41234 };
  assert.equal(forwardText(s, '192.168.1.5'), 'UDP 40123 → 192.168.1.5:40123');
  assert.equal(forwardText(s, '', s.CompatPort), 'UDP 41234 → this server:41234');
});

test('the update hour goes through the form, midnight included (plan 58)', () => {
  assert.equal(formOf({}).hour, DEFAULT_UPDATE_HOUR);
  assert.equal(formOf({ UpdateHour: 0 }).hour, 0);
  assert.equal(settingsOf({ ...formOf({ UpdateHour: 0 }), port: '40123' }).UpdateHour, 0);
  assert.equal(settingsOf(formOf({ UpdateHour: 23 })).UpdateHour, 23);
  assert.equal(hourText(4), '04:00');
  assert.equal(hourText(23), '23:00');
});

test('a changed package reads as words (plan 58)', () => {
  assert.equal(packageText({ Name: 'openvpn', From: '2.6.22-r0', To: '2.6.23-r0' }), 'openvpn 2.6.22-r0 → 2.6.23-r0');
  assert.equal(packageText({ Name: 'new', To: '1-r0' }), 'new 1-r0 (new)');
  assert.equal(packageText({ Name: 'gone', From: '1-r0' }), 'gone 1-r0 (removed)');
});
