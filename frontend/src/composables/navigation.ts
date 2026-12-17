import {computed, nextTick, ref} from 'vue';

export const views = {
  accueil: 'Vue d’ensemble', hote: 'Hôte', services: 'Services', reseau: 'Réseau',
  logs: 'Journaux', console: 'Console', historique: 'Historique', evenements: 'Événements'
};
export type ViewName = keyof typeof views;
type Subscriber = (next: ViewName, previous: ViewName) => void;
const resolve = (name: string): ViewName => Object.hasOwn(views, name) ? name as ViewName : 'accueil';
const active = ref(resolve(location.hash.slice(1)));
const vertical = ref(false);
const subscribers = new Set<Subscriber>();
function reveal() {
  const tab = document.getElementById('tab-' + active.value);
  if (!tab) return;
  const nav = tab.parentElement;
  if (!nav) return;
  const rect = tab.getBoundingClientRect(), parent = nav.getBoundingClientRect();
  if (rect.left < parent.left) nav.scrollLeft -= parent.left - rect.left + 8;
  else if (rect.right > parent.right) nav.scrollLeft += rect.right - parent.right + 8;
  if (rect.top < parent.top) nav.scrollTop -= parent.top - rect.top + 8;
  else if (rect.bottom > parent.bottom) nav.scrollTop += rect.bottom - parent.bottom + 8;
}
function layoutChanged() {
  vertical.value = document.documentElement.dataset.template === 'pro' && window.matchMedia('(min-width: 861px)').matches;
  reveal();
}
async function select(name: string, focus = false) {
  const previous = active.value, next = resolve(name);
  active.value = next;
  if (location.hash !== '#' + next) location.hash = next;
  document.title = 'Jeehost · ' + views[next];
  await nextTick();
  reveal();
  if (focus) document.getElementById('tab-' + next)?.focus();
  if (previous !== next) for (const callback of subscribers) callback(next, previous);
}
function keydown(event: KeyboardEvent) {
  const tab = event.target instanceof Element ? event.target.closest<HTMLElement>('[role="tab"]') : null;
  if (!tab) return;
  const names = Object.keys(views), index = names.indexOf(tab.dataset.tab || '');
  const direction = vertical.value ? {ArrowDown: (index + 1) % names.length, ArrowUp: (index + names.length - 1) % names.length} : {};
  const positions: Partial<Record<string, number>> = {...direction, ArrowRight: (index + 1) % names.length, ArrowLeft: (index + names.length - 1) % names.length, Home: 0, End: names.length - 1};
  const next = positions[event.key];
  if (next === undefined) return;
  event.preventDefault();
  select(names[next], true);
}
window.addEventListener('hashchange', () => select(location.hash.slice(1)));
window.addEventListener('resize', layoutChanged);
window.addEventListener('jeehost-theme', layoutChanged);
layoutChanged();
document.title = 'Jeehost · ' + views[active.value];

export const navigation = {
  active, vertical, title: computed(() => views[active.value]), select, keydown,
  subscribe(callback: Subscriber) { subscribers.add(callback); return () => subscribers.delete(callback); }
};
