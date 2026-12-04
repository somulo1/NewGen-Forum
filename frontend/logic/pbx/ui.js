// Helpers shared by the Call center tabs: names, avatars, paging, the shown-number log, the care greeting, and the
// page layout (call panel width and where it starts).
import { reactive } from 'vue';
import { pbx, dial, customerOf, customerByNumber, showNumber, logAudit } from './store.js';
import { GREETING } from './sounds.js';

export const KEYS = [['1', ''], ['2', 'ABC'], ['3', 'DEF'], ['4', 'GHI'], ['5', 'JKL'], ['6', 'MNO'], ['7', 'PQRS'], ['8', 'TUV'], ['9', 'WXYZ'], ['*', ''], ['0', '+'], ['#', '']];
const COLORS = ['#7CC4FF', '#B8F36B', '#C9B6FF', '#FFB86B', '#6EE7C8', '#F49AC1', '#FFD66B'];
const AGENT_TONES = { Available: 'ok', 'On a call': 'busy', Ringing: 'busy', 'Wrap-up': 'mid', Away: 'mid', Lunch: 'mid' };

export const ui = reactive({ revealed: {}, callW: 380, topPx: 72, dialErr: '' });

export const initials = (n) => String(n || '?').split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]).join('').toUpperCase();
export function avatarColor(n) { let h = 0; for (const ch of String(n)) h = (h * 31 + ch.charCodeAt(0)) >>> 0; return COLORS[h % COLORS.length]; }
export const agentTone = (s) => AGENT_TONES[s] || 'off';
export function nameFor(h) { const c = h.customerId ? customerOf(h.customerId) : customerByNumber(h.number); return c ? c.name : showNumber(h.number); }
export const pageOf = (rows, page, size = 25) => rows.slice((page - 1) * size, page * size);

export function callTo(n) { ui.dialErr = dial(n); return ui.dialErr; }

// showing a masked customer number is logged for compliance
export function reveal(n) {
  ui.revealed = { ...ui.revealed, [n]: true };
  logAudit('Showed the number ' + showNumber(n) + ' (' + (customerByNumber(n) || { name: 'unknown caller' }).name + ')');
}

// careGreeting is what callers hear before the tune: a recorded greeting, the AI voice reading the text, or nothing
export function careGreeting() {
  const st = pbx.settings; if (!st.tuneGreeting) return false;
  const rec = st.greetingSource && pbx.greetings.find((g) => String(g.at) === st.greetingSource);
  return rec ? { url: rec.url } : { text: (st.greetingText || '').trim() || GREETING, voice: st.voiceName };
}

export const clampW = (w) => Math.max(320, Math.min(Math.round(window.innerWidth * 0.6), w));
