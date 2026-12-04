<!-- Call center: the call in progress, full page on the calling tabs or a resizable side panel elsewhere. -->
<template>
<aside :class="['pbx-callpanel', full ? 'full' : 'side']" aria-label="Current call">
  <template v-if="!full">
    <button type="button" class="pbx-grip" aria-label="Drag to resize the call panel. Arrow keys also resize." @pointerdown="startResize" @keydown.left.prevent="ui.callW = clampW(ui.callW + 24)" @keydown.right.prevent="ui.callW = clampW(ui.callW - 24)"><span></span></button>
    <button type="button" class="pbx-expand" aria-label="Expand the call" title="Expand the call" @click="$emit('expand')"><svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9V4h5M20 15v5h-5M4 4l6 6M20 20l-6-6"></path></svg></button>
  </template>
  <div class="pbx-callscreen">
    <div class="pbx-cs-top">
      <span class="pbx-cs-q">{{ c.dir === 'in' ? 'Inbound' : 'Outbound' }}<template v-if="c.callerId"> · as {{ showNumber(c.callerId) }}</template></span>
      <span class="pbx-chip-rec" title="Calls are recorded when your organisation records calls"><span aria-hidden="true"></span>REC</span>
      <span class="pbx-chip-time">{{ timer }}</span>
    </div>
    <div class="pbx-cs-body">
      <div class="pbx-cs-main">
        <UserAvatar :class="['pbx-cs-face', { talking: state === 'Talking' && !c.muted, ringing: /Dialling|Ringing/.test(state) }]" :name="name" :initials="name.slice(0, 2).toUpperCase()" color="#7CC4FF" :size="104" :font-size="34"/>
        <strong class="pbx-cs-name">{{ name }}</strong>
        <span v-if="!/^\d{1,6}$/.test(c.number)" class="pbx-sub">{{ showNumber(c.number, ui.revealed[c.number]) }} <button v-if="pbx.settings.maskNumbers && !ui.revealed[c.number]" type="button" class="pbx-link" @click="reveal(c.number)">Show</button></span>
        <span :class="['pbx-cs-state', { hold: c.onHold }]">{{ state }}</span>
      </div>
      <aside v-if="v.panel" class="pbx-cs-side" :aria-label="PANELS[v.panel]">
        <div class="pbx-row between"><strong>{{ PANELS[v.panel] }}</strong><button type="button" class="pbx-x" aria-label="Close" @click="v.panel = ''">×</button></div>
        <template v-if="v.panel === 'keys'">
          <div class="pbx-keys small"><button v-for="k in keys" :key="k[0]" type="button" @click="sendDtmf(k[0])"><strong>{{ k[0] }}</strong></button></div>
          <span class="pbx-sub">Sent: {{ c.dtmf || 'nothing yet' }}</span>
        </template>
        <form v-if="v.panel === 'transfer'" class="pbx-row" @submit.prevent="moveTo">
          <input v-model="target" class="pbx-search" inputmode="numeric" pattern="[1-9][0-9]{1,5}" placeholder="Extension, e.g. 1002" aria-label="Extension to transfer to">
          <button type="submit" class="pbx-btn go" :disabled="!target">Transfer</button>
        </form>
        <textarea v-if="v.panel === 'notes'" v-model="c.note" rows="8" placeholder="What was agreed."></textarea>
      </aside>
    </div>
    <div class="pbx-cs-bar" role="toolbar" aria-label="Call controls">
      <button v-for="b in bar" :key="b.k" type="button" :class="['pbx-ctl', b.cls]" :aria-pressed="b.pressed" :aria-label="b.label" @click="b.run"><svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" v-html="b.icon"></svg><span>{{ b.label }}</span></button>
    </div>
  </div>
</aside>
</template>

<script>
import { pbx, endCall, toggleHold, sendDtmf, transfer, showNumber, fmtDur } from '~/logic/pbx/store.js';
import { ui, KEYS, reveal, clampW, callName } from '~/logic/pbx/ui.js';
import { controls, PANELS } from '~/logic/pbx/controls.js';

export default {
  name: 'PbxCallPanel',
  props: { full: { type: Boolean, default: false } },
  emits: ['expand'],
  data: () => ({ pbx, ui, keys: KEYS, PANELS, target: '', v: { panel: '' } }),
  computed: {
    c() { return this.pbx.call; },
    name() { return callName(this.c.number); },
    state() { return this.c.onHold ? 'On hold' : this.c.state; },
    timer() { void this.pbx.tick; return this.c.answeredAt ? fmtDur(Date.now() - this.c.answeredAt) : '…'; },
    bar() { return controls(this.c, this.v, { hold: () => toggleHold(), end: () => endCall() }); }
  },
  methods: {
    sendDtmf, showNumber, reveal, clampW,
    moveTo() { transfer(this.target.trim()); this.target = ''; this.v.panel = ''; },
    startResize(e) {
      const x0 = e.clientX, w0 = ui.callW;
      const move = (m) => { ui.callW = clampW(w0 + (x0 - m.clientX)); };
      const up = () => { window.removeEventListener('pointermove', move); window.removeEventListener('pointerup', up); try { localStorage.setItem('hub.pbx.callW', String(ui.callW)); } catch (err) { /* private window */ } };
      window.addEventListener('pointermove', move); window.addEventListener('pointerup', up); e.preventDefault();
    }
  }
};
</script>
