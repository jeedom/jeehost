'use strict';
// Apply both independent preferences before CSS, including on the login screen.
(() => {
  const key = 'jeehost-theme';
  const templateKey = 'jeehost-template';
  const system = window.matchMedia('(prefers-color-scheme: dark)');
  type Theme = 'light' | 'dark' | 'auto';
  type Template = 'moderne' | 'pro';
  const valid = (value: string | null): Theme => value === 'light' || value === 'dark' ? value : 'auto';
  const validTemplate = (value: string | null): Template => value === 'pro' ? value : 'moderne';
  function read<T extends string>(storageKey: string, validate: (value: string | null) => T): T {
    try { return validate(localStorage.getItem(storageKey)); }
    catch { return validate(null); }
  }
  let preference = read(key, valid);
  let template = read(templateKey, validTemplate);
  function apply() {
    const theme = preference === 'auto' ? (system.matches ? 'dark' : 'light') : preference;
    const changed = document.documentElement.dataset.theme !== theme || document.documentElement.dataset.template !== template;
    document.documentElement.dataset.theme = theme;
    document.documentElement.dataset.template = template;
    const select = document.getElementById('theme-preference') as HTMLSelectElement | null;
    if (select) select.value = preference;
    const templateSelect = document.getElementById('template-preference') as HTMLSelectElement | null;
    if (templateSelect) templateSelect.value = template;
    if (changed) window.dispatchEvent(new CustomEvent('jeehost-theme'));
  }
  apply();
  system.addEventListener('change', apply);
  window.addEventListener('storage', event => {
    if (event.key !== key && event.key !== templateKey && event.key !== null) return;
    preference = read(key, valid);
    template = read(templateKey, validTemplate);
    apply();
  });
  document.addEventListener('DOMContentLoaded', () => {
    apply();
    function save(storageKey: string, value: string) {
      try {
        localStorage.setItem(storageKey, value);
        document.getElementById('theme-hint')!.textContent = 'Automatique suit le mode clair ou sombre de votre appareil. Ces choix sont propres à ce navigateur.';
      } catch {
        document.getElementById('theme-hint')!.textContent = 'Ce navigateur ne permet pas de mémoriser ce choix.';
      }
    }
    const select = document.getElementById('theme-preference') as HTMLSelectElement | null;
    select?.addEventListener('change', () => {
      preference = valid(select.value);
      apply();
      save(key, preference);
    });
    const templateSelect = document.getElementById('template-preference') as HTMLSelectElement | null;
    templateSelect?.addEventListener('change', () => {
      template = validTemplate(templateSelect.value);
      apply();
      save(templateKey, template);
    });
  });
})();
