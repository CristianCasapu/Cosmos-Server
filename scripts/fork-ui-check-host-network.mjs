// Fork addition (plan 60): the URL form with an app on the server's own
// network ("host"), in headless Chromium, Firefox and WebKit at 1366x900 and
// 390x844. Set up and run by scripts/fork-ui-check-host-network.sh (the
// header there says what it needs); never against the production instance.
//
// Per engine and size n:
//   - the app's "New" URL dialog (ServApps card): Docker's list has no ports
//     for hn-app; the form reads them from its inspect and proposes 8765 (its
//     first declared port), says the app is on the server's own network, and
//     never offers 2052/2053 (Cosmos itself);
//   - port 2053 typed by hand: the form says it is Cosmos itself and refuses
//     to save; back on 8765 the URL hn-<n>.local is saved, leading to
//     http://hn-app:8765 (the .sh then opens it through Cosmos);
//   - the URLs page's "Create" dialog: picking hn-app proposes 8765 too.
// Screenshots go to ./shots; the saved addresses to ./hosts.txt.
import { chromium, firefox, webkit, request } from 'playwright';
import { writeFileSync } from 'node:fs';

const ip = process.env.SERVER_IP || '172.31.66.10';
const plain = `http://${ip}:2052`;
const base = `https://${ip}:2053`;
const password = 'Test-Passw0rd!x';
const engines = (process.env.ENGINES || 'chromium,firefox,webkit').split(',');
const sizes = (process.env.SIZES || 'd,m').split(',');
const APP = 'hn-app';

