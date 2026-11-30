// Fork addition (plan 55, plan 47 E4): what the Domains page says of the
// address Cosmos publishes for the names it manages (GET /cosmos/api/dns-address,
// src/dnsrecords/fork_address.go). Entries are [key, English, parameters];
// nothing here imports the UI.

const SOURCES = {
  router: ['mgmt.dnsAddress.source.router', "the router's own address (UPnP), confirmed by an outside service every few minutes"],
  outside: ['mgmt.dnsAddress.source.outside', 'an outside service (api.ipify.org and others): the router gave no public address, or one the internet does not see'],
  interface: ['mgmt.dnsAddress.source.interface', 'a network interface of this server (the HTTPS settings)'],
  fixed: ['mgmt.dnsAddress.source.fixed', 'the fixed address in the HTTPS settings'],
};

// addressCard(state, when) -> null when no domain has Cosmos manage its records,
// else { severity, title, lines: [entry], notes: [{ severity, text }] }.
// when(isoDate) formats a time (the page passes the browser's own).
export const addressCard = (state, when = (d) => d) => {
  if (!state || !state.managed) return null;
  const has = (d) => d && !String(d).startsWith('0001-');
  const card = { severity: 'info', title: ['mgmt.dnsAddress.title', 'Public address of the managed names'], lines: [], notes: [] };
  if (state.address) {
    card.lines.push(['mgmt.dnsAddress.address', 'Published: {{address}}', { address: state.address }]);
  } else {
    card.lines.push(['mgmt.dnsAddress.none', 'No address known yet: nothing is published until one is found.']);
  }
  if (state.source && SOURCES[state.source]) card.lines.push(['mgmt.dnsAddress.from', 'Taken from {{source}}.', { source: SOURCES[state.source] }]);
  if (has(state.changedAt)) card.lines.push(['mgmt.dnsAddress.changed', 'Last change: from {{previous}}, at {{at}}.', { previous: state.previous || '-', at: when(state.changedAt) }]);
  if (has(state.lastWrite)) card.lines.push(['mgmt.dnsAddress.written', 'Records last written at {{at}}.', { at: when(state.lastWrite) }]);
  if (has(state.failingSince)) {
    card.severity = 'warning';
    card.notes.push({ severity: 'warning', text: ['mgmt.dnsAddress.failing', 'Since {{since}} the address cannot be found ({{error}}): the last known one stays published.', { since: when(state.failingSince), error: state.error || '-' }] });
  }
  if (state.shared) {
    card.severity = 'warning';
    card.notes.push({ severity: 'warning', text: ['mgmt.dnsAddress.shared', "The router's own internet address ({{router}}) is not a public one: a carrier's shared address or a second router. The internet cannot reach this server over IPv4 through it; ask the provider for a public address, or use a tunnel.", { router: state.routerAddress || '-' }] });
  }
  card.notes.push({ severity: 'info', text: ['mgmt.dnsAddress.followed', 'When the address changes, Cosmos rewrites the names it manages within a minute (names served through Cloudflare stay proxied) and tells you. Not rewritten: the domain\'s own name, records Cosmos did not make, and IPv6 (AAAA) records.'] });
  return card;
};

// sayEntry says an entry with t(key, English, parameters); a parameter that
// is itself an entry is said first.
export const sayEntry = (t, entry) => {
  const params = {};
  for (const [name, value] of Object.entries(entry[2] || {})) params[name] = Array.isArray(value) ? sayEntry(t, value) : value;
  return t(entry[0], entry[1], params);
};

export const ADDRESS_TEXTS = () => {
  const all = [['mgmt.dnsAddress.title', 'Public address of the managed names']];
  for (const s of Object.values(SOURCES)) all.push(s);
  return all;
};
