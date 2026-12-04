// The live call's control bar: icons and the buttons shown for the call's state.
const ICONS = {
  mic: '<rect x="9" y="3" width="6" height="11" rx="3"></rect><path d="M5 11a7 7 0 0 0 14 0M12 18v3"></path>',
  micoff: '<path d="M9 9v2a3 3 0 0 0 5 2.2M15 9.3V6a3 3 0 0 0-5.7-1.3M5 11a7 7 0 0 0 11.5 5.4M19 11a7 7 0 0 1-.6 2.8M12 18v3M3 3l18 18"></path>',
  hold: '<path d="M9 5v14M15 5v14"></path>',
  keys: [6, 12, 18].flatMap((x) => [5, 11, 17].map((y) => `<circle cx="${x}" cy="${y}" r="1.2"></circle>`)).join('') + '<circle cx="12" cy="22" r="1.2"></circle>',
  transfer: '<path d="M4 8h13l-3-3M20 16H7l3 3"></path>',
  add: '<circle cx="9" cy="8" r="3.5"></circle><path d="M2 20c0-3.5 3-6 7-6s7 2.5 7 6M19 8v6M16 11h6"></path>',
  park: '<rect x="4" y="3" width="16" height="18" rx="3"></rect><path d="M10 16V8h3a2.5 2.5 0 0 1 0 5h-3"></path>',
  notes: '<path d="M6 3h9l4 4v14H6z"></path><path d="M9 12h7M9 16h5"></path>',
  tune: '<path d="M9 18V5l11-2v13"></path><circle cx="6" cy="18" r="3"></circle><circle cx="17" cy="16" r="3"></circle>',
  end: '<path d="M3 15c5-5 13-5 18 0l-2.5 2.5-3.5-1.5v-2.5a10 10 0 0 0-6 0V16l-3.5 1.5z" fill="currentColor"></path>'
};

export const PANELS = { keys: 'Keypad', transfer: 'Transfer the call', conf: 'Add someone to the call', notes: 'Call notes' };

// controls: c is the call; v the panel's view state (panel, hearHold); act the handlers (hold, hear, park, end).
export function controls(c, v, act) {
  const panel = (k, label, icon) => ({ k, label, icon, pressed: v.panel === k, cls: { on: v.panel === k }, run: () => { v.panel = v.panel === k ? '' : k; } });
  return [
    { k: 'mute', label: c.muted ? 'Unmute' : 'Mute', icon: c.muted ? ICONS.micoff : ICONS.mic, pressed: c.muted, cls: { warn: c.muted }, run: () => { c.muted = !c.muted; } },
    { k: 'hold', label: c.onHold ? 'Resume' : 'Hold', icon: ICONS.hold, pressed: c.onHold, cls: { on: c.onHold }, run: act.hold },
    ...(c.onHold ? [{ k: 'tune', label: v.hearHold ? 'Stop tune' : 'Hear tune', icon: ICONS.tune, pressed: v.hearHold, cls: { on: v.hearHold }, run: act.hear }] : []),
    panel('keys', 'Keypad', ICONS.keys),
    panel('transfer', 'Transfer', ICONS.transfer),
    panel('conf', 'Add', ICONS.add),
    { k: 'park', label: 'Park', icon: ICONS.park, cls: {}, run: act.park },
    panel('notes', 'Notes', ICONS.notes),
    { k: 'end', label: 'End', icon: ICONS.end, cls: { end: true }, run: act.end }
  ];
}
