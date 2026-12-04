// Connects the Call center widget to the call centre service: history, presence and call control come from the
// service, audio from this browser's phone. Without the service (not set up, no extension) the widget stays in sample mode.
import { watch } from 'vue';
import { pbx, useLine, closeCall } from './store.js';
import { createApi } from './api.js';
import { startPhone } from './phone.js';
import * as snd from './sounds.js';
import { loadInbox } from './inbox.js';

const TO_SERVER = { Available: 'available', Away: 'away', Lunch: 'away', Busy: 'away', 'Do not disturb': 'dnd', 'Off work': 'dnd' };
const FROM_SERVER = { available: 'Available', away: 'Away', dnd: 'Do not disturb' };
const RESULTS = { answered: 'Answered', no_answer: 'No answer', failed: 'Failed', cancelled: 'Cancelled', missed: 'Missed', abandoned: 'Missed (caller hung up)',
  queue_full: 'Missed (queue full)', queue_timeout: 'Missed (waited too long)', no_agents: 'Missed (nobody free)', closed: 'Missed (closed)',
  all_lines_busy: 'Missed (all lines busy)', refused: 'Not allowed', lost: 'Dropped', voicemail: 'Missed (left voicemail)', no_message: 'Missed (no message)',
  callback: 'Missed (call-back asked)', no_choice: 'Missed (no key pressed)', ended_by_menu: 'Ended by the menu' };

let link = null;

function resultOf(c) {
  if (RESULTS[c.result]) return RESULTS[c.result];
  if (c.direction === 'in' && !c.answered_at) return 'Missed';
  return c.result ? c.result[0].toUpperCase() + c.result.slice(1).replace(/_/g, ' ') : (c.answered_at ? 'Answered' : 'Cancelled');
}

function rowOf(c) {
  const inbound = c.direction === 'in';
  return { id: c.id, dir: inbound ? 'in' : 'out', customerId: null, number: inbound ? c.from : c.to, result: resultOf(c), duration: c.talk_ms || 0,
    disposition: '', at: Date.parse(c.started_at), recorded: false, note: '', agent: 'You', path: (c.journey || []).join(' → ') };
}

const STATES = { dialling: 'Dialling', connecting: 'Dialling', ringing: 'Ringing', talking: 'Talking' };

// apply keeps the current call in step with the service's view of it.
function apply(c) {
  const cur = pbx.call && pbx.call.id === c.id ? pbx.call : null;
  if (c.status === 'ended') {
    if (pbx.incoming && pbx.incoming.callId === c.id) { snd.stopRing(); pbx.incoming = null; }
    if (cur) closeCall(resultOf(c), { id: c.id });
    const row = pbx.history.find((h) => h.id === c.id);
    if (row) Object.assign(row, { result: resultOf(c), duration: c.talk_ms || 0, path: rowOf(c).path }); else pbx.history.unshift(rowOf(c));
    return;
  }
  if (!cur) return;
  const was = cur.state;
  cur.state = STATES[c.status] || cur.state;
  cur.onHold = !!c.held;
  if (c.answered_at && !cur.answeredAt) cur.answeredAt = Date.parse(c.answered_at);
  if (was !== 'Ringing' && cur.state === 'Ringing') snd.startRingback();
  if (was !== 'Talking' && cur.state === 'Talking') { snd.stopRingback(); snd.connected(); }
}

async function reload(api) {
  const out = await api.call('GET', '/calls?size=100');
  pbx.history = (out.calls || []).filter((c) => c.status === 'ended').map(rowOf);
}

