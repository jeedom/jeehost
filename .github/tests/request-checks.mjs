import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {setImmediate} from 'node:timers/promises';
import vm from 'node:vm';
import {stripTypeScriptTypes} from 'node:module';

const sources = await Promise.all(['http', 'api'].map(name => readFile(`frontend/src/composables/${name}.ts`, 'utf8')));
const source = sources.map(source => stripTypeScriptTypes(source)).join('\n');
// Exercise the actual HTTP helpers without loading the page or a browser.
const helpers = source.replace(/^import .*;\n/gm, '').replaceAll('export ', '');
const busy = {status:409, body:{error:'une autre opération Jeehost est déjà en cours', code:'operation_busy'}};
const accepted = {status:202, body:{id:'task'}};

function fixture(results) {
  const window = new EventTarget(), timers = new Map(), calls = [], delays = [];
  let timerID = 0, sessions = 0, locked = 0;
  window.JeehostAuth = {authenticated:true, lock() {
    locked++;
    window.JeehostAuth.authenticated = false;
    window.dispatchEvent(new Event('jeehost-auth'));
  }};
  const context = vm.createContext({window, AbortSignal, AbortController, DOMException,
    setTimeout(fn, delay) { delays.push(delay); timers.set(++timerID, fn); return timerID; },
    clearTimeout(id) { timers.delete(id); },
    async fetch(path, options) {
      options.signal.throwIfAborted();
      if (path === '/api/v1/session') return {ok:true, status:200, json:async () => ({csrf_token:'csrf-' + ++sessions})};
      calls.push({path, ...options});
      const next = results.shift();
      assert.ok(next, 'unexpected extra submission');
      if (next instanceof Error) throw next;
      if (typeof next === 'function') return next(options.signal);
      return {ok:next.status < 400, status:next.status, json:async () => next.body};
    }
  });
  vm.runInContext('const session = window.JeehostAuth;\n' + helpers, context);
  return {window, calls, delays, timers,
    post:(body = {confirm:true}, options = {}) => context.post('/api/v1/action', body, options),
    get:() => context.request('/api/v1/status'),
    sessions:() => sessions, locked:() => locked,
    async retry() {
      await setImmediate();
      assert.equal(timers.size, 1, 'one retry must be waiting');
      const [id, fn] = timers.entries().next().value;
      timers.delete(id); fn();
      await setImmediate();
    }
  };
}

for (const retries of [0, 1, 2]) {
  const f = fixture([...Array(retries).fill(busy), accepted]);
  const body = {confirm:true, parameters:{relay:'relay.example'}};
  const pending = f.post(body);
  await setImmediate();
  body.parameters.relay = 'changed.example';
  for (let i = 0; i < retries; i++) await f.retry();
  assert.equal((await pending).id, 'task');
  assert.equal(f.calls.length, retries + 1);
  assert.equal(f.sessions(), retries + 1, 'refresh CSRF before each submission');
  assert.deepEqual(f.delays, Array(retries).fill(3000));
  for (let i = 0; i < f.calls.length; i++) {
    assert.equal(f.calls[i].method, 'POST');
    assert.equal(f.calls[i].headers['X-Jeehost-CSRF'], 'csrf-' + (i + 1));
    assert.deepEqual(JSON.parse(f.calls[i].body), {confirm:true, parameters:{relay:'relay.example'}}, 'keep confirmed input');
  }
  assert.equal(f.timers.size, 0);
}

{
  const f = fixture([busy, busy, busy]);
  const pending = f.post();
  const rejected = assert.rejects(pending, error => error.status === 409 && error.code === 'operation_busy');
  await f.retry(); await f.retry(); await rejected;
  assert.equal(f.calls.length, 3, 'stop after two retries');
  assert.deepEqual(f.delays, [3000, 3000]);
  assert.equal(f.timers.size, 0);
}

for (const result of [
  {status:409, body:{error:'changement réseau en attente'}},
  {status:409, body:{error:busy.body.error}},
  {status:403, body:{error:'CSRF expiré', code:'operation_busy'}},
  {status:500, body:{error:'erreur interne', code:'operation_busy'}},
  {status:401, body:{error:'session expirée'}},
  new TypeError('Network failure'),
  new DOMException('Timed out', 'TimeoutError')
]) {
  const f = fixture([result]);
  await assert.rejects(f.post());
  assert.equal(f.calls.length, 1, 'never replay other errors or ambiguous outcomes');
  assert.deepEqual(f.delays, []);
  if (result.status === 401) assert.equal(f.locked(), 1);
}

for (const cancel of ['caller', 'logout', 'new session']) {
  const f = fixture([busy, accepted]), controller = new AbortController();
  const pending = f.post({}, {signal:controller.signal});
  const rejected = assert.rejects(pending, error => error.name === 'AbortError');
  await setImmediate();
  assert.equal(f.timers.size, 1);
  if (cancel === 'caller') controller.abort();
  else {
    f.window.JeehostAuth.authenticated = cancel === 'new session';
    f.window.dispatchEvent(new Event('jeehost-auth'));
  }
  await rejected;
  assert.equal(f.timers.size, 0, 'cancellation clears the pending timer');
  assert.equal(f.calls.length, 1, 'cancellation prevents a delayed submission');
}

{
  const f = fixture([accepted]), controller = new AbortController();
  controller.abort();
  await assert.rejects(f.post({}, {signal:controller.signal}), error => error.name === 'AbortError');
  assert.equal(f.calls.length, 0);
  assert.equal(f.sessions(), 0);
}

{
  const f = fixture([busy]);
  await assert.rejects(f.get(), error => error.status === 409);
  assert.equal(f.calls.length, 1, 'polling does not retry');
  assert.deepEqual(f.delays, []);
}

console.log('Requests: bounded busy retries, spacing, confirmed input, CSRF, other errors and cancellation passed.');
