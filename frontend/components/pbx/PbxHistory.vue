<!-- Call center > Call history: every call from the phone system, with the caller's way through the phone menu. -->
<template>
<section class="pbx-card">
  <div class="pbx-row wrap">
    <input v-model="q" type="search" placeholder="Search number, result or menu path" aria-label="Search call history" class="pbx-search">
    <div class="pbx-seg" role="radiogroup" aria-label="Show"><button v-for="f in filters" :key="f" type="button" role="radio" :aria-checked="show === f" :class="{ on: show === f }" @click="show = f; page = 1">{{ f }}</button></div>
    <button type="button" class="pbx-btn ghost small" :disabled="!rows.length" @click="exportCsv">Export CSV</button>
  </div>
  <div class="pbx-table-wrap">
    <table class="pbx-table">
      <thead><tr><th></th><th>Caller</th><th>Result</th><th>Duration</th><th>When</th><th></th></tr></thead>
      <tbody>
        <tr v-for="h in pageOf(rows, page)" :key="h.id">
          <td><span :class="['pbx-dir', missed(h) ? 'bad' : h.dir]">{{ missed(h) ? '↙✕' : h.dir === 'in' ? '↙' : '↗' }}</span></td>
          <td><strong>{{ callName(h.number) }}</strong><span v-if="h.note" class="pbx-sub block clip" :title="h.note">{{ h.note }}</span></td>
          <td>{{ h.result }}<span v-if="h.path" class="pbx-sub block clip" :title="h.path">{{ h.path }}</span></td>
          <td>{{ h.duration ? fmtDur(h.duration) : '—' }}</td>
          <td class="nowrap">{{ fmtWhen(h.at) }}</td>
          <td><button v-if="h.number && h.number !== '0'" type="button" class="pbx-btn small go" @click="callTo(h.number)">Call back</button></td>
        </tr>
        <tr v-if="!rows.length"><td colspan="6" class="pbx-empty">{{ pbx.history.length ? 'No calls match.' : 'No calls yet.' }}</td></tr>
      </tbody>
    </table>
    <PbxPager :size="25" :total="rows.length" :page="page" @update:page="page = $event" />
  </div>
</section>
</template>

<script>
import { pbx, fmtDur, fmtWhen } from '~/logic/pbx/store.js';
import { pageOf, callTo, callName } from '~/logic/pbx/ui.js';

const MISSED = /Missed|Declined/;

export default {
  name: 'PbxHistory',
  data: () => ({ pbx, q: '', show: 'All', page: 1, filters: ['All', 'Inbound', 'Outbound', 'Missed'] }),
  computed: {
    rows() {
      const q = this.q.trim().toLowerCase(), f = this.show;
      return this.pbx.history.filter((h) => (f === 'All' || (f === 'Inbound' && h.dir === 'in') || (f === 'Outbound' && h.dir === 'out') || (f === 'Missed' && MISSED.test(h.result))) &&
        (!q || [h.number, h.result, h.note, h.path].join(' ').toLowerCase().includes(q)));
    }
  },
  methods: {
    fmtDur, fmtWhen, pageOf, callTo, callName,
    missed: (h) => MISSED.test(h.result),
    exportCsv() {
      const esc = (v) => '"' + String(v == null ? '' : v).replace(/"/g, '""') + '"';
      const rows = [['Direction', 'Number', 'Result', 'Duration (s)', 'When', 'Notes', 'Menu path']].concat(this.rows.map((h) =>
        [h.dir === 'in' ? 'Inbound' : 'Outbound', h.number, h.result, Math.round(h.duration / 1000), new Date(h.at).toISOString(), h.note, h.path]));
      const url = URL.createObjectURL(new Blob([rows.map((r) => r.map(esc).join(',')).join('\n')], { type: 'text/csv' }));
      const a = document.createElement('a'); a.href = url; a.download = 'call-history.csv'; a.click(); setTimeout(() => URL.revokeObjectURL(url), 1000);
    }
  }
};
</script>
