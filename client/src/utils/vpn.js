// Fork addition (plan 56): what the VPN page knows without React: the
// install form from the server's proposal, the checks the server makes again
// (src/openvpn/config.go), the words for the modes, the byte counts.
// Tested by vpn.test.mjs.

// [key, English] pairs: the page passes them through t().
export const AUTH_MODES = {
  cert: {
    label: ['vpn.auth.cert', 'Certificate only'],
    help: ['vpn.auth.cert.help', 'The profile alone connects. Best for a router or a device that connects by itself.'],
  },
  password: {
    label: ['vpn.auth.password', 'Certificate + password'],
    help: ['vpn.auth.password.help', 'The profile and the Cosmos password of the user. For a laptop or a phone.'],
  },
  'password-2fa': {
    label: ['vpn.auth.password2fa', 'Certificate + password + 2FA code'],
    help: ['vpn.auth.password2fa.help', 'The profile, the password and the code of the authenticator app at each connection (a reconnection within 12 hours needs no new code). The safest.'],
  },
};

// Kinds of device (plan 57): the modern server, or the compatibility
// server for OpenVPN 2.3/2.4 (routers' stock firmware).
export const DEVICE_KINDS = {
  modern: {
    label: ['vpn.kind.modern', 'Phone, computer or recent router'],
    help: ['vpn.kind.modern.help', 'OpenVPN 2.5 or newer: OpenVPN Connect, Tunnelblick, OpenWrt. Its own key keeps the port silent for everyone else.'],
  },
  compat: {
    label: ['vpn.kind.compat', 'Older router (TP-Link, ASUS stock firmware)'],
    help: ['vpn.kind.compat.help', 'For OpenVPN 2.3 or 2.4, which stays on "Connecting" with a modern profile. It uses a port of its own and a key the older devices share; the port stays silent without it.'],
  },
};

export const TRAFFIC_MODES = {
  home: {
    label: ['vpn.traffic.home', 'Home network only'],
    help: ['vpn.traffic.home.help', 'Only the addresses of the home network go through the VPN; the rest of the internet goes directly. The server enforces it.'],
  },
  all: {
    label: ['vpn.traffic.all', 'Everything through home'],
    help: ['vpn.traffic.all.help', 'All the traffic of the device goes out through the home connection: useful on public Wi-Fi.'],
  },
};

const HOSTNAME = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;

export const isIPv4 = (s) => {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(String(s || ''));
  return !!m && m.slice(1).every((p) => Number(p) <= 255 && String(Number(p)) === p);
};

const prefixOf = (s) => {
  const m = /^(.+)\/(\d{1,2})$/.exec(String(s || '').trim());
  if (!m || !isIPv4(m[1]) || Number(m[2]) > 32) return null;
  const parts = m[1].split('.').map(Number);
  const value = ((parts[0] << 24) >>> 0) + (parts[1] << 16) + (parts[2] << 8) + parts[3];
  const bits = Number(m[2]);
  const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
  return { value, bits, mask, masked: ((value & mask) >>> 0) === value };
};

const overlaps = (a, b) => {
  const mask = a.bits < b.bits ? a.mask : b.mask;
  return ((a.value & mask) >>> 0) === ((b.value & mask) >>> 0);
};

const isPrivate = (p) => {
  const first = p.value >>> 24;
  const second = (p.value >>> 16) & 0xff;
  return first === 10 || (first === 172 && second >= 16 && second <= 31) || (first === 192 && second === 168);
};

// formOf turns the server's settings (or proposal) into the form's fields.
export const formOf = (settings) => {
  const s = settings || {};
  return {
    port: s.Port ? String(s.Port) : '',
    hostname: s.Hostname || '',
    subnet: s.Subnet || '',
    home: (s.Home || []).join(', '),
    dns: (s.DNS || []).join(', '),
    upnp: s.UPnP !== false,
    hour: Number.isInteger(s.UpdateHour) ? s.UpdateHour : DEFAULT_UPDATE_HOUR,
  };
};

