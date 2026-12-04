// Helpers shared by the Call center tabs: paging, the shown-number log and the page layout (call panel width and top).
import { reactive } from 'vue';
import { dial, showNumber, logAudit } from './store.js';

export const KEYS = [['1', ''], ['2', 'ABC'], ['3', 'DEF'], ['4', 'GHI'], ['5', 'JKL'], ['6', 'MNO'], ['7', 'PQRS'], ['8', 'TUV'], ['9', 'WXYZ'], ['*', ''], ['0', '+'], ['#', '']];

export const ui = reactive({ revealed: {}, callW: 380, topPx: 72, dialErr: '' });

export const pageOf = (rows, page, size = 25) => rows.slice((page - 1) * size, page * size);
export function callTo(n) { ui.dialErr = dial(n); return ui.dialErr; }
export const callName = (n) => (n === '0' ? 'Phone menu (test line)' : /^\d{2,6}$/.test(n) ? 'Extension ' + n : showNumber(n));

// showing a masked customer number is logged for compliance
export function reveal(n) {
  ui.revealed = { ...ui.revealed, [n]: true };
  logAudit('Showed the number ' + showNumber(n));
}

export const clampW = (w) => Math.max(320, Math.min(Math.round(window.innerWidth * 0.6), w));
