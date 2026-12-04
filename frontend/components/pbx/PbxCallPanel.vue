<!-- Call center: the live call, full page on the calling tabs or a resizable side panel elsewhere (like Hub's call screen). -->
<template>
<aside :class="['pbx-callpanel', full ? 'full' : 'side']" aria-label="Current call">
  <template v-if="!full">
    <button type="button" class="pbx-grip" aria-label="Drag to resize the call panel. Arrow keys also resize." @pointerdown="startResize" @keydown.left.prevent="ui.callW = clampW(ui.callW + 24)" @keydown.right.prevent="ui.callW = clampW(ui.callW - 24)"><span></span></button>
    <button type="button" class="pbx-expand" aria-label="Expand the call" title="Expand the call" @click="$emit('expand')"><svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9V4h5M20 15v5h-5M4 4l6 6M20 20l-6-6"></path></svg></button>
  </template>
  <div class="pbx-callscreen">
    <div class="pbx-cs-top">
      <span class="pbx-cs-q">{{ c.dir === 'in' ? 'Inbound' : 'Outbound' }}<template v-if="c.queue"> · {{ c.queue }}</template><template v-else-if="c.callerId"> · as {{ c.callerId }}</template></span>
      <span class="pbx-chip-rec" title="Every call is recorded for audit"><span aria-hidden="true"></span>REC</span>
      <span v-if="c.answeredAt" :class="['pbx-chip-q', quality[0]]" :title="`Line quality ${q.mos} of 4.5 · jitter ${q.jitter} ms · loss ${q.loss}% · delay ${q.rtt} ms`">{{ quality[1] }}</span>
      <span class="pbx-chip-time">{{ timer }}</span>
    </div>
    <div class="pbx-cs-body">
      <div class="pbx-cs-main">
        <UserAvatar :class="['pbx-cs-face', { talking: state === 'Talking' && !c.muted, ringing: /Dialling|Ringing/.test(state) }]" :name="name" :initials="initials(name)" color="#7CC4FF" :size="104" :font-size="34"/>
        <strong class="pbx-cs-name">{{ name }}</strong>
        <span class="pbx-sub">{{ showNumber(c.number, ui.revealed[c.number]) }} <button v-if="pbx.settings.maskNumbers && !ui.revealed[c.number]" type="button" class="pbx-link" @click="reveal(c.number)">Show</button></span>
        <span :class="['pbx-cs-state', { hold: c.onHold }]">{{ c.transferMode === 'consulting' ? 'Talking to ' + c.transferTo + ' · customer on hold' : c.onHold ? 'On hold · customer hears ' + pbx.settings.tune : state }}</span>
        <div v-if="customer" class="pbx-cs-facts">
          <span>{{ customer.account }}</span><span>{{ customer.product }}</span><span>{{ money(customer.balance) }}</span>
          <span :class="{ warn: /arrears|Frozen/.test(customer.status) }">{{ customer.status }}</span><span :class="{ warn: customer.kyc !== 'Verified' }">KYC {{ customer.kyc }}</span>
        </div>
        <div v-if="c.transferMode === 'consulting'" class="pbx-row center"><button type="button" class="pbx-btn go" @click="completeTransfer">Complete transfer</button><button type="button" class="pbx-btn ghost" @click="cancelTransfer">Back to the customer</button></div>
        <div v-if="c.conference.length" class="pbx-cs-facts"><span v-for="(p, i) in c.conference" :key="i">{{ p.who }} <button type="button" class="pbx-link" :aria-label="'Remove ' + p.who" @click="dropFromConference(i)">×</button></span></div>
        <div v-if="pbx.held.length || pbx.parked.length" class="pbx-strip">
          <div v-for="h in pbx.held" :key="h.id" class="pbx-chip"><span>On hold · {{ nameFor(h) }}</span><button type="button" class="pbx-link" @click="swapTo(h.id)">Switch</button></div>
          <div v-for="p in pbx.parked" :key="p.slot" class="pbx-chip"><span>Parked {{ p.slot }} · {{ nameFor(p.call) }}</span><button type="button" class="pbx-link" @click="unpark(p.slot)">Pick up</button></div>
        </div>
      </div>
      <aside v-if="v.panel" class="pbx-cs-side" :aria-label="PANELS[v.panel]">
        <div class="pbx-row between"><strong>{{ PANELS[v.panel] }}</strong><button type="button" class="pbx-x" aria-label="Close" @click="v.panel = ''">×</button></div>
        <template v-if="v.panel === 'keys'">
          <div class="pbx-keys small"><button v-for="k in keys" :key="k[0]" type="button" @click="sendDtmf(k[0])"><strong>{{ k[0] }}</strong></button></div>
          <span class="pbx-sub">Sent: {{ c.dtmf || 'nothing yet' }}</span>
        </template>
        <template v-if="v.panel === 'transfer' || v.panel === 'conf'">
          <input v-model="target" list="pbx-targets" class="pbx-search" :placeholder="v.panel === 'transfer' ? 'Extension, queue or number' : 'Who to add (up to 5)'" :aria-label="PANELS[v.panel]">
          <datalist id="pbx-targets"><option v-for="t in targets" :key="t" :value="t"></option></datalist>
          <div v-if="v.panel === 'transfer'" class="pbx-row"><button type="button" class="pbx-btn go" :disabled="!target" @click="moveTo('attended')">Talk first</button><button type="button" class="pbx-btn ghost" :disabled="!target" @click="moveTo('blind')">Transfer now</button></div>
          <button v-else type="button" class="pbx-btn go" :disabled="!target" @click="addToConference(target); target = ''">Add to call</button>
        </template>
        <textarea v-if="v.panel === 'notes'" v-model="c.note" rows="8" placeholder="What was agreed. Saved with the call."></textarea>
      </aside>
    </div>
    <div class="pbx-cs-bar" role="toolbar" aria-label="Call controls">
      <button v-for="b in bar" :key="b.k" type="button" :class="['pbx-ctl', b.cls]" :aria-pressed="b.pressed" :aria-label="b.label" @click="b.run"><svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" v-html="b.icon"></svg><span>{{ b.label }}</span></button>
    </div>
  </div>
</aside>
</template>

<script>
import { pbx, endCall, toggleHold, swapTo, sendDtmf, transfer, completeTransfer, cancelTransfer, addToConference, dropFromConference, park, unpark, customerOf, showNumber, fmtDur, money } from '~/logic/pbx/store.js';
import { startTune, stopTune } from '~/logic/pbx/sounds.js';
import { ui, KEYS, initials, nameFor, reveal, clampW } from '~/logic/pbx/ui.js';
import { controls, PANELS } from '~/logic/pbx/controls.js';

export default {
  name: 'PbxCallPanel',
  props: { full: { type: Boolean, default: false } },
  emits: ['expand'],
  data: () => ({ pbx, ui, keys: KEYS, PANELS, target: '', v: { panel: '', hearHold: false } }),
  computed: {
    c() { return this.pbx.call; },
    q() { return this.pbx.quality; },
    quality() { const m = this.q.mos; return m >= 4 ? ['ok', 'Clear line'] : m >= 3.5 ? ['mid', 'Fair line'] : ['bad', 'Poor line']; },
    customer() { return this.c.customerId ? customerOf(this.c.customerId) : null; },
    name() { return this.customer ? this.customer.name : this.c.number === '0' ? 'Phone menu (test line)' : 'Unknown number'; },
    state() { return this.c.onHold ? 'On hold' : this.c.state; },
    timer() { void this.pbx.tick; return this.c.answeredAt ? fmtDur(Date.now() - this.c.answeredAt) : '…'; },
    targets() { return this.pbx.agents.filter((a) => !a.me).map((a) => a.ext + ' ' + a.name).concat(this.pbx.queues.map((q) => q.name)); },
    bar() { return controls(this.c, this.v, { hold: () => toggleHold(), hear: this.hear, park: () => park(), end: () => endCall() }); }
  },
  watch: { 'c.onHold'(on) { if (!on) this.stopHear(); } },
  beforeUnmount() { this.stopHear(); },
  methods: {
    swapTo, sendDtmf, completeTransfer, cancelTransfer, addToConference, dropFromConference, unpark, showNumber, money, initials, nameFor, reveal, clampW,
    moveTo(mode) { transfer(this.target, mode); this.target = ''; this.v.panel = ''; },
    // on hold the customer hears the care tune; the agent can listen in
    hear() { if (this.v.hearHold) this.stopHear(); else { startTune(this.pbx.settings.tune, false); this.v.hearHold = true; } },
    stopHear() { if (this.v.hearHold) { stopTune(); this.v.hearHold = false; } },
    startResize(e) {
      const x0 = e.clientX, w0 = ui.callW;
      const move = (m) => { ui.callW = clampW(w0 + (x0 - m.clientX)); };
      const up = () => { window.removeEventListener('pointermove', move); window.removeEventListener('pointerup', up); try { localStorage.setItem('hub.pbx.callW', String(ui.callW)); } catch (err) { /* private window */ } };
      window.addEventListener('pointermove', move); window.addEventListener('pointerup', up); e.preventDefault();
    }
  }
};
</script>
