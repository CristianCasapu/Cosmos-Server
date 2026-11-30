import createAuthAPI from './authentication';
import createUsersAPI from './users';
import createConfigAPI from './config';
import createDockerAPI from './docker';
import createMarketAPI from './market';
import createConstellationAPI from './constellation';
import createMetricsAPI from './metrics';
import createStorageAPI from './storage';
import createCronAPI from './cron';
import createRcloneAPI from './rclone';
import createBackupsAPI from './backup';
import createApiTokensAPI from './apiTokens';
import createOpenIDAPI from './openid';
import createZonesAPI from './zones';
import createGroupsAPI from './groups';
import createDeploymentsAPI from './deployments';
import createDatabasesAPI from './databases';
import createSeaweedFSAPI from './seaweedfs';
import createRegistryAPI from './registry';
import createFunctionsAPI from './functions';
import createCIAPI from './ci';
import createShieldAPI from './shield';
import createStateAPI from './state';
import createSecurityAPI from './security'; // Fork addition: security dashboard
import createVpnAPI from './vpn'; // Fork addition (plan 56): the VPN
import createNotificationsAPI from './notifications'; // Fork addition: the notifications page
import createReachWatchAPI from './reachWatch'; // Fork addition: the watch of the reachability from the internet
import createSignInAPI from './signIn'; // Fork addition (plan 45): the sign-in details of apps
import createUrlCheckAPI from './urlCheck'; // Fork addition (plan 44): does an app accept its address
import createTelegramMessagesAPI from './telegramMessages'; // Fork addition (plan 48): the Telegram messages' samples

import * as authDemo from './authentication.demo';
import * as usersDemo from './users.demo';
import * as configDemo from './config.demo';
import * as dockerDemo from './docker.demo';
import * as indexDemo from './index.demo';
import * as marketDemo from './market.demo';
import * as constellationDemo from './constellation.demo';
import * as metricsDemo from './metrics.demo';
import * as storageDemo from './storage.demo';
import * as cronDemo from './cron.demo';
import * as backupDemo from './backup.demo';
import * as zonesDemo from './zones.demo';
import * as shieldDemo from './shield.demo';
import * as apiTokensDemo from './apiTokens.demo';
import * as rcloneDemo from './rclone.demo';

import wrap from './wrap';
import { createApiClient } from './client';
import { redirectToLocal } from '../utils/indexs';
import { shareSessionCheck } from '../utils/sessionCheck'; // Fork addition

export let CPU_ARCH = 'amd64';
export let CPU_AVX = true;

export let HOME_BACKGROUND;
export let PRIMARY_COLOR;
export let SECONDARY_COLOR;

export let FIRST_LOAD = false;

