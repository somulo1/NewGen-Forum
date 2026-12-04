// Call center sounds: Hub's own call tones (logic/tones.js), telephone key tones, and playback of recordings and prompts.
import * as tones from '../tones.js';

export const { startRing, stopRing, startRingback, stopRingback, connected, hangup } = tones;

let ctx = null;
function audio() {
  if (typeof window === 'undefined') return null;
  try {
    if (!ctx) { const AC = window.AudioContext || window.webkitAudioContext; if (!AC) return null; ctx = new AC(); }
    if (ctx.state !== 'running') ctx.resume().catch(() => {});
    return ctx;
  } catch (e) { return null; }
}

// the standard telephone key tones (DTMF): a low and a high frequency for each key
const DTMF = { 1: [697, 1209], 2: [697, 1336], 3: [697, 1477], 4: [770, 1209], 5: [770, 1336], 6: [770, 1477], 7: [852, 1209], 8: [852, 1336], 9: [852, 1477], '*': [941, 1209], 0: [941, 1336], '#': [941, 1477] };
export function keyTone(k) {
  const a = audio(), f = DTMF[k]; if (!a || !f) return;
  const t0 = a.currentTime, g = a.createGain();
  g.gain.setValueAtTime(0.0001, t0);
  g.gain.exponentialRampToValueAtTime(0.12, t0 + 0.02);
  g.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.12);
  g.connect(a.destination);
  f.forEach((hz) => { const o = a.createOscillator(); o.frequency.value = hz; o.connect(g); o.start(t0); o.stop(t0 + 0.15); });
}

// playClip plays one recording at a time; it resolves when it ends (or could not play)
let clip = null;
export function stopClip() { if (clip) { const c = clip; clip = null; c.pause(); } }
export function playClip(url) {
  stopClip();
  const el = new Audio(url); clip = el;
  return new Promise((res) => {
    const done = () => { if (clip === el) clip = null; res(); };
    el.onended = done; el.onerror = done; el.onpause = () => { if (clip !== el) res(); };
    el.play().catch(done);
  });
}
