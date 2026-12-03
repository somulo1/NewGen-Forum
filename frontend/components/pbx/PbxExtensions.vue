<!-- Call center > Extensions: switch the call center on for the organization, then give people their extension numbers -->
<template>
<section class="pbx-mon">
  <p v-if="state === 'loading'" class="pbx-sub">Loading…</p>
  <div v-else-if="state === 'denied'" class="pbx-card"><h2>Extensions</h2><p class="pbx-sub">Only people whose role can manage the call center see this page.</p></div>
  <div v-else-if="state === 'offline'" class="pbx-card"><h2>Extensions</h2><p class="pbx-sub">The call center service cannot be reached. {{ err }}</p><button type="button" class="pbx-btn ghost small" @click="load">Try again</button></div>

  <form v-else-if="state === 'setup'" class="pbx-card ext-form" @submit.prevent="setUp">
    <h2>Switch on the call center</h2>
    <p class="pbx-sub">Your people's phones will sign in at <b>{{ org.slug || 'name' }}.{{ domainHint }}</b>.</p>
    <label>Short name<input v-model.trim="org.slug" required pattern="[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?" maxlength="32" placeholder="acme"></label>
    <label>Country<input v-model.trim="org.country" required pattern="[A-Z]{2}" maxlength="2" placeholder="KE"></label>
    <label>Time zone<input v-model.trim="org.timezone" required placeholder="Africa/Nairobi"></label>
    <p v-if="err" class="pbx-err" role="alert">{{ err }}</p>
    <button type="submit" class="pbx-btn" :disabled="busy">Switch on</button>
  </form>

  <template v-else>
    <form class="pbx-card ext-form row" @submit.prevent="add">
      <h2>Give someone an extension</h2>
      <label>Person<select v-model="draft.person" required @change="nameFromPerson">
        <option value="" disabled>Choose a person</option>
        <option v-for="p in free" :key="p.id" :value="p.id">{{ p.name }}</option>
      </select></label>
      <label>Number<input v-model.trim="draft.number" required pattern="[1-9][0-9]{1,5}" maxlength="6" inputmode="numeric" :placeholder="nextNumber"></label>
      <label>Shown as<input v-model.trim="draft.name" required maxlength="80"></label>
      <button type="submit" class="pbx-btn" :disabled="busy">Add</button>
      <p v-if="err" class="pbx-err" role="alert">{{ err }}</p>
    </form>

    <div class="pbx-card">
      <h2>Extensions <span class="pbx-sub">({{ exts.length }})</span></h2>
      <p v-if="!exts.length" class="pbx-sub">Nobody has an extension yet.</p>
      <div v-else style="overflow-x: auto"><table class="pbx-table">
        <thead><tr><th>Number</th><th>Shown as</th><th>Person</th><th>Status</th><th></th></tr></thead>
        <tbody>
          <tr v-for="x in exts" :key="x.id">
            <td><b>{{ x.number }}</b></td>
            <td>{{ x.display_name }}</td>
            <td>{{ personName(x.person_id) }}</td>
            <td><button type="button" class="pbx-btn ghost small" :disabled="busy" @click="toggle(x)">{{ x.active ? 'On' : 'Off' }}</button></td>
            <td><button type="button" class="pbx-btn ghost small danger" :disabled="busy" @click="remove(x)">Remove</button></td>
          </tr>
        </tbody>
      </table></div>
    </div>
  </template>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbxApi, reconnectPbx } from '~/logic/pbx/live.js';

export default {
  data: () => ({ state: 'loading', err: '', busy: false, exts: [], people: [], org: { slug: '', country: 'KE', timezone: '' },
    draft: { person: '', number: '', name: '' }, domainHint: 'sip' }),
  computed: {
    srv() { return useHubStore().logic.srv; },
    free() { const taken = new Set(this.exts.map((x) => x.person_id)); return this.people.filter((p) => !taken.has(p.id)); },
    nextNumber() { const n = this.exts.map((x) => +x.number).filter((v) => v >= 100); return String(n.length ? Math.max(...n) + 1 : 1001); }
  },
  mounted() { this.load(); },
  methods: {
    api() { return pbxApi(this.srv); },
    fail(e) { this.err = e && e.message ? e.message : 'Something went wrong.'; },
    async load() {
      this.state = 'loading'; this.err = '';
      try {
        await this.api().call('GET', '/admin/org');
        await Promise.all([this.loadExts(), this.loadPeople()]);
        this.state = 'ready';
      } catch (e) {
        if (e.code === 'not_set_up') { this.prefill(); this.state = 'setup'; } else if (e.status === 403 || e.status === 401) this.state = 'denied';
        else { this.state = 'offline'; this.err = e.status ? e.message : ''; }
      }
    },
    prefill() {
      const name = String(useHubStore().vals.value.orgName || '');
      this.org.slug = name.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32);
      this.org.timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'Africa/Nairobi';
    },
    async loadExts() { this.exts = (await this.api().call('GET', '/admin/extensions')).extensions || []; },
    async loadPeople() {
      const out = []; let next = '';
      for (let i = 0; i < 10; i++) {
        const r = await this.srv.request('GET', '/people?limit=200' + (next ? '&cursor=' + encodeURIComponent(next) : ''));
        out.push(...(r.people || []).map((p) => ({ id: p.id, name: p.name || [p.first_name, p.last_name].filter(Boolean).join(' ') })));
        if (!(next = r.next || r.next_cursor)) break;
      }
      this.people = out.sort((a, b) => a.name.localeCompare(b.name));
    },
    personName(id) { const p = this.people.find((x) => x.id === id); return p ? p.name : id ? 'Someone who left' : 'Nobody'; },
    nameFromPerson() { const p = this.people.find((x) => x.id === this.draft.person); if (p) this.draft.name = p.name; if (!this.draft.number) this.draft.number = this.nextNumber; },
    async run(fn) {
      this.busy = true; this.err = '';
      try { await fn(); return true; } catch (e) { this.fail(e); return false; } finally { this.busy = false; }
    },
    async setUp() {
      if (await this.run(() => this.api().call('PUT', '/admin/org', { slug: this.org.slug, country: this.org.country, timezone: this.org.timezone }))) this.load();
    },
    async add() {
      const d = this.draft;
      const ok = await this.run(async () => {
        await this.api().call('POST', '/admin/extensions', { number: d.number, display_name: d.name, person_id: d.person });
        await this.loadExts();
      });
      if (ok) { this.draft = { person: '', number: '', name: '' }; reconnectPbx(this.srv); }
    },
    toggle(x) { return this.run(async () => { await this.api().call('PATCH', '/admin/extensions/' + x.id, { active: !x.active }); x.active = !x.active; }); },
    async remove(x) {
      if (!window.confirm(`Remove extension ${x.number}? Its phones are signed out.`)) return;
      if (await this.run(() => this.api().call('DELETE', '/admin/extensions/' + x.id))) { this.exts = this.exts.filter((e) => e.id !== x.id); reconnectPbx(this.srv); }
    }
  }
};
</script>

<style scoped>
.ext-form { display: grid; gap: 10px; max-width: 460px; }
.ext-form.row { max-width: none; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); align-items: end; }
.ext-form.row h2, .ext-form.row .pbx-err { grid-column: 1 / -1; }
.ext-form label { display: grid; gap: 4px; font-size: 13px; color: var(--k-9DB0A6, #9DB0A6); }
.ext-form input, .ext-form select { min-height: 38px; padding: 0 10px; border-radius: 8px; border: 1px solid var(--k-24322C, #24322C); background: transparent; color: inherit; }
.danger { color: var(--k-FF9B8A,#FF9B8A); }
</style>