const note = (...a) => console.log(...a);
const failures = [];
const saved = [];
const expect = (ok, what) => { note(ok ? '  ok  ' : '  FAIL', what); if (!ok) failures.push(what); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const api = await request.newContext({ ignoreHTTPSErrors: true });
const until = async (what, check, seconds = 90) => {
  for (let i = 0; i < seconds; i++) {
    try { if (await check()) return true; } catch (e) { /* reloading */ }
    await sleep(1000);
  }
  expect(false, 'timed out: ' + what);
  return false;
};
const serverUp = () => until('the server answers over HTTPS', async () => (await api.get(base + '/cosmos/api/status')).status() < 500);

// --- the wizard, once
{
  let fresh = false;
  try {
    const answer = await api.get(plain + '/cosmos/api/status', { timeout: 5000, maxRedirects: 0 });
    fresh = answer.status() === 200 && (await answer.json()).status === 'OK';
  } catch (e) { /* set up already */ }
  if (fresh) {
    const step = (data) => api.post(plain + '/cosmos/api/newInstall', { data, headers: { 'X-Cosmos-Setup-Code': process.env.SETUP_CODE || '' } }).then((r) => r.status()).catch(() => 'exit');
    note('wizard:', await step({ step: '-1' }), await step({ step: '2', mongodbMode: 'Create' }),
      await step({ step: '3', httpsCertificateMode: 'SELFSIGNED', hostname: ip, allowHTTPLocalIPAccess: true }),
      await step({ step: '4', nickname: 'admin', password, email: 'admin@example.org' }), await step({ step: '5' }));
    await sleep(4000);
  }
  await serverUp();
}

const open = async (type, name, viewport) => {
  const browser = await type.launch();
  const ctx = await browser.newContext({ viewport, ignoreHTTPSErrors: true });
  const page = await ctx.newPage();
  page.on('pageerror', (e) => {
    // the server reloads after a new URL: a poll in flight then fails
    if (/Failed to fetch|Load failed|NetworkError|due to access control checks/.test(e.message)) return;
    failures.push(`${name} PAGEERROR: ${e.message.slice(0, 300)}`);
  });
  const a = await ctx.request.post(base + '/cosmos/api/login', { data: { nickname: 'admin', password } });
  const b = await ctx.request.post(base + '/cosmos/api/sudo', { data: { password } });
  note(`\n== ${name}: login ${a.status()}/${b.status()}`);
  return { browser, page };
};
const routesOf = async (page) => {
  const config = await page.evaluate(async () => (await (await fetch('/cosmos/api/config', { credentials: 'same-origin' })).json()).data);
  return ((config && config.HTTPConfig.ProxyConfig.Routes) || []).filter((r) => new RegExp('^https?://' + APP + '(:|$)').test(r.Target || ''));
};
const shot = (page, name, what) => page.screenshot({ path: `shots/${name}-${what}.png`, fullPage: true });
const later = async (page) => {
  const button = page.getByRole('button', { name: 'Later' });
  if (await button.count() && await button.first().isVisible()) await button.first().click();
};
const noSideScroll = async (page, name, where) => {
  const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(over <= 1, `${name}: no sideways scroll on ${where} (${over}px over)`);
};
const dialogFits = async (page, name, where) => {
  const box = await page.locator('[role=dialog]:visible').last().boundingBox();
  expect(!!box && box.x >= 0 && box.x + box.width <= page.viewportSize().width + 1, `${name}: the dialog fits the screen (${where})`);
};
const chips = async (scope) => (await scope.locator('#Target .MuiChip-root').allInnerTexts()).map((x) => x.trim());
const picked = async (scope) => (await scope.locator('#Target .MuiChip-root[aria-checked=true]').allInnerTexts()).map((x) => x.trim()).join(',');

let n = 0;
for (const engine of engines) {
  for (const size of sizes) {
    n += 1;
    const viewport = size === 'm' ? { width: 390, height: 844 } : { width: 1366, height: 900 };
    const name = `${engine}-${size === 'm' ? 390 : 1366}`;
    const { browser, page } = await open({ chromium, firefox, webkit }[engine], name, viewport);
    try {
      // 1. the app's "New" URL dialog
      await page.goto(base + '/cosmos-ui/servapps', { waitUntil: 'domcontentloaded' });
      const search = page.getByPlaceholder('Search...');
      await search.waitFor({ timeout: 45000 });
      await page.waitForTimeout(1500);
      await search.fill(APP);
      await page.waitForTimeout(800);
      await later(page);
      await page.locator('.MuiChip-root', { has: page.locator('.MuiChip-label', { hasText: /^New$/ }) }).first().click();
      const dialog = page.locator('[data-new-url-dialog]');
      await dialog.locator('#Target').waitFor({ timeout: 30000 });
      await until(`${name}: the form proposes a port`, async () => /^\d+$/.test(await picked(dialog)), 30);
      const offered = await chips(dialog);
      expect((await picked(dialog)) === '8765', `${name}: port 8765 is proposed (picked: ${await picked(dialog) || 'none'}; offered: ${offered.join(', ')})`);
      expect(offered.includes('8899') && !offered.includes('2053') && !offered.includes('2052'), `${name}: the app's ports are offered, Cosmos's own are not (${offered.join(', ')})`);
      const text = await dialog.innerText();
      expect(/uses the server's own network \(host\)/.test(text), `${name}: the form says the app is on the server's own network`);
      expect(!/declares no port/.test(text), `${name}: and does not ask to type a port`);
      await shot(page, name, 'proposed');
      await dialogFits(page, name, 'the New URL dialog');

      // 2. Cosmos's own port typed by hand: refused
      await dialog.locator('#Target .MuiChip-root', { hasText: /^Another port/ }).click();
      const field = dialog.getByLabel('Port of the app');
      await field.fill('2053');
      await page.waitForTimeout(800);
      expect(/Port 2053 is Cosmos itself/.test(await dialog.innerText()), `${name}: port 2053 is said to be Cosmos itself`);
      await shot(page, name, 'own-port');
      const before = (await routesOf(page)).length;
      await later(page);
      await dialog.locator('[data-new-url-confirm]').click();
      await page.waitForTimeout(2500);
      expect((await page.locator('[data-new-url-dialog]').count()) === 1 && (await routesOf(page)).length === before, `${name}: and nothing is saved`);

      // 3. back to the app's port, an address of its own, saved
      await field.fill('8765');
      await page.waitForTimeout(800);
      expect(!/is Cosmos itself/.test(await dialog.innerText()), `${name}: the refusal goes with the right port`);
      const host = `hn-${n}.local`;
      await dialog.locator('input[name=Host]').fill(host);
      await dialog.locator('[name=guide-access]').locator('xpath=..').getByText('Anyone with the address').first().click().catch(() => {});
      await page.waitForTimeout(500);
      await later(page);
      await dialog.locator('[data-new-url-confirm]').click();
      await until(`${name}: the dialog closes`, async () => (await page.locator('[data-new-url-dialog]').count()) === 0, 60);
      await serverUp();
      await until(`${name}: the URL ${host} exists`, async () => (await routesOf(page)).some((r) => r.Host === host), 60);
      const route = (await routesOf(page)).find((r) => r.Host === host) || {};
      expect(route.Mode === 'SERVAPP' && route.Target === `http://${APP}:8765`, `${name}: it leads to http://${APP}:8765 (${route.Mode} ${route.Target})`);
      if (route.Host) saved.push(host);

      // 4. the URLs page's Create dialog: picking the app proposes 8765 too
      await page.goto(base + '/cosmos-ui/config-url', { waitUntil: 'domcontentloaded' });
      await page.getByRole('button', { name: 'Create' }).first().waitFor({ timeout: 45000 });
      await later(page);
      await page.getByRole('button', { name: 'Create' }).first().click();
      const create = page.locator('[role=dialog]:visible').last();
      await create.locator('#guide-app').waitFor({ timeout: 30000 });
      await create.locator('#guide-app').click();
      await create.locator('#guide-app').fill(APP);
      await page.getByRole('option', { name: new RegExp('^' + APP) }).first().click();
      await until(`${name}: the Create dialog proposes a port`, async () => /^\d+$/.test(await picked(create)), 30);
      expect((await picked(create)) === '8765', `${name}: Create proposes 8765 for ${APP} (${await picked(create) || 'none'})`);
      expect(/uses the server's own network \(host\)/.test(await create.innerText()), `${name}: and says why`);
      await shot(page, name, 'create');
      await dialogFits(page, name, 'the Create dialog');
      await noSideScroll(page, name, 'the URLs page');
      await page.keyboard.press('Escape');
    } catch (e) {
      expect(false, `${name}: ${e.message.split('\n')[0]}`);
      await shot(page, name, 'error').catch(() => {});
    }
    await browser.close();
  }
}

writeFileSync('hosts.txt', saved.join('\n') + '\n');
note(failures.length ? `\n${failures.length} problem(s):\n- ` + failures.join('\n- ') : '\nall passed');
process.exit(failures.length ? 1 : 0);
