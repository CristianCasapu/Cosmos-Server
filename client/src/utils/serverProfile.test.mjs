// node --test client/src/utils/serverProfile.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { profileProposals, sayProfileText, FORWARD_TEXT, UPNP_LABEL, BOX_TITLE, PROPOSED_TEXT } from './serverProfile.js';

// as src/fork_server_profile.go returns it (its test holds the file install.sh writes)
const base = (answers, detected = {}) => ({
  schema: 1,
  answers: { placement: 'home', reachable: 'home', protection: 'no', unattendedUpgrades: 'no', ...answers },
  asked: [],
  detected: { routerAnswers: false, sharedAddress: null, publicIPv4OnInterface: false, ipv6Global: false, ...detected },
  ports: { http: 80, https: 443 },
});
const keys = (list) => list.map((e) => (e.text || e)[0]);
const t = (key, english, params) => english.replace(/\{\{(\w+)\}\}/g, (_, name) => params[name]);

test('no profile, no proposal', () => {
  for (const p of [null, undefined, {}, { schema: 2, answers: {} }, { schema: 1 }]) assert.equal(profileProposals(p), null);
});

test('home only: plain HTTP at home proposed, nothing opened', () => {
  const p = profileProposals(base({}));
  assert.deepEqual(p.values, { allowHTTPLocalIPAccess: true });
  assert.equal(p.offerUPnP, false);
  assert.equal(p.forward, null);
  assert.deepEqual(keys(p.notes), ['newInstall.profile.note.homeOnly']);
  // not at home (placement unknown): plain HTTP is not proposed
  assert.deepEqual(profileProposals(base({ placement: 'unknown' })).values, {});
});

test('internet with a router that answers UPnP: the forward ticked', () => {
  const p = profileProposals(base({ reachable: 'internet', upnp: 'yes', address: 'changing' }, { routerAnswers: true, routerName: 'FRITZ!Box 7590', publicIP: '203.0.113.7' }));
  assert.equal(p.offerUPnP, true);
  assert.deepEqual(p.values, { forkUPnP: true });
  assert.equal(p.forward, null);
  assert.ok(keys(p.notes).includes('newInstall.profile.note.cloudflare'));
  assert.ok(keys(p.notes).includes('newInstall.profile.note.changing'));
  const said = p.facts.map((f) => sayProfileText(t, f));
  assert.ok(said.includes('Router: FRITZ!Box 7590'), said);
  assert.ok(said.includes('Where it stands: at home, behind the router'), said);
  assert.ok(said.includes('Its public address: changing'), said);
  assert.ok(said.includes('Public address seen at installation: 203.0.113.7'), said);
});

test('internet, the owner said no UPnP: the forward to make by hand', () => {
  const p = profileProposals(base({ reachable: 'internet', upnp: 'no' }, { routerAnswers: true, lanAddress: '192.168.1.10' }));
  assert.equal(p.offerUPnP, false);
  assert.equal(p.values.forkUPnP, undefined);
  assert.deepEqual(p.forward, { lan: '192.168.1.10', https: 443, http: 80 });
  assert.match(sayProfileText(t, [FORWARD_TEXT[0], FORWARD_TEXT[1], p.forward]), /forward the outside port 443 to 192\.168\.1\.10 port 443/);
  // UPnP not said, the router answered: proposed
  assert.equal(profileProposals(base({ reachable: 'internet' }, { routerAnswers: true })).offerUPnP, true);
  // nothing known of the network: a sentence
  assert.ok(keys(profileProposals(base({ reachable: 'internet', upnp: 'unknown' })).notes).includes('newInstall.profile.note.forwardUnknown'));
});

test('internet: a carrier\'s shared address, a cloud server, an exposed host', () => {
  assert.equal(profileProposals(base({ reachable: 'internet', upnp: 'yes' }, { sharedAddress: true })).notes[0].severity, 'warning');
  const cloud = profileProposals(base({ reachable: 'internet', placement: 'cloud', upnp: 'yes' }, { routerAnswers: true }));
  assert.equal(cloud.offerUPnP, false);
  assert.ok(keys(cloud.notes).includes('newInstall.profile.note.cloud'));
  const dmz = profileProposals(base({ reachable: 'internet', placement: 'exposed-host' }, { routerAnswers: true, lanAddress: '192.168.1.10' }));
  assert.equal(dmz.offerUPnP, false);
  assert.equal(dmz.forward, null);
  assert.ok(keys(dmz.notes).includes('newInstall.profile.note.exposedHost'));
});

test('every text is in the English translations, word for word', () => {
  const en = JSON.parse(readFileSync(new URL('./locales/en/translation.json', import.meta.url), 'utf8'));
  const all = [FORWARD_TEXT, UPNP_LABEL, BOX_TITLE, PROPOSED_TEXT];
  const profiles = [
    base({}), base({ placement: 'unknown' }), base({ placement: 'cloud', reachable: 'internet', protection: 'yes', address: 'fixed' }, { sharedAddress: true }),
    base({ placement: 'exposed-host', reachable: 'internet', address: 'unknown', router: 'X' }, { routerAnswers: true, publicIP: '203.0.113.7' }),
    base({ reachable: 'internet', upnp: 'yes', address: 'changing' }, { routerAnswers: true }), base({ reachable: 'internet', upnp: 'no' }, { lanAddress: '10.0.0.2' }),
    base({ reachable: 'internet', upnp: 'unknown' }),
  ];
  for (const p of profiles.map(profileProposals)) {
    for (const f of p.facts) { all.push(f); for (const v of Object.values(f[2] || {})) if (Array.isArray(v)) all.push(v); }
    for (const n of p.notes) all.push(n.text);
  }
  for (const [key, english] of all) assert.equal(en[key], english, key);
});
