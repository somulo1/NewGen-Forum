<!-- Call center: the customer phone system. The page holds the header, tabs and layout; each tab is its own component
     (components/pbx) and the styles are shared (assets/css/pbx-*.css). Everything shown comes from the phone system. -->
<template>
<div :class="['pbx', { 'has-side': pbx.call && !callFull }]" :style="pbx.call && !callFull ? { '--pbx-side': ui.callW + 'px', '--pbx-top': ui.topPx + 'px' } : null">
  <div class="pbx-top">
    <header class="pbx-head">
      <h1>Call center</h1>
      <template v-if="pbx.live">
        <button type="button" class="pbx-btn ghost small" title="Dial the phone menu from this browser and hear what customers hear" @click="callIn">Call in as a customer</button>
        <span :class="['pbx-demo', 'pbx-line', pbx.line]" :title="pbx.line === 'online' ? 'This browser rings for your extension' : 'This browser is not signed in to your extension'">Ext {{ pbx.live.extension }} · {{ pbx.line === 'online' ? 'Online' : 'Offline' }}</span>
        <label class="pbx-presence">
          <span :class="['pbx-dot', presenceTone]" aria-hidden="true"></span>
          <span class="pbx-vh">My status</span>
          <select :value="pbx.presence" @change="setPresence($event.target.value)"><option v-for="p in presences" :key="p" :value="p">{{ p }}</option></select>
        </label>
      </template>
      <span v-if="pbx.lineErr" class="pbx-err" role="alert">{{ pbx.lineErr }}</span>
    </header>
    <nav v-if="tabs.length" class="pbx-tabs" role="tablist" aria-label="Call center">
      <button v-for="t in tabs" :key="t.k" type="button" role="tab" :aria-selected="tab === t.k" :class="{ on: tab === t.k }" @click="tab = t.k">{{ t.l }}<span v-if="t.n" class="pbx-count">{{ t.n }}</span></button>
    </nav>
  </div>
  <section v-if="!pbx.live" class="pbx-card">
    <p v-if="pbx.status === 'connecting'" class="pbx-sub">Connecting to the phone system…</p>
    <p v-else-if="pbx.status === 'unavailable'" class="pbx-sub">You have no extension yet, so this browser cannot make or take calls. An administrator gives you one under Extensions; the organisation also needs a phone line.</p>
    <template v-else><p class="pbx-sub">The phone system cannot be reached right now.</p><button type="button" class="pbx-btn ghost small" style="align-self: flex-start" @click="retry">Try again</button></template>
  </section>
  <div v-if="tabs.length" class="pbx-layout">
    <PbxDialPad v-if="showDial" />
    <div v-show="!callFull" class="pbx-center">
      <section v-if="pbx.wrap && !pbx.call" class="pbx-wrap" aria-label="After-call notes">
        <div class="pbx-row between"><strong>Notes on the call</strong><span class="pbx-sub">Closes by itself in {{ pbx.wrap.left }}s</span></div>
        <textarea v-model="pbx.wrap.note" rows="2" placeholder="What was agreed"></textarea>
        <div class="pbx-row"><button type="button" class="pbx-btn go" @click="finishWrap">Done</button></div>
      </section>
      <PbxHistory v-if="tab === 'history'" />
      <PbxVoicemail v-else-if="tab === 'voicemail'" />
      <PbxRecordings v-else-if="tab === 'recordings'" />
      <PbxReports v-else-if="tab === 'reports'" />
      <PbxLiveMenus v-else-if="tab === 'routing'" />
      <PbxExtensions v-else-if="tab === 'extensions'" />
      <PbxLines v-else-if="tab === 'lines'" />
      <PbxSettings v-else-if="tab === 'settings'" />
    </div>
    <PbxCallPanel v-if="pbx.call" :full="callFull" @expand="tab = 'history'" />
  </div>
</div>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbx, setPresence, finishWrap, startClock, stopClock } from '~/logic/pbx/store.js';
import { connectPbx, reconnectPbx, callTestLine } from '~/logic/pbx/live.js';
import { ui, clampW } from '~/logic/pbx/ui.js';

const SETUP = [{ k: 'routing', l: 'Routing' }, { k: 'extensions', l: 'Extensions' }, { k: 'lines', l: 'Phone lines' }];
const PRESENCE_TONES = { Available: 'ok', Away: 'mid', 'Do not disturb': 'bad' };

export default {
  name: 'CallsManagementSection',
  data: () => ({ pbx, ui, tab: 'history', presences: Object.keys(PRESENCE_TONES) }),
  computed: {
    tabs() {
      if (this.pbx.status === 'unavailable') return SETUP;
      if (!this.pbx.live) return [];
      const p = this.pbx, missed = p.history.filter((h) => /Missed/.test(h.result) && Date.now() - h.at < 86400000).length;
      return [{ k: 'history', l: 'Call history', n: missed }, { k: 'voicemail', l: 'Voicemail', n: p.voicemail.filter((v) => !v.heard).length },
        { k: 'recordings', l: 'Recordings' }, { k: 'reports', l: 'Reports' },
        { ...SETUP[0], n: p.callbacks.filter((c) => c.status === 'Waiting').length }, ...SETUP.slice(1), { k: 'settings', l: 'Settings' }];
    },
    // the calling tabs show the dial pad and give the rest of the page to a call; elsewhere the call is a side panel
    showDial() { return ['history', 'voicemail'].includes(this.tab); },
    callFull() { return !!this.pbx.call && this.showDial; },
    presenceTone() { return PRESENCE_TONES[this.pbx.presence] || 'off'; }
  },
  watch: { tabs(t) { if (t.length && !t.some((x) => x.k === this.tab)) this.tab = t[0].k; } },
  mounted() {
    this.measureTop();
    this._onRs = () => { this.measureTop(); ui.callW = clampW(ui.callW); };
    window.addEventListener('resize', this._onRs);
    startClock();
    connectPbx(useHubStore().logic.srv);
    try { const w = +localStorage.getItem('hub.pbx.callW'); if (w) ui.callW = clampW(w); } catch (e) { /* private window */ }
  },
  beforeUnmount() { window.removeEventListener('resize', this._onRs); stopClock(); },
  methods: {
    setPresence, finishWrap,
    retry() { this.pbx.status = 'connecting'; reconnectPbx(useHubStore().logic.srv); },
    callIn() { callTestLine().then((e) => { if (e) this.pbx.lineErr = e; }); },
    // the side panel starts where the page content starts, level with the chat side panel
    measureTop() { const m = document.querySelector('.hub-main'); if (m) ui.topPx = Math.round(m.getBoundingClientRect().top) + 12; }
  }
};
</script>
