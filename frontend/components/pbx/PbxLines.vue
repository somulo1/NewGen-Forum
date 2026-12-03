<!-- Call center > Phone lines: the organisation's own carrier (SIP trunk) and the public numbers it holds there -->
<template>
<section class="pbx-mon">
  <p v-if="state === 'loading'" class="pbx-sub">Loading…</p>
  <div v-else-if="state !== 'ready'" class="pbx-card"><h2>Phone lines</h2>
    <p class="pbx-sub">{{ state === 'denied' ? 'Only people whose role can manage the call center see this page.' : state === 'setup' ? 'Switch the call center on under Extensions first.' : 'The call center service cannot be reached. ' + err }}</p>
    <button type="button" class="pbx-btn ghost small" @click="load">Try again</button></div>

  <template v-else>
    <div class="pbx-card">
      <h2>Phone numbers <span class="pbx-sub">({{ numbers.length }})</span></h2>
      <p class="pbx-sub">Calls out show one of these numbers. A number works once it is verified: press Verify, then ring it from any phone.</p>
      <p v-if="!numbers.length" class="pbx-sub">No numbers yet. Add your carrier below, then the numbers you hold there.</p>
      <div v-else style="overflow-x: auto"><table class="pbx-table">
        <thead><tr><th>Number</th><th>Label</th><th>Line</th><th>Status</th><th></th></tr></thead>
        <tbody>
          <tr v-for="n in numbers" :key="n.id">
            <td><b>{{ n.e164 }}</b></td><td>{{ n.label }}</td><td>{{ n.own_carrier ? trunkName(n.trunk_id) : 'Provided for you' }}</td>
            <td>{{ n.verified ? 'Ready' : n.checking ? 'Waiting for your call' : 'Not verified' }}</td>
            <td class="ln-act">
              <button v-if="!n.verified && n.own_carrier" type="button" class="pbx-btn ghost small" :disabled="busy" @click="verify(n)">Verify</button>
              <button v-if="n.own_carrier" type="button" class="pbx-btn ghost small danger" :disabled="busy" @click="release(n)">Remove</button>
            </td>
          </tr>
        </tbody>
      </table></div>
      <p v-if="note" class="pbx-sub" role="status"><b>{{ note }}</b></p>
      <form v-if="trunks.length" class="ln-form" @submit.prevent="claim">
        <label>Number<input v-model.trim="num.e164" required pattern="\+[1-9][0-9]{6,14}" placeholder="+254709000200"></label>
        <label>Label<input v-model.trim="num.label" maxlength="80" placeholder="Main line"></label>
        <label>Line<select v-model="num.trunk_id" required><option v-for="t in trunks" :key="t.id" :value="t.id">{{ t.name }}</option></select></label>
        <button type="submit" class="pbx-btn" :disabled="busy">Add number</button>
      </form>
    </div>

    <div class="pbx-card">
      <h2>Carrier lines (SIP trunks) <span class="pbx-sub">({{ trunks.length }})</span></h2>
      <p class="pbx-sub">The details come from your telephone carrier's SIP trunk account. The carrier must be on the public internet.</p>
      <div v-if="trunks.length" style="overflow-x: auto"><table class="pbx-table">
        <thead><tr><th>Name</th><th>Carrier</th><th>Sign-in</th><th>Status</th><th></th></tr></thead>
        <tbody>
          <tr v-for="t in trunks" :key="t.id">
            <td><b>{{ t.name }}</b></td><td>{{ t.transport }}://{{ t.host }}:{{ t.port }}</td>
            <td>{{ t.register ? 'Registers as ' + t.username : 'By address' + (t.username ? ', signs in as ' + t.username : '') }}</td>
            <td>{{ t.active ? 'On' : 'Off' }}</td>
            <td><button type="button" class="pbx-btn ghost small danger" :disabled="busy" @click="dropTrunk(t)">Remove</button></td>
          </tr>
        </tbody>
      </table></div>
      <form class="ln-form" @submit.prevent="addTrunk">
        <label class="ln-wide">Carrier<select v-model="tr.carrier" @change="pick"><option v-for="c in carriers" :key="c.id" :value="c.id">{{ c.name }}</option></select></label>
        <p v-if="preset.note" class="pbx-sub ln-wide">{{ preset.note }}</p>
        <label>Name<input v-model.trim="tr.name" required maxlength="60" placeholder="Main carrier"></label>
        <label>Carrier host<input v-model.trim="tr.host" required :placeholder="preset.hostHint || preset.host || 'sip.carrier.com'"></label>
        <label>Transport<select v-model="tr.transport" @change="tr.port = tr.transport === 'tls' ? 5061 : 5060"><option>tls</option><option>tcp</option><option>udp</option></select></label>
        <label>Port<input v-model.number="tr.port" type="number" min="1" max="65535" required></label>
        <label>User name<input v-model.trim="tr.username" :required="tr.register" maxlength="128" autocomplete="off"></label>
        <label>Password<input v-model="tr.password" type="password" :required="tr.register" maxlength="128" autocomplete="new-password"></label>
        <label class="ln-check"><input v-model="tr.register" type="checkbox"> Register with the carrier</label>
        <label v-if="!tr.register" class="ln-wide">Carrier addresses (where its calls come from)<input v-model.trim="tr.ips" required placeholder="203.0.113.10, 203.0.113.0/28"></label>
        <button type="submit" class="pbx-btn" :disabled="busy">Add line</button>
      </form>
    </div>
    <p v-if="err" class="pbx-err" role="alert">{{ err }}</p>
  </template>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbxApi } from '~/logic/pbx/live.js';
