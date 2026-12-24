import {serveBranding} from './branding.mjs';
import {nextStatus} from './polling.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const errors=[];
let pending=null,tasks=[],holdRead=false,releaseRead,failConfirm=false,failCellular=false;
let networkReads=0, wifiWarning='';
const oldAt=new Date(Date.now()-60000).toISOString();
const nic=address=>({name:'wlan0',connected:true,up:true,wireless:true,ssid:'Maison',manager:'NetworkManager',mode:'dhcp',addresses:[address+'/24'],dns:[],dns_configured:[]});
const network=fresh=>({wifi_warning:wifiWarning,checked_at:fresh?new Date().toISOString():oldAt,interfaces:[nic(fresh?'192.168.1.42':'192.168.1.10')],pending,setup:{ready:true}});
const installation={enabled:true,instance_status:'stopped',container_status:'exited',settings:{image:'ghcr.io/jeedom/core:4.6.2'},state:{id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',recovery:{reason:'Panne observée (1/3) : relance en préparation'}}};
let mobile={checked_at:oldAt,installed:true,available:true,phase:'standby',settings:{enabled:true,apn:'test'},modems:[]};
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(value,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.method==='POST'){
  let raw='';for await(const chunk of req)raw+=chunk;
  assert.equal(req.headers['x-jeehost-csrf'],'test');
  if(req.url==='/api/v1/network/confirm'){
   if(failConfirm){json({error:'Confirmez depuis la nouvelle adresse.'},409);return;}
   pending=null;
  }
  if(req.url==='/api/v1/cellular/install'&&failCellular){json({error:'Installation temporairement indisponible.'},503);return;}
  json({status:'accepted'},202);return;
 }
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json(tasks);return;}
 if(req.url==='/api/v1/network/status'){
  networkReads++;
  if(holdRead)await new Promise(resolve=>{releaseRead=resolve;});
  json(network(true));return;
 }
 if(req.url==='/api/v1/cellular/status'){json(mobile);return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.25.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeehost',docker:{state:'available'},architecture:'arm64',distribution:'Debian 11',checked_at:new Date().toISOString()},installation,network:network(false),cellular:mobile,tasks,self_update:{enabled:false}});return;
 }
 const name=req.url==='/'?'index.html':req.url.slice(1);
 if(!/^(index\.html|theme\.js|app\.js|auth\.js|access\.js|console\.js|style\.css|xterm(?:-fit)?\.js|xterm\.css|jeedom-(?:logo|symbol)\.png)$/.test(name)){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.png')?'image/png':'text/html'});
 res.end(await readFile('internal/web/static/'+name));
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 await mkdir('/tmp/jeehost-ui',{recursive:true});
 const page=await browser.newPage({viewport:{width:1280,height:1000}});
 page.on('pageerror',error=>errors.push(error.message));
 const wait=fn=>page.waitForFunction(fn,undefined,{timeout:15000});
 await page.goto('http://127.0.0.1:'+server.address().port);
 await wait(()=>document.getElementById('recovery-message').textContent.includes('Panne observée'));
 assert.equal(await page.isVisible('#recovery-message'),true,'stopped Jeedom must explain pending recovery');
 installation.supervision_error='Stockage inaccessible : relance suspendue.';
 await nextStatus(page);
 assert.match(await page.textContent('#recovery-message'),/Stockage inaccessible/);
 assert.equal(await page.locator('#recovery-message.notice.error').count(),1);
 installation.supervision_error='';
 pending={id:'change',interface:'wlan0',action:'connect',phase:'applying',deadline:new Date(Date.now()+120000).toISOString()};
 await nextStatus(page);
 assert.equal(await page.isVisible('#network-pending'),true,'network progress remains visible outside network tab');
 assert.equal(await page.isEnabled('#network-confirm'),false);
 holdRead=true;
 pending={...pending,phase:'waiting',applied_at:new Date().toISOString(),expected_ip:'192.168.1.42'};
 await nextStatus(page);
 await wait(()=>document.getElementById('network-pending-title').textContent.includes('Actualisation'));
 assert.equal(await page.isEnabled('#network-confirm'),false,'confirmation waits for fresh address observation');
 assert.ok(networkReads>0);
 holdRead=false;releaseRead();
 await wait(()=>!document.getElementById('network-confirm').disabled);
 await page.click('#tab-reseau');
 await wait(()=>!document.getElementById('panel-reseau').hidden);
 assert.match(await page.textContent('#connections-list'),/192\.168\.1\.42/);
 assert.doesNotMatch(await page.textContent('#connections-list'),/192\.168\.1\.10/);
 failConfirm=true;
 await page.click('#network-confirm');
 await wait(()=>!document.getElementById('network-confirm-error').hidden);
 await nextStatus(page);
 assert.equal(await page.isVisible('#network-confirm-error'),true,'HTTP failure persists across polling');
 failConfirm=false;
 await page.click('#network-confirm');
 await wait(()=>document.getElementById('network-pending').hidden);
 tasks=[{id:'background',kind:'network-priority',status:'succeeded',step:'Priorités appliquées',logs:[],started_at:new Date().toISOString()}, {id:'failed-user',kind:'network-change',status:'failed',error:'Wi-Fi inaccessible',step:'Connexion',logs:[],started_at:oldAt}];
 await nextStatus(page);
 assert.match(await page.textContent('#network-error'),/Wi-Fi inaccessible/,'background reconciliation cannot conceal user failure');
 wifiWarning='Wi-Fi de la Luna bloqué. Redémarrez la box.';
 tasks.unshift({...tasks[0],id:'wifi-recovery',kind:'network-luna-wifi'});
 await page.click('#network-refresh');
 await wait(()=>document.getElementById('network-error').textContent.includes('Redémarrez'));
 assert.match(await page.textContent('#network-error'),/Wi-Fi inaccessible/,'Luna warning preserves the last user error');
 assert.equal(await page.isEnabled('#network-interface'),true,'Wi-Fi warning does not block network settings');
 wifiWarning='';
 await page.click('#network-refresh');
 await wait(()=>!document.getElementById('network-error').textContent.includes('Redémarrez'));
 mobile={...mobile,phase:'uninstalled',installed:false};failCellular=true;
 await nextStatus(page);
 await page.click('#cellular-install');
 await wait(()=>!document.getElementById('cellular-error').hidden);
 await nextStatus(page);
 assert.match(await page.textContent('#cellular-error'),/temporairement indisponible/);
 failCellular=false;
 await page.click('#cellular-install');
 await wait(()=>document.getElementById('cellular-error').hidden);
 mobile={...mobile,checked_at:new Date().toISOString(),installed:true,phase:'error',reason:'Accès Internet 4G non confirmé.'};
 await page.click('#cellular-refresh');
 await wait(()=>document.getElementById('cellular-state').textContent==='Secours à vérifier');
 mobile={...mobile,checked_at:oldAt,phase:'standby',reason:''};
 await nextStatus(page);
 assert.match(await page.textContent('#cellular-reason'),/Internet 4G/,'old status cannot overwrite manual modem read');
 for(const width of [1280,375]){
  await page.setViewportSize({width,height:1000});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'network layout fits viewport');
  await page.screenshot({path:'/tmp/jeehost-ui/final-review-'+width+'.png',fullPage:true});
 }
 // A late read must not restore a banner after the session was locked.
 holdRead=true;
 const pendingRead=page.waitForRequest(r=>new URL(r.url()).pathname==='/api/v1/network/status');
 await page.click('#network-refresh');
 await pendingRead;
 await page.evaluate(()=>window.JeehostAuth.lock('Session expirée.'));
 holdRead=false;releaseRead();
 assert.equal(await page.locator('#network-pending').evaluate(e=>e.hidden),true);
 assert.deepEqual(errors,[]);
 console.log('Final review: delayed IPv4, fresh observations, persistent errors, background tasks, 4G refresh, supervision diagnostics, session isolation and desktop/mobile layout passed.');
}finally{holdRead=false;releaseRead?.();await browser.close();await new Promise(resolve=>server.close(resolve));}
