<!-- Call center > Messages: SMS conversations with customers. -->
<template>
<section class="pbx-msgs">
  <aside class="pbx-card pbx-threads">
    <button v-for="t in pbx.threads" :key="t.id" type="button" :class="['pbx-thread', { on: thread === t.id }]" @click="open(t)">
      <span class="grow"><strong>{{ (customerOf(t.customerId) || {}).name || 'Customer' }}</strong><span class="pbx-sub block clip">{{ t.msgs.length ? t.msgs[t.msgs.length - 1].text : 'No messages yet' }}</span></span>
      <span class="pbx-tag static">SMS</span><span v-if="t.unread" class="pbx-count">{{ t.unread }}</span>
    </button>
  </aside>
  <div class="pbx-card pbx-convo">
    <template v-if="cur">
      <div class="pbx-row between"><strong>{{ (customerOf(cur.customerId) || {}).name }}</strong><span class="pbx-tag static">SMS</span></div>
      <div class="pbx-bubbles">
        <div v-for="(m, i) in cur.msgs" :key="i" :class="['pbx-bubble', m.from === 'me' ? 'me' : 'them']"><span>{{ m.text }}</span><small>{{ fmtWhen(m.at) }}<template v-if="m.from === 'me'"> · {{ m.status || 'Delivered' }}</template></small></div>
      </div>
      <div class="pbx-tags"><button v-for="q in templates" :key="q.l" type="button" class="pbx-tag" @click="draft = q.t(customerOf(cur.customerId))">{{ q.l }}</button></div>
      <form class="pbx-row" @submit.prevent="send"><input v-model="draft" class="grow pbx-search" placeholder="Write a message" aria-label="Message"><button type="submit" class="pbx-btn go" :disabled="!draft.trim()">Send</button></form>
      <span class="pbx-sub">{{ draft.length }} characters · {{ Math.max(1, Math.ceil(draft.length / 160)) }} SMS</span>
    </template>
    <p v-else class="pbx-empty">Choose a conversation, or message a customer from Contacts.</p>
  </div>
</section>
</template>

<script>
import { pbx, customerOf, sendMessage, fmtWhen } from '~/logic/pbx/store.js';

const first = (c) => (c ? c.name.split(' ')[0] : '');
const TEMPLATES = [
  { l: 'Payment reminder', t: (c) => 'Hello ' + first(c) + ', a reminder that your payment on ' + (c ? c.account : 'your account') + ' is due. Reply PAY for the paybill details.' },
  { l: 'Missed your call', t: (c) => 'Hello ' + first(c) + ', we tried to reach you. Please call us back on 0709 000 000.' },
  { l: 'KYC documents', t: () => 'Please upload a clear photo of your ID and a selfie in the app to finish verification.' }
];

export default {
  name: 'PbxMessages',
  props: { modelValue: { type: String, default: null } },
  emits: ['update:modelValue'],
  data: () => ({ pbx, draft: '', templates: TEMPLATES }),
  computed: {
    thread() { return this.modelValue; },
    cur() { return this.pbx.threads.find((t) => t.id === this.thread) || null; }
  },
  methods: {
    customerOf, fmtWhen,
    open(t) { t.unread = 0; this.$emit('update:modelValue', t.id); },
    send() { sendMessage(this.thread, this.draft); this.draft = ''; }
  }
};
</script>
