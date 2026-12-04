<!-- Call center: the customer phone system. The page holds the header, tabs and layout; each tab is its own component
     (components/pbx) and the styles are shared (assets/css/pbx-*.css). -->
<template>
<div :class="['pbx', { 'has-side': pbx.call && !callFull }]" :style="pbx.call && !callFull ? { '--pbx-side': ui.callW + 'px', '--pbx-top': ui.topPx + 'px' } : null">
  <div class="pbx-top">
    <header class="pbx-head">
      <h1>Call center</h1>
      <button type="button" class="pbx-btn ghost small" title="Hear what customers hear when they call, then take the call" @click="callIn">Call in as a customer</button>
      <span v-if="!pbx.live" class="pbx-demo" title="Calls, sounds and data are samples until the phone system is connected">Sample mode</span>
      <span v-else :class="['pbx-demo', 'pbx-line', pbx.line]" :title="pbx.line === 'online' ? 'This browser rings for your extension' : 'This browser is not signed in to your extension'">Ext {{ pbx.live.extension }} · {{ pbx.line === 'online' ? 'Online' : 'Offline' }}</span>
      <span v-if="pbx.lineErr" class="pbx-err" role="alert">{{ pbx.lineErr }}</span>
      <label class="pbx-presence">
        <span :class="['pbx-dot', presenceTone]" aria-hidden="true"></span>
        <span class="pbx-vh">My status</span>
        <select :value="pbx.presence" @change="setPresence($event.target.value)"><option v-for="p in presences" :key="p" :value="p">{{ p }} · ext {{ pbx.settings.extension }}</option></select>
      </label>
    </header>
    <nav class="pbx-tabs" role="tablist" aria-label="Call center">
      <button v-for="t in tabs" :key="t.k" type="button" role="tab" :aria-selected="tab === t.k" :class="{ on: tab === t.k }" @click="tab = t.k">{{ t.l }}<span v-if="t.n" class="pbx-count">{{ t.n }}</span></button>
    </nav>
  </div>
  <div class="pbx-layout">
    <PbxDialPad v-if="showDial" />
    <div v-show="!callFull" class="pbx-center">
      <section v-if="pbx.wrap && !pbx.call" class="pbx-wrap" aria-label="After-call work">
        <div class="pbx-row between"><strong>How did the call end?</strong><span class="pbx-sub">Saves by itself in {{ pbx.wrap.left }}s</span></div>
        <div class="pbx-tags"><button v-for="d in pbx.dispositions" :key="d" type="button" :class="['pbx-tag', { on: pbx.wrap.disposition === d }]" @click="pbx.wrap.disposition = d">{{ d }}</button></div>
        <textarea v-model="pbx.wrap.note" rows="2" placeholder="Notes for the customer record"></textarea>
        <div class="pbx-row"><button type="button" class="pbx-btn go" @click="finishWrap">Save</button></div>
      </section>
      <PbxHistory v-if="tab === 'history'" />
      <PbxContacts v-else-if="tab === 'contacts'" @message="messageTo" />
      <PbxMessages v-else-if="tab === 'messages'" v-model="thread" />
      <PbxVoicemail v-else-if="tab === 'voicemail'" />
      <PbxRecordings v-else-if="tab === 'recordings'" />
      <PbxCampaigns v-else-if="tab === 'campaigns'" />
      <PbxMonitor v-else-if="tab === 'monitor'" />
      <PbxReports v-else-if="tab === 'reports'" />
      <PbxLiveMenus v-else-if="tab === 'routing' && pbx.live" />
      <PbxRouting v-else-if="tab === 'routing'" />
      <PbxExtensions v-else-if="tab === 'extensions'" />
      <PbxLines v-else-if="tab === 'lines'" />
      <PbxSettings v-else-if="tab === 'settings'" @call-in="callIn" />
    </div>
    <PbxCallPanel v-if="pbx.call" :full="callFull" @expand="tab = 'history'" />
  </div>
  <PbxCustomerSim v-if="simOpen" :greeting="careGreeting()" @close="simOpen = false" />
</div>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbx, setPresence, finishWrap, startThread, startClock, stopClock } from '~/logic/pbx/store.js';
import { stopTune } from '~/logic/pbx/sounds.js';
import { connectPbx, callTestLine } from '~/logic/pbx/live.js';
import { ui, careGreeting, clampW } from '~/logic/pbx/ui.js';

const PRESENCE_TONES = { Available: 'ok', Away: 'mid', Lunch: 'mid', Busy: 'bad', 'Do not disturb': 'bad', 'Off work': 'off' };

export default {
  name: 'CallsManagementSection',
  data: () => ({ pbx, ui, tab: 'history', thread: null, simOpen: false, presences: Object.keys(PRESENCE_TONES) }),
  computed: {
    tabs() {
      const p = this.pbx, missed = p.history.filter((h) => /Missed/.test(h.result) && Date.now() - h.at < 86400000).length;
      return [{ k: 'history', l: 'Call history', n: missed }, { k: 'contacts', l: 'Contacts' }, { k: 'messages', l: 'Messages', n: p.threads.reduce((a, t) => a + t.unread, 0) },
        { k: 'voicemail', l: 'Voicemail', n: p.voicemail.filter((v) => !v.heard).length }, { k: 'recordings', l: 'Recordings' }, { k: 'campaigns', l: 'Campaigns' },
        { k: 'monitor', l: 'Monitoring', n: p.alerts.length }, { k: 'reports', l: 'Reports' }, { k: 'routing', l: 'Routing', n: p.callbacks.filter((c) => c.status === 'Waiting').length },
        { k: 'extensions', l: 'Extensions' }, { k: 'lines', l: 'Phone lines' }, { k: 'settings', l: 'Settings' }];
    },
    // the calling tabs show the dial pad and give the rest of the page to a call; elsewhere the call is a side panel
    showDial() { return ['history', 'contacts', 'voicemail'].includes(this.tab); },
    callFull() { return !!this.pbx.call && this.showDial; },
    presenceTone() { return PRESENCE_TONES[this.pbx.presence] || 'off'; }
  },
  mounted() {
    this.measureTop();
    this._onRs = () => { this.measureTop(); ui.callW = clampW(ui.callW); };
    window.addEventListener('resize', this._onRs);
    startClock();
    connectPbx(useHubStore().logic.srv);
    try { const w = +localStorage.getItem('hub.pbx.callW'); if (w) ui.callW = clampW(w); } catch (e) { /* private window */ }
  },
  beforeUnmount() { window.removeEventListener('resize', this._onRs); stopClock(); stopTune(); },
  methods: {
    setPresence, finishWrap, careGreeting,
    callIn() { if (!this.pbx.live) { this.simOpen = true; return; } callTestLine().then((e) => { if (e) this.pbx.lineErr = e; }); },
    messageTo(c) { this.thread = startThread(c.id); this.tab = 'messages'; },
    // the side panel starts where the page content starts, level with the chat side panel
    measureTop() { const m = document.querySelector('.hub-main'); if (m) ui.topPx = Math.round(m.getBoundingClientRect().top) + 12; }
  }
};
</script>
