<!-- Call center > Monitoring: the wallboard (queues, agents, supervision) and the compliance log. -->
<template>
<section class="pbx-mon">
  <div v-for="a in pbx.alerts" :key="a.queue" class="pbx-alert" role="alert"><span class="grow">⚠ {{ a.text }} <span class="pbx-sub">since {{ fmtWhen(a.at) }}</span></span><button type="button" class="pbx-x" :aria-label="'Dismiss: ' + a.text" @click="dismissAlert(a)">×</button></div>
  <div class="pbx-kpis">
    <div v-for="k in kpis" :key="k[0]" class="pbx-kpi"><span>{{ k[0] }}</span><strong>{{ k[1] }}</strong></div>
  </div>
  <div class="pbx-card">
    <h2>Queues</h2>
    <div class="pbx-table-wrap"><table class="pbx-table">
      <thead><tr><th>Queue</th><th>Waiting</th><th>Longest</th><th>Answered</th><th>Abandoned</th><th>Service level</th><th>Avg wait</th><th>Avg talk</th><th>I take calls</th></tr></thead>
      <tbody><tr v-for="q in pageOf(pbx.queues, pg.q)" :key="q.name">
        <td><strong>{{ q.name }}</strong><span class="pbx-sub block">{{ q.number }}</span></td>
        <td :class="{ warn: q.waiting > 2 }">{{ q.waiting }}</td><td :class="{ warn: q.longest > q.target * 3 }">{{ q.longest }}s</td><td>{{ q.answered }}</td><td>{{ q.abandoned }}</td>
        <td><span :class="['pbx-sla', q.sla >= 90 ? 'ok' : q.sla >= 80 ? 'mid' : 'bad']">{{ q.sla }}%</span><span class="pbx-sub block">answered within {{ q.target }}s</span></td>
        <td>{{ q.avgWait }}s</td><td>{{ fmtDur(q.avgTalk * 1000) }}</td>
        <td><label class="pbx-switch"><input type="checkbox" :checked="!!pbx.settings.queues[q.name]" @change="setAgentQueue(q.name, $event.target.checked)"><span class="pbx-vh">Take {{ q.name }} calls</span></label></td>
      </tr></tbody>
    </table></div>
    <PbxPager :size="25" :total="pbx.queues.length" :page="pg.q" @update:page="pg.q = $event" />
  </div>
  <div class="pbx-card">
    <h2>Agents</h2>
    <div class="pbx-table-wrap"><table class="pbx-table">
      <thead><tr><th>Agent</th><th>Status</th><th>For</th><th>Queues</th><th>Calls today</th><th>Talk time</th><th>Supervise</th></tr></thead>
      <tbody><tr v-for="a in pageOf(pbx.agents, pg.a)" :key="a.ext">
        <td><strong>{{ a.name }}</strong><span class="pbx-sub block">Ext {{ a.ext }}</span></td>
        <td><span :class="['pbx-pill', agentTone(a.status)]">{{ a.status }}</span></td>
        <td>{{ a.since ? fmtDur(pbx.tick - a.since) : '—' }}</td>
        <td class="pbx-sub">{{ a.queues.join(', ') }}</td>
        <td>{{ a.calls }}</td><td>{{ fmtDur(a.talk) }}</td>
        <td><div v-if="a.status === 'On a call' && !a.me" class="pbx-row"><button v-for="h in ['Listen', 'Whisper', 'Barge in']" :key="h" type="button" class="pbx-btn small ghost" @click="superviseNow(a, h)">{{ h }}</button></div><span v-else class="pbx-sub">—</span></td>
      </tr></tbody>
    </table></div>
    <PbxPager :size="25" :total="pbx.agents.length" :page="pg.a" @update:page="pg.a = $event" />
    <p v-if="note" class="pbx-note" role="status">{{ note }}</p>
  </div>
  <div class="pbx-card">
    <h2>Compliance log</h2>
    <ul class="pbx-list"><li v-for="(a, i) in pageOf(pbx.audit, pg.log)" :key="i"><span class="grow">{{ a.what }}</span><span class="pbx-sub">{{ fmtWhen(a.at) }}</span></li><li v-if="!pbx.audit.length" class="pbx-empty">Nothing yet. Showing a customer's number and listening in are recorded here.</li></ul>
    <PbxPager :size="25" :total="pbx.audit.length" :page="pg.log" @update:page="pg.log = $event" />
  </div>
</section>
</template>

<script>
import { pbx, supervise, setAgentQueue, dismissAlert, fmtDur, fmtWhen } from '~/logic/pbx/store.js';
import { agentTone, pageOf } from '~/logic/pbx/ui.js';

const HOW = { Listen: 'Nobody hears you.', Whisper: 'Only the agent hears you.', 'Barge in': 'Both sides hear you.' };

export default {
  name: 'PbxMonitor',
  data: () => ({ pbx, note: '', pg: { q: 1, a: 1, log: 1 } }),
  computed: {
    kpis() {
      const Q = this.pbx.queues, sum = (k) => Q.reduce((a, q) => a + q[k], 0);
      return [['Waiting now', sum('waiting')], ['Longest wait', Math.max(0, ...Q.map((q) => q.longest)) + 's'], ['Answered today', sum('answered')],
        ['Abandoned', sum('abandoned')], ['Agents available', this.pbx.agents.filter((a) => a.status === 'Available').length + ' / ' + this.pbx.agents.length]];
    }
  },
  methods: {
    setAgentQueue, dismissAlert, fmtDur, fmtWhen, agentTone, pageOf,
    superviseNow(a, how) { supervise(a, how); this.note = how + ' started on ' + a.name + '\'s call (simulated). ' + HOW[how]; }
  }
};
</script>
