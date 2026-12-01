// Fork addition (plan 56): the VPN page. Cosmos runs an OpenVPN server in a
// container of its own (src/openvpn on the server): this page installs it
// with proposed settings, manages its clients (each device has its own
// profile; the way it signs in and what it may reach are chosen per client),
// shows the connections and the traffic, and lifts the locks the wrong tries
// made. Its logic without React is utils/vpn.js; it talks to /cosmos/api/vpn.
import * as React from 'react';
import dayjs from 'dayjs';
import {
  Accordion, AccordionDetails, AccordionSummary, Alert, Box, Button, Checkbox, Chip, CircularProgress, Dialog, DialogActions,
  DialogContent, DialogTitle, FormControl, FormControlLabel, FormHelperText, Grid, InputLabel, MenuItem,
  Radio, RadioGroup, Select, Stack, Switch, TextField, Tooltip, Typography, useMediaQuery,
} from '@mui/material';
import {
  CloudDownloadOutlined, DeleteOutlined, DisconnectOutlined, DownOutlined, EditOutlined, PlusOutlined, ReloadOutlined,
  StopOutlined, SyncOutlined, UnlockOutlined,
} from '@ant-design/icons';
import { useTranslation } from 'react-i18next';

import * as API from '../../api';
import MainCard from '../../components/MainCard';
import PrettyTableView from '../../components/tableView/prettyTableView';
import PermissionGuard from '../../components/permissionGuard';
import { PERM_ADMIN } from '../../utils/permissions';
import PlotComponent from '../dashboard/components/plot';
import { formatDate } from '../dashboard/components/utils';
import {
  AUTH_MODES, DEFAULT_UPDATE_HOUR, DEVICE_KINDS, TRAFFIC_MODES, bytesText, formOf, forwardText, hourText, lockLabel, packageText, problemsOf,
  settingsOf, stateOf,
} from '../../utils/vpn';

const POLL_EVERY = 5000;


const STATES = {
  loading: { color: 'default', label: ['vpn.state.loading', 'Reading…'] },
  notInstalled: { color: 'default', label: ['vpn.state.notInstalled', 'Not installed'] },
  missing: { color: 'error', label: ['vpn.state.missing', 'Container missing'] },
  stopped: { color: 'error', label: ['vpn.state.stopped', 'Stopped'] },
  starting: { color: 'warning', label: ['vpn.state.starting', 'Starting'] },
  running: { color: 'success', label: ['vpn.state.running', 'Running'] },
};

const saveFile = (name, text) => {
  const blob = new Blob([text], { type: 'application/x-openvpn-profile' });
  const link = document.createElement('a');
  link.href = URL.createObjectURL(blob);
  link.download = name;
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
};

// The settings form: the same fields for the install and for a change.
// HourField: the hour at which a new image of the server is applied by itself (plan 58).
const HourField = ({ value, onChange, t }) => <FormControl fullWidth>
  <InputLabel>{t('vpn.form.hour', 'Updates of the VPN server applied at')}</InputLabel>
  <Select data-vpn-hour value={Number.isInteger(value) ? value : DEFAULT_UPDATE_HOUR} label={t('vpn.form.hour', 'Updates of the VPN server applied at')}
    onChange={(e) => onChange(Number(e.target.value))}>
    {Array.from({ length: 24 }, (_, h) => <MenuItem key={h} value={h}>{hourText(h)}</MenuItem>)}
  </Select>
  <FormHelperText>{t('vpn.form.hour.help', 'When Cosmos brings a newer OpenVPN, it is applied by itself at this hour (devices reconnect within seconds), or at once from the Update card.')}</FormHelperText>
</FormControl>;

