// The UI fixtures serve the same local logo and fonts as the embedded Go server.
import {readFile} from 'node:fs/promises';

const fonts = new Set(['lato-400-latin.woff2', 'lato-700-latin.woff2', 'lato-900-latin.woff2', 'raleway-latin.woff2']);
export async function serveBranding(req, res) {
  const logo = req.url === '/jeedom-symbol.svg';
  if (!logo && !(req.url.startsWith('/fonts/') && fonts.has(req.url.slice(7)))) return false;
  res.writeHead(200, {'Content-Type': logo ? 'image/svg+xml' : 'font/woff2'});
  res.end(await readFile('internal/web/static' + req.url));
  return true;
}
