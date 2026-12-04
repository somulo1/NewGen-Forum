// Call center: the customer phone system (a softphone and call centre, in the manner of a business PBX app).
// Sample mode until live.js connects the call centre service: calls, messages, voicemail and the wallboard are simulated
// in the browser and kept in this browser only. Once connected, `line` carries the calls and their state comes back by events.
import { reactive } from 'vue';
import * as snd from './sounds.js';
import { CUSTOMERS, AGENTS, QUEUES, DISPOSITIONS, seedRouting, seedCampaigns, seedCallbacks, seedHistory, seedThreads, seedVoicemail, DEFAULT_SETTINGS } from './samples.js';

const KEY = 'hub.pbx.v1';
const now = () => Date.now();
const DAY = 86400000;

function load() {
  try { const raw = typeof localStorage !== 'undefined' && localStorage.getItem(KEY); return raw ? JSON.parse(raw) : null; } catch (e) { return null; }
}

const saved = load() || {};
export const pbx = reactive({
  customers: CUSTOMERS,
  agents: AGENTS,
  queues: QUEUES,
  dispositions: DISPOSITIONS,
  history: saved.history || seedHistory(),
  threads: (saved.threads || seedThreads()).map((t) => ({ ...t, channel: 'SMS' })),   // SMS only
  voicemail: saved.voicemail || seedVoicemail(),
  routing: saved.routing || seedRouting(),
  campaigns: saved.campaigns || seedCampaigns(),
  callbacks: saved.callbacks || seedCallbacks(),
  dnc: saved.dnc || ['+254711556677'],              // customers who asked not to be called (do-not-call list)
  greetings: saved.greetings || [],                  // my recorded voicemail greetings (data URLs, this browser only)
  alerts: [],
  alertsOff: {},                                     // alerts closed with ×: they stay away until that problem clears
  quality: { mos: 4.3, jitter: 8, loss: 0.2, rtt: 64 },   // the live call's line quality
  settings: { ...DEFAULT_SETTINGS, ...(saved.settings || {}) },
  presence: saved.presence || 'Available',          // Available, Away, Busy, Do not disturb, Lunch, Off work
  call: null,                                        // the live call, see newCall()
  held: [],                                          // other calls on hold while I talk on one
  incoming: null,                                    // a call ringing for me
  wrap: null,                                        // after-call work: { callId, left, disposition, note }
  parked: [],                                        // calls parked on a slot anyone can pick up
  tick: now(),
  live: null,                                        // { extension, name } once connected to the call centre service
  line: '',                                          // the browser phone: online, offline or failed
  lineErr: '',
  audit: []                                          // who revealed a number or listened in, for compliance
});

let line = null;
export function useLine(l) { line = l; }

function persist() {
  if (pbx.live) { try { localStorage.setItem(KEY, JSON.stringify({ ...(load() || {}), settings: pbx.settings })); } catch (e) { /* private window */ } return; }
  try { localStorage.setItem(KEY, JSON.stringify({ history: pbx.history.slice(0, 300), threads: pbx.threads, voicemail: pbx.voicemail, settings: pbx.settings, presence: pbx.presence, routing: pbx.routing, campaigns: pbx.campaigns, callbacks: pbx.callbacks, dnc: pbx.dnc, greetings: pbx.greetings })); } catch (e) { /* private window */ }
}