function actions(api, phone) {
  const act = (what, body) => pbx.call && api.call('POST', '/calls/' + encodeURIComponent(pbx.call.id) + '/' + what, body).catch((e) => { pbx.lineErr = e.message; });
  return {
    async dial(number) {
      if (pbx.call) return 'Finish the current call first.';
      try {
        const ok = await phone.dial(number);
        pbx.call = { id: ok.call_id, dir: 'out', number: ok.to, customerId: null, state: 'Dialling', startedAt: Date.now(), answeredAt: null, muted: false, onHold: false,
          recording: false, dtmf: '', note: '', conference: [], transferTo: '', transferMode: null, queue: '', callerId: ok.caller_id };
        return '';
      } catch (e) { return e.message; }
    },
    answer() {
      const inc = pbx.incoming; if (!inc) return;
      snd.stopRing();
      phone.answer();
      pbx.call = { id: inc.callId, dir: 'in', number: inc.number, customerId: null, state: 'Talking', startedAt: inc.at, answeredAt: Date.now(), muted: false, onHold: false,
        recording: false, dtmf: '', note: '', conference: [], transferTo: '', transferMode: null, queue: inc.queue };
      pbx.incoming = null;
    },
    decline() { snd.stopRing(); phone.decline(); pbx.incoming = null; },
    hangup() { if (phone.busy()) phone.hangup(); else act('hangup'); },
    hold() { if (pbx.call && pbx.call.state === 'Talking') act(pbx.call.onHold ? 'resume' : 'hold'); },
    transfer(target) { const to = String(target || '').trim().split(/\s+/)[0]; if (to) act('transfer', { to }); },
    dtmf(k) { phone.dtmf(k); },
    presence(p) { api.call('PUT', '/me/status', { status: TO_SERVER[p] || 'away' }).catch((e) => { pbx.lineErr = e.message; }); }
  };
}

// pbxApi is the call centre API of the signed-in account (for the admin screens); reconnectPbx picks up a new extension.
export const pbxApi = (srv) => (link && link.srv === srv ? link.api : createApi(srv));
// callTestLine rings the phone menu from this browser, exactly as a customer hears it (the test line, 0).
export const callTestLine = () => (link && link.acts ? link.acts.dial('0') : Promise.resolve('The phone is not connected.'));
export function reconnectPbx(srv) { disconnectPbx(); return connectPbx(srv); }

// connectPbx is safe to call on every visit; it connects once per signed-in account.
export async function connectPbx(srv) {
  if (!srv || typeof window === 'undefined' || (link && link.srv === srv)) return;
  if (link) disconnectPbx();
  const api = createApi(srv);
  link = { srv, api, stop: [] };
  const mine = link;
  let me;
  try { me = await api.call('GET', '/me'); } catch (e) {
    if (link !== mine) return;
    if (!e.status) link = null;   // unreachable: try again on the next visit
    pbx.lineErr = [503, 403, 404, 409].includes(e.status) ? '' : e.message;
    return;
  }
  let phone;
  try {
    phone = await startPhone(api, srv.session.account, {
      incoming(i) { snd.startRing(); pbx.incoming = { callId: i.call, number: i.number, customerId: null, queue: '', at: Date.now(), waited: 0 }; },
      connected() { snd.stopRingback(); },
      ended(call) {
        snd.stopRing(); snd.stopRingback();
        if (pbx.incoming && pbx.incoming.callId === call) pbx.incoming = null;
        if (pbx.call && pbx.call.id === call) closeCall('', { id: call });
      },
      state(s, why) { pbx.line = s; pbx.lineErr = s === 'failed' ? String(why || 'The phone could not sign in.') : ''; }
    });
  } catch (e) { pbx.lineErr = e.message; return; }
  if (link !== mine) { phone.stop(); return; }
  mine.stop.push(() => phone.stop());
  pbx.live = { extension: me.extension.number, name: me.extension.display_name };
  pbx.presence = FROM_SERVER[me.status] || 'Away';
  pbx.customers = []; pbx.agents = [{ ext: me.extension.number, name: 'You', me: true, status: pbx.presence, queues: [], calls: 0, talk: 0 }];
  pbx.queues = []; pbx.threads = []; pbx.voicemail = []; pbx.campaigns = []; pbx.callbacks = []; pbx.parked = []; pbx.alerts = [];
  mine.acts = actions(api, phone);
  useLine(mine.acts);
  const inbox = () => loadInbox(api).catch(() => {});
  mine.stop.push(watch(() => pbx.call && pbx.call.muted, (m) => phone.mute(!!m)));
  mine.stop.push(api.live((ev) => {
    if (ev.type === 'ready') { reload(api).catch(() => {}); inbox(); }
    else if (ev.type === 'call.updated' || ev.type === 'call.ended') { apply(ev.data); if (ev.type === 'call.ended') setTimeout(inbox, 1500); }
    else if (ev.type === 'agent.status' && ev.data && FROM_SERVER[ev.data.status]) pbx.presence = FROM_SERVER[ev.data.status];
  }));
}

export function disconnectPbx() {
  if (!link) return;
  link.stop.forEach((f) => f());
  link = null;
  useLine(null);
  pbx.live = null;
}
