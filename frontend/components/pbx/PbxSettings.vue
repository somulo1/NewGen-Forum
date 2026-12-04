<!-- Call center > Settings: how calls reach me, privacy, audio devices, my greeting, alerts, the care tune, blocked numbers. -->
<template>
<section class="pbx-grid2">
  <div class="pbx-card">
    <h2>Calls to me</h2>
    <label class="pbx-check"><input v-model="s.dnd" type="checkbox" @change="save"> Do not disturb (calls go to voicemail)</label>
    <label class="pbx-check"><input v-model="s.autoAnswer" type="checkbox" @change="save"> Answer queue calls automatically</label>
    <label class="pbx-field">Forward every call to<input v-model="s.forwardAlways" placeholder="Leave empty for no forwarding" @change="save"></label>
    <label class="pbx-field">When I am busy, forward to<input v-model="s.forwardBusy" placeholder="Voicemail" @change="save"></label>
    <label class="pbx-field">When I don't answer, forward to<input v-model="s.forwardNoAnswer" placeholder="Voicemail" @change="save"></label>
    <label class="pbx-field">Ring me for (seconds)<input v-model.number="s.noAnswerSec" type="number" min="5" max="120" @change="save"></label>
    <label class="pbx-field">Ring on<select v-model="s.ringDevice" @change="save"><option>Browser</option><option>Desk phone</option><option>Mobile app</option><option>All at once</option></select></label>
  </div>
  <div class="pbx-card">
    <h2>Calls and privacy</h2>
    <span class="pbx-sub">Every call is recorded from start to end and cannot be paused, so all calls can be audited. Customers hear the recording notice.</span>
    <label class="pbx-check"><input v-model="s.maskNumbers" type="checkbox" @change="save"> Hide customer numbers until I choose to show one</label>
    <label class="pbx-field">After-call work time (seconds)<input v-model.number="s.wrapUpSec" type="number" min="0" max="300" @change="save"></label>
    <h2>Audio devices</h2>
    <label class="pbx-field">Microphone<select v-model="s.mic" @change="save"><option value="">System default</option><option v-for="d in devices.mics" :key="d.id" :value="d.id">{{ d.label }}</option></select></label>
    <label class="pbx-field">Speaker<select v-model="s.speaker" @change="save"><option value="">System default</option><option v-for="d in devices.speakers" :key="d.id" :value="d.id">{{ d.label }}</option></select></label>
    <button v-if="!devices.asked" type="button" class="pbx-btn ghost small" @click="loadDevices(true)">Show my devices</button>
    <h2>My voicemail greeting</h2>
    <div class="pbx-row"><button type="button" :class="['pbx-btn', recording ? 'stop' : 'ghost']" @click="recordGreeting">{{ recording ? 'Stop recording (' + recSecs + 's)' : 'Record a greeting' }}</button><span v-if="err" role="alert" class="pbx-err">{{ err }}</span></div>
    <ul class="pbx-list"><li v-for="(g, i) in pbx.greetings" :key="g.at"><audio :src="g.url" controls preload="none" style="height: 32px; max-width: 200px"></audio><span class="grow pbx-sub">{{ fmtWhen(g.at) }}</span><button type="button" class="pbx-link" @click="s.greeting = 'My recording ' + fmtWhen(g.at); save()">Use</button><button type="button" class="pbx-link" @click="removeGreeting(i)">Delete</button></li></ul>
    <label class="pbx-field">Greeting in use<select v-model="s.greeting" @change="save"><option>Default greeting</option><option>Out of office</option><option>After hours</option><option v-for="g in pbx.greetings" :key="g.at">My recording {{ fmtWhen(g.at) }}</option></select></label>
    <h2>Wallboard alerts</h2>
    <label class="pbx-field">Alert when someone waits longer than (s)<input v-model.number="s.alertWaitSec" type="number" min="10" max="900" @change="save"></label>
    <label class="pbx-field">Alert when service level falls below (%)<input v-model.number="s.alertSla" type="number" min="50" max="100" @change="save"></label>
    <h2>Customer care tune</h2>
    <span class="pbx-sub">What customers hear while they wait in a queue or are on hold.</span>
    <label class="pbx-field">Tune<select v-model="s.tune" @change="save"><option v-for="t in tunes" :key="t">{{ t }}</option></select></label>
    <label class="pbx-check"><input v-model="s.tuneGreeting" type="checkbox" @change="save"> Play the greeting first</label>
    <template v-if="s.tuneGreeting">
      <label class="pbx-field">Greeting voice<select v-model="s.greetingSource" @change="save"><option value="">AI voice</option><option v-for="g in pbx.greetings" :key="g.at" :value="String(g.at)">My recording · {{ fmtWhen(g.at) }}</option></select></label>
      <template v-if="!s.greetingSource">
        <label class="pbx-field">AI voice<select v-model="s.voiceName" @change="save"><option value="">Best on this device</option><option v-for="(v, i) in voices" :key="v.name" :value="v.name">{{ v.name }}{{ i === 0 ? ' (recommended)' : '' }}</option></select></label>
        <label class="pbx-field">What it says<textarea v-model="s.greetingText" rows="4" :placeholder="defaultGreeting" @change="save"></textarea></label>
      </template>
    </template>
    <div class="pbx-row"><button type="button" class="pbx-btn ghost" @click="preview">{{ tuneOn ? 'Stop' : 'Listen' }}</button><button type="button" class="pbx-btn ghost" @click="$emit('call-in')">Call in as a customer</button></div>
    <h2>Blocked numbers</h2>
    <ul class="pbx-list"><li v-for="(b, i) in s.blocked" :key="b"><span class="grow">{{ showNumber(b) }}</span><button type="button" class="pbx-link" @click="s.blocked.splice(i, 1); save()">Unblock</button></li></ul>
    <form class="pbx-row" @submit.prevent="block"><input v-model="blockNo" class="grow pbx-search" placeholder="Number to block" aria-label="Number to block"><button type="submit" class="pbx-btn ghost">Block</button></form>
  </div>