import { CARRIERS, blankTrunk, fromCarrier } from '~/logic/pbx/carriers.js';

export default {
  data: () => ({ state: 'loading', err: '', note: '', busy: false, trunks: [], numbers: [], tr: blankTrunk(), num: { e164: '', label: '', trunk_id: '' }, carriers: CARRIERS }),
  computed: { preset() { return CARRIERS.find((c) => c.id === this.tr.carrier) || {}; } },
  mounted() { this.load(); },
  methods: {
    api() { return pbxApi(useHubStore().logic.srv); },
    async load() {
      this.state = 'loading'; this.err = '';
      try { await this.refresh(); this.state = 'ready'; } catch (e) {
        this.state = e.code === 'not_set_up' ? 'setup' : e.status === 403 || e.status === 401 ? 'denied' : 'offline';
        this.err = e.status ? e.message : '';
      }
    },
    async refresh() {
      const [t, n] = await Promise.all([this.api().call('GET', '/admin/trunks'), this.api().call('GET', '/admin/numbers')]);
      this.trunks = t.trunks || []; this.numbers = n.numbers || [];
      if (!this.trunks.some((x) => x.id === this.num.trunk_id)) this.num.trunk_id = this.trunks[0] ? this.trunks[0].id : '';
    },
    pick() { this.tr = fromCarrier(this.tr.carrier, this.tr); },
    trunkName(id) { const t = this.trunks.find((x) => x.id === id); return t ? t.name : '—'; },
    async run(fn) {
      this.busy = true; this.err = '';
      try { await fn(); await this.refresh(); return true; } catch (e) { this.err = e && e.message ? e.message : 'Something went wrong.'; return false; } finally { this.busy = false; }
    },
    async addTrunk() {
      const t = this.tr;
      const body = { name: t.name, host: t.host.toLowerCase(), transport: t.transport, port: t.port, register: t.register, priority: 10, active: true,
        username: t.username, password: t.password, inbound_ips: t.register ? [] : t.ips.split(/[\s,]+/).filter(Boolean) };
      if (await this.run(() => this.api().call('POST', '/admin/trunks', body))) this.tr = blankTrunk();
    },
    dropTrunk(t) {
      if (window.confirm(`Remove the line ${t.name}? Its numbers stop working.`)) this.run(() => this.api().call('DELETE', '/admin/trunks/' + t.id));
    },
    async claim() {
      if (await this.run(() => this.api().call('POST', '/admin/numbers', this.num))) this.num = { e164: '', label: '', trunk_id: this.num.trunk_id };
    },
    async verify(n) {
      let msg = '';
      if (await this.run(async () => { msg = (await this.api().call('POST', `/admin/numbers/${n.id}/verify`)).message; })) this.note = msg;
    },
    release(n) {
      if (window.confirm(`Remove ${n.e164}?`)) this.run(() => this.api().call('DELETE', '/admin/numbers/' + n.id));
    }
  }
};
</script>

<style scoped>
.ln-form { display: grid; gap: 10px; margin-top: 12px; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); align-items: end; }
.ln-form label { display: grid; gap: 4px; font-size: 13px; color: var(--k-9DB0A6, #9DB0A6); }
.ln-form input:not([type=checkbox]), .ln-form select { min-height: 38px; padding: 0 10px; border-radius: 8px; border: 1px solid var(--k-24322C, #24322C); background: transparent; color: inherit; }
.ln-form .ln-check { display: flex; align-items: center; gap: 8px; min-height: 38px; }
.ln-wide { grid-column: 1 / -1; }
.ln-act { display: flex; gap: 6px; }
.danger { color: var(--k-FF9B8A,#FF9B8A); }
</style>