// UpdateCard: a newer image of the server waits (plan 58): what it brings,
// when it is applied, and the button to apply it now.
const UpdateCard = ({ status, busy, run, focused, cardRef, t }) => {
  const u = status.Update;
  const last = status.LastUpdate;
  const from = u.FromAbout || {};
  const to = u.ToAbout || {};
  const hour = Number.isInteger(status.Settings.UpdateHour) ? status.Settings.UpdateHour : DEFAULT_UPDATE_HOUR;
  const setHour = (h) => run('hour', () => API.vpn.settings({ ...settingsOf(formOf(status.Settings)), UpdateHour: h }));
  const changes = (u.Packages || []);
  return <Box ref={cardRef} id="vpn-update" sx={focused ? { borderRadius: 2, outline: '2px solid', outlineColor: 'primary.main', outlineOffset: 4 } : {}}>
    <MainCard title={t('vpn.update.title', 'Update')}>
      <Stack spacing={2}>
        <Typography>
          <strong>OpenVPN:</strong> {from.openvpn || t('vpn.update.unknown', 'not known')} → {to.openvpn}
          {(from.alpine || to.alpine) && <> · <strong>Alpine:</strong> {from.alpine || t('vpn.update.unknown', 'not known')} → {to.alpine}</>}
        </Typography>
        {u.FailedOnce && last && !last.OK && <Alert severity="error">
          {t('vpn.update.failedOnce', 'The last try failed ({{reason}}) and the server runs the version before. It is not tried again by itself: try it now when you are ready.', { reason: last.Reason })}
        </Alert>}
        {!u.FailedOnce && <Stack direction="row" sx={{ alignItems: 'center', flexWrap: 'wrap', gap: 2 }}>
          <Typography>{t('vpn.update.when', 'Applied by itself at')}</Typography>
          <Box sx={{ minWidth: 140 }}>
            <PermissionGuard permission={PERM_ADMIN}>
              <Select size="small" data-vpn-update-hour value={hour} disabled={!!busy} onChange={(e) => setHour(Number(e.target.value))}>
                {Array.from({ length: 24 }, (_, h) => <MenuItem key={h} value={h}>{hourText(h)}</MenuItem>)}
              </Select>
            </PermissionGuard>
          </Box>
        </Stack>}
        <Box>
          <PermissionGuard permission={PERM_ADMIN}>
            <Button data-vpn-update-now variant="contained" startIcon={<CloudDownloadOutlined />} loading={busy === 'update'} disabled={!!busy && busy !== 'update'}
              onClick={() => run('update', () => API.vpn.update())}>
              {t('vpn.update.now', 'Update now')}
            </Button>
          </PermissionGuard>
          <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 1 }}>
            {t('vpn.update.how', 'The server is made again from the new image; devices reconnect by themselves within seconds. If it does not answer within 90 seconds, the version before is put back. The result is also sent as a notification.')}
          </Typography>
        </Box>
        <Accordion disableGutters variant="outlined" defaultExpanded={focused}>
          <AccordionSummary expandIcon={<DownOutlined />}>
            <Typography>{t('vpn.update.changes', 'What OpenVPN changed')}</Typography>
          </AccordionSummary>
          <AccordionDetails>
            {u.Changes ? <Box component="pre" data-vpn-update-changes sx={{ m: 0, maxHeight: 320, overflow: 'auto', fontSize: '0.75rem', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{u.Changes}</Box>
              : <Typography color="text.secondary">{t('vpn.update.noChanges', 'This update does not change OpenVPN itself: it brings the system\'s fixes listed below.')}</Typography>}
            {to.openvpn && <Typography variant="body2" sx={{ mt: 1 }}>
              <a href={'https://github.com/OpenVPN/openvpn/releases/tag/v' + encodeURIComponent(to.openvpn)} target="_blank" rel="noopener noreferrer">
                {t('vpn.update.release', 'OpenVPN {{version}} on GitHub', { version: to.openvpn })}
              </a>
            </Typography>}
          </AccordionDetails>
        </Accordion>
        <Accordion disableGutters variant="outlined">
          <AccordionSummary expandIcon={<DownOutlined />}>
            <Typography>{t('vpn.update.packages', 'Packages that change ({{count}})', { count: changes.length })}</Typography>
          </AccordionSummary>
          <AccordionDetails>
            {changes.length === 0 ? <Typography color="text.secondary">{t('vpn.update.noPackages', 'No package changes.')}</Typography>
              : <Box component="ul" sx={{ m: 0, pl: 2 }}>{changes.map((p) => <li key={p.Name} style={{ overflowWrap: 'anywhere' }}>{packageText(p)}</li>)}</Box>}
          </AccordionDetails>
        </Accordion>
      </Stack>
    </MainCard>
  </Box>;
};

const SettingsFields = ({ form, setForm, proposal, problems, tr, t, lockedSubnet }) => {
  const sources = (proposal && proposal.Sources) || {};
  const field = (name, key, label, help, extra = {}) => (
    <TextField
      fullWidth
      label={tr(label)}
      value={form[name]}
      onChange={(e) => setForm({ ...form, [name]: e.target.value })}
      error={!!problems[name] && String(form[name]).trim() !== ''}
      helperText={problems[name] && String(form[name]).trim() !== '' ? tr(problems[name]) : (sources[key] ? t('vpn.form.proposed', 'Proposed: {{source}}', { source: sources[key] }) : tr(help))}
      {...extra}
    />
  );
  return <Stack spacing={2}>
    {field('hostname', 'Hostname', ['vpn.form.hostname', 'Address the devices connect to'],
      ['vpn.form.hostname.help', 'A name under one of your domains (Cosmos keeps it on the home address, without Cloudflare\'s proxy), or the public IPv4 address.'])}
    {proposal && proposal.Domains && proposal.Domains.length === 0 && <Alert severity="info">
      {t('vpn.form.noDomain', 'No domain where Cosmos manages the records: the profiles will use the public address, and must be downloaded again if it changes.')}
    </Alert>}
    {field('port', 'Port', ['vpn.form.port', 'UDP port'],
      ['vpn.form.port.help', 'A port that is not OpenVPN\'s usual 1194, so that scanners looking for OpenVPN miss it.'], { inputProps: { inputMode: 'numeric' } })}
    <FormControlLabel
      control={<Switch checked={!!form.upnp} onChange={(e) => setForm({ ...form, upnp: e.target.checked })} />}
      label={t('vpn.form.upnp', 'Ask the router to forward the port (UPnP) and publish the name')}
    />
    <HourField value={form.hour} onChange={(hour) => setForm({ ...form, hour })} t={t} />
    {proposal && !proposal.UPnPOn && form.upnp && <Alert severity="warning">
      {t('vpn.form.upnpOff', 'UPnP is switched off in Configuration > Internet: switch it on there, or forward the port by hand in the router.')}
    </Alert>}
    <Accordion data-vpn-advanced disableGutters variant="outlined">
      <AccordionSummary expandIcon={<DownOutlined />}>
        <Typography>{t('vpn.form.advanced', 'Networks and DNS (advanced)')}</Typography>
      </AccordionSummary>
      <AccordionDetails>
        <Stack spacing={2}>
          {field('subnet', 'Subnet', ['vpn.form.subnet', 'Tunnel network'],
            ['vpn.form.subnet.help', 'The private network the devices get their VPN addresses from. It cannot change while there are clients.'],
            { disabled: lockedSubnet })}
          {field('home', 'Home', ['vpn.form.home', 'Home networks'],
            ['vpn.form.home.help', 'What a "home network only" client may reach, separated by commas.'])}
          {field('dns', 'DNS', ['vpn.form.dns', 'DNS servers for the devices'],
            ['vpn.form.dns.help', 'Usually the router. Leave it empty to keep the devices\' own.'])}
        </Stack>
      </AccordionDetails>
    </Accordion>
  </Stack>;
};

const ClientDialog = ({ open, onClose, onSaved, client, users, compatActive, tr, t }) => {
  const [form, setForm] = React.useState({ Name: '', User: '', Auth: 'password-2fa', Traffic: 'home', Disabled: false, Compat: false });
  const [error, setError] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  React.useEffect(() => {
    if (!open) return;
    setError('');
    if (client) {
      setForm({ ID: client.ID, Name: client.Name, User: client.User || '', Auth: client.Auth, Traffic: client.Traffic, Disabled: !!client.Disabled, Compat: !!client.Compat });
    } else {
      const first = (users || [])[0];
      setForm({ Name: '', User: first ? first.Nickname : '', Auth: first && first.Has2FA ? 'password-2fa' : 'password', Traffic: 'home', Disabled: false, Compat: false });
    }
  }, [open, client]);
  const user = (users || []).find((u) => u.Nickname === form.User);
  const no2FA = form.Auth === 'password-2fa' && user && !user.Has2FA;
  const save = () => {
    setBusy(true);
    setError('');
    const call = client ? API.vpn.editClient(form) : API.vpn.addClient(form);
    call.then((res) => onSaved(res.data, !client))
      .catch((e) => setError((e && e.message) || t('vpn.client.failed', 'The client could not be saved.')))
      .finally(() => setBusy(false));
  };
  return <Dialog open={open} onClose={onClose} fullWidth maxWidth="sm">
    <DialogTitle>{client ? t('vpn.client.edit', 'Change the client') : t('vpn.client.add', 'Add a device')}</DialogTitle>
    <DialogContent>
      <Stack spacing={2} sx={{ mt: 1 }}>
        <TextField label={t('vpn.client.name', 'Name of the device')} value={form.Name} onChange={(e) => setForm({ ...form, Name: e.target.value })}
          helperText={t('vpn.client.name.help', 'For you only, such as "Phone of Ana" or "Router at the cottage".')} fullWidth autoFocus />
        {!client && <FormControl>
          <Typography variant="subtitle1">{t('vpn.client.kind', 'Kind of device')}</Typography>
          <RadioGroup value={form.Compat ? 'compat' : 'modern'} onChange={(e) => setForm({ ...form, Compat: e.target.value === 'compat' })}>
            {Object.entries(DEVICE_KINDS).map(([value, kind]) => (
              <FormControlLabel key={value} value={value} control={<Radio />}
                label={<Box><Typography>{tr(kind.label)}</Typography><Typography variant="caption" color="text.secondary">{tr(kind.help)}</Typography></Box>} />
            ))}
          </RadioGroup>
        </FormControl>}
        {!client && form.Compat && !compatActive && <Alert severity="info">
          {t('vpn.client.compatFirst', 'The first older device starts the compatibility server on a port of its own (asked of the router with UPnP): the VPN server restarts once and connected devices reconnect by themselves.')}
        </Alert>}
        {client && client.Compat && <Typography variant="body2" color="text.secondary">
          {tr(DEVICE_KINDS.compat.label)}: {t('vpn.client.compatKept', 'the kind of a device stays; for the other kind, add a new device.')}
        </Typography>}
        <FormControl>
          <Typography variant="subtitle1">{t('vpn.client.auth', 'How it signs in')}</Typography>
          <RadioGroup value={form.Auth} onChange={(e) => setForm({ ...form, Auth: e.target.value })}>
            {Object.entries(AUTH_MODES).map(([value, mode]) => (
              <FormControlLabel key={value} value={value} control={<Radio />}
                label={<Box><Typography>{tr(mode.label)}</Typography><Typography variant="caption" color="text.secondary">{tr(mode.help)}</Typography></Box>} />
            ))}
          </RadioGroup>
        </FormControl>
        {form.Auth !== 'cert' && <FormControl fullWidth>
          <InputLabel>{t('vpn.client.user', 'Cosmos user')}</InputLabel>
          <Select value={form.User} label={t('vpn.client.user', 'Cosmos user')} onChange={(e) => setForm({ ...form, User: e.target.value })}>
            {(users || []).map((u) => <MenuItem key={u.Nickname} value={u.Nickname}>
              {u.Nickname}{u.Has2FA ? '' : ' — ' + t('vpn.client.no2FA', 'no 2FA')}
            </MenuItem>)}
          </Select>
          <FormHelperText error={!!no2FA}>
            {no2FA ? t('vpn.client.no2FA.help', 'This user has no 2FA set up: set it up in the user\'s settings first, or choose "Certificate + password".')
              : t('vpn.client.user.help', 'The device signs in with this user\'s Cosmos password.')}
          </FormHelperText>
        </FormControl>}
        <FormControl>
          <Typography variant="subtitle1">{t('vpn.client.traffic', 'What goes through the VPN')}</Typography>
          <RadioGroup value={form.Traffic} onChange={(e) => setForm({ ...form, Traffic: e.target.value })}>
            {Object.entries(TRAFFIC_MODES).map(([value, mode]) => (
              <FormControlLabel key={value} value={value} control={<Radio />}
                label={<Box><Typography>{tr(mode.label)}</Typography><Typography variant="caption" color="text.secondary">{tr(mode.help)}</Typography></Box>} />
            ))}
          </RadioGroup>
        </FormControl>
        {client && <FormControlLabel control={<Checkbox checked={form.Disabled} onChange={(e) => setForm({ ...form, Disabled: e.target.checked })} />}
          label={t('vpn.client.disabled', 'Disabled: refused until enabled again (the profile stays valid)')} />}
        {client && (client.Auth !== form.Auth || (client.User || '') !== form.User) && <Alert severity="info">
          {t('vpn.client.authChanged', 'A different way to sign in needs the new profile on the device: download it after saving. Saving restarts the VPN server: every device reconnects and signs in again.')}
        </Alert>}
        {error && <Alert severity="error">{error}</Alert>}
      </Stack>
    </DialogContent>
    <DialogActions>
      <Button onClick={onClose}>{t('global.cancelAction')}</Button>
      <Button variant="contained" loading={busy} disabled={!form.Name.trim() || (form.Auth !== 'cert' && !form.User) || !!no2FA} onClick={save}>
        {t('vpn.client.save', 'Save')}
      </Button>
    </DialogActions>
  </Dialog>;
};

const Traffic = ({ clients, t }) => {
  const [slot, setSlot] = React.useState('latest');
  const [zoom, setZoom] = React.useState({ xaxis: {} });
  const [who, setWho] = React.useState('all');
  const [metrics, setMetrics] = React.useState(null);
  React.useEffect(() => {
    let live = true;
    let timer = null;
    const load = () => {
      const keys = ['cosmos.vpn.rx.' + who, 'cosmos.vpn.tx.' + who];
      API.metrics.get(keys).then((res) => {
        if (!live) return;
        const found = {};
        (res.data || []).forEach((m) => { found[m.Key] = m; });
        setMetrics(found);
      }).catch(() => live && setMetrics({}))
        .finally(() => { if (live) timer = setTimeout(load, 15000); });
    };
    load();
    return () => { live = false; clearTimeout(timer); };
  }, [who]);
  const xAxis = [];
  if (slot === 'latest') for (let i = 0; i < 100; i++) xAxis.unshift(i);
  else if (slot === 'hourly') for (let i = 0; i < 48; i++) { const d = new Date(); d.setHours(d.getHours() - i, 0, 0); xAxis.unshift(formatDate(d, true)); }
  else for (let i = 0; i < 30; i++) { const d = new Date(); d.setDate(d.getDate() - i); xAxis.unshift(formatDate(d)); }
  const data = metrics ? [metrics['cosmos.vpn.rx.' + who], metrics['cosmos.vpn.tx.' + who]].filter(Boolean) : [];
  return <MainCard title={t('vpn.traffic.title', 'Traffic')}>
    <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1} sx={{ mb: 2, alignItems: { sm: 'center' } }}>
      <Select size="small" value={who} onChange={(e) => setWho(e.target.value)} sx={{ minWidth: 200 }}>
        <MenuItem value="all">{t('vpn.traffic.allDevices', 'All devices')}</MenuItem>
        {(clients || []).filter((c) => !c.Revoked).map((c) => <MenuItem key={c.ID} value={c.ID}>{c.Name}</MenuItem>)}
      </Select>
      {['latest', 'hourly', 'daily'].map((s) => <Button key={s} size="small" onClick={() => { setSlot(s); setZoom({ xaxis: {} }); }}
        color={slot === s ? 'primary' : 'secondary'} variant={slot === s ? 'outlined' : 'text'}>{t('navigation.monitoring.' + s)}</Button>)}
    </Stack>
    {!metrics && <CircularProgress />}
    {metrics && data.length === 0 && <Typography color="text.secondary">
      {t('vpn.traffic.none', 'No traffic measured yet: it appears here a minute after a device sends something.')}
    </Typography>}
    {data.length > 0 && <PlotComponent xAxis={xAxis} zoom={zoom} setZoom={setZoom} slot={slot} title={t('vpn.traffic.chart', 'Received from and sent to the devices')} data={data} />}
  </MainCard>;
};