</section>
</template>

<script>
import { pbx, saveSettings, removeGreeting, addGreeting, showNumber, fmtWhen, norm } from '~/logic/pbx/store.js';
import { TUNES, GREETING, startTune, stopTune, englishVoices } from '~/logic/pbx/sounds.js';
import { careGreeting } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxSettings',
  emits: ['call-in'],
  data: () => ({ pbx, devices: { mics: [], speakers: [], asked: false }, recording: null, recSecs: 0, err: '', tuneOn: false, voicesTick: 0, blockNo: '',
    tunes: Object.keys(TUNES), defaultGreeting: GREETING }),
  computed: {
    s() { return this.pbx.settings; },
    voices() { void this.voicesTick; return englishVoices(); }
  },
  mounted() {
    this.loadDevices(false);
    const ss = window.speechSynthesis;
    if (ss) { this._bump = () => { this.voicesTick++; }; ss.addEventListener('voiceschanged', this._bump); }
  },
  beforeUnmount() {
    if (this._bump) window.speechSynthesis.removeEventListener('voiceschanged', this._bump);
    if (this.tuneOn) stopTune();
    if (this.recording) this.recording.stop();
  },
  methods: {
    save: saveSettings, removeGreeting, showNumber, fmtWhen,
    preview() { if (this.tuneOn) stopTune(); else startTune(this.s.tune, careGreeting()); this.tuneOn = !this.tuneOn; },
    block() { const n = norm(this.blockNo); if (n && !this.s.blocked.includes(n)) { this.s.blocked.push(n); this.save(); } this.blockNo = ''; },
    async loadDevices(ask) {
      try {
        if (!navigator.mediaDevices) return;
        if (ask) (await navigator.mediaDevices.getUserMedia({ audio: true })).getTracks().forEach((t) => t.stop());
        const list = await navigator.mediaDevices.enumerateDevices();
        const of = (kind, name) => list.filter((d) => d.kind === kind).map((d, i) => ({ id: d.deviceId, label: d.label || name + ' ' + (i + 1) }));
        this.devices = { asked: list.some((d) => d.label), mics: of('audioinput', 'Microphone'), speakers: of('audiooutput', 'Speaker') };
      } catch (e) { this.err = 'The browser did not allow the microphone.'; }
    },
    // a greeting recorded with the microphone stays in this browser
    async recordGreeting() {
      if (this.recording) { this.recording.stop(); return; }
      this.err = '';
      try {
        const st = await navigator.mediaDevices.getUserMedia({ audio: this.s.mic ? { deviceId: this.s.mic } : true });
        const rec = new MediaRecorder(st), parts = [];
        rec.ondataavailable = (e) => parts.push(e.data);
        rec.onstop = () => {
          st.getTracks().forEach((t) => t.stop()); clearInterval(this._recT); this.recording = null;
          const fr = new FileReader(); fr.onload = () => addGreeting({ at: Date.now(), url: fr.result }); fr.readAsDataURL(new Blob(parts, { type: rec.mimeType }));
        };
        rec.start(); this.recording = rec; this.recSecs = 0;
        this._recT = setInterval(() => { this.recSecs++; if (this.recSecs >= 30) rec.stop(); }, 1000);
      } catch (e) { this.err = 'The browser did not allow the microphone.'; }
    }
  }
};
</script>
