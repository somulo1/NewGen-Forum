<!-- Call center > Voicemail: messages callers left, by box (the queue or menu they called). -->
<template>
<section class="pbx-card">
  <div class="pbx-seg" role="radiogroup" aria-label="Voicemail box" style="align-self: flex-start; flex-wrap: wrap"><button v-for="b in boxes" :key="b" type="button" role="radio" :aria-checked="box === b" :class="{ on: box === b }" @click="box = b">{{ b }}</button></div>
  <ul class="pbx-list">
    <li v-for="v in shown" :key="v.id" class="col">
      <div class="pbx-row between"><span><strong>{{ showNumber(v.number) }}</strong><span v-if="!v.heard" class="pbx-tag static">New</span><span class="pbx-sub"> · {{ v.box }}</span></span><span class="pbx-sub">{{ fmtWhen(v.at) }} · {{ fmtDur(v.duration) }}</span></div>
      <div class="pbx-row"><button type="button" class="pbx-btn small ghost" @click="play(v)">{{ v.heard ? 'Play again' : 'Play' }}</button><button type="button" class="pbx-btn small go" @click="callTo(v.number)">Call back</button><button type="button" class="pbx-btn small stop" @click="drop(v)">Delete</button></div>
    </li>
    <li v-if="!shown.length" class="pbx-empty">No voicemail.</li>
  </ul>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbx, showNumber, fmtDur, fmtWhen } from '~/logic/pbx/store.js';
import { pbxApi } from '~/logic/pbx/live.js';
import { hearVoicemail, removeVoicemail } from '~/logic/pbx/inbox.js';
import { callTo } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxVoicemail',
  data: () => ({ pbx, box: 'All boxes' }),
  computed: {
    boxes() { return ['All boxes', ...new Set(this.pbx.voicemail.map((v) => v.box))]; },
    shown() { return this.pbx.voicemail.filter((v) => this.box === 'All boxes' || v.box === this.box); }
  },
  methods: {
    showNumber, fmtDur, fmtWhen, callTo,
    api() { return pbxApi(useHubStore().logic.srv); },
    fail(e) { this.pbx.lineErr = e.message; },
    play(v) { hearVoicemail(this.api(), v).catch(this.fail); },
    drop(v) { if (window.confirm('Delete this message?')) removeVoicemail(this.api(), v.id).catch(this.fail); }
  }
};
</script>
