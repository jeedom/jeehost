import uPlot from 'uplot';
import 'uplot/dist/uPlot.min.css';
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
type MetricUnit = 'percent' | 'bytes' | 'traffic';

export function mountMetrics() {
  let metricData: API.MetricsHistory | null = null;
  let metricRequest: AbortController | null = null;
  let metricCheckedAt = 0;
  let metricIndex = -1;
  let metricTimes: number[] = [];
  const isVisible = () => navigation.active.value === 'historique' && !document.hidden && session.authenticated;

  // History is fetched only in its visible tab, at most once a minute.
  const metricTimeFormat = new Intl.DateTimeFormat('fr-FR',{hour:'2-digit',minute:'2-digit'});
  const metricSpecs: (MetricSeries<keyof API.MetricsValues> & {id: string; unit: MetricUnit})[] = [
    {key:'cpu_percent',id:'cpu',unit:'percent',color:'--chart-blue',format:v => numberFormatters[1].format(v)+' %'},
    {key:'memory_bytes',id:'memory',unit:'bytes',color:'--chart-purple',format:memorySize},
    {key:'disk_bytes',id:'disk',unit:'bytes',color:'--chart-green',format:memorySize},
    {key:'battery_percent',id:'battery',unit:'percent',color:'--chart-green',format:v => numberFormatters[0].format(v)+' %'}
  ];
  const trafficSpecs: (MetricSeries<keyof API.MetricsTrafficValues> & {label: string})[] = [
    {key:'receive_bytes_per_second',label:'↓ Entrant',color:'--chart-blue',format:trafficRate},
    {key:'transmit_bytes_per_second',label:'↑ Sortant',color:'--chart-orange',dashed:true,format:trafficRate}
  ];
  let networkMetricCharts: {host: HTMLElement; outputs: HTMLElement[]; points: API.MetricsTrafficPoint[]}[] = [];
  const plots = new Map<HTMLElement, uPlot>();
  const resizePlots = new ResizeObserver(entries => {
    for (const {target, contentRect} of entries) {
      const plot = plots.get(target as HTMLElement);
      const width = Math.floor(contentRect.width);
      if (plot && width > 0 && width !== plot.width) plot.setSize({width, height: plot.height});
    }
  });

  function destroyPlots() {
    resizePlots.disconnect();
    for (const [host, plot] of plots) {
      plot.destroy();
      host.classList.remove('metric-plot-empty');
    }
    plots.clear();
  }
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
      const host = document.createElement('div');
      host.className = 'metric-plot';
      host.tabIndex = 0;
      host.setAttribute('role', 'img');
      host.setAttribute('aria-label', 'Débits entrant et sortant de ' + iface.name + ' sur 24 heures');
      card.append(title, legend, host);el('metrics-network').append(card);
      networkMetricCharts.push({host, outputs, points: iface.points});
    }
    el('metrics-network-section').hidden=networkMetricCharts.length===0;
  }
  function cancelMetrics() {
    metricRequest?.abort(); metricRequest=null;
    el('metrics-refresh').disabled=false;
  }
  function clearMetrics() {
    cancelMetrics();metricData=null;metricCheckedAt=0;metricIndex=-1;metricTimes=[];
    destroyPlots();
    clearNetworkCharts();
    el('metrics-battery-card').hidden = true;
    for (const spec of metricSpecs) setText(el('metrics-'+spec.id+'-value'),'—');
    setText(el('metrics-time'),'—');setText(el('metrics-detail'),'');
    el('metrics-empty').hidden=true;el('metrics-error').hidden=true;
    el('metrics-target').replaceChildren(new Option('Hôte','host'));
  }
  function update() {
    if (!isVisible()) {cancelMetrics();return;}
    if (!plots.size) renderMetricCharts();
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
      metricTimes = data.points.map(point => Date.parse(point.at) / 1000);
      setChildren(el('metrics-target'),data.entities.map(e=>new Option(e.name,e.id)));
      if (data.entities.some(e=>e.id===target)) el('metrics-target').value=target;
      else {el('metrics-target').value='host';metricCheckedAt=0;metricData=null;queueMicrotask(()=>refreshMetrics(true));return;}
      el('metrics-error').hidden=true;
      destroyPlots();
      buildNetworkCharts(data);
      el('metrics-battery-card').hidden = target !== 'host' || !data.points.some(point => isFiniteNumber(point.battery_percent));
      el('metrics-empty').hidden=data.points.some(p=>metricSpecs.some(spec=>isFiniteNumber(p[spec.key]))) || (data.network || []).some(iface=>iface.points.some(p=>trafficSpecs.some(spec=>isFiniteNumber(p[spec.key]))));
      setText(el('metrics-detail'),target==='host'?'Disque : système de fichiers de Jeehost. Réseau : débits moyens mesurés par interface.':target.startsWith('external:') || target.startsWith('compose:')?'Disque indisponible pour les déploiements externes.':'Disque : volumes persistants.');
      renderMetricValues(data);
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
    const next = Math.max(0, Math.min(metricData.points.length - 1, index));
    if (next === metricIndex) return;
    metricIndex = next;
    renderMetricValues(metricData);
    for (const plot of plots.values()) positionCursor(plot);
  }

  function renderMetricValues(data: API.MetricsHistory) {
    const selected = data.points[metricIndex];
    setText(el('metrics-time'), selected ? date(selected.at) : '—');
    for (const spec of metricSpecs) {
      const value = selected?.[spec.key];
      setText(el('metrics-' + spec.id + '-value'), isFiniteNumber(value) ? spec.format(value) : '—');
    }
    for (const chart of networkMetricCharts) {
      trafficSpecs.forEach((spec, index) => setText(chart.outputs[index], trafficRate(chart.points[metricIndex]?.[spec.key])));
    }
  }

  function positionCursor(plot: uPlot) {
    const time = metricTimes[metricIndex];
    if (time !== undefined) plot.setCursor({left: plot.valToPos(time, 'x'), top: 0}, false);
  }

  function renderMetricCharts() {
    const data = metricData;
    if (!data || !isVisible()) return;

    const range: [number, number] = [Date.parse(data.from) / 1000, Date.parse(data.to) / 1000];
    const times: number[] = [];
    const indices: number[] = [];
    metricTimes.forEach((time, index) => {
      const previous = metricTimes[index - 1];
      // A missing frame creates an explicit break in every aligned series.
      if (index > 0 && time - previous > data.interval_seconds * 1.5) {
        times.push((previous + time) / 2);
        indices.push(-1);
      }
      times.push(time);
      indices.push(index);
    });
    if (!times.length) {
      times.push(...range);
      indices.push(-1, -1);
    }

    const palette = getComputedStyle(document.documentElement);
    const color = (token: string) => palette.getPropertyValue(token).trim();
    const axis = {font: '11px ' + color('--font'), stroke: color('--muted')};
    const noMouseBinding = () => null;

    function mountPlot(host: HTMLElement, points: MetricPoint[], specs: MetricSeries[], unit: MetricUnit) {
      const values = specs.map(spec => indices.map(index => {
        const value = points[index]?.[spec.key];
        return isFiniteNumber(value) ? value : null;
      }));
      const measurements = values.flat().filter(isFiniteNumber);
      const max = unit === 'percent' ? 100 : Math.max(1, ...measurements) * 1.15;
      const divisor = max >= 1024 ** 3 ? 1024 ** 3 : 1024 ** 2;
      const axisFormat = unit !== 'bytes' ? specs[0].format :
        (value: number) => numberFormatters[1].format(value / divisor) + (divisor === 1024 ** 3 ? ' Gio' : ' Mio');

      host.classList.toggle('metric-plot-empty', !measurements.length);
      const plot = new uPlot({
        width: host.clientWidth,
        height: host.clientHeight,
        legend: {show: false, live: false},
        cursor: {
          y: false,
          points: {size: 8},
          // The shared pointer and keyboard handlers keep all charts on the same sample.
          bind: {
            mousedown: noMouseBinding, mousemove: noMouseBinding, mouseenter: noMouseBinding,
            mouseleave: noMouseBinding, dblclick: noMouseBinding,
          },
        },
        scales: {x: {range}, y: {range: [0, max]}},
        axes: [
          {...axis, space: 42, size: 30, grid: {show: false}, values: (_plot, ticks) => ticks.map(tick => metricTimeFormat.format(tick * 1000))},
          {...axis, size: unit === 'traffic' ? 76 : 60, grid: {stroke: color('--line'), width: 1}, values: (_plot, ticks) => ticks.map(axisFormat)},
        ],
        series: [{}, ...specs.map((spec, index) => {
          const stroke = color(spec.color);
          const seriesValues = values[index];
          return {
            stroke, width: 2, dash: spec.dashed ? [6, 3] : [], spanGaps: false,
            points: {
              show: true, size: 3, width: 0, fill: stroke,
              filter: spec.dashed ? seriesValues.flatMap((value, i) =>
                value !== null && seriesValues[i - 1] == null && seriesValues[i + 1] == null ? [i] : []) : null,
            },
          };
        })],
        hooks: {setSize: [positionCursor]},
      }, [times, ...values], host);
      plots.set(host, plot);
      resizePlots.observe(host);
    }

    for (const spec of metricSpecs) {
      if (spec.key === 'battery_percent' && el('metrics-battery-card').hidden) continue;
      mountPlot(el('metrics-' + spec.id), data.points, [spec], spec.unit);
    }
    for (const chart of networkMetricCharts) mountPlot(chart.host, chart.points, trafficSpecs, 'traffic');
  }

  window.addEventListener('jeehost-theme', () => {
    destroyPlots();
    renderMetricCharts();
  });
  el('metrics-refresh').addEventListener('click',()=>refreshMetrics(true));
  el('metrics-target').addEventListener('change',()=>{cancelMetrics();metricCheckedAt=0;refreshMetrics(true);});
  function inspectMetricPoint(event: PointerEvent) {
    if (!metricTimes.length) return;
    const host = (event.target as Element).closest<HTMLElement>('.metric-plot');
    const plot = host && plots.get(host);
    if (!plot) return;
    const at = plot.posToVal(event.clientX - plot.over.getBoundingClientRect().left, 'x');
    const index = metricTimes.reduce((best, time, i) =>
      Math.abs(time - at) < Math.abs(metricTimes[best] - at) ? i : best, 0);
    selectMetricPoint(index);
  }
  el('panel-historique').addEventListener('pointermove',inspectMetricPoint);
  el('panel-historique').addEventListener('pointerdown',inspectMetricPoint);
  el('panel-historique').addEventListener('keydown',event=>{
    if (!(event.target as Element).classList.contains('metric-plot') || !metricData?.points.length) return;
    const positions: Record<string, number> = {ArrowLeft:metricIndex-1,ArrowRight:metricIndex+1,Home:0,End:metricData.points.length-1};
    if (!Object.hasOwn(positions,event.key)) return;
    event.preventDefault();selectMetricPoint(positions[event.key]);
  });

  return {refresh: refreshMetrics, update, clear: clearMetrics};
}