// --- SDK entry point ---
export function createClient({ baseUrl, token }) {
  const { apiFetch, createWs } = createApiClient(baseUrl, token);

  const client = {
    auth: createAuthAPI(apiFetch),
    users: createUsersAPI(apiFetch),
    config: createConfigAPI(apiFetch),
    docker: createDockerAPI(apiFetch, createWs),
    market: createMarketAPI(apiFetch),
    constellation: createConstellationAPI(apiFetch),
    metrics: createMetricsAPI(apiFetch),
    storage: createStorageAPI(apiFetch),
    cron: createCronAPI(apiFetch, createWs),
    rclone: createRcloneAPI(apiFetch),
    backups: createBackupsAPI(apiFetch),
    apiTokens: createApiTokensAPI(apiFetch),
    openid: createOpenIDAPI(apiFetch),
    zones: createZonesAPI(apiFetch),
    groups: createGroupsAPI(apiFetch),
    deployments: createDeploymentsAPI(apiFetch),
    databases: createDatabasesAPI(apiFetch),
    seaweedfs: createSeaweedFSAPI(apiFetch),
    registry: createRegistryAPI(apiFetch),
    functions: createFunctionsAPI(apiFetch),
    ci: createCIAPI(apiFetch),
    shield: createShieldAPI(apiFetch),
    state: createStateAPI(apiFetch),
    security: createSecurityAPI(apiFetch), // Fork addition: security dashboard
    vpn: createVpnAPI(apiFetch), // Fork addition (plan 56)
    notifications: createNotificationsAPI(apiFetch), // Fork addition: the notifications page
    reachWatch: createReachWatchAPI(apiFetch), // Fork addition: the watch of the reachability from the internet
    signIn: createSignInAPI(apiFetch), // Fork addition (plan 45)
    urlCheck: createUrlCheckAPI(apiFetch), // Fork addition (plan 44)
    telegramMessages: createTelegramMessagesAPI(apiFetch), // Fork addition (plan 48)

    getStatus: () => {
      return wrap(apiFetch('/cosmos/api/status', {
        method: 'GET',
        headers: {
          'Content-Type': 'application/json'
        }
      }));
    },

    isOnline: () => {
      return apiFetch('/cosmos/api/status', {
        method: 'GET',
        headers: {
          'Content-Type': 'application/json'
        }
      }).then(async (response) => {
        let rep;
        try {
          rep = await response.json();
        } catch {
          throw new Error('Server error');
        }
        if (response.status == 200) {
          return rep;
        }
        const e = new Error(rep.message);
        e.status = response.status;
        throw e;
      });
    },

    checkHost: (host) => {
      return apiFetch('/cosmos/api/dns-check?url=' + host, {
        method: 'GET',
        headers: {
          'Content-Type': 'application/json'
        }
      }).then(async (response) => {
        let rep;
        try {
          rep = await response.json();
        } catch {
          throw new Error('Server error');
        }
        if (response.status == 200) {
          return rep;
        }
        const e = new Error(rep.message);
        e.status = response.status;
        e.message = rep.message;
        throw e;
      });
    },

    getDNS: (host) => {
      return apiFetch('/cosmos/api/dns?url=' + host, {
        method: 'GET',
        headers: {
          'Content-Type': 'application/json'
        }
      }).then(async (response) => {
        let rep;
        try {
          rep = await response.json();
        } catch {
          throw new Error('Server error');
        }
        if (response.status == 200) {
          return rep;
        }
        const e = new Error(rep.message);
        e.status = response.status;
        e.message = rep.message;
        throw e;
      });
    },

    uploadImage: (file, name) => {
      const formData = new FormData();
      formData.append('image', file);
      return wrap(apiFetch('/cosmos/api/upload/' + name, {
        method: 'POST',
        body: formData
      }));
    },

    restartServer: () => {
      return wrap(apiFetch('/cosmos/api/restart-server', {
        method: 'POST', // Fork addition: a command, sent as POST (src/fork_post_only.go)
        headers: {
          'Content-Type': 'application/json'
        },
      }));
    },

    terminal: (startCmd = "bash") => {
      return createWs('/cosmos/api/terminal/' + startCmd);
    },

    forceAutoUpdate: () => {
      return wrap(apiFetch('/cosmos/api/force-server-update', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json'
        },
      }));
    },
  };

  return client;
}

// --- Default browser client (backward compat) ---
const { apiFetch: defaultFetch, createWs: defaultWs } = createApiClient();

let getStatus = (initial) => {
  return wrap(defaultFetch('/cosmos/api/status', {
    method: 'GET',
    headers: {
      'Content-Type': 'application/json'
    }
  }), initial)
  .then(async (response) => {
    CPU_ARCH = response.data.CPU;
    CPU_AVX = response.data.AVX;
    HOME_BACKGROUND = response.data.homepage.Background;
    PRIMARY_COLOR = response.data.theme.PrimaryColor;
    SECONDARY_COLOR = response.data.theme.SecondaryColor;
    FIRST_LOAD = true;
    return response
  }).catch((response) => {
    const urlSearch = encodeURIComponent(window.location.search);
    const redirectToURL = (window.location.pathname + urlSearch);

    if(response.status != 'OK') {
      if(
          window.location.href.indexOf('/cosmos-ui/oauth/callback') == -1 &&
          window.location.href.indexOf('/cosmos-ui/newInstall') == -1 &&
          window.location.href.indexOf('/cosmos-ui/login') == -1 &&
          window.location.href.indexOf('/cosmos-ui/loginmfa') == -1 &&
          window.location.href.indexOf('/cosmos-ui/newmfa') == -1 &&
          window.location.href.indexOf('/cosmos-ui/register') == -1 &&
          window.location.href.indexOf('/cosmos-ui/forgot-password') == -1) {
        if(response.status == 'NEW_INSTALL') {
            redirectToLocal('/cosmos-ui/newInstall');
        } else if (response.status == 'error' && response.code == "HTTP004") {
            redirectToLocal('/cosmos-ui/login?redirect=' + redirectToURL);
        } else if (response.status == 'error' && response.code == "HTTP006") {
            redirectToLocal('/cosmos-ui/loginmfa?redirect=' + redirectToURL);
        } else if (response.status == 'error' && response.code == "HTTP007") {
            redirectToLocal('/cosmos-ui/newmfa?redirect=' + redirectToURL);
        }
      } else {
        return "nothing";
      }
    }

    // Fork addition: only the app's first call (App.jsx) understands the word below. Every other
    // caller reads `.data` from the answer, and a refused call (429) then ended the whole page
    // with a script error: let them see the failure instead.
    if (!initial) throw response;

    return "NOT_AVAILABLE";
  });
}

