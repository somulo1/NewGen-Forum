// The call centre service: a five-minute pass from Hub, the service's API, and its live events.
// The pass only ever travels in a header or the socket's first message, never in a URL (URLs end up in logs).
import { retryDelay } from '~/logic/server/backoff.js';

const RENEW_MS = 45000;

export class PbxError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code; }
}

export function createApi(srv) {
  let pass = null;
  let pending = null;

  async function token(force) {
    if (!force && pass && pass.exp - Date.now() > RENEW_MS / 2) return pass;
    if (!pending) {
      pending = srv.request('POST', '/pbx/token')
        .then((t) => { pass = { token: t.token, url: String(t.url).replace(/\/+$/, ''), exp: Date.parse(t.expires_at) }; return pass; })
        .finally(() => { pending = null; });
    }
    return pending;
  }

  async function call(method, path, body) {
    const p = await token();
    let res;
    try {
      res = await fetch(p.url + '/v1' + path, {
        method, body: body ? JSON.stringify(body) : undefined, credentials: 'omit', cache: 'no-store', referrerPolicy: 'no-referrer',
        headers: { Authorization: 'Bearer ' + p.token, ...(body ? { 'Content-Type': 'application/json' } : {}) }
      });
    } catch (e) {
      throw new PbxError(0, 'network', 'Cannot reach the phone system.');
    }
    if (res.status === 401) pass = null;
    if (res.status === 202 || res.status === 204) return null;
    const data = await res.json().catch(() => null);
    if (!res.ok) throw new PbxError(res.status, data?.error?.code || 'error', data?.error?.message || 'The phone system refused (' + res.status + ').');
    return data;
  }

  // audio fetches a recording or prompt for this page only (a private blob; nothing is cached).
  async function audio(path) {
    const p = await token();
    const res = await fetch(p.url + '/v1' + path, { credentials: 'omit', cache: 'no-store', referrerPolicy: 'no-referrer', headers: { Authorization: 'Bearer ' + p.token } })
      .catch(() => { throw new PbxError(0, 'network', 'Cannot reach the phone system.'); });
    if (!res.ok) throw new PbxError(res.status, 'audio', res.status === 409 ? 'The voice has not read this yet. Try again in a few seconds.' : 'The recording could not be played.');
    return res.blob();
  }

  // live keeps one socket open, re-authenticates it before each pass expires, and reconnects with jittered backoff.
  // onEvent also gets {type:'ready'} after every (re)connect, so the caller reloads what it may have missed.
  function live(onEvent) {
    let ws = null, stopped = false, tries = 0, retryT = 0, renewT = 0;
    const send = (p) => { if (ws && ws.readyState === 1) ws.send(JSON.stringify({ type: 'auth', token: p.token })); };
    const renew = () => {
      clearTimeout(renewT);
      renewT = setTimeout(() => { token(true).then(send).catch(() => {}).finally(renew); }, Math.max(10000, (pass ? pass.exp : 0) - Date.now() - RENEW_MS));
    };
    const retry = () => { if (!stopped) retryT = setTimeout(open, retryDelay(++tries)); };
    async function open() {
      if (stopped) return;
      let p;
      try { p = await token(); } catch (e) { retry(); return; }
      ws = new WebSocket(p.url.replace(/^http/, 'ws') + '/v1/live');
      ws.onopen = () => { send(p); renew(); };
      ws.onmessage = (m) => {
        let ev;
        try { ev = JSON.parse(m.data); } catch (e) { return; }
        if (ev && typeof ev.type === 'string') { if (ev.type === 'ready') tries = 0; onEvent(ev); }
      };
      ws.onclose = (e) => { clearTimeout(renewT); ws = null; if (e.code === 4001) pass = null; retry(); };
    }
    open();
    return () => { stopped = true; clearTimeout(retryT); clearTimeout(renewT); if (ws) ws.close(); };
  }

  return { token, call, audio, live };
}