// ---- helpers ----
export const customerOf = (id) => pbx.customers.find((c) => c.id === id) || null;
export const customerByNumber = (n) => pbx.customers.find((c) => norm(c.phone) === norm(n)) || null;
export function norm(n) {
  let d = String(n || '').replace(/[^\d+]/g, '');
  if (/^0[17]\d{8}$/.test(d)) d = '+254' + d.slice(1);
  if (/^254\d{9}$/.test(d)) d = '+' + d;
  return d;
}
// numbers are shown masked unless the agent reveals one (and the reveal is logged): customer numbers are personal data
export function showNumber(n, reveal) {
  const d = norm(n);
  if (!pbx.settings.maskNumbers || reveal || d.length < 8) return pretty(d);
  return pretty(d).replace(/\d(?=(?:\D*\d){3})/g, (m, i) => (i < 5 ? m : '•'));
}
export function pretty(d) {
  const m = /^\+254(\d{3})(\d{3})(\d{3})$/.exec(d);
  return m ? '+254 ' + m[1] + ' ' + m[2] + ' ' + m[3] : d;
}
export function fmtDur(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = s % 60;
  return (h ? h + ':' + String(m).padStart(2, '0') : m) + ':' + String(x).padStart(2, '0');
}
export function fmtWhen(t) {
  const d = new Date(t), today = new Date();
  const same = d.toDateString() === today.toDateString();
  const yest = new Date(today.getTime() - DAY).toDateString() === d.toDateString();
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  return same ? time : yest ? 'Yesterday ' + time : d.toLocaleDateString([], { day: 'numeric', month: 'short' }) + ' ' + time;
}
export const money = (n) => 'KES ' + Number(n || 0).toLocaleString();
export function logAudit(what) { pbx.audit.unshift({ at: now(), what }); pbx.audit.splice(50); }

// ---- calls (connected: through `line`; sample mode: simulated here) ----
let seq = 0;
function newCall(dir, number, extra) {
  const c = customerByNumber(number);
  return { id: 'call' + (++seq) + '-' + now(), dir, number: norm(number), customerId: c ? c.id : null, state: dir === 'out' ? 'Dialling' : 'Talking', startedAt: now(), answeredAt: dir === 'in' ? now() : null,
    muted: false, onHold: false, recording: true,   // every call is recorded, start to end, and cannot be paused: calls must be auditable
     dtmf: '', note: '', conference: [], transferTo: '', transferMode: null, queue: (extra && extra.queue) || '', ...extra };
}

export function dial(number, opts) {
  opts = opts || {};
  const n = norm(number);
  if (!n || n.replace(/\D/g, '').length < 3) return 'Enter a number to call.';
  if (pbx.settings.blocked.includes(n)) return 'This number is blocked. Remove it from Settings > Blocked numbers to call it.';
  if (pbx.dnc.includes(n) && !opts.override) return 'This customer is on the do-not-call list. Remove them in Campaigns > Do not call to call them.';
  if (line) { pbx.lineErr = ''; line.dial(n).then((e) => { if (e) pbx.lineErr = e; }); return ''; }
  if (pbx.call) holdCurrent();
  pbx.call = newCall('out', n, { callerId: pbx.settings.callerId, campaign: opts.campaign || '' });
  const id = pbx.call.id;
  snd.startRingback();
  // PBX: the far end answers (or not); simulated after a few seconds
  setTimeout(() => { if (pbx.call && pbx.call.id === id && pbx.call.state === 'Dialling') pbx.call.state = 'Ringing'; }, 900);
  setTimeout(() => {
    if (!pbx.call || pbx.call.id !== id || pbx.call.state !== 'Ringing') return;
    snd.stopRingback();
    if (Math.random() < 0.15) { endCall('No answer'); return; }
    pbx.call.state = 'Talking'; pbx.call.answeredAt = now(); snd.connected();
  }, 3200);
  return '';
}

export function simulateIncoming(queue, customerId) {
  if (pbx.incoming || line) return;
  if (pbx.settings.dnd || pbx.presence === 'Do not disturb' || pbx.presence === 'Off work') {
    pbx.history.unshift({ id: 'h' + now(), dir: 'in', customerId: null, number: '+2547' + Math.floor(10000000 + Math.random() * 89999999), result: 'Missed (DND)', duration: 0, disposition: '', at: now(), recorded: false, note: '', agent: 'You' });
    persist(); return;
  }
  // a chosen customer, a new caller (null), or (when not given) a random sample customer
  const c = customerId ? customerOf(customerId) : customerId === null ? { phone: '+2547' + Math.floor(10000000 + Math.random() * 89999999), id: null } : pbx.customers[Math.floor(Math.random() * pbx.customers.length)];
  snd.startRing();
  pbx.incoming = { number: c.phone, customerId: c.id, queue: queue || (Math.random() < 0.5 ? 'Customer care' : 'Collections'), at: now(), waited: Math.floor(Math.random() * 60) };
  if (pbx.settings.autoAnswer) setTimeout(answer, 1500);
}