const VpnPage = ({ focus }) => {
  const { t } = useTranslation();
  const tr = (entry) => t(entry[0], entry[1], entry[2] || {});
  const [status, setStatus] = React.useState(null);
  const [loadError, setLoadError] = React.useState('');
  const [form, setForm] = React.useState(null);
  const [busy, setBusy] = React.useState('');
  const [message, setMessage] = React.useState(null);
  const [settingsOpen, setSettingsOpen] = React.useState(false);
  const [clientDialog, setClientDialog] = React.useState(null); // {client} or {} for a new one
  const [confirm, setConfirm] = React.useState(null);
  const [uninstallOpen, setUninstallOpen] = React.useState(false);
  const [forget, setForget] = React.useState('');
  const [logs, setLogs] = React.useState(null);
  // plan 58: /cosmos-ui/vpn/update (an update's notification) scrolls to the Update card once
  const updateRef = React.useRef(null);
  const [focused, setFocused] = React.useState(false);
  // the buttons of a device's row: small on a desktop; on a phone the skin
  // gives normal buttons the 44 px a finger needs (it keeps small ones at 30)
  const rowSize = useMediaQuery((theme) => theme.breakpoints.up('md')) ? 'small' : 'medium';

  const refresh = () => API.vpn.status()
    .then((res) => {
      setStatus(res.data);
      setLoadError('');
      setForm((f) => f || formOf(res.data.Installed ? res.data.Settings : res.data.Proposal.Settings));
    })
    .catch((e) => setLoadError((e && e.message) || t('vpn.loadFailed', 'The state of the VPN could not be read.')));

  React.useEffect(() => {
    if (focus !== 'update' || focused || !status || !updateRef.current) return;
    setFocused(true);
    updateRef.current.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }, [focus, status, focused]);

  React.useEffect(() => {
    refresh();
    const poll = setInterval(refresh, POLL_EVERY);
    return () => clearInterval(poll);
  }, []);

  const state = stateOf(status);
  const problems = form ? problemsOf(form) : {};
  const clients = (status && status.Clients) || [];
  const active = clients.filter((c) => !c.Revoked);
  const locks = Object.entries((status && status.Locks) || {});

  const run = (name, call, done) => {
    setBusy(name);
    setMessage(null);
    return call()
      .then((res) => {
        const warnings = (res && res.data && res.data.warnings) || [];
        setMessage(warnings.length ? { severity: 'warning', text: warnings.join(' ') } : { severity: 'success', text: t('vpn.done', 'Done.') });
        if (done) done(res);
        return refresh();
      })
      .catch((e) => setMessage({ severity: 'error', text: (e && e.message) || t('vpn.failed', 'It did not work.') }))
      .finally(() => setBusy(''));
  };

  const download = (c) => run('profile-' + c.ID, () => API.vpn.profile(c.ID).then((text) => {
    saveFile(c.ID + '.ovpn', text);
    return { data: {} };
  }));

  if (!status && !loadError) return <Box sx={{ display: 'flex', justifyContent: 'center', mt: 10 }}><CircularProgress /></Box>;

  return <Stack spacing={3} sx={{ maxWidth: 1200, mx: 'auto' }}>
    <Stack direction="row" spacing={2} sx={{ alignItems: 'center', flexWrap: 'wrap' }}>
      <Typography variant="h3">{t('vpn.title', 'VPN')}</Typography>
      <Chip color={STATES[state].color} label={tr(STATES[state].label)} />
    </Stack>
    <Typography color="text.secondary">
      {t('vpn.intro', 'Reach the home network from anywhere, through an OpenVPN server Cosmos runs and manages. Each device gets its own profile; a lost device is revoked alone.')}
    </Typography>
    {loadError && <Alert severity="error">{loadError}</Alert>}
    {message && <Alert severity={message.severity} onClose={() => setMessage(null)}>{message.text}</Alert>}

    {status && !status.Installed && form && <MainCard title={t('vpn.install.title', 'Install the VPN')}>
      <Stack spacing={2}>
        <Typography>
          {t('vpn.install.what', 'Cosmos downloads its OpenVPN image, makes the keys, starts the server in a container of its own and, with UPnP, opens its port on the router. Everything below is proposed from this server: change only what you need.')}
        </Typography>
        <SettingsFields form={form} setForm={setForm} proposal={status.Proposal} problems={problems} tr={tr} t={t} />
        <Alert severity="info">
          {t('vpn.install.protection', 'Protection: without a device\'s own key, the server does not answer at all, so a scan of the port sees nothing; five wrong passwords or 2FA codes lock the address and the device for 30 minutes and are reported under Security.')}
        </Alert>
        {!status.ImageReady && <Alert severity="warning">
          {t('vpn.install.noImage', 'This build of Cosmos does not name a published VPN image yet: the install is possible from the next update.')}
        </Alert>}
        <Box>
          <PermissionGuard permission={PERM_ADMIN}>
            <Button variant="contained" loading={busy === 'install'} disabled={Object.keys(problems).length > 0 || !!busy || !status.ImageReady}
              onClick={() => run('install', () => API.vpn.install(settingsOf(form)))}>
              {t('vpn.install.button', 'Install')}
            </Button>
          </PermissionGuard>
        </Box>
      </Stack>
    </MainCard>}

    {status && status.Installed && focus === 'update' && !status.Update && <Alert severity={status.LastUpdate && !status.LastUpdate.OK ? 'error' : 'info'}>
      {!status.LastUpdate ? t('vpn.update.none', 'No update is waiting: the VPN server runs the newest image this Cosmos has.')
        : status.LastUpdate.OK ? t('vpn.update.lastOk', 'No update is waiting. The last one, on {{date}}, brought OpenVPN {{version}}.', { date: dayjs.unix(status.LastUpdate.At).format('L LT'), version: status.LastUpdate.ToVersion })
          : t('vpn.update.lastFailed', 'The last update, on {{date}}, failed: {{reason}}', { date: dayjs.unix(status.LastUpdate.At).format('L LT'), reason: status.LastUpdate.Reason })}
    </Alert>}
    {status && status.Installed && status.Update && <UpdateCard status={status} busy={busy} run={run} focused={focus === 'update'} cardRef={updateRef} t={t} />}

    {status && status.Installed && <>
      <MainCard title={t('vpn.server.title', 'Server')}>
        <Grid container spacing={2}>
          <Grid size={{ xs: 12, md: 6 }}>
            <Stack spacing={1}>
              <Typography><strong>{t('vpn.server.address', 'Address')}:</strong> <span style={{ overflowWrap: 'anywhere' }}>{status.Settings.Hostname}</span>, UDP {status.Settings.Port}</Typography>
              <Typography><strong>{t('vpn.server.tunnel', 'Tunnel network')}:</strong> {status.Settings.Subnet}</Typography>
              <Typography><strong>{t('vpn.server.home', 'Home networks')}:</strong> {(status.Settings.Home || []).join(', ') || '—'}</Typography>
              {status.CompatActive && <Typography>
                <strong>{t('vpn.server.compat', 'Older devices')}:</strong> UDP {status.Settings.CompatPort}, {status.Settings.CompatSubnet}
              </Typography>}
              <Typography><strong>{t('vpn.server.image', 'Image')}:</strong> <span style={{ overflowWrap: 'anywhere' }}>{status.Container.Image || '—'}</span></Typography>
            </Stack>
          </Grid>
          <Grid size={{ xs: 12, md: 6 }}>
            <Stack spacing={1}>
              {status.Settings.UPnP && status.Exposed && <Alert severity="success">
                {t('vpn.server.forwarded', 'The router is asked to forward UDP {{port}} to this server.', { port: status.Exposed.AssignedPort || status.Exposed.ExternalPort || status.Settings.Port })}
              </Alert>}
              {status.Settings.UPnP && !status.Exposed && <Alert severity="warning">
                {t('vpn.server.notForwarded', 'The router has not been asked for the port yet: save the settings again, or forward it by hand.')}
              </Alert>}
              {!status.Settings.UPnP && <Alert severity="info">
                {t('vpn.server.forwardByHand', 'Forward this in the router: {{rule}}.', { rule: forwardText(status.Settings) })}
              </Alert>}
              {status.CompatActive && status.Settings.UPnP && status.ExposedCompat && <Alert severity="success">
                {t('vpn.server.compatForwarded', 'The router is asked to forward UDP {{port}} to this server, for the older devices.', { port: status.ExposedCompat.AssignedPort || status.ExposedCompat.ExternalPort || status.Settings.CompatPort })}
              </Alert>}
              {status.CompatActive && status.Settings.UPnP && !status.ExposedCompat && <Alert severity="warning">
                {t('vpn.server.compatNotForwarded', 'The router has not been asked for the older devices\' port yet: save the settings again, or forward it by hand.')}
              </Alert>}
              {status.CompatActive && !status.Settings.UPnP && <Alert severity="info">
                {t('vpn.server.compatForwardByHand', 'For the older devices, forward this too: {{rule}}.', { rule: forwardText(status.Settings, '', status.Settings.CompatPort) })}
              </Alert>}
              {state === 'stopped' && <Alert severity="error">{t('vpn.server.stoppedHelp', 'The container is stopped: restart it, and look at its log if it stops again.')}</Alert>}
            </Stack>
          </Grid>
        </Grid>
        <Stack direction="row" spacing={1} sx={{ mt: 2, flexWrap: 'wrap', gap: 1 }}>
          <PermissionGuard permission={PERM_ADMIN}>
            <Button data-vpn-settings variant="outlined" startIcon={<EditOutlined />} onClick={() => { setForm(formOf(status.Settings)); setSettingsOpen(true); }}>
              {t('vpn.server.settings', 'Settings')}
            </Button>
          </PermissionGuard>
          <PermissionGuard permission={PERM_ADMIN}>
            <Button variant="outlined" startIcon={<ReloadOutlined />} loading={busy === 'restart'} onClick={() => run('restart', () => API.vpn.restart())}>
              {t('vpn.server.restart', 'Restart')}
            </Button>
          </PermissionGuard>
          <Button variant="outlined" startIcon={<SyncOutlined />} onClick={() => API.vpn.logs().then((r) => setLogs(r.data)).catch((e) => setLogs(e.message))}>
            {t('vpn.server.log', 'Log')}
          </Button>
          <PermissionGuard permission={PERM_ADMIN}>
            <Button variant="outlined" color="error" startIcon={<DeleteOutlined />} onClick={() => { setForget(''); setUninstallOpen(true); }}>
              {t('vpn.server.uninstall', 'Uninstall')}
            </Button>
          </PermissionGuard>
        </Stack>
        {locks.length > 0 && <Alert severity="warning" sx={{ mt: 2 }}
          action={<PermissionGuard permission={PERM_ADMIN}><Button color="inherit" size="small" startIcon={<UnlockOutlined />}
            onClick={() => run('unlock', () => API.vpn.unlock())}>{t('vpn.lock.lift', 'Lift the locks')}</Button></PermissionGuard>}>
          {t('vpn.lock.title', 'Locked after wrong tries:')} {locks.map(([key, until]) => tr(lockLabel(key, clients)) + ' (' + t('vpn.lock.until', 'until {{time}}', { time: dayjs.unix(until).format('LT') }) + ')').join(', ')}
        </Alert>}
        {logs !== null && <Box component="pre" sx={{ mt: 2, p: 1, maxHeight: 300, overflow: 'auto', fontSize: '0.75rem', bgcolor: 'action.hover', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{logs}</Box>}
      </MainCard>

      <MainCard title={t('vpn.clients.title', 'Devices')}>
        {active.length === 0 && <Typography sx={{ mb: 2 }}>{t('vpn.clients.none', 'No device yet. Add one, download its profile and import it in the OpenVPN Connect app (phones, computers) or in the router.')}</Typography>}
        <PrettyTableView
          isLoading={false}
          data={clients}
          getKey={(c) => c.ID}
          buttons={[
            <PermissionGuard key="add" permission={PERM_ADMIN}>
              <Button data-vpn-add variant="contained" startIcon={<PlusOutlined />} onClick={() => setClientDialog({})}>{t('vpn.client.add', 'Add a device')}</Button>
            </PermissionGuard>,
          ]}
          columns={[
            {
              title: t('vpn.clients.name', 'Device'),
              search: (c) => c.Name + ' ' + (c.User || ''),
              field: (c) => <Stack spacing={0.5}>
                <Stack direction="row" sx={{ alignItems: 'center', flexWrap: 'wrap', gap: 1 }}>
                  <strong style={{ overflowWrap: 'anywhere', textDecoration: c.Revoked ? 'line-through' : 'none' }}>{c.Name}</strong>
                  {c.Compat && <Tooltip title={tr(DEVICE_KINDS.compat.help)}><Chip size="small" variant="outlined" label={t('vpn.clients.compat', 'Older router')} /></Tooltip>}
                </Stack>
                <Typography variant="caption" color="text.secondary">{c.Address}{c.User ? ' · ' + c.User : ''}</Typography>
              </Stack>,
            },
            {
              title: t('vpn.clients.signin', 'Signs in with'),
              screenMin: 'md',
              field: (c) => <Tooltip title={tr(AUTH_MODES[c.Auth].help)}><Chip size="small" variant="outlined" label={tr(AUTH_MODES[c.Auth].label)} /></Tooltip>,
            },
            {
              title: t('vpn.clients.traffic', 'Traffic'),
              screenMin: 'sm',
              field: (c) => <Tooltip title={tr(TRAFFIC_MODES[c.Traffic].help)}><Chip size="small" variant="outlined" label={tr(TRAFFIC_MODES[c.Traffic].label)} /></Tooltip>,
            },
            {
              title: t('vpn.clients.state', 'State'),
              field: (c) => c.Revoked ? <Chip size="small" color="default" label={t('vpn.clients.revoked', 'Revoked')} />
                : c.Disabled ? <Chip size="small" color="warning" label={t('vpn.clients.disabled', 'Disabled')} />
                  : c.Connected ? <Tooltip title={t('vpn.clients.bytes', 'Received {{in}}, sent {{out}} in this connection', { in: bytesText(c.BytesIn), out: bytesText(c.BytesOut) })}>
                    <Chip size="small" color="success" label={t('vpn.clients.connected', 'Connected')} /></Tooltip>
                    : <Chip size="small" variant="outlined" label={t('vpn.clients.offline', 'Not connected')} />,
            },
            {
              title: '',
              style: { textAlign: 'right' },
              field: (c) => c.Revoked ? null : <Stack direction="row" spacing={0.5} sx={{ justifyContent: 'flex-end', flexWrap: 'wrap', gap: 0.5 }}>
                <PermissionGuard permission={PERM_ADMIN}>
                  <Tooltip title={t('vpn.clients.download.tip', 'The profile holds the device\'s keys: send it only to the device, never by e-mail or chat.')}>
                    <Button size={rowSize} variant="outlined" startIcon={<CloudDownloadOutlined />} loading={busy === 'profile-' + c.ID} onClick={() => download(c)}>
                      {t('vpn.clients.download', 'Profile')}
                    </Button>
                  </Tooltip>
                </PermissionGuard>
                <PermissionGuard permission={PERM_ADMIN}>
                  <Button size={rowSize} variant="outlined" startIcon={<EditOutlined />} onClick={() => setClientDialog({ client: c })}>{t('vpn.clients.edit', 'Change')}</Button>
                </PermissionGuard>
                {c.Connected && <PermissionGuard permission={PERM_ADMIN}>
                  <Button size={rowSize} variant="outlined" startIcon={<DisconnectOutlined />} onClick={() => run('kill', () => API.vpn.disconnectClient(c.ID))}>
                    {t('vpn.clients.disconnect', 'Disconnect')}
                  </Button>
                </PermissionGuard>}
                <PermissionGuard permission={PERM_ADMIN}>
                  <Button data-vpn-revoke size={rowSize} variant="outlined" color="error" startIcon={<StopOutlined />} onClick={() => setConfirm(c)}>{t('vpn.clients.revoke', 'Revoke')}</Button>
                </PermissionGuard>
              </Stack>,
            },
          ]}
        />
      </MainCard>

      <MainCard title={t('vpn.sessions.title', 'Connections')}>
        <PrettyTableView
          isLoading={false}
          data={[...(status.Open || []).map((s) => ({ ...s, open: true })), ...(status.Recent || [])]}
          getKey={(s) => s.ClientID + s.Since + (s.open ? 'o' : 'e')}
          empty={t('vpn.sessions.none', 'No connection since Cosmos started.')}
          columns={[
            { title: t('vpn.sessions.device', 'Device'), search: (s) => (s.Name || s.ClientID) + ' ' + s.RealAddress, field: (s) => <strong style={{ overflowWrap: 'anywhere' }}>{s.Name || s.ClientID}</strong> },
            { title: t('vpn.sessions.from', 'From'), field: (s) => <span style={{ overflowWrap: 'anywhere' }}>{s.RealAddress}</span> },
            { title: t('vpn.sessions.since', 'Since'), screenMin: 'md', field: (s) => dayjs.unix(s.Since).format('L LT') },
            { title: t('vpn.sessions.until', 'Until'), screenMin: 'md', field: (s) => (s.open ? <Chip size="small" color="success" label={t('vpn.sessions.now', 'now')} /> : dayjs.unix(s.Ended).format('L LT')) },
            { title: t('vpn.sessions.traffic', 'Received / sent'), screenMin: 'sm', field: (s) => bytesText(s.BytesIn) + ' / ' + bytesText(s.BytesOut) },
          ]}
        />
      </MainCard>

      <Traffic clients={clients} t={t} />
    </>}

    <Dialog open={settingsOpen} onClose={() => setSettingsOpen(false)} fullWidth maxWidth="sm">
      <DialogTitle>{t('vpn.settings.title', 'VPN settings')}</DialogTitle>
      <DialogContent>
        <Box sx={{ mt: 1 }}>
          {form && <SettingsFields form={form} setForm={setForm} proposal={status && status.Proposal} problems={problems} tr={tr} t={t} lockedSubnet={active.length > 0} />}
          {status && form && Number(form.port) !== status.Settings.Port && <Alert severity="warning" sx={{ mt: 2 }}>
            {t('vpn.settings.newPort', 'A new port restarts the server and every device needs its profile again.')}
          </Alert>}
          {status && form && form.hostname.trim().toLowerCase() !== status.Settings.Hostname && <Alert severity="warning" sx={{ mt: 2 }}>
            {t('vpn.settings.newAddress', 'A new address: every device needs its profile again.')}
          </Alert>}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={() => setSettingsOpen(false)}>{t('global.cancelAction')}</Button>
        <Button variant="contained" loading={busy === 'settings'} disabled={Object.keys(problems).length > 0}
          onClick={() => run('settings', () => API.vpn.settings(settingsOf(form)), () => setSettingsOpen(false))}>
          {t('vpn.client.save', 'Save')}
        </Button>
      </DialogActions>
    </Dialog>

    <ClientDialog open={!!clientDialog} client={clientDialog && clientDialog.client} users={status && status.Proposal && status.Proposal.Users}
      compatActive={!!(status && status.CompatActive)} tr={tr} t={t} onClose={() => setClientDialog(null)}
      onSaved={(data, isNew) => {
        setClientDialog(null);
        setMessage({ severity: 'success', text: isNew ? t('vpn.client.added', 'Added. Download its profile and import it on the device.') : t('vpn.done', 'Done.') });
        refresh();
      }} />

    <Dialog open={!!confirm} onClose={() => setConfirm(null)}>
      <DialogTitle>{t('vpn.revoke.title', 'Revoke {{name}}?', { name: confirm ? confirm.Name : '' })}</DialogTitle>
      <DialogContent>
        <Typography>{t('vpn.revoke.what', 'Its profile stops working for good and its connection ends now. To let the device in again, add it as a new device.')}</Typography>
      </DialogContent>
      <DialogActions>
        <Button onClick={() => setConfirm(null)}>{t('global.cancelAction')}</Button>
        <Button color="error" variant="contained" onClick={() => { const c = confirm; setConfirm(null); run('revoke', () => API.vpn.revokeClient(c.ID)); }}>
          {t('vpn.clients.revoke', 'Revoke')}
        </Button>
      </DialogActions>
    </Dialog>

    <Dialog open={uninstallOpen} onClose={() => setUninstallOpen(false)} fullWidth maxWidth="sm">
      <DialogTitle>{t('vpn.uninstall.title', 'Uninstall the VPN?')}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          <Typography>{t('vpn.uninstall.what', 'The server stops, its container and network are removed and its port is closed on the router. The keys and the devices are kept: installing again brings them back, and their profiles work again.')}</Typography>
          <TextField label={t('vpn.uninstall.forget', 'To also delete the keys and every device for good, type forget')} value={forget} onChange={(e) => setForget(e.target.value)} fullWidth />
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={() => setUninstallOpen(false)}>{t('global.cancelAction')}</Button>
        <Button color="error" variant="contained" disabled={forget !== '' && forget !== 'forget'}
          onClick={() => { setUninstallOpen(false); run('uninstall', () => API.vpn.uninstall(forget === 'forget'), () => setForm(null)); }}>
          {forget === 'forget' ? t('vpn.uninstall.buttonForget', 'Uninstall and delete the keys') : t('vpn.uninstall.button', 'Uninstall')}
        </Button>
      </DialogActions>
    </Dialog>
  </Stack>;
};

export default VpnPage;
