// A caller's journey through the phone menus: where each key leads, sub-menus, opening hours, the caller's own voicemail
// recording, and one record of everything that happened (call history, voicemail, call-back list and the audit log).
import { pbx, saveRouting, logAudit, customerOf } from './store.js';

export const MAIN = 'Main menu';
export const KEYS = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '*', '0', '#'];
const DAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'];

if (!pbx.routing.menus) pbx.routing.menus = [];
export function menus() { return pbx.routing.menus || (pbx.routing.menus = []); }
export function menuNamed(name) { return !name || name === MAIN ? pbx.routing.ivr : menus().find((m) => m.name === name) || null; }

// everything a key can lead to, as shown in the Routing lists
export function destinations(current) {
  const subs = menus().filter((m) => m.name !== current).map((m) => 'Menu: ' + m.name);
  return pbx.queues.map((q) => q.name).concat(pbx.routing.groups.map((g) => g.name), subs,
    current && current !== MAIN ? ['Back to main menu'] : [], ['Voicemail', 'Operator (1001)', 'Repeat menu', 'Hang up']);
}

export function resolve(to) {
  if (!to) return { type: 'queue', name: 'Customer care' };
  if (to.startsWith('Menu: ')) return { type: 'menu', name: to.slice(6) };
  if (to === 'Back to main menu') return { type: 'menu', name: MAIN };
  if (to === 'Repeat menu') return { type: 'repeat' };
  if (to === 'Hang up') return { type: 'hangup' };
  if (to === 'Voicemail') return { type: 'voicemail', name: 'Customer care' };
  const ext = /\((\d+)\)$/.exec(to);
  if (ext) return { type: 'agent', name: to, ext: ext[1] };
  return { type: pbx.routing.groups.some((g) => g.name === to) ? 'group' : 'queue', name: to };
}

export function isOpen(at) {
  const d = at || new Date(), h = pbx.routing.hours[DAYS[d.getDay()]];
  if (!h || pbx.routing.holidays.some((x) => x.date === d.toISOString().slice(0, 10))) return false;
  const t = String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
  return t >= h[0] && t < h[1];
}

// voicemail boxes are the queues; a ring group or a person's line goes to My voicemail
export function boxFor(name) { return pbx.queues.some((q) => q.name === name) ? name : 'My voicemail'; }

export function newJourney(customerId) {
  const c = customerId && customerOf(customerId);
  return { started: Date.now(), customerId: customerId || null, number: c ? c.phone : '+2547' + Math.floor(10000000 + Math.random() * 89999999), steps: [], row: null, done: false };
}
export const step = (j, text) => { j.steps.push(text); };
export const path = (j) => j.steps.join(' → ');

// finish files the journey once: a new history row, or the row the agent's phone already made (declined, sent to voicemail)
export function finish(j, result, queue) {
  if (j.done) return;
  j.done = true;
  const fields = { result, path: path(j), queue: queue || (j.row && j.row.queue) || '' };
  if (j.row) Object.assign(j.row, fields, { number: j.number, customerId: j.customerId });
  else pbx.history.unshift({ id: 'h' + Date.now(), dir: 'in', customerId: j.customerId, number: j.number, duration: 0, disposition: '', at: j.started, recorded: false, note: '', agent: 'Phone menu', ...fields });
  logAudit('Caller ' + j.number + ': ' + result + ' (' + fields.path + ')');
  saveRouting();
}

export function saveVoicemail(j, box, msg) {
  pbx.voicemail.unshift({ id: 'v' + Date.now(), box, number: j.number, customerId: j.customerId, at: Date.now(), duration: msg.duration, heard: false,
    url: msg.url, transcript: msg.text || 'No words were picked up: play the recording.' });
}

export function saveCallback(j, queue) {
  pbx.callbacks.unshift({ id: 'cb' + Date.now(), number: j.number, customerId: j.customerId, queue, askedAt: Date.now(), status: 'Waiting' });
}

// recordMessage records the caller after the tone (up to maxSec), with the browser's speech recognition as a transcript where
// it has one. stop() ends it; done resolves with { url, duration, text }, or rejects when the microphone is refused.
export function recordMessage(maxSec, mic) {
  let rec, stream, timer, words = '', heard = null;
  const started = Date.now();
  const done = (async () => {
    stream = await navigator.mediaDevices.getUserMedia({ audio: mic ? { deviceId: mic } : true });
    rec = new MediaRecorder(stream);
    const parts = [];
    rec.ondataavailable = (e) => parts.push(e.data);
    const SR = window.SpeechRecognition || window.webkitSpeechRecognition;
    if (SR) {
      heard = new SR(); heard.continuous = true; heard.lang = 'en';
      heard.onresult = (e) => { words = Array.from(e.results).map((r) => r[0].transcript).join(' ').trim(); };
      try { heard.start(); } catch (e) { heard = null; }
    }
    const stopped = new Promise((ok) => { rec.onstop = ok; });
    rec.start(); timer = setTimeout(() => rec.state === 'recording' && rec.stop(), maxSec * 1000);
    await stopped;
    clearTimeout(timer); stream.getTracks().forEach((t) => t.stop()); if (heard) try { heard.stop(); } catch (e) { /* already stopped */ }
    const blob = new Blob(parts, { type: rec.mimeType });
    const url = await new Promise((ok) => { const fr = new FileReader(); fr.onload = () => ok(fr.result); fr.readAsDataURL(blob); });
    return { url, duration: Date.now() - started, text: words };
  })();
  return { done, stop() { if (rec && rec.state === 'recording') rec.stop(); } };
}
