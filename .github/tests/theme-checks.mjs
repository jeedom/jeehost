import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';

const source = await readFile('internal/web/static/theme.js', 'utf8');
function fixture({stored = null, template = null, dark = false, blocked = false} = {}) {
  const window = new EventTarget(), document = new EventTarget(), system = new EventTarget();
  system.matches = dark;
  const select = new EventTarget();
  const templateSelect = new EventTarget();
  const values = new Map([['jeehost-theme', stored], ['jeehost-template', template]]);
  const hint = {textContent: ''};
  let ready = false, changes = 0;
  document.documentElement = {dataset: {}};
  document.getElementById = id => ready ? {'theme-preference': select, 'template-preference': templateSelect, 'theme-hint': hint}[id] : null;
  const storage = {
    getItem(key) { if (blocked) throw new Error('Storage disabled'); return values.get(key); },
    setItem(key, value) { if (blocked) throw new Error('Storage disabled'); assert.ok(['jeehost-theme', 'jeehost-template'].includes(key)); values.set(key, value); }
  };
  window.matchMedia = query => { assert.equal(query, '(prefers-color-scheme: dark)'); return system; };
  window.addEventListener('jeehost-theme', () => changes++);
  vm.runInNewContext(source, {window, document, localStorage: storage, CustomEvent});
  const theme = () => document.documentElement.dataset.theme;
  const style = () => document.documentElement.dataset.template;
  const start = () => { ready = true; document.dispatchEvent(new Event('DOMContentLoaded')); };
  const choose = value => { select.value = value; select.dispatchEvent(new Event('change')); };
  const chooseTemplate = value => { templateSelect.value = value; templateSelect.dispatchEvent(new Event('change')); };
  const appearance = value => { system.matches = value; system.dispatchEvent(new Event('change')); };
  const sync = (value, key = 'jeehost-theme') => { if (key === null) values.clear(); else values.set(key, value); const event = new Event('storage'); event.key = key; window.dispatchEvent(event); };
  return {theme, style, start, choose, chooseTemplate, appearance, sync, select, templateSelect, hint, stored: () => values.get('jeehost-theme'), storedTemplate: () => values.get('jeehost-template'), changes: () => changes};
}

for (const dark of [false, true]) {
  const f = fixture({dark});
  assert.equal(f.theme(), dark ? 'dark' : 'light', 'system preference applies before the DOM exists');
  assert.equal(f.style(), 'moderne', 'modern stays the default before the DOM exists');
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
blocked.chooseTemplate('pro');
assert.equal(blocked.style(), 'pro', 'unavailable storage does not prevent changing template');
assert.equal(blocked.theme(), 'light', 'template choice preserves the display mode');

const pro = fixture({stored: 'dark', template: 'pro'});
assert.equal(pro.style(), 'pro', 'saved template applies before CSS/DOM');
assert.equal(pro.theme(), 'dark');
pro.start();
assert.equal(pro.templateSelect.value, 'pro');
pro.chooseTemplate('moderne');
assert.equal(pro.theme(), 'dark');
assert.equal(pro.stored(), 'dark', 'changing template never overwrites the existing theme key');
assert.equal(pro.storedTemplate(), 'moderne');
pro.choose('auto');pro.appearance(true);pro.chooseTemplate('pro');
assert.equal(pro.theme(), 'dark');
pro.appearance(false);
assert.equal(pro.theme(), 'light', 'automatic mode works in Pro');
assert.equal(pro.style(), 'pro');
const reload = fixture({stored: pro.stored(), template: pro.storedTemplate()});
assert.equal(reload.style(), 'pro');
assert.equal(reload.theme(), 'light');
pro.sync('moderne', 'jeehost-template');
assert.equal(pro.templateSelect.value, 'moderne', 'other tabs update the template selector');
pro.sync('dark');
assert.equal(pro.style(), 'moderne');
assert.equal(pro.theme(), 'dark');
const unchanged = pro.changes();
pro.chooseTemplate('moderne');pro.sync('ignored', 'unrelated-key');
assert.equal(pro.changes(), unchanged, 'unchanged preferences do not redraw charts');
pro.sync(null, null);
assert.equal(pro.style(), 'moderne');assert.equal(pro.select.value, 'auto');
const invalidTemplate = fixture({stored: 'light', template: 'legacy'});
assert.equal(invalidTemplate.style(), 'moderne');assert.equal(invalidTemplate.theme(), 'light');

console.log('Appearance: independent Modern/Pro and light/dark/automatic choices, early application, persistence, system changes, cross-tab synchronization and unavailable storage passed.');
