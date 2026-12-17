import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire, stripTypeScriptTypes} from 'node:module';
const {chromium} = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const errors = [];
let reads = 0, logReads = 0, hostname = 'jeedom-luna', cpu = 12.5, signal = 50, observation = false, log = 'Diagnostic terminé';
const server = createServer(async (req, res) => {
  if (await serveBranding(req, res)) return;
  const json = value => { res.writeHead(200, {'Content-Type':'application/json'}); res.end(JSON.stringify(value)); };
  const task = {id:'diagnostic',kind:'diagnostic',status:'succeeded',started_at:'2026-10-23T08:00:00Z',step:log,logs:[log]};
  if (req.url === '/api/v1/session') { json({authenticated:true,csrf_token:'test'}); return; }
  if (req.url === '/api/v1/tasks') { json([task]); return; }
  if (req.url === '/api/v1/backups') { json({backups:[]}); return; }
  if (req.url.startsWith('/api/v1/logs?')) { const sequence = ++logReads; json({logs:Array.from({length:300}, (_,i) => 'Snapshot ' + sequence + ' · ligne ' + i).join('\n')}); return; }
  if (req.url === '/api/v1/storage') { json({images_bytes:2**30,volumes_bytes:2**20,volumes_complete:true,reclaimable_bytes:0,candidates:[]}); return; }
  if (req.url.startsWith('/api/v1/host/time')) { json({current_time:new Date().toISOString(),timezone:'Europe/Paris',timezones:['Europe/Paris','UTC'],enabled:true,synchronized:true,servers:[]}); return; }
  if (req.url === '/api/v1/status') {
    reads++;
    json({version:'0.11.0',started_at:'2026-10-23T08:00:00Z',observation,config:{web:{address:'0.0.0.0',port:81}},
      host:{name:hostname,systemd:true,architecture:'arm64',distribution:'Debian 11',checked_at:new Date().toISOString(),docker:{state:'available'},resources:{cpu_percent:cpu}},
      installation:{enabled:true,health:'healthy',container_status:'running',instance_status:'healthy',state:{id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',settings:{image:'ghcr.io/jeedom/core:4.6.2'},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},
      network:{interfaces:[{name:'wlan0',manager:'NetworkManager',mode:'dhcp',connected:true,wireless:true,ssid:'Maison',addresses:['192.168.1.22/24'],dns:['192.168.1.1'],signal}]},tasks:[task],self_update:{enabled:false},log_sources:[{id:'system',label:'Système · toutes les unités'}]});
    return;
  }
  const files = {'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-symbol.png':'jeedom-symbol.png','/jeedom-logo.png':'jeedom-logo.png'};
  if (!files[req.url]) { res.writeHead(404); res.end(); return; }
  res.writeHead(200, {'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});
  res.end(await readFile('internal/web/static/' + files[req.url]));
});
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
const browser = await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
  const page = await browser.newPage({viewport:{width:1280,height:1000}});
  page.on('pageerror', error => errors.push(error.message));
  for (const source of ['controllers/content.ts','composables/format.ts']) {
    const expose = source.includes('content') ? 'Object.assign(window,{setText});' : 'Object.assign(window,{number,date});';
    await page.addInitScript({content:stripTypeScriptTypes(await readFile('frontend/src/'+source,'utf8')).replaceAll('export ', '') + '\n' + expose});
  }
  const selected = () => page.evaluate(() => getSelection().toString());
  const clear = () => page.evaluate(() => getSelection().removeAllRanges());
  const select = async selector => {
    await page.locator(selector).waitFor({state:'visible'});
    await page.locator(selector).evaluate(node => {
      const range = document.createRange(); range.selectNodeContents(node);
      getSelection().removeAllRanges(); getSelection().addRange(range);
    });
    const text = await selected(); assert.ok(text, 'selection contains visible text'); return text;
  };
  await page.goto('http://127.0.0.1:' + server.address().port + '/#hote');
  await page.waitForFunction(() => document.getElementById('hostname').textContent === 'jeedom-luna');
  const unchangedSelectionReads = await page.evaluate(() => {
    const node = document.getElementById('hostname');
    const current = node.textContent;
    const getSelection = window.getSelection;
    let reads = 0;
    window.getSelection = function() { reads++; return getSelection.call(window); };
    try { for (let i = 0; i < 1000; i++) setText(node, current); }
    finally { window.getSelection = getSelection; }
    return reads;
  });
  assert.equal(unchangedSelectionReads, 0, 'unchanged text avoids selection checks during polling');
  await select('#hostname');
  await page.evaluate(() => {
    const node = document.getElementById('hostname');
    const current = node.textContent;
    setText(node, 'obsolete deferred value');
    setText(node, current);
    getSelection().removeAllRanges();
  });
  await page.waitForTimeout(100);
  assert.equal(await page.textContent('#hostname'), 'jeedom-luna', 'returning to the current value cancels a deferred update');
  const original = await select('#hostname');
  const before = reads; cpu = 18;
  await page.waitForTimeout(5500);
  assert.equal(await selected(), original, 'unchanged text stays selected across several status polls');
  assert.ok(reads >= before + 2, 'status polling continues while selecting');
  assert.match(await page.textContent('#host-cpu'), /18/, 'unselected metrics still update');
  hostname = 'jeedom-bureau'; observation = true;
  await page.waitForFunction(() => document.getElementById('hostname-input').disabled);
  assert.equal(await selected(), original, 'changing selected text is deferred while controls still update');
  await clear();
  await page.waitForFunction(() => document.getElementById('hostname').textContent === 'jeedom-bureau');
  observation = false;
  await select('#host-cpu'); cpu = 30; await page.waitForTimeout(2700);
  cpu = 40; await page.waitForTimeout(2700);
  assert.match(await selected(), /18/, 'a selected changing value stays readable');
  await clear();
  await page.waitForFunction(() => document.getElementById('host-cpu').textContent.includes('40'));
  await page.click('#tab-reseau');
  const network = await select('.connection-card'); signal = 70;
  await page.waitForTimeout(5500);
  assert.equal(await selected(), network, 'a selection spanning network fields survives list updates');
  await clear();
  await page.waitForFunction(() => document.querySelector('.connection-card').textContent.includes('70 %'));
  await page.click('#tab-evenements');
  await page.locator('#tasks summary').click();
  const history = await select('#tasks pre'); log = 'Diagnostic actualisé';
  await page.waitForTimeout(5500);
  assert.equal(await selected(), history, 'history polling preserves selected logs');
  await clear();
  await page.waitForFunction(() => document.querySelector('#tasks pre').textContent === 'Diagnostic actualisé');
  assert.equal(await page.locator('#tasks details').evaluate(node => node.open), true);
  await page.click('#tab-logs');
  await page.waitForFunction(() => document.getElementById('logs-output').textContent.startsWith('Snapshot'));
  const logs = await select('#logs-output');
  await page.waitForTimeout(2500);
  assert.equal(await selected(), logs, 'live log snapshots preserve selected text');
  await page.locator('#logs-output').evaluate(node => { node.scrollTop = 0; });
  await page.locator('#logs-resume').waitFor({state:'visible'});
  await clear(); await page.waitForTimeout(2500);
  assert.equal(await page.textContent('#logs-output'), logs, 'deselection cannot apply a pending snapshot after scrolling froze the logs');
  await page.setViewportSize({width:375,height:900});
  await page.click('#tab-accueil');
  const mobile = await select('#image-reference');
  await page.waitForTimeout(5500);
  assert.equal(await selected(), mobile, 'image references stay selected on mobile');
  await clear();
  const formatting = await page.evaluate(() => {
    const cases = [0, 1.2345, -18.25, 123456789, NaN, Infinity];
    for (const digits of [0,1,2]) for (const value of cases) {
      if (number(value,digits) !== value.toLocaleString('fr-FR', {maximumFractionDigits:digits})) return false;
    }
    for (const value of ['2026-10-23T08:00:00Z', null, 'invalid']) {
      if (date(value) !== new Date(value).toLocaleString('fr-FR')) return false;
    }
    const OriginalNumber = Intl.NumberFormat, OriginalDate = Intl.DateTimeFormat;
    let constructors = 0;
    const track = Original => new Proxy(Original, {construct(target,args) { constructors++; return Reflect.construct(target,args); }});
    Intl.NumberFormat = track(OriginalNumber); Intl.DateTimeFormat = track(OriginalDate);
    try { for (let i=0;i<1000;i++) { number(i/3); date('2026-10-23T08:00:00Z'); } }
    finally { Intl.NumberFormat = OriginalNumber; Intl.DateTimeFormat = OriginalDate; }
    return constructors === 0;
  });
  assert.equal(formatting, true, 'cached formatters preserve French output and avoid repeated Intl construction');
  // Simulate the browser visibility event deterministically in headless Chromium.
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', {configurable:true,get:() => true});
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.waitForTimeout(200);
  const hiddenReads = reads;
  await page.waitForTimeout(5500);
  assert.equal(reads, hiddenReads, 'hidden pages stop status polling');
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', {configurable:true,get:() => false});
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.waitForTimeout(500);
  assert.equal(reads, hiddenReads + 1, 'returning to the page immediately refreshes its status');
  assert.deepEqual(errors, []);
  console.log('Selection: repeated polls, deferred changes, latest value on deselection, live metrics/controls, multi-node network selection, history, mobile, cached formatting and visibility polling passed.');
} finally { await browser.close(); await new Promise(resolve => server.close(resolve)); }
