<!-- Call center > Voicemail: messages callers left, by box (queue). Connected: played from the phone system. -->
<template>
<section class="pbx-card">
  <div class="pbx-seg" role="radiogroup" aria-label="Voicemail box" style="align-self: flex-start; flex-wrap: wrap"><button v-for="b in boxes" :key="b" type="button" role="radio" :aria-checked="box === b" :class="{ on: box === b }" @click="box = b">{{ b }}</button></div>
  <ul class="pbx-list">
    <li v-for="v in shown" :key="v.id" class="col">
      <div class="pbx-row between"><span><strong>{{ v.customerId ? customerOf(v.customerId).name : showNumber(v.number) }}</strong><span v-if="!v.heard" class="pbx-tag static">New</span><span v-if="v.box" class="pbx-sub"> · {{ v.box }}</span></span><span class="pbx-sub">{{ fmtWhen(v.at) }} · {{ fmtDur(v.duration) }}</span></div>
      <p v-if="v.transcript" class="pbx-transcript">"{{ v.transcript }}"</p>
      <div class="pbx-row"><button type="button" class="pbx-btn small ghost" @click="play(v)">{{ v.heard ? 'Play again' : 'Play' }}</button><button type="button" class="pbx-btn small go" @click="callTo(v.number)">Call back</button><button type="button" class="pbx-btn small stop" @click="drop(v)">Delete</button></div>
    </li>
    <li v-if="!shown.length" class="pbx-empty">No voicemail.</li>
  </ul>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbx, customerOf, showNumber, fmtDur, fmtWhen, markHeard, deleteVoicemail } from '~/logic/pbx/store.js';
import { speak, playClip } from '~/logic/pbx/sounds.js';
import { pbxApi } from '~/logic/pbx/live.js';
import { hearVoicemail, removeVoicemail } from '~/logic/pbx/inbox.js';
import { callTo } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxVoicemail',
  data: () => ({ pbx, box: 'All boxes' }),
  computed: {
    boxes() { return ['All boxes', ...new Set(['My voicemail', ...this.pbx.queues.map((q) => q.name), ...this.pbx.voicemail.map((v) => v.box).filter(Boolean)])]; },
    shown() { return this.pbx.voicemail.filter((v) => this.box === 'All boxes' || (v.box || 'My voicemail') === this.box); }
  },
  methods: {
    customerOf, showNumber, fmtDur, fmtWhen, callTo,
    api() { return pbxApi(useHubStore().logic.srv); },
    fail(e) { this.pbx.lineErr = e.message; },
    play(v) {
      if (v.live) { hearVoicemail(this.api(), v).catch(this.fail); return; }
      if (v.url) playClip(v.url); else speak(v.transcript, { voice: this.pbx.settings.voiceName });
      markHeard(v);
    },
    drop(v) { if (v.live) removeVoicemail(this.api(), v.id).catch(this.fail); else deleteVoicemail(v.id); }
  }
};
</script>
