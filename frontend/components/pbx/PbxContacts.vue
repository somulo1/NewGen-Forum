<!-- Call center > Contacts: customers (call or message) and colleagues (call or chat in Hub). -->
<template>
<section class="pbx-card">
  <div class="pbx-seg" role="radiogroup" aria-label="Show" style="align-self: flex-start"><button v-for="w in ['Customers', 'Colleagues']" :key="w" type="button" role="radio" :aria-checked="who === w" :class="{ on: who === w }" @click="who = w">{{ w }}</button></div>
  <template v-if="who === 'Colleagues'">
    <div class="pbx-colleagues pbx-scrolllist">
      <div v-for="a in pageOf(colleagues, page, 40)" :key="a.ext" class="pbx-colrow">
        <span class="pbx-colav"><UserAvatar :name="a.name" :initials="initials(a.name)" :color="avatarColor(a.name)" :size="28" :font-size="10"/><span :class="['pbx-dot', agentTone(a.status) === 'busy' ? 'mid' : agentTone(a.status)]" :title="a.status" aria-hidden="true"></span></span>
        <span class="grow"><strong>{{ a.name }}</strong> <span class="pbx-sub">· {{ a.ext }} · {{ a.status }}</span></span>
        <button type="button" class="pbx-btn tiny go" :disabled="a.status === 'Logged out'" :aria-label="'Call ' + a.name" @click="callTo(a.ext)">Call</button>
        <button type="button" class="pbx-btn tiny ghost" :aria-label="'Message ' + a.name" @click="chat(a)">Message</button>
      </div>
    </div>
    <PbxPager :total="colleagues.length" :size="40" :page="page" @update:page="page = $event" />
  </template>
  <template v-else>
    <input v-model="q" type="search" placeholder="Search customers by name, account or number" aria-label="Search customers" class="pbx-search">
    <div class="pbx-cards pbx-scrolllist">
      <article v-for="c in customers" :key="c.id" class="pbx-cust">
        <div class="pbx-row"><UserAvatar :name="c.name" :initials="initials(c.name)" color="#C9B6FF" :size="36" :font-size="12"/><span class="grow"><strong>{{ c.name }}</strong><span class="pbx-sub block">{{ c.account }} · {{ c.product }}</span></span></div>
        <span class="pbx-sub">{{ showNumber(c.phone, ui.revealed[c.phone]) }} <button v-if="pbx.settings.maskNumbers && !ui.revealed[c.phone]" type="button" class="pbx-link" @click="reveal(c.phone)">Show</button></span>
        <span class="pbx-sub">{{ c.status }} · {{ money(c.balance) }} · KYC {{ c.kyc }}</span>
        <div v-if="c.tags.length" class="pbx-tags"><span v-for="t in c.tags" :key="t" class="pbx-tag static">{{ t }}</span></div>
        <div class="pbx-row"><button type="button" class="pbx-btn small go" @click="callTo(c.phone)">Call</button><button type="button" class="pbx-btn small ghost" @click="$emit('message', c)">Message</button></div>
      </article>
    </div>
  </template>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbx, showNumber, money } from '~/logic/pbx/store.js';
import { ui, initials, avatarColor, agentTone, pageOf, callTo, reveal } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxContacts',
  emits: ['message'],
  data: () => ({ pbx, ui, who: 'Customers', q: '', page: 1 }),
  computed: {
    colleagues() { return this.pbx.agents.filter((x) => !x.me); },
    customers() { const q = this.q.trim().toLowerCase(); return this.pbx.customers.filter((c) => !q || [c.name, c.account, c.phone, c.product, c.tags.join(' ')].join(' ').toLowerCase().includes(q)); }
  },
  methods: {
    showNumber, money, initials, avatarColor, agentTone, pageOf, callTo, reveal,
    chat(a) { const { logic } = useHubStore(); if (logic && logic.openDm) logic.openDm(a.name); }
  }
};
</script>
