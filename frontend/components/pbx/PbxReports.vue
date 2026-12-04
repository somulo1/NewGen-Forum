<!-- Call center > Reports: figures from the phone system's call history (the latest 100 calls), by day, hour and result. -->
<template>
<section class="pbx-mon">
  <div class="pbx-row wrap">
    <div class="pbx-seg" role="radiogroup" aria-label="Period"><button v-for="p in periods" :key="p" type="button" role="radio" :aria-checked="days === p" :class="{ on: days === p }" @click="days = p">{{ p }} days</button></div>
  </div>
  <div class="pbx-kpis">
    <div class="pbx-kpi"><span>Calls</span><strong>{{ calls.length }}</strong></div>
    <div class="pbx-kpi"><span>Answered</span><strong>{{ pct(answered.length) }}%</strong></div>
    <div class="pbx-kpi"><span>Missed</span><strong>{{ pct(missed) }}%</strong></div>
    <div class="pbx-kpi"><span>Average talk</span><strong>{{ fmtDur(answered.length ? answered.reduce((a, h) => a + h.duration, 0) / answered.length : 0) }}</strong></div>
  </div>
  <div class="pbx-card">
    <h2>Calls by day</h2>
    <div class="pbx-legend"><span><i class="in"></i>Inbound</span><span><i class="out"></i>Outbound</span></div>
    <svg class="pbx-chart" :style="`height: ${H + 22}px`" :viewBox="`0 0 ${W} ${H + 22}`" role="img" :aria-label="'Calls per day over the last ' + days + ' days'">
      <g v-for="(d, i) in series" :key="d.label">
        <title>{{ d.label }}: {{ d.inb }} inbound, {{ d.out }} outbound</title>
        <rect :x="x(i)" :y="y(d.inb + d.out)" :width="bw" :height="h(d.out)" class="out"/>
        <rect :x="x(i)" :y="y(d.inb)" :width="bw" :height="h(d.inb)" class="in"/>
        <text v-if="series.length <= 14 || i % 5 === 0" :x="x(i) + bw / 2" :y="H + 16" text-anchor="middle" class="pbx-axis">{{ d.short }}</text>
      </g>
    </svg>
  </div>
  <div class="pbx-grid2">
    <div class="pbx-card">
      <h2>Busiest hours</h2>
      <div class="pbx-hours"><div v-for="hr in hours" :key="hr.h" class="pbx-hour" :title="hr.h + ':00 · ' + hr.n + ' calls'"><span :style="`height: ${hr.pct}%`"></span><small>{{ hr.h }}</small></div></div>
    </div>
    <div class="pbx-card">
      <h2>Results</h2>
      <ul class="pbx-list"><li v-for="o in results" :key="o.name"><span class="grow">{{ o.name }}</span><span class="pbx-bar"><span :style="`width: ${o.pct}%`"></span></span><span class="pbx-sub" style="width: 40px; text-align: right">{{ o.n }}</span></li>
        <li v-if="!results.length" class="pbx-empty">No calls in this period.</li></ul>
    </div>
  </div>
</section>
</template>

<script>
import { pbx, fmtDur } from '~/logic/pbx/store.js';

const DAY = 86400000;

export default {
  name: 'PbxReports',
  data: () => ({ pbx, days: 14, periods: [7, 14, 30], W: 720, H: 130 }),
  computed: {
    calls() { const from = Date.now() - this.days * DAY; return this.pbx.history.filter((h) => h.at >= from); },
    answered() { return this.calls.filter((h) => h.duration > 0); },
    missed() { return this.calls.filter((h) => /Missed/.test(h.result)).length; },
    series() {
      const today = new Date(); today.setHours(0, 0, 0, 0);
      return Array.from({ length: this.days }, (_, k) => {
        const t = today.getTime() - (this.days - 1 - k) * DAY, d = new Date(t), mine = this.calls.filter((h) => h.at >= t && h.at < t + DAY);
        return { label: d.toDateString(), short: d.getDate(), inb: mine.filter((h) => h.dir === 'in').length, out: mine.filter((h) => h.dir === 'out').length };
      });
    },
    max() { return Math.max(1, ...this.series.map((d) => d.inb + d.out)); },
    bw() { return Math.max(2, this.W / this.days - 4); },
    hours() {
      const n = Array(24).fill(0); this.calls.forEach((h) => { n[new Date(h.at).getHours()]++; });
      const top = Math.max(1, ...n);
      return n.map((v, h) => ({ h, n: v, pct: (v / top) * 100 })).slice(7, 21);
    },
    results() {
      const by = {}; this.calls.forEach((h) => { by[h.result] = (by[h.result] || 0) + 1; });
      return Object.entries(by).sort((a, b) => b[1] - a[1]).map(([name, n]) => ({ name, n, pct: (n / this.calls.length) * 100 }));
    }
  },
  methods: {
    fmtDur,
    pct(n) { return this.calls.length ? Math.round((n / this.calls.length) * 100) : 0; },
    x(i) { return i * (this.W / this.days) + 2; },
    y(v) { return this.H - (v / this.max) * this.H; },
    h(v) { return (v / this.max) * this.H; }
  }
};
</script>
