// Voicemail and call-back requests from the call centre service (connected mode). Audio is fetched with the pass and
// played from a private blob, so it is never cached or reachable by URL.
import { pbx } from './store.js';
import { playClip } from './sounds.js';

const STATUS = { waiting: 'Waiting', called: 'Called', dropped: 'Dropped' };

export async function loadInbox(api) {
  const [vm, cb] = await Promise.all([api.call('GET', '/voicemail'), api.call('GET', '/callbacks')]);
  pbx.voicemail = (vm.voicemail || []).map((v) => ({ id: v.id, number: v.from, customerId: null, box: v.box, at: Date.parse(v.created_at),
    duration: v.duration_ms, heard: !!v.heard_at, transcript: '', live: true }));
  pbx.callbacks = (cb.callbacks || []).map((c) => ({ id: c.id, number: c.number, customerId: null, queue: c.queue, askedAt: Date.parse(c.created_at),
    status: STATUS[c.status] || c.status, live: true }));
}

export async function playBlob(api, path) {
  const url = URL.createObjectURL(await api.audio(path));
  playClip(url).finally(() => setTimeout(() => URL.revokeObjectURL(url), 1000));
}

export async function hearVoicemail(api, v) {
  await playBlob(api, '/voicemail/' + encodeURIComponent(v.id) + '/audio');
  if (!v.heard) { v.heard = true; await api.call('POST', '/voicemail/' + encodeURIComponent(v.id) + '/heard'); }
}

export async function removeVoicemail(api, id) {
  await api.call('DELETE', '/voicemail/' + encodeURIComponent(id));
  pbx.voicemail = pbx.voicemail.filter((v) => v.id !== id);
}

export async function markCallback(api, id, status) {
  await api.call('PATCH', '/callbacks/' + encodeURIComponent(id), { status });
  const cb = pbx.callbacks.find((c) => c.id === id);
  if (cb) cb.status = STATUS[status];
}
