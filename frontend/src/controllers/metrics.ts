import type * as API from '../types/api';
import {element as el} from './dom';
import {setText, setChildren} from './content';
import {date, numberFormatters, memorySize, trafficRate, isFiniteNumber} from '../composables/format';
import {session} from '../composables/session';
import {request} from '../composables/api';
import {errorMessage} from '../composables/http';
import {navigation} from '../composables/navigation';

type MetricPoint = {at: string} & Partial<API.MetricsValues & API.MetricsTrafficValues>;
type MetricKey = keyof API.MetricsValues | keyof API.MetricsTrafficValues;
type MetricSeries<Key extends MetricKey = MetricKey> = {key: Key; color: string; dashed?: boolean; format: (value: number) => string};

export function mountMetrics() {
  let metricData: API.MetricsHistory | null = null;
  let metricRequest: AbortController | null = null;
  let metricCheckedAt = 0;
  let metricIndex = -1;
  const isVisible = () => navigation.active.value === 'historique' && !document.hidden && session.authenticated;

  // History is fetched only in its visible tab, at most once a minute. Charts use
  // native canvas: no CDN, chart dependency, streaming endpoint or browser archive.
  const metricTimeFormat = new Intl.DateTimeFormat('fr-FR',{hour:'2-digit',minute:'2-digit'});
  const metricSpecs: (MetricSeries<keyof API.MetricsValues> & {id: string})[] = [
    {key:'cpu_percent',id:'cpu',color:'--chart-blue',format:v => numberFormatters[1].format(v)+' %'},
    {key:'memory_bytes',id:'memory',color:'--chart-purple',format:memorySize},
    {key:'disk_bytes',id:'disk',color:'--chart-green',format:memorySize}
  ];
  const trafficSpecs: (MetricSeries<keyof API.MetricsTrafficValues> & {label: string})[] = [
    {key:'receive_bytes_per_second',label:'↓ Entrant',color:'--chart-blue',format:trafficRate},
    {key:'transmit_bytes_per_second',label:'↑ Sortant',color:'--chart-orange',dashed:true,format:trafficRate}
  ];
  let networkMetricCharts: {canvas: HTMLCanvasElement; outputs: HTMLElement[]; points: API.MetricsTrafficPoint[]}[] = [];
  function clearNetworkCharts() {
    networkMetricCharts=[];
    el('metrics-network').replaceChildren();el('metrics-network-section').hidden=true;
  }
  function buildNetworkCharts(data: API.MetricsHistory) {
    clearNetworkCharts();
    for (const iface of data.network || []) {
      const card=document.createElement('article');card.className='metric-chart';
      const title=document.createElement('h3');title.textContent=iface.name;
      const legend=document.createElement('div');legend.className='metric-legend';
      const outputs=trafficSpecs.map(spec=>{
        const item=document.createElement('p');item.className=spec.dashed?'traffic-out':'traffic-in';
        const label=document.createElement('span');label.textContent=spec.label;
        const output=document.createElement('strong');output.textContent='—';
        item.append(label,output);legend.append(item);return output;
      });
      const canvas=document.createElement('canvas');canvas.tabIndex=0;canvas.setAttribute('role','img');
      canvas.setAttribute('aria-label','Débits entrant et sortant de '+iface.name+' sur 24 heures');
      canvas.textContent='Graphique des débits entrant et sortant';
      card.append(title,legend,canvas);el('metrics-network').append(card);
      networkMetricCharts.push({canvas,outputs,points:iface.points});
    }
    el('metrics-network-section').hidden=networkMetricCharts.length===0;
  }
  function cancelMetrics() {
    metricRequest?.abort(); metricRequest=null;
    el('metrics-refresh').disabled=false;
  }
  function clearMetrics() {
    cancelMetrics();metricData=null;metricCheckedAt=0;metricIndex=-1;
    clearNetworkCharts();
    for (const spec of metricSpecs) {
      const canvas=el<HTMLCanvasElement>('metrics-'+spec.id);canvas.getContext('2d')?.clearRect(0,0,canvas.width,canvas.height);
      setText(el('metrics-'+spec.id+'-value'),'—');
    }
    setText(el('metrics-time'),'—');setText(el('metrics-detail'),'');
    el('metrics-empty').hidden=true;el('metrics-error').hidden=true;
    el('metrics-target').replaceChildren(new Option('Hôte','host'));
  }
  function update() {
    if (!isVisible()) {cancelMetrics();return;}
    refreshMetrics();
  }
  async function refreshMetrics(force=false) {
    if (!isVisible() || metricRequest) return;
    if (!force && Date.now()-metricCheckedAt<60000) return;
    const controller=new AbortController();metricRequest=controller;
    el('metrics-refresh').disabled=true;
    const target=el('metrics-target').value;
    try {
      const data=await request<API.MetricsHistory>('/api/v1/metrics?target='+encodeURIComponent(target),{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(8000)])});
      if (metricRequest!==controller || controller.signal.aborted || !isVisible()) return;
      metricData=data;metricCheckedAt=Date.now();metricIndex=data.points.length-1;
      setChildren(el('metrics-target'),data.entities.map(e=>new Option(e.name,e.id)));
      if (data.entities.some(e=>e.id===target)) el('metrics-target').value=target;
      else {el('metrics-target').value='host';metricCheckedAt=0;metricData=null;queueMicrotask(()=>refreshMetrics(true));return;}
      el('metrics-error').hidden=true;
      buildNetworkCharts(data);
      el('metrics-empty').hidden=data.points.some(p=>metricSpecs.some(spec=>isFiniteNumber(p[spec.key]))) || (data.network || []).some(iface=>iface.points.some(p=>trafficSpecs.some(spec=>isFiniteNumber(p[spec.key]))));
      setText(el('metrics-detail'),target==='host'?'Disque : système de fichiers de Jeego. Réseau : débits moyens mesurés par interface.':target.startsWith('external:') || target.startsWith('compose:')?'Disque indisponible pour les déploiements externes.':'Disque : volumes persistants.');
      renderMetricCharts();
    } catch (error) {
      if (metricRequest===controller && !controller.signal.aborted) {
        clearMetrics();el('metrics-target').value='host';
        setText(el('metrics-error'),errorMessage(error));el('metrics-error').hidden=false;
        metricCheckedAt=Date.now()-45000;
      }
    } finally {
      if (metricRequest===controller) {metricRequest=null;el('metrics-refresh').disabled=false;}
    }
  }
  function selectMetricPoint(index: number) {
    if (!metricData?.points.length) return;
    metricIndex=Math.max(0,Math.min(metricData.points.length-1,index));
    renderMetricCharts();
  }
  function renderMetricCharts() {
    const data = metricData;
    if (!data || !isVisible()) return;
    const points=data.points,selected=points[metricIndex];
    setText(el('metrics-time'),selected?date(selected.at):'—');
    for (const spec of metricSpecs) {
      const current=selected?.[spec.key];
      setText(el('metrics-'+spec.id+'-value'),isFiniteNumber(current)?spec.format(current):'—');
      drawMetricChart(el<HTMLCanvasElement>('metrics-'+spec.id),points,[spec],spec.id==='cpu'?'cpu':'bytes');
    }
    for (const chart of networkMetricCharts) {
      trafficSpecs.forEach((spec,i)=>setText(chart.outputs[i],trafficRate(chart.points[metricIndex]?.[spec.key])));
      drawMetricChart(chart.canvas,chart.points,trafficSpecs,'traffic');
    }
  }
  function drawMetricChart(canvas: HTMLCanvasElement, points: MetricPoint[], series: MetricSeries[], unit: 'cpu' | 'bytes' | 'traffic') {
    const width=canvas.clientWidth,height=220,dpr=window.devicePixelRatio||1;
    if (!width) return;
    canvas.width=Math.round(width*dpr);canvas.height=Math.round(height*dpr);
    const ctx=canvas.getContext('2d'), data=metricData;if (!ctx || !data) return;ctx.scale(dpr,dpr);ctx.font='11px system-ui';
    const palette=getComputedStyle(document.documentElement);
    const color=(token: string)=>palette.getPropertyValue(token).trim();
    const from=Date.parse(data.from),to=Date.parse(data.to);
    const selected=points[metricIndex];
    const values=points.flatMap(p=>series.map(spec=>p[spec.key])).filter(isFiniteNumber);
    const max=unit==='cpu'?100:Math.max(1,...values)*1.15;
    const axisFormat=unit==='cpu'?series[0].format:unit==='traffic'?trafficRate:((value: number)=>numberFormatters[1].format(value/(max>=1024**3?1024**3:1024**2))+(max>=1024**3?' Gio':' Mio'));
    const ticks=Array.from({length:5},(_,n)=>axisFormat(max*(1-n/4)));
    const left=Math.ceil(Math.max(44,...ticks.map(text=>ctx.measureText(text).width+10))),right=12,top=16,bottom=32,w=width-left-right,h=height-top-bottom;
    canvas.dataset.plotLeft=String(left);
    const x=(at: string)=>left+(Date.parse(at)-from)/(to-from)*w;
    const y=(value: number)=>top+h-Math.min(max,Math.max(0,value))/max*h;
    ctx.lineWidth=1;
    for (let n=0;n<=4;n++) {
      const yy=top+h*n/4;ctx.strokeStyle=color('--line');ctx.beginPath();ctx.moveTo(left,yy);ctx.lineTo(width-right,yy);ctx.stroke();
      ctx.fillStyle=color('--muted');ctx.textAlign='right';ctx.fillText(ticks[n],left-6,yy+4);
    }
    const timeTicks=w<230?2:4;
    for (let n=0;n<=timeTicks;n++) {
      const xx=left+w*n/timeTicks;ctx.textAlign=n===0?'left':n===timeTicks?'right':'center';
      ctx.fillText(metricTimeFormat.format(new Date(from+(to-from)*n/timeTicks)),xx,height-8);
    }
    for (const spec of series) {
      const current=selected?.[spec.key];
      ctx.strokeStyle=color(spec.color);ctx.lineWidth=2;ctx.setLineDash(spec.dashed?[6,3]:[]);ctx.beginPath();let previous: number | null = null;
      for (const point of points) {
        const v=point[spec.key],at=Date.parse(point.at);
        if (!isFiniteNumber(v) || at<from || at>to) {previous=null;continue;}
        if (previous===null || at-previous>data.interval_seconds*1800) ctx.moveTo(x(point.at),y(v));
        else ctx.lineTo(x(point.at),y(v));
        previous=at;
      }
      ctx.stroke();ctx.setLineDash([]);
      // Small dots also show isolated samples and explicitly measured zeroes.
      ctx.fillStyle=color(spec.color);
      for (let i=0;i<points.length;i++) {
        const p=points[i],value=p[spec.key];if (!isFiniteNumber(value)) continue;
        const adjacent=[points[i-1],points[i+1]].some(other=>other && isFiniteNumber(other[spec.key]) && Math.abs(Date.parse(other.at)-Date.parse(p.at))<=data.interval_seconds*1800);
        if (!spec.dashed || !adjacent) {ctx.beginPath();ctx.arc(x(p.at),y(value),1.6,0,2*Math.PI);ctx.fill();}
      }
      if (selected) {
        const xx=x(selected.at);ctx.strokeStyle=color('--chart-cursor');ctx.lineWidth=1;ctx.setLineDash([3,4]);ctx.beginPath();ctx.moveTo(xx,top);ctx.lineTo(xx,top+h);ctx.stroke();ctx.setLineDash([]);
        if (isFiniteNumber(current)) {ctx.fillStyle=color(spec.color);ctx.beginPath();ctx.arc(xx,y(current),4,0,2*Math.PI);ctx.fill();}
      }
    }
    if (!values.length) {ctx.fillStyle=color('--muted');ctx.textAlign='center';ctx.fillText('Aucune mesure disponible',left+w/2,top+h/2);}
  }
  window.addEventListener('jeego-theme',renderMetricCharts);
  el('metrics-refresh').addEventListener('click',()=>refreshMetrics(true));
  el('metrics-target').addEventListener('change',()=>{cancelMetrics();metricCheckedAt=0;refreshMetrics(true);});
  function inspectMetricPoint(event: PointerEvent) {
    const data=metricData;
    if (!data?.points.length) return;
    const canvas=(event.target as Element).closest<HTMLCanvasElement>('canvas');if (!canvas) return;
    const rect=canvas.getBoundingClientRect();
    const left=Number(canvas.dataset.plotLeft)||54;
    const ratio=Math.max(0,Math.min(1,(event.clientX-rect.left-left)/(rect.width-left-12)));
    const at=Date.parse(data.from)+(Date.parse(data.to)-Date.parse(data.from))*ratio;
    const index=data.points.reduce((best,p,i)=>Math.abs(Date.parse(p.at)-at)<Math.abs(Date.parse(data.points[best].at)-at)?i:best,0);
    selectMetricPoint(index);
  }
  el('panel-historique').addEventListener('pointermove',inspectMetricPoint);
  el('panel-historique').addEventListener('pointerdown',inspectMetricPoint);
  el('panel-historique').addEventListener('keydown',event=>{
    if ((event.target as Element).tagName!=='CANVAS' || !metricData?.points.length) return;
    const positions: Record<string, number> = {ArrowLeft:metricIndex-1,ArrowRight:metricIndex+1,Home:0,End:metricData.points.length-1};
    if (!Object.hasOwn(positions,event.key)) return;
    event.preventDefault();selectMetricPoint(positions[event.key]);
  });
  new ResizeObserver(()=>renderMetricCharts()).observe(el('metrics-cpu'));

  return {refresh: refreshMetrics, update, clear: clearMetrics};
}
