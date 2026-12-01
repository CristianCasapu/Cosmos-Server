// Fork addition (plan 56): the VPN's routes (src/fork_openvpn.go). Reading
// needs Admin Read; every change and the profile download need Admin with a
// confirmed password (the server answers HTTP008 otherwise, and the sudo
// prompt opens by itself).
import wrap, { type ApiResponse, type ApiFetch } from './wrap';

export type VpnSettings = {
  Port: number;
  Hostname: string;
  Subnet: string;
  Home: string[];
  DNS: string[];
  UPnP: boolean;
  UpdateHour?: number; // plan 58: the hour of the automatic update
};

export type VpnClientRequest = {
  ID?: string;
  Name: string;
  User: string;
  Auth: 'cert' | 'password' | 'password-2fa';
  Traffic: 'home' | 'all';
  Disabled?: boolean;
};

export default function createVpnAPI(apiFetch: ApiFetch) {
  const get = (path: string): Promise<ApiResponse> =>
    wrap(apiFetch('/cosmos/api/vpn' + path, { method: 'GET', headers: { 'Content-Type': 'application/json' } }));
  const post = (path: string, body: unknown = {}, noError = false): Promise<ApiResponse> =>
    wrap(apiFetch('/cosmos/api/vpn' + path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }), noError);

  // profile answers the .ovpn file itself, not JSON
  const profile = async (id: string): Promise<string> => {
    const response = await apiFetch('/cosmos/api/vpn/clients/profile', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ID: id }),
    });
    const text = await response.text();
    if (response.status !== 200) {
      let message = 'The profile could not be downloaded.';
      let code: string | undefined;
      try {
        const parsed = JSON.parse(text);
        message = parsed.message || message;
        code = parsed.code;
      } catch (e) { /* not JSON */ }
      const err: Error & { code?: string; status?: number } = new Error(message);
      err.code = code;
      err.status = response.status;
      throw err;
    }
    return text;
  };

  return {
    status: () => get(''),
    logs: () => get('/logs'),
    install: (settings: VpnSettings) => post('/install', settings, true),
    settings: (settings: VpnSettings) => post('/settings', settings, true),
    uninstall: (forget: boolean) => post('/uninstall', { Forget: forget ? 'forget' : '' }, true),
    restart: () => post('/restart', {}, true),
    unlock: () => post('/unlock', {}, true),
    update: () => post('/update', {}, true), // plan 58: apply the newer image now
    addClient: (c: VpnClientRequest) => post('/clients', c, true),
    editClient: (c: VpnClientRequest) => post('/clients/edit', c, true),
    revokeClient: (id: string) => post('/clients/revoke', { ID: id }, true),
    disconnectClient: (id: string) => post('/clients/disconnect', { ID: id }, true),
    profile,
  };
}
