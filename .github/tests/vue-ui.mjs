import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';

const {chromium} = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const errors = [], mutations = [];
const server = createServer(async (req, res) => {
  const json = (value, code = 200) => {res.writeHead(code, {'Content-Type': 'application/json'}); res.end(JSON.stringify(value));};
  if (req.method === 'POST') {
    let raw = ''; for await (const part of req) raw += part;
    assert.equal(req.headers['x-jeego-csrf'], 'fixture');
    mutations.push({path: req.url, body: JSON.parse(raw)});
    json({id: 'fixture-task'}, 202); return;
  }
  if (req.url === '/api/v1/session') {json({authenticated: true, csrf_token: 'fixture'}); return;}
  if (req.url === '/api/v1/status') {
    json({version: '0.28.3', config: {web: {address: '0.0.0.0', port: 81}}, tasks: [],
      host: {name: 'jeego-test', machine_type: 'DIY', supported: true, systemd: true, architecture: 'amd64', distribution: 'Debian 13', checked_at: new Date().toISOString(), docker: {state: 'available'}},
      installation: {enabled: true, instance_status: 'healthy', container_status: 'running', health: 'healthy', state: {id: 'a'.repeat(32), phase: 'ready', mode: 'auto', desired: 'running'}},
      self_update: {enabled: false}, network: {interfaces: []}}); return;
  }
  if (req.url === '/api/v1/tasks') {json([]); return;}
  if (req.url === '/api/v1/backups') {json({backups: []}); return;}
  if (req.url === '/api/v1/host/time') {json({enabled: false}); return;}
  if (req.url === '/api/v1/storage') {json({candidates: [], volumes_complete: true}); return;}
  const files = new Set(['app.js', 'style.css', 'theme.js', 'xterm.js', 'xterm-fit.js', 'xterm.css', 'jeedom-symbol.png', 'jeedom-logo.png']);
  const file = req.url === '/' ? 'index.html' : req.url.slice(1);
  if (file !== 'index.html' && !files.has(file)) {res.writeHead(404); res.end(); return;}
  res.writeHead(200, {'Content-Type': file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : file.endsWith('.png') ? 'image/png' : 'text/html'});
  res.end(await readFile('internal/web/static/' + file));
});
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
const browser = await chromium.launch({executablePath: process.env.CHROME_PATH, headless: true, args: ['--no-sandbox']});
try {
  const page = await browser.newPage({viewport: {width: 1280, height: 1000}});
  page.on('pageerror', error => errors.push(error.message));
  await page.goto('http://127.0.0.1:' + server.address().port + '/#hote');
  await page.waitForFunction(() => !document.getElementById('host-reboot').disabled);
  assert.equal(await page.locator('#app[data-v-app]').count(), 1);
  assert.equal(await page.locator('script[src="/app.js"]').count(), 1);
  assert.equal(await page.locator('script[src="/auth.js"], script[src="/access.js"], script[src="/console.js"]').count(), 0);

  await page.click('#host-reboot');
  await page.waitForSelector('#action-confirm-dialog[open]');
  assert.match(await page.textContent('#action-confirm-message'), /Redémarrer/);
  assert.equal(mutations.length, 0, 'opening confirmation sends nothing');
  assert.equal(await page.locator('#action-confirm-cancel').evaluate(node => node === document.activeElement), true);
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => !document.getElementById('action-confirm-dialog').open);
  assert.equal(mutations.length, 0);
  assert.equal(await page.locator('#host-reboot').evaluate(node => node === document.activeElement), true, 'focus returns to trigger');

  await page.click('#host-reboot');
  await page.waitForSelector('#action-confirm-dialog[open]');
  await page.evaluate(() => window.JeegoAuth.lock('Session expirée.'));
  await page.waitForSelector('#login-panel:visible');
  assert.equal(await page.locator('#action-confirm-dialog').evaluate(node => node.open), false);
  assert.equal(mutations.length, 0, 'revoking a session cancels authorization');

  await page.reload();
  await page.waitForFunction(() => !document.getElementById('host-reboot').disabled);
  await page.click('#host-reboot');
  await page.waitForSelector('#action-confirm-dialog[open]');
  await page.click('#action-confirm-submit');
  await page.waitForSelector('.toast');
  assert.deepEqual(mutations, [{path: '/api/v1/host/power', body: {action: 'reboot', confirm: true}}]);
  assert.equal(await page.locator('dialog[open]').count(), 0, 'success is nonblocking');

  for (const theme of ['light', 'dark']) {
    await page.selectOption('#theme-preference', theme);
    const ratios = await page.evaluate(() => {
      const roles = getComputedStyle(document.documentElement);
      const luminance = hex => {
        const rgb = hex.trim().slice(1).match(/.{2}/g).map(channel => parseInt(channel, 16) / 255)
          .map(value => value <= .04045 ? value / 12.92 : ((value + .055) / 1.055) ** 2.4);
        return rgb[0] * .2126 + rgb[1] * .7152 + rgb[2] * .0722;
      };
      return [['--color-text', '--color-bg'], ['--color-text-muted', '--color-bg'], ['--color-on-primary', '--color-primary'], ['--color-on-danger', '--color-danger']]
        .map(([foreground, background]) => {
          let a = roles.getPropertyValue(foreground), b = roles.getPropertyValue(background);
          // Resolve role aliases through a CSS color rather than interpreting var().
          const node = document.createElement('span'); node.style.color = `var(${foreground})`; node.style.backgroundColor = `var(${background})`; document.body.append(node);
          const toHex = color => '#' + color.match(/\d+/g).slice(0, 3).map(value => Number(value).toString(16).padStart(2, '0')).join('');
          const style = getComputedStyle(node); a = luminance(toHex(style.color)); b = luminance(toHex(style.backgroundColor)); node.remove();
          return (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
        });
    });
    assert.ok(ratios.every(ratio => ratio >= 4.5), 'text and action colors meet AA in ' + theme);
  }
  for (const width of [320, 375, 820, 1280]) {
    await page.setViewportSize({width, height: 1000});
    await page.locator('#tab-accueil').focus();
    await page.keyboard.press('End');
    await page.waitForFunction(() => !document.getElementById('panel-evenements').hidden);
    assert.equal(await page.locator('#tab-evenements').getAttribute('aria-selected'), 'true');
    await page.keyboard.press('Home');
    await page.waitForFunction(() => !document.getElementById('panel-accueil').hidden);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, 'layout fits ' + width);
  }
  assert.deepEqual(errors, []);
  console.log('Vue UI: mount, single entrypoint, real confirmations, Escape/focus, session revocation, success toast, AA colors and keyboard/mobile navigation passed.');
} finally {await browser.close(); await new Promise(resolve => server.close(resolve));}
