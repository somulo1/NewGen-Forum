<!-- Call center > Routing (connected): the phone menus callers hear, the words the voice reads, and call-back requests. -->
<template>
<section class="pbx-flow">
  <p class="pbx-sub pbx-flow-intro">Callers hear the greeting and the main menu, press a key, and reach a queue that rings your desks. If nobody answers they leave a message after the tone, and press # to save it. <strong>Call in as a customer</strong> (top of the page) dials the menu from this browser.</p>
  <p v-if="state === 'loading'" class="pbx-sub">Loading the phone menus…</p>
  <p v-else-if="state === 'denied'" class="pbx-sub">Changing the phone menus needs the routing permission.</p>
  <p v-else-if="state === 'offline'" class="pbx-err" role="alert">{{ err || 'The phone system cannot be reached.' }}</p>
  <template v-else>
    <div v-for="m in menus" :key="m.id" :class="['pbx-step', { open: open === m.id }]">
      <button type="button" class="pbx-step-head" :aria-expanded="open === m.id" @click="open = open === m.id ? '' : m.id">
        <span class="pbx-step-n">{{ m.main ? '★' : '↳' }}</span>
        <span class="grow"><strong>{{ m.name }}</strong><span class="pbx-sub block clip-line">{{ m.options.map((o) => o.key + ' ' + (o.label || o.type)).join(' · ') || 'No keys yet' }}</span></span>
        <span :class="['pbx-pill', m.voiced ? 'ok' : 'off']">{{ m.voiced ? 'Voiced' : 'Being read…' }}</span>
      </button>
      <form v-if="open === m.id" class="pbx-step-body" @submit.prevent="saveMenu(m)">
        <label class="pbx-field">Name<input v-model="m.name" maxlength="40" required></label>
        <label class="pbx-field">What callers hear<textarea v-model="m.text" rows="3" maxlength="2000" required></textarea></label>
        <div class="pbx-row">
          <label class="pbx-field inline">Wait<input type="number" min="3" max="30" v-model.number="m.timeout_sec"> s for a key</label>
          <label class="pbx-field inline">Repeat<input type="number" min="0" max="5" v-model.number="m.retries"> times</label>
        </div>
        <div v-for="(o, i) in m.options" :key="i" class="pbx-keyrow">
          <input v-model="o.key" class="pbx-time" maxlength="1" pattern="[0-9*#]" required :aria-label="'Key ' + (i + 1)" style="width: 44px">
          <input v-model="o.label" class="pbx-search" maxlength="80" placeholder="Label, e.g. Loans" aria-label="Label">
          <select v-model="o.type" class="pbx-time" aria-label="Goes to" @change="retarget(o)"><option v-for="t in types" :key="t.k" :value="t.k">{{ t.l }}</option></select>
          <select v-if="o.type === 'queue' || o.type === 'voicemail'" v-model="o.queue_id" class="pbx-time" aria-label="Queue" :required="o.type === 'queue'">
            <option v-if="o.type === 'voicemail'" :value="undefined">General box</option><option v-for="q in queues" :key="q.id" :value="q.id">{{ q.name }}</option>
          </select>
          <select v-if="o.type === 'menu'" v-model="o.menu_id" class="pbx-time" aria-label="Menu" required><option v-for="x in menus.filter((x) => x.id !== m.id)" :key="x.id" :value="x.id">{{ x.name }}</option></select>
          <span v-if="o.type === 'extensions'" class="pbx-sub">{{ (o.targets || []).length }} extensions</span>
          <button type="button" class="pbx-link" :aria-label="'Remove key ' + o.key" @click="m.options.splice(i, 1)">×</button>
        </div>
        <div class="pbx-row">
          <button type="button" class="pbx-btn ghost small" :disabled="m.options.length >= 12" @click="m.options.push({ key: freeKey(m), label: '', type: 'repeat' })">Add key</button>
          <button type="button" class="pbx-btn ghost small" :disabled="!m.voiced" @click="listen('menu:' + m.id)">Listen</button>
          <button type="submit" class="pbx-btn small" :disabled="busy">Save</button>
          <button v-if="!m.main" type="button" class="pbx-btn small stop" :disabled="busy" @click="dropMenu(m)">Delete</button>
        </div>
      </form>
    </div>
    <form class="pbx-row" @submit.prevent="addMenu">
      <input v-model="menuName" class="pbx-search" maxlength="40" placeholder="New sub-menu, e.g. Loans" aria-label="New sub-menu name">
      <button type="submit" class="pbx-btn ghost small" :disabled="busy || !menuName.trim()">Add sub-menu</button>
    </form>

    <div :class="['pbx-step', { open: open === 'words' }]">
      <button type="button" class="pbx-step-head" :aria-expanded="open === 'words'" @click="open = open === 'words' ? '' : 'words'">
        <span class="pbx-step-n">♪</span><span class="grow"><strong>What the voice says</strong><span class="pbx-sub block">Greeting, closed, wrong key, place in line, call-back, voicemail and goodbye</span></span>
      </button>
      <div v-if="open === 'words'" class="pbx-step-body">
        <form v-for="p in prompts" :key="p.name" class="pbx-col" @submit.prevent="savePrompt(p)">
          <label class="pbx-field">{{ PROMPTS[p.name] || p.name }}<textarea v-model="p.text" rows="2" maxlength="2000" required></textarea></label>
          <div class="pbx-row"><button type="button" class="pbx-btn ghost small" :disabled="!p.voiced" @click="listen(p.name)">{{ p.voiced ? 'Listen' : 'Being read…' }}</button><button type="submit" class="pbx-btn small" :disabled="busy">Save</button></div>
        </form>
      </div>
    </div>

    <strong>Call-back requests</strong>
    <ul class="pbx-list">
      <li v-for="cb in pbx.callbacks" :key="cb.id"><span class="grow"><strong>{{ showNumber(cb.number) }}</strong> <span class="pbx-sub">{{ cb.queue || 'Any queue' }} · {{ fmtWhen(cb.askedAt) }} · {{ cb.status }}</span></span>
        <template v-if="cb.status === 'Waiting'"><button type="button" class="pbx-btn small go" @click="callBack(cb)">Call back</button><button type="button" class="pbx-link" @click="mark(cb, 'dropped')">Drop</button></template></li>
      <li v-if="!pbx.callbacks.length" class="pbx-sub">Nobody is waiting for a call back.</li>
    </ul>
    <p v-if="err" class="pbx-err" role="alert">{{ err }}</p>
  </template>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbxApi } from '~/logic/pbx/live.js';
