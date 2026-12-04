<!-- Call center: the dial pad beside the calling tabs (history, voicemail). Numbers or extensions; 0 is the phone menu. -->
<template>
<aside class="pbx-dialcol" aria-label="Dial pad">
  <div class="pbx-card">
    <input v-model="number" class="pbx-number" inputmode="tel" placeholder="Number or extension" aria-label="Number to call" @keydown.enter="call">
    <div class="pbx-keys"><button v-for="k in keys" :key="k[0]" type="button" @click="number += k[0]; keyTone(k[0])"><strong>{{ k[0] }}</strong><small>{{ k[1] }}</small></button></div>
    <div class="pbx-row center">
      <button type="button" class="pbx-btn ghost" aria-label="Delete last digit" @click="number = number.slice(0, -1)">⌫</button>
      <button type="button" class="pbx-btn go big" @click="call">Call</button>
    </div>
    <span v-if="ui.dialErr" role="alert" class="pbx-err">{{ ui.dialErr }}</span>
  </div>
</aside>
</template>

<script>
import { keyTone } from '~/logic/pbx/sounds.js';
import { ui, KEYS, callTo } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxDialPad',
  data: () => ({ ui, keys: KEYS, number: '' }),
  methods: {
    keyTone,
    call() { if (!callTo(this.number)) this.number = ''; }
  }
};
</script>
