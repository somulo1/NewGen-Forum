// The Call center clock: call timers and the after-call notes countdown.
import { pbx, finishWrap } from './store.js';

let timer = 0;
export function startClock() {
  if (timer || typeof window === 'undefined') return;
  timer = window.setInterval(() => {
    pbx.tick = Date.now();
    if (pbx.wrap && pbx.wrap.left > 0 && --pbx.wrap.left === 0) finishWrap();
  }, 1000);
}
export function stopClock() { if (timer) { clearInterval(timer); timer = 0; } }
