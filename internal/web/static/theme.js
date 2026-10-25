'use strict';
// Run before styles load so a saved dark theme never flashes a light page.
(() => {
  const key = 'jeego-theme';
  const system = window.matchMedia('(prefers-color-scheme: dark)');
  const valid = value => ['light', 'dark', 'auto'].includes(value) ? value : 'auto';
  function read() {
    try { return valid(localStorage.getItem(key)); }
    catch { return 'auto'; }
  }
  let preference = read();
  function apply() {
    const theme = preference === 'auto' ? (system.matches ? 'dark' : 'light') : preference;
    const changed = document.documentElement.dataset.theme !== theme;
    document.documentElement.dataset.theme = theme;
    const select = document.getElementById('theme-preference');
    if (select) select.value = preference;
    if (changed) window.dispatchEvent(new CustomEvent('jeego-theme'));
  }
  apply();
  system.addEventListener('change', apply);
  window.addEventListener('storage', event => {
    if (event.key !== key && event.key !== null) return;
    preference = read();
    apply();
  });
  document.addEventListener('DOMContentLoaded', () => {
    const select = document.getElementById('theme-preference');
    select.value = preference;
    select.addEventListener('change', () => {
      preference = valid(select.value);
      apply();
      try {
        localStorage.setItem(key, preference);
        document.getElementById('theme-hint').textContent = 'Automatique suit le thème de votre appareil. Ce choix est propre à ce navigateur.';
      } catch {
        document.getElementById('theme-hint').textContent = 'Ce navigateur ne permet pas de mémoriser ce choix.';
      }
    });
  });
})();