export function answer() {
  if (line) { line.answer(); return; }
  const inc = pbx.incoming; if (!inc) return;
  if (pbx.call) holdCurrent();
  pbx.call = newCall('in', inc.number, { queue: inc.queue });
  pbx.incoming = null; snd.stopRing(); snd.connected();
}
export function decline(toVoicemail) {
  if (line) { line.decline(); return; }
  const inc = pbx.incoming; if (!inc) return;
  snd.stopRing();
  pbx.history.unshift({ id: 'h' + now(), dir: 'in', customerId: inc.customerId, number: inc.number, result: toVoicemail ? 'Sent to voicemail' : 'Declined', duration: 0, disposition: '', at: now(), recorded: false, note: '', agent: 'You' });
  pbx.incoming = null; persist();
}

function holdCurrent() { if (!pbx.call) return; pbx.call.onHold = true; pbx.held.push(pbx.call); pbx.call = null; }
export function toggleHold() { if (line) line.hold(); else if (pbx.call) pbx.call.onHold = !pbx.call.onHold; }
export function swapTo(id) {
  const i = pbx.held.findIndex((h) => h.id === id); if (i === -1) return;
  const next = pbx.held.splice(i, 1)[0];
  if (pbx.call) { pbx.call.onHold = true; pbx.held.push(pbx.call); }
  next.onHold = false; pbx.call = next;
}
export function sendDtmf(k) { snd.keyTone(k); if (line) line.dtmf(k); if (pbx.call) pbx.call.dtmf = (pbx.call.dtmf + k).slice(-24); }

export function endCall(result) {
  if (line) { if (pbx.call) line.hangup(); return; }
  closeCall(result);
}

// closeCall files the finished call in the history and starts wrap-up (extra: the service's call id).
export function closeCall(result, extra) {
  const c = pbx.call; if (!c) return;
  const answered = !!c.answeredAt;
  snd.stopRingback(); snd.hangup();
  const row = { id: (extra && extra.id) || 'h' + now(), dir: c.dir, customerId: c.customerId, number: c.number, result: result || (answered ? 'Answered' : 'Cancelled'), duration: answered ? now() - c.answeredAt : 0, disposition: '', at: c.startedAt, recorded: answered, note: c.note, agent: 'You', queue: c.queue, conference: c.conference.slice(), path: c.path || '' };
  pbx.history.unshift(row);
  pbx.call = pbx.held.length ? Object.assign(pbx.held.pop(), { onHold: false }) : null;
  if (answered) pbx.wrap = { historyId: row.id, left: pbx.settings.wrapUpSec, disposition: '', note: c.note };
  persist();
}

// transfer: blind sends it straight on; attended talks to the other side first, then completes or cancels
export function transfer(target, mode) {
  const c = pbx.call; if (!c || !target) return;
  if (line) { line.transfer(target); return; }
  if (mode === 'blind') { c.note = (c.note ? c.note + '\n' : '') + 'Transferred to ' + target + '.'; endCall('Transferred to ' + target); return; }
  c.transferTo = target; c.transferMode = 'consulting'; c.onHold = true;
}
export function completeTransfer() { const c = pbx.call; if (!c || !c.transferTo) return; endCall('Transferred to ' + c.transferTo + ' (attended)'); }
export function cancelTransfer() { const c = pbx.call; if (!c) return; c.transferTo = ''; c.transferMode = null; c.onHold = false; }
export function addToConference(who) { const c = pbx.call; if (!c || !who || c.conference.length >= 5) return; c.conference.push({ who, joinedAt: now() }); }
export function dropFromConference(i) { const c = pbx.call; if (c) c.conference.splice(i, 1); }
export function park() {
  const c = pbx.call; if (!c) return;
  const slot = 700 + pbx.parked.length + 1;
  pbx.parked.push({ slot, call: { ...c, onHold: true }, at: now() });
  pbx.call = pbx.held.length ? Object.assign(pbx.held.pop(), { onHold: false }) : null;
}
export function unpark(slot) {
  const i = pbx.parked.findIndex((p) => p.slot === slot); if (i === -1) return;
  if (pbx.call) holdCurrent();
  pbx.call = Object.assign(pbx.parked.splice(i, 1)[0].call, { onHold: false });
}

