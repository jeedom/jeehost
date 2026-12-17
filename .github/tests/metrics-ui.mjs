import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const errors=[],calls=[];
let batteryReads=0, machineType='Luna';
let failed=false,empty=false,delayed=false,legacy=false,oneInterface=false,batteryAvailable=true;
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(body,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(body));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/status'){json({version:'0.19.1',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'jeedom-luna',machine_type:machineType,docker:{state:'available'},resources:batteryAvailable?{battery_percent:0}:{},checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true},self_update:{enabled:false}});return;}
 if(req.url==='/api/v1/host/battery'){
  batteryReads++;
  json({gauge:batteryAvailable?{capacity:'0',current_now:'-235000',temp:'274',time_to_empty_now:'5400',cycle_count:'0'}:{},
   charger:{online:'1',status:'Charging',model_name:'BQ25895',voltage_now:'3900000'}});return;
 }
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url.startsWith('/api/v1/metrics?')){
  const target=new URL(req.url,'http://localhost').searchParams.get('target');calls.push(target);
  if(delayed)await new Promise(r=>setTimeout(r,600));
  if(failed){json({error:'Historique indisponible'},503);return;}
  const to=Date.now(),from=to-86400000;
  const points=empty?[]:Array.from({length:288},(_,i)=>({at:new Date(from+(i+1)*300000).toISOString(),cpu_percent:i===100?null:target==='service:lns'?30:10+Math.sin(i/10)*6,memory_bytes:i===100?null:1024**3+i*100000,disk_bytes:target==='compose:cloud'?null:12*1024**3+i*200000}));
  if(target==='host'&&!legacy) points.forEach((point,i)=>{
   if(i!==100) point.battery_percent=i===101?0:Math.round(70+Math.sin(i/10)*25);
  });
  const network=target==='host'&&!legacy&&!empty?['eth0','wlan0'].slice(0,oneInterface?1:2).map((name,n)=>({name,points:points.map((p,i)=>({at:p.at,receive_bytes_per_second:i===100?null:i===101?0:1250000+n*125000,transmit_bytes_per_second:i===100?null:i===101?0:250000+Math.cos(i/12)*100000}))})):[];
  json({target,network,from:new Date(from).toISOString(),to:new Date(to).toISOString(),interval_seconds:300,entities:[{id:'host',name:'Hôte',kind:'host'},{id:'jeedom',name:'Jeedom',kind:'jeedom'},{id:'service:lns',name:'LNS <script>alert(1)</script>',kind:'service'},{id:'compose:cloud',name:'Cloud',kind:'service'}],points});return;
 }
 const filename=req.url==='/'?'index.html':req.url.slice(1);
 try {const data=await readFile('internal/web/static/'+filename);res.writeHead(200,{'Content-Type':filename.endsWith('.js')?'text/javascript':filename.endsWith('.css')?'text/css':filename.endsWith('.png')?'image/png':'text/html'});res.end(data);}catch{res.writeHead(404);res.end();}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 await mkdir('/tmp/jeehost-ui',{recursive:true});
 const page=await browser.newPage({viewport:{width:1280,height:1000},locale:'fr-FR'});page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port+'/#evenements');
 await page.waitForSelector('#panel-evenements:visible');assert.equal(calls.length,0,'no metrics polling outside tab');
 await page.click('#tab-accueil');await page.waitForSelector('#host-battery:visible');
 assert.equal(await page.textContent('#host-battery'),'Batterie · 0 %');
 assert.equal(batteryReads,0,'details are read on demand');
 const batteryDialog=page.getByRole('dialog',{name:'Batterie de la Luna'});
 await page.focus('#host-battery');await page.keyboard.press('Enter');
 await batteryDialog.getByText('−235 mA',{exact:true}).or(batteryDialog.getByText('-235 mA',{exact:true})).waitFor();
 for(const text of ['0 %','27,4 °C','1 h 30 min','Connectée','3,9 V']) await batteryDialog.getByText(text,{exact:true}).waitFor();
 await page.keyboard.press('Escape');await batteryDialog.waitFor({state:'hidden'});
 assert.equal(await page.locator('#host-battery').evaluate(n=>document.activeElement===n),true);
 batteryAvailable=false;await page.waitForFunction(()=>document.getElementById('host-battery').textContent==='Batterie');
 await page.setViewportSize({width:320,height:700});await page.click('#host-battery');
 await batteryDialog.getByText('Aucune mesure disponible.').waitFor();
 await batteryDialog.getByText('Connectée',{exact:true}).waitFor();
 assert.equal(await batteryDialog.evaluate(n=>n.scrollWidth<=n.clientWidth),true,'battery details fit on mobile');
 await batteryDialog.getByRole('button',{name:'Actualiser'}).click();await batteryDialog.getByText('BQ25895').waitFor();
 assert.equal(batteryReads,3);
 await batteryDialog.getByRole('button',{name:'Fermer'}).click();
 machineType='DIY';await page.waitForSelector('#host-battery',{state:'hidden'});
 await page.setViewportSize({width:1280,height:1000});
 await page.click('#tab-historique');await page.waitForFunction(()=>document.getElementById('metrics-cpu-value').textContent!=='—');
 assert.equal(await page.locator('#panel-historique canvas').count(),6);
 assert.equal(await page.locator('#host-battery').isVisible(),false);
 assert.equal(await page.locator('#metrics-position').count(),0,'Relevé bar removed');
 const inspect=async(selector,index,pointerType='mouse')=>{
  const plot=page.locator(selector).first().locator('.u-over');await plot.scrollIntoViewIfNeeded();
  const position=await plot.evaluate((node,index)=>{
   const rect=node.getBoundingClientRect();
   return {clientX:rect.left+rect.width*(index+1)/288,clientY:rect.top+100};
  },index);
  await plot.dispatchEvent('pointerdown',{...position,pointerType});
 };
 assert.deepEqual(await page.locator('#metrics-network h3').allTextContents(),['eth0','wlan0']);
 assert.match(await page.locator('#metrics-network .traffic-in strong').first().textContent(),/10 Mbit\/s/);
 assert.match(await page.locator('#metrics-network .traffic-out strong').first().textContent(),/Mbit\/s/);
 const colors=await page.locator('#metrics-network canvas').first().evaluate(canvas=>{
  const {data}=canvas.getContext('2d').getImageData(0,0,canvas.width,canvas.height);
  let incoming=false,outgoing=false;
  for(let i=0;i<data.length;i+=4){
   if(data[i]===57&&data[i+1]===121&&data[i+2]===174)incoming=true;
   if(data[i]===184&&data[i+1]===94&&data[i+2]===45)outgoing=true;
  }
  return {incoming,outgoing};
 });
 assert.deepEqual(colors,{incoming:true,outgoing:true},'both traffic curves are drawn');
 await page.emulateMedia({colorScheme:'dark'});
 await page.waitForFunction(()=>document.documentElement.dataset.theme==='dark');
 const darkColors=await page.locator('#metrics-network canvas').first().evaluate(canvas=>{
  const {data}=canvas.getContext('2d').getImageData(0,0,canvas.width,canvas.height);
  const has=(r,g,b)=>data.some((v,i)=>i%4===0&&v===r&&data[i+1]===g&&data[i+2]===b&&data[i+3]===255);
  return {incoming:has(121,184,236),outgoing:has(240,173,122)};
 });
 assert.deepEqual(darkColors,{incoming:true,outgoing:true},'visible charts redraw in the dark palette');
 assert.equal(calls.length,1,'changing appearance does not refetch metrics');
 await page.screenshot({path:'/tmp/jeehost-ui/history-network-dark.png',fullPage:true});
 await page.emulateMedia({colorScheme:'light'});
 await page.waitForFunction(()=>document.documentElement.dataset.theme==='light');
 assert.match(await page.textContent('#metrics-memory-value'),/Gio/);assert.equal(calls.length,1);
 await new Promise(r=>setTimeout(r,3000));assert.equal(calls.length,1,'status polling does not refetch a whole history');
 await inspect('#metrics-network .metric-plot',100);
 const cursors=await page.locator('#panel-historique .u-cursor-x').evaluateAll(nodes=>nodes.map(node=>{
  const plot=node.parentElement.getBoundingClientRect();
  return (node.getBoundingClientRect().left-plot.left)/plot.width;
 }));
 assert.equal(cursors.length,6);
 assert(cursors.every(position=>Math.abs(position-101/288)<0.01),'all cursors follow the selected sample');
 assert.equal(await page.locator('#metrics-network .traffic-in strong').first().textContent(),'Indisponible');
 assert.equal(await page.textContent('#metrics-battery-value'),'—','missing battery sample remains a gap');
 await page.locator('#metrics-network .metric-plot').first().focus();await page.keyboard.press('ArrowRight');
 assert.equal(await page.locator('#metrics-network .traffic-in strong').first().textContent(),'0 bit/s');
 assert.equal(await page.locator('#metrics-network .traffic-out strong').first().textContent(),'0 bit/s');
 assert.equal(await page.textContent('#metrics-battery-value'),'0 %','the battery chart preserves a measured zero');
 await page.locator('#metrics-network .u-over').first().hover({position:{x:100,y:100}});
 assert.notEqual(await page.locator('#metrics-network .traffic-in strong').first().textContent(),'0 bit/s','traffic chart supports pointer inspection');
 await mkdir('/tmp/jeehost-ui',{recursive:true});
 await page.screenshot({path:'/tmp/jeehost-ui/history-network-desktop.png',fullPage:true});
 for(const width of [375,320]){
  await page.setViewportSize({width,height:900});
  await inspect('#metrics-network .metric-plot',100,'touch');
  assert.equal(await page.locator('#metrics-network .traffic-in strong').first().textContent(),'Indisponible','touch selects a gap');
  await inspect('#metrics-network .metric-plot',101,'touch');
  assert.equal(await page.locator('#metrics-network .traffic-out strong').first().textContent(),'0 bit/s','touch selects a measured zero');
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'network fits '+width);
  assert((await page.locator('#metrics-network canvas').evaluateAll(nodes=>nodes.map(n=>n.clientWidth))).every(w=>w>150));
 }
 await page.screenshot({path:'/tmp/jeehost-ui/history-network-mobile.png',fullPage:true});
 await page.setViewportSize({width:1280,height:1000});
 legacy=true;await page.click('#metrics-refresh');await page.waitForSelector('#metrics-network-section',{state:'hidden'});
 assert.equal(await page.locator('#metrics-battery-card').isVisible(),false,'old records have no battery chart');
 assert.notEqual(await page.textContent('#metrics-cpu-value'),'—','old records retain resource charts');
 legacy=false;oneInterface=true;await page.click('#metrics-refresh');await page.waitForSelector('#metrics-network-section:visible');
 assert.equal(await page.locator('#metrics-network canvas').count(),1,'removed interface charts are cleared');
 oneInterface=false;
 await page.selectOption('#metrics-target','service:lns');await page.waitForFunction(()=>document.getElementById('metrics-cpu-value').textContent==='30 %');
 assert.equal(await page.locator('#metrics-battery-card').isVisible(),false,'battery history belongs to the host');
 assert.deepEqual(calls,['host','host','host','service:lns']);assert.equal(await page.locator('#metrics-network-section').isVisible(),false,'host traffic is not attached to a service');assert.equal(await page.locator('#metrics-target script').count(),0);
 await inspect('#metrics-cpu',100);
 assert.equal(await page.textContent('#metrics-cpu-value'),'—','missing sample is not zero');
 await page.focus('#metrics-cpu');await page.keyboard.press('ArrowRight');
 assert.equal(await page.textContent('#metrics-cpu-value'),'30 %','keyboard inspection');
 await mkdir('/tmp/jeehost-ui',{recursive:true});await page.screenshot({path:'/tmp/jeehost-ui/history-desktop.png'});
 for(const width of [375,320]){
  await page.setViewportSize({width,height:900});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'no horizontal overflow at '+width);
  const charts=await page.locator('#panel-historique canvas').evaluateAll(nodes=>nodes.map(n=>({width:n.clientWidth,height:n.clientHeight})));
  assert(charts.every(c=>c.width>150&&c.height===220));
 }
 await page.screenshot({path:'/tmp/jeehost-ui/history-mobile.png',fullPage:true});
 await page.selectOption('#metrics-target','compose:cloud');await page.waitForFunction(()=>document.getElementById('metrics-detail').textContent.includes('externes'));
 assert.equal(await page.textContent('#metrics-disk-value'),'—');
 empty=true;await page.click('#metrics-refresh');await page.waitForSelector('#metrics-empty:visible');
 assert.equal(await page.locator('#metrics-network canvas').count(),0);assert.equal(await page.textContent('#metrics-time'),'—');
 empty=false;failed=true;await page.click('#metrics-refresh');await page.waitForSelector('#metrics-error:visible');
 assert.equal(await page.textContent('#metrics-cpu-value'),'—','failure clears obsolete charts');assert.equal(await page.locator('#metrics-network canvas').count(),0);
 failed=false;await page.click('#metrics-refresh');await page.waitForFunction(()=>document.getElementById('metrics-cpu-value').textContent!=='—');
 assert.equal(await page.locator('#metrics-error').isVisible(),false);
 delayed=true;await page.click('#metrics-refresh');await page.click('#tab-evenements');
 await page.waitForTimeout(800);assert.equal(await page.locator('#panel-evenements').isVisible(),true);
 const count=calls.length;await page.waitForTimeout(2800);assert.equal(calls.length,count,'leaving history stops fetching');
 assert.deepEqual(errors,[]);
 console.log('Metrics history: resources, network RX/TX curves, migration, gaps/zero, inspection, bounded polling and desktop/mobile passed');
}finally{await browser.close();server.close();}
