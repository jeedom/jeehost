import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
let calls=[],failInstall=true,needReboot=true,networkPendingChange=null;
let setup={installed:false,active:false,ready:false,can_install:true,reboot_required:true,phase:"required",reason:"Installez NetworkManager pour gérer le réseau."};
let mobile={installed:false,available:true,luna_power:true,modems:[],phase:'uninstalled',reason:'La prise en charge 4G n’est pas installée.'};
let hotspot={devices:[{name:'wlan0',supported:false}],installed:false,missing:['dnsmasq-base','nftables'],client_configured:false,enabled:false,active:false};
const network={get pending(){return networkPendingChange;},get checked_at(){return new Date().toISOString();},get hotspot(){return hotspot;},get setup(){return setup;},interfaces:[{name:'eth0',connected:true,up:true,manager:'NetworkManager',mode:'dhcp',addresses:['192.168.1.10/24'],dns:[],dns_configured:[]}]};
const server=createServer(async(req,res)=>{
 const json=(body,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(body));};
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeego-csrf'],'test');let raw='';for await(const chunk of req)raw+=chunk;const body=JSON.parse(raw);calls.push({path:req.url,body});
  if(req.url==='/api/v1/network/setup') setup=needReboot?{...setup,installed:true,phase:'awaiting-reboot',can_install:false,pending_reboot:true,reason:'NetworkManager est préparé ; redémarrez la machine.'}:{installed:true,active:true,ready:true,phase:'ready',reason:''};
  if(req.url==='/api/v1/network/setup/cancel') setup={installed:true,active:false,ready:false,can_install:true,reboot_required:false,phase:'required',reason:'Activez NetworkManager.'};
  if(req.url==='/api/v1/cellular/install'){
   if(failInstall){json({error:'Échec APT, opération à réessayer'},503);return;}
   mobile={...mobile,installed:true,phase:'unconfigured',reason:'Aucun modem reconnu par ModemManager.'};
  }
  if(req.url==='/api/v1/cellular/configure') mobile={...mobile,phase:'standby',reason:'',settings:{enabled:true,primary:body.primary,apn:body.apn,username:body.username,has_pin:true,has_password:true,modem:body.modem}};
  if(req.url==='/api/v1/hotspot/install') hotspot={...hotspot,installed:true,missing:[]};
  if(req.url==='/api/v1/network/apply'&&body.action==='wifi-disable') hotspot={...hotspot,client_configured:false,reason:''};
  if(req.url==='/api/v1/network/apply'&&body.action==='hotspot') {
   if(hotspot.enabled) networkPendingChange={id:'hotspot-update',interface:body.interface,action:'hotspot',phase:'waiting',deadline:new Date(Date.now()+120000).toISOString(),expected_ip:'10.42.0.1'};
   hotspot={...hotspot,enabled:true,active:true,address:'10.42.0.1',interface:body.interface,ssid:body.ssid,security:body.security};
  }
  if(req.url==='/api/v1/network/confirm') networkPendingChange=null;
  if(req.url==='/api/v1/network/apply'&&body.action==='hotspot-stop') hotspot={...hotspot,enabled:false,active:false};
  if(req.url==='/api/v1/cellular/disable') mobile={...mobile,phase:'disabled',settings:{...mobile.settings,enabled:false}};
  json({status:'accepted'},202);return;
 }
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/network/status'){json(network);return;}
 if(req.url==='/api/v1/cellular/status'){json(mobile);return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/status'){json({version:'test',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom',docker:{state:'absent'},distribution:'Debian 12',architecture:'arm64'},network,cellular:mobile,tasks:[],installation:{enabled:false},self_update:{enabled:false}});return;}
 const files={'/':'index.html','/app.js':'app.js','/style.css':'style.css','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
 const page=await browser.newPage({viewport:{width:1280,height:1000}}),errors=[];
 page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port+'/#reseau');
 await page.waitForFunction(()=>!document.getElementById('network-manager-install').disabled);
 assert.equal(calls.length,0,'observation never installs packages');
 assert.equal(await page.isDisabled('#network-apply'),true);
 assert.equal(await page.isDisabled('#cellular-install'),true,'4G waits for the network stack');
 assert.equal(await page.isVisible('#cellular-power'),true,'an undetected Luna modem can be powered explicitly');
 assert.equal(await page.textContent('#network-manager-install'),'Installer NetworkManager');
 assert.match(await page.textContent('#network-manager-reboot'),/redémarrage sera nécessaire/);
 const dialogs=[];page.on('dialog',async d=>{dialogs.push(d.message());await d.accept();});
 await page.click('#network-manager-install');
 await page.waitForSelector('#network-manager-host',{state:'visible'});
 assert.deepEqual(calls.at(-1),{path:'/api/v1/network/setup',body:{}});
 assert.match(dialogs.at(-1),/redémarrage sera nécessaire/);
 assert.equal(await page.isDisabled('#network-apply'),true);
 assert.match(await page.textContent('#network-manager-reboot'),/Redémarrage nécessaire/);
 await page.click('#network-manager-cancel');
 await page.waitForFunction(()=>!networkBusy&&!document.getElementById('network-manager-install').hidden&&networkReport.setup.phase==='required');
 needReboot=false;
 assert.match(await page.textContent('#network-manager-reboot'),/Aucun redémarrage nécessaire/);
 await page.click('#network-manager-install');
 await page.waitForFunction(()=>!document.getElementById('cellular-install').disabled);
 assert.match(dialogs.at(-1),/Aucun redémarrage nécessaire/);
 assert.equal(await page.isVisible('#network-manager-panel'),false);
 await page.click('#cellular-install');
 await page.waitForFunction(()=>document.getElementById('cellular-error').textContent.includes('Échec APT'));
 assert.deepEqual(calls.at(-1),{path:'/api/v1/cellular/install',body:{}});
 failInstall=false;await page.click('#cellular-install');
 await page.waitForFunction(()=>document.getElementById('cellular-reason').textContent.includes('Aucun modem'));
 assert.equal(await page.isVisible('#cellular-form'),false);
 mobile={...mobile,modems:[{path:'/org/freedesktop/ModemManager1/Modem/0',model:'LTE <test>',manufacturer:'Test',signal:70}],reason:''};
 await page.click('#cellular-refresh');await page.waitForSelector('#cellular-form',{state:'visible'});
 assert.equal(await page.isVisible('#cellular-power'),false,'a detected modem is already powered even before configuration');
 const detectedModems=mobile.modems;
 mobile={...mobile,modems:[],reason:'Aucun modem reconnu par ModemManager.'};
 await page.click('#cellular-refresh');await page.waitForSelector('#cellular-power',{state:'visible'});
 assert.equal(await page.isVisible('#cellular-form'),false);
 mobile={...mobile,luna_power:false};await page.click('#cellular-refresh');await page.waitForSelector('#cellular-power',{state:'hidden'});
 mobile={...mobile,luna_power:true,modems:detectedModems,reason:''};
 await page.click('#cellular-refresh');await page.waitForSelector('#cellular-form',{state:'visible'});
 assert.equal(await page.isVisible('#cellular-power'),false);
 await page.fill('#cellular-apn','orange');await page.fill('#cellular-pin','9876');await page.locator('#cellular-form summary').click();await page.fill('#cellular-username','carrier');await page.fill('#cellular-password','private-password');
 await page.evaluate(()=>refresh());
 assert.equal(await page.inputValue('#cellular-pin'),'9876','polling preserves an unsaved secret');
 assert.equal(await page.inputValue('#cellular-apn'),'orange');
 await page.click('#cellular-save');
 await page.waitForFunction(()=>document.getElementById('cellular-pin').placeholder.startsWith('Enregistré'));
 assert.equal(calls.at(-1).body.pin,'9876');assert.equal(calls.at(-1).body.password,'private-password');
 assert.equal(await page.inputValue('#cellular-pin'),'');assert.equal(await page.inputValue('#cellular-password'),'');
 mobile={...mobile,phase:'fallback'};await page.click('#cellular-refresh');await page.waitForFunction(()=>document.getElementById('cellular-state').textContent.includes('sur la 4G'));
 await page.click('#cellular-save');await page.waitForFunction(()=>!cellularBusy);
 assert.equal(calls.at(-1).body.pin,undefined);assert.equal(calls.at(-1).body.password,undefined);
 await page.fill('#cellular-pin','1234');await page.click('#tab-hote');await page.waitForFunction(()=>document.getElementById('tab-hote').getAttribute('aria-selected')==='true');assert.equal(await page.inputValue('#cellular-pin'),'');
 await page.click('#tab-reseau');await page.click('#cellular-disable');await page.waitForFunction(()=>document.getElementById('cellular-state').textContent.includes('désactivé'));
 await page.setViewportSize({width:375,height:900});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
 assert.equal(await page.isVisible('#cellular-power'),false,'the power action also stays hidden on mobile');
 mobile={...mobile,available:false,reason:'NetworkManager actif est requis.'};await page.click('#cellular-refresh');await page.waitForFunction(()=>document.getElementById('cellular-save').disabled);
 assert.match(await page.textContent('#cellular-reason'),/NetworkManager/);
 assert.equal(await page.locator('#cellular-primary').count(),0,'primary selection is automatic');
 assert.equal(await page.isVisible('#hotspot-form'),false,'unsupported hardware cannot create a hotspot');
 assert.equal(await page.isVisible('#hotspot-install'),false,'unsupported hardware does not offer packages');
 hotspot={...hotspot,devices:[{name:'wlan0',supported:true}],client_configured:true,reason:'Désactivez d’abord les connexions Wi-Fi client avant d’utiliser le hotspot.'};
 await page.evaluate(()=>refresh());
 assert.equal(await page.isVisible('#hotspot-form'),false,'saved autoconnecting clients block hotspot');
 await page.click('#hotspot-install');await page.waitForFunction(()=>networkReport.hotspot.installed&&!networkBusy);
 assert.deepEqual(calls.at(-1),{path:'/api/v1/hotspot/install',body:{}});
 assert.match(dialogs.at(-1),/Aucun redémarrage/);
 assert.equal(await page.isVisible('#hotspot-form'),false,'installing packages never disables client Wi-Fi');
 await page.click('#hotspot-client-disable');await page.waitForSelector('#hotspot-form',{state:'visible'});
 assert.deepEqual(calls.at(-1),{path:'/api/v1/network/apply',body:{interface:'wlan0',action:'wifi-disable'}});
 await page.fill('#hotspot-ssid','Jeego maison');await page.fill('#hotspot-password','hotspot-private');
 await page.evaluate(()=>refresh());assert.equal(await page.inputValue('#hotspot-password'),'hotspot-private','polling preserves hotspot input');
 const activationDialogs=dialogs.length;
 await page.click('#hotspot-start');await page.waitForSelector('#hotspot-stop',{state:'visible'});
 assert.equal(dialogs.length,activationDialogs,'initial activation needs no confirmation dialog');
 assert.equal(await page.isVisible('#network-pending'),false,'initial activation never asks to confirm access');
 assert.equal(await page.locator('#hotspot-link').count(),0,'the redundant hotspot Open button is removed');
 hotspot={...hotspot,clients_known:true,clients:[{name:'Téléphone <script>',mac:'02:11:22:33:44:55',ip:'10.42.0.42'},{mac:'02:11:22:33:44:66'}]};
 const hotspotNic={name:'wlan0',connected:true,up:true,wireless:true,hotspot:true,ssid:'Jeego maison',manager:'NetworkManager',mode:'shared',addresses:['10.42.0.1/24'],dns:[],signal:0};
 network.interfaces.push(hotspotNic);
 await page.evaluate(()=>refresh());
 assert.equal(await page.textContent('#connections-count'),'1 connexion active','the hotspot is excluded from the uplink count');
 const hotspotCard=page.locator('.connection-card').filter({hasText:'Hotspot · Jeego maison'});
 assert.equal(await hotspotCard.count(),1);
 assert.equal(await hotspotCard.locator('.pill').textContent(),'Actif');
 assert.equal(await hotspotCard.getByText('DNS actifs',{exact:true}).count(),0);
 assert.equal(await hotspotCard.getByText('Signal',{exact:true}).count(),0);
 assert.equal(await page.textContent('#hotspot-clients'),'2 clients connectés');
 await hotspotCard.locator('[data-hotspot-clients]').click();
 await page.waitForSelector('#hotspot-clients-dialog',{state:'visible'});
 assert.equal(await page.locator('#hotspot-clients-rows tr').count(),2);
 assert.equal(await page.locator('#hotspot-clients-rows tr').first().textContent(),'Téléphone <script>02:11:22:33:44:5510.42.0.42');
 assert.equal(await page.locator('#hotspot-clients-rows script').count(),0,'DHCP hostnames are text, never HTML');
 assert.match(await page.locator('#hotspot-clients-rows tr').last().textContent(),/Nom indisponible.*Indisponible/);
 assert.equal(await page.evaluate(()=>{const d=document.getElementById('hotspot-clients-dialog');return d.scrollWidth<=d.clientWidth&&document.documentElement.scrollWidth<=innerWidth;}),true,'client table stays within a mobile dialog');
 await mkdir('/tmp/jeego-ui',{recursive:true});await page.screenshot({path:'/tmp/jeego-ui/hotspot-clients-mobile.png'});
 await page.setViewportSize({width:1280,height:1000});
 await page.screenshot({path:'/tmp/jeego-ui/hotspot-clients-desktop.png'});
 hotspot={...hotspot,clients:[]};await page.evaluate(()=>refresh());
 assert.equal(await page.textContent('#hotspot-clients'),'0 clients connectés');
 assert.equal(await page.textContent('#hotspot-clients-message'),'Aucun client connecté.');
 assert.equal(await page.locator('#hotspot-clients-rows tr').count(),0,'disconnected clients disappear while the dialog is open');
 hotspot={...hotspot,clients_known:false,clients_error:'Pilote Wi-Fi indisponible'};await page.evaluate(()=>refresh());
 assert.equal(await page.textContent('#hotspot-clients'),'Clients indisponibles');
 assert.equal(await page.textContent('#hotspot-clients-message'),'Pilote Wi-Fi indisponible');
 await page.keyboard.press('Escape');await page.click('#hotspot-clients');await page.click('#hotspot-clients-close');
 network.interfaces.splice(0,1);await page.evaluate(()=>refresh());
 assert.equal(await page.textContent('#connections-count'),'0 connexions actives','a standalone hotspot is still displayed with no uplink');
 assert.equal(await page.locator('.connection-card').count(),1);
 network.interfaces.unshift({name:'eth0',connected:true,up:true,addresses:['192.168.1.10/24'],dns:[]});
 await page.setViewportSize({width:375,height:900});
 assert.deepEqual(calls.at(-1),{path:'/api/v1/network/apply',body:{interface:'wlan0',action:'hotspot',ssid:'Jeego maison',password:'hotspot-private',security:'wpa-psk'}});
 assert.equal(await page.inputValue('#hotspot-password'),'');
 assert.equal(await page.isVisible('#hotspot-form'),false);
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'hotspot mobile layout does not overflow');
 await mkdir('/tmp/jeego-ui',{recursive:true});await page.screenshot({path:'/tmp/jeego-ui/hotspot-mobile.png',fullPage:true});
 await page.setViewportSize({width:1280,height:1000});await page.screenshot({path:'/tmp/jeego-ui/hotspot-desktop.png',fullPage:true});
 await page.click('#hotspot-edit');await page.waitForSelector('#hotspot-form',{state:'visible'});
 await page.fill('#hotspot-ssid','Jeego modifié');await page.selectOption('#hotspot-security','sae');await page.fill('#hotspot-password','changed-private');
 await page.click('#hotspot-start');await page.waitForFunction(()=>!networkBusy);
 assert.match(dialogs.at(-1),/confirmez sous deux minutes/);
 assert.equal(calls.at(-1).body.security,'sae');
 assert.match(await page.textContent('#hotspot-security-hint'),/SAE/);
 assert.equal(await page.getAttribute('#hotspot-password','maxlength'),'63');
 assert.equal(await page.locator('footer').textContent().then(t=>t.includes('Version')),false);
 await page.waitForSelector('#network-pending',{state:'visible'});
 await page.click('#network-confirm');await page.waitForSelector('#network-pending',{state:'hidden'});
 assert.equal(await page.inputValue('#hotspot-password'),'');
 // A cached observation cannot replace a newer explicit network read.
 await page.evaluate(()=>renderNetwork({network:{...networkReport,checked_at:'2000-01-01T00:00:00Z',hotspot:{...networkReport.hotspot,active:false,enabled:false},pending:null}}));
 assert.equal(await page.textContent('#hotspot-state'),'Actif');
 // Applying is distinct from the actual two-minute confirmation phase.
 await page.evaluate(()=>renderNetwork({network:{...networkReport,checked_at:new Date().toISOString(),pending:{id:'applying',action:'hotspot',interface:'wlan0',phase:'applying',no_confirmation:true,deadline:new Date(Date.now()+120000).toISOString()}}}));
 assert.equal(await page.textContent('#hotspot-state'),'Activation en cours…');
 assert.equal(await page.isVisible('#network-pending'),false);
 await page.evaluate(()=>refresh());
 await page.click('#hotspot-stop');await page.waitForSelector('#hotspot-form',{state:'visible'});
 await page.fill('#hotspot-password','not-retained');await page.click('#tab-hote');await page.waitForFunction(()=>document.getElementById('hotspot-password').value==='');await page.click('#tab-reseau');
 await page.evaluate(()=>{document.getElementById('cellular-pin').value='1234';window.dispatchEvent(new CustomEvent('jeego-auth',{detail:false}));});assert.equal(await page.inputValue('#cellular-pin'),'');
 assert.deepEqual(errors,[]);console.log('NetworkManager/Cellular UI: install, reboot notice, cancellation, no-reboot activation, guards, installation, errors, modem discovery, secrets, failover, disable and mobile passed');
} finally {await browser.close();await new Promise(r=>server.close(r));}