// plan 58: the automatic update's hour when none is set (the server's too)
export const DEFAULT_UPDATE_HOUR = 4;

// hourText: 4 -> "04:00".
export const hourText = (h) => String(h).padStart(2, '0') + ':00';

// packageText: a changed package of an update, in words.
export const packageText = (p) => (p.From && p.To ? `${p.Name} ${p.From} → ${p.To}` : p.To ? `${p.Name} ${p.To} (new)` : `${p.Name} ${p.From} (removed)`);

const list = (text) => String(text || '').split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);

// settingsOf is what the form sends.
export const settingsOf = (form) => ({
  Port: Number(form.port),
  Hostname: String(form.hostname || '').trim().toLowerCase(),
  Subnet: String(form.subnet || '').trim(),
  Home: list(form.home),
  DNS: list(form.dns),
  UPnP: !!form.upnp,
  UpdateHour: Number.isInteger(form.hour) ? form.hour : DEFAULT_UPDATE_HOUR,
});

// problemsOf checks the form as the server will: field -> [key, English].
export const problemsOf = (form) => {
  const out = {};
  const s = settingsOf(form);
  if (!Number.isInteger(s.Port) || s.Port < 1024 || s.Port > 65535) {
    out.port = ['vpn.problem.port', 'A port between 1024 and 65535.'];
  } else if (s.Port === 1194) {
    out.port = ['vpn.problem.port1194', '1194 is the port scanners try first for OpenVPN: choose another.'];
  }
  if (!(isIPv4(s.Hostname) || (s.Hostname.length <= 253 && HOSTNAME.test(s.Hostname)))) {
    out.hostname = ['vpn.problem.hostname', 'A name such as vpn.example.org, or the public IPv4 address.'];
  }
  const sub = prefixOf(s.Subnet);
  if (!sub || sub.bits !== 24 || !sub.masked || !isPrivate(sub)) {
    out.subnet = ['vpn.problem.subnet', 'A private network ending in .0/24, such as 10.8.0.0/24.'];
  }
  for (const h of s.Home) {
    const p = prefixOf(h);
    if (!p || !p.masked) {
      out.home = ['vpn.problem.home', 'Networks such as 192.168.1.0/24, separated by commas.'];
      break;
    }
    if (sub && overlaps(p, sub)) {
      out.home = ['vpn.problem.homeOverlap', 'A home network overlaps the tunnel\'s network.'];
      break;
    }
  }
  if (s.DNS.length > 3 || s.DNS.some((d) => !isIPv4(d))) {
    out.dns = ['vpn.problem.dns', 'Up to three IPv4 addresses, separated by commas.'];
  }
  return out;
};

// bytes in words (1024 based, like the monitoring).
export const bytesText = (n) => {
  const v = Number(n) || 0;
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  let x = v;
  while (x >= 1024 && i < units.length - 1) {
    x /= 1024;
    i += 1;
  }
  return (i === 0 ? String(x) : x.toFixed(x < 10 ? 1 : 0)) + ' ' + units[i];
};

// forwardText: what to forward by hand when UPnP is off.
// port: another of the server's ports (the compatibility server's).
export const forwardText = (settings, lanAddress, port) =>
  `UDP ${port || settings.Port} → ${lanAddress || 'this server'}:${port || settings.Port}`;

// stateOf: one word for the server's state.
export const stateOf = (status) => {
  if (!status) return 'loading';
  if (!status.Installed) return 'notInstalled';
  if (!status.Container || !status.Container.Exists) return 'missing';
  if (!status.Container.Running) return 'stopped';
  if (!status.Managed) return 'starting';
  return 'running';
};

// lockText: "ip:1.2.3.4" / "client:<id>" in words.
export const lockLabel = (key, clients) => {
  if (key.startsWith('ip:')) return ['vpn.lock.address', 'Address {{address}}', { address: key.slice(3) }];
  const id = key.slice('client:'.length);
  const c = (clients || []).find((x) => x.ID === id);
  return ['vpn.lock.client', 'Client {{name}}', { name: c ? c.Name : id }];
};
