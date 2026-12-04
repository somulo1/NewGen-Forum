<!-- Call center: the dial pad beside the calling tabs (history, contacts, voicemail). -->
<template>
<aside class="pbx-dialcol" aria-label="Dial pad">
  <div class="pbx-card">
    <input v-model="number" class="pbx-number" inputmode="tel" placeholder="Number or customer name" aria-label="Number to call" @keydown.enter="callNumber">
    <ul v-if="matches.length" class="pbx-list">
      <li v-for="c in matches" :key="c.id"><button type="button" class="pbx-link" @click="number = c.phone">{{ c.name }}</button><span class="pbx-sub">{{ showNumber(c.phone) }}</span></li>
    </ul>
    <div class="pbx-keys"><button v-for="k in keys" :key="k[0]" type="button" @click="number += k[0]; keyTone(k[0])"><strong>{{ k[0] }}</strong><small>{{ k[1] }}</small></button></div>
    <div class="pbx-row center">
      <button type="button" class="pbx-btn ghost" aria-label="Delete last digit" @click="number = number.slice(0, -1)">⌫</button>
      <button type="button" class="pbx-btn go big" @click="callNumber">Call</button>
    </div>
    <label class="pbx-field">Call out as
      <select v-model="pbx.settings.callerId" @change="saveSettings"><option v-for="c in pbx.settings.callerIds" :key="c">{{ c }}</option></select>
    </label>
    <span v-if="ui.dialErr" role="alert" class="pbx-err">{{ ui.dialErr }}</span>
  </div>
</aside>
</template>

<script>
import { pbx, saveSettings, showNumber } from '~/logic/pbx/store.js';
import { keyTone } from '~/logic/pbx/sounds.js';
import { ui, KEYS, callTo } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxDialPad',
  data: () => ({ pbx, ui, keys: KEYS, number: '' }),
  computed: {
    matches() {
      const q = this.number.trim().toLowerCase(); if (q.length < 2 || /^[\d+*#\s]+$/.test(q)) return [];
      return this.pbx.customers.filter((c) => c.name.toLowerCase().includes(q) || c.account.toLowerCase().includes(q)).slice(0, 5);
    }
  },
  methods: {
    saveSettings, showNumber, keyTone,
    callNumber() { if (!callTo(this.matches.length === 1 ? this.matches[0].phone : this.number)) this.number = ''; }
  }
};
</script>