let isOnline = () => {
  return defaultFetch('/cosmos/api/status', {
    method: 'GET',
    headers: {
      'Content-Type': 'application/json'
    }
  }).then(async (response) => {
    let rep;
    try {
      rep = await response.json();
    } catch {
      throw new Error('Server error');
    }
    if (response.status == 200) {
      return rep;
    }
    const e = new Error(rep.message);
    e.status = response.status;
    throw e;
  });
}

let newInstall = (req, onProgress) => {
  if(req.step == '2') {
    const requestOptions = {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json'
      },
      body: JSON.stringify(req)
    };

    return defaultFetch('/cosmos/api/newInstall', requestOptions)
      .then(response => {
        if (!response.ok) {
          throw new Error(response.statusText);
        }

        // The response body is a ReadableStream. This code reads the stream and passes chunks to the callback.
        const reader = response.body.getReader();

        // Read the stream and pass chunks to the callback as they arrive
        return new ReadableStream({
          start(controller) {
            function read() {
              return reader.read().then(({ done, value }) => {
                if (done) {
                  controller.close();
                  return;
                }
                // Decode the UTF-8 text
                let text = new TextDecoder().decode(value);
                // Split by lines in case there are multiple lines in one chunk
                let lines = text.split('\n');
                for (let line of lines) {
                  if (line) {
                    // Call the progress callback
                    onProgress(line);
                  }
                }
                controller.enqueue(value);
                return read();
              });
            }
            return read();
          }
        });
      }).catch((e) => {
        console.error(e);
      });
  } else {
    return wrap(defaultFetch('/cosmos/api/newInstall', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json'
      },
      body: JSON.stringify(req)
    }))
  }
}

let setupJoin = (req) => {
  return wrap(defaultFetch('/cosmos/api/setup-join', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json'
    },
    body: JSON.stringify(req)
  }))
}

let checkHost = (host) => {
  return defaultFetch('/cosmos/api/dns-check?url=' + host, {
    method: 'GET',
    headers: {
      'Content-Type': 'application/json'
    }
  }).then(async (response) => {
    let rep;
    try {
      rep = await response.json();
    } catch {
      throw new Error('Server error');
    }
    if (response.status == 200) {
      return rep;
    }
    const e = new Error(rep.message);
    e.status = response.status;
    e.message = rep.message;
    throw e;
  });
}

let getDNS = (host) => {
  return defaultFetch('/cosmos/api/dns?url=' + host, {
    method: 'GET',
    headers: {
      'Content-Type': 'application/json'
    }
  }).then(async (response) => {
    let rep;
    try {
      rep = await response.json();
    } catch {
      throw new Error('Server error');
    }
    if (response.status == 200) {
      return rep;
    }
    const e = new Error(rep.message);
    e.status = response.status;
    e.message = rep.message;
    throw e;
  });
}

// Fork addition (plan 54): the answers given to install.sh, for the wizard's
// proposals (src/fork_server_profile.go); null when the installation left none
let getServerProfile = () => {
  return wrap(defaultFetch('/cosmos/api/fork/server-profile', {
    method: 'GET',
    headers: { 'Content-Type': 'application/json' },
  }), true).then((rep) => (rep && rep.data) || null).catch(() => null);
}

let uploadImage = (file, name) => {
  const formData = new FormData();
  formData.append('image', file);
  return wrap(defaultFetch('/cosmos/api/upload/' + name, {
    method: 'POST',
    body: formData
  }));
};

let restartServer = () => {
  return wrap(defaultFetch('/cosmos/api/restart-server', {
    method: 'POST', // Fork addition: a command, sent as POST (src/fork_post_only.go)
    headers: {
      'Content-Type': 'application/json'
    },
  }));
}

