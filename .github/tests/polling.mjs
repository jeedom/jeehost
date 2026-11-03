// Wait for a complete status response and its UI commit. Observing response
// headers alone can race JSON parsing and Vue/native updates in the fixture.
export async function nextStatus(page) {
  const response = await page.waitForResponse(value => new URL(value.url()).pathname === '/api/v1/status');
  await response.finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}
