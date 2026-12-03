// The widget's clock: call timers and the wrap-up countdown; in sample mode also a live-looking line quality and wallboard.
import { pbx, finishWrap } from './store.js';

const now = () => Date.now();
let timer = 0;
export function startClock() {
  if (timer || typeof window === 'undefined') return;
  timer = window.setInterval(() => {
    pbx.tick = now();
    if (pbx.wrap && pbx.wrap.left > 0) { pbx.wrap.left--; if (pbx.wrap.left === 0) finishWrap(); }
    if (pbx.live) return;
    if (pbx.call && pbx.call.answeredAt) {
      const q = pbx.quality, j = (x, d, lo, hi) => Math.min(hi, Math.max(lo, x + (Math.random() - 0.5) * d));
      q.jitter = Math.round(j(q.jitter, 6, 2, 60)); q.loss = +j(q.loss, 0.6, 0, 6).toFixed(1); q.rtt = Math.round(j(q.rtt, 20, 30, 400));
      q.mos = +Math.max(1, Math.min(4.5, 4.5 - q.jitter / 40 - q.loss / 2 - q.rtt / 600)).toFixed(1);
    }
    pbx.queues.forEach((q) => {
      const key = q.name;
      const bad = q.longest > pbx.settings.alertWaitSec ? 'Longest wait in ' + key + ' is over ' + pbx.settings.alertWaitSec + 's' : q.sla < pbx.settings.alertSla ? key + ' service level is below ' + pbx.settings.alertSla + '%' : '';
      const i = pbx.alerts.findIndex((a) => a.queue === key);
      if (!bad) delete pbx.alertsOff[key];
      if (bad && i === -1 && pbx.alertsOff[key] !== bad) pbx.alerts.unshift({ queue: key, text: bad, at: now() });
      if (!bad && i !== -1) pbx.alerts.splice(i, 1);
    });
    if (Math.random() < 0.08) {
      const q = pbx.queues[Math.floor(Math.random() * pbx.queues.length)];
      q.waiting = Math.max(0, q.waiting + (Math.random() < 0.5 ? -1 : 1));
      q.longest = q.waiting ? q.longest + 3 : 0;
      if (Math.random() < 0.4) q.answered++;
    }
  }, 1000);
}
export function stopClock() { if (timer) { clearInterval(timer); timer = 0; } }
