import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';

const source = await readFile('internal/web/static/theme.js', 'utf8');
function fixture({stored = null, dark = false, blocked = false} = {}) {
  const window = new EventTarget(), document = new EventTarget(), system = new EventTarget();
  system.matches = dark;
  const select = new EventTarget();
  const hint = {textContent: ''};
  let ready = false, changes = 0;
  document.documentElement = {dataset: {}};
  document.getElementById = id => ready ? (id === 'theme-preference' ? select : hint) : null;
  const storage = {
    getItem() { if (blocked) throw new Error('Storage disabled'); return stored; },
    setItem(key, value) { if (blocked) throw new Error('Storage disabled'); assert.equal(key, 'jeego-theme'); stored = value; }
  };
  window.matchMedia = query => { assert.equal(query, '(prefers-color-scheme: dark)'); return system; };
  window.addEventListener('jeego-theme', () => changes++);
  vm.runInNewContext(source, {window, document, localStorage: storage, CustomEvent});
  const theme = () => document.documentElement.dataset.theme;
  const start = () => { ready = true; document.dispatchEvent(new Event('DOMContentLoaded')); };
  const choose = value => { select.value = value; select.dispatchEvent(new Event('change')); };
  const appearance = value => { system.matches = value; system.dispatchEvent(new Event('change')); };
  const sync = (value, key = 'jeego-theme') => { stored = value; const event = new Event('storage'); event.key = key; window.dispatchEvent(event); };
  return {theme, start, choose, appearance, sync, select, hint, stored: () => stored, changes: () => changes};
}

for (const dark of [false, true]) {
  const f = fixture({dark});
  assert.equal(f.theme(), dark ? 'dark' : 'light', 'system preference applies before the DOM exists');
  f.start();
  assert.equal(f.select.value, 'auto');
  f.appearance(!dark);
  assert.equal(f.theme(), dark ? 'light' : 'dark', 'automatic follows a live system change');
  for (const forced of ['light', 'dark']) {
    f.choose(forced);
    assert.equal(f.stored(), forced);
    f.appearance(dark);
    assert.equal(f.theme(), forced, 'explicit preference overrides the system');
    const reload = fixture({stored: f.stored(), dark: !dark});
    assert.equal(reload.theme(), forced, 'saved preference applies on reload');
  }
  f.choose('auto');
  assert.equal(f.theme(), dark ? 'dark' : 'light');
  f.sync('light');
  assert.equal(f.select.value, 'light', 'other tabs update the selector');
  assert.equal(f.theme(), 'light');
  f.sync(null, null);
  assert.equal(f.select.value, 'auto', 'clearing local storage restores automatic');
  f.appearance(true);
  const count = f.changes();
  f.appearance(true);
  assert.equal(f.changes(), count, 'charts are redrawn only when the resolved theme changes');
}
const invalid = fixture({stored: 'corrupt', dark: true});
assert.equal(invalid.theme(), 'dark', 'invalid storage falls back to the system');
const blocked = fixture({blocked: true, dark: true});
blocked.start();blocked.choose('light');
assert.equal(blocked.theme(), 'light', 'unavailable storage does not prevent changing theme');
assert.match(blocked.hint.textContent, /ne permet pas de mémoriser/);
blocked.choose('auto');blocked.appearance(false);
assert.equal(blocked.theme(), 'light');

console.log('Theme: initial appearance, saved choices, system changes, cross-tab synchronization and unavailable storage passed.');
