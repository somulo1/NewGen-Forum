<!-- Call center > Settings: my preferences in this browser (privacy, after-call notes, audio devices, blocked numbers). -->
<template>
<section class="pbx-grid2">
  <div class="pbx-card">
    <h2>Calls and privacy</h2>
    <label class="pbx-check"><input v-model="s.maskNumbers" type="checkbox" @change="save"> Hide customer numbers until I choose to show one</label>
    <label class="pbx-field">Time for after-call notes (seconds, 0 for none)<input v-model.number="s.wrapUpSec" type="number" min="0" max="300" @change="save"></label>
    <h2>Blocked numbers</h2>
    <ul class="pbx-list"><li v-for="(b, i) in s.blocked" :key="b"><span class="grow">{{ showNumber(b) }}</span><button type="button" class="pbx-link" @click="s.blocked.splice(i, 1); save()">Unblock</button></li></ul>
    <form class="pbx-row" @submit.prevent="block"><input v-model="blockNo" class="grow pbx-search" placeholder="Number I must not call" aria-label="Number to block"><button type="submit" class="pbx-btn ghost">Block</button></form>
  </div>
  <div class="pbx-card">
    <h2>Audio devices</h2>
    <label class="pbx-field">Microphone<select v-model="s.mic" @change="save"><option value="">System default</option><option v-for="d in devices.mics" :key="d.id" :value="d.id">{{ d.label }}</option></select></label>
    <label class="pbx-field">Speaker<select v-model="s.speaker" @change="save"><option value="">System default</option><option v-for="d in devices.speakers" :key="d.id" :value="d.id">{{ d.label }}</option></select></label>
    <button v-if="!devices.asked" type="button" class="pbx-btn ghost small" @click="loadDevices(true)">Show my devices</button>
    <span v-if="err" role="alert" class="pbx-err">{{ err }}</span>
  </div>
</section>
</template>

<script>
import { pbx, saveSettings, showNumber, norm } from '~/logic/pbx/store.js';

export default {
  name: 'PbxSettings',
  data: () => ({ pbx, devices: { mics: [], speakers: [], asked: false }, err: '', blockNo: '' }),
  computed: { s() { return this.pbx.settings; } },
  mounted() { this.loadDevices(false); },
  methods: {
    save: saveSettings, showNumber,
    block() { const n = norm(this.blockNo); if (n && !this.s.blocked.includes(n)) { this.s.blocked.push(n); this.save(); } this.blockNo = ''; },
    async loadDevices(ask) {
      try {
        if (!navigator.mediaDevices) return;
        if (ask) (await navigator.mediaDevices.getUserMedia({ audio: true })).getTracks().forEach((t) => t.stop());
        const list = await navigator.mediaDevices.enumerateDevices();
        const of = (kind, name) => list.filter((d) => d.kind === kind).map((d, i) => ({ id: d.deviceId, label: d.label || name + ' ' + (i + 1) }));
        this.devices = { asked: list.some((d) => d.label), mics: of('audioinput', 'Microphone'), speakers: of('audiooutput', 'Speaker') };
      } catch (e) { this.err = 'The browser did not allow the microphone.'; }
    }
  }
};
</script>