export function finishWrap() {
  const w = pbx.wrap; if (!w) return;
  const h = pbx.history.find((x) => x.id === w.historyId);
  if (h) { h.disposition = w.disposition; h.note = w.note; }
  pbx.wrap = null; persist();
}

// ---- messages ----
export function sendMessage(threadId, text, channel) {
  const t = pbx.threads.find((x) => x.id === threadId); if (!t || !text.trim()) return;
  t.msgs.push({ from: 'me', text: text.trim(), at: now(), status: 'Sent' }); t.unread = 0;
  t.channel = 'SMS';   // customers are messaged by SMS only (no WhatsApp)
  persist();
}
export function startThread(customerId, channel) {
  let t = pbx.threads.find((x) => x.customerId === customerId);
  if (!t) { t = { id: 't' + now(), customerId, channel: 'SMS', unread: 0, msgs: [] }; pbx.threads.unshift(t); persist(); }
  return t.id;
}

// ---- monitoring ----
export function supervise(agent, how) { logAudit(how + ' on ' + agent.name + ' (ext ' + agent.ext + ')'); return how; }
export function setAgentQueue(name, on) { pbx.settings.queues[name] = on; persist(); }
export function setPresence(p) { if (line) line.presence(p); pbx.presence = p; const me = pbx.agents.find((a) => a.me); if (me) me.status = p === 'Available' ? 'Available' : p; persist(); }
export function saveSettings() { persist(); }
export function markHeard(v) { v.heard = true; persist(); }
export function deleteVoicemail(id) { pbx.voicemail = pbx.voicemail.filter((v) => v.id !== id); persist(); }

// ---- callbacks, campaigns, do-not-call, greetings ----
export function callBack(cb) { const err = dial(cb.number); if (!err) { cb.status = 'Called back'; persist(); } return err; }
export function dropCallback(id) { pbx.callbacks = pbx.callbacks.filter((c) => c.id !== id); persist(); }
export function saveRouting() { persist(); }
export function dismissAlert(a) { pbx.alertsOff[a.queue] = a.text; pbx.alerts = pbx.alerts.filter((x) => x !== a); }
export function campaignNext(k) {
  // the next customer due: not reached yet, tries left, and not on the do-not-call list
  return k.list.find((r) => !/Promise to pay|Payment made|Resolved|Do not call/.test(r.result) && r.tries <= k.retries && !pbx.dnc.includes(norm((customerOf(r.customerId) || {}).phone))) || null;
}
export function campaignDial(k) {
  const r = campaignNext(k); if (!r) { k.status = 'Finished'; persist(); return 'Everyone on this list has been reached or has no tries left.'; }
  const c = customerOf(r.customerId);
  const err = dial(c.phone, { campaign: k.name });
  if (!err) { r.tries++; r.result = 'Dialled'; k.status = 'Running'; persist(); }
  return err;
}
export function campaignResult(k, customerId, result) { const r = k.list.find((x) => x.customerId === customerId); if (r) { r.result = result; if (result === 'Do not call') addDnc(customerOf(customerId).phone); persist(); } }
export function newCampaign(name, queue, ids) { pbx.campaigns.unshift({ id: 'k' + now(), name, queue, status: 'Draft', retries: 2, retryMin: 60, window: ['09:00', '17:00'], list: ids.map((id) => ({ customerId: id, tries: 0, result: '' })) }); persist(); }
export function addDnc(n) { n = norm(n); if (n && !pbx.dnc.includes(n)) { pbx.dnc.push(n); persist(); } }
export function removeDnc(n) { pbx.dnc = pbx.dnc.filter((x) => x !== n); persist(); }
export function addGreeting(g) { pbx.greetings.unshift(g); pbx.greetings.splice(5); persist(); }
export function removeGreeting(i) { pbx.greetings.splice(i, 1); persist(); }

export { startClock, stopClock } from './clock.js';
