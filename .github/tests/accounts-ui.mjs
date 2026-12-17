import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile, mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
import {checkSecretCopy} from './clipboard-checks.mjs';
const {chromium,webkit}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const browserName=process.env.BROWSER || 'chromium';
const errors=[];
let lists=0, resets=0, statuses=0, failList=false, failReset=false, empty=false, stopped=false, delay=0;
let users=['admin','Loïc <admin>;$(test)'];
const instance='a'.repeat(32), secret='aB3de-F6ghi-Jk7Lm';
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(value,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/status'){
  statuses++;
  json({version:'0.10.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 13',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:stopped?'stopped':'healthy',container_status:stopped?'exited':'running',state:{id:instance,phase:'ready',mode:'auto',desired:'running',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false}});return;
 }
 if(req.url==='/api/v1/jeedom/accounts'){
  lists++;
  if(delay) await new Promise(r=>setTimeout(r,delay));
  json(failList?{error:'Core indisponible'}:{instance_id:instance,users:empty?[]:users},failList?409:200);return;
 }
 if(req.url==='/api/v1/jeedom/password'){
  assert.equal(req.method,'POST');assert.equal(req.headers['x-jeehost-csrf'],'test');
  let raw='';for await(const chunk of req)raw+=chunk;
  assert.deepEqual(JSON.parse(raw),{instance_id:instance,login:users[1],confirm:true});resets++;
  await new Promise(r=>setTimeout(r,500));
  json(failReset?{error:'Compte disparu'}:{password:secret},failReset?409:200);return;
 }
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await ({chromium,webkit}[browserName]).launch({headless:true,...(browserName==='chromium'?{executablePath:process.env.CHROME_PATH,args:['--no-sandbox']}:{})});
try{
 await mkdir('/tmp/jeehost-ui',{recursive:true});
 const page=await browser.newPage({viewport:{width:1280,height:1050}});page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port);
 await page.waitForFunction(()=>!document.getElementById('password-open').disabled);
 await page.waitForFunction(()=>document.getElementById('updated').textContent.includes('Dernier relevé'));
 // Regular state polling and tab navigation must never query accounts.
 await page.click('#tab-services');await page.click('#tab-accueil');
 await new Promise(r=>setTimeout(r,2700));assert.ok(statuses>=2);assert.equal(lists,0);
 const open=async()=>{await page.click('#password-open');await page.waitForFunction(()=>!document.getElementById('password-form').hidden);};
 await open();assert.equal(lists,1);
 assert.equal(await page.locator('#password-user option').count(),2);
 assert.equal(await page.locator('#password-user admin').count(),0);
 await page.selectOption('#password-user',users[1]);
 assert.equal(await page.isDisabled('#password-submit'),true);
 await page.check('#password-confirm');
 await page.selectOption('#password-user','admin');
 assert.equal(await page.isChecked('#password-confirm'),false,'changing user clears confirmation');
 await page.selectOption('#password-user',users[1]);await page.check('#password-confirm');
 await page.click('#password-submit');
 assert.equal(await page.isDisabled('#password-submit'),true);
 assert.equal(await page.isDisabled('#password-close'),true);
 await page.keyboard.press('Escape');assert.equal(await page.locator('#password-dialog').evaluate(e=>e.open),true);
 await page.waitForFunction(()=>!document.getElementById('password-result').hidden);
 assert.equal(resets,1);assert.equal(await page.inputValue('#password-value'),secret);
 assert.equal(await page.textContent('#password-login'),users[1]);
 await checkSecretCopy(page,'password-value','password-copy');
 assert.equal(await page.evaluate(s=>JSON.stringify(localStorage).includes(s)||JSON.stringify(sessionStorage).includes(s),secret),false);
 await page.screenshot({path:'/tmp/jeehost-ui/accounts-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
 await page.screenshot({path:'/tmp/jeehost-ui/accounts-mobile.png',fullPage:true});
 await page.click('#password-close');await page.waitForFunction(()=>document.getElementById('password-value').value==='');
 assert.equal(await page.textContent('#password-login'),'');
 users=['new-admin',users[1]];await open();assert.equal(lists,2);
 assert.equal(await page.locator('#password-user option').first().textContent(),'new-admin');
 failReset=true;await page.selectOption('#password-user',users[1]);await page.check('#password-confirm');await page.click('#password-submit');
 await page.waitForFunction(()=>!document.getElementById('password-error').hidden);
 assert.equal(resets,2);assert.equal(await page.inputValue('#password-value'),'');assert.equal(await page.isHidden('#password-form'),true);
 await page.click('#password-close');
 failList=true;await page.click('#password-open');await page.waitForFunction(()=>!document.getElementById('password-error').hidden);
 assert.equal(await page.textContent('#password-error'),'Core indisponible');await page.click('#password-close');
 failList=false;empty=true;await page.click('#password-open');await page.waitForFunction(()=>document.getElementById('password-message').textContent==='Aucun compte Jeedom disponible.');
 assert.equal(await page.isHidden('#password-form'),true);await page.click('#password-close');
 empty=false;delay=600;await page.click('#password-open');await page.click('#password-close');
 await new Promise(r=>setTimeout(r,800));assert.equal(await page.locator('#password-user option').count(),0,'late response ignored after close');
 stopped=true;await page.waitForFunction(()=>document.getElementById('password-open').disabled);
 assert.deepEqual(errors,[]);
 console.log('Accounts UI: no eager reads, fresh lists, escaped users, explicit confirmation, one reset, secret cleared, failures, cancellation, stopped Core and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