import { playBlob, markCallback } from '~/logic/pbx/inbox.js';
import { pbx, dial, showNumber, fmtWhen } from '~/logic/pbx/store.js';

const TYPES = [['queue', 'A queue'], ['menu', 'A sub-menu'], ['main', 'Main menu'], ['repeat', 'Repeat this menu'], ['voicemail', 'Voicemail'], ['hangup', 'Goodbye'], ['extensions', 'Extensions']].map(([k, l]) => ({ k, l }));
const PROMPTS = { greeting: 'Greeting (before the main menu)', closed: 'When closed', invalid: 'Wrong key', no_choice: 'No key pressed', goodbye: 'Goodbye',
  position_before: 'Place in line (before the number)', position_after: 'Place in line (after the number)', callback_offer: 'Call-back offer', callback_saved: 'Call-back kept',
  voicemail: 'Leave a message (before the tone)', voicemail_saved: 'Message saved' };

export default {
  name: 'PbxLiveMenus',
  data: () => ({ pbx, state: 'loading', err: '', busy: false, open: '', menus: [], prompts: [], queues: [], menuName: '', types: TYPES, PROMPTS }),
  mounted() { this.load(); },
  beforeUnmount() { clearTimeout(this._t); },
  methods: {
    showNumber, fmtWhen,
    api() { return pbxApi(useHubStore().logic.srv); },
    async load() {
      try { await this.refresh(); this.state = 'ready'; if (!this.open && this.menus[0]) this.open = this.menus[0].id; } catch (e) {
        this.state = e.status === 403 || e.status === 401 ? 'denied' : 'offline'; this.err = e.status ? e.message : '';
      }
    },
    async refresh() {
      const [m, q] = await Promise.all([this.api().call('GET', '/routing/menus'), this.api().call('GET', '/routing/queues')]);
      this.menus = (m.menus || []).map((x) => ({ ...x, options: x.options || [] })); this.prompts = m.prompts || []; this.queues = q.queues || [];
      clearTimeout(this._t);
      if ([...this.menus, ...this.prompts].some((x) => !x.voiced)) this._t = setTimeout(() => this.refresh().catch(() => {}), 3000);
    },
    async run(fn) {
      this.busy = true; this.err = '';
      try { await fn(); await this.refresh(); } catch (e) { this.err = e.message || 'Something went wrong.'; } finally { this.busy = false; }
    },
    freeKey(m) { return '1234567890*#'.split('').find((k) => !m.options.some((o) => o.key === k)) || '#'; },
    retarget(o) { delete o.queue_id; delete o.menu_id; if (o.type !== 'extensions') delete o.targets; },
    saveMenu(m) { this.run(() => this.api().call('PUT', '/routing/menus/' + m.id, m)); },
    addMenu() {
      const body = { name: this.menuName.trim(), text: 'For … press 1. To go back to the main menu press 9.', timeout_sec: 8, retries: 2, options: [{ key: '9', label: 'Main menu', type: 'main' }] };
      this.run(async () => { const m = await this.api().call('POST', '/routing/menus', body); this.menuName = ''; this.open = m.id; });
    },
    dropMenu(m) { if (window.confirm(`Delete the menu ${m.name}? Keys that open it will repeat their own menu.`)) this.run(() => this.api().call('DELETE', '/routing/menus/' + m.id)); },
    savePrompt(p) { this.run(() => this.api().call('PUT', '/routing/prompts/' + encodeURIComponent(p.name), { text: p.text })); },
    listen(name) { playBlob(this.api(), '/routing/prompts/' + encodeURIComponent(name) + '/audio').catch((e) => { this.err = e.message; }); },
    callBack(cb) { const e = dial(cb.number); if (e) this.err = e; else this.mark(cb, 'called'); },
    mark(cb, status) { markCallback(this.api(), cb.id, status).catch((e) => { this.err = e.message; }); }
  }
};
</script>

<style scoped>
.pbx-col { display: flex; flex-direction: column; gap: 6px; }
.pbx-step-body textarea { box-sizing: border-box; width: 100%; padding: 8px 10px; border-radius: 8px; border: 1px solid var(--k-2A3832,#2A3832); background: var(--k-121B17,#121B17); color: var(--k-E8EFEA,#E8EFEA); font: inherit; font-size: 13px; resize: vertical; }
</style>
