import {serveBranding} from './branding.mjs';
import {trafficRate} from '../../frontend/src/composables/format.ts';
import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
let pending=null,aps={},calls=[],metricsUnavailable=false,noConnections=false,wifiSignal=72,configuredDNS=[];
const errors=[];
const interfaces=()=>[
 {name:'eth0',up:true,connected:!noConnections,wireless:false,speed_mbps:metricsUnavailable?undefined:1000,traffic:metricsUnavailable?undefined:{receive_bytes_per_second:1562500,transmit_bytes_per_second:125000,sampled_at:'2026-10-23T08:00:00Z',interval_seconds:10},manager:'NetworkManager',mode:'dhcp',addresses:['192.168.1.10/24'],gateway:'192.168.1.1',dns:['192.168.1.1','2001:4860:4860::8888'],dns_configured:configuredDNS},
 {name:'wlan0',up:true,connected:!noConnections,wireless:true,ssid:'darkwifi <test>',signal:metricsUnavailable?undefined:wifiSignal,signal_dbm:metricsUnavailable?undefined:-47,speed_mbps:metricsUnavailable?undefined:72.2,rx_bitrate_mbps:metricsUnavailable?undefined:65,traffic:metricsUnavailable?undefined:{receive_bytes_per_second:0,transmit_bytes_per_second:400,sampled_at:'2026-10-23T08:00:00Z',interval_seconds:10},manager:'NetworkManager',mode:'dhcp',addresses:['192.168.1.42/24','2001:db8::42/64'],dns:[],radio:'phy0'},
 {name:'wlan1',up:true,connected:false,wireless:true,radio:'phy0',manager:'NetworkManager',mode:'dhcp',addresses:[],dns:[]}
];
const network=()=>({interfaces:interfaces(),pending,scans:aps});
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(data,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(data));};
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeehost-csrf'],'test');let raw='';for await(const chunk of req)raw+=chunk;const body=JSON.parse(raw);calls.push({path:req.url,body});
  if(req.url==='/api/v1/network/apply'){pending={id:'test-change',interface:body.interface,phase:'waiting',deadline:new Date(Date.now()+120000).toISOString(),expected_ip:body.address?.split('/')[0],action:body.action};}
  if(req.url==='/api/v1/network/confirm'||req.url==='/api/v1/network/cancel'){assert.equal(body.id,'test-change');pending=null;}
  if(req.url==='/api/v1/wifi/scan')aps.wlan0=[{ssid:'Maison <script>',signal:82,security:'WPA2'},{ssid:'Invités',signal:50,security:'--'}];
  json({status:'accepted'},202);return;
 }
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/network/status'){json(network());return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/status'){json({version:'0.6.2',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom',docker:{state:'absent'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:network(),tasks:[],installation:{enabled:false},self_update:{enabled:false}});return;}
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1000}});const confirmations=await observeConfirmations(page);page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port+'/#reseau');
 const wait=fn=>page.waitForFunction(fn,undefined,{timeout:10000});
 await wait(()=>!document.getElementById('network-apply').disabled);
 assert.equal(await page.locator('#connections-list .connection-card').count(),2,'only connected interfaces appear, independently of administrative UP');
 assert.match(await page.textContent('#connections-list'),/192\.168\.1\.10/);
 assert.match(await page.textContent('#connections-list'),/192\.168\.1\.42/);
 assert.match(await page.textContent('#connections-list'),/darkwifi <test>/);
 assert.match(await page.textContent('#connections-list'),/72 % · -47 dBm/);
 assert.match(await page.textContent('#connections-list'),/1 Gbit\/s/);
 assert.match(await page.textContent('#connections-list'),/72,2 Mbit\/s/);
 assert.match(await page.textContent('#connections-list .connection-card:first-child'),/↓ Réception12,5 Mbit\/s/);
 assert.match(await page.textContent('#connections-list .connection-card:first-child'),/↑ Envoi1 Mbit\/s/);
 assert.match(await page.textContent('#connections-list .connection-card:nth-child(2)'),/↓ Réception0 bit\/s/,'known idle traffic remains visible');
 assert.match(await page.textContent('#connections-list .connection-card:nth-child(2)'),/↑ Envoi3,2 kbit\/s/);
 const rateCases=[trafficRate(125000000),trafficRate(1),trafficRate(null),trafficRate(-1),trafficRate(NaN)];
 assert.deepEqual(rateCases,['1 Gbit/s','8 bit/s','Indisponible','Indisponible','Indisponible']);
 assert.equal(await page.locator('#connections-list test').count(),0);
 assert.match(await page.textContent('#connections-list'),/DNS actifs192\.168\.1\.1 · 2001:4860:4860::8888/);
 assert.match(await page.textContent('#connections-list'),/DNS actifsIndisponibles/);
 assert.equal(await page.inputValue('#network-dns-mode'),'auto','DHCP DNS must not become manually configured');
 assert.equal(await page.isVisible('#network-dns-fields'),false);
 await page.selectOption('#network-dns-mode','manual');
 await page.fill('#network-dns',', ;');await page.click('#network-apply');
 assert.equal(calls.length,0,'empty manual DNS cannot silently enable automatic DNS');
 assert.match(await page.textContent('#network-error'),/1 à 4/);
 await page.fill('#network-dns','9.9.9.9, 1.1.1.1');
 await page.click('#network-refresh');
 assert.equal(await page.inputValue('#network-dns'),'9.9.9.9, 1.1.1.1','refresh preserves edits');
 confirmations.once(d=>d.accept());await page.click('#network-apply');await wait(()=>!document.getElementById('network-pending').hidden);
 assert.deepEqual(calls.at(-1).body,{interface:'eth0',mode:'dhcp',dns:['9.9.9.9','1.1.1.1']});
 assert.equal(await page.isEnabled('#network-dns-mode'),false,'pending configuration blocks DNS edits');
 await page.click('#network-cancel');await wait(()=>document.getElementById('network-pending').hidden);
 configuredDNS=['9.9.9.9'];await page.reload();await wait(()=>!document.getElementById('network-apply').disabled);
 assert.equal(await page.inputValue('#network-dns-mode'),'manual');
 assert.equal(await page.inputValue('#network-dns'),'9.9.9.9','configured DNS is distinct from active DNS');
 await page.selectOption('#network-dns-mode','auto');
 confirmations.once(d=>d.accept());await page.click('#network-apply');await wait(()=>!document.getElementById('network-pending').hidden);
 assert.deepEqual(calls.at(-1).body,{interface:'eth0',mode:'dhcp'},'automatic mode clears manual IPv4 DNS');
 await page.click('#network-confirm');await wait(()=>document.getElementById('network-pending').hidden);
 configuredDNS=[];calls=[];
 assert.equal(await page.isVisible('#wifi-panel'),false,'Wi-Fi hidden when Ethernet is selected');
 await page.selectOption('#network-mode','static');
 assert.equal(await page.inputValue('#network-dns-mode'),'manual');
 await page.fill('#network-address','192.168.1.20/24');await page.fill('#network-gateway','192.168.1.1');await page.fill('#network-dns','192.168.1.1, 1.1.1.1');
 assert.match(await page.textContent('#network-preview'),/192.168.1.20/);
 confirmations.once(d=>d.dismiss());await page.click('#network-apply');assert.equal(calls.length,0);
 confirmations.once(d=>d.accept());await page.click('#network-apply');await wait(()=>!document.getElementById('network-pending').hidden);
 assert.deepEqual(calls[0].body,{interface:'eth0',mode:'static',address:'192.168.1.20/24',gateway:'192.168.1.1',dns:['192.168.1.1','1.1.1.1']});
 assert.match(await page.getAttribute('#network-link','href'),/192.168.1.20/);assert.equal(await page.isEnabled('#network-apply'),false);
 await page.screenshot({path:'/tmp/jeehost-ui/network-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);await page.screenshot({path:'/tmp/jeehost-ui/network-mobile.png',fullPage:true});
 await page.reload();await wait(()=>!document.getElementById('network-confirm').disabled);await page.click('#network-confirm');await wait(()=>document.getElementById('network-pending').hidden);
 await page.click('#network-refresh');await page.selectOption('#network-interface','wlan0');await wait(()=>!document.getElementById('wifi-panel').hidden);
 await page.setViewportSize({width:1280,height:1000});
 for(const id of ['wifi-ssid','wifi-security','wifi-password']) assert.ok(await page.locator('#'+id).evaluate(e=>e.getBoundingClientRect().width)>260,'Wi-Fi fields use full desktop width: '+id);
 await page.screenshot({path:'/tmp/jeehost-ui/network-connections-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'active networks and wider Wi-Fi fields fit mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/network-connections-mobile.png',fullPage:true});
 assert.equal(await page.isEnabled('#wifi-connect'),true,'Wi-Fi works without any host model field');
 assert.match(await page.textContent('#network-summary'),/Radio phy0 partagée avec wlan1/);
 assert.match(await page.textContent('#network-interface'),/wlan0 · Wi-Fi \(phy0\)/);
 await page.click('#wifi-scan');await wait(()=>document.getElementById('wifi-networks').textContent.includes('Maison <script>'));
 assert.equal(await page.locator('#wifi-networks script').count(),0);
 await page.locator('#wifi-networks button').first().click();assert.equal(await page.inputValue('#wifi-ssid'),'Maison <script>');
 await page.fill('#wifi-password','S3cret wifi');confirmations.once(d=>d.accept());await page.click('#wifi-connect');
 await wait(()=>!document.getElementById('network-pending').hidden);assert.equal(await page.inputValue('#wifi-password'),'');assert.equal(calls.at(-1).body.password,'S3cret wifi');
 assert.equal((await page.textContent('body')).includes('S3cret wifi'),false);
 await page.screenshot({path:'/tmp/jeehost-ui/wifi-mobile.png',fullPage:true});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
 await page.click('#network-cancel');await wait(()=>document.getElementById('network-pending').hidden);
 metricsUnavailable=true;await page.click('#network-refresh');
 await wait(()=>document.getElementById('connections-list').textContent.includes('SignalIndisponible'));
 assert.match(await page.textContent('#connections-list'),/SignalIndisponible/);
 assert.match(await page.textContent('#connections-list'),/↓ RéceptionIndisponible/,'missing counters must not be rendered as idle traffic');
 assert.match(await page.textContent('#connections-list'),/↑ EnvoiIndisponible/);
 assert.doesNotMatch(await page.textContent('#connections-list'),/Mbit\/s|Gbit\/s|0 %/,'missing metrics are not rendered as zero');
 metricsUnavailable=false;wifiSignal=0;await page.click('#network-refresh');
 await wait(()=>document.getElementById('connections-list').textContent.includes('0 % · -47 dBm'));
 assert.match(await page.textContent('#connections-list'),/0 % · -47 dBm/,'known zero signal is shown');
 noConnections=true;await page.click('#network-refresh');
 await wait(()=>document.getElementById('connections-list').textContent.includes('Aucune connexion active'));
 assert.equal(await page.locator('#connections-list .connection-card').count(),0);
 assert.match(await page.textContent('#connections-list'),/Aucune connexion active/);
 assert.deepEqual(errors,[]);console.log('Network web: active connections, measured RX/TX traffic, idle/unavailable rates, IPs, SSID, signal, link rates, wider Wi-Fi fields, fixed IP, confirmation, cancellation, new URL, reload, model-independent Wi-Fi, shared radio display, Wi-Fi scan, SSID escaping, password clearing and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
