<!-- One phone menu in Routing: what callers hear, and where each key leads (a queue, a group, another menu, voicemail…) -->
<template>
<div class="pbx-menu-ed">
  <div v-if="name !== MAIN" class="pbx-row between"><strong>{{ name }}</strong><button type="button" class="pbx-link" :aria-label="'Delete ' + name" @click="$emit('remove')">Delete menu</button></div>
  <label class="pbx-field">What callers hear<textarea v-model="menu.greeting" rows="2" @change="save"></textarea></label>
  <div class="pbx-keyrows">
    <div v-for="(o, i) in menu.options" :key="o.key" class="pbx-keyrow">
      <span class="pbx-key">{{ o.key }}</span><span aria-hidden="true">→</span>
      <select v-model="o.to" class="pbx-search" :aria-label="name + ', key ' + o.key + ' goes to'" @change="save"><option v-for="d in dests" :key="d">{{ d }}</option></select>
      <button type="button" class="pbx-link" :aria-label="'Remove key ' + o.key" @click="menu.options.splice(i, 1); save()">×</button>
    </div>
  </div>
  <form class="pbx-row" @submit.prevent="addKey">
    <select v-model="newKey" class="pbx-time" aria-label="Key"><option value="" disabled>Key</option><option v-for="k in freeKeys" :key="k">{{ k }}</option></select>
    <select v-model="newTo" class="pbx-search" aria-label="Goes to"><option v-for="d in dests" :key="d">{{ d }}</option></select>
    <button type="submit" class="pbx-btn ghost small" :disabled="!newKey">Add key</button>
  </form>
  <div class="pbx-row">
    <label class="pbx-field inline">Wait<input type="number" min="3" max="30" v-model.number="menu.timeoutSec" @change="save"> s for a key</label>
    <label class="pbx-field inline">Repeat<input type="number" min="0" max="5" v-model.number="menu.retries" @change="save"> times</label>
    <button type="button" class="pbx-btn ghost small" @click="speak(menu.greeting)">Listen</button>
  </div>
</div>
</template>

<script>
import { saveRouting } from '~/logic/pbx/store.js';
import { speak } from '~/logic/pbx/sounds.js';
import { MAIN, KEYS, destinations } from '~/logic/pbx/journey.js';

export default {
  name: 'PbxMenuEditor',
  props: { menu: { type: Object, required: true }, name: { type: String, default: MAIN } },
  emits: ['remove'],
  data() { return { MAIN, newKey: '', newTo: 'Customer care' }; },
  computed: {
    dests() { return destinations(this.name); },
    freeKeys() { const used = this.menu.options.map((o) => o.key); return KEYS.filter((k) => !used.includes(k)); }
  },
  methods: {
    speak, save: saveRouting,
    addKey() { this.menu.options.push({ key: this.newKey, to: this.newTo }); this.menu.options.sort((a, b) => a.key.localeCompare(b.key)); this.newKey = ''; this.save(); }
  }
};
</script>

<style>
.pbx-menu-ed { display: flex; flex-direction: column; gap: 10px; }
.pbx-menu-ed + .pbx-menu-ed, .pbx-submenus .pbx-menu-ed { padding-top: 12px; border-top: 1px solid var(--k-24322C,#24322C); }
</style>