function terminal(startCmd = "bash") {
  return defaultWs('/cosmos/api/terminal/' + startCmd);
}

function forceAutoUpdate() {
  return wrap(defaultFetch('/cosmos/api/force-server-update', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json'
    },
  }));
}

const isDemo = import.meta.env.MODE === 'demo';

let auth = createAuthAPI(defaultFetch);
auth = shareSessionCheck(auth); // Fork addition: GET /api/me asked once per page load, not once per route (46 times)
let users = createUsersAPI(defaultFetch);
let config = createConfigAPI(defaultFetch);
let docker = createDockerAPI(defaultFetch, defaultWs);
let market = createMarketAPI(defaultFetch);
let constellation = createConstellationAPI(defaultFetch);
let metrics = createMetricsAPI(defaultFetch);
let storage = createStorageAPI(defaultFetch);
let cron = createCronAPI(defaultFetch, defaultWs);
let rclone = createRcloneAPI(defaultFetch);
let backups = createBackupsAPI(defaultFetch);
let apiTokens = createApiTokensAPI(defaultFetch);
let openid = createOpenIDAPI(defaultFetch);
let zones = createZonesAPI(defaultFetch);
let groups = createGroupsAPI(defaultFetch);
let deployments = createDeploymentsAPI(defaultFetch);
let databases = createDatabasesAPI(defaultFetch);
let seaweedfs = createSeaweedFSAPI(defaultFetch);
let registry = createRegistryAPI(defaultFetch);
let functions = createFunctionsAPI(defaultFetch);
let ci = createCIAPI(defaultFetch);
let shield = createShieldAPI(defaultFetch);
let state = createStateAPI(defaultFetch);
let security = createSecurityAPI(defaultFetch); // Fork addition: security dashboard
let vpn = createVpnAPI(defaultFetch); // Fork addition (plan 56): the VPN
let notifications = createNotificationsAPI(defaultFetch); // Fork addition: the notifications page
let reachWatch = createReachWatchAPI(defaultFetch); // Fork addition: the watch of the reachability from the internet
let signIn = createSignInAPI(defaultFetch); // Fork addition (plan 45): the sign-in details of apps
let urlCheck = createUrlCheckAPI(defaultFetch); // Fork addition (plan 44): does an app accept its address
let telegramMessages = createTelegramMessagesAPI(defaultFetch); // Fork addition (plan 48): the Telegram messages' samples

if(isDemo) {
  auth = authDemo;
  users = usersDemo;
  config = configDemo;
  docker = dockerDemo;
  market = marketDemo;
  getStatus = indexDemo.getStatus;
  newInstall = indexDemo.newInstall;
  isOnline = indexDemo.isOnline;
  checkHost = indexDemo.checkHost;
  getDNS = indexDemo.getDNS;
  getServerProfile = () => Promise.resolve(null); // Fork addition
  uploadImage = indexDemo.uploadImage;
  restartServer = indexDemo.restartServer;
  terminal = indexDemo.terminal;
  constellation = constellationDemo;
  metrics = metricsDemo;
  storage = storageDemo;
  cron = cronDemo;
  backups = backupDemo;
  zones = zonesDemo;
  shield = shieldDemo;
  apiTokens = apiTokensDemo;
  rclone = rcloneDemo;
  setupJoin = indexDemo.setupJoin;
  forceAutoUpdate = indexDemo.forceAutoUpdate;
}

export {
  auth,
  users,
  config,
  docker,
  market,
  constellation,
  getStatus,
  newInstall,
  setupJoin,
  isOnline,
  checkHost,
  getDNS,
  getServerProfile, // Fork addition
  metrics,
  uploadImage,
  storage,
  terminal,
  cron,
  rclone,
  restartServer,
  forceAutoUpdate,
  backups,
  apiTokens,
  openid,
  zones,
  groups,
  deployments,
  databases,
  seaweedfs,
  registry,
  functions,
  ci,
  shield,
  state,
  security, // Fork addition: security dashboard
  vpn, // Fork addition (plan 56): the VPN
  notifications, // Fork addition: the notifications page
  reachWatch, // Fork addition: the watch of the reachability from the internet
  signIn, // Fork addition (plan 45): the sign-in details of apps
  urlCheck, // Fork addition (plan 44)
  telegramMessages, // Fork addition (plan 48)
};
