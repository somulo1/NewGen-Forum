// Call center state. Everything comes from the call centre service (live.js): calls, history, voicemail and call-backs;
// `line` is the browser phone that places and answers calls. Only personal preferences are kept in this browser.
import { reactive } from 'vue';
import * as snd from './sounds.js';

const KEY = 'hub.pbx.prefs';
const DAY = 86400000;
const PREFS = { maskNumbers: true, wrapUpSec: 30, mic: '', speaker: '', blocked: [] };

function loadPrefs() {
  try {
    localStorage.removeItem('hub.pbx.v1');   // the old sample-mode copy (sample calls, customers, messages)
    return { ...PREFS, ...JSON.parse(localStorage.getItem(KEY) || '{}') };
  } catch (e) { return { ...PREFS }; }
}

export const pbx = reactive({
  status: 'connecting',     // connecting, ready, unavailable (not set up / no extension) or offline
  live: null,               // { extension, name } once connected
  line: '',                 // the browser phone: online, offline or failed
  lineErr: '',
  presence: 'Away',
  history: [],
  voicemail: [],
  callbacks: [],
  call: null,               // the call in progress
  incoming: null,           // a call ringing for me
  wrap: null,               // after-call notes: { historyId, left, note }
  settings: typeof window === 'undefined' ? { ...PREFS } : loadPrefs(),
  tick: Date.now(),
  audit: []                 // numbers shown this session, for compliance
});

let line = null;
export function useLine(l) { line = l; }

export function saveSettings() {
  try { localStorage.setItem(KEY, JSON.stringify(pbx.settings)); } catch (e) { /* private window */ }
}

export function norm(n) {
  let d = String(n || '').replace(/[^\d+]/g, '');
  if (/^0[17]\d{8}$/.test(d)) d = '+254' + d.slice(1);
  if (/^254\d{9}$/.test(d)) d = '+' + d;
  return d;
}
export function pretty(d) {
  const m = /^\+254(\d{3})(\d{3})(\d{3})$/.exec(d);
  return m ? '+254 ' + m[1] + ' ' + m[2] + ' ' + m[3] : d;
}
// customer numbers are personal data: masked unless the agent shows one (and that is logged)
export function showNumber(n, reveal) {
  const d = norm(n);
  if (!pbx.settings.maskNumbers || reveal || d.length < 8) return pretty(d);
  return pretty(d).replace(/\d(?=(?:\D*\d){3})/g, (m, i) => (i < 5 ? m : '•'));
}
export function fmtDur(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = s % 60;
  return (h ? h + ':' + String(m).padStart(2, '0') : m) + ':' + String(x).padStart(2, '0');
}
export function fmtWhen(t) {
  const d = new Date(t), today = new Date();
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  if (d.toDateString() === today.toDateString()) return time;
  if (new Date(today.getTime() - DAY).toDateString() === d.toDateString()) return 'Yesterday ' + time;
  return d.toLocaleDateString([], { day: 'numeric', month: 'short' }) + ' ' + time;
}
export function logAudit(what) { pbx.audit.unshift({ at: Date.now(), what }); pbx.audit.splice(50); }

// ---- calls (through the browser phone) ----
export function dial(number) {
  const n = /^\d{1,6}$/.test(String(number).trim()) ? String(number).trim() : norm(number);
  if (!n) return 'Enter a number or extension to call.';
  if (pbx.settings.blocked.includes(n)) return 'This number is blocked. Remove it in Settings to call it.';
  if (!line) return pbx.status === 'connecting' ? 'Still connecting to the phone system.' : 'The phone system is not connected.';
  pbx.lineErr = '';
  line.dial(n).then((e) => { if (e) pbx.lineErr = e; });
  return '';
}
export function answer() { if (line) line.answer(); }
export function decline() { if (line) line.decline(); }
export function toggleHold() { if (line) line.hold(); }
export function sendDtmf(k) { snd.keyTone(k); if (line) line.dtmf(k); if (pbx.call) pbx.call.dtmf = (pbx.call.dtmf + k).slice(-24); }
export function endCall() { if (line && pbx.call) line.hangup(); }
export function transfer(target) { if (line && pbx.call && target) line.transfer(target); }
export function setPresence(p) { if (line) line.presence(p); pbx.presence = p; }

// closeCall ends the call on screen, files it in the history and opens the after-call notes
export function closeCall(result, extra) {
  const c = pbx.call; if (!c) return;
  const answered = !!c.answeredAt;
  snd.stopRingback(); snd.hangup();
  const row = { id: (extra && extra.id) || c.id, dir: c.dir, number: c.number, result: result || (answered ? 'Answered' : 'Cancelled'),
    duration: answered ? Date.now() - c.answeredAt : 0, at: c.startedAt, note: c.note, path: '' };
  if (!pbx.history.some((h) => h.id === row.id)) pbx.history.unshift(row);
  pbx.call = null;
  if (answered && pbx.settings.wrapUpSec > 0) pbx.wrap = { historyId: row.id, left: pbx.settings.wrapUpSec, note: c.note };
}
export function finishWrap() {
  const w = pbx.wrap; if (!w) return;
  const h = pbx.history.find((x) => x.id === w.historyId);
  if (h) h.note = w.note;
  pbx.wrap = null;
}

export { startClock, stopClock } from './clock.js';
