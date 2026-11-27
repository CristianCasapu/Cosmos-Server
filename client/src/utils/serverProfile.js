// Fork addition (plan 54, plan 47 E1/E2): what the first-run wizard proposes
// from the server profile, the answers install.sh was given at installation
// (src/fork_server_profile.go serves them; fork/install/install.sh writes
// them). The forms standard: each proposal is shown with where it comes
// from, and can be changed. Without a profile nothing is proposed and the
// wizard is as before. Texts are [key, English, parameters] entries, said
// with sayProfileText; nothing here imports the UI.

const PLACEMENTS = {
  home: ['newInstall.profile.placement.home', 'at home, behind the router'],
  'exposed-host': ['newInstall.profile.placement.exposedHost', "the router's exposed host (DMZ)"],
  cloud: ['newInstall.profile.placement.cloud', 'a cloud server with its own public address'],
  unknown: ['newInstall.profile.placement.unknown', 'not said'],
};

const REACHABLE = {
  internet: ['newInstall.profile.reachable.internet', 'from the internet'],
  home: ['newInstall.profile.reachable.home', 'from the home network only'],
};

const ADDRESS = {
  fixed: ['newInstall.profile.address.fixed', 'fixed'],
  changing: ['newInstall.profile.address.changing', 'changing'],
  unknown: ['newInstall.profile.address.unknown', 'not known'],
};

// profileProposals(profile) -> null without a profile, else
//   { values: { allowHTTPLocalIPAccess?, forkUPnP? }  the form's starting values
//     offerUPnP: bool                                 show the router-forward checkbox
//     httpsPort: number                               the port the router forwards
//     forward: { lan, https, http } | null            the forward to make by hand
//     facts: [entry]                                  what the installation said, one line each
//     notes: [{ severity, text: entry }] }            what follows from it
export const profileProposals = (profile) => {
  if (!profile || typeof profile !== 'object' || profile.schema !== 1 || !profile.answers) return null;
  const a = profile.answers;
  const d = profile.detected || {};
  const ports = profile.ports || {};
  const httpsPort = ports.https || 443;
  const httpPort = ports.http || 80;
  const internet = a.reachable === 'internet';
  const out = { values: {}, offerUPnP: false, httpsPort, forward: null, facts: [], notes: [] };

  out.facts.push(['newInstall.profile.fact.placement', 'Where it stands: {{where}}', { where: PLACEMENTS[a.placement] || PLACEMENTS.unknown }]);
  out.facts.push(['newInstall.profile.fact.reachable', 'Reached: {{how}}', { how: REACHABLE[a.reachable] || REACHABLE.home }]);
  const router = a.router && a.router !== 'unknown' ? a.router : d.routerName;
  if (router) out.facts.push(['newInstall.profile.fact.router', 'Router: {{router}}', { router }]);
  if (d.routerAnswers) out.facts.push(['newInstall.profile.fact.upnpYes', 'The router answered UPnP at installation.']);
  if (internet && a.address) out.facts.push(['newInstall.profile.fact.address', 'Its public address: {{kind}}', { kind: ADDRESS[a.address] || ADDRESS.unknown }]);
  if (d.publicIP) out.facts.push(['newInstall.profile.fact.publicIP', 'Public address seen at installation: {{ip}}', { ip: d.publicIP }]);
  if (a.protection) {
    out.facts.push(a.protection === 'yes'
      ? ['newInstall.profile.fact.protectionYes', 'Protection (host guard, Fail2ban) installed by install.sh.']
      : ['newInstall.profile.fact.protectionNo', 'No protection installed by install.sh (it can be added from the Security page).']);
  }

  if (!internet) {
    // the owner's own network: plain HTTP to the local addresses is proposed
    if (a.placement === 'home') out.values.allowHTTPLocalIPAccess = true;
    out.notes.push({ severity: 'info', text: ['newInstall.profile.note.homeOnly', 'Home network only: nothing is opened to the internet. Names ending in .local work at home without a domain.'] });
    return out;
  }

  if (d.sharedAddress === true) {
    out.notes.push({ severity: 'warning', text: ['newInstall.profile.note.shared', "The router's own outside address is not a public one (a carrier's shared address, or a second router): the internet cannot reach this server over IPv4 through it, whatever is forwarded. Ask the provider for a public address, or use a tunnel."] });
  }
  if (a.placement === 'cloud') {
    out.notes.push({ severity: 'info', text: ['newInstall.profile.note.cloud', 'A cloud server is reached at its own address: no router forward is needed (check the provider\'s firewall lets port {{port}} in).', { port: String(httpsPort) }] });
  } else if (a.placement === 'exposed-host') {
    out.notes.push({ severity: 'info', text: ['newInstall.profile.note.exposedHost', 'As the router\'s exposed host, this server gets every port of the router\'s address: no forward is needed.'] });
  } else if (a.upnp === 'yes' || (a.upnp !== 'no' && d.routerAnswers)) {
    out.offerUPnP = true;
    out.values.forkUPnP = true;
  } else if (d.lanAddress) {
    out.forward = { lan: d.lanAddress, https: httpsPort, http: httpPort };
  } else {
    out.notes.push({ severity: 'info', text: ['newInstall.profile.note.forwardUnknown', "Forward port 443 of the router to port {{port}} of this server (the router's own pages, \"port forwarding\").", { port: String(httpsPort) }] });
  }
  out.notes.push({ severity: 'info', text: ['newInstall.profile.note.cloudflare', 'With a domain on Cloudflare, the guided set-up on the Domains page (after this wizard) writes the names and keeps them proxied.'] });
  if (a.address === 'changing') {
    out.notes.push({ severity: 'info', text: ['newInstall.profile.note.changing', 'The public address changes: the names Cosmos manages are rewritten when it does.'] });
  }
  return out;
};

export const FORWARD_TEXT = ['newInstall.profile.forward', 'In the router, forward the outside port 443 to {{lan}} port {{https}} (TCP), and port 80 to {{lan}} port {{http}} for Let\'s Encrypt\'s HTTP check. The router did not answer UPnP, so Cosmos cannot ask it.'];
export const UPNP_LABEL = ['newInstall.profile.upnpLabel', 'Ask the router to forward HTTPS (port {{port}}) to this server (UPnP)'];
export const PROPOSED_TEXT = ['newInstall.profile.proposed', 'Proposed from the answers given to install.sh; change it if it is not so.'];
export const BOX_TITLE = ['newInstall.profile.title', 'How this server is reached (answers given to install.sh)'];

// sayProfileText says an entry with t(key, english, parameters); a parameter
// that is itself an entry is said first.
export const sayProfileText = (t, entry) => {
  const params = {};
  for (const [name, value] of Object.entries(entry[2] || {})) {
    params[name] = Array.isArray(value) ? sayProfileText(t, value) : value;
  }
  return t(entry[0], entry[1], params);
};
