// Observe the real Vue/native <dialog> and exercise its actual buttons. This
// replaces Playwright's browser-confirm event in existing operation fixtures.
export async function observeConfirmations(page) {
  const listeners = new Set(), once = [];
  await page.exposeBinding('__jeehostTestConfirmation', async (_source, message) => {
    const dialog = {
      message: () => message,
      accept: () => page.locator('#action-confirm-submit').click(),
      dismiss: () => page.locator('#action-confirm-cancel').click()
    };
    const callback = once.shift();
    if (callback) await callback(dialog);
    for (const listener of listeners) await listener(dialog);
  });
  await page.addInitScript(() => {
    let open = false;
    new MutationObserver(() => {
      const dialog = document.getElementById('action-confirm-dialog');
      const visible = !!dialog?.open;
      if (visible && !open) {
        open = true;
        window.__jeehostTestConfirmation(document.getElementById('action-confirm-message').textContent);
      } else if (!visible) open = false;
    }).observe(document, {subtree: true, attributes: true, childList: true});
  });
  return {on: callback => listeners.add(callback), once: callback => once.push(callback)};
}
